package askx

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// terminalApprover asks a person at the terminal: the request on stderr, the answer from stdin.
// The request is the one that would run: it is shown whole, and a part that looks like a secret on demand.
// It is used only where both are a terminal, so a prompt piped in is never taken for an answer.
// One reader serves every question of the process, so nothing it has buffered is lost between
// two of them.
func terminalApprover(in io.Reader, out io.Writer) Approver {
	var mu sync.Mutex
	rd := bufio.NewReader(in)
	return func(req PendingRequest) (bool, string) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintln(out, "askx:", line(req.Prompt))
		hidden := hidesPart(req.Data)
		showArgs(out, viewData(req.Data, hideSecrets))
		for {
			if hidden {
				fmt.Fprint(out, "a part is hidden because it looks like a secret; type show to see all of it\napprove? [y/N/show] ")
			} else {
				fmt.Fprint(out, "approve? [y/N] ")
			}
			said, err := rd.ReadString('\n')
			if err != nil && said == "" {
				fmt.Fprintln(out)
				return false, "no answer"
			}
			switch strings.ToLower(strings.TrimSpace(said)) {
			case "y", "yes":
				if !hidden {
					return true, ""
				}
				continue // nobody approves what they were not shown
			case "show":
				showArgs(out, req.Data)
				hidden = false
				continue
			}
			return false, "declined"
		}
	}
}

// showArgs prints the arguments of a request, whole.
func showArgs(out io.Writer, data map[string]any) {
	args, _ := data["arguments"].(map[string]any)
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(out, "  %s: %s\n", line(k), line(fmt.Sprint(args[k])))
	}
}

// line is a text on one line, with everything written out that a terminal would obey or not show.
func line(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString("\\n")
		case r == '\t':
			b.WriteString("\\t")
		case r != ' ' && !unicode.IsGraphic(r) || r == unicode.ReplacementChar || r != ' ' && unicode.Is(unicode.Zs, r):
			fmt.Fprintf(&b, "\\u{%X}", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
