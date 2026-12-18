package afterword

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type App struct {
	config           Config
	db               *pgxpool.Pool
	logger           *slog.Logger
	httpClient       *http.Client
	sessionKey       []byte
	igdbTokenMu      sync.Mutex
	igdbToken        string
	igdbTokenExpires time.Time
	snapshotMu       sync.Mutex
	snapshotTimer    *time.Timer
	snapshotInFlight bool
	trackingMetadata chan struct{}
}

func New(ctx context.Context, cfg Config, logger *slog.Logger) (*App, error) {
	db, err := openDatabase(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	seed := cfg.AdminUsername + "\x00" + cfg.AdminPassword + "\x00afterword.admin.session.v1"
	key := sha256.Sum256([]byte(seed))
	return &App{config: cfg, db: db, logger: logger, httpClient: &http.Client{Timeout: 25 * time.Second}, sessionKey: key[:], trackingMetadata: make(chan struct{}, 4)}, nil
}

func (a *App) Close() {
	a.snapshotMu.Lock()
	if a.snapshotTimer != nil {
		a.snapshotTimer.Stop()
		a.snapshotTimer = nil
	}
	a.snapshotMu.Unlock()
	a.db.Close()
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"name": "Afterword API", "status": "online"})
	})
	mux.HandleFunc("POST /api/admin/login", a.login)
	mux.HandleFunc("GET /api/admin/session", a.requireAuth(a.session))
	mux.HandleFunc("POST /api/admin/logout", a.requireAuth(a.logout))
	mux.HandleFunc("GET /api/admin/settings", a.requireAuth(a.getSettings))
	mux.HandleFunc("PUT /api/admin/settings", a.requireAuth(a.saveSettings))
	mux.HandleFunc("PUT /api/favorites/{category}/{id}", a.requireAuth(a.setFavorite))
	mux.HandleFunc("GET /api/tracking", a.getTracked)
	mux.HandleFunc("GET /api/tracking/random/{category}", a.randomTracked)
	mux.HandleFunc("POST /api/tracking/refresh-metadata", a.requireAuth(a.refreshTrackingMetadata))
	mux.HandleFunc("POST /api/tracking/{category}", a.requireAuth(a.createTracked))
	mux.HandleFunc("PUT /api/tracking/{category}/{id}", a.requireAuth(a.saveTracked))
	mux.HandleFunc("DELETE /api/tracking/{category}/{id}", a.requireAuth(a.deleteTracked))
	mux.HandleFunc("GET /api/books", a.getBooks)
	mux.HandleFunc("GET /api/books/{id}", a.getBook)
	mux.HandleFunc("GET /api/books/{id}/cover", a.getBookCover)
	mux.HandleFunc("POST /api/books", a.requireAuth(a.createBook))
	mux.HandleFunc("PUT /api/books/{id}", a.requireAuth(a.updateBook))
	mux.HandleFunc("DELETE /api/books/{id}", a.requireAuth(a.deleteBook))
	mux.HandleFunc("POST /api/books/{id}/cover/refresh", a.requireAuth(a.refreshBookCover))
	mux.HandleFunc("GET /api/games", a.getGames)
	mux.HandleFunc("GET /api/games/{id}", a.getGame)
	mux.HandleFunc("POST /api/games", a.requireAuth(a.createGame))
	mux.HandleFunc("POST /api/games/{id}/metadata/refresh", a.requireAuth(a.refreshGameMetadata))
	mux.HandleFunc("PUT /api/games/{id}", a.requireAuth(a.updateGame))
	mux.HandleFunc("DELETE /api/games/{id}", a.requireAuth(a.deleteGame))
	mux.HandleFunc("GET /api/movies", a.getMovies)
	mux.HandleFunc("GET /api/movies/{id}", a.getMovie)
	mux.HandleFunc("POST /api/movies", a.requireAuth(a.createMovie))
	mux.HandleFunc("PUT /api/movies/{id}", a.requireAuth(a.updateMovie))
	mux.HandleFunc("DELETE /api/movies/{id}", a.requireAuth(a.deleteMovie))
	mux.HandleFunc("GET /api/animes", a.getAnimes)
	mux.HandleFunc("GET /api/animes/{id}", a.getAnime)
	mux.HandleFunc("POST /api/animes", a.requireAuth(a.createAnime))
	mux.HandleFunc("PUT /api/animes/{id}", a.requireAuth(a.updateAnime))
	mux.HandleFunc("DELETE /api/animes/{id}", a.requireAuth(a.deleteAnime))

	if strings.EqualFold(a.config.Environment, "Development") {
		if info, err := os.Stat("wwwroot"); err == nil && info.IsDir() {
			files := http.FileServer(http.Dir("wwwroot"))
			mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/" {
					http.ServeFile(w, r, filepath.Join("wwwroot", "index.html"))
					return
				}
				if r.URL.Path == "/admin" {
					http.ServeFile(w, r, filepath.Join("wwwroot", "admin.html"))
					return
				}
				if r.URL.Path == "/espera" {
					http.ServeFile(w, r, filepath.Join("wwwroot", "espera.html"))
					return
				}
				if r.URL.Path == "/currently" {
					http.ServeFile(w, r, filepath.Join("wwwroot", "currently.html"))
					return
				}
				files.ServeHTTP(w, r)
			}))
		}
	}
	return recoverMiddleware(a.logger, mux)
}

