package afterword

import (
	"net/http"
)

func (a *App) setFavorite(w http.ResponseWriter, r *http.Request) {
	category, id := r.PathValue("category"), r.PathValue("id")
	table, ok := trackingCategories[category]
	if !ok {
		writeError(w, http.StatusBadRequest, "Unknown media category.")
		return
	}
	var request struct {
		Favorite bool `json:"favorite"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}

	ctx := r.Context()
	tx, err := a.db.Begin(ctx)
	if err != nil {
		a.databaseError(w, err)
		return
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, category); err != nil {
		a.databaseError(w, err)
		return
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM `+table+` WHERE id=$1)`, id).Scan(&exists); err != nil {
		a.databaseError(w, err)
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "Review not found.")
		return
	}
	var configured bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM media_favorite_settings WHERE category=$1)`, category).Scan(&configured); err != nil {
		a.databaseError(w, err)
		return
	}

	shouldPublish := false
	if request.Favorite {
		var alreadyFavorite bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM media_favorites WHERE category=$1 AND media_id=$2)`, category, id).Scan(&alreadyFavorite); err != nil {
			a.databaseError(w, err)
			return
		}
		if !alreadyFavorite {
			var count int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM media_favorites WHERE category=$1`, category).Scan(&count); err != nil {
				a.databaseError(w, err)
				return
			}
			if count >= 4 {
				writeError(w, http.StatusConflict, "Choose up to four favorites in this category.")
				return
			}
			if _, err := tx.Exec(ctx, `INSERT INTO media_favorites(category,media_id) VALUES($1,$2)`, category, id); err != nil {
				a.databaseError(w, err)
				return
			}
			if count == 3 {
				if _, err := tx.Exec(ctx, `INSERT INTO media_favorite_settings(category) VALUES($1) ON CONFLICT DO NOTHING`, category); err != nil {
					a.databaseError(w, err)
					return
				}
				shouldPublish = true
			} else if configured {
				shouldPublish = true
			}
		}
	} else {
		command, err := tx.Exec(ctx, `DELETE FROM media_favorites WHERE category=$1 AND media_id=$2`, category, id)
		if err != nil {
			a.databaseError(w, err)
			return
		}
		shouldPublish = configured && command.RowsAffected() > 0
	}

	if err := tx.Commit(ctx); err != nil {
		a.databaseError(w, err)
		return
	}
	if shouldPublish {
		a.publishSnapshot()
	}
	w.WriteHeader(http.StatusNoContent)
}
