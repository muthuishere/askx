package askx

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

const defaultWarmTTL = 10 * time.Minute

// WarmOptions configures starting or serving a local warm daemon.
type WarmOptions struct {
	Home string
	TTL  time.Duration
	Env  func(string) string
}

// WarmSessionInfo describes one warm backend session held by the daemon.
type WarmSessionInfo struct {
	Key        string `json:"key"`
	Profile    string `json:"profile"`
	Style      string `json:"style"`
	Cwd        string `json:"cwd"`
	PID        int    `json:"pid,omitempty"`
	Requests   int64  `json:"requests"`
	LastUsedAt string `json:"last_used_at"`
}

// WarmStatus reports the live state of a per-ASKX_HOME warm daemon.
type WarmStatus struct {
	Running   bool              `json:"running"`
	PID       int               `json:"pid,omitempty"`
	Network   string            `json:"network,omitempty"`
	Address   string            `json:"address,omitempty"`
	TTL       string            `json:"ttl,omitempty"`
	StartedAt string            `json:"started_at,omitempty"`
	IdleForMs int64             `json:"idle_for_ms,omitempty"`
	Sessions  []WarmSessionInfo `json:"sessions,omitempty"`
}

// WarmStopResult reports the outcome of stopping a warm daemon.
type WarmStopResult struct {
	Stopped bool `json:"stopped"`
	Running bool `json:"running"`
	PID     int  `json:"pid,omitempty"`
}

type warmEndpoint struct {
	Network   string `json:"network"`
	Address   string `json:"address"`
	Token     string `json:"token"`
	PID       int    `json:"pid"`
	StartedAt string `json:"started_at"`
	TTL       string `json:"ttl"`
}

type warmGenerateRequest struct {
	ProfileName string              `json:"profile_name"`
	Profile     Profile             `json:"profile"`
	Cwd         string              `json:"cwd"`
	Request     tn.InProcessRequest `json:"request"`
}

type warmGenerateResponse struct {
	Response tn.InProcessResponse `json:"response,omitempty"`
	Model    string               `json:"model,omitempty"`
	Error    string               `json:"error,omitempty"`
}

func warmMetaPath(homeDir string) string {
	return filepath.Join(homeDir, "warm.json")
}

func writeWarmEndpoint(homeDir string, ep warmEndpoint) error {
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(ep, "", "  ")
	if err != nil {
		return err
	}
	p := warmMetaPath(homeDir)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func readWarmEndpoint(homeDir string) (warmEndpoint, error) {
	b, err := os.ReadFile(warmMetaPath(homeDir))
	if err != nil {
		return warmEndpoint{}, err
	}
	var ep warmEndpoint
	if err := json.Unmarshal(b, &ep); err != nil {
		return warmEndpoint{}, err
	}
	if ep.Network == "" || ep.Address == "" {
		return warmEndpoint{}, errors.New("invalid warm endpoint metadata")
	}
	return ep, nil
}

func newWarmToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// isWarmCLIProfile reports whether a style=cli profile supports a persistent
// stream-json warm subprocess (currently the claude preset or any CLI profile
// whose args include stream-json).
func isWarmCLIProfile(p Profile) bool {
	if !strings.EqualFold(strings.TrimSpace(p.Style), "cli") || normCore(p) == CoreNative {
		return false // native runs the CLI's own agent; the warm session speaks the tool contract
	}
	if strings.EqualFold(strings.TrimSpace(p.Preset), "claude") {
		return true
	}
	for _, a := range p.Args {
		if strings.Contains(a, "stream-json") {
			return true
		}
	}
	return false
}

// warmSessionBackend is one warm backend session (ACP or stream-json CLI).
type warmSessionBackend interface {
	Generate(req tn.InProcessRequest) (tn.InProcessResponse, error)
	Close() error
	PID() int
}

type warmACPBackend struct {
	adapter *acpAdapter
}

func (b *warmACPBackend) Generate(req tn.InProcessRequest) (tn.InProcessResponse, error) {
	return b.adapter.Generate(req)
}
func (b *warmACPBackend) Close() error { return b.adapter.Close() }
func (b *warmACPBackend) PID() int     { return 0 }

// warmStreamCLIAdapter keeps one stream-json CLI subprocess (e.g.
// `claude -p --input-format stream-json --output-format stream-json --verbose`)
// warm across separate askx invocations.
type warmStreamCLIAdapter struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *bufio.Scanner
	repairs int
	closed  atomic.Bool
	waitCh  chan error
}

