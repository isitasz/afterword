package afterword

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var trackingCategories = map[string]string{"books": "books", "movies": "movies", "games": "games", "animes": "animes"}
var trackingStatuses = map[string]bool{"waitlist": true, "in_progress": true, "currently": true}

const trackedUnionSQL = `
SELECT 'books' AS category,m.id AS media_id,COALESCE(t.title,m.title) AS title,COALESCE(t.image,CASE WHEN m.cover_data IS NOT NULL THEN '/api/books/' || m.id || '/cover' ELSE m.cover END) AS image,COALESCE(t.detail,''),
	 t.status,t.progress_current,t.progress_total,(t.title IS NOT NULL) AS is_custom,t.updated_at,t.created_at,m.manga
FROM books m JOIN media_tracking t ON t.category='books' AND t.media_id=m.id
UNION ALL
SELECT 'movies',m.id,COALESCE(t.title,m.title),COALESCE(t.image,m.poster),COALESCE(t.detail,''),t.status,t.progress_current,t.progress_total,(t.title IS NOT NULL),t.updated_at,t.created_at,FALSE FROM movies m JOIN media_tracking t ON t.category='movies' AND t.media_id=m.id
UNION ALL
SELECT 'games',m.id,COALESCE(t.title,m.title),COALESCE(t.image,m.poster),COALESCE(t.detail,''),t.status,t.progress_current,t.progress_total,(t.title IS NOT NULL),t.updated_at,t.created_at,FALSE FROM games m JOIN media_tracking t ON t.category='games' AND t.media_id=m.id
UNION ALL
SELECT 'animes',m.id,COALESCE(t.title,m.title),COALESCE(t.image,m.poster),COALESCE(t.detail,''),t.status,t.progress_current,t.progress_total,(t.title IS NOT NULL),t.updated_at,t.created_at,FALSE FROM animes m JOIN media_tracking t ON t.category='animes' AND t.media_id=m.id
UNION ALL
SELECT t.category,t.media_id,t.title,COALESCE(t.image,''),COALESCE(t.detail,''),t.status,t.progress_current,t.progress_total,TRUE,t.updated_at,t.created_at,t.manga
FROM media_tracking t WHERE t.title IS NOT NULL`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTrackedMedia(scanner rowScanner) (TrackedMedia, error) {
	var item TrackedMedia
	var current, total pgtype.Int4
	var updated, created time.Time
	err := scanner.Scan(&item.Category, &item.MediaID, &item.Title, &item.Image, &item.Detail, &item.Status, &current, &total, &item.IsCustom, &updated, &created, &item.Manga)
	if err != nil {
		return item, err
	}
	if current.Valid {
		value := int(current.Int32)
		item.ProgressCurrent = &value
	}
	if total.Valid {
		value := int(total.Int32)
		item.ProgressTotal = &value
	}
	if item.Category == "games" || item.Category == "movies" {
		item.ProgressCurrent = nil
		item.ProgressTotal = nil
	}
	if item.Category == "movies" && (item.Status == "in_progress" || item.Status == "currently") {
		item.Status = "waitlist"
	}
	if item.Category == "books" {
		item.Detail = simplifyBookTrackingDetail(item.Detail)
	}
	if item.Category == "games" {
		item.Detail = simplifyGameTrackingDetail(item.Detail)
	}
	if item.Category == "movies" {
		item.Detail = simplifyMovieTrackingDetail(item.Detail)
	}
	item.UpdatedAt = updated.Format(time.RFC3339)
	return item, nil
}

func simplifyBookTrackingDetail(detail string) string {
	var author, pages string
	for _, value := range strings.Split(detail, " · ") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if strings.HasSuffix(strings.ToLower(value), " pages") || strings.HasSuffix(strings.ToLower(value), " chapters") {
			pages = value
			continue
		}
		if len(value) == 4 {
			if _, err := strconv.Atoi(value); err == nil {
				continue
			}
		}
		if author == "" {
			author = value
		}
	}
	return joinTrackingDetails(author, pages)
}

