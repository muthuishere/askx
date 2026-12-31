---
title: CLI and exit codes
description: Every Askx command and flag, the exit codes, the files under ASKX_HOME, the environment variables and every key of askx.yaml with its default.
---

This page is the reference. The pages it links to explain each part. `askx help` and `askx help TOPIC` print the same material in the terminal; the topics are `output`, `tools`, `permissions`, `profiles`, `agents`, `composition`, `decide`, `media`, `budget`, `config`, `audit`, `serve` and `exit`.

## Commands

| Command | Does |
|---|---|
| `askx [flags] [@AGENT] PROMPT` | one call. `@AGENT` is the first word of the prompt when it starts with `@`; a word that starts with `@` and is not a valid agent name is exit 2 |
| `askx decide [flags] [@AGENT] PROMPT` | a yes, no or unsure (exit 0, 8 or 9); `--pick`, `--rank` or `--filter` for the other forms. See [Decide](/askx/decide/) |
| `askx init` | finds local servers, agent CLIs and key variables, and writes `askx.yaml`. It makes one small call to each, adds the ones that answer, lists the others under `not_added`, and never overwrites a profile or adds one you have under another name. Run it again at any time: with nothing new it changes no file, and `fixed` names what it put right. `--no-test` adds what it finds without a call |
| `askx doctor` | checks every profile. Exit 0 when they are fine, 3 when one has a problem or there are none. `--live` also makes one small call with each text and decision profile |
| `askx config` | prints the effective config, every default filled in and no secret value |
| `askx config get KEY` | prints one key: a scalar bare, a mapping as YAML. A valid key that is not set prints its default |
| `askx config set KEY VALUE` | changes one key. `VALUE` is read as YAML (`10` is a number, `2m` a string, `[a, b]` a list). It keeps the file's comments and mode, and writes nothing when the result would be invalid |
| `askx config price [--refresh]` | prints the price hook, what is cached, and the rates each profile would be charged at. `--refresh` clears the cache first |
| `askx profile list`, `show NAME`, `remove NAME` | list, show, or remove a profile. `remove` refuses a profile that a default or another profile's `fallback` still names |
| `askx profile add NAME --does TYPE --provider PROVIDER [flags]` | add a profile. It is checked before anything is written, and the first profile of a type becomes `defaults.<type>` |
| `askx profile test NAME` | checks one profile and makes one small live call. An image or video profile makes none, because a generation is paid for |
| `askx profile models NAME` | lists the model IDs of a text profile |
| `askx agent list`, `show NAME`, `remove NAME` | list the agent files found, show the one that wins, or delete a global agent |
| `askx agent add NAME --does TYPE --description TEXT [flags]` | write a global agent; `review`, `debug`, `plan`, `council` and `askx-ops` need only the name |
| `askx agent export [--dir D]` | write one definition for each agent into the hosts it finds, or into `D` |
| `askx session list`, `show ID`, `delete ID` | list, show, or delete stored conversations |
| `askx session rewind ID --turn N`, `drop ID --id N`, `branch ID NEW_ID`, `backups ID`, `restore ID` | edit a conversation; see [Sessions](/askx/sessions/) |
| `askx session approve ID REQUEST_ID [--show \| --seen CODE]`, `decline ID REQUEST_ID [REASON]` | continue a run that stopped for an approval. See [Policy and approval](/askx/policy/) |
| `askx audit [list \| show RUN_ID] [--json]` | the last run as a tree, the last 20 runs, or one run. See [Audit](/askx/audit/) |
| `askx serve [--addr A] [--token-env NAME] [--chat]` | HTTP and MCP on a loopback address, with a bearer token; `--chat` adds the chat page. See [Server and MCP](/askx/serve/) |
| `askx uninstall` | take the Askx skill and the agents out of your coding agents. `askx init` puts them there (`ASKX_NO_HOSTS=1` stops it) |
| `askx help [TOPIC]`, `askx version` | help, and the version |

`profile`, `agent` and `session` print one JSON object on stdout. A failure of `config`, `profile`, `agent`, `session`, `audit` or `serve` prints `{"error":"...","status":"error"}` on stdout and exits with the code; `askx doctor` prints its checks with `"status":"error"`. `config`, `audit`, `decide`, `help` and `version` print text. A call prints what [Output and streaming](/askx/output/) describes.