func buildWarmStreamCLIAdapter(p Profile, cwd string) (*warmStreamCLIAdapter, string, error) {
	preset := strings.ToLower(strings.TrimSpace(p.Preset))
	var bin string
	var args []string
	if preset == "claude" {
		bin = firstNonEmpty(p.Command, "claude")
		args = append([]string{}, claudePresetArgs...)
		args = append(args, "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
		if p.Model != "" {
			args = append(args, "--model", p.Model)
		}
		args = append(args, p.Args...)
	} else {
		bin = p.Command
		args = append([]string{}, p.Args...)
	}
	if bin == "" {
		return nil, "", errors.New("warm cli adapter: command is required")
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return nil, "", fmt.Errorf("warm cli cwd: %w", err)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = absCwd
	if env := envMapToSlice(p.Env); len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	configureChildCmd(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, "", fmt.Errorf("warm cli stdin: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, "", fmt.Errorf("warm cli stdout: %w", err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return nil, "", fmt.Errorf("warm cli start (%s): %w", bin, err)
	}
	sc := bufio.NewScanner(stdoutPipe)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()
	repairs := p.Repairs
	if repairs == 0 {
		repairs = 2
	} else if repairs < 0 {
		repairs = 0
	}
	modelLabel := firstNonEmpty(p.Model, preset, filepath.Base(bin))
	return &warmStreamCLIAdapter{
		cmd:     cmd,
		stdin:   stdin,
		stdout:  sc,
		repairs: repairs,
		waitCh:  waitCh,
	}, modelLabel, nil
}

func (a *warmStreamCLIAdapter) PID() int {
	if a.cmd != nil && a.cmd.Process != nil {
		return a.cmd.Process.Pid
	}
	return 0
}

func (a *warmStreamCLIAdapter) Close() error {
	if !a.closed.CompareAndSwap(false, true) {
		return nil
	}
	_ = a.stdin.Close()
	select {
	case <-a.waitCh:
		return nil
	case <-time.After(500 * time.Millisecond):
		killChildProcessGroup(a.cmd)
		select {
		case <-a.waitCh:
		case <-time.After(1 * time.Second):
		}
		return nil
	}
}

func (a *warmStreamCLIAdapter) sendPrompt(prompt string) (string, error) {
	if a.closed.Load() {
		return "", errors.New("warm cli session closed")
	}
	msg := map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": prompt,
		},
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return "", err
	}
	b = append(b, '\n')
	if _, err := a.stdin.Write(b); err != nil {
		return "", fmt.Errorf("warm cli write: %w", err)
	}
	var assistantText strings.Builder
	for a.stdout.Scan() {
		line := strings.TrimSpace(a.stdout.Text())
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		typ, _ := ev["type"].(string)
		switch typ {
		case "assistant":
			if m, ok := ev["message"].(map[string]any); ok {
				if content, ok := m["content"].([]any); ok {
					for _, part := range content {
						if pm, ok := part.(map[string]any); ok {
							if txt, ok := pm["text"].(string); ok {
								assistantText.WriteString(txt)
							}
						}
					}
				} else if s, ok := m["content"].(string); ok {
					assistantText.WriteString(s)
				}
			}
		case "result":
			if isErr, _ := ev["is_error"].(bool); isErr {
				errMsg, _ := ev["result"].(string)
				if errMsg == "" {
					errMsg = "stream-json error result"
				}
				return "", fmt.Errorf("warm cli: %s", errMsg)
			}
			if res, ok := ev["result"].(string); ok && res != "" {
				return res, nil
			}
			return assistantText.String(), nil
		}
	}
	if err := a.stdout.Err(); err != nil {
		return "", fmt.Errorf("warm cli read: %w", err)
	}
	return "", io.EOF
}

func (a *warmStreamCLIAdapter) Generate(req tn.InProcessRequest) (tn.InProcessResponse, error) {
	body, err := json.MarshalIndent(req.Body, "", "  ")
	if err != nil {
		return tn.InProcessResponse{}, fmt.Errorf("warm cli adapter: encode request: %w", err)
	}
	var lastBad string
	var lastCause error
	for attempt := 0; attempt <= a.repairs; attempt++ {
		prompt := buildCLIAdapterPrompt(body, lastBad, lastCause)
		reply, err := a.sendPrompt(prompt)
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		parsed, parseErr := parseCLIReply(reply)
		if parseErr == nil {
			return parsed, nil
		}
		lastBad, lastCause = reply, parseErr
	}
	return tn.InProcessResponse{}, fmt.Errorf("warm cli adapter: reply failed validation after %d repair(s): %w", a.repairs, lastCause)
}

type warmSessionEntry struct {
	mu         sync.Mutex // serializes all requests to this profile/session
	key        string
	profile    string
	style      string
	cwd        string
	modelLabel string
	backend    warmSessionBackend
	requests   int64
	lastUsed   time.Time
}

// WarmServer is a local per-ASKX_HOME warm daemon holding warm ACP/CLI sessions.
type WarmServer struct {
	homeDir   string
	ttl       time.Duration
	startedAt time.Time
	endpoint  warmEndpoint
	ln        net.Listener
	srv       *http.Server
	cleanupFn func()

	mu           sync.Mutex
	sessions     map[string]*warmSessionEntry
	lastActivity time.Time
	inFlight     int64

	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
}

func warmSessionKey(profileName string, p Profile, cwd string) string {
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		absCwd = cwd
	}
	keyObj := struct {
		ProfileName string   `json:"profile_name"`
		Style       string   `json:"style"`
		Preset      string   `json:"preset"`
		Command     string   `json:"command"`
		Args        []string `json:"args"`
		Model       string   `json:"model"`
		Mode        string   `json:"mode"`
		Repairs     int      `json:"repairs"`
		Env         []string `json:"env"`
		Cwd         string   `json:"cwd"`
	}{
		ProfileName: profileName,
		Style:       strings.ToLower(strings.TrimSpace(p.Style)),
		Preset:      strings.ToLower(strings.TrimSpace(p.Preset)),
		Command:     p.Command,
		Args:        p.Args,
		Model:       p.Model,
		Mode:        p.Mode,
		Repairs:     p.Repairs,
		Env:         envMapToSlice(p.Env),
		Cwd:         absCwd,
	}
	b, _ := json.Marshal(keyObj)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

// StartWarmServer starts a local warm daemon in-process on the per-ASKX_HOME
// IPC endpoint (Unix domain socket on Unix, loopback TCP + token file on Windows).
func StartWarmServer(ctx context.Context, opts WarmOptions) (*WarmServer, error) {
	env := opts.Env
	if env == nil {
		env = os.Getenv
	}
	h := opts.Home
	if h == "" {
		h = home(env)
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = defaultWarmTTL
	}
	ln, ep, cleanupFn, err := warmListen(h)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	ep.Token = newWarmToken()
	ep.PID = os.Getpid()
	ep.StartedAt = now.Format(time.RFC3339)
	ep.TTL = ttl.String()

	if err := writeWarmEndpoint(h, ep); err != nil {
		ln.Close()
		cleanupFn()
		return nil, fmt.Errorf("write warm endpoint: %w", err)
	}

	ws := &WarmServer{
		homeDir:      h,
		ttl:          ttl,
		startedAt:    now,
		endpoint:     ep,
		ln:           ln,
		cleanupFn:    cleanupFn,
		sessions:     make(map[string]*warmSessionEntry),
		lastActivity: time.Now(),
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/status", ws.authWrap(ws.handleStatus))
	mux.HandleFunc("/stop", ws.authWrap(ws.handleStop))
	mux.HandleFunc("/generate", ws.authWrap(ws.handleGenerate))

	ws.srv = &http.Server{Handler: mux}

	go ws.serveLoop(ctx)
	go ws.idleLoop(ctx)

	return ws, nil
}

// Endpoint returns the IPC network and address the server is listening on.
func (ws *WarmServer) Endpoint() (network, address string) {
	return ws.endpoint.Network, ws.endpoint.Address
}

// Done is closed once the server and all its warm child sessions have shut down.
func (ws *WarmServer) Done() <-chan struct{} {
	return ws.doneCh
}

// Stop gracefully shuts down the server, closes all warm child sessions, and
// removes the socket and metadata files.
func (ws *WarmServer) Stop() {
	ws.stopOnce.Do(func() {
		close(ws.stopCh)
	})
	<-ws.doneCh
}

func (ws *WarmServer) serveLoop(ctx context.Context) {
	defer close(ws.doneCh)

	go func() {
		select {
		case <-ws.stopCh:
		case <-ctx.Done():
			ws.stopOnce.Do(func() { close(ws.stopCh) })
		}
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = ws.srv.Shutdown(shutCtx)
	}()

	_ = ws.srv.Serve(ws.ln)
	ws.closeAllSessions()
	_ = os.Remove(warmMetaPath(ws.homeDir))
	if ws.cleanupFn != nil {
		ws.cleanupFn()
	}
}

func (ws *WarmServer) idleLoop(ctx context.Context) {
	interval := ws.ttl / 4
	if interval < 25*time.Millisecond {
		interval = 25 * time.Millisecond
	}
	if interval > time.Second {
		interval = time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ws.stopCh:
			return
		case <-ctx.Done():
			return
		case <-t.C:
			ws.mu.Lock()
			idle := ws.inFlight == 0 && time.Since(ws.lastActivity) >= ws.ttl
			ws.mu.Unlock()
			if idle {
				ws.stopOnce.Do(func() { close(ws.stopCh) })
				return
			}
		}
	}
}

func (ws *WarmServer) closeAllSessions() {
	ws.mu.Lock()
	entries := make([]*warmSessionEntry, 0, len(ws.sessions))
	for k, e := range ws.sessions {
		entries = append(entries, e)
		delete(ws.sessions, k)
	}
	ws.mu.Unlock()

	for _, e := range entries {
		e.mu.Lock()
		if e.backend != nil {
			_ = e.backend.Close()
			e.backend = nil
		}
		e.mu.Unlock()
	}
}

func (ws *WarmServer) authWrap(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(ws.endpoint.Token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (ws *WarmServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ws.mu.Lock()
	idleMs := time.Since(ws.lastActivity).Milliseconds()
	entries := make([]*warmSessionEntry, 0, len(ws.sessions))
	for _, e := range ws.sessions {
		entries = append(entries, e)
	}
	ws.mu.Unlock()

	sessions := make([]WarmSessionInfo, 0, len(entries))
	for _, e := range entries {
		e.mu.Lock()
		info := WarmSessionInfo{
			Key:        e.key,
			Profile:    e.profile,
			Style:      e.style,
			Cwd:        e.cwd,
			Requests:   e.requests,
			LastUsedAt: e.lastUsed.UTC().Format(time.RFC3339),
		}
		if e.backend != nil {
			info.PID = e.backend.PID()
		}
		e.mu.Unlock()
		sessions = append(sessions, info)
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].Profile < sessions[j].Profile
	})

	st := WarmStatus{
		Running:   true,
		PID:       ws.endpoint.PID,
		Network:   ws.endpoint.Network,
		Address:   ws.endpoint.Address,
		TTL:       ws.endpoint.TTL,
		StartedAt: ws.endpoint.StartedAt,
		IdleForMs: idleMs,
		Sessions:  sessions,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

func (ws *WarmServer) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(WarmStopResult{Stopped: true, Running: false, PID: ws.endpoint.PID})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go func() {
		ws.stopOnce.Do(func() { close(ws.stopCh) })
	}()
}

func (ws *WarmServer) getOrCreateEntry(key string, req warmGenerateRequest) *warmSessionEntry {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if e, ok := ws.sessions[key]; ok {
		return e
	}
	e := &warmSessionEntry{
		key:     key,
		profile: req.ProfileName,
		style:   strings.ToLower(strings.TrimSpace(req.Profile.Style)),
		cwd:     req.Cwd,
	}
	ws.sessions[key] = e
	return e
}

func (ws *WarmServer) evictEntry(key string, target *warmSessionEntry) {
	ws.mu.Lock()
	if cur, ok := ws.sessions[key]; ok && cur == target {
		delete(ws.sessions, key)
	}
	ws.mu.Unlock()
}

func (ws *WarmServer) handleGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req warmGenerateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(warmGenerateResponse{Error: "decode request: " + err.Error()})
		return
	}

	ws.mu.Lock()
	ws.inFlight++
	ws.lastActivity = time.Now()
	ws.mu.Unlock()
	defer func() {
		ws.mu.Lock()
		ws.inFlight--
		ws.lastActivity = time.Now()
		ws.mu.Unlock()
	}()

	key := warmSessionKey(req.ProfileName, req.Profile, req.Cwd)
	entry := ws.getOrCreateEntry(key, req)

	// Serialize all requests to the same profile/session so ACP/CLI transcripts
	// never interleave.
	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.backend == nil {
		backend, modelLabel, err := startWarmBackend(r.Context(), req.Profile, req.Cwd)
		if err != nil {
			ws.evictEntry(key, entry)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(warmGenerateResponse{Error: err.Error()})
			return
		}
		entry.backend = backend
		entry.modelLabel = modelLabel
	}

	resp, err := entry.backend.Generate(req.Request)
	if err != nil {
		// Evict and close broken session so subsequent requests spawn fresh.
		_ = entry.backend.Close()
		entry.backend = nil
		ws.evictEntry(key, entry)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(warmGenerateResponse{Error: err.Error()})
		return
	}
	entry.requests++
	entry.lastUsed = time.Now()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(warmGenerateResponse{
		Response: resp,
		Model:    entry.modelLabel,
	})
}