func (a *App) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.validSession(r) {
			writeJSON(w, 401, map[string]string{"message": "Authentication required."})
			return
		}
		next(w, r)
	}
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	userOK := credentialEqual(a.config.AdminUsername, request.Username)
	passOK := credentialEqual(a.config.AdminPassword, request.Password)
	if a.config.AdminUsername == "" || a.config.AdminPassword == "" || !userOK || !passOK {
		writeJSON(w, 401, map[string]string{"message": "Incorrect username or password, or the admin account is not configured."})
		return
	}
	expires := time.Now().Add(8 * time.Hour)
	random := make([]byte, 24)
	if _, err := io.ReadFull(rand.Reader, random); err != nil {
		writeError(w, 500, "Could not create a session.")
		return
	}
	payload := a.config.AdminUsername + "|" + fmt.Sprint(expires.Unix()) + "|" + base64.RawURLEncoding.EncodeToString(random)
	sig := hmac.New(sha256.New, a.sessionKey)
	_, _ = sig.Write([]byte(payload))
	value := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + base64.RawURLEncoding.EncodeToString(sig.Sum(nil))
	http.SetCookie(w, &http.Cookie{Name: "afterword.admin", Value: value, Path: "/", HttpOnly: true, Secure: a.secureCookie(r), SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: int((8 * time.Hour).Seconds())})
	writeJSON(w, 200, map[string]bool{"authenticated": true})
}

func credentialEqual(expected, actual string) bool {
	expectedHash := sha256.Sum256([]byte(expected))
	actualHash := sha256.Sum256([]byte(actual))
	return hmac.Equal(expectedHash[:], actualHash[:])
}

func (a *App) validSession(r *http.Request) bool {
	cookie, err := r.Cookie("afterword.admin")
	if err != nil {
		return false
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 2 {
		return false
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	sig := hmac.New(sha256.New, a.sessionKey)
	_, _ = sig.Write(payloadBytes)
	if !hmac.Equal(sigBytes, sig.Sum(nil)) {
		return false
	}
	fields := strings.Split(string(payloadBytes), "|")
	if len(fields) != 3 || fields[0] != a.config.AdminUsername {
		return false
	}
	var expiry int64
	if _, err := fmt.Sscan(fields[1], &expiry); err != nil || time.Now().Unix() >= expiry {
		return false
	}
	return true
}

func isSecureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
func (a *App) secureCookie(r *http.Request) bool {
	return !strings.EqualFold(a.config.Environment, "Development") || isSecureRequest(r)
}
func (a *App) session(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"authenticated": true, "username": a.config.AdminUsername})
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "afterword.admin", Value: "", Path: "/", HttpOnly: true, Secure: a.secureCookie(r), SameSite: http.SameSiteStrictMode, MaxAge: -1, Expires: time.Unix(1, 0)})
	w.WriteHeader(http.StatusNoContent)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(target); err != nil {
		writeError(w, 400, "Request body is not valid JSON.")
		return false
	}
	return true
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"message": message})
}

func recoverMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				logger.Error("request panic", "path", r.URL.Path, "error", fmt.Sprint(value))
				writeError(w, 500, "An unexpected server error occurred.")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
