package afterword

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

func (a *App) getBooks(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(), `SELECT id,title,author,year,rating,date_read,physical,tags,review,manga,cover_data IS NOT NULL,
EXISTS(SELECT 1 FROM media_favorites WHERE category='books' AND media_id=books.id),
EXISTS(SELECT 1 FROM media_favorite_settings WHERE category='books') FROM books ORDER BY database_id`)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	defer rows.Close()
	items := make([]Book, 0)
	for rows.Next() {
		var b Book
		var hasCover bool
		if err := rows.Scan(&b.ID, &b.Title, &b.Author, &b.Year, &b.Rating, &b.DateRead, &b.Physical, &b.Tags, &b.Review, &b.Manga, &hasCover, &b.Favorite, &b.FavoritesConfigured); err != nil {
			a.databaseError(w, err)
			return
		}
		if b.Tags == nil {
			b.Tags = []string{}
		}
		if hasCover {
			b.Cover = bookCoverURL(b.ID, b.Title)
		}
		items = append(items, b)
	}
	if err := rows.Err(); err != nil {
		a.databaseError(w, err)
		return
	}
	writeJSON(w, 200, items)
}

func (a *App) getBook(w http.ResponseWriter, r *http.Request) {
	b, err := a.findBook(r.Context(), r.PathValue("id"))
	if err != nil {
		if isPGNoRows(err) {
			writeError(w, 404, "Book not found.")
		} else {
			a.databaseError(w, err)
		}
		return
	}
	writeJSON(w, 200, b)
}

func (a *App) findBook(ctx context.Context, id string) (Book, error) {
	var b Book
	var hasCover bool
	err := a.db.QueryRow(ctx, `SELECT id,title,author,year,rating,date_read,physical,tags,review,manga,cover_data IS NOT NULL,
EXISTS(SELECT 1 FROM media_favorites WHERE category='books' AND media_id=books.id),
EXISTS(SELECT 1 FROM media_favorite_settings WHERE category='books') FROM books WHERE id=$1 ORDER BY database_id LIMIT 1`, id).Scan(&b.ID, &b.Title, &b.Author, &b.Year, &b.Rating, &b.DateRead, &b.Physical, &b.Tags, &b.Review, &b.Manga, &hasCover, &b.Favorite, &b.FavoritesConfigured)
	if b.Tags == nil {
		b.Tags = []string{}
	}
	if hasCover {
		b.Cover = bookCoverURL(b.ID, b.Title)
	}
	return b, err
}

func bookCoverURL(id, title string) string {
	return "/api/books/" + url.PathEscape(id) + "/cover?title=" + url.QueryEscape(title)
}

