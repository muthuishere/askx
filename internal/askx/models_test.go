package askx

import "testing"

func TestParseDevinModels(t *testing.T) {
	in := "Available models (2 families)\n\nSWE-2.1 (swe-2.1)\n  swe-2-1-medium      SWE-2.1 Medium  [262K context, Free]\n  gpt-6-astra-low     GPT-6 Astra Low Thinking  [1M context, $10 / 1M Input]\nAdaptive (adaptive)\n  adaptive     Adaptive\n"
	rows := parseDevinModels(in)
	if len(rows) != 3 || rows[0].ID != "swe-2-1-medium" || rows[0].Detail != "262K context, Free" || rows[1].ID != "gpt-6-astra-low" || rows[2].ID != "adaptive" {
		t.Fatalf("got %+v", rows)
	}
}
