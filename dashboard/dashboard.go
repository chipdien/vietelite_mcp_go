package dashboard

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vietelite_mcp_go/config"
	"vietelite_mcp_go/db"
	"vietelite_mcp_go/logger"
	"vietelite_mcp_go/updater"
	"vietelite_mcp_go/version"
)

//go:embed static/*
var staticFS embed.FS

const (
	sessionCookieName = "ve_mcp_session"
	sessionTTL        = 24 * time.Hour
)

// Handler serves the web dashboard at "/" and its JSON APIs.
type Handler struct {
	cfg       config.DBConfig
	startTime time.Time
	logPath   string
	restartFn func()

	updating atomic.Bool
	mu       sync.RWMutex
	sessions map[string]time.Time
}

// SetRestartFunc registers a callback invoked after a successful dashboard update.
func (h *Handler) SetRestartFunc(fn func()) {
	h.restartFn = fn
}

// New creates a dashboard Handler.
func New(cfg config.DBConfig, startTime time.Time, logPath string) *Handler {
	if logPath == "" {
		logPath = "logs/mcp.log"
	}
	return &Handler{
		cfg:       cfg,
		startTime: startTime,
		logPath:   logPath,
		sessions:  make(map[string]time.Time),
	}
}

// RegisterRoutes attaches the dashboard pages and API endpoints to mux.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/", h.handleRoot)
	mux.HandleFunc("/login", h.handleLogin)
	mux.HandleFunc("/logout", h.handleLogout)
	mux.HandleFunc("/api/dashboard/overview", h.requireAuth(h.handleOverview))
	mux.HandleFunc("/api/dashboard/logs", h.requireAuth(h.handleLogs))
	mux.HandleFunc("/api/dashboard/gaps", h.requireAuth(h.handleGaps))
	mux.HandleFunc("/api/dashboard/apikeys", h.requireAuth(h.handleAPIKeys))
	mux.HandleFunc("/api/dashboard/apikeys/revoke", h.requireAuth(h.handleRevokeAPIKey))
	mux.HandleFunc("/api/dashboard/check-update", h.requireAuth(h.handleCheckUpdate))
	mux.HandleFunc("/api/dashboard/apply-update", h.requireAuth(h.handleApplyUpdate))
}

func (h *Handler) isConfigured() bool {
	return h.cfg.DashboardUsername != "" && h.cfg.DashboardPassword != ""
}

func (h *Handler) isAuthenticated(r *http.Request) bool {
	if !h.isConfigured() {
		return false
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}

	h.mu.RLock()
	exp, ok := h.sessions[c.Value]
	h.mu.RUnlock()
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		h.mu.Lock()
		delete(h.sessions, c.Value)
		h.mu.Unlock()
		return false
	}
	return true
}

func (h *Handler) createSession() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)
	h.mu.Lock()
	// Prune expired sessions opportunistically
	now := time.Now()
	for k, exp := range h.sessions {
		if now.After(exp) {
			delete(h.sessions, k)
		}
	}
	h.sessions[tok] = now.Add(sessionTTL)
	h.mu.Unlock()
	return tok, nil
}

func (h *Handler) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.isAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func (h *Handler) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	if !h.isAuthenticated(r) {
		if !h.isConfigured() && r.URL.Query().Get("unconfigured") != "1" {
			http.Redirect(w, r, "/?unconfigured=1", http.StatusSeeOther)
			return
		}
		serveEmbeddedHTML(w, "static/login.html")
		return
	}

	serveEmbeddedHTML(w, "static/dashboard.html")
}

func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	if !h.isConfigured() {
		http.Redirect(w, r, "/?unconfigured=1", http.StatusSeeOther)
		return
	}

	var username, password string
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		var body struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
		username = body.Username
		password = body.Password
	} else {
		_ = r.ParseForm()
		username = r.FormValue("username")
		password = r.FormValue("password")
	}

	userMatch := subtle.ConstantTimeCompare([]byte(username), []byte(h.cfg.DashboardUsername)) == 1
	passMatch := subtle.ConstantTimeCompare([]byte(password), []byte(h.cfg.DashboardPassword)) == 1

	if !userMatch || !passMatch {
		logger.Warn("DASHBOARD_AUTH", "Failed login attempt from %s", r.RemoteAddr)
		if strings.Contains(r.Header.Get("Accept"), "application/json") {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
			return
		}
		http.Redirect(w, r, "/?error=1", http.StatusSeeOther)
		return
	}

	tok, err := h.createSession()
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS,
	})

	logger.Info("DASHBOARD_AUTH", "Dashboard login success from %s", r.RemoteAddr)
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		h.mu.Lock()
		delete(h.sessions, c.Value)
		h.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