func translateMovieGenres(detail string) string {
	translations := map[string]string{
		"ação": "Action", "aventura": "Adventure", "animação": "Animation", "comédia": "Comedy",
		"crime": "Crime", "documentário": "Documentary", "drama": "Drama", "família": "Family",
		"fantasia": "Fantasy", "história": "History", "terror": "Horror", "música": "Music",
		"mistério": "Mystery", "romance": "Romance", "ficção científica": "Science Fiction",
		"cinema tv": "TV Movie", "filme para tv": "TV Movie", "thriller": "Thriller",
		"guerra": "War", "faroeste": "Western",
	}
	parts := strings.Split(detail, " · ")
	for i, part := range parts {
		genres := strings.Split(part, ",")
		for j, genre := range genres {
			if english, ok := translations[strings.ToLower(strings.TrimSpace(genre))]; ok {
				genres[j] = english
			}
		}
		parts[i] = strings.Join(genres, ", ")
	}
	return joinTrackingDetails(parts...)
}

func (a *App) refreshedTrackingDetail(ctx context.Context, category, title string, manga bool) string {
	switch category {
	case "books":
		metadata := a.searchWrittenWork(ctx, title, manga)
		if manga {
			if metadata.Chapters > 0 {
				return joinTrackingDetails(metadata.Author, strconv.Itoa(metadata.Chapters)+" chapters")
			}
			return metadata.Author
		}
		pages := ""
		if metadata.Pages > 0 {
			pages = strconv.Itoa(metadata.Pages) + " pages"
		}
		return joinTrackingDetails(metadata.Author, pages)
	case "games":
		if metadata, ok := a.searchIGDBWithPrice(ctx, title, ""); ok {
			return metadata.Detail
		}
	case "movies":
		if metadata, ok := a.searchMovie(ctx, title); ok {
			if metadata.Year == "" && metadata.Genre == "" {
				return ""
			}
			return joinTrackingDetails(metadata.Year, metadata.Genre)
		}
	}
	return ""
}

func (a *App) getTracked(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(), trackedUnionSQL+" ORDER BY 1,11,2")
	if err != nil {
		a.databaseError(w, err)
		return
	}
	defer rows.Close()
	items := make([]TrackedMedia, 0)
	for rows.Next() {
		item, err := scanTrackedMedia(rows)
		if err != nil {
			a.databaseError(w, err)
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		a.databaseError(w, err)
		return
	}
	writeJSON(w, 200, items)
}

func (a *App) randomTracked(w http.ResponseWriter, r *http.Request) {
	category := r.PathValue("category")
	if _, ok := trackingCategories[category]; !ok {
		writeError(w, 400, "Unknown media category.")
		return
	}
	query := "SELECT * FROM (" + trackedUnionSQL + ") tracked WHERE category=$1 AND status='waitlist' ORDER BY random() LIMIT 1"
	item, err := scanTrackedMedia(a.db.QueryRow(r.Context(), query, category))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		a.databaseError(w, err)
		return
	}
	writeJSON(w, 200, item)
}

