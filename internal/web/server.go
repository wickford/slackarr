package web

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/wickford/slackarr/internal/bootstrap"
	"github.com/wickford/slackarr/internal/daemon"
	"github.com/wickford/slackarr/internal/desktop"
	"github.com/wickford/slackarr/internal/importws"
	"github.com/wickford/slackarr/internal/paths"
	"github.com/wickford/slackarr/internal/schedule"
	"github.com/wickford/slackarr/internal/slackx"
	"github.com/wickford/slackarr/internal/store"
)

//go:embed static/index.html static/favicon.svg static/calendar.css static/calendar.js
var staticFS embed.FS

const (
	DefaultAddr    = ":8787"
	sessionCookie  = "slackarr_session"
	sessionTTL     = 7 * 24 * time.Hour
	presenceTTL    = 30 * time.Second
	maxRequestBody = 256 << 10
	maxLogBytes    = 128 << 10
	maxLogLines    = 250
)

// Config controls how the Web UI HTTP server runs.
type Config struct {
	Addr     string
	Password string
	Version  string
	// AllowLockedSetup keeps the HTTP listener up in a fail-closed state when
	// Password is empty (used in Docker so the user sees setup instructions on
	// the port instead of a silent crash loop). API routes remain blocked.
	AllowLockedSetup bool
}

// Dependencies allows tests to swap out runtime hooks without touching Slack
// or a live daemon socket.
type Dependencies struct {
	Store         *store.Store
	DaemonRunning func() bool
	DaemonPID     func() int
	ReadStatus    func() (daemon.Status, error)
	ReloadDaemon  func() error
	GetPresence   func(xoxc, xoxd, userID string) (slackx.Presence, error)
	SaveWorkspace func(st *store.Store, f desktop.Found, source string) (importws.Result, error)
	LogPath       func() string
	Now           func() time.Time
}

type Server struct {
	cfg  Config
	deps Dependencies

	passwordHash [32]byte
	configured   bool

	sessMu   sync.Mutex
	sessions map[string]time.Time

	rateMu   sync.Mutex
	attempts map[string][]time.Time

	presMu   sync.Mutex
	presence map[string]cachedPresence
}

type cachedPresence struct {
	value slackx.Presence
	at    time.Time
}

func NewServer(cfg Config, deps Dependencies) (*Server, error) {
	if cfg.Addr == "" {
		cfg.Addr = DefaultAddr
	}
	if deps.Store == nil {
		st, err := store.Open()
		if err != nil {
			return nil, err
		}
		deps.Store = st
	}
	if deps.DaemonRunning == nil {
		deps.DaemonRunning = daemon.Running
	}
	if deps.DaemonPID == nil {
		deps.DaemonPID = daemon.PID
	}
	if deps.ReadStatus == nil {
		deps.ReadStatus = daemon.ReadStatus
	}
	if deps.ReloadDaemon == nil {
		deps.ReloadDaemon = daemon.Reload
	}
	if deps.GetPresence == nil {
		deps.GetPresence = slackx.GetPresence
	}
	if deps.SaveWorkspace == nil {
		deps.SaveWorkspace = importws.Save
	}
	if deps.LogPath == nil {
		deps.LogPath = paths.DaemonLog
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}

	pw := strings.TrimSpace(cfg.Password)
	if pw == "" && !cfg.AllowLockedSetup {
		return nil, errors.New("SLACKARR_WEB_PASSWORD must be set to start the web UI")
	}

	s := &Server{
		cfg:        cfg,
		deps:       deps,
		configured: pw != "",
		sessions:   make(map[string]time.Time),
		attempts:   make(map[string][]time.Time),
		presence:   make(map[string]cachedPresence),
	}
	if s.configured {
		s.passwordHash = sha256.Sum256([]byte(pw))
	}
	return s, nil
}

// ListenAndServe runs the HTTP server until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.cfg.Addr, err)
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return <-errCh
	case err := <-errCh:
		return err
	}
}

