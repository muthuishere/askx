package askx

import (
	"fmt"
	"strconv"
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
)

// withAttach appends --attach sources after the -f files, in the order given.
func withAttach(files, attach []string) []string {
	out := append([]string{}, files...)
	for _, a := range attach {
		out = append(out, attachRef(a))
	}
	return out
}

// resolveRef resolves an --attach or in-memory reference from the files list.
func resolveRef(ref string, o IO) (tn.ContentPart, string, error) {
	if strings.HasPrefix(ref, attachPrefix) {
		return resolveAttachment(strings.TrimPrefix(ref, attachPrefix), o)
	}
	i, err := strconv.Atoi(strings.TrimPrefix(ref, memPrefix))
	if err != nil || i < 0 || i >= len(o.media) {
		return tn.ContentPart{}, "", fmt.Errorf("bad in-memory attachment reference")
	}
	m := o.media[i]
	p, err := partFromBytes(m.Data, firstNonEmpty(m.Name, "media"), m.MIME)
	return p, firstNonEmpty(m.Name, "media"), err
}
