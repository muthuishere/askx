package askx

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHelperWarmACP is a fake ACP subprocess that reports its own OS PID and
// turn count so tests can prove warm process reuse, serialization, and clean
// teardown.
func TestHelperWarmACP(t *testing.T) {
	if os.Getenv("ASKX_FAKE_WARM_ACP") != "1" {
		return
	}
	delayMs, _ := strconv.Atoi(os.Getenv("ASKX_FAKE_WARM_DELAY_MS"))
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(os.Stdout)
	pid := os.Getpid()
	turn := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion":   1,
					"agentCapabilities": map[string]any{},
				},
			})
		case "session/new":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"sessionId": "warm-sess-1"},
			})
		case "session/set_mode", "session/set_config_option", "session/set_model":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{},
			})
		case "session/prompt":
			turn++
			if delayMs > 0 {
				time.Sleep(time.Duration(delayMs) * time.Millisecond)
			}
			var p struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(req.Params, &p)
			joined := ""
			for _, b := range p.Prompt {
				joined += b.Text
			}
			marker := extractMarker(joined)
			reply := fmt.Sprintf("pid=%d turn=%d marker=%s", pid, turn, marker)
			if strings.Contains(joined, "<openai_request") {
				reply = fmt.Sprintf(`<openai_response>{"role":"assistant","content":%q}</openai_response>`, reply)
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "warm-sess-1",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": reply},
					},
				},
			})
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"stopReason": "end_turn"},
			})
		}
	}
	os.Exit(0)
}

// TestHelperWarmStreamCLI acts as a fake stream-json CLI (like `claude -p --input-format stream-json`)
// when ASKX_FAKE_WARM_CLI=1. When stdin contains NDJSON user lines it stays alive across turns;
// otherwise it falls back to one-shot mode so cold fallback works with the same profile.
func TestHelperWarmStreamCLI(t *testing.T) {
	if os.Getenv("ASKX_FAKE_WARM_CLI") != "1" {
		return
	}
	pid := os.Getpid()
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(os.Stdout)
	turn := 0
	var rawBuf strings.Builder
	isStream := false
	for sc.Scan() {
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		if !isStream && strings.HasPrefix(trimmed, `{"message":`) || strings.HasPrefix(trimmed, `{"type":"user"`) {
			isStream = true
		}
		if isStream {
			if trimmed == "" {
				continue
			}
			var msg struct {
				Type    string `json:"type"`
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			}
			if err := json.Unmarshal([]byte(trimmed), &msg); err != nil {
				continue
			}
			turn++
			marker := extractMarker(msg.Message.Content)
			content := fmt.Sprintf("cli-pid=%d turn=%d marker=%s", pid, turn, marker)
			resp := fmt.Sprintf(`<openai_response>{"role":"assistant","content":%q}</openai_response>`, content)
			_ = enc.Encode(map[string]any{
				"type":   "result",
				"result": resp,
			})
			continue
		}
		rawBuf.WriteString(line)
		rawBuf.WriteByte('\n')
	}
	if !isStream {
		marker := extractMarker(rawBuf.String())
		content := fmt.Sprintf("cli-pid=%d turn=1 marker=%s", pid, marker)
		fmt.Printf("<openai_response>{\"role\":\"assistant\",\"content\":%q}</openai_response>\n", content)
	}
	os.Exit(0)
}

// TestHelperWarmDaemon runs the real warm daemon foreground loop in a separate
// OS subprocess when ASKX_WARM_TEST_DAEMON=1.
func TestHelperWarmDaemon(t *testing.T) {
	if os.Getenv("ASKX_WARM_TEST_DAEMON") != "1" {
		return
	}
	h := os.Getenv("ASKX_HOME")
	ttl, err := time.ParseDuration(os.Getenv("ASKX_WARM_TEST_TTL"))
	if err != nil || ttl <= 0 {
		ttl = 30 * time.Second
	}
	code := serveWarmForeground(h, ttl, IO{
		Stdin:  strings.NewReader(""),
		Stdout: io.Discard,
		Stderr: io.Discard,
		Env:    os.Getenv,
	})
	os.Exit(code)
}

func extractMarker(s string) string {
	idx := strings.Index(s, "MARKER:")
	if idx < 0 {
		return "none"
	}
	rest := s[idx+len("MARKER:"):]
	for i, r := range rest {
		if r == ' ' || r == '\n' || r == '\r' || r == '"' || r == '<' || r == '}' {
			return rest[:i]
		}
	}
	return strings.TrimSpace(rest)
}