// Handler builds the HTTP router with security headers applied to every response.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /favicon.svg", s.handleFavicon)
	mux.HandleFunc("GET /favicon.ico", s.handleFavicon)
	mux.HandleFunc("GET /calendar.css", s.handleStaticAsset("static/calendar.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /calendar.js", s.handleStaticAsset("static/calendar.js", "application/javascript; charset=utf-8"))
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleLogout)

	mux.HandleFunc("GET /api/state", s.requireAuth(s.handleState))
	mux.HandleFunc("POST /api/workspaces", s.requireAuth(s.handleAddWorkspace))
	mux.HandleFunc("POST /api/workspaces/pause-all", s.requireAuth(s.handlePauseAll))
	mux.HandleFunc("POST /api/workspaces/{teamID}/pause", s.requireAuth(s.handlePauseWorkspace))
	mux.HandleFunc("POST /api/workspaces/{teamID}/schedule", s.requireAuth(s.handleScheduleWorkspace))
	mux.HandleFunc("DELETE /api/workspaces/{teamID}/schedule", s.requireAuth(s.handleRemoveScheduleWorkspace))
	mux.HandleFunc("GET /api/workspaces/{teamID}/calendar", s.requireAuth(s.handleGetCalendar))
	mux.HandleFunc("PUT /api/workspaces/{teamID}/calendar", s.requireAuth(s.handleSaveCalendar))
	mux.HandleFunc("POST /api/workspaces/{teamID}/keep-online", s.requireAuth(s.handleKeepOnlineWorkspace))
	mux.HandleFunc("DELETE /api/workspaces/{teamID}", s.requireAuth(s.handleDeleteWorkspace))
	mux.HandleFunc("POST /api/settings/timezone", s.requireAuth(s.handleSetTimezone))
	mux.HandleFunc("POST /api/daemon/reload", s.requireAuth(s.handleDaemonReload))
	mux.HandleFunc("GET /api/logs", s.requireAuth(s.handleLogs))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "missing UI bundle", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) handleStaticAsset(path, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := staticFS.ReadFile(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	}
}

func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	data, err := staticFS.ReadFile("static/favicon.svg")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":    s.configured,
		"authenticated": s.configured && s.isAuthenticated(r),
		"version":       s.cfg.Version,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.configured {
		writeError(w, http.StatusServiceUnavailable, "Web UI password is not configured. Set SLACKARR_WEB_PASSWORD and restart.")
		return
	}
	if !s.checkCSRFHeader(r) {
		writeError(w, http.StatusForbidden, "missing request header")
		return
	}
	ip := clientIP(r)
	if !s.allowLoginAttempt(ip) {
		writeError(w, http.StatusTooManyRequests, "too many login attempts, wait a few minutes and try again")
		return
	}

	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	gotHash := sha256.Sum256([]byte(strings.TrimSpace(req.Password)))
	if subtle.ConstantTimeCompare(gotHash[:], s.passwordHash[:]) != 1 {
		s.recordLoginFailure(ip)
		writeError(w, http.StatusUnauthorized, "incorrect password")
		return
	}

	token, err := s.createSession()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		MaxAge:   int(sessionTTL.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRFHeader(r) {
		writeError(w, http.StatusForbidden, "missing request header")
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		s.deleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.configured {
			writeError(w, http.StatusServiceUnavailable, "Web UI password is not configured. Set SLACKARR_WEB_PASSWORD and restart.")
			return
		}
		if !s.isAuthenticated(r) {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.checkCSRFHeader(r) {
			writeError(w, http.StatusForbidden, "missing request header")
			return
		}
		next(w, r)
	}
}

func (s *Server) checkCSRFHeader(r *http.Request) bool {
	return r.Header.Get("X-Requested-With") == "slackarr"
}

func (s *Server) isAuthenticated(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return false
	}
	now := s.deps.Now()
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	exp, ok := s.sessions[c.Value]
	if !ok || now.After(exp) {
		delete(s.sessions, c.Value)
		return false
	}
	// Sliding window renewal while actively used
	s.sessions[c.Value] = now.Add(sessionTTL)
	return true
}

func (s *Server) createSession() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	now := s.deps.Now()
	s.sessMu.Lock()
	defer s.sessMu.Unlock()
	for k, exp := range s.sessions {
		if now.After(exp) {
			delete(s.sessions, k)
		}
	}
	s.sessions[token] = now.Add(sessionTTL)
	return token, nil
}

