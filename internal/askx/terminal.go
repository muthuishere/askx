package askx

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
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
	return strings.NewReplacer("\n", "\\n", "\t", "\\t").Replace(writtenOut(s))
}

// writtenOut is a text with everything written out that is not seen or changes how the rest is seen, such as a
// zero-width space or a mark that turns the direction. Line breaks and tabs stay.
func writtenOut(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r != '\n' && r != '\t' && unseen(r):
			fmt.Fprintf(&b, "\\u{%X}", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// unseen says whether a character does not show as one: a control, a direction mark, a zero-width or blank
// one, a space that is not the plain one, or one that stands for a byte that is no text.
func unseen(r rune) bool {
	return r != ' ' && unicode.Is(unicode.Zs, r) || !unicode.IsGraphic(r) || r == unicode.ReplacementChar || r == '\u2800' ||
		unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// asciiJSON is the same JSON with those characters escaped, so that printing it shows them.
func asciiJSON(b []byte) string {
	var o strings.Builder
	for _, r := range string(b) {
		if !unseen(r) {
			o.WriteRune(r)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&o, "\\u%04x", u)
		}
	}
	return o.String()
}