func (a *App) getBookCover(w http.ResponseWriter, r *http.Request) {
	var data []byte
	var contentType string
	err := a.db.QueryRow(r.Context(), `SELECT cover_data,COALESCE(cover_content_type,'image/jpeg') FROM books WHERE id=$1 AND ($2::text IS NULL OR title=$2) AND cover_data IS NOT NULL ORDER BY database_id LIMIT 1`, r.PathValue("id"), nullableString(r.URL.Query().Get("title"))).Scan(&data, &contentType)
	if err != nil {
		if isPGNoRows(err) {
			http.NotFound(w, r)
		} else {
			a.databaseError(w, err)
		}
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(200)
	_, _ = w.Write(data)
}

func (a *App) createBook(w http.ResponseWriter, r *http.Request) {
	var request Book
	if !decodeJSON(w, r, &request) {
		return
	}
	if !validTitleRating(w, request.Title, request.Rating) {
		return
	}
	b := Book{ID: slug(request.Title), Title: strings.TrimSpace(request.Title), Rating: request.Rating, DateRead: request.DateRead, Physical: request.Physical, Manga: request.Manga, Tags: request.Tags, Review: request.Review}
	if b.Tags == nil {
		b.Tags = []string{}
	}
	_, err := a.db.Exec(r.Context(), `INSERT INTO books(id,title,author,year,rating,date_read,physical,tags,review,manga,cover_data,cover_content_type) VALUES($1,$2,'','',$3,$4,$5,$6,$7,$8,NULL,NULL)`, b.ID, b.Title, b.Rating, b.DateRead, b.Physical, b.Tags, b.Review, b.Manga)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	a.publishSnapshot()
	go a.enrichCatalogMetadata("books", b.ID, b.Title, "")
	w.Header().Set("Location", "/api/books/"+url.PathEscape(b.ID))
	writeJSON(w, 201, b)
}

func (a *App) updateBook(w http.ResponseWriter, r *http.Request) {
	var b Book
	if !decodeJSON(w, r, &b) {
		return
	}
	if !validTitleRating(w, b.Title, b.Rating) {
		return
	}
	if b.Tags == nil {
		b.Tags = []string{}
	}
	var oldManga bool
	if err := a.db.QueryRow(r.Context(), `SELECT manga FROM books WHERE id=$1 ORDER BY database_id LIMIT 1`, r.PathValue("id")).Scan(&oldManga); err != nil {
		if isPGNoRows(err) {
			writeError(w, 404, "Book not found.")
		} else {
			a.databaseError(w, err)
		}
		return
	}
	command, err := a.db.Exec(r.Context(), `UPDATE books SET title=$2,rating=$3,date_read=$4,physical=$5,tags=$6,review=$7,manga=$8,
author=CASE WHEN manga<>$8 THEN '' ELSE author END,year=CASE WHEN manga<>$8 THEN '' ELSE year END,
cover=CASE WHEN manga<>$8 THEN '' ELSE cover END,
cover_data=CASE WHEN manga<>$8 THEN NULL ELSE cover_data END,cover_content_type=CASE WHEN manga<>$8 THEN NULL ELSE cover_content_type END
WHERE id=$1`, r.PathValue("id"), b.Title, b.Rating, b.DateRead, b.Physical, b.Tags, b.Review, b.Manga)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	if command.RowsAffected() == 0 {
		writeError(w, 404, "Book not found.")
		return
	}
	a.publishSnapshot()
	if oldManga != b.Manga {
		go a.enrichCatalogMetadata("books", r.PathValue("id"), b.Title, "")
	}
	w.WriteHeader(204)
}
func (a *App) deleteBook(w http.ResponseWriter, r *http.Request) { a.deleteCatalog(w, r, "books") }
func (a *App) refreshBookCover(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Title string `json:"title"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.Title) == "" {
		writeError(w, 400, "Book title is required to search for a cover.")
		return
	}
	book, err := a.findBook(r.Context(), r.PathValue("id"))
	if err != nil {
		if isPGNoRows(err) {
			writeError(w, 404, "Book not found.")
		} else {
			a.databaseError(w, err)
		}
		return
	}
	metadata := a.searchWrittenWork(r.Context(), request.Title, book.Manga)
	if metadata.Cover == "" {
		writeError(w, 404, "The cover source did not return a valid image for this book.")
		return
	}
	data, mime := a.fetchCover(metadata.Cover)
	if len(data) == 0 {
		writeError(w, 404, "The cover source did not return a valid image for this book.")
		return
	}
	command, err := a.db.Exec(r.Context(), `UPDATE books SET cover_data=$3,cover_content_type=$4 WHERE id=$1 AND title=$2 AND cover_data IS NULL`, r.PathValue("id"), request.Title, data, mime)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	if command.RowsAffected() == 0 {
		writeError(w, 404, "The cover source did not return a valid image for this book.")
		return
	}
	a.publishSnapshot()
	writeJSON(w, 200, map[string]bool{"coverUpdated": true})
}

func (a *App) getGames(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(), `SELECT id,title,release_year,link,hours,rating,date_played,owned,review,poster,
EXISTS(SELECT 1 FROM media_favorites WHERE category='games' AND media_id=games.id),
EXISTS(SELECT 1 FROM media_favorite_settings WHERE category='games') FROM games ORDER BY database_id`)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	defer rows.Close()
	items := make([]Game, 0)
	for rows.Next() {
		var x Game
		if err := rows.Scan(&x.ID, &x.Title, &x.ReleaseYear, &x.Link, &x.Hours, &x.Rating, &x.DatePlayed, &x.Owned, &x.Review, &x.Poster, &x.Favorite, &x.FavoritesConfigured); err != nil {
			a.databaseError(w, err)
			return
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		a.databaseError(w, err)
		return
	}
	writeJSON(w, 200, items)
}
func (a *App) getGame(w http.ResponseWriter, r *http.Request) {
	var x Game
	err := a.db.QueryRow(r.Context(), `SELECT id,title,release_year,link,hours,rating,date_played,owned,review,poster,
EXISTS(SELECT 1 FROM media_favorites WHERE category='games' AND media_id=games.id),
EXISTS(SELECT 1 FROM media_favorite_settings WHERE category='games') FROM games WHERE id=$1 ORDER BY database_id LIMIT 1`, r.PathValue("id")).Scan(&x.ID, &x.Title, &x.ReleaseYear, &x.Link, &x.Hours, &x.Rating, &x.DatePlayed, &x.Owned, &x.Review, &x.Poster, &x.Favorite, &x.FavoritesConfigured)
	if err != nil {
		a.notFoundOrDatabase(w, err, "Game not found.")
		return
	}
	writeJSON(w, 200, x)
}
func (a *App) refreshGameMetadata(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var title string
	if err := a.db.QueryRow(r.Context(), `SELECT title FROM games WHERE id=$1 ORDER BY database_id LIMIT 1`, id).Scan(&title); err != nil {
		a.notFoundOrDatabase(w, err, "Game not found.")
		return
	}
	var releaseYear string
	if err := a.db.QueryRow(r.Context(), `SELECT release_year FROM games WHERE id=$1 ORDER BY database_id LIMIT 1`, id).Scan(&releaseYear); err != nil {
		a.notFoundOrDatabase(w, err, "Game not found.")
		return
	}
	metadata, ok := a.searchIGDB(r.Context(), title, releaseYear)
	if !ok {
		writeError(w, http.StatusNotFound, "No matching game metadata was found in IGDB.")
		return
	}
	if _, err := a.db.Exec(r.Context(), `UPDATE games SET poster=$2,link=$3 WHERE id=$1`, id, metadata.Poster, metadata.Link); err != nil {
		a.databaseError(w, err)
		return
	}
	a.publishSnapshot()
	writeJSON(w, http.StatusOK, map[string]bool{"metadataUpdated": true})
}
func (a *App) createGame(w http.ResponseWriter, r *http.Request) {
	var x Game
	if !decodeJSON(w, r, &x) {
		return
	}
	if !validTitleRating(w, x.Title, x.Rating) {
		return
	}
	var yearInTitle string
	x.Title, yearInTitle = parseYear(x.Title)
	if x.ReleaseYear == "" {
		x.ReleaseYear = yearInTitle
	}
	if x.Title == "" {
		writeError(w, http.StatusBadRequest, "Enter a game title.")
		return
	}
	x.ID = slug(x.Title)
	x.Link = ""
	x.Poster = ""
	_, err := a.db.Exec(r.Context(), `INSERT INTO games(id,title,release_year,link,hours,rating,date_played,owned,review,poster) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, x.ID, x.Title, x.ReleaseYear, x.Link, x.Hours, x.Rating, x.DatePlayed, x.Owned, x.Review, x.Poster)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	a.publishSnapshot()
	go a.enrichCatalogMetadata("games", x.ID, x.Title, x.ReleaseYear)
	w.Header().Set("Location", "/api/games/"+url.PathEscape(x.ID))
	writeJSON(w, 201, x)
}
func (a *App) updateGame(w http.ResponseWriter, r *http.Request) {
	var x Game
	if !decodeJSON(w, r, &x) {
		return
	}
	if !validTitleRating(w, x.Title, x.Rating) {
		return
	}
	c, e := a.db.Exec(r.Context(), `UPDATE games SET title=$2,release_year=$3,link=$4,hours=$5,rating=$6,date_played=$7,owned=$8,review=$9,poster=$10 WHERE id=$1`, r.PathValue("id"), x.Title, x.ReleaseYear, x.Link, x.Hours, x.Rating, x.DatePlayed, x.Owned, x.Review, x.Poster)
	if e != nil {
		a.databaseError(w, e)
		return
	}
	if c.RowsAffected() == 0 {
		writeError(w, 404, "Game not found.")
		return
	}
	a.publishSnapshot()
	w.WriteHeader(204)
}
func (a *App) deleteGame(w http.ResponseWriter, r *http.Request) { a.deleteCatalog(w, r, "games") }

