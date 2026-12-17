package afterword

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

var keyNames = map[string]bool{"GoogleBooksApiKey": true, "TmdbApiKey": true, "RawgApiKey": true, "IgdbClientId": true, "IgdbClientSecret": true}

func (a *App) encryptionKey() ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(a.config.EncryptionKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("APP_SETTINGS_ENCRYPTION_KEY must be Base64 for 32 bytes")
	}
	return key, nil
}
func (a *App) externalKey(ctx context.Context, name string) (string, error) {
	var cipherText, nonce, tag []byte
	err := a.db.QueryRow(ctx, `SELECT encrypted_value,nonce,authentication_tag FROM app_secrets WHERE name=$1`, name).Scan(&cipherText, &nonce, &tag)
	if err == nil {
		key, e := a.encryptionKey()
		if e != nil {
			return "", e
		}
		block, e := aes.NewCipher(key)
		if e != nil {
			return "", e
		}
		gcm, e := cipher.NewGCM(block)
		if e != nil {
			return "", e
		}
		plain, e := gcm.Open(nil, nonce, append(cipherText, tag...), nil)
		if e != nil {
			return "", errors.New("could not decrypt a stored external API key")
		}
		return string(plain), nil
	}
	if !isPGNoRows(err) {
		return "", err
	}
	return a.config.ExternalAPIKeys[name], nil
}
func (a *App) saveExternalKey(ctx context.Context, name, value string) error {
	if !keyNames[name] {
		return errors.New("unknown API key")
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	key, err := a.encryptionKey()
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	sealed := gcm.Seal(nil, nonce, []byte(value), nil)
	tagStart := len(sealed) - gcm.Overhead()
	cipherText, tag := sealed[:tagStart], sealed[tagStart:]
	_, err = a.db.Exec(ctx, `INSERT INTO app_secrets(name,encrypted_value,nonce,authentication_tag) VALUES($1,$2,$3,$4) ON CONFLICT(name) DO UPDATE SET encrypted_value=EXCLUDED.encrypted_value,nonce=EXCLUDED.nonce,authentication_tag=EXCLUDED.authentication_tag,updated_at=NOW()`, name, cipherText, nonce, tag)
	if err == nil && (name == "IgdbClientId" || name == "IgdbClientSecret") {
		a.igdbTokenMu.Lock()
		a.igdbToken = ""
		a.igdbTokenExpires = time.Time{}
		a.igdbTokenMu.Unlock()
	}
	return err
}

func (a *App) getSettings(w http.ResponseWriter, r *http.Request) {
	google, e1 := a.externalKey(r.Context(), "GoogleBooksApiKey")
	tmdb, e2 := a.externalKey(r.Context(), "TmdbApiKey")
	igdbClientID, e3 := a.externalKey(r.Context(), "IgdbClientId")
	igdbClientSecret, e4 := a.externalKey(r.Context(), "IgdbClientSecret")
	if e := firstError(e1, e2, e3, e4); e != nil {
		a.logger.Error("API key settings unavailable", "error", e)
		writeError(w, 503, "API key settings are unavailable. Check APP_SETTINGS_ENCRYPTION_KEY.")
		return
	}
	writeJSON(w, 200, map[string]bool{"googleBooksApiKeyConfigured": google != "", "tmdbApiKeyConfigured": tmdb != "", "igdbClientIdConfigured": igdbClientID != "", "igdbClientSecretConfigured": igdbClientSecret != ""})
}
func (a *App) saveSettings(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Google           string `json:"googleBooksApiKey"`
		Tmdb             string `json:"tmdbApiKey"`
		IgdbClientID     string `json:"igdbClientId"`
		IgdbClientSecret string `json:"igdbClientSecret"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	for name, value := range map[string]string{"GoogleBooksApiKey": request.Google, "TmdbApiKey": request.Tmdb, "IgdbClientId": request.IgdbClientID, "IgdbClientSecret": request.IgdbClientSecret} {
		if err := a.saveExternalKey(r.Context(), name, value); err != nil {
			a.logger.Error("could not save API key", "name", name, "error", err)
			writeError(w, 503, "Could not encrypt and save API keys. Check APP_SETTINGS_ENCRYPTION_KEY.")
			return
		}
	}
	a.getSettings(w, r)
}
func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
