// Minimal programmatic use of askx: profile, prompt, session, attachments, harness,
// structured result and error classification. The CLI uses the same code (askx.Ask).
//
//	go run ./examples/vision -profile codex-cli -attach ./shot.png "What text is in this image?"
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/muthuishere/askx"
)

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

func main() {
	profile := flag.String("profile", "", "profile name (default: the configured default)")
	session := flag.String("session", "", "session id to continue")
	harness := flag.String("coretools", "", "toolnexus | freehand | codemode | raw")
	var attach list
	flag.Var(&attach, "attach", "image/PDF: path, https URL, data: URI or b64:FILE (repeatable)")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := askx.Ask(ctx, askx.Request{
		Profile:     *profile,
		Prompt:      strings.Join(flag.Args(), " "),
		Session:     *session,
		CoreTools:   *harness,
		Attachments: attach,
		// Schema: `{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`,
	})
	switch {
	case errors.Is(err, askx.ErrConfig):
		log.Fatalf("configuration or unsupported backend (exit %d): %v", askx.ExitConfig, err)
	case errors.Is(err, askx.ErrPolicyDenied):
		log.Fatalf("policy denied: %v", err)
	case err != nil:
		log.Fatal(err)
	}
	fmt.Println(res.Answer)
	fmt.Fprintf(os.Stderr, "profile=%s model=%s turns=%d session=%s\n", res.Profile, res.Model, res.Turns, res.Session)
}