func startWarmBackend(ctx context.Context, p Profile, cwd string) (warmSessionBackend, string, error) {
	style := strings.ToLower(strings.TrimSpace(p.Style))
	switch style {
	case "acp":
		acp, modelLabel, err := buildACPClient(ctx, p, cwd, io.Discard)
		if err != nil {
			return nil, "", err
		}
		return &warmACPBackend{adapter: acp}, modelLabel, nil
	case "cli":
		if !isWarmCLIProfile(p) {
			return nil, "", fmt.Errorf("profile style cli (%q) does not support warm stream-json mode", p.Preset)
		}
		cli, modelLabel, err := buildWarmStreamCLIAdapter(p, cwd)
		if err != nil {
			return nil, "", err
		}
		return cli, modelLabel, nil
	default:
		return nil, "", fmt.Errorf("unsupported warm backend style %q", p.Style)
	}
}

func warmHTTPClient(ep warmEndpoint, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return warmDialContext(ctx, ep)
			},
			DisableKeepAlives: true,
		},
	}
}

// WarmStatusLib queries the warm daemon status for homeDir.
func WarmStatusLib(ctx context.Context, homeDir string) (*WarmStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if homeDir == "" {
		homeDir = DefaultHome(nil)
	}
	ep, err := readWarmEndpoint(homeDir)
	if err != nil {
		return &WarmStatus{Running: false}, nil
	}
	client := warmHTTPClient(ep, 2*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://askx-warm/status", nil)
	if err != nil {
		return &WarmStatus{Running: false}, nil
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := client.Do(req)
	if err != nil {
		return &WarmStatus{Running: false}, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &WarmStatus{Running: false}, nil
	}
	var st WarmStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		return &WarmStatus{Running: false}, nil
	}
	return &st, nil
}

// WarmStopLib stops the warm daemon for homeDir (idempotent if not running).
func WarmStopLib(ctx context.Context, homeDir string) (*WarmStopResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if homeDir == "" {
		homeDir = DefaultHome(nil)
	}
	ep, err := readWarmEndpoint(homeDir)
	if err != nil {
		return &WarmStopResult{Stopped: false, Running: false}, nil
	}
	stopped := false
	client := warmHTTPClient(ep, 2*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://askx-warm/stop", nil)
	if err == nil {
		req.Header.Set("Authorization", "Bearer "+ep.Token)
		if resp, derr := client.Do(req); derr == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				stopped = true
			}
		}
	}

	// Wait for the daemon process (when external) to exit cleanly.
	if ep.PID > 0 && ep.PID != os.Getpid() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if !processAlive(ep.PID) {
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
		if processAlive(ep.PID) {
			terminateDaemonProcess(ep.PID)
			stopped = true
		}
	}

	// Clean up stale metadata / socket if the daemon crashed before removing them.
	if _, serr := os.Stat(warmMetaPath(homeDir)); serr == nil {
		if ep.PID == 0 || ep.PID == os.Getpid() || !processAlive(ep.PID) {
			_ = os.Remove(warmMetaPath(homeDir))
			if ep.Network == "unix" && ep.Address != "" {
				_ = os.Remove(ep.Address)
			}
		}
	}

	return &WarmStopResult{Stopped: stopped, Running: false, PID: ep.PID}, nil
}