func (s *Server) deleteSession(token string) {
	s.sessMu.Lock()
	delete(s.sessions, token)
	s.sessMu.Unlock()
}

func (s *Server) allowLoginAttempt(ip string) bool {
	now := s.deps.Now()
	cutoff := now.Add(-5 * time.Minute)
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	kept := s.attempts[ip][:0]
	for _, t := range s.attempts[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(s.attempts, ip)
		return true
	}
	s.attempts[ip] = kept
	return len(kept) < 10
}

func (s *Server) recordLoginFailure(ip string) {
	now := s.deps.Now()
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	s.attempts[ip] = append(s.attempts[ip], now)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil || host == "" {
		return r.RemoteAddr
	}
	return host
}

// WorkspaceDTO intentionally omits Xoxc and Xoxd so tokens never leave the server.
type WorkspaceDTO struct {
	TeamID                string                   `json:"team_id"`
	Name                  string                   `json:"name"`
	UserID                string                   `json:"user_id"`
	Domain                string                   `json:"domain,omitempty"`
	Source                string                   `json:"source,omitempty"`
	UserInfo              *store.UserInfo          `json:"user_info,omitempty"`
	Paused                bool                     `json:"paused"`
	ManualOnly            bool                     `json:"manual_only"`
	TokenInvalid          bool                     `json:"token_invalid"`
	KeepOnlineActive      bool                     `json:"keep_online_active"`
	KeepOnlineUntil       string                   `json:"keep_online_until,omitempty"`
	Schedule              *schedule.Window         `json:"schedule,omitempty"`
	ScheduleLabel         string                   `json:"schedule_label"`
	Calendar              []schedule.CalendarBlock `json:"calendar"`
	ActiveCalendarBlock   *schedule.CalendarBlock  `json:"active_calendar_block,omitempty"`
	UpcomingCalendarCount int                      `json:"upcoming_calendar_count"`
	Badge                 string                   `json:"badge"`
	BadgeTone             string                   `json:"badge_tone"`
	StatusText            string                   `json:"status_text"`
	Connected             bool                     `json:"connected"`
	Presence              string                   `json:"presence"`
	ConnectionCount       int                      `json:"connection_count"`
	LastActivity          int64                    `json:"last_activity,omitempty"`
	ManualAway            bool                     `json:"manual_away,omitempty"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	forceRefresh := r.URL.Query().Get("refresh") == "1"
	cfg, err := s.deps.Store.Config()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read config: "+err.Error())
		return
	}
	tz := cfg.Timezone
	if tz == "" {
		tz = schedule.DetectTimezone()
	}
	list, err := s.deps.Store.Workspaces()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read workspaces: "+err.Error())
		return
	}

	daemonRunning := s.deps.DaemonRunning()
	snap, _ := s.deps.ReadStatus()
	byTeam := make(map[string]daemon.WorkspaceStatus, len(snap.Workspaces))
	for _, d := range snap.Workspaces {
		byTeam[d.TeamID] = d
	}

	now := s.deps.Now()
	presMap := s.fetchPresenceAll(list, forceRefresh)

	items := make([]WorkspaceDTO, 0, len(list))
	connectedCount := 0
	for _, ws := range list {
		dws := byTeam[ws.TeamID]
		pres := presMap[ws.TeamID]
		if dws.Connected {
			connectedCount++
		}
		badge, tone := computeBadge(ws, dws, now, tz)
		statusText := computeStatusText(ws, dws, pres, now, tz, daemonRunning)
		cal := ws.Calendar
		if cal == nil {
			cal = []schedule.CalendarBlock{}
		}
		activeBlk, _ := schedule.EvaluateCalendar(ws.Calendar, now, tz)
		upcoming := schedule.CountUpcomingBlocks(ws.Calendar, now, tz)
		items = append(items, WorkspaceDTO{
			TeamID:                ws.TeamID,
			Name:                  ws.Name,
			UserID:                ws.UserID,
			Domain:                ws.Domain,
			Source:                ws.Source,
			UserInfo:              ws.UserInfo,
			Paused:                ws.Paused,
			ManualOnly:            ws.Schedule != nil && ws.Schedule.ManualOnly,
			TokenInvalid:          ws.TokenInvalid || (!dws.TokenValid && dws.TeamID != ""),
			KeepOnlineActive:      ws.KeepOnlineActive(now),
			KeepOnlineUntil:       ws.KeepOnlineUntil,
			Schedule:              ws.Schedule,
			ScheduleLabel:         schedule.Format(ws.Schedule),
			Calendar:              cal,
			ActiveCalendarBlock:   activeBlk,
			UpcomingCalendarCount: upcoming,
			Badge:                 badge,
			BadgeTone:             tone,
			StatusText:            statusText,
			Connected:             dws.Connected,
			Presence:              pres.Presence,
			ConnectionCount:       pres.ConnectionCount,
			LastActivity:          pres.LastActivity,
			ManualAway:            pres.ManualAway,
		})
	}

	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	localNow := now.In(loc)
	serverClock := localNow.Format("3:04 PM")

	writeJSON(w, http.StatusOK, map[string]any{
		"version":         s.cfg.Version,
		"daemon_running":  daemonRunning && snap.Running,
		"daemon_pid":      s.deps.DaemonPID(),
		"connected_count": connectedCount,
		"timezone":        tz,
		"server_time":     serverClock,
		"server_date":     localNow.Format("2006-01-02"),
		"server_minutes":  localNow.Hour()*60 + localNow.Minute(),
		"chrome_snippet":  bootstrap.ChromeSnippet,
		"workspaces":      items,
	})
}

func (s *Server) fetchPresenceAll(list []store.Workspace, force bool) map[string]slackx.Presence {
	out := make(map[string]slackx.Presence, len(list))
	now := s.deps.Now()

	var toFetch []store.Workspace
	s.presMu.Lock()
	for _, ws := range list {
		if ws.TokenInvalid || ws.Xoxc == "" || ws.Xoxd == "" {
			continue
		}
		if !force {
			if c, ok := s.presence[ws.TeamID]; ok && now.Sub(c.at) < presenceTTL {
				out[ws.TeamID] = c.value
				continue
			}
		}
		toFetch = append(toFetch, ws)
	}
	s.presMu.Unlock()

	if len(toFetch) == 0 {
		return out
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, ws := range toFetch {
		ws := ws
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := s.deps.GetPresence(ws.Xoxc, ws.Xoxd, ws.UserID)
			if err != nil {
				if api, ok := err.(slackx.APIError); ok && slackx.TokenDead(api.Code) {
					p = slackx.Presence{Presence: "invalid"}
				} else {
					return
				}
			}
			mu.Lock()
			out[ws.TeamID] = p
			mu.Unlock()
			s.presMu.Lock()
			s.presence[ws.TeamID] = cachedPresence{value: p, at: s.deps.Now()}
			s.presMu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

func computeBadge(ws store.Workspace, dws daemon.WorkspaceStatus, now time.Time, tz string) (string, string) {
	if ws.TokenInvalid || (!dws.TokenValid && dws.TeamID != "") {
		return "Expired", "error"
	}
	if ws.KeepOnlineActive(now) {
		return "Stay online", "info"
	}
	if ws.Paused {
		return "Paused", "warning"
	}
	if blk, ok := schedule.EvaluateCalendar(ws.Calendar, now, tz); ok {
		if blk.Type == schedule.BlockOffline {
			return "Calendar offline", "offline"
		}
		return "Calendar online", "success"
	}
	if ws.Schedule != nil && ws.Schedule.ManualOnly {
		return "Manual", "muted"
	}
	if !schedule.InWindow(ws.Schedule, now, tz) {
		return "Outside hours", "muted"
	}
	return "Active", "success"
}

func computeStatusText(ws store.Workspace, dws daemon.WorkspaceStatus, p slackx.Presence, now time.Time, tz string, daemonRunning bool) string {
	if ws.TokenInvalid || p.Presence == "invalid" || (!dws.TokenValid && dws.TeamID != "") {
		return "Session expired — paste fresh tokens to resume"
	}
	if !daemonRunning {
		return "Daemon is not running"
	}
	if ws.KeepOnlineActive(now) {
		if p.Presence == "away" && p.ManualAway {
			return "You set yourself Away in Slack"
		}
		if p.Presence == "away" {
			return "Showing away, reconnecting"
		}
		until, err := time.Parse(time.RFC3339, ws.KeepOnlineUntil)
		if err == nil {
			loc, lerr := time.LoadLocation(tz)
			if lerr != nil {
				loc = time.UTC
			}
			return "Staying online until " + until.In(loc).Format("3:04 PM")
		}
		return "Staying online"
	}
	if ws.Paused {
		return "Paused manually"
	}
	activeBlk, hasBlk := schedule.EvaluateCalendar(ws.Calendar, now, tz)
	if hasBlk && activeBlk.Type == schedule.BlockOffline {
		msg := "Calendar offline until " + schedule.FormatCalendarClock(activeBlk.End)
		if activeBlk.Note != "" {
			msg += " (" + activeBlk.Note + ")"
		}
		return msg
	}
	if !hasBlk {
		if ws.Schedule != nil && ws.Schedule.ManualOnly {
			if schedule.CountUpcomingBlocks(ws.Calendar, now, tz) > 0 {
				return "Off until next scheduled calendar block"
			}
			return "Off (manual only — use Calendar or Stay Online)"
		}
		if !schedule.InWindow(ws.Schedule, now, tz) {
			return "Outside scheduled hours"
		}
	}
	if !dws.Connected {
		return "Connecting to Slack..."
	}
	if p.Presence == "away" && p.ManualAway {
		return "You set yourself Away in Slack"
	}
	if p.Presence == "away" {
		return "Showing away, reconnecting"
	}
	if hasBlk && activeBlk.Type == schedule.BlockOnline {
		msg := "Keeping you green · calendar until " + schedule.FormatCalendarClock(activeBlk.End)
		if activeBlk.Note != "" {
			msg += " (" + activeBlk.Note + ")"
		}
		return msg
	}
	if p.Presence == "active" {
		return "Keeping you green"
	}
	return "Connected"
}

func (s *Server) handleAddWorkspace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		Xoxc string `json:"xoxc"`
		Xoxd string `json:"xoxd"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	xoxcs, xoxd, err := normalizeTokenInputs(req.Xoxc, req.Xoxd)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	customName := strings.TrimSpace(req.Name)
	if len(xoxcs) > 1 {
		// Multiple tokens pasted from the Console snippet — let Slack supply each workspace's real name.
		customName = ""
	}

	var saved []importws.Result
	var lastErr error
	for _, xoxc := range xoxcs {
		res, err := s.saveWithCookieFallback(customName, xoxc, xoxd)
		if err != nil {
			lastErr = err
			continue
		}
		s.clearPresenceCache(res.TeamID)
		saved = append(saved, res)
	}
	if len(saved) == 0 {
		writeError(w, http.StatusBadRequest, lastErr.Error())
		return
	}
	s.tryReload()
	first := saved[0]
	writeJSON(w, http.StatusOK, map[string]any{
		"name":    first.Name,
		"team_id": first.TeamID,
		"added":   first.Added,
		"count":   len(saved),
	})
}

