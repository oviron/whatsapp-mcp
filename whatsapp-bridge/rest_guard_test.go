package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func guardedMux() *http.ServeMux {
	mux := http.NewServeMux()
	ok := func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		}
	}
	for _, p := range []string{"/api/send", "/api/messages", "/qr"} {
		mux.HandleFunc(p, ok)
	}
	return mux
}

func guardCode(h http.Handler, path, host, origin, auth, body string) int {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// Without a token the loopback API must refuse what a web page can send: a cross-site POST carries Origin,
// a DNS-rebinding page carries its own Host.
func TestAPIGuardWithoutTokenRefusesBrowserRequests(t *testing.T) {
	h := apiGuard("", "127.0.0.1", 8080, false, guardedMux())
	cases := []struct {
		host, origin string
		want         int
	}{
		{"127.0.0.1:8080", "", 200},
		{"localhost:8080", "", 200},
		{"[::1]:8080", "", 200},
		{"127.0.0.1:8080", "https://evil.example", 403},
		{"127.0.0.1:8080", "null", 403},
		{"rebind.evil.example:8080", "", 403},
		{"127.0.0.1:9999", "", 403},
	}
	for _, c := range cases {
		if got := guardCode(h, "/api/send", c.host, c.origin, "", "{}"); got != c.want {
			t.Errorf("host=%s origin=%q: got %d want %d", c.host, c.origin, got, c.want)
		}
	}
	if got := guardCode(h, "/qr", "rebind.evil.example", "https://evil.example", "", ""); got != 200 {
		t.Errorf("/qr is outside /api and stays open: got %d", got)
	}
}

// A cross-site GET (<img src>, a link) need not carry Origin; Sec-Fetch-Site still names it.
func TestAPIGuardWithoutTokenRefusesCrossSiteFetch(t *testing.T) {
	h := apiGuard("", "127.0.0.1", 8080, false, guardedMux())
	for site, want := range map[string]int{"": 200, "none": 200, "same-origin": 200, "same-site": 403, "cross-site": 403} {
		req := httptest.NewRequest(http.MethodGet, "/api/messages", nil)
		req.Host = "127.0.0.1:8080"
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Sec-Fetch-Site=%q: got %d want %d", site, rec.Code, want)
		}
	}
}

func TestAPIGuardTokenIsTheWholeCheck(t *testing.T) {
	h := apiGuard("s3cret", "100.64.0.1", 8080, false, guardedMux())
	if got := guardCode(h, "/api/send", "bridge:8080", "", "Bearer s3cret", "{}"); got != 200 {
		t.Errorf("right token from a non-loopback host: got %d", got)
	}
	for _, auth := range []string{"", "Bearer s3cre", "Bearer s3cret ", "s3cret"} {
		if got := guardCode(h, "/api/send", "100.64.0.1:8080", "", auth, "{}"); got != 401 {
			t.Errorf("auth %q: got %d want 401", auth, got)
		}
	}
}

func TestAPIGuardReadOnlyRefusesWrites(t *testing.T) {
	h := apiGuard("", "127.0.0.1", 8080, true, guardedMux())
	if got := guardCode(h, "/api/send", "127.0.0.1:8080", "", "", "{}"); got != 403 {
		t.Errorf("send in read-only mode: got %d want 403", got)
	}
	if got := guardCode(h, "/api/messages", "127.0.0.1:8080", "", "", "{}"); got != 200 {
		t.Errorf("messages in read-only mode: got %d want 200", got)
	}
}

// Handlers decode JSON straight from the body, so an oversized one is refused before any handler reads it.
func TestAPIGuardCapsTheBody(t *testing.T) {
	var decoded bool
	mux := http.NewServeMux()
	mux.HandleFunc("/api/send", func(w http.ResponseWriter, r *http.Request) {
		var req SendMessageRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid request format", http.StatusBadRequest)
			return
		}
		decoded = true
	})
	h := apiGuard("", "127.0.0.1", 8080, false, mux)
	body := `{"recipient":"111","message":"` + strings.Repeat("x", maxAPIBody) + `"}`
	if got := guardCode(h, "/api/send", "127.0.0.1:8080", "", "", body); got != http.StatusRequestEntityTooLarge || decoded {
		t.Errorf("oversized body: got %d (decoded=%v), want 413 without decoding", got, decoded)
	}
	if got := guardCode(h, "/api/send", "127.0.0.1:8080", "", "", `{"recipient":"111","message":"hi"}`); got != 200 || !decoded {
		t.Errorf("normal body: got %d (decoded=%v)", got, decoded)
	}
}

func TestAPIGuardDefaultPortHostHasNoPort(t *testing.T) {
	h := apiGuard("", "127.0.0.1", 80, false, guardedMux())
	for _, host := range []string{"localhost", "127.0.0.1", "[::1]", "localhost:80"} {
		if got := guardCode(h, "/api/messages", host, "", "", "{}"); got != 200 {
			t.Errorf("host %s on port 80: got %d", host, got)
		}
	}
	if got := guardCode(h, "/api/messages", "evil.example", "", "", "{}"); got != 403 {
		t.Errorf("foreign host on port 80: got %d", got)
	}
}

// Every read route in the read-only list must exist, so a renamed route cannot silently fall out of it.
func TestReadOnlyRoutesExist(t *testing.T) {
	src, err := readGoSources()
	if err != nil {
		t.Fatal(err)
	}
	for path := range readOnlyAPI {
		if !strings.Contains(src, `HandleFunc("`+path+`"`) {
			t.Errorf("read-only route %s is not registered anywhere", path)
		}
	}
}

// The panel's read-only mode and API_READONLY keep separate lists; waiting for messages is a read in both.
func TestReadOnlyAPIAllowsEventRoutes(t *testing.T) {
	for _, path := range []string{"/api/events/wait", "/api/events/stream"} {
		if !readOnlyAPI[path] || !readOnlyAllowed[path] {
			t.Errorf("%s must stay available in read-only mode", path)
		}
	}
}

func readGoSources() (string, error) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		b.Write(data)
	}
	return b.String(), nil
}
