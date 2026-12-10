---
title: Go library
description: Import github.com/muthuishere/askx in Go services, CLIs and orchestrators.
---

The CLI and the library share profile resolution, input building, harness selection, backends, policy, audit and the session store. Pure Go (`CGO_ENABLED=0`).

```bash
go get github.com/muthuishere/askx@v0.3.0
```

## Basic usage

```go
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

	// Create or update profiles.yaml programmatically.
	cfg, err := askx.LoadConfig("")
	if err != nil {
		log.Fatal(err)
	}
	cfg.Profiles["local"] = &askx.Profile{
		BaseURL:  "http://127.0.0.1:11434/v1",
		Style:    "openai",
		Model:    "qwen3:4b",
		Fallback: []string{"claude-cli"},
	}
	if err := askx.SaveConfig("", cfg); err != nil {
		log.Fatal(err)
	}

	res, err := askx.Ask(ctx, askx.Request{
		Profile:         "local",
		Prompt:          "Summarize README.md",
		Files:           []string{"README.md"},
		CoreTools:       "toolnexus", // or freehand, codemode, raw, native
		Session:         "docs-review",
		Schema:          `{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}`,
		MaxTokensBudget: 25000,
	})
	switch {
	case errors.Is(err, askx.ErrPolicyDenied):
		log.Fatalf("policy refused a tool call: %v", err)
	case errors.Is(err, askx.ErrIncomplete):
		log.Fatalf("stopped by a limit: %v", err)
	case err != nil:
		log.Fatal(err)
	}
	fmt.Println(res.Answer, res.Data)
}
```

## API and CLI equivalents

| need | API | CLI |
|---|---|---|
| one request | `Ask(ctx, Request)`, `AskStream(ctx, Request, func(StreamEvent))` | `askx "..."`, `--stream-json` |
| profile / model | `Request.Profile`, `Model`, `Style`, `BaseURL` | `-p`, `--model`, `--style` |
| harness | `Request.CoreTools` | `--coretools` |
| session | `Request.Session` | `--session` |
| attachments | `Request.Files`, `Request.Attachments` (path, URL, data URI, `b64:FILE`), `Request.Media` (`[]MemMedia` bytes) | `-f`, `--attach` |
| structured output | `Request.Schema` → `Result.Data` | `--schema`, `--json` |
| tools / MCP / skills | `NoTools`, `McpConfig`, `SkillsDirs`, `DisableTools`, `Workdir` | `--no-tools`, `--with-mcp`, `--skills-dir` |
| result details | `Result`: Answer, Data, Profile, Model, Turns, Usage, CostUSD, ToolCalls, Denied, FallbackAttempts, ExitCode | `--full` |
| errors (`errors.Is`) | `ErrConfig`, `ErrUsage`, `ErrIO`, `ErrIncomplete`, `ErrPolicyDenied` | exit 3, 2, 5, 4, 6 |
| config | `LoadConfig`, `SaveConfig`, `Init`, `Doctor`, `Catalog` | `profile`, `init`, `doctor`, `catalog` |
| sessions | `ListSessions`, `DeleteSession`, `SessionMessages`, `SessionRewind`, `SessionDrop`, `SessionBranch`, `SessionBackups`, `SessionRestore` | `session ...` |
| warm daemon | `StartWarmServer`, `WarmStart`, `WarmStop`, `GetWarmStatus` | `warm` |

Streaming events: `text`, `tool_call`, `tool_result`, `denied`, `done`, `error`.

## Not in the library yet

- `profile sync` is CLI only.
- Harness options beyond the `CoreTools` name are fixed defaults.
- URL fetch options for attachments are environment-driven (`ASKX_FETCH_TIMEOUT_S`).

Examples in the repository: [`examples/library`](https://github.com/muthuishere/askx/tree/main/examples/library), [`examples/vision`](https://github.com/muthuishere/askx/tree/main/examples/vision), [`examples/codemode`](https://github.com/muthuishere/askx/tree/main/examples/codemode).