## Flags of a call

```text
askx [flags] [@AGENT] PROMPT
```

Prompt text also comes from stdin when it is piped. Nothing else is a flag.

| Flag | Meaning |
|---|---|
| `-p NAME` | the profile |
| `-f PATH` | attach a file (text, image or PDF). Repeatable. `-` is stdin |
| `-o PATH` | write the answer, or the image or video made, to this file; stdout prints nothing. With no agent or `-p` naming the type, the extension picks image or video |
| `--tools MODE` | `standard`, `none`, `freehand`, `code`, or `own` for a `cli` profile. See [Tools and MCP](/askx/tools/) |
| `--budget N` | tokens (`200k`, `1m`), USD with a leading `$` (`$0.50`), or `none`. See [Budget and cost](/askx/budget/) |
| `--approve MODE` | `deny`, `ask` or `bypass`. See [Policy and approval](/askx/policy/) |
| `--session ID` | continue or start a stored conversation |
| `--schema FILE\|JSON` | validate the answer. The parsed value is in `data`. See [Structured output](/askx/structured-output/) |
| `--model ID` | override the profile's model |
| `--system TEXT` | replace the system prompt. With `@AGENT` it is exit 2 |
| `--ask A,@B` | a [council](/askx/council/): 2 to 8 text profiles and `@agents` that answer first |
| `--rounds N` | how often the council answers, 1 to 3 (default 1) |
| `--workdir DIR` | the working directory for tools |
| `--json` | print the result object |
| `--stream` | print events as NDJSON |
| `--pick A,B`, `--rank A,B`, `--filter` | `askx decide` only; at most one of them. `--pick` and `--rank` take a comma-separated list and may be given more than once |

Precedence, everywhere: flag, then agent, then profile, then `askx.yaml`.

`askx decide` takes these flags with three changes: `--session`, `--schema` and `--system` are exit 2, and `--tools` and `--approve` are accepted and have no effect. `-f` and stdin are what the question is about, or the items of `--filter`, and `-f` also takes [images, audio, video, PDFs and URLs](/askx/decide-media/).

## Flags of the other commands

| Command | Flags |
|---|---|
| `profile add NAME` | `--does`, `--provider`, `--model`, `--url`, `--key-env`, `--mcp`, `--skills` (repeatable), `--tools`, `--budget` (repeatable: tokens, or USD with a leading `$`), `--price in=3,out=15,cached=0.3` or `--price unit=0.04`, `--cost`, `--fallback` (repeatable), `--timeout`, `--command`, `--arg` (repeatable), `--env K=V` (repeatable), `--description`. One flag for each profile field, in kebab case |
| `agent add NAME` | `--does`, `--description`, `--ask`, `--rounds`, `--profile`, `--model`, `--tools`, `--schema` (JSON or a file; the agent keeps its own copy), `--budget` (repeatable), `--approve every`, `--makes image\|video`, `--body TEXT` (`-` reads the text from stdin) |
| `agent export` | `--dir D` writes into `D` instead of the host directories |
| `config price` | `--refresh` |
| `session rewind ID` | `--turn N` (a number or a message ID), `--yes` to apply; without it the command previews |
| `session drop ID` | `--id N` (repeatable), `--yes` |
| `session branch ID NEW_ID` | `--to N` copies only the turns up to `N` |
| `session restore ID` | `--backup NAME`, the newest by default |
| `audit`, `audit list`, `audit show RUN_ID` | `--json` |
| `serve` | `--addr A` (default `127.0.0.1:7711`), `--token-env NAME` (default `ASKX_SERVE_TOKEN`), `--chat`, `--sign-in`, `--origin URL` (repeatable) |

## Exit codes

Every call ends with one of these, and so does every other command that can fail.

| Code | Meaning | `status` in `--json` |
|---|---|---|
| 0 | ok. For `decide`, yes | `ok` |
| 1 | model, endpoint or tool failure | `error` |
| 2 | bad flags, or no input | `error` |
| 3 | config or profile problem | `error` |
| 4 | a limit stopped the run: the budget, the depth, or the turn limit | `incomplete` |
| 5 | reading input or writing output failed | `error` |
| 6 | policy denied a tool call | `denied` |
| 7 | needs approval. Continue with `askx session approve` or `decline` | `pending` |
| 8 | `decide`: no | `ok` |
| 9 | `decide`: unsure | `ok` |

