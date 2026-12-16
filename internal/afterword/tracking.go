package afterword

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var trackingCategories = map[string]string{"books": "books", "movies": "movies", "games": "games", "animes": "animes"}
var trackingStatuses = map[string]bool{"waitlist": true, "in_progress": true}

const trackedUnionSQL = `
SELECT 'books' AS category,m.id AS media_id,COALESCE(t.title,m.title) AS title,COALESCE(t.image,CASE WHEN m.cover_data IS NOT NULL THEN '/api/books/' || m.id || '/cover' ELSE m.cover END) AS image,COALESCE(t.detail,''),
	 t.status,t.progress_current,t.progress_total,(t.title IS NOT NULL) AS is_custom,t.updated_at
FROM books m JOIN media_tracking t ON t.category='books' AND t.media_id=m.id
UNION ALL
SELECT 'movies',m.id,COALESCE(t.title,m.title),COALESCE(t.image,m.poster),COALESCE(t.detail,''),t.status,t.progress_current,t.progress_total,(t.title IS NOT NULL),t.updated_at FROM movies m JOIN media_tracking t ON t.category='movies' AND t.media_id=m.id
UNION ALL
SELECT 'games',m.id,COALESCE(t.title,m.title),COALESCE(t.image,m.poster),COALESCE(t.detail,''),t.status,t.progress_current,t.progress_total,(t.title IS NOT NULL),t.updated_at FROM games m JOIN media_tracking t ON t.category='games' AND t.media_id=m.id
UNION ALL
SELECT 'animes',m.id,COALESCE(t.title,m.title),COALESCE(t.image,m.poster),COALESCE(t.detail,''),t.status,t.progress_current,t.progress_total,(t.title IS NOT NULL),t.updated_at FROM animes m JOIN media_tracking t ON t.category='animes' AND t.media_id=m.id
UNION ALL
SELECT t.category,t.media_id,t.title,COALESCE(t.image,''),COALESCE(t.detail,''),t.status,t.progress_current,t.progress_total,TRUE,t.updated_at
FROM media_tracking t WHERE t.title IS NOT NULL`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTrackedMedia(scanner rowScanner) (TrackedMedia, error) {
	var item TrackedMedia
	var current, total pgtype.Int4
	var updated time.Time
	err := scanner.Scan(&item.Category, &item.MediaID, &item.Title, &item.Image, &item.Detail, &item.Status, &current, &total, &item.IsCustom, &updated)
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
	if item.Category == "movies" && item.Status == "in_progress" {
		item.Status = "waitlist"
	}
	item.UpdatedAt = updated.Format(time.RFC3339)
	return item, nil
}

func (a *App) getTracked(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(), trackedUnionSQL+" ORDER BY 1,3")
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
	image := request.Image
	detail := ""
	var progressTotal *int
	metadataCtx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	switch category {
	case "books":
		metadata := a.searchBook(metadataCtx, request.Title)
		image = firstNonempty(image, metadata.Cover)
		pageCount := ""
		if metadata.Pages > 0 {
			pageCount = strconv.Itoa(metadata.Pages) + " pages"
			pages := metadata.Pages
			progressTotal = &pages
		}
		detail = joinTrackingDetails(metadata.Author, metadata.Year, metadata.Genre, pageCount)
	case "games":
		if metadata, ok := a.searchRawg(metadataCtx, request.Title); ok {
			image = firstNonempty(image, metadata.Poster)
			detail = metadata.Detail
		}
	case "movies":
		if metadata, ok := a.searchMovie(metadataCtx, request.Title); ok {
			image = firstNonempty(image, metadata.Poster)
			detail = joinTrackingDetails(metadata.Year, metadata.Genre, metadata.Director)
		}
	case "animes":
		if episodes, poster, ok := a.searchAnime(metadataCtx, request.Title); ok {
			image = firstNonempty(image, poster)
			if episodes != "" {
				detail = episodes + " episodes"
				if total, err := strconv.Atoi(episodes); err == nil && total > 0 {
					progressTotal = &total
				}
			}
		}
	}
	var randomID [16]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		writeError(w, 500, "Could not create a waitlist item.")
		return
	}
	id := "custom-" + hex.EncodeToString(randomID[:])
	_, err := a.db.Exec(r.Context(), `INSERT INTO media_tracking(category,media_id,title,image,detail,status,progress_total,created_at,updated_at)
VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),'waitlist',$6,NOW(),NOW())`, category, id, request.Title, image, detail, progressTotal)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	a.publishSnapshot(r.Context())
	w.WriteHeader(http.StatusNoContent)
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
	if category == "games" || category == "movies" {
		request.Current = nil
		request.Total = nil
	}
	if request.Current != nil && *request.Current < 0 || request.Total != nil && *request.Total <= 0 || request.Current != nil && request.Total != nil && *request.Current > *request.Total {
		writeError(w, 400, "Progress values must be non-negative and current progress cannot exceed the total.")
		return
	}
	query := `INSERT INTO media_tracking(category,media_id,title,image,status,progress_current,progress_total,started_at,completed_at,updated_at)
SELECT $1,$2,NULL,NULL,$3,$4,$5,CASE WHEN $3='in_progress' THEN NOW() END,CASE WHEN $3='completed' THEN NOW() END,NOW()
WHERE EXISTS(SELECT 1 FROM ` + table + ` WHERE id=$2)
   OR EXISTS(SELECT 1 FROM media_tracking WHERE category=$1 AND media_id=$2 AND title IS NOT NULL)
ON CONFLICT(category,media_id) DO UPDATE SET status=EXCLUDED.status,progress_current=EXCLUDED.progress_current,progress_total=EXCLUDED.progress_total,
title=COALESCE(EXCLUDED.title,media_tracking.title),image=COALESCE(EXCLUDED.image,media_tracking.image),
started_at=CASE WHEN EXCLUDED.status='in_progress' AND media_tracking.started_at IS NULL THEN NOW() ELSE media_tracking.started_at END,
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
	a.publishSnapshot(r.Context())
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
	a.publishSnapshot(r.Context())
	w.WriteHeader(http.StatusNoContent)
}