func (a *App) getMovies(w http.ResponseWriter, r *http.Request) {
	rows, e := a.db.Query(r.Context(), `SELECT id,title,year,rating,date_watched,cinema,review,poster,
EXISTS(SELECT 1 FROM media_favorites WHERE category='movies' AND media_id=movies.id),
EXISTS(SELECT 1 FROM media_favorite_settings WHERE category='movies') FROM movies ORDER BY database_id`)
	if e != nil {
		a.databaseError(w, e)
		return
	}
	defer rows.Close()
	items := make([]Movie, 0)
	for rows.Next() {
		var x Movie
		if e := rows.Scan(&x.ID, &x.Title, &x.Year, &x.Rating, &x.DateWatched, &x.Cinema, &x.Review, &x.Poster, &x.Favorite, &x.FavoritesConfigured); e != nil {
			a.databaseError(w, e)
			return
		}
		items = append(items, x)
	}
	if e := rows.Err(); e != nil {
		a.databaseError(w, e)
		return
	}
	writeJSON(w, 200, items)
}
func (a *App) getMovie(w http.ResponseWriter, r *http.Request) {
	var x Movie
	e := a.db.QueryRow(r.Context(), `SELECT id,title,year,rating,date_watched,cinema,review,poster,
EXISTS(SELECT 1 FROM media_favorites WHERE category='movies' AND media_id=movies.id),
EXISTS(SELECT 1 FROM media_favorite_settings WHERE category='movies') FROM movies WHERE id=$1 ORDER BY database_id LIMIT 1`, r.PathValue("id")).Scan(&x.ID, &x.Title, &x.Year, &x.Rating, &x.DateWatched, &x.Cinema, &x.Review, &x.Poster, &x.Favorite, &x.FavoritesConfigured)
	if e != nil {
		a.notFoundOrDatabase(w, e, "Movie not found.")
		return
	}
	writeJSON(w, 200, x)
}
func (a *App) createMovie(w http.ResponseWriter, r *http.Request) {
	var x Movie
	if !decodeJSON(w, r, &x) {
		return
	}
	if !validTitleRating(w, x.Title, x.Rating) {
		return
	}
	x.Title = strings.TrimSpace(x.Title)
	x.ID = slug(x.Title)
	x.Year = ""
	x.Poster = ""
	_, e := a.db.Exec(r.Context(), `INSERT INTO movies(id,title,year,rating,date_watched,cinema,review,poster) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, x.ID, x.Title, x.Year, x.Rating, x.DateWatched, x.Cinema, x.Review, x.Poster)
	if e != nil {
		a.databaseError(w, e)
		return
	}
	a.publishSnapshot()
	go a.enrichCatalogMetadata("movies", x.ID, x.Title, "")
	w.Header().Set("Location", "/api/movies/"+url.PathEscape(x.ID))
	writeJSON(w, 201, x)
}
func (a *App) updateMovie(w http.ResponseWriter, r *http.Request) {
	var x Movie
	if !decodeJSON(w, r, &x) {
		return
	}
	if !validTitleRating(w, x.Title, x.Rating) {
		return
	}
	c, e := a.db.Exec(r.Context(), `UPDATE movies SET title=$2,year=$3,rating=$4,date_watched=$5,cinema=$6,review=$7,poster=$8 WHERE id=$1`, r.PathValue("id"), x.Title, x.Year, x.Rating, x.DateWatched, x.Cinema, x.Review, x.Poster)
	if e != nil {
		a.databaseError(w, e)
		return
	}
	if c.RowsAffected() == 0 {
		writeError(w, 404, "Movie not found.")
		return
	}
	a.publishSnapshot()
	w.WriteHeader(204)
}
func (a *App) deleteMovie(w http.ResponseWriter, r *http.Request) { a.deleteCatalog(w, r, "movies") }

func (a *App) getAnimes(w http.ResponseWriter, r *http.Request) {
	rows, e := a.db.Query(r.Context(), `SELECT id,title,episodes,rating,date_watched,anime_type,manga,review,poster,
EXISTS(SELECT 1 FROM media_favorites WHERE category='animes' AND media_id=animes.id),
EXISTS(SELECT 1 FROM media_favorite_settings WHERE category='animes') FROM animes ORDER BY database_id`)
	if e != nil {
		a.databaseError(w, e)
		return
	}
	defer rows.Close()
	items := make([]Anime, 0)
	for rows.Next() {
		var x Anime
		if e := rows.Scan(&x.ID, &x.Title, &x.Episodes, &x.Rating, &x.DateWatched, &x.AnimeType, &x.Manga, &x.Review, &x.Poster, &x.Favorite, &x.FavoritesConfigured); e != nil {
			a.databaseError(w, e)
			return
		}
		items = append(items, x)
	}
	if e := rows.Err(); e != nil {
		a.databaseError(w, e)
		return
	}
	writeJSON(w, 200, items)
}
func (a *App) getAnime(w http.ResponseWriter, r *http.Request) {
	var x Anime
	e := a.db.QueryRow(r.Context(), `SELECT id,title,episodes,rating,date_watched,anime_type,manga,review,poster,
EXISTS(SELECT 1 FROM media_favorites WHERE category='animes' AND media_id=animes.id),
EXISTS(SELECT 1 FROM media_favorite_settings WHERE category='animes') FROM animes WHERE id=$1 ORDER BY database_id LIMIT 1`, r.PathValue("id")).Scan(&x.ID, &x.Title, &x.Episodes, &x.Rating, &x.DateWatched, &x.AnimeType, &x.Manga, &x.Review, &x.Poster, &x.Favorite, &x.FavoritesConfigured)
	if e != nil {
		a.notFoundOrDatabase(w, e, "Anime not found.")
		return
	}
	writeJSON(w, 200, x)
}
func (a *App) createAnime(w http.ResponseWriter, r *http.Request) {
	var x Anime
	if !decodeJSON(w, r, &x) {
		return
	}
	if !validTitleRating(w, x.Title, x.Rating) {
		return
	}
	x.Title = strings.TrimSpace(x.Title)
	x.ID = slug(x.Title)
	x.Episodes = ""
	x.Poster = ""
	_, e := a.db.Exec(r.Context(), `INSERT INTO animes(id,title,episodes,rating,date_watched,anime_type,manga,review,poster) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, x.ID, x.Title, x.Episodes, x.Rating, x.DateWatched, x.AnimeType, x.Manga, x.Review, x.Poster)
	if e != nil {
		a.databaseError(w, e)
		return
	}
	a.publishSnapshot()
	go a.enrichCatalogMetadata("animes", x.ID, x.Title, "")
	w.Header().Set("Location", "/api/animes/"+url.PathEscape(x.ID))
	writeJSON(w, 201, x)
}
func (a *App) updateAnime(w http.ResponseWriter, r *http.Request) {
	var x Anime
	if !decodeJSON(w, r, &x) {
		return
	}
	if !validTitleRating(w, x.Title, x.Rating) {
		return
	}
	c, e := a.db.Exec(r.Context(), `UPDATE animes SET title=$2,episodes=$3,rating=$4,date_watched=$5,anime_type=$6,manga=$7,review=$8,poster=$9 WHERE id=$1`, r.PathValue("id"), x.Title, x.Episodes, x.Rating, x.DateWatched, x.AnimeType, x.Manga, x.Review, x.Poster)
	if e != nil {
		a.databaseError(w, e)
		return
	}
	if c.RowsAffected() == 0 {
		writeError(w, 404, "Anime not found.")
		return
	}
	a.publishSnapshot()
	w.WriteHeader(204)
}
func (a *App) deleteAnime(w http.ResponseWriter, r *http.Request) { a.deleteCatalog(w, r, "animes") }

