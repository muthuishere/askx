package testkit

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
)

// StreamCLIScript scripts a mock command-line tool that stays up and takes one user message
// after another as NDJSON on its stdin, the way `claude -p --input-format stream-json` does. It
// answers each with a result line. Started without such a message (a one-shot call of the same
// profile), it reads its whole stdin and prints the reply, as the mock CLI does.
type StreamCLIScript struct {
	// Replies answers the successive messages of one process; the last repeats. Put each reply
	// in the form the caller expects (the adapters of askx want an <openai_response> block).
	Replies []string `json:"replies"`
	// Log is an NDJSON file the process appends to: {"n":1,"pid":...,"text":...,"env":{...}} for
	// each message. n counts the messages of one process, so n 2 is a process that was reused.
	Log string `json:"log,omitempty"`
	// Env names environment variables to record with each message.
	Env []string `json:"env,omitempty"`
	// Files names environment variables that hold a file path; each message is logged with
	// {"files":{NAME: content}} as ACPScript.Files has it.
	Files []string `json:"files,omitempty"`
	// ExitAt makes the process leave without answering its n-th message: a session that dies.
	ExitAt int `json:"exit_at,omitempty"`
}

// Proc is the command line that starts this tool.
func (s StreamCLIScript) Proc(t testing.TB) Proc { return self(t, "streamcli", s) }

func (s StreamCLIScript) reply(n int) string {
	if len(s.Replies) == 0 {
		return ""
	}
	i := n - 1
	if i >= len(s.Replies) {
		i = len(s.Replies) - 1
	}
	return s.Replies[i]
}

// ServeStreamCLI plays the tool until its stdin closes and returns its exit code.
func ServeStreamCLI(in io.Reader, out io.Writer, s StreamCLIScript) int {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	enc := json.NewEncoder(out)
	var raw strings.Builder
	n := 0
	stream := false
	for sc.Scan() {
		var msg struct {
			Type    string `json:"type"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(sc.Text())), &msg) != nil || msg.Type != "user" {
			if !stream {
				raw.WriteString(sc.Text() + "\n")
			}
			continue
		}
		stream = true
		n++
		entry := map[string]any{"n": n, "pid": os.Getpid(), "text": msg.Message.Content}
		if len(s.Env) > 0 {
			env := map[string]string{}
			for _, k := range s.Env {
				env[k] = os.Getenv(k)
			}
			entry["env"] = env
		}
		if len(s.Files) > 0 {
			entry["files"] = readEnvFiles(s.Files)
		}
		appendLine(s.Log, entry)
		if s.ExitAt == n {
			return 0
		}
		_ = enc.Encode(map[string]any{"type": "result", "result": s.reply(n)})
	}
	if !stream {
		appendLine(s.Log, map[string]any{"n": 1, "pid": os.Getpid(), "text": raw.String()})
		_, _ = io.WriteString(out, s.reply(1)+"\n")
	}
	return 0
}
