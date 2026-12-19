package askx

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
)

// multimodalExtensions maps supported binary attachment extensions (lowercase,
// with leading dot) to their MIME types. Every other extension on -f continues
// to be read as a UTF-8 text file.
var multimodalExtensions = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
	".pdf":  "application/pdf",
}

// isMultimodalFile reports whether path has a supported image or PDF extension.
func isMultimodalFile(path string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	mime, ok := multimodalExtensions[ext]
	return mime, ok
}

// promptInput holds the assembled user input for one request: either plain text
// (when hasMedia is false) or an ordered slice of ToolNexus ContentParts
// preserving the exact order of prompt words, -f files (text and binary), and
// piped stdin.
type promptInput struct {
	text       string
	parts      []tn.ContentPart
	partLabels []string // parallel to parts; non-empty for media parts (basename for audit)
	hasMedia   bool
}

func (p promptInput) empty() bool {
	return !p.hasMedia && strings.TrimSpace(p.text) == ""
}

// auditPrompt returns a log-safe representation of the input for
// audit.log_content. Base64 attachment bytes are NEVER included.
func (p promptInput) auditPrompt() string {
	if !p.hasMedia {
		return p.text
	}
	var sections []string
	for i, part := range p.parts {
		if part.Type == tn.PartText {
			if s := strings.TrimSpace(part.Text); s != "" {
				sections = append(sections, s)
			}
			continue
		}
		label := ""
		if i < len(p.partLabels) && p.partLabels[i] != "" {
			label = p.partLabels[i]
		} else if part.Name != "" {
			label = part.Name
		} else {
			label = part.Type
		}
		sections = append(sections, fmt.Sprintf("[attachment: %s (%s, %d bytes)]", label, part.MimeType, part.Bytes()))
	}
	return strings.Join(sections, "\n\n")
}

// buildInput assembles the prompt, the -f files (text and multimodal, in the order given) and
// piped stdin into one input. A file named - is stdin: media when its bytes are an image or a
// PDF (or a data: URI), text otherwise. Stdin that no -f - consumed is the prompt when there is
// none, and a <stdin> section when there is one.
func buildInput(prompt string, files []string, o IO) (promptInput, error) {
	var inp promptInput
	var buf strings.Builder

	flushText := func() {
		if s := strings.TrimSpace(buf.String()); s != "" {
			inp.parts = append(inp.parts, tn.Text(s))
			inp.partLabels = append(inp.partLabels, "")
		}
		buf.Reset()
	}

	if prompt = strings.TrimSpace(prompt); prompt != "" {
		buf.WriteString(prompt)
	}

	stdinUsed := false
	readStdin := func() ([]byte, error) {
		stdinUsed = true
		if o.Stdin == nil {
			return nil, fmt.Errorf("-f -: no stdin available")
		}
		b, err := io.ReadAll(io.LimitReader(o.Stdin, 2*maxMediaBytes()+1))
		if err != nil {
			return nil, fmt.Errorf("read stdin: %v", err)
		}
		return b, nil
	}

	for _, p := range files {
		if p == "-" {
			if stdinUsed {
				return promptInput{}, fmt.Errorf("-f - can be given once")
			}
			data, err := readStdin()
			if err != nil {
				return promptInput{}, err
			}
			if len(data) == 0 {
				return promptInput{}, fmt.Errorf("read stdin: empty")
			}
			if sniffMIME(data[:min(len(data), 16)]) != "" || strings.HasPrefix(strings.TrimSpace(string(data[:min(len(data), 8)])), "data:") {
				part, err := decodeInlineMedia(data, "stdin")
				if err != nil {
					return promptInput{}, err
				}
				flushText()
				inp.parts = append(inp.parts, part)
				inp.partLabels = append(inp.partLabels, "stdin")
				inp.hasMedia = true
				continue
			}
			fmt.Fprintf(&buf, "\n\n<stdin>\n%s\n</stdin>", strings.TrimSpace(string(data)))
			continue
		}
		if strings.HasPrefix(p, attachPrefix) || strings.HasPrefix(p, memPrefix) {
			part, label, err := resolveRef(p, o)
			if err != nil {
				return promptInput{}, err
			}
			flushText()
			inp.parts = append(inp.parts, part)
			inp.partLabels = append(inp.partLabels, label)
			inp.hasMedia = true
			continue
		}
		if _, ok := isMultimodalFile(p); ok {
			part, err := loadMediaPart(p)
			if err != nil {
				return promptInput{}, err
			}
			flushText()
			inp.parts = append(inp.parts, part)
			inp.partLabels = append(inp.partLabels, filepath.Base(p))
			inp.hasMedia = true
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return promptInput{}, fmt.Errorf("read input %s: %v", p, err)
		}
		fmt.Fprintf(&buf, "\n\n<file path=%q>\n%s\n</file>", p, data)
	}

	if o.StdinPiped && o.Stdin != nil && !stdinUsed {
		data, err := io.ReadAll(o.Stdin)
		if err != nil {
			return promptInput{}, fmt.Errorf("read stdin: %v", err)
		}
		if s := strings.TrimSpace(string(data)); s != "" {
			if buf.Len() == 0 && !inp.hasMedia {
				buf.WriteString(s)
			} else {
				fmt.Fprintf(&buf, "\n\n<stdin>\n%s\n</stdin>", s)
			}
		}
	}

	if inp.hasMedia {
		flushText()
		return inp, nil
	}
	inp.text = strings.TrimSpace(buf.String())
	return inp, nil
}

// loadMediaPart reads a supported image or PDF file into a ToolNexus
// ContentPart, returning an actionable I/O error on failure.
func loadMediaPart(path string) (tn.ContentPart, error) {
	info, err := os.Stat(path)
	if err != nil {
		return tn.ContentPart{}, fmt.Errorf("read input %s: %v", path, err)
	}
	if info.IsDir() {
		return tn.ContentPart{}, fmt.Errorf("read input %s: is a directory", path)
	}
	if info.Size() == 0 {
		return tn.ContentPart{}, fmt.Errorf("read input %s: file is empty", path)
	}
	if err := validateMediaFile(path); err != nil {
		return tn.ContentPart{}, fmt.Errorf("read input %v", err)
	}
	part := tn.File(path)
	if err := part.Validate(0); err != nil {
		return tn.ContentPart{}, fmt.Errorf("read input %s: %v", path, err)
	}
	return part, nil
}

// runClientInput executes a promptInput against a ToolNexus Client, preserving
// session history when sessionID is non-empty.
func runClientInput(ctx context.Context, client *tn.Client, inp promptInput, tk *tn.Toolkit, sessionID string) (tn.RunResult, error) {
	if !inp.hasMedia {
		if sessionID != "" {
			return client.Ask(ctx, inp.text, tk, sessionID)
		}
		return client.Run(ctx, inp.text, tk)
	}
	if sessionID == "" {
		return client.RunParts(ctx, inp.parts, tk)
	}
	st := client.ConversationStore()
	var history []any
	if st != nil {
		var err error
		history, err = st.Get(sessionID)
		if err != nil {
			return tn.RunResult{}, err
		}
	}
	res, err := client.RunPartsWithHistory(ctx, inp.parts, tk, history)
	if err != nil {
		return res, err
	}
	if st != nil {
		if err := st.Save(sessionID, res.Messages); err != nil {
			return res, err
		}
	}
	return res, nil
}