// warmDaemonSpawnFunc is injectable for tests to spawn the daemon subprocess.
var warmDaemonSpawnFunc func(homeDir string, ttl time.Duration, env func(string) string) (*exec.Cmd, error)

func defaultSpawnWarmDaemon(homeDir string, ttl time.Duration, env func(string) string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate askx executable: %w", err)
	}
	cmd := exec.Command(exe, "warm", "serve", "--ttl", ttl.String())
	cmd.Env = append(os.Environ(), "ASKX_HOME="+homeDir)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	configureDaemonCmd(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start warm daemon: %w", err)
	}
	return cmd, nil
}

// WarmStartLib ensures a background warm daemon is running for opts.Home.
func WarmStartLib(ctx context.Context, opts WarmOptions) (*WarmStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	env := opts.Env
	if env == nil {
		env = os.Getenv
	}
	h := opts.Home
	if h == "" {
		h = home(env)
	}
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = defaultWarmTTL
	}
	if st, _ := WarmStatusLib(ctx, h); st != nil && st.Running {
		return st, nil
	}
	if err := os.MkdirAll(h, 0o700); err != nil {
		return nil, fmt.Errorf("create askx home: %w", err)
	}
	spawner := warmDaemonSpawnFunc
	if spawner == nil {
		spawner = defaultSpawnWarmDaemon
	}
	cmd, err := spawner(h, ttl, env)
	if err != nil {
		return nil, err
	}
	// Reap the child in the background if the caller stays alive (e.g. Go library
	// or tests) so it never becomes a zombie; if the CLI process exits first, the
	// detached daemon is reparented to init/PID 1 and keeps running.
	if cmd != nil && cmd.Process != nil {
		go func() { _ = cmd.Wait() }()
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st, _ := WarmStatusLib(ctx, h)
		if st != nil && st.Running {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
	}
	return nil, errors.New("warm daemon did not become ready in time")
}