type poolStatus struct {
	Service         string  `json:"service"`
	Database        string  `json:"database"`
	Status          string  `json:"status"`
	LatencyMs       float64 `json:"latency_ms"`
	OpenConnections int     `json:"open_connections"`
	InUse           int     `json:"in_use"`
	Idle            int     `json:"idle"`
	Error           string  `json:"error,omitempty"`
}

func (h *Handler) handleOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	serviceDBs := []struct {
		service string
		dbName  string
	}{
		{"identity", h.cfg.IdentityDB},
		{"class", h.cfg.ClassDB},
		{"finance", h.cfg.FinanceDB},
		{"crm", h.cfg.CRMDB},
	}

	pools := make([]poolStatus, 0, len(serviceDBs))
	connectedCount := 0
	for _, s := range serviceDBs {
		ps := poolStatus{
			Service:  s.service,
			Database: s.dbName,
			Status:   "disconnected",
		}
		pool, err := db.GetPool(s.service)
		if err != nil {
			ps.Error = err.Error()
			pools = append(pools, ps)
			continue
		}
		stats := pool.Stats()
		ps.OpenConnections = stats.OpenConnections
		ps.InUse = stats.InUse
		ps.Idle = stats.Idle

		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		t0 := time.Now()
		pingErr := pool.PingContext(ctx)
		elapsed := time.Since(t0)
		cancel()

		ps.LatencyMs = float64(elapsed.Microseconds()) / 1000.0
		if pingErr != nil {
			ps.Status = "error"
			ps.Error = pingErr.Error()
		} else {
			ps.Status = "connected"
			connectedCount++
		}
		pools = append(pools, ps)
	}

	logs := readRecentLogs(h.logPath, 500)
	toolCalls := 0
	errorCalls := 0
	toolCounts := make(map[string]int)
	for _, entry := range logs {
		if entry.Event == "TOOL_CALL" {
			toolCalls++
			if entry.Level == "ERROR" {
				errorCalls++
			}
			if entry.Tool != "" {
				toolCounts[entry.Tool]++
			}
		}
	}

	type toolStat struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	topTools := make([]toolStat, 0, len(toolCounts))
	for name, cnt := range toolCounts {
		topTools = append(topTools, toolStat{Name: name, Count: cnt})
	}
	sort.Slice(topTools, func(i, j int) bool {
		if topTools[i].Count == topTools[j].Count {
			return topTools[i].Name < topTools[j].Name
		}
		return topTools[i].Count > topTools[j].Count
	})
	if len(topTools) > 6 {
		topTools = topTools[:6]
	}

	gaps, _ := db.QueryGaps(0, 200)
	keys, _ := db.ListAPIKeys()
	activeKeys := 0
	for _, k := range keys {
		if k.Active {
			activeKeys++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":               version.Version,
		"commit":                version.Commit,
		"build_date":            version.BuildDate,
		"goos":                  runtime.GOOS,
		"goarch":                runtime.GOARCH,
		"go_version":            runtime.Version(),
		"uptime_seconds":        int64(time.Since(h.startTime).Seconds()),
		"port":                  h.cfg.ServerPort,
		"auth_token_configured": h.cfg.AuthToken != "",
		"active_api_keys":       activeKeys,
		"pools_connected":       connectedCount,
		"pools_total":           len(pools),
		"pools":                 pools,
		"recent_tool_calls":     toolCalls,
		"recent_error_calls":    errorCalls,
		"top_tools":             topTools,
		"gaps_count":            len(gaps),
	})
}

func (h *Handler) handleLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	levelFilter := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("level")))
	queryFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	entries := readRecentLogs(h.logPath, 200)
	filtered := make([]logEntry, 0, len(entries))
	// Reverse to newest first
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if levelFilter != "" && levelFilter != "ALL" && e.Level != levelFilter {
			continue
		}
		if queryFilter != "" {
			haystack := strings.ToLower(e.Event + " " + e.Tool + " " + e.Message)
			if !strings.Contains(haystack, queryFilter) {
				continue
			}
		}
		filtered = append(filtered, e)
		if len(filtered) >= 100 {
			break
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{"logs": filtered})
}

func (h *Handler) handleGaps(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	gaps, err := db.QueryGaps(0, 100)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if gaps == nil {
		gaps = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"gaps": gaps})
}