func (a *App) createTracked(w http.ResponseWriter, r *http.Request) {
	category := r.PathValue("category")
	if _, ok := trackingCategories[category]; !ok {
		writeError(w, 400, "Unknown media category.")
		return
	}
	var request struct {
		Title string `json:"title"`
		Image string `json:"image"`
		Manga bool   `json:"manga"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	request.Title = strings.TrimSpace(request.Title)
	request.Image = strings.TrimSpace(request.Image)
	if request.Title == "" || utf8.RuneCountInString(request.Title) > 300 {
		writeError(w, 400, "Enter a title with no more than 300 characters.")
		return
	}
	if request.Image != "" && !strings.HasPrefix(strings.ToLower(request.Image), "https://") && !strings.HasPrefix(request.Image, "/api/") {
		writeError(w, 400, "Image must use an https URL or an /api/ path.")
		return
	}
	var randomID [16]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		writeError(w, 500, "Could not create a waitlist item.")
		return
	}
	id := "custom-" + hex.EncodeToString(randomID[:])
	_, err := a.db.Exec(r.Context(), `INSERT INTO media_tracking(category,media_id,title,image,detail,status,progress_total,created_at,updated_at,manga)
VALUES($1,$2,$3,NULLIF($4,''),NULL,'waitlist',NULL,NOW(),NOW(),$5)`, category, id, request.Title, request.Image, category == "books" && request.Manga)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	a.publishSnapshot()
	go a.enrichTrackedMetadata(category, id, request.Title, category == "books" && request.Manga)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) enrichTrackedMetadata(category, id, title string, manga bool) {
	if a.trackingMetadata != nil {
		a.trackingMetadata <- struct{}{}
		defer func() { <-a.trackingMetadata }()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	image, detail, progressTotal := a.lookupTrackedMetadata(ctx, category, title, manga)
	if image == "" && detail == "" && progressTotal == nil {
		return
	}
	command, err := a.db.Exec(ctx, `UPDATE media_tracking
SET image=COALESCE(image,NULLIF($3,'')),detail=NULLIF($4,''),progress_total=COALESCE(progress_total,$5),updated_at=NOW()
WHERE category=$1 AND media_id=$2 AND title IS NOT NULL`, category, id, image, detail, progressTotal)
	if err != nil {
		a.logger.Error("waitlist metadata enrichment failed", "category", category, "error", err)
		return
	}
	if command.RowsAffected() > 0 {
		a.publishSnapshot()
	}
}

func (a *App) lookupTrackedMetadata(ctx context.Context, category, title string, manga bool) (image, detail string, progressTotal *int) {
	switch category {
	case "books":
		metadata := a.searchWrittenWork(ctx, title, manga)
		if manga {
			if metadata.Chapters > 0 {
				total := metadata.Chapters
				return metadata.Cover, joinTrackingDetails(metadata.Author, strconv.Itoa(total)+" chapters"), &total
			}
			return metadata.Cover, metadata.Author, nil
		}
		pageCount := ""
		if metadata.Pages > 0 {
			pageCount = strconv.Itoa(metadata.Pages) + " pages"
			pages := metadata.Pages
			progressTotal = &pages
		}
		return metadata.Cover, joinTrackingDetails(metadata.Author, pageCount), progressTotal
	case "games":
		if metadata, ok := a.searchIGDBWithPrice(ctx, title, ""); ok {
			return metadata.Poster, metadata.Detail, nil
		}
	case "movies":
		if metadata, ok := a.searchMovie(ctx, title); ok {
			return metadata.Poster, joinTrackingDetails(metadata.Year, metadata.Genre), nil
		}
	case "animes":
		if episodes, poster, ok := a.searchAnime(ctx, title); ok {
			if episodes != "" {
				detail = episodes + " episodes"
				if total, err := strconv.Atoi(episodes); err == nil && total > 0 {
					progressTotal = &total
				}
			}
			return poster, detail, progressTotal
		}
	}
	return "", "", nil
}

func (a *App) refreshTrackingMetadata(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(), `SELECT category,media_id,title,manga FROM media_tracking
WHERE title IS NOT NULL AND category IN ('books','movies','games') ORDER BY created_at`)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	type refreshItem struct {
		category, id, title string
		manga               bool
	}
	items := make([]refreshItem, 0)
	for rows.Next() {
		var item refreshItem
		if err := rows.Scan(&item.category, &item.id, &item.title, &item.manga); err != nil {
			rows.Close()
			a.databaseError(w, err)
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		a.databaseError(w, err)
		return
	}
	rows.Close()

	type refreshResult struct {
		updated bool
		failed  bool
	}
	jobs := make(chan refreshItem)
	results := make(chan refreshResult, len(items))
	workers := min(4, len(items))
	var wait sync.WaitGroup
	for i := 0; i < workers; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for item := range jobs {
				lookupCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
				detail := a.refreshedTrackingDetail(lookupCtx, item.category, item.title, item.manga)
				cancel()
				if detail == "" {
					results <- refreshResult{}
					continue
				}
				command, err := a.db.Exec(r.Context(), `UPDATE media_tracking SET detail=$3,updated_at=NOW()
WHERE category=$1 AND media_id=$2 AND title=$4`, item.category, item.id, detail, item.title)
				if err != nil {
					a.logger.Error("waitlist metadata refresh failed", "category", item.category, "error", err)
					results <- refreshResult{failed: true}
					continue
				}
				results <- refreshResult{updated: command.RowsAffected() > 0}
			}
		}()
	}
	for _, item := range items {
		jobs <- item
	}
	close(jobs)
	wait.Wait()
	close(results)

	updated, skipped, failed := 0, 0, 0
	for result := range results {
		switch {
		case result.failed:
			failed++
		case result.updated:
			updated++
		default:
			skipped++
		}
	}
	if len(items) > 0 {
		a.publishSnapshot()
	}
	writeJSON(w, http.StatusOK, map[string]int{"updated": updated, "skipped": skipped, "failed": failed})
}

func (a *App) saveTracked(w http.ResponseWriter, r *http.Request) {
	category, id := r.PathValue("category"), r.PathValue("id")
	table, ok := trackingCategories[category]
	if !ok {
		writeError(w, 400, "Unknown media category.")
		return
	}
	var request struct {
		Status  string `json:"status"`
		Current *int   `json:"progressCurrent"`
		Total   *int   `json:"progressTotal"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if !trackingStatuses[request.Status] {
		writeError(w, 400, "Unknown tracking status.")
		return
	}
	if category == "movies" && request.Status == "in_progress" {
		writeError(w, 400, "Movies can only stay on the waitlist until they are added to reviews.")
		return
	}
	if category == "movies" && request.Status == "currently" {
		writeError(w, 400, "Movies cannot be moved to currently. Keep them on the waitlist until they are ready for reviews.")
		return
	}
	if category == "games" || category == "movies" {
		request.Current = nil
		request.Total = nil
	}
	if request.Current != nil && *request.Current < 0 || request.Total != nil && *request.Total <= 0 {
		writeError(w, 400, "Progress must be non-negative and a total must be positive.")
		return
	}
	query := `INSERT INTO media_tracking(category,media_id,title,image,status,progress_current,progress_total,started_at,completed_at,updated_at)
SELECT $1,$2,NULL,NULL,$3,$4,$5,CASE WHEN $3 IN ('in_progress','currently') THEN NOW() END,CASE WHEN $3='completed' THEN NOW() END,NOW()
WHERE EXISTS(SELECT 1 FROM ` + table + ` WHERE id=$2)
   OR EXISTS(SELECT 1 FROM media_tracking WHERE category=$1 AND media_id=$2 AND title IS NOT NULL)
ON CONFLICT(category,media_id) DO UPDATE SET status=EXCLUDED.status,progress_current=EXCLUDED.progress_current,progress_total=EXCLUDED.progress_total,
title=COALESCE(EXCLUDED.title,media_tracking.title),image=COALESCE(EXCLUDED.image,media_tracking.image),
started_at=CASE WHEN EXCLUDED.status IN ('in_progress','currently') AND media_tracking.started_at IS NULL THEN NOW() ELSE media_tracking.started_at END,
completed_at=CASE WHEN EXCLUDED.status='completed' THEN COALESCE(media_tracking.completed_at,NOW()) ELSE NULL END,updated_at=NOW()`
	command, err := a.db.Exec(r.Context(), query, category, id, request.Status, request.Current, request.Total)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	if command.RowsAffected() == 0 {
		writeError(w, 404, "This media item does not exist in the catalog or waitlist.")
		return
	}
	a.publishSnapshot()
	w.WriteHeader(http.StatusNoContent)
}

func joinTrackingDetails(values ...string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, " · ")
}

