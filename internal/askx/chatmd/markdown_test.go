package chatmd

import (
	"regexp"
	"strings"
	"testing"
)

func html(src string) string {
	var b strings.Builder
	for _, s := range Render(src) {
		b.WriteString(s.HTML)
	}
	return b.String()
}

func TestRender_AnUntrustedAnswerCannotPutAnythingInThePage(t *testing.T) {
	for _, src := range []string{
		"<script>alert(1)</script>", "a <img src=x onerror=alert(1)> b", "<iframe src=//x></iframe>", "<a href=\"javascript:alert(1)\">x</a>",
		"[x](javascript:alert(1))", "[x](JaVaScRiPt:alert(1))", "[x](java&#115;cript:alert(1))", "[x](data:text/html,<script>1</script>)", "[x](/chat/api/state)", "[x](//evil.example)",
		"<javascript:alert(1)>", "![t](https://evil.example/t.png)", "[![t](https://evil.example/t.png)](javascript:1)", "[![t](https://evil.example/t.png)](https://ok.example)",
		"[x][r]\n\n[r]: javascript:alert(1)", "[x](https://a.example \"\" onclick=\"alert(1)\")", "`<script>`", "# msg\n\n## send {#send onclick=alert(1)}",
		"|a|\n|:-:|\n|<b onclick=1>x</b>|", "- [ ] <svg onload=alert(1)>", "[x](vbscript:1)", "<style>*{display:none}</style>",
	} {
		h := html(src)
		for _, tag := range regexp.MustCompile("(?s)<[^>]*>").FindAllString(h, -1) {
			if regexp.MustCompile(`(?i)^<(script|img|iframe|svg|style|b[ >])|\son\w+=|\sid=|\sstyle=|javascript:|data:|vbscript:`).MatchString(tag) {
				t.Errorf("%q gives %q", src, tag)
			}
			if m := regexp.MustCompile(`href="([^"]*)"`).FindStringSubmatch(tag); m != nil && !SafeURL(m[1]) {
				t.Errorf("%q links to %q", src, m[1])
			}
		}
	}
}

func TestRender_KeepsWhatWasSaid(t *testing.T) {
	h := html("### Fix\n\nSee [docs](https://a.example/x) and [this](javascript:1), ![a cup](https://e.example/c.png)\n\n|a|b|\n|:-:|---|\n|1|2|")
	for _, want := range []string{"<h3>Fix</h3>", `href="https://a.example/x"`, `target="_blank"`, `rel="noopener noreferrer"`, "and this,", "[image: a cup]", `<td align="center">1</td>`} {
		if !strings.Contains(h, want) {
			t.Errorf("no %s in %s", want, h)
		}
	}
	segs := Render("before\n\n```go\nif a < b {}\n```\nafter")
	if len(segs) != 3 || segs[1].Type != "code" || segs[1].Lang != "go" || segs[1].Code != "if a < b {}" {
		t.Errorf("%+v", segs)
	}
}
