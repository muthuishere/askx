package askx

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

// terminalApprover asks a person at the terminal: the request on stderr, the answer from stdin.
// It is used only where both are a terminal, so a prompt piped in is never taken for an answer.
// One reader serves every question of the process, so nothing it has buffered is lost between
// two of them.
func terminalApprover(in io.Reader, out io.Writer) Approver {
	var mu sync.Mutex
	rd := bufio.NewReader(in)
	return func(req PendingRequest) (bool, string) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintln(out, "askx:", req.Prompt)
		if args, ok := req.Data["arguments"].(map[string]any); ok {
			keys := make([]string, 0, len(args))
			for k := range args {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(out, "  %s: %s\n", k, argLine(args[k]))
			}
		}
		fmt.Fprint(out, "approve? [y/N] ")
		line, err := rd.ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(out)
			return false, "no answer"
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return true, ""
		}
		return false, "declined"
	}
}

// argLine is one argument of a request as a line: cut where it is long, on one line where it has
// several.
func argLine(v any) string {
	s := fmt.Sprint(v)
	s = strings.ReplaceAll(s, "\n", "\\n")
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
