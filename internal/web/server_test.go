package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wickford/slackarr/internal/daemon"
	"github.com/wickford/slackarr/internal/desktop"
	"github.com/wickford/slackarr/internal/importws"
	"github.com/wickford/slackarr/internal/slackx"
	"github.com/wickford/slackarr/internal/store"
)

func newTestServer(t *testing.T, cfg Config) (*Server, *store.Store, *int, string) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	st, err := store.Open()
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	reloads := 0
	logFile := filepath.Join(tmp, "daemon.log")
	_ = os.WriteFile(logFile, []byte("2026/01/01 09:00:00 daemon starting\n2026/01/01 09:00:01 [Acme] connected\n"), 0o600)

	srv, err := NewServer(cfg, Dependencies{
		Store:         st,
		DaemonRunning: func() bool { return true },
		DaemonPID:     func() int { return 42 },
		ReadStatus: func() (daemon.Status, error) {
			return daemon.Status{
				Running: true,
				Workspaces: []daemon.WorkspaceStatus{
					{TeamID: "T1", Name: "Acme", Connected: true, TokenValid: true, Status: "connected"},
				},
			}, nil
		},
		ReloadDaemon: func() error {
			reloads++
			return nil
		},
		GetPresence: func(xoxc, xoxd, userID string) (slackx.Presence, error) {
			return slackx.Presence{OK: true, Presence: "active", ConnectionCount: 2}, nil
		},
		SaveWorkspace: func(st *store.Store, f desktop.Found, source string) (importws.Result, error) {
			name := f.Name
			if name == "" {
				name = "Acme"
			}
			ws := store.Workspace{
				Name:   name,
				TeamID: "T1",
				UserID: "U1",
				Xoxc:   f.Xoxc,
				Xoxd:   f.Xoxd,
				Source: source,
				Domain: "acme",
			}
			if err := st.SaveWorkspace(ws); err != nil {
				return importws.Result{}, err
			}
			return importws.Result{Name: name, TeamID: "T1", Added: true}, nil
		},
		LogPath: func() string { return logFile },
		Now:     func() time.Time { return time.Date(2026, 6, 10, 10, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, st, &reloads, logFile
}

func doReq(t *testing.T, h http.Handler, method, path string, body any, cookies []*http.Cookie, withHeader bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "127.0.0.1:12345"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withHeader {
		req.Header.Set("X-Requested-With", "slackarr")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestFailClosedWithoutPassword(t *testing.T) {
	if _, err := NewServer(Config{Addr: ":8787"}, Dependencies{}); err == nil {
		t.Fatal("expected error when password is empty and AllowLockedSetup is false")
	}

	srv, _, _, _ := newTestServer(t, Config{Addr: ":8787", AllowLockedSetup: true})
	h := srv.Handler()

	rec := doReq(t, h, "GET", "/api/auth/status", nil, nil, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var st map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st["configured"] != false {
		t.Fatalf("configured = %v, want false", st["configured"])
	}

	rec = doReq(t, h, "GET", "/api/state", nil, nil, false)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("state without password = %d, want 503", rec.Code)
	}
}

func TestAuthAndRateLimit(t *testing.T) {
	srv, _, _, _ := newTestServer(t, Config{Addr: ":8787", Password: "secret-password"})
	h := srv.Handler()

	// Unauthenticated API access is rejected
	rec := doReq(t, h, "GET", "/api/state", nil, nil, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated state = %d, want 401", rec.Code)
	}

	// Missing CSRF header on login is rejected
	rec = doReq(t, h, "POST", "/api/auth/login", map[string]string{"password": "secret-password"}, nil, false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing header login = %d, want 403", rec.Code)
	}

	// 10 bad logins trigger rate limit on 11th attempt
	for i := 0; i < 10; i++ {
		rec = doReq(t, h, "POST", "/api/auth/login", map[string]string{"password": "wrong"}, nil, true)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i+1, rec.Code)
		}
	}
	rec = doReq(t, h, "POST", "/api/auth/login", map[string]string{"password": "secret-password"}, nil, true)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("11th attempt = %d, want 429", rec.Code)
	}
}

func TestWorkspaceLifecycleAndNoTokenLeak(t *testing.T) {
	srv, _, reloads, _ := newTestServer(t, Config{Addr: ":8787", Password: "secret-password", Version: "test"})
	h := srv.Handler()

	// Login
	rec := doReq(t, h, "POST", "/api/auth/login", map[string]string{"password": "secret-password"}, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected HttpOnly SameSite=Strict cookie, got %+v", cookies)
	}

	// Add workspace
	rec = doReq(t, h, "POST", "/api/workspaces", map[string]string{
		"name": "Acme",
		"xoxc": "xoxc-super-secret-token",
		"xoxd": "xoxd-super-secret-cookie",
	}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("add workspace = %d: %s", rec.Code, rec.Body.String())
	}

	// State must NEVER expose xoxc or xoxd
	rec = doReq(t, h, "GET", "/api/state", nil, cookies, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("state = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "xoxc-super-secret-token") || strings.Contains(body, "xoxd-super-secret-cookie") {
		t.Fatalf("state response leaked secret tokens: %s", body)
	}

	// Favicon is served without authentication
	rec = doReq(t, h, "GET", "/favicon.svg", nil, nil, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<svg") {
		t.Fatalf("favicon.svg = %d: %s", rec.Code, rec.Body.String())
	}

	// Schedule
	rec = doReq(t, h, "POST", "/api/workspaces/T1/schedule", map[string]any{
		"always_on":   false,
		"active_days": []string{"monday", "wednesday", "friday"},
		"start_time":  "09:00",
		"end_time":    "17:30",
	}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("schedule = %d: %s", rec.Code, rec.Body.String())
	}

	// Remove schedule -> switches to ManualOnly (not eligible on its own)
	rec = doReq(t, h, "DELETE", "/api/workspaces/T1/schedule", nil, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete schedule = %d: %s", rec.Code, rec.Body.String())
	}
	ws, ok := srv.deps.Store.Workspace("T1")
	if !ok || ws.Schedule == nil || !ws.Schedule.ManualOnly {
		t.Fatalf("expected ManualOnly schedule after DELETE, got %+v", ws.Schedule)
	}
	now := srv.deps.Now()
	if ws.Eligible(now, "UTC") {
		t.Fatal("ManualOnly workspace must not be eligible without Stay Online")
	}

	// Pause
	rec = doReq(t, h, "POST", "/api/workspaces/T1/pause", map[string]bool{"paused": true}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("pause = %d: %s", rec.Code, rec.Body.String())
	}

	// Stay online override makes ManualOnly eligible, then cancelling returns it to off
	rec = doReq(t, h, "POST", "/api/workspaces/T1/keep-online", map[string]int{"hours": 3}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("keep-online = %d: %s", rec.Code, rec.Body.String())
	}
	ws, _ = srv.deps.Store.Workspace("T1")
	if !ws.Eligible(now, "UTC") {
		t.Fatal("expected workspace to be eligible during Stay Online")
	}
	rec = doReq(t, h, "POST", "/api/workspaces/T1/keep-online", map[string]int{"hours": 0}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel keep-online = %d: %s", rec.Code, rec.Body.String())
	}
	ws, _ = srv.deps.Store.Workspace("T1")
	if ws.Eligible(now, "UTC") {
		t.Fatal("expected ManualOnly workspace to return to off after cancelling Stay Online")
	}

	// Timezone
	rec = doReq(t, h, "POST", "/api/settings/timezone", map[string]string{"timezone": "America/Los_Angeles"}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("timezone = %d: %s", rec.Code, rec.Body.String())
	}

	// Logs
	rec = doReq(t, h, "GET", "/api/logs", nil, cookies, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "daemon starting") {
		t.Fatalf("logs = %d: %s", rec.Code, rec.Body.String())
	}

	// Delete
	rec = doReq(t, h, "DELETE", "/api/workspaces/T1", nil, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body.String())
	}

	if *reloads < 5 {
		t.Fatalf("expected daemon reloads on mutations, got %d", *reloads)
	}

	// Logout invalidates cookie
	rec = doReq(t, h, "POST", "/api/auth/logout", nil, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout = %d", rec.Code)
	}
	rec = doReq(t, h, "GET", "/api/state", nil, cookies, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("state after logout = %d, want 401", rec.Code)
	}
}

func TestNormalizeTokenInputsAndCookieFallback(t *testing.T) {
	// Swapped tokens rejected with clear error
	if _, _, err := normalizeTokenInputs("xoxd-cookie", "xoxc-token"); err == nil || !strings.Contains(err.Error(), "swapped") {
		t.Fatalf("expected swapped error, got %v", err)
	}
	// Strips quotes, d= prefix, and cookie attributes; splits concatenated xoxc tokens
	tokens, d, err := normalizeTokenInputs(`"xoxc-one111xoxc-two222"`, `Cookie: d=xoxd-abc%2Fdef; path=/`)
	if err != nil {
		t.Fatalf("normalizeTokenInputs: %v", err)
	}
	if len(tokens) != 2 || tokens[0] != "xoxc-one111" || tokens[1] != "xoxc-two222" {
		t.Fatalf("tokens = %v, want [xoxc-one111 xoxc-two222]", tokens)
	}
	if d != "xoxd-abc%2Fdef" {
		t.Fatalf("d = %q, want xoxd-abc%%2Fdef", d)
	}

	// URL-decoded xoxd triggers automatic URL-encoded retry
	srv, _, _, _ := newTestServer(t, Config{Addr: ":8787", Password: "secret"})
	var seen []string
	srv.deps.SaveWorkspace = func(st *store.Store, f desktop.Found, source string) (importws.Result, error) {
		seen = append(seen, f.Xoxd)
		if strings.Contains(f.Xoxd, "+") {
			return importws.Result{}, slackx.APIError{Code: "invalid_auth"}
		}
		return importws.Result{Name: "Acme", TeamID: "T1", Added: true}, nil
	}
	res, err := srv.saveWithCookieFallback("Acme", "xoxc-12345", "xoxd-abc+def/ghi==")
	if err != nil {
		t.Fatalf("saveWithCookieFallback: %v", err)
	}
	if res.TeamID != "T1" || len(seen) != 2 || seen[1] != "xoxd-abc%2Bdef%2Fghi%3D%3D" {
		t.Fatalf("unexpected retry sequence: res=%+v seen=%v", res, seen)
	}
}

func TestCalendarAPIAndStatusBadges(t *testing.T) {
	srv, _, reloads, _ := newTestServer(t, Config{Addr: ":8787", Password: "secret-password", Version: "test"})
	h := srv.Handler()

	// Static calendar assets serve cleanly
	for _, asset := range []string{"/calendar.css", "/calendar.js"} {
		rec := doReq(t, h, "GET", asset, nil, nil, false)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("GET %s = %d (len %d)", asset, rec.Code, rec.Body.Len())
		}
	}

	// Login and add workspace (server Now is 2026-06-10 10:00 UTC)
	rec := doReq(t, h, "POST", "/api/auth/login", map[string]string{"password": "secret-password"}, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d", rec.Code)
	}
	cookies := rec.Result().Cookies()

	rec = doReq(t, h, "POST", "/api/workspaces", map[string]string{
		"name": "Acme",
		"xoxc": "xoxc-token-1",
		"xoxd": "xoxd-cookie-1",
	}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("add workspace = %d: %s", rec.Code, rec.Body.String())
	}

	// Reject invalid calendar block
	rec = doReq(t, h, "PUT", "/api/workspaces/T1/calendar", map[string]any{
		"blocks": []map[string]string{
			{"date": "2026-06-10", "start": "14:00", "end": "13:00", "type": "offline"},
		},
	}, cookies, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid range = %d, want 400", rec.Code)
	}

	// Save active offline block covering Now (2026-06-10 10:00 UTC) + future online block
	beforeReloads := *reloads
	rec = doReq(t, h, "PUT", "/api/workspaces/T1/calendar", map[string]any{
		"blocks": []map[string]string{
			{"id": "off-now", "date": "2026-06-10", "start": "09:30", "end": "11:00", "type": "offline", "note": "Dentist"},
			{"id": "on-later", "date": "2026-06-11", "start": "09:00", "end": "17:00", "type": "online"},
		},
	}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT calendar = %d: %s", rec.Code, rec.Body.String())
	}
	if *reloads != beforeReloads+1 {
		t.Fatalf("expected daemon reload after PUT calendar, got %d -> %d", beforeReloads, *reloads)
	}

	// GET calendar returns saved blocks
	rec = doReq(t, h, "GET", "/api/workspaces/T1/calendar", nil, cookies, false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Dentist") {
		t.Fatalf("GET calendar = %d: %s", rec.Code, rec.Body.String())
	}

	// GET /api/state reflects Calendar offline badge, status text, and server_date
	rec = doReq(t, h, "GET", "/api/state", nil, cookies, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET state = %d: %s", rec.Code, rec.Body.String())
	}
	var st struct {
		ServerDate    string         `json:"server_date"`
		ServerMinutes int            `json:"server_minutes"`
		Workspaces    []WorkspaceDTO `json:"workspaces"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	if st.ServerDate != "2026-06-10" || st.ServerMinutes != 600 {
		t.Fatalf("unexpected server clock: date=%q min=%d", st.ServerDate, st.ServerMinutes)
	}
	if len(st.Workspaces) != 1 {
		t.Fatalf("workspaces = %d, want 1", len(st.Workspaces))
	}
	wsDTO := st.Workspaces[0]
	if wsDTO.Badge != "Calendar offline" || wsDTO.BadgeTone != "offline" {
		t.Fatalf("badge = %q/%q, want Calendar offline/offline", wsDTO.Badge, wsDTO.BadgeTone)
	}
	if !strings.Contains(wsDTO.StatusText, "Dentist") || wsDTO.UpcomingCalendarCount != 2 {
		t.Fatalf("unexpected status/count: %q / %d", wsDTO.StatusText, wsDTO.UpcomingCalendarCount)
	}

	// Switch to active online calendar block over ManualOnly
	rec = doReq(t, h, "DELETE", "/api/workspaces/T1/schedule", nil, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE schedule = %d", rec.Code)
	}
	rec = doReq(t, h, "PUT", "/api/workspaces/T1/calendar", map[string]any{
		"blocks": []map[string]string{
			{"id": "on-now", "date": "2026-06-10", "start": "09:00", "end": "17:00", "type": "online", "note": "Sprint"},
		},
	}, cookies, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT calendar online = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, "GET", "/api/state", nil, cookies, false)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.Workspaces[0].Badge != "Calendar online" || !strings.Contains(st.Workspaces[0].StatusText, "Sprint") {
		t.Fatalf("expected Calendar online + Sprint, got %q / %q", st.Workspaces[0].Badge, st.Workspaces[0].StatusText)
	}
}

func TestETagCachingAndDaemonPresenceReuse(t *testing.T) {
	srv, _, _, _ := newTestServer(t, Config{Addr: ":8787", Password: "secret-password", Version: "test"})
	presenceCalls := 0
	srv.deps.GetPresence = func(xoxc, xoxd, userID string) (slackx.Presence, error) {
		presenceCalls++
		return slackx.Presence{OK: true, Presence: "active", ConnectionCount: 3}, nil
	}
	srv.deps.ReadStatus = func() (daemon.Status, error) {
		return daemon.Status{
			Running: true,
			Workspaces: []daemon.WorkspaceStatus{
				{
					TeamID: "T1", Name: "Acme", Connected: true, TokenValid: true, Status: "active",
					Presence: &slackx.Presence{OK: true, Presence: "active", ConnectionCount: 2},
				},
			},
		}, nil
	}
	h := srv.Handler()

	// Asset returns ETag and honours If-None-Match -> 304 Not Modified
	rec := doReq(t, h, "GET", "/calendar.js", nil, nil, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /calendar.js = %d", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header on /calendar.js")
	}
	req304 := httptest.NewRequest("GET", "/calendar.js", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	h.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("expected 304 with empty body, got %d (len %d)", rec304.Code, rec304.Body.Len())
	}

	// Login + add workspace
	rec = doReq(t, h, "POST", "/api/auth/login", map[string]string{"password": "secret-password"}, nil, true)
	cookies := rec.Result().Cookies()
	_ = doReq(t, h, "POST", "/api/workspaces", map[string]string{
		"name": "Acme", "xoxc": "xoxc-tok", "xoxd": "xoxd-cook",
	}, cookies, true)

	// Regular /api/state reuses daemon's live Presence (zero Slack HTTP calls)
	rec = doReq(t, h, "GET", "/api/state", nil, cookies, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/state = %d", rec.Code)
	}
	if presenceCalls != 0 {
		t.Fatalf("expected 0 GetPresence calls when daemon provides live presence, got %d", presenceCalls)
	}

	// Explicit refresh=1 forces a live Slack check
	rec = doReq(t, h, "GET", "/api/state?refresh=1", nil, cookies, false)
	if rec.Code != http.StatusOK || presenceCalls != 1 {
		t.Fatalf("expected refresh=1 to call GetPresence once, code=%d calls=%d", rec.Code, presenceCalls)
	}
}
