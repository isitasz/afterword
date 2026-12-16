package afterword

import (
	"crypto/sha256"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSlugAndTitleScore(t *testing.T) {
	if got := slug("  O Livro: Ação & Magia! "); got != "o-livro-ação-magia" {
		t.Fatalf("slug() = %q", got)
	}
	if got := titleScore("O Senhor dos Anéis", "O SENHOR DOS ANEIS"); got != 1 {
		t.Fatalf("normalized exact title score = %v, want 1", got)
	}
	if titleScore("Dune Messiah", "Dune Messiah (1980)") < .7 {
		t.Fatal("expected overlapping title to meet the metadata match threshold")
	}
}

func TestParseYear(t *testing.T) {
	for input, expected := range map[string][2]string{
		"Dune (1984)": {"Dune", "1984"},
		"Dune 1984":   {"Dune", "1984"},
		"Dune":        {"Dune", ""},
	} {
		gotTitle, gotYear := parseYear(input)
		if gotTitle != expected[0] || gotYear != expected[1] {
			t.Errorf("parseYear(%q) = (%q, %q), want (%q, %q)", input, gotTitle, gotYear, expected[0], expected[1])
		}
	}
}

func TestNormalizeDatabaseURLEnforcesTLSForNeonURI(t *testing.T) {
	got, err := normalizeDatabaseURL("postgresql://user:pass@host/db?channel_binding=require")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "sslmode=require") || !strings.Contains(got, "channel_binding=require") {
		t.Fatalf("normalized URL lost required connection settings: %q", got)
	}
	regular := "Host=localhost;Database=afterword;Username=dev;Password=dev"
	got, err = normalizeDatabaseURL(regular)
	if err != nil || got != regular {
		t.Fatalf("regular Npgsql-style connection string changed: %q, %v", got, err)
	}
}

func TestLoginCreatesSignedSameSiteCookie(t *testing.T) {
	config := Config{AdminUsername: "admin", AdminPassword: "test-password"}
	key := sha256.Sum256([]byte(config.AdminUsername + "\x00" + config.AdminPassword + "\x00afterword.admin.session.v1"))
	app := &App{config: config, sessionKey: key[:], logger: slog.Default()}
	request := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(`{"username":"admin","password":"test-password"}`))
	request.Header.Set("X-Forwarded-Proto", "https")
	response := httptest.NewRecorder()
	app.login(response, request)
	if response.Code != 200 {
		t.Fatalf("login status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != "afterword.admin" || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected session cookie attributes: %#v", cookie)
	}
	sessionRequest := httptest.NewRequest("GET", "/api/admin/session", nil)
	sessionRequest.AddCookie(cookie)
	if !app.validSession(sessionRequest) {
		t.Fatal("newly issued session cookie did not validate")
	}
}

func TestLoginRejectsWrongPassword(t *testing.T) {
	config := Config{AdminUsername: "admin", AdminPassword: "test-password"}
	key := sha256.Sum256([]byte(config.AdminUsername + "\x00" + config.AdminPassword + "\x00afterword.admin.session.v1"))
	app := &App{config: config, sessionKey: key[:], logger: slog.Default()}
	request := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
	response := httptest.NewRecorder()
	app.login(response, request)
	if response.Code != 401 || len(response.Result().Cookies()) != 0 {
		t.Fatalf("wrong password result = %d, cookies %d; want 401 and no cookie", response.Code, len(response.Result().Cookies()))
	}
}
