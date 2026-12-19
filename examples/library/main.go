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

	// The client reads the same askx.yaml as the CLI (askx init writes it).
	c, err := askx.New()
	if err != nil {
		log.Fatal(err)
	}

	// A schema-validated call: the answer must match, and the parsed value is in Data.
	res, err := c.Ask(ctx, "Return the language askx is written in.",
		askx.Schema(`{"type":"object","properties":{"language":{"type":"string"}},"required":["language"]}`))
	if errors.Is(err, askx.ErrDenied) {
		log.Fatalf("policy denied: %v", err)
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Answer:", res.Answer)
	fmt.Println("Parsed:", res.Data)
}