func (s *Server) saveWithCookieFallback(name, xoxc, xoxd string) (importws.Result, error) {
	res, err := s.deps.SaveWorkspace(s.deps.Store, desktop.Found{
		Name: name,
		Xoxc: xoxc,
		Xoxd: xoxd,
	}, store.SourcePaste)
	if err == nil {
		return res, nil
	}
	// If the user copied the d cookie with "Show URL-decoded" enabled in Chrome
	// DevTools, it contains raw + / = characters instead of %2B %2F %3D. Retry
	// once with the cookie value URL-encoded.
	if !strings.Contains(xoxd, "%") && strings.ContainsAny(xoxd, "+/=") {
		encoded := url.QueryEscape(xoxd)
		if res2, err2 := s.deps.SaveWorkspace(s.deps.Store, desktop.Found{
			Name: name,
			Xoxc: xoxc,
			Xoxd: encoded,
		}, store.SourcePaste); err2 == nil {
			return res2, nil
		}
	}
	return importws.Result{}, err
}

func normalizeTokenInputs(rawXoxc, rawXoxd string) ([]string, string, error) {
	xoxc := stripQuotes(rawXoxc)
	xoxd := stripQuotes(rawXoxd)
	if c, d, err := slackx.DecodeTokenBlob(xoxc); err == nil {
		return []string{c}, d, nil
	}
	// Clean accidental Cookie header or d= prefix copied from DevTools
	if strings.HasPrefix(strings.ToLower(xoxd), "cookie:") {
		xoxd = strings.TrimSpace(xoxd[len("cookie:"):])
	}
	if strings.HasPrefix(xoxd, "d=") {
		xoxd = strings.TrimSpace(xoxd[2:])
	}
	if i := strings.IndexByte(xoxd, ';'); i > 0 {
		xoxd = strings.TrimSpace(xoxd[:i])
	}
	xoxd = stripQuotes(xoxd)

	if xoxc == "" || xoxd == "" {
		return nil, "", errors.New("paste both xoxc and xoxd tokens")
	}
	if strings.HasPrefix(xoxc, "xoxd-") && strings.HasPrefix(xoxd, "xoxc-") {
		return nil, "", errors.New("xoxc and xoxd look swapped — put xoxc-... in Token and xoxd-... in Cookie d")
	}
	if !strings.HasPrefix(xoxd, "xoxd-") {
		return nil, "", errors.New("Cookie d should start with xoxd- (check DevTools → Application → Cookies → d)")
	}
	tokens := extractXoxcTokens(xoxc)
	if len(tokens) == 0 {
		return nil, "", errors.New("Token should start with xoxc- (copy the token value, not the Console summary line)")
	}
	return tokens, xoxd, nil
}

func stripQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') ||
			(s[0] == '\'' && s[len(s)-1] == '\'') ||
			(s[0] == '`' && s[len(s)-1] == '`') {
			return strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	return s
}

// extractXoxcTokens handles single tokens, multi-line pastes from the Console
// snippet, and tokens concatenated together by single-line browser inputs.
func extractXoxcTokens(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, field := range strings.Fields(raw) {
		field = stripQuotes(field)
		for {
			idx := strings.Index(field, "xoxc-")
			if idx < 0 {
				break
			}
			rest := field[idx:]
			next := strings.Index(rest[5:], "xoxc-")
			var tok string
			if next >= 0 {
				tok = rest[:5+next]
				field = rest[5+next:]
			} else {
				tok = rest
				field = ""
			}
			tok = strings.TrimRight(tok, ",;\"'")
			if len(tok) > 5 && !seen[tok] {
				seen[tok] = true
				out = append(out, tok)
			}
		}
	}
	return out
}

func (s *Server) handlePauseWorkspace(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamID")
	var req struct {
		Paused bool `json:"paused"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	err := s.deps.Store.UpdateWorkspace(teamID, func(ws *store.Workspace) {
		ws.Paused = req.Paused
		if req.Paused {
			ws.KeepOnlineUntil = ""
		}
	})
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.tryReload()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePauseAll(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Store.Workspaces()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	pausedCount := 0
	for _, ws := range list {
		if ws.TokenInvalid || ws.Paused {
			continue
		}
		if err := s.deps.Store.UpdateWorkspace(ws.TeamID, func(w *store.Workspace) {
			w.Paused = true
			w.KeepOnlineUntil = ""
		}); err == nil {
			pausedCount++
		}
	}
	s.tryReload()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused_count": pausedCount})
}

func (s *Server) handleScheduleWorkspace(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamID")
	var req struct {
		AlwaysOn   bool     `json:"always_on"`
		ManualOnly bool     `json:"manual_only"`
		ActiveDays []string `json:"active_days"`
		StartTime  string   `json:"start_time"`
		EndTime    string   `json:"end_time"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var win *schedule.Window
	switch {
	case req.ManualOnly:
		win = &schedule.Window{ManualOnly: true}
	case !req.AlwaysOn:
		sh, sm, ok1 := schedule.ParseClock(req.StartTime)
		eh, em, ok2 := schedule.ParseClock(req.EndTime)
		if !ok1 || !ok2 {
			writeError(w, http.StatusBadRequest, "could not parse start or end time")
			return
		}
		allowed := make(map[string]bool, len(schedule.DayIDs))
		for _, id := range schedule.DayIDs {
			allowed[id] = true
		}
		seen := map[string]bool{}
		var days []string
		for _, d := range req.ActiveDays {
			d = strings.ToLower(strings.TrimSpace(d))
			if allowed[d] && !seen[d] {
				seen[d] = true
				days = append(days, d)
			}
		}
		if len(days) == 0 {
			writeError(w, http.StatusBadRequest, "pick at least one active day or enable Always on")
			return
		}
		// Keep canonical weekday ordering
		ordered := make([]string, 0, len(days))
		for _, id := range schedule.DayIDs {
			if seen[id] {
				ordered = append(ordered, id)
			}
		}
		win = &schedule.Window{
			ActiveDays: ordered,
			StartTime:  schedule.Clock24h(sh, sm),
			EndTime:    schedule.Clock24h(eh, em),
		}
	}

	err := s.deps.Store.UpdateWorkspace(teamID, func(ws *store.Workspace) {
		ws.Schedule = win
		if req.ManualOnly {
			ws.Paused = false
		}
	})
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.tryReload()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRemoveScheduleWorkspace(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamID")
	err := s.deps.Store.UpdateWorkspace(teamID, func(ws *store.Workspace) {
		ws.Schedule = &schedule.Window{ManualOnly: true}
		ws.Paused = false
	})
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.tryReload()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetCalendar(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamID")
	ws, ok := s.deps.Store.Workspace(teamID)
	if !ok {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	blocks := ws.Calendar
	if blocks == nil {
		blocks = []schedule.CalendarBlock{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"team_id": ws.TeamID,
		"blocks":  blocks,
	})
}

func (s *Server) handleSaveCalendar(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamID")
	var req struct {
		Blocks []schedule.CalendarBlock `json:"blocks"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	normalized, err := schedule.NormalizeCalendarBlocks(req.Blocks)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	err = s.deps.Store.UpdateWorkspace(teamID, func(ws *store.Workspace) {
		ws.Calendar = normalized
	})
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.tryReload()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"blocks": normalized,
	})
}

func (s *Server) handleKeepOnlineWorkspace(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamID")
	var req struct {
		Hours int `json:"hours"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Hours < 0 || req.Hours > 24 {
		writeError(w, http.StatusBadRequest, "hours must be between 0 and 24")
		return
	}
	err := s.deps.Store.UpdateWorkspace(teamID, func(ws *store.Workspace) {
		if req.Hours == 0 {
			ws.KeepOnlineUntil = ""
			return
		}
		ws.KeepOnlineUntil = s.deps.Now().UTC().Add(time.Duration(req.Hours) * time.Hour).Format(time.RFC3339)
		ws.Paused = false
	})
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.tryReload()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	teamID := r.PathValue("teamID")
	if _, ok := s.deps.Store.Workspace(teamID); !ok {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	if err := s.deps.Store.RemoveWorkspace(teamID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.clearPresenceCache(teamID)
	s.tryReload()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetTimezone(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Timezone string `json:"timezone"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tz := strings.TrimSpace(req.Timezone)
	if tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown timezone %q", tz))
			return
		}
	}
	cfg, err := s.deps.Store.Config()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cfg.Timezone = tz
	if err := s.deps.Store.SaveConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.tryReload()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "timezone": tz})
}

func (s *Server) handleDaemonReload(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.ReloadDaemon(); err != nil {
		writeError(w, http.StatusBadGateway, "could not reach daemon: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	lines, err := tailLines(s.deps.LogPath(), maxLogLines)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusOK, map[string]any{"lines": []string{}})
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}

func (s *Server) clearPresenceCache(teamID string) {
	s.presMu.Lock()
	delete(s.presence, teamID)
	s.presMu.Unlock()
}

func (s *Server) tryReload() {
	if err := s.deps.ReloadDaemon(); err != nil {
		log.Printf("web: daemon reload: %v", err)
	}
}

func tailLines(path string, maxLines int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	start := int64(0)
	if size > maxLogBytes {
		start = size - maxLogBytes
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return nil, err
		}
	}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 16<<10), 256<<10)
	if start > 0 {
		// Discard partial first line when seeking into the middle of the file
		_ = sc.Scan()
	}
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, nil
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dest any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dest); err != nil {
		return errors.New("invalid JSON request body")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
