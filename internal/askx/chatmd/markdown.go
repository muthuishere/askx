// Copyright the Klark authors. Licensed under the Apache License, Version 2.0; see LICENSE in this directory.
//
// Copied from Klark (https://github.com/muthuishere/klark), hub-go/chat/markdown.go and hub-go/chat/links.go.
// Changes made for Askx: headings get no id, so an answer cannot name an element of the page; table cells are
// aligned with an attribute, because the page allows no inline style; only the renderer for chat text is kept
// (no text from a terminal screen, no command output, no single HTML string); every link that is left opens in a
// new tab without a referrer, set on the parsed link instead of by editing the HTML.

// Package chatmd renders the markdown of an answer for the chat page. The text is untrusted.
package chatmd

import (
	"bytes"
	"net/url"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// Segment is a rendered piece of a message: "html", or a "code" block (lang and code, drawn with a label and a
// copy button).
type Segment struct {
	Type string `json:"type"`
	HTML string `json:"html,omitempty"`
	Lang string `json:"lang,omitempty"`
	Code string `json:"code,omitempty"`
}

// raw HTML is off by default (no html.WithUnsafe)
var md = goldmark.New(goldmark.WithExtensions(
	extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
	extension.Strikethrough, extension.TaskList, extension.Linkify))

// SafeURL allows only http, https and mailto.
func SafeURL(u string) bool {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return false
	}
	switch strings.ToLower(p.Scheme) {
	case "http", "https", "mailto":
		return true
	}
	return false
}

// Render renders markdown: raw HTML is not emitted, links keep only http, https and mailto, and images are never
// loaded (they become their alt text), so an answer cannot make the browser fetch anything. Code blocks come back
// as their own segments.
func Render(src string) []Segment {
	source := []byte(src)
	doc := md.Parser().Parse(text.NewReader(source))

	// Unsafe links and images lose their target but keep what they said.
	var bad []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		safe := func(u string) {
			if !SafeURL(u) {
				bad = append(bad, n)
				return
			}
			n.SetAttributeString("target", []byte("_blank"))
			n.SetAttributeString("rel", []byte("noopener noreferrer"))
		}
		switch v := n.(type) {
		case *ast.Image:
			bad = append(bad, n)
		case *ast.Link:
			safe(string(v.Destination))
		case *ast.AutoLink:
			u := string(v.URL(source))
			if v.AutoLinkType == ast.AutoLinkEmail {
				u = "mailto:" + u
			}
			safe(u)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range bad {
		label := ""
		switch v := n.(type) {
		case *ast.AutoLink:
			label = string(v.URL(source))
		case *ast.Image:
			label = "[image: " + plain(n, source) + "]"
		case *ast.Link:
			if label = plain(n, source); label == "" {
				label = string(v.Destination)
			}
		}
		if parent := n.Parent(); parent != nil {
			parent.ReplaceChild(parent, n, ast.NewString([]byte(label)))
		}
	}

	var segs []Segment
	var pending bytes.Buffer
	flush := func() {
		if pending.Len() > 0 {
			segs = append(segs, Segment{Type: "html", HTML: pending.String()})
			pending.Reset()
		}
	}
	code := func(n ast.Node) string {
		var b strings.Builder
		for i := 0; i < n.Lines().Len(); i++ {
			l := n.Lines().At(i)
			b.Write(l.Value(source))
		}
		return strings.TrimSuffix(b.String(), "\n")
	}
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		switch b := n.(type) {
		case *ast.FencedCodeBlock:
			flush()
			segs = append(segs, Segment{Type: "code", Lang: string(b.Language(source)), Code: code(n)})
		case *ast.CodeBlock:
			flush()
			segs = append(segs, Segment{Type: "code", Code: code(n)})
		default:
			_ = md.Renderer().Render(&pending, source, n)
		}
	}
	flush()
	return segs
}

// plain is the text inside a node, without its markup.
func plain(n ast.Node, source []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch v := c.(type) {
			case *ast.Text:
				b.Write(v.Segment.Value(source))
			case *ast.String:
				b.Write(v.Value)
			}
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}
