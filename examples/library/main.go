package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/muthuishere/askx"
)

func main() {
	ctx := context.Background()
	home := askx.DefaultHome(nil)

	// 1. Create or update profiles.yaml programmatically
	cfg, err := askx.LoadConfig(home)
	if err != nil {
		log.Fatal(err)
	}
	cfg.Profiles["ollama"] = &askx.Profile{
		BaseURL: "http://127.0.0.1:11434/v1",
		Style:   "openai",
		Model:   "qwen3.5:4b",
	}
	cfg.DefaultProfile = "ollama"
	if err := askx.SaveConfig(home, cfg); err != nil {
		log.Fatal(err)
	}

	// 2. Run a schema-validated request
	res, err := askx.Ask(ctx, askx.Request{
		Home:   home,
		Prompt: "Return the language askx is written in.",
		Schema: `{"type":"object","properties":{"language":{"type":"string"}},"required":["language"]}`,
	})
	if errors.Is(err, askx.ErrPolicyDenied) {
		log.Fatalf("policy denied: %v", err)
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Answer:", res.Answer)
	fmt.Println("Parsed:", res.Data)
}
