package askx

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ToolCommand is a tool a profile gives to a native CLI agent: a fixed list of commands
// the model can only fill a query into. It replaces handing the agent a whole shell.
type ToolCommand struct {
	Name        string            `json:"name" yaml:"name"`
	Description string            `json:"description" yaml:"description"`
	Run         [][]string        `json:"run" yaml:"run"`                                   // argv lists, run in order, no shell; {{query}} and {{query_url}}
	Env         map[string]string `json:"env,omitempty" yaml:"env,omitempty"`               // extra env vars; names and ids only, not secrets
	TimeoutMs   int               `json:"timeout_ms,omitempty" yaml:"timeout_ms,omitempty"` // for the whole tool call, default 120000
}

const toolOutputMax = 12000 // characters handed back to the model

// validateCommands checks a profile's commands: only the muse CLI in native mode can use them.
func validateCommands(name string, p Profile) error {
	if len(p.Commands) == 0 {
		return nil
	}
	if p.Style != "cli" || !strings.EqualFold(p.Preset, "muse") || normCore(p) != CoreNative {
		return fmt.Errorf("profile %q: commands need style muse-cli and coretools native", name)
	}
	seen := map[string]bool{}
	for _, c := range p.Commands {
		if !styleNameRe.MatchString(c.Name) || seen[c.Name] {
			return fmt.Errorf("profile %q: command name %q must be unique and lowercase (a-z, 0-9, _ or -)", name, c.Name)
		}
		seen[c.Name] = true
		if len(c.Run) == 0 {
			return fmt.Errorf("profile %q: command %q has nothing to run", name, c.Name)
		}
		for _, argv := range c.Run {
			if len(argv) == 0 || argv[0] == "" || strings.Contains(argv[0], "{{") {
				return fmt.Errorf("profile %q: command %q: each run entry needs a fixed program name", name, c.Name)
			}
		}
	}
	return nil
}

// askxBinary is the askx executable that serves the commands. As a Go library the running
// program is not askx, so fall back to the one on PATH.
func askxBinary() (string, error) {
	if exe, err := os.Executable(); err == nil {
		if b := strings.TrimSuffix(filepath.Base(exe), ".exe"); b == "askx" {
			return exe, nil
		}
	}
	p, err := exec.LookPath("askx")
	if err != nil {
		return "", fmt.Errorf("profile commands need the askx program on PATH: %w", err)
	}
	return p, nil
}

// run executes the commands in order and returns the last one's output.
func (c ToolCommand) run(ctx context.Context, query string) (string, error) {
	timeout := 2 * time.Minute
	if c.TimeoutMs > 0 {
		timeout = time.Duration(c.TimeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fill := strings.NewReplacer("{{query_url}}", url.QueryEscape(query), "{{query}}", query)
	out := ""
	for _, tmpl := range c.Run {
		argv := make([]string, len(tmpl))
		for i, a := range tmpl {
			argv[i] = fill.Replace(a)
		}
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Env = append(os.Environ(), envMapToSlice(c.Env)...)
		cmd.WaitDelay = 2 * time.Second
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return "", fmt.Errorf("%s timed out after %s", argv[0], timeout)
			}
			return "", fmt.Errorf("%s: %v: %s", argv[0], err, firstLine(firstNonEmpty(strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String())), 300))
		}
		out = stdout.String()
	}
	if r := []rune(out); len(r) > toolOutputMax {
		out = string(r[:toolOutputMax]) + "\n[cut]"
	}
	return out, nil
}

// toolServerCmd is the hidden `askx tool-server FILE`: an MCP server over stdio that offers
// the commands in FILE. askx starts it through the CLI agent; people do not run it.
func toolServerCmd(args []string, o IO) int {
	if len(args) != 1 {
		return fail(o, ExitUsage, "usage: askx tool-server FILE")
	}
	b, err := os.ReadFile(args[0])
	if err != nil {
		return fail(o, ExitIO, "%v", err)
	}
	var cmds []ToolCommand
	if err := json.Unmarshal(b, &cmds); err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	if err := serveTools(cmds, o.Stdin, o.Stdout); err != nil {
		return ExitIO
	}
	return ExitOK
}

func serveTools(cmds []ToolCommand, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Protocol  string `json:"protocolVersion"`
				Name      string `json:"name"`
				Arguments struct {
					Query string `json:"query"`
				} `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || len(req.ID) == 0 {
			continue // not a request (notifications need no reply)
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			reply["result"] = map[string]any{"protocolVersion": firstNonEmpty(req.Params.Protocol, "2025-06-18"),
				"capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "askx", "version": Version}}
		case "ping":
			reply["result"] = map[string]any{}
		case "tools/list":
			list := []any{}
			for _, c := range cmds {
				list = append(list, map[string]any{"name": c.Name, "description": c.Description, "inputSchema": map[string]any{
					"type": "object", "required": []string{"query"},
					"properties": map[string]any{"query": map[string]any{"type": "string", "description": "short search words"}}}})
			}
			reply["result"] = map[string]any{"tools": list}
		case "tools/call":
			text, isErr := "no such tool: "+req.Params.Name, true
			for _, c := range cmds {
				if c.Name == req.Params.Name {
					t, err := c.run(context.Background(), req.Params.Arguments.Query)
					text, isErr = t, err != nil
					if err != nil {
						text = err.Error()
					}
				}
			}
			reply["result"] = map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isErr}
		default:
			reply["error"] = map[string]any{"code": -32601, "message": "method not found"}
		}
		if err := enc.Encode(reply); err != nil {
			return err
		}
	}
	return sc.Err()
}
