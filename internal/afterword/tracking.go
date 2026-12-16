package afterword

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var trackingCategories = map[string]string{"books": "books", "movies": "movies", "games": "games", "animes": "animes"}
var trackingStatuses = map[string]bool{"waitlist": true, "in_progress": true, "completed": true, "dropped": true}

const trackedUnionSQL = `
SELECT 'books', m.id, m.title, CASE WHEN m.cover_data IS NOT NULL THEN '/api/books/' || m.id || '/cover' ELSE m.cover END,
 t.status,t.progress_current,t.progress_total,t.updated_at
FROM books m JOIN media_tracking t ON t.category='books' AND t.media_id=m.id
UNION ALL
SELECT 'movies',m.id,m.title,m.poster,t.status,t.progress_current,t.progress_total,t.updated_at FROM movies m JOIN media_tracking t ON t.category='movies' AND t.media_id=m.id
UNION ALL
SELECT 'games',m.id,m.title,m.poster,t.status,t.progress_current,t.progress_total,t.updated_at FROM games m JOIN media_tracking t ON t.category='games' AND t.media_id=m.id
UNION ALL
SELECT 'animes',m.id,m.title,m.poster,t.status,t.progress_current,t.progress_total,t.updated_at FROM animes m JOIN media_tracking t ON t.category='animes' AND t.media_id=m.id
ORDER BY 1,3`

func (a *App) getTracked(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.Query(r.Context(), trackedUnionSQL)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	defer rows.Close()
	items := make([]TrackedMedia, 0)
	for rows.Next() {
		var item TrackedMedia
		var current, total pgtype.Int4
		var updated time.Time
		if err := rows.Scan(&item.Category, &item.MediaID, &item.Title, &item.Image, &item.Status, &current, &total, &updated); err != nil {
			a.databaseError(w, err)
			return
		}
		if current.Valid {
			value := int(current.Int32)
			item.ProgressCurrent = &value
		}
		if total.Valid {
			value := int(total.Int32)
			item.ProgressTotal = &value
		}
		item.UpdatedAt = updated.Format(time.RFC3339)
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
	table, ok := trackingCategories[category]
	if !ok {
		writeError(w, 400, "Unknown media category.")
		return
	}
	image := "m.poster"
	if category == "books" {
		image = "CASE WHEN m.cover_data IS NOT NULL THEN '/api/books/' || m.id || '/cover' ELSE m.cover END"
	}
	query := "SELECT $1,m.id,m.title," + image + ",t.status,t.progress_current,t.progress_total,t.updated_at FROM " + table + " m JOIN media_tracking t ON t.category=$1 AND t.media_id=m.id WHERE t.status='waitlist' ORDER BY random() LIMIT 1"
	var item TrackedMedia
	var current, total pgtype.Int4
	var updated time.Time
	err := a.db.QueryRow(r.Context(), query, category).Scan(&item.Category, &item.MediaID, &item.Title, &item.Image, &item.Status, &current, &total, &updated)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		a.databaseError(w, err)
		return
	}
	if current.Valid {
		value := int(current.Int32)
		item.ProgressCurrent = &value
	}
	if total.Valid {
		value := int(total.Int32)
		item.ProgressTotal = &value
	}
	item.UpdatedAt = updated.Format(time.RFC3339)
	writeJSON(w, 200, item)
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
	if request.Current != nil && *request.Current < 0 || request.Total != nil && *request.Total <= 0 || request.Current != nil && request.Total != nil && *request.Current > *request.Total {
		writeError(w, 400, "Progress values must be non-negative and current progress cannot exceed the total.")
		return
	}
	query := `INSERT INTO media_tracking(category,media_id,status,progress_current,progress_total,started_at,completed_at,updated_at)
SELECT $1,$2,$3,$4,$5,CASE WHEN $3='in_progress' THEN NOW() END,CASE WHEN $3='completed' THEN NOW() END,NOW()
WHERE EXISTS(SELECT 1 FROM ` + table + ` WHERE id=$2)
ON CONFLICT(category,media_id) DO UPDATE SET status=EXCLUDED.status,progress_current=EXCLUDED.progress_current,progress_total=EXCLUDED.progress_total,
started_at=CASE WHEN EXCLUDED.status='in_progress' AND media_tracking.started_at IS NULL THEN NOW() ELSE media_tracking.started_at END,
completed_at=CASE WHEN EXCLUDED.status='completed' THEN COALESCE(media_tracking.completed_at,NOW()) ELSE NULL END,updated_at=NOW()`
	command, err := a.db.Exec(r.Context(), query, category, id, request.Status, request.Current, request.Total)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	if command.RowsAffected() == 0 {
		writeError(w, 404, "This media item does not exist in the catalog.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
