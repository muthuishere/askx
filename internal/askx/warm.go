package askx

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// The warm backends askx serve keeps between the calls of a session (spec section 11): an ACP
// agent, which ToolNexus keeps as one session of one process, and a CLI that speaks stream-json,
// which stays up and takes one user message after another. The pool that holds them is in
// warm_pool.go; nothing else in askx keeps a process after its call.

const defaultWarmTTL = 10 * time.Minute

// isWarmCLIProfile reports whether a style=cli profile supports a persistent
// stream-json warm subprocess (currently the claude preset or any CLI profile
// whose args include stream-json).
func isWarmCLIProfile(p backend) bool {
	if !strings.EqualFold(strings.TrimSpace(p.Style), "cli") {
		return false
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

// warmStreamer is a warm session that can stream a turn: an ACP agent can, a stream-json CLI
// answers a turn whole.
type warmStreamer interface {
	GenerateStream(ctx context.Context, req tn.InProcessRequest, emit func(tn.StreamEvent)) (tn.InProcessResponse, error)
}

type warmACPBackend struct {
	adapter *acpAdapter
}

func (b *warmACPBackend) GenerateStream(ctx context.Context, req tn.InProcessRequest, emit func(tn.StreamEvent)) (tn.InProcessResponse, error) {
	return b.adapter.GenerateStream(ctx, req, emit)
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
	shown   map[string]int // the pictures and PDFs this process has been given, by hash, and their number
}

func buildWarmStreamCLIAdapter(p backend, cwd string, vars []string) (*warmStreamCLIAdapter, string, error) {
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
	cmd.Env = withVars(append(os.Environ(), envMapToSlice(p.Env)...), vars)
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

// withMedia adds what the request has attached to the prompt. The process remembers, and every request
// repeats the whole conversation, so each file is given once and named by its number after that.
func (a *warmStreamCLIAdapter) withMedia(prompt string, media []any) (any, error) {
	if len(media) == 0 {
		return prompt, nil
	}
	note, blocks := "\nThe request has attached files, which you see yourself: open nothing and call no function for them. Its \"[attached ... block]\" marks stand, in order, for", []any{}
	for i, m := range media {
		typ, data, err := mediaData(m, true)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(data))
		key := hex.EncodeToString(sum[:])
		n, seen := a.shown[key]
		if !seen {
			if a.shown == nil {
				a.shown = map[string]int{}
			}
			n = len(a.shown) + 1
			a.shown[key] = n
			kind := "image"
			if typ == "application/pdf" {
				kind = "document"
			}
			blocks = append(blocks, map[string]any{"type": "text", "text": fmt.Sprintf("File %d:", n)},
				map[string]any{"type": kind, "source": map[string]any{"type": "base64", "media_type": typ, "data": data}})
		}
		if i > 0 {
			note += ","
		}
		note += fmt.Sprintf(" file %d", n)
	}
	note += ". A file is shown once in this conversation, after the message that first had it.\n"
	return append([]any{map[string]any{"type": "text", "text": prompt + note}}, blocks...), nil
}

// sendPrompt sends one user message: a string, or a list of content blocks.
func (a *warmStreamCLIAdapter) sendPrompt(prompt any) (string, error) {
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
	sanitized, media := extractMediaFromBody(req.Body)
	body, err := json.MarshalIndent(sanitized, "", "  ")
	if err != nil {
		return tn.InProcessResponse{}, fmt.Errorf("warm cli adapter: encode request: %w", err)
	}
	var lastBad string
	var lastCause error
	for attempt := 0; attempt <= a.repairs; attempt++ {
		prompt := buildCLIAdapterPrompt(body, lastBad, lastCause)
		content, err := a.withMedia(prompt, media)
		if err != nil {
			return tn.InProcessResponse{}, err
		}
		reply, err := a.sendPrompt(content)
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

func warmSessionKey(profileName string, p backend, cwd string) string {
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
