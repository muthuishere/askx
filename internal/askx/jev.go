package askx

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	jev "github.com/muthuishere/askx/internal/jev/cli"
)

// A profile with type: jev is a judgement endpoint (Jev / System One), used by "askx jev ..." (is, pick, rank, filter, ask, ...).
// For these profiles style is the Jev request/output format (typesafe | cloudflare), base_url the endpoint.
const typeJev = "jev"

func validateJevProfile(name string, p Profile) error {
	switch p.Style {
	case "", "typesafe", "cloudflare":
	default:
		return fmt.Errorf("%w: profile %q type jev: style must be typesafe or cloudflare (got %q)", ErrConfig, name, p.Style)
	}
	if p.BaseURL == "" {
		return fmt.Errorf("%w: profile %q type jev needs base_url", ErrConfig, name)
	}
	return nil
}

// jevOverlay writes a jevx config holding the askx type: jev profiles (plus any existing jevx config) and returns its path.
func jevOverlay(cfg *Config) (string, error) {
	base := map[string]any{}
	if b, err := os.ReadFile(jevConfigPath()); err == nil {
		_ = json.Unmarshal(b, &base)
	}
	profs, _ := base["profiles"].(map[string]any)
	if profs == nil {
		profs = map[string]any{}
	}
	for n, p := range cfg.Profiles {
		if p == nil || p.Type != typeJev {
			continue
		}
		jp := map[string]any{"url": p.BaseURL, "model": p.Model}
		if p.Style != "" {
			jp["style"] = p.Style
		}
		if p.KeyEnv != "" {
			jp["key_env"] = p.KeyEnv
		}
		profs[n] = jp
		if cfg.DefaultProfile == n {
			base["default_profile"] = n
		}
	}
	base["profiles"] = profs
	f, err := os.CreateTemp("", "askx-jev-*.json")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(base); err != nil {
		return "", err
	}
	return f.Name(), nil
}

func jevConfigPath() string {
	if p := os.Getenv("JEVX_CONFIG"); p != "" {
		return p
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config/jevx/config.json")
}

// jevCmd runs the JevX judgement CLI (ported into askx) with askx type: jev profiles available.
func jevCmd(args []string, o IO) int {
	if cfg, err := loadConfig(askxHome()); err == nil {
		if path, err := jevOverlay(cfg); err == nil {
			defer os.Remove(path)
			os.Setenv("JEVX_CONFIG", path)
		}
	}
	jev.Version = Version
	jev.Main(append([]string{"askx jev"}, args...))
	return ExitOK
}