// tryWarmGenerate checks if a warm daemon is running for homeDir and, if so,
// returns a Generate function that routes requests over the local IPC socket.
// When the daemon is not running, it returns (nil, "", false) so callers
// transparently fall back to cold spawn with zero user error.
func tryWarmGenerate(ctx context.Context, homeDir, profileName string, p Profile, cwd string) (func(tn.InProcessRequest) (tn.InProcessResponse, error), string, bool) {
	style := strings.ToLower(strings.TrimSpace(p.Style))
	if style != "acp" && !isWarmCLIProfile(p) {
		return nil, "", false
	}
	ep, err := readWarmEndpoint(homeDir)
	if err != nil {
		return nil, "", false
	}
	// Quick liveness probe against /status so a stale warm.json transparently
	// falls back to cold spawn.
	probeClient := warmHTTPClient(ep, 500*time.Millisecond)
	probeReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://askx-warm/status", nil)
	if err != nil {
		return nil, "", false
	}
	probeReq.Header.Set("Authorization", "Bearer "+ep.Token)
	probeResp, err := probeClient.Do(probeReq)
	if err != nil {
		return nil, "", false
	}
	probeResp.Body.Close()
	if probeResp.StatusCode != http.StatusOK {
		return nil, "", false
	}

	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		absCwd = cwd
	}
	reqTimeout := 10 * time.Minute
	if p.TimeoutMs > 0 {
		reqTimeout = time.Duration(p.TimeoutMs)*time.Millisecond + 30*time.Second
	}
	rpcClient := warmHTTPClient(ep, reqTimeout)
	modelLabel := warmModelLabel(p)

	gen := func(req tn.InProcessRequest) (tn.InProcessResponse, error) {
		payload := warmGenerateRequest{
			ProfileName: profileName,
			Profile:     p,
			Cwd:         absCwd,
			Request:     req,
		}
		b, err := json.Marshal(payload)
		if err != nil {
			return tn.InProcessResponse{}, fmt.Errorf("warm encode: %w", err)
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://askx-warm/generate", bytes.NewReader(b))
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+ep.Token)
		httpResp, err := rpcClient.Do(httpReq)
		if err != nil {
			return tn.InProcessResponse{}, fmt.Errorf("warm daemon rpc: %w", err)
		}
		defer httpResp.Body.Close()
		var outResp warmGenerateResponse
		if err := json.NewDecoder(httpResp.Body).Decode(&outResp); err != nil {
			return tn.InProcessResponse{}, fmt.Errorf("warm decode: %w", err)
		}
		if httpResp.StatusCode != http.StatusOK || outResp.Error != "" {
			if outResp.Error != "" {
				return tn.InProcessResponse{}, errors.New(outResp.Error)
			}
			return tn.InProcessResponse{}, fmt.Errorf("warm daemon status %d", httpResp.StatusCode)
		}
		return outResp.Response, nil
	}
	return gen, modelLabel, true
}

