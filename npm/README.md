# Askx

**One command for the AI models you already have.** Ask for text, an image, a video, or a yes or no. Call it from your terminal, a script or your coding agent.

Create an agent once and call it from Claude Code, Codex, OpenCode, a script or your terminal. One call in, one result out, with a budget, a policy and an audit record.

```sh
npm install -g @muthuishere/askx
askx init
askx "summarize this in 3 bullets" -f notes.md
```

**Good to know:** Askx runs no model itself, so your provider or plan may charge for a call. It is not a sandbox. When a call goes to another agent's CLI, Askx sees the prompt and the answer, not the tools that CLI uses on its own.

Docs: **https://muthuishere.github.io/askx/** · Source: https://github.com/muthuishere/askx · MIT

## Set it up

1. **Install:** `npm install -g @muthuishere/askx`. It needs Node 18 or newer. The first time you run `askx` it downloads the program for your system and checks it. There is no install script, so npm, pnpm and Bun have nothing to block.
2. **Find your models:** `askx init` looks for what you already have (Claude Code, Codex and other agent CLIs, API keys, a local server such as Ollama), makes one small test call to each and adds the ones that answer.
3. **Check:** `askx doctor` checks every profile. `askx doctor --live` also makes one small call with each.

To try it without installing: `npx @muthuishere/askx help`.

## Use it from your coding agent

The first run adds the Askx skill to the coding agents it finds: Claude Code, Codex, OpenCode and Devin. Then ask in your own words:

- "Ask Askx to summarize this log."
- "Make me an Askx agent that checks SQL migrations."
- "Use the Askx reviewer agent on this diff."
- "Ask Claude and Codex to debate this design and settle on one."
- "Add a profile for my local Ollama model."

An agent you add later goes there too. Something missing or broken? Run `askx init` again: it repairs what it can and leaves your own settings alone. `askx uninstall` takes it all out. Set `ASKX_NO_HOSTS=1` before the first run to leave your coding agents alone.

## Use it from the terminal

```sh
askx "summarize this" -f notes.md                # the answer, nothing else
cat ci.log | askx "what failed?"                 # piped text is input
askx "what is wrong in this screenshot?" -f a.png  # images and PDFs too
askx -p codex-cli "..."                          # a profile of your choice (askx profile list)
askx "write a README" -f main.go -o README.md    # write the answer to a file
askx --session draft "start the intro"           # a conversation you can continue
askx --json "summarize this" -f notes.md         # everything: answer, tokens, cost, tool calls
```

From a script or another program, give a call that has no piped input `</dev/null` (`< NUL` on Windows).

## Create an agent

An agent is a model with its own instructions, in one markdown file.

```sh
askx agent add reviewer --does text --description "Review a diff for bugs" \
  --tools none --body "You review diffs. Report only real defects."

git diff | askx @reviewer "check this diff"
askx agent list
```

Give it a `--schema` and it answers with the same JSON shape every time. Put the file in `.askx/agents/` to share it with a repository.

Four agents come ready-made. Add one by its name:

```sh
askx agent add review     # real defects in a diff, worst first
askx agent add debug      # the likely cause of a failure, and the next check
askx agent add plan       # a goal into a short, ordered plan
askx agent add council    # several models debate and settle on one recommendation
```

## Let models debate

In your coding agent, say it: "ask Claude and Codex to debate this design and settle on one". The Askx skill does the rest. From the terminal:

```sh
askx "Postgres or SQLite for a 20-user tool?" --ask claude-cli,codex-cli --rounds 2
askx @council "Postgres or SQLite for a 20-user tool?"
```

`--ask` takes profiles and `@agents`. They answer side by side, then take turns replying to each other, and one model settles it. Two members and two rounds are 5 calls, all inside one budget. Models can also be wrong together, so read the reasons.

## Use it over HTTP or MCP

```sh
ASKX_SERVE_TOKEN=$(openssl rand -hex 24) askx serve     # http://127.0.0.1:7711, a token on every request
```

`POST /v1/ask` and `POST /v1/decide` make the same calls. `POST /mcp` offers each text and decision agent as a tool: `askx_review`, `askx_council` and your own. It speaks plain HTTP, so put TLS in front before anything but your own machine can reach it. [Server and MCP](https://muthuishere.github.io/askx/serve/)

## Ask for a decision

`askx decide` answers yes, no or unsure, and says which in the exit code, so a script can branch on it.

```sh
askx decide "does this log show a failure?" -f ci.log         # exit 0 yes, 8 no, 9 unsure
askx decide "does the caller want to cancel?" -f call.wav     # images, audio, video, PDFs
askx decide "which fix is safest?" --pick a.patch,b.patch
askx decide "order by urgency" --rank bug1,bug2,bug3
cat items.txt | askx decide "is this about billing?" --filter
```

A decision runs on your default model until you add a decision profile. Audio, video, PDFs and URLs need a `gemini` one. `askx init` adds one when it finds a Gemini key.

## Make an image or a video

```sh
askx "a red fox, flat vector" -o fox.png
askx "a fox runs through snow" -o run.mp4
```

These need a profile that makes images or video, and the provider may charge for each one.

## Models and keys

```sh
askx profile add claude --does text --provider anthropic --model MODEL_ID --key-env ANTHROPIC_API_KEY
askx profile add local  --does text --provider openai --url http://127.0.0.1:11434/v1 --model qwen3:4b
askx profile test local
askx config set defaults.text local              # the profile a call uses when you name none
```

A key is never stored: a profile holds the *name* of the environment variable. If the variable is not set and you use [sec](https://muthuishere.github.io/askx/profiles/#keys-from-sec), Askx finds the key there. Profiles live in `~/.config/askx/askx.yaml`.

## Limits and safety

```sh
askx --budget 200k "..."       # tokens for the whole run, nested calls included; the default is 1m
askx --approve ask "..."       # deny (the default) | ask | bypass
askx audit                     # the last run: who called whom, and what each spent
```

A model that asks for a file outside the working folder, or for a paid image or video, is refused unless you allow it, and commands such as `sudo` are always refused. This catches accidents. It is not a sandbox: use `--tools none` or a container for untrusted work.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | ok; for `askx decide`, yes |
| 1 | the model, the endpoint or a tool failed |
| 2 | bad flags or no input |
| 3 | config or profile problem |
| 4 | a limit stopped the run |
| 5 | reading input or writing output failed |
| 6 | policy denied a tool call |
| 7 | waiting for your approval |
| 8, 9 | `askx decide`: no, unsure |

## If something goes wrong

| What you see | What to do |
|---|---|
| `askx binary not found`, or npm says install scripts were blocked | You have 0.6.0 or older: `npm install -g @muthuishere/askx@latest` |
| The first run cannot download | It needs to reach github.com. Behind a proxy, use another way to install, below |
| `waiting for stdin to end` | The call was started with an open input: add `</dev/null` |
| A profile does not answer | `askx doctor --live` says why |

`askx help` has every command, and `askx help TOPIC` one subject.

## Other ways to install

```sh
curl -fsSL https://raw.githubusercontent.com/muthuishere/askx/main/install.sh | sh                              # macOS, Linux
curl -fsSL https://raw.githubusercontent.com/muthuishere/askx/main/install.cmd -o install.cmd && install.cmd    # Windows (CMD)
go install github.com/muthuishere/askx/cmd/askx@latest
```

Askx runs on macOS and Linux (x64 and arm64) and Windows (x64; arm64 uses the x64 build).