- In a shell `if`, `askx decide` is true only for yes. A no, an unsure and every error fall to the `else` branch, and `$?` says which.
- The turn limit is 10 turns of the tool loop. A message on the [chat page](/askx/serve/#chat-page) may take 50. No flag or key changes it. A run that reaches it ends with the error `stopped by limit maxTurns before an answer` and keeps the tool calls it made. It has no answer.
- A profile's `fallback` list moves to the next profile only after exit 1.

## Files

Under `$ASKX_HOME`, which is `~/.config/askx`, or `$XDG_CONFIG_HOME/askx` when that is set:

| Path | Holds |
|---|---|
| `askx.yaml` | the config, mode `0600` |
| `.env` | `NAME=value` lines for the key variables a profile names. `~/.env` is read after it. The process environment wins over both |
| `agents/NAME.md` | global agents |
| `sessions/` | stored conversations |
| `sessions/NAME.pending.json` | a stopped run waiting for an approval, mode `0600` |
| `audit/YYYY-MM-DD.jsonl` | the audit records |
| `runs/RUN_ID.ledger` | the budget ledger of one run tree |
| `media/RUN_ID/` | the files a model's `generate_image` and `generate_video` made, mode `0700` |
| `cache/prices.json` | the price hook cache |
| `warm/KEY.call` | the variables of the call a warm process of `askx serve` is serving, mode `0600` |

Project agents are `.askx/agents/NAME.md` in the repository. Askx finds them by walking up from the working directory (`--workdir`, else the current directory). It reads each `.askx/agents` it meets and stops after the first directory that holds a `.git`, or after the home directory, so a directory above a repository cannot add agents to it. The nearest directory wins for a name, and any project agent wins over a global one. See [Agents](/askx/agents/).

## Environment variables

| Variable | Meaning |
|---|---|
| `ASKX_HOME` | the Askx home directory |
| `XDG_CONFIG_HOME` | when `ASKX_HOME` is not set, the home is `$XDG_CONFIG_HOME/askx` |
| `ASKX_SERVE_TOKEN` | the variable `askx serve` reads its token from, unless `--token-env` names another |
| `ASKX_RUN_ID` | the ID of the top run; names the ledger |
| `ASKX_PARENT_ID` | the ID of the call that started this one |
| `ASKX_DEPTH` | 0 at the top. A child refuses to start at `depth` or above (exit 4) |
| `ASKX_APPROVE` | the parent's effective approval mode. A child may only tighten it |
| `ASKX_CALL_FILE` | set by `askx serve` for a warm process only: the file that holds the variables above for the call the process is serving |
| `ASKX_MAX_IMAGE_MB` | the size limit of one attached image or PDF, in MB. The default is 20. See [Attachments](/askx/attachments/) |
| `ASKX_FETCH_TIMEOUT_S` | how long to wait for an attachment named by a URL, in seconds. The default is 20 |
| `ASKX_ALLOW_PRIVATE_URLS` | `1` allows an attachment URL that points to a loopback, private or link-local address |
| the key variables | named by each profile's `key_env` (`OPENAI_API_KEY` and so on). Askx reads the name from `askx.yaml` and the value from the process environment, then `$ASKX_HOME/.env`, then `~/.env`. A decision profile's key is read from the process environment only. A key found in none of them comes from [sec](/askx/profiles/#keys-from-sec) |
| `ASKX_SEC` | `off` never looks for a key in sec |

Askx sets `ASKX_RUN_ID`, `ASKX_PARENT_ID`, `ASKX_DEPTH`, `ASKX_APPROVE` and `ASKX_HOME` for every tool it runs and every child process, so a child Askx joins the run. A run at the top has none of them. A value that makes no sense, such as a run ID that is not letters, digits, `-` and `_`, is exit 3 naming the variable. See [Composition](/askx/composition/).

## `askx.yaml`

`askx config` prints every key with its default filled in; `askx config set KEY VALUE` changes one, with dotted keys such as `budget.tokens`. A key Askx does not know is an error that names it. This is what `askx config` prints in a new home, with no `askx.yaml` yet:

```text
budget:
  tokens: 1m
  usd: none
approve: deny
approve_ttl: 1h0m0s
tools: standard
depth: 3
guard: "off"
deny_list: "on"
audit:
  content: false
  keep_days: 30
price_ttl: 24h0m0s
default_price:
  in: 0
  out: 0
decide:
  "yes": 0.8
  "no": 0.2
```

| Key | Values | Default | Meaning |
|---|---|---|---|
| `budget.tokens` | a size (`200k`, `1m`) or `none` | `1m` | the token limit of a run, shared by the whole tree of calls it starts |
| `budget.usd` | a number or `none` | `none` | the USD limit of a run. It needs prices |
| `approve` | `deny`, `ask`, `bypass` | `deny` | what happens to a call that needs approval |
| `chat.enabled` | `true`, `false` | `false` | whether `askx serve --chat` may serve the [chat page](/askx/serve/#chat-page) |
| `chat.agent` | `@AGENT` or a profile | `defaults.text` | who a new conversation on the chat page starts with |
| `approve_ttl` | a duration | `1h` | how long a stopped run waits for an approval |
| `tools` | `standard`, `none`, `freehand`, `code` | `standard` | what a model can use |
| `depth` | a whole number | `3` | how deep agents may call agents |
| `guard` | `off`, `on` | `off` | `on` has the `defaults.decision` profile rate each tool call, and needs that default |
| `deny_list` | `on`, `off` | `on` | the destructive-command list, refused in every mode while it is on |
| `audit.content` | `true`, `false` | `false` | write the prompt and the answer in the audit record |
| `audit.keep_days` | a whole number | `30` | how many days of audit files are kept |
| `price_hook` | an absolute path, or one that starts with `~/` | none | an executable that prices a model. Run as given, never looked up on `PATH` |
| `price_ttl` | a duration | `24h` | how long a hook's answer is cached |
| `default_price` | `{in, out}` | `{in: 0, out: 0}` | USD per 1M tokens. Zero prices nothing, and Askx ships no prices |
| `decide.yes` | a number | `0.8` | a probability at or above this is yes |
| `decide.no` | a number | `0.2` | a probability at or below this is no. It must be below `decide.yes`, and both are from 0 to 1 |
| `defaults.text`, `defaults.image`, `defaults.video`, `defaults.decision` | a profile name | none | the profile a call of that type uses when none is named. With no `defaults.decision`, a decision uses `defaults.text` |
| `profiles.NAME` | a profile | | see below |

An agent's or a profile's `budget` may lower the budget of a run but never raise it. Inside a run, a flag may only lower the budget and tighten the approval mode ([Budget and cost](/askx/budget/), [Policy and approval](/askx/policy/)). Durations print in full, so `1h` comes back as `1h0m0s`. An unknown key given to `config set` is exit 2, and a value that breaks the config is exit 3, with nothing written.

### A profile

A profile is one provider, one key, one model and one type. Unknown keys are an error (exit 3) that names the key. Details, the providers and examples are on [Providers and models](/askx/profiles/).

| Key | Values | Meaning |
|---|---|---|
| `does` | `text`, `image`, `video`, `decision` | required |
| `provider` | a provider name | required |
| `model` | a string | the model ID |
| `url` | a base URL | required for `openai`-compatible and `custom` providers |
| `key_env` | an environment variable name, or `sec:NAME` | the name, never the key. For image and video, the provider's own variable when left out |
| `mcp` | a path | text only: an MCP config file |
| `skills` | a list of paths | text only |
| `tools` | as `tools` above | text only |
| `budget` | `{tokens, usd}` | may lower the run's budget, never raise it |
| `price` | `{in, out, cached}` or `{unit}` | USD, per 1M tokens, or per image or second |
| `cost` | a size | the tokens charged for each image, or each second of video |
| `fallback` | a list of profile names | the same `does` only |
| `timeout` | a duration | for image and video, how long to wait for a generation |
| `command`, `args`, `env` | | only for the `cli` and `acp` providers with a custom command |
| `description` | a string | shown in `profile list` |

### An agent file

An agent is `$ASKX_HOME/agents/NAME.md` or `.askx/agents/NAME.md`: YAML frontmatter, then the system prompt. The keys are `does` and `description` (both required), `profile`, `model`, `tools` (text only), `schema` (text and decision) and `budget`. Any other key is exit 3. See [Agents](/askx/agents/).