func parsePIDAndTurn(t *testing.T, out string) (pid, turn int) {
	t.Helper()
	for _, field := range strings.Fields(strings.TrimSpace(out)) {
		if strings.HasPrefix(field, "pid=") {
			v, err := strconv.Atoi(strings.TrimPrefix(field, "pid="))
			if err != nil {
				t.Fatalf("parse pid from %q: %v", out, err)
			}
			pid = v
		}
		if strings.HasPrefix(field, "cli-pid=") {
			v, err := strconv.Atoi(strings.TrimPrefix(field, "cli-pid="))
			if err != nil {
				t.Fatalf("parse cli-pid from %q: %v", out, err)
			}
			pid = v
		}
		if strings.HasPrefix(field, "turn=") {
			v, err := strconv.Atoi(strings.TrimPrefix(field, "turn="))
			if err != nil {
				t.Fatalf("parse turn from %q: %v", out, err)
			}
			turn = v
		}
	}
	if pid == 0 || turn == 0 {
		t.Fatalf("missing pid or turn in %q", out)
	}
	return pid, turn
}

func writeWarmACPConfig(t *testing.T, homeDir string, delayMs int) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	yamlCfg := fmt.Sprintf(`default_profile: acp-warm
profiles:
  acp-warm:
    style: acp
    command: %q
    args: ["-test.run=^TestHelperWarmACP$"]
    model: fake-warm-acp
    env:
      ASKX_FAKE_WARM_ACP: "1"
      ASKX_FAKE_WARM_DELAY_MS: %q
  cli-warm:
    style: cli
    command: %q
    args: ["-test.run=^TestHelperWarmStreamCLI$", "--", "--input-format", "stream-json"]
    model: fake-warm-cli
    env:
      ASKX_FAKE_WARM_CLI: "1"
`, exe, strconv.Itoa(delayMs), exe)
	if err := os.WriteFile(filepath.Join(homeDir, "profiles.yaml"), []byte(yamlCfg), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestWarmDaemonReusesSingleChildPIDAndFallsBackCold(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	writeWarmACPConfig(t, homeDir, 0)

	// 1. Start warm daemon and verify socket permissions on Unix.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ws, err := StartWarmServer(ctx, WarmOptions{Home: homeDir, TTL: 2 * time.Minute})
	if err != nil {
		t.Fatalf("StartWarmServer: %v", err)
	}
	defer ws.Stop()

	netw, addr := ws.Endpoint()
	if runtime.GOOS != "windows" {
		if netw != "unix" {
			t.Fatalf("expected unix socket on %s, got %q", runtime.GOOS, netw)
		}
		fi, err := os.Stat(addr)
		if err != nil {
			t.Fatalf("stat socket: %v", err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600 socket permissions, got %#o", perm)
		}
	}

	// 2. Two separate askx invocations share 1 ACP child PID.
	out1, err1, code1 := runRaw(homeDir, nil, "-p", "acp-warm", "--no-tools", "--workdir", workDir, "MARKER:first")
	if code1 != ExitOK {
		t.Fatalf("call 1 failed: code=%d out=%q err=%q", code1, out1, err1)
	}
	pid1, turn1 := parsePIDAndTurn(t, out1)

	out2, err2, code2 := runRaw(homeDir, nil, "-p", "acp-warm", "--no-tools", "--workdir", workDir, "MARKER:second")
	if code2 != ExitOK {
		t.Fatalf("call 2 failed: code=%d out=%q err=%q", code2, out2, err2)
	}
	pid2, turn2 := parsePIDAndTurn(t, out2)

	if pid1 != pid2 {
		t.Fatalf("expected warm reuse (same child PID), got pid1=%d pid2=%d", pid1, pid2)
	}
	if turn1 != 1 || turn2 != 2 {
		t.Fatalf("expected sequential warm turns 1 and 2, got %d and %d", turn1, turn2)
	}

	// Verify `askx warm status` reports running + 1 session with 2 requests.
	stOut, stErr, stCode := runRaw(homeDir, nil, "warm", "status")
	if stCode != ExitOK {
		t.Fatalf("warm status failed: code=%d out=%q err=%q", stCode, stOut, stErr)
	}
	var stResp struct {
		Running  bool              `json:"running"`
		Sessions []WarmSessionInfo `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(stOut), &stResp); err != nil {
		t.Fatalf("unmarshal warm status: %v (%s)", err, stOut)
	}
	if !stResp.Running || len(stResp.Sessions) != 1 || stResp.Sessions[0].Requests != 2 {
		t.Fatalf("unexpected warm status: %+v", stResp)
	}

	// 3. Stop daemon and verify transparent fallback to cold spawn with zero error.
	ws.Stop()

	cold1, cerr1, ccode1 := runRaw(homeDir, nil, "-p", "acp-warm", "--no-tools", "--workdir", workDir, "MARKER:cold1")
	if ccode1 != ExitOK {
		t.Fatalf("cold fallback 1 failed: code=%d out=%q err=%q", ccode1, cold1, cerr1)
	}
	cpid1, cturn1 := parsePIDAndTurn(t, cold1)

	cold2, cerr2, ccode2 := runRaw(homeDir, nil, "-p", "acp-warm", "--no-tools", "--workdir", workDir, "MARKER:cold2")
	if ccode2 != ExitOK {
		t.Fatalf("cold fallback 2 failed: code=%d out=%q err=%q", ccode2, cold2, cerr2)
	}
	cpid2, cturn2 := parsePIDAndTurn(t, cold2)

	if cpid1 == cpid2 {
		t.Fatalf("expected distinct cold child PIDs when daemon stopped, got %d and %d", cpid1, cpid2)
	}
	if cturn1 != 1 || cturn2 != 1 {
		t.Fatalf("expected fresh turn=1 on each cold spawn, got %d and %d", cturn1, cturn2)
	}
}

func TestWarmDaemonStopCleansUpDaemonAndChildWithNoOrphans(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	writeWarmACPConfig(t, homeDir, 0)

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	origSpawn := warmDaemonSpawnFunc
	warmDaemonSpawnFunc = func(h string, ttl time.Duration, _ func(string) string) (*exec.Cmd, error) {
		cmd := exec.Command(exe, "-test.run=^TestHelperWarmDaemon$")
		cmd.Env = append(os.Environ(),
			"ASKX_WARM_TEST_DAEMON=1",
			"ASKX_HOME="+h,
			"ASKX_WARM_TEST_TTL="+ttl.String(),
		)
		configureDaemonCmd(cmd)
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return cmd, nil
	}
	defer func() { warmDaemonSpawnFunc = origSpawn }()

	// Start real subprocess daemon via `askx warm start`.
	startOut, startErr, startCode := runRaw(homeDir, nil, "warm", "start", "--ttl", "1m")
	if startCode != ExitOK {
		t.Fatalf("warm start failed: code=%d out=%q err=%q", startCode, startOut, startErr)
	}
	var startResp struct {
		Running bool `json:"running"`
		PID     int  `json:"pid"`
	}
	if err := json.Unmarshal([]byte(startOut), &startResp); err != nil {
		t.Fatalf("unmarshal start: %v (%s)", err, startOut)
	}
	if !startResp.Running || startResp.PID <= 0 {
		t.Fatalf("expected running daemon with PID, got %+v", startResp)
	}
	daemonPID := startResp.PID
	defer func() {
		// Safety net if test fails before stop.
		_, _ = WarmStopLib(context.Background(), homeDir)
	}()

	// Trigger a warm ACP child process and capture its PID.
	out1, err1, code1 := runRaw(homeDir, nil, "-p", "acp-warm", "--no-tools", "--workdir", workDir, "MARKER:orphan-check")
	if code1 != ExitOK {
		t.Fatalf("acp warm call failed: code=%d out=%q err=%q", code1, out1, err1)
	}
	childPID, _ := parsePIDAndTurn(t, out1)
	if !processAlive(daemonPID) {
		t.Fatalf("expected daemon PID %d to be alive", daemonPID)
	}
	if !processAlive(childPID) {
		t.Fatalf("expected child PID %d to be alive", childPID)
	}

	// Stop daemon via `askx warm stop` and verify both daemon and child exit cleanly.
	stopOut, stopErr, stopCode := runRaw(homeDir, nil, "warm", "stop")
	if stopCode != ExitOK {
		t.Fatalf("warm stop failed: code=%d out=%q err=%q", stopCode, stopOut, stopErr)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(daemonPID) && !processAlive(childPID) {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if processAlive(daemonPID) {
		t.Fatalf("daemon PID %d still alive after warm stop", daemonPID)
	}
	if processAlive(childPID) {
		t.Fatalf("orphan child PID %d still alive after warm stop", childPID)
	}

	// Confirm status reports not running and metadata file is gone.
	st, err := WarmStatusLib(context.Background(), homeDir)
	if err != nil || st.Running {
		t.Fatalf("expected stopped status, got st=%+v err=%v", st, err)
	}
	if _, err := os.Stat(warmMetaPath(homeDir)); !os.IsNotExist(err) {
		t.Fatalf("expected warm.json removed, stat err=%v", err)
	}
}

func TestWarmDaemonSerializesConcurrentSameProfileRequests(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	writeWarmACPConfig(t, homeDir, 40)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ws, err := StartWarmServer(ctx, WarmOptions{Home: homeDir, TTL: 2 * time.Minute})
	if err != nil {
		t.Fatalf("StartWarmServer: %v", err)
	}
	defer ws.Stop()

	const n = 4
	var wg sync.WaitGroup
	pids := make([]int, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			marker := fmt.Sprintf("req%d", idx)
			res, err := Execute(ctx, Request{
				Home:    homeDir,
				Profile: "acp-warm",
				Workdir: workDir,
				NoTools: true,
				Prompt:  "MARKER:" + marker,
			})
			if err != nil {
				errs[idx] = err
				return
			}
			if !strings.Contains(res.Answer, "marker="+marker) {
				errs[idx] = fmt.Errorf("interleaved response for %s: got %q", marker, res.Answer)
				return
			}
			pid, _ := parsePIDAndTurn(t, res.Answer)
			pids[idx] = pid
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent request %d failed: %v", i, err)
		}
	}
	for i := 1; i < n; i++ {
		if pids[i] != pids[0] {
			t.Fatalf("expected all concurrent requests to share 1 child PID, got %v", pids)
		}
	}
}

func TestWarmDaemonIdleTTLAutoShutdown(t *testing.T) {
	homeDir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ws, err := StartWarmServer(ctx, WarmOptions{Home: homeDir, TTL: 120 * time.Millisecond})
	if err != nil {
		t.Fatalf("StartWarmServer: %v", err)
	}

	select {
	case <-ws.Done():
	case <-time.After(3 * time.Second):
		ws.Stop()
		t.Fatal("warm daemon did not auto-exit after idle TTL")
	}

	st, err := WarmStatusLib(context.Background(), homeDir)
	if err != nil || st.Running {
		t.Fatalf("expected daemon stopped after TTL, got st=%+v err=%v", st, err)
	}
}

func TestWarmDaemonReusesStreamJSONCLIProcess(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	writeWarmACPConfig(t, homeDir, 0)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ws, err := StartWarmServer(ctx, WarmOptions{Home: homeDir, TTL: 2 * time.Minute})
	if err != nil {
		t.Fatalf("StartWarmServer: %v", err)
	}
	defer ws.Stop()

	out1, err1, code1 := runRaw(homeDir, nil, "-p", "cli-warm", "--no-tools", "--workdir", workDir, "MARKER:c1")
	if code1 != ExitOK {
		t.Fatalf("cli warm 1 failed: code=%d out=%q err=%q", code1, out1, err1)
	}
	pid1, turn1 := parsePIDAndTurn(t, out1)

	out2, err2, code2 := runRaw(homeDir, nil, "-p", "cli-warm", "--no-tools", "--workdir", workDir, "MARKER:c2")
	if code2 != ExitOK {
		t.Fatalf("cli warm 2 failed: code=%d out=%q err=%q", code2, out2, err2)
	}
	pid2, turn2 := parsePIDAndTurn(t, out2)

	if pid1 != pid2 {
		t.Fatalf("expected warm stream-json CLI reuse (same PID), got %d and %d", pid1, pid2)
	}
	if turn1 != 1 || turn2 != 2 {
		t.Fatalf("expected turns 1 and 2, got %d and %d", turn1, turn2)
	}

	// Stop daemon and verify transparent fallback to cold CLI execution.
	ws.Stop()
	coldOut, coldErr, coldCode := runRaw(homeDir, nil, "-p", "cli-warm", "--no-tools", "--workdir", workDir, "MARKER:c3")
	if coldCode != ExitOK {
		t.Fatalf("cli cold fallback failed: code=%d out=%q err=%q", coldCode, coldOut, coldErr)
	}
	cpid, cturn := parsePIDAndTurn(t, coldOut)
	if cpid == pid1 || cturn != 1 {
		t.Fatalf("expected new cold CLI PID and turn=1, got pid=%d turn=%d", cpid, cturn)
	}
}
