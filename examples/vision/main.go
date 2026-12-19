// Minimal programmatic use of askx: profile, prompt, session, attached files, tools mode,
// structured result and error classification. The CLI uses the same code.
//
//	go run ./examples/vision -profile codex-cli -f ./shot.png "What text is in this image?"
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
	tools := flag.String("tools", "", "standard | none | freehand | code")
	var files list
	flag.Var(&files, "f", "image, PDF or text file (repeatable)")
	flag.Parse()

	c, err := askx.New()
	if err != nil {
		log.Fatal(err)
	}
	opts := []askx.Option{askx.Profile(*profile), askx.Session(*session), askx.Tools(*tools)}
	for _, f := range files {
		opts = append(opts, askx.File(f))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := c.Ask(ctx, strings.Join(flag.Args(), " "), opts...)
	switch {
	case errors.Is(err, askx.ErrConfig):
		log.Fatalf("configuration or unsupported backend (exit %d): %v", askx.ExitConfig, err)
	case errors.Is(err, askx.ErrDenied):
		log.Fatalf("policy denied: %v", err)
	case err != nil:
		log.Fatal(err)
	}
	fmt.Println(res.Answer)
	fmt.Fprintf(os.Stderr, "profile=%s model=%s turns=%d session=%s\n", res.Profile, res.Model, res.Turns, res.Session)
}
