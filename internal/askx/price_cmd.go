package askx

import (
	"context"
	"sort"
	"strings"
	"time"
)

// priceCmd is askx config price [--refresh]: the cache of the price hook and, for every
// profile, the rates a call would be charged at and where they come from. A model the cache
// has no fresh answer for is asked of the hook, as a call would; --refresh clears the cache first.
func priceCmd(args []string, o IO, h string, cfg *Config) int {
	refresh := false
	for _, a := range args {
		if a != "--refresh" {
			return fail(o, ExitUsage, "usage: askx config price [--refresh]")
		}
		refresh = true
	}
	if refresh {
		if err := clearPriceCache(h); err != nil {
			return fail(o, ExitIO, "cannot clear the price cache: %v", err)
		}
	}
	lookup := envLookup(o.Env, loadEnvFiles(o.Env))
	pr := newPricer(h, cfg, o.Env, nil)

	type row struct {
		Profile  string `json:"profile"`
		Does     string `json:"does"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Source   string `json:"source"`
		Rates    Rates  `json:"rates"`
	}
	rows := []row{}
	for _, n := range cfg.names() {
		p := cfg.Profiles[n]
		url := p.URL
		expandVal(&url, lookup)
		m := Model{Provider: p.Provider, Model: backendOf(p, lookup).Model, Does: p.Does, Profile: n, URL: url}
		rates, src := pr.resolve(context.Background(), m, p)
		rows = append(rows, row{n, p.Does, p.Provider, m.Model, src, rates})
	}

	type cached struct {
		Provider  string `json:"provider"`
		Model     string `json:"model"`
		Does      string `json:"does"`
		Rates     Rates  `json:"rates"`
		FetchedAt string `json:"fetched_at"`
		ExpiresAt string `json:"expires_at"`
		Fresh     bool   `json:"fresh"`
	}
	cache := []cached{}
	c := loadPriceCache(h)
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		e := c[k]
		// the key is provider|model|does; a model name may hold a | itself
		first, last := strings.Index(k, "|"), strings.LastIndex(k, "|")
		if first < 0 || last == first {
			continue
		}
		exp := e.FetchedAt.Add(cfg.priceTTL())
		cache = append(cache, cached{
			Provider: k[:first], Model: k[first+1 : last], Does: k[last+1:], Rates: e.Rates,
			FetchedAt: e.FetchedAt.UTC().Format(time.RFC3339), ExpiresAt: exp.UTC().Format(time.RFC3339),
			Fresh: time.Now().Before(exp),
		})
	}

	v := map[string]any{
		"status": "ok", "hook": cfg.PriceHook, "ttl": cfg.priceTTL().String(),
		"cache": cache, "profiles": rows,
	}
	if w := pr.warnings(); len(w) > 0 {
		v["warnings"] = w
	}
	return out(o, v)
}