func warmModelLabel(p Profile) string {
	preset := strings.ToLower(strings.TrimSpace(p.Preset))
	base := ""
	if p.Command != "" {
		base = filepath.Base(p.Command)
	}
	return firstNonEmpty(p.Model, preset, base, p.Style)
}

// warmCmd handles: askx warm start [--ttl 10m] [--foreground] | stop | status | serve [--ttl 10m].
func warmCmd(args []string, o IO) int {
	h := home(o.Env)
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "status":
		st, err := WarmStatusLib(context.Background(), h)
		if err != nil {
			return fail(o, ExitError, "warm status: %v", err)
		}
		return out(o, map[string]any{
			"status":      "ok",
			"running":     st.Running,
			"pid":         st.PID,
			"network":     st.Network,
			"address":     st.Address,
			"ttl":         st.TTL,
			"started_at":  st.StartedAt,
			"idle_for_ms": st.IdleForMs,
			"sessions":    st.Sessions,
		})
	case "stop":
		res, err := WarmStopLib(context.Background(), h)
		if err != nil {
			return fail(o, ExitError, "warm stop: %v", err)
		}
		return out(o, map[string]any{
			"status":  "ok",
			"stopped": res.Stopped,
			"running": res.Running,
			"pid":     res.PID,
		})
	case "start":
		fs := flag.NewFlagSet("warm start", flag.ContinueOnError)
		fs.SetOutput(o.Stderr)
		var ttlStr string
		var foreground bool
		fs.StringVar(&ttlStr, "ttl", defaultWarmTTL.String(), "idle auto-shutdown duration (e.g. 10m)")
		fs.BoolVar(&foreground, "foreground", false, "run daemon in the foreground instead of detaching")
		if err := fs.Parse(args[1:]); err != nil {
			return fail(o, ExitUsage, "%v", err)
		}
		ttl, err := time.ParseDuration(ttlStr)
		if err != nil || ttl <= 0 {
			return fail(o, ExitUsage, "invalid --ttl %q (use e.g. 10m, 30s)", ttlStr)
		}
		if foreground {
			return serveWarmForeground(h, ttl, o)
		}
		st, err := WarmStartLib(context.Background(), WarmOptions{Home: h, TTL: ttl, Env: o.Env})
		if err != nil {
			return fail(o, ExitError, "warm start: %v", err)
		}
		return out(o, map[string]any{
			"status":     "ok",
			"running":    st.Running,
			"pid":        st.PID,
			"network":    st.Network,
			"address":    st.Address,
			"ttl":        st.TTL,
			"started_at": st.StartedAt,
		})
	case "serve":
		fs := flag.NewFlagSet("warm serve", flag.ContinueOnError)
		fs.SetOutput(o.Stderr)
		var ttlStr string
		fs.StringVar(&ttlStr, "ttl", defaultWarmTTL.String(), "idle auto-shutdown duration")
		if err := fs.Parse(args[1:]); err != nil {
			return fail(o, ExitUsage, "%v", err)
		}
		ttl, err := time.ParseDuration(ttlStr)
		if err != nil || ttl <= 0 {
			return fail(o, ExitUsage, "invalid --ttl %q", ttlStr)
		}
		return serveWarmForeground(h, ttl, o)
	default:
		return fail(o, ExitUsage, "unknown: askx warm %s (start|stop|status)", args[0])
	}
}

func serveWarmForeground(homeDir string, ttl time.Duration, o IO) int {
	releaseJob := setupDaemonProcessGroup()
	defer releaseJob()

	ctx, stop := signal.NotifyContext(context.Background(), warmSignals()...)
	defer stop()

	ws, err := StartWarmServer(ctx, WarmOptions{Home: homeDir, TTL: ttl, Env: o.Env})
	if err != nil {
		return fail(o, ExitError, "warm serve: %v", err)
	}
	<-ws.Done()
	return ExitOK
}
