# askx

askx lets your coding agent use other agents and other models. One call in, one result out, inside a budget, a policy and an audit trail. A Go CLI and library, built on [ToolNexus](https://github.com/muthuishere/toolnexus). MIT.

- Docs: https://muthuishere.github.io/askx/
- Source and releases: https://github.com/muthuishere/askx
- Go package: https://pkg.go.dev/github.com/muthuishere/askx

## Install

```sh
npm install -g @muthuishere/askx
askx version
```

This package is a launcher for the askx binary. On install it downloads the GitHub release archive for your platform that has the package's version, checks its SHA-256 against the release's `checksums.txt` and unpacks the binary into the package. If the download or the check fails, the install fails with the reason. `askx` then runs that binary with your arguments, with stdin, stdout and stderr passed through, and exits with its exit code.

- Needs Node 18 or newer, and `tar` on your `PATH`.
- Platforms: macOS, Linux and Windows, on x64 and arm64 (Windows arm64 gets the amd64 build). Windows binaries are built; there was no Windows runner, so they have not been tested there.
- With `ASKX_SKIP_DOWNLOAD=1` in the environment the install skips the download. `askx` then says the binary is missing and to run `npm rebuild @muthuishere/askx`.

Other ways to install:

```sh
curl -fsSL https://raw.githubusercontent.com/muthuishere/askx/main/install.sh | sh                              # macOS, Linux
curl -fsSL https://raw.githubusercontent.com/muthuishere/askx/main/install.cmd -o install.cmd && install.cmd    # Windows (CMD)
go install github.com/muthuishere/askx/cmd/askx@latest
```

Archives for macOS (arm64, amd64), Linux (amd64, arm64) and Windows (amd64) are on the [Releases page](https://github.com/muthuishere/askx/releases), with a `checksums.txt`.

## First run

```sh
askx init && askx doctor      # find local servers, agent CLIs and key variables; write askx.yaml; check every profile
askx "summarize this" -f notes.md
```

`askx init` writes `$ASKX_HOME/askx.yaml` (`~/.config/askx` by default, mode 0600) with the profiles it finds and never overwrites one. A profile is one provider, one key, one model and one type (`text`, `image`, `video` or `decision`). A key is never stored: `key_env` names the environment variable that holds it. To add a profile yourself:

```sh
askx profile add claude --does text --provider anthropic --model MODEL_ID --key-env ANTHROPIC_API_KEY
askx profile add local  --does text --provider openai --url http://127.0.0.1:11434/v1 --model qwen3:4b
askx profile list
```

## Calls

```sh
askx "summarize this" -f notes.md               # the default text profile
askx -p local "Reply with exactly the word: ok" # a named profile
cat ci.log | askx "what failed?"                # piped text is part of the prompt
askx --json "summarize this" -f notes.md        # one JSON object with every field
askx --schema '{"type":"object","properties":{"prime":{"type":"boolean"}},"required":["prime"]}' "Is 7 a prime number?"
askx --stream "explain this diff" -f a.patch    # NDJSON events
askx "draw the auth flow" -o flow.png           # an image: needs a profile that does image
askx "a fox runs through snow" -o run.mp4       # a video: needs a profile that does video
```

Plain output is the answer and nothing else; errors go to stderr and the exit code decides. `--schema` validates the answer, with repair retries, and puts the parsed value in `data`. `-f` attaches text files, images and PDFs, and `-` reads stdin.

An agent is one markdown file (frontmatter, then the instructions) in `$ASKX_HOME/agents/` or, to commit it with a repository, `.askx/agents/`. `askx agent add` writes a global one:

```sh
askx agent add reviewer --does text --description "Review a diff for bugs" --tools none --body "You review diffs. Report only real defects."
askx @reviewer "check this diff" -f a.patch
```

`askx decide` answers yes, no or unsure, with exit 0, 8 or 9:

```sh
askx decide "does this log show a failure?" -f ci.log
askx decide "which fix is safest?" --pick a.patch,b.patch
askx decide "order by urgency" --rank bug1,bug2,bug3
cat items.txt | askx decide "is this about billing?" --filter
```

## Budget, policy and audit

```sh
askx --budget 200k "..."       # tokens for the run, nested calls included; the default is 1m
askx --approve ask "..."       # deny (the default) | ask | bypass
askx audit                     # the last run as a tree: who called whom, what each spent
```

- Reaching a budget stops the run with exit 4 and keeps the usage so far. A USD budget (`--budget '$0.50'`) needs prices, and askx ships none.
- With `approve: deny`, the default, a tool call that needs a secure operation (a file tool reaching outside the working directory, or a model's paid image or video generation) ends the run with exit 6. Destructive commands such as `sudo` and `mkfs` are refused in every approval mode. This catches accidents; it is not a sandbox.
- The audit log is always on: one JSONL record per call in `$ASKX_HOME/audit/`.

## Server

```sh
export ASKX_SERVE_TOKEN=$(openssl rand -hex 24)
askx serve                     # 127.0.0.1:7711, in the foreground, bearer token required
```

`POST /v1/ask`, `POST /v1/decide`, `GET /v1/agents` and `POST /mcp` (one tool per agent). Without a token in the variable, `askx serve` exits 3.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | ok; for `askx decide`, yes |
| 1 | model, endpoint or tool failure |
| 2 | bad flags or no input |
| 3 | config or profile problem |
| 4 | a limit stopped the run |
| 5 | reading input or writing output failed |
| 6 | policy denied a tool call |
| 7 | needs approval: `askx session approve` or `askx session decline` |
| 8 | `askx decide`: no |
| 9 | `askx decide`: unsure |

`askx help` prints the full help, and `askx help TOPIC` one section of it (`output`, `tools`, `permissions`, `profiles`, `agents`, `composition`, `decide`, `media`, `budget`, `config`, `audit`, `serve` or `exit`). Installing the package also puts the askx skill and your exported agents into the coding agents it detects (`ASKX_NO_HOSTS=1` stops it); run `askx install` again after you add an agent.

## Go library

```sh
go get github.com/muthuishere/askx@latest
```

```go
c, err := askx.New(askx.Budget(200_000)) // reads the same askx.yaml as the command
if err != nil {
    log.Fatal(err)
}

res, err := c.Ask(ctx, "summarize this", askx.File("notes.md"))
if errors.Is(err, askx.ErrIncomplete) {
    // a limit stopped the run
}
fmt.Println(res.Answer, res.Usage.Total)

// a no or an unsure is an answer, not an error: read ExitCode
dec, _ := c.Decide(ctx, "does this log show a failure?", askx.File("ci.log"))
fmt.Println(dec.ExitCode == askx.ExitOK) // askx.ExitNo is 8, askx.ExitUnsure is 9
```

See [examples/library](https://github.com/muthuishere/askx/blob/main/examples/library/main.go) and [examples/decide](https://github.com/muthuishere/askx/blob/main/examples/decide/main.go).