func simplifyMovieTrackingDetail(detail string) string {
	var year, genres string
	knownGenres := map[string]bool{
		"action": true, "adventure": true, "animation": true, "comedy": true,
		"crime": true, "documentary": true, "drama": true, "family": true,
		"fantasy": true, "history": true, "horror": true, "music": true,
		"mystery": true, "romance": true, "science fiction": true,
		"tv movie": true, "thriller": true, "war": true, "western": true,
	}
	for _, part := range strings.Split(detail, " · ") {
		part = strings.TrimSpace(part)
		if len(part) == 4 {
			if _, err := strconv.Atoi(part); err == nil {
				year = part
				continue
			}
		}
		translated := translateMovieGenres(part)
		allGenres := translated != ""
		for _, genre := range strings.Split(translated, ",") {
			if !knownGenres[strings.ToLower(strings.TrimSpace(genre))] {
				allGenres = false
				break
			}
		}
		if allGenres {
			genres = translated
		}
	}
	return joinTrackingDetails(year, genres)
}

func simplifyGameTrackingDetail(detail string) string {
	parts := strings.Split(detail, " · ")
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "steam price:") {
			part = strings.TrimSpace(part[len("steam price:"):])
		}
		parts[i] = part
	}
	return joinTrackingDetails(parts...)
}

func (a *App) deleteTracked(w http.ResponseWriter, r *http.Request) {
	category, id := r.PathValue("category"), r.PathValue("id")
	if _, ok := trackingCategories[category]; !ok {
		writeError(w, 400, "Unknown media category.")
		return
	}
	command, err := a.db.Exec(r.Context(), `DELETE FROM media_tracking WHERE category=$1 AND media_id=$2`, category, id)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	if command.RowsAffected() == 0 {
		writeError(w, 404, "This item is not in the waitlist or in progress.")
		return
	}
	a.publishSnapshot()
	w.WriteHeader(http.StatusNoContent)
}