func (h *Handler) handleAPIKeys(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		keys, err := db.ListAPIKeys()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"keys": keys})

	case http.MethodPost:
		var body struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}
		created, err := db.CreateAPIKey(body.Name)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		logger.Info("DASHBOARD_APIKEY", "Created API key id=%d name=%q", created.ID, created.Name)
		writeJSON(w, http.StatusCreated, created)

	default:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

func (h *Handler) handleRevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.ID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid id is required"})
		return
	}
	if err := db.RevokeAPIKey(body.ID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	logger.Info("DASHBOARD_APIKEY", "Revoked API key id=%d", body.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	repo := strings.TrimSpace(os.Getenv("MCP_UPDATE_REPO"))
	if repo == "" {
		repo = updater.DefaultRepo
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	client := updater.New(updater.Options{
		Repo:           repo,
		CurrentVersion: version.Version,
		Token:          strings.TrimSpace(os.Getenv("MCP_GITHUB_TOKEN")),
	})
	res, err := client.Check(ctx)
	if err != nil {
		logger.Warn("DASHBOARD_UPDATE", "check failed for repo=%s: %v", repo, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	assetName := ""
	if res.Asset != nil {
		assetName = res.Asset.Name
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"repo":             repo,
		"current":          res.Current,
		"latest":           res.Latest,
		"update_available": res.Updateable,
		"asset":            assetName,
	})
}

func (h *Handler) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.updating.CompareAndSwap(false, true) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Quá trình cập nhật đang chạy, vui lòng đợi."})
		return
	}
	defer h.updating.Store(false)

	repo := strings.TrimSpace(os.Getenv("MCP_UPDATE_REPO"))
	if repo == "" {
		repo = updater.DefaultRepo
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	client := updater.New(updater.Options{
		Repo:           repo,
		CurrentVersion: version.Version,
		Token:          strings.TrimSpace(os.Getenv("MCP_GITHUB_TOKEN")),
		Logf: func(format string, args ...any) {
			logger.Info("DASHBOARD_UPDATE", format, args...)
		},
	})

	res, err := client.Check(ctx)
	if err != nil {
		logger.Warn("DASHBOARD_UPDATE", "check failed for repo=%s: %v", repo, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if !res.Updateable {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"updated": false,
			"current": res.Current,
			"latest":  res.Latest,
			"message": "Đang ở bản mới nhất.",
		})
		return
	}

	if err := client.Update(ctx, res); err != nil {
		logger.Error("DASHBOARD_UPDATE", "update failed: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	logger.Info("DASHBOARD_UPDATE", "Installed %s via dashboard", res.Latest)
	restarting := h.restartFn != nil
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"updated":    true,
		"current":    res.Current,
		"latest":     res.Latest,
		"restarting": restarting,
	})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}

	if restarting {
		fn := h.restartFn
		go func() {
			time.Sleep(400 * time.Millisecond)
			fn()
		}()
	}
}

type logEntry struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Event     string `json:"event"`
	Tool      string `json:"tool,omitempty"`
	Message   string `json:"message"`
}

var (
	logLineRe  = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2}\s+\d{2}:\d{2}:\d{2})\s+\[([A-Z]+)\]\s+\[([A-Z0-9_]+)\]\s+(.*)$`)
	toolNameRe = regexp.MustCompile(`tool=([a-zA-Z0-9_]+)`)
)

func readRecentLogs(logPath string, maxLines int) []logEntry {
	f, err := os.Open(logPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	lines := make([]string, 0, maxLines)
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > maxLines {
			lines = lines[1:]
		}
	}

	entries := make([]logEntry, 0, len(lines))
	for _, line := range lines {
		m := logLineRe.FindStringSubmatch(line)
		if len(m) == 5 {
			entry := logEntry{
				Timestamp: m[1],
				Level:     m[2],
				Event:     m[3],
				Message:   m[4],
			}
			if tm := toolNameRe.FindStringSubmatch(m[4]); len(tm) == 2 {
				entry.Tool = tm[1]
			}
			entries = append(entries, entry)
		} else if strings.TrimSpace(line) != "" {
			entries = append(entries, logEntry{
				Level:   "INFO",
				Event:   "RAW",
				Message: line,
			})
		}
	}
	return entries
}

func serveEmbeddedHTML(w http.ResponseWriter, path string) {
	data, err := staticFS.ReadFile(path)
	if err != nil {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