func (a *App) enrichCatalogMetadata(category, id, title, releaseYear string) {
	if a.trackingMetadata != nil {
		a.trackingMetadata <- struct{}{}
		defer func() { <-a.trackingMetadata }()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var updated bool
	var err error
	switch category {
	case "books":
		var manga bool
		if err := a.db.QueryRow(ctx, `SELECT manga FROM books WHERE id=$1 AND title=$2 ORDER BY database_id LIMIT 1`, id, title).Scan(&manga); err != nil {
			return
		}
		metadata := a.searchWrittenWork(ctx, title, manga)
		cover, contentType := a.fetchCover(metadata.Cover)
		if metadata.Author == "" && metadata.Year == "" && len(cover) == 0 {
			return
		}
		command, execErr := a.db.Exec(ctx, `UPDATE books
SET author=COALESCE(NULLIF($3,''),author),year=COALESCE(NULLIF($4,''),year),cover_data=COALESCE(cover_data,$5),
cover_content_type=CASE WHEN cover_data IS NULL AND $6<>'' THEN $6 ELSE cover_content_type END
WHERE id=$1 AND title=$2 AND manga=$7`, id, title, metadata.Author, metadata.Year, cover, contentType, manga)
		err = execErr
		updated = execErr == nil && command.RowsAffected() > 0
	case "games":
		metadata, ok := a.searchIGDB(ctx, title, releaseYear)
		if !ok {
			return
		}
		command, execErr := a.db.Exec(ctx, `UPDATE games SET poster=CASE WHEN $4<>'' THEN $4 ELSE poster END,link=CASE WHEN $5<>'' THEN $5 ELSE link END
WHERE id=$1 AND title=$2 AND release_year=$3`, id, title, releaseYear, metadata.Poster, metadata.Link)
		err = execErr
		updated = execErr == nil && command.RowsAffected() > 0
	case "movies":
		metadata, ok := a.searchMovie(ctx, title)
		if !ok {
			return
		}
		command, execErr := a.db.Exec(ctx, `UPDATE movies SET title=$3,year=$4,poster=CASE WHEN $5<>'' THEN $5 ELSE poster END
WHERE id=$1 AND title=$2`, id, title, metadata.Title, metadata.Year, metadata.Poster)
		err = execErr
		updated = execErr == nil && command.RowsAffected() > 0
	case "animes":
		episodes, poster, ok := a.searchAnime(ctx, title)
		if !ok {
			return
		}
		command, execErr := a.db.Exec(ctx, `UPDATE animes SET episodes=CASE WHEN $3<>'' THEN $3 ELSE episodes END,poster=CASE WHEN $4<>'' THEN $4 ELSE poster END
WHERE id=$1 AND title=$2`, id, title, episodes, poster)
		err = execErr
		updated = execErr == nil && command.RowsAffected() > 0
	default:
		return
	}
	if err != nil {
		a.logger.Error("catalog metadata enrichment failed", "category", category, "error", err)
		return
	}
	if updated {
		a.publishSnapshot()
	}
}

func (a *App) deleteCatalog(w http.ResponseWriter, r *http.Request, table string) {
	if _, ok := trackingCategories[table]; !ok {
		writeError(w, 400, "Unknown category.")
		return
	}
	tx, e := a.db.Begin(r.Context())
	if e != nil {
		a.databaseError(w, e)
		return
	}
	defer tx.Rollback(r.Context())
	if _, e := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext($1))`, table); e != nil {
		a.databaseError(w, e)
		return
	}
	c, e := tx.Exec(r.Context(), "DELETE FROM "+table+" WHERE id=$1", r.PathValue("id"))
	if e != nil {
		a.databaseError(w, e)
		return
	}
	if c.RowsAffected() == 0 {
		writeError(w, 404, "Media item not found.")
		return
	}
	if _, e := tx.Exec(r.Context(), `DELETE FROM media_favorites WHERE category=$1 AND media_id=$2`, table, r.PathValue("id")); e != nil {
		a.databaseError(w, e)
		return
	}
	if e := tx.Commit(r.Context()); e != nil {
		a.databaseError(w, e)
		return
	}
	a.publishSnapshot()
	w.WriteHeader(204)
}
func (a *App) notFoundOrDatabase(w http.ResponseWriter, err error, message string) {
	if isPGNoRows(err) {
		writeError(w, 404, message)
	} else {
		a.databaseError(w, err)
	}
}
func (a *App) databaseError(w http.ResponseWriter, err error) {
	a.logger.Error("database operation failed", "error", err)
	writeError(w, 500, "Database operation failed.")
}
func isPGNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func validTitleRating(w http.ResponseWriter, title string, rating float64) bool {
	if strings.TrimSpace(title) == "" {
		writeError(w, 400, "Title is required.")
		return false
	}
	if rating < 0 || rating > 5 || isNaN(rating) || isInf(rating) {
		writeError(w, 400, "Rating must be between 0 and 5.")
		return false
	}
	return true
}
func slug(value string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			hyphen = false
		} else if !hyphen {
			b.WriteByte('-')
			hyphen = true
		}
	}
	return strings.Trim(b.String(), "-")
}
func isNaN(value float64) bool { return math.IsNaN(value) }
func isInf(value float64) bool { return math.IsInf(value, 0) }

const snapshotQuietPeriod = time.Minute

func (a *App) publishSnapshot() {
	hook := strings.TrimSpace(a.config.VercelDeployHook)
	if hook == "" {
		a.logger.Warn("static snapshot update skipped; VERCEL_DEPLOY_HOOK is not configured")
		return
	}
	a.snapshotMu.Lock()
	if a.snapshotTimer != nil {
		a.snapshotTimer.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(snapshotQuietPeriod, func() {
		a.runSnapshotPublish(timer)
	})
	a.snapshotTimer = timer
	a.snapshotMu.Unlock()
	a.logger.Info("static snapshot deployment scheduled", "quietPeriod", snapshotQuietPeriod.String())
}

func (a *App) runSnapshotPublish(timer *time.Timer) {
	a.snapshotMu.Lock()
	if a.snapshotTimer != timer {
		a.snapshotMu.Unlock()
		return
	}
	a.snapshotTimer = nil
	if a.snapshotInFlight {
		var retryTimer *time.Timer
		retryTimer = time.AfterFunc(snapshotQuietPeriod, func() {
			a.runSnapshotPublish(retryTimer)
		})
		a.snapshotTimer = retryTimer
		a.snapshotMu.Unlock()
		return
	}
	a.snapshotInFlight = true
	a.snapshotMu.Unlock()

	a.triggerSnapshotDeploy()

	a.snapshotMu.Lock()
	a.snapshotInFlight = false
	a.snapshotMu.Unlock()
}

func (a *App) triggerSnapshotDeploy() {
	hook := strings.TrimSpace(a.config.VercelDeployHook)
	if hook == "" {
		a.logger.Warn("static snapshot update skipped; VERCEL_DEPLOY_HOOK is not configured")
		return
	}
	u, err := url.Parse(hook)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		a.logger.Error("invalid VERCEL_DEPLOY_HOOK; snapshot not triggered")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, nil)
	if err != nil {
		return
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		a.logger.Error("could not trigger catalog snapshot deploy", "errorType", fmt.Sprintf("%T", err))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		a.logger.Error("Vercel rejected snapshot deployment", "status", resp.StatusCode, "response", strings.TrimSpace(string(body)))
		return
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var result struct {
		Job struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"job"`
	}
	if readErr != nil || json.Unmarshal(body, &result) != nil || result.Job.ID == "" {
		responseHost := ""
		if resp.Request != nil && resp.Request.URL != nil {
			responseHost = resp.Request.URL.Host
		}
		a.logger.Error("Vercel returned success without a deployment job ID", "status", resp.StatusCode, "responseHost", responseHost, "contentType", resp.Header.Get("Content-Type"))
		return
	}
	a.logger.Info("Vercel accepted the static snapshot deployment request", "status", resp.StatusCode, "deploymentJobID", result.Job.ID, "deploymentJobState", result.Job.State)
}
