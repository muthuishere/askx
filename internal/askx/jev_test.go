package askx

import (
	"errors"
	"testing"
)

func TestJevProfileType(t *testing.T) {
	p := Profile{Type: "jev", Style: "typesafe", BaseURL: "http://x"}
	if err := resolveProfileExt(t.TempDir(), "j", &p); !errors.Is(err, ErrConfig) {
		t.Fatalf("completion use of a jev profile must be a config error, got %v", err)
	}
	if err := validateJevProfile("j", Profile{Type: "jev", Style: "openai", BaseURL: "u"}); err == nil {
		t.Fatal("style openai must be rejected for type jev")
	}
	if err := validateJevProfile("j", Profile{Type: "jev", Style: "cloudflare", BaseURL: "u"}); err != nil {
		t.Fatal(err)
	}
}
