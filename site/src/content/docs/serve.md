---
title: Server and MCP
description: Run Askx as an HTTP and MCP server on a loopback address with a bearer token, and what a request may and may not do.
---

`askx serve` makes the call that the command line makes available over HTTP, and offers every agent as an MCP tool. It runs in the foreground, listens on a loopback address, and requires a bearer token on every request. It can also serve a [chat page](#chat-page).

The replies on this page were produced on 2026-12-19 by the Askx binary against a local test server that returns a fixed reply. The model's text is an example; IDs and timings are different on every run.

## Start it

```bash
export ASKX_SERVE_TOKEN=$(openssl rand -hex 24)
askx serve
```

```text
askx serve: listening on http://127.0.0.1:7711 (bearer token from $ASKX_SERVE_TOKEN; POST /v1/ask, POST /v1/decide, GET /v1/agents, POST /mcp)
```

| Flag | Default | Meaning |
|---|---|---|
| `--addr A` | `127.0.0.1:7711` | where to listen |
| `--token-env NAME` | `ASKX_SERVE_TOKEN` | the variable that holds the token |
| `--chat` | off | also serve the [chat page](#chat-page) at `/chat/`; needs `chat.enabled: true` in `askx.yaml` |
| `--sign-in` | off | the chat page asks for the token on this computer too |
| `--origin URL` | none | an https address the chat page is also opened at; repeatable, needs `--chat` |

- **The token is required**, on a loopback address too. Only the chat page, opened at `localhost`, works [without one](#who-has-to-sign-in). With no token set, `askx serve` prints a JSON error on stdout and exits 3, naming the variable. You choose the secret; `openssl rand -hex 24` is one way.
- Askx removes the variable from its own environment as soon as it has read it and prints it nowhere, so a tool that a call starts cannot read it with `env`.
- The banner goes to stderr. Nothing goes to stdout while the server runs. A usage error is exit 2, a config that does not load or a missing token is exit 3, and an address that cannot be listened on is exit 5, each as JSON on stdout.
- The config is read when the server starts and again for each request, so a profile, an agent or a budget you change while it runs is what the next call has.
- The server runs in the foreground only. Run it under whatever keeps a process up for you, such as a service manager or a terminal multiplexer.

### Stop it

SIGINT (Ctrl-C) or SIGTERM stops the server: it takes no more requests, waits up to 10 seconds for the calls that are running, cancels what is left, closes every warm process and exits 0.

### Not on loopback

Another address, a bare `:7711` included, is served, with a warning on stderr (this is the output for `--addr :17712`):

```text
askx serve: :17712 is not a loopback address and this is plain HTTP: the token is the only protection, so put TLS in front of it
```

The server speaks plain HTTP. When anything besides local processes can reach it, put a TLS-terminating proxy in front and let the proxy forward to the loopback address.

## Routes

| Route | Body | Reply |
|---|---|---|
| `POST /v1/ask` | `{"prompt","agent","profile","files","schema","tools","budget","session","stream"}` | the object of `--json`; with `"stream":true`, NDJSON |
| `POST /v1/decide` | `{"prompt","files","pick","rank","filter"}` | the object of `--json` |
| `GET /v1/agents` | none | `{"agents":[{"name","does","description"}],"status":"ok"}` |
| `POST /mcp` | JSON-RPC 2.0 | see [MCP](#mcp) |

Every request carries `Authorization: Bearer TOKEN` (the scheme in any case). A request without it, or with a wrong one, is 401 with `WWW-Authenticate: Bearer realm="askx"`, whatever route it asks for.

```bash
curl -sS http://127.0.0.1:7711/v1/agents -H "Authorization: Bearer $ASKX_SERVE_TOKEN"
```

```json
{"agents":[{"name":"judge","does":"decision","description":"Say whether a log shows a failure"},{"name":"reviewer","does":"text","description":"Review a diff for bugs"}],"status":"ok"}
```

`GET /v1/agents` lists the agents that win by name, have no problem and do text or a decision, as seen from the directory the server was started in. See [Agents](/askx/agents/).

### `/v1/ask`

`prompt` is the question. The other fields are optional:

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | an agent name, as `askx @AGENT` |
| `profile` | string | a profile name, as `-p` |
| `files` | list of strings | paths of files to attach, inside the server's working directory |
| `schema` | object, or a string holding one | the JSON Schema itself, never a path |
| `tools` | string | a tools mode: `standard`, `none`, `freehand` or `code` |
| `budget` | whole number, or a string | tokens, or a string as `--budget` takes it: `"200k"`, `"$1"`, `"none"` |
| `session` | string | a session name, as `--session` |
| `stream` | boolean | reply with the NDJSON of `--stream` |

```bash
curl -sS http://127.0.0.1:7711/v1/ask \
  -H "Authorization: Bearer $ASKX_SERVE_TOKEN" \
  -d '{"prompt":"summarize this","files":["notes.md"]}'
```

```json
{"status":"ok","answer":"The notes list three tasks: write the spec, build the command and publish the docs.","data":null,"files":[],"type":"text","agent":"","profile":"local","model":"test-model","session":"","run_id":"b96641d932a476c4","call_id":"79f9cf73b9bc23d5","turns":1,"duration_ms":2,"usage":{"in":120,"out":18,"cached":0,"total":138,"estimated":false},"usd":0,"usd_source":"none","tool_calls":[],"pending":null,"exit_code":0,"files_unsure":[]}
```

To call an agent, name it. An agent with `does: decision` decides, as `askx decide @AGENT` does:

```bash
curl -sS http://127.0.0.1:7711/v1/ask \
  -H "Authorization: Bearer $ASKX_SERVE_TOKEN" \
  -d '{"prompt":"does this log show a failure?","agent":"judge","files":["ci.log"]}' \
  | jq -c '{status, type, answer, data, exit_code}'
```

```json
{"status":"ok","type":"decision","answer":"yes","data":{"answer":"yes","calibrated":false,"probability":0.93},"exit_code":0}
```

With `"stream":true` the reply is `application/x-ndjson` and `Cache-Control: no-store`, one event on each line as `--stream` prints them ([Output and streaming](/askx/output/#--stream)). If the call ends before it can send its own `done` or `error` line, the stream ends with one `error` line.

To have several models debate over HTTP or MCP, call a [council agent](/askx/council/#make-it-an-agent): `"agent":"council"`, or the tool `askx_council`. A request cannot name members itself. A council makes several calls and can take minutes, so give the client a long timeout.

An image or video agent is not served: `/v1/ask` answers exit 2 because those calls write a file and a request names none, and `/v1/agents` and the MCP tools leave them out.

### `/v1/decide`

`/v1/decide` takes `pick` and `rank` (lists of strings) and `filter` (a boolean) as `askx decide` takes `--pick`, `--rank` and `--filter`, at most one of them. `files` are what the question is about, or the items of a filter. It uses the profile in `defaults.decision`, else `defaults.text`; it has no `agent` or `profile` field. See [Decide](/askx/decide/).

```bash
curl -sS http://127.0.0.1:7711/v1/decide \
  -H "Authorization: Bearer $ASKX_SERVE_TOKEN" \
  -d '{"prompt":"does this log show a failure?","files":["ci.log"]}' \
  | jq -c '{status, answer, data, exit_code}'
```

```json
{"status":"ok","answer":"yes","data":{"answer":"yes","calibrated":false,"probability":0.93},"exit_code":0}
```

### Status codes

The HTTP status says the request was understood. The object says how the call ended.

| HTTP | When |
|---|---|
| 200 | the call was made, whatever its exit code. The object has `status` and `exit_code` |
| 400 | a body Askx cannot read: empty, not JSON, a field the route does not take, or more than one value. On `/mcp`, also a protocol version that is not served |
| 401 | the token is missing or wrong |
| 403 | `POST /mcp` with the `Origin` of another site |
| 404, 405 | a route or a method that is not served. `GET /mcp` is 405 |
| 413 | a body over 1 MiB. Files are named in the request, not sent |

A field Askx does not know is 400, so a misspelt `budget` is not a call with no budget:

```bash
curl -sS -i http://127.0.0.1:7711/v1/ask \
  -H "Authorization: Bearer $ASKX_SERVE_TOKEN" -d '{"prompt":"hi","budgt":100}'
```

```text
HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error":"the request is not the JSON this endpoint takes: json: unknown field \"budgt\"","status":"error"}
```

The 404 and 405 bodies are plain text, not JSON.

## What a request may and may not do

A request is the same call as the command line makes, under the same [policy](/askx/policy/), [budget](/askx/budget/) and [audit](/askx/audit/). It cannot loosen any of them.

| A request may | A request may not |
|---|---|
| name a prompt, an agent or a profile, files, a schema, a tools mode, a budget and a session | name an approval mode, the deny list, the working directory, a model, a key or a command: there is no field for them |
| lower the server's budget and tools mode | raise them. A `budget` or `tools` above what the call would have had is exit 3 and says what it would raise |
| name files inside the directory the server was started in, symlinks resolved | name any other file: that is exit 6, with an audit record, as a denied call is |
| give a schema as an object, or a string that holds one | give a path: the server does not read a file for whoever asks (exit 2) |

Three replies, from a server started with a budget of `1m` tokens:

```bash
curl -sS http://127.0.0.1:7711/v1/ask -H "Authorization: Bearer $ASKX_SERVE_TOKEN" \
  -d '{"prompt":"hi","budget":"5m"}' | jq -c '{status, exit_code, error}'
curl -sS http://127.0.0.1:7711/v1/ask -H "Authorization: Bearer $ASKX_SERVE_TOKEN" \
  -d '{"prompt":"read it","files":["/etc/hostname"]}' | jq -c '{status, exit_code, error}'
curl -sS http://127.0.0.1:7711/v1/ask -H "Authorization: Bearer $ASKX_SERVE_TOKEN" \
  -d '{"prompt":"hi","budget":100}' | jq -c '{status, exit_code, error}'
```

```json
{"status":"error","exit_code":3,"error":"budget 5m would raise the server's budget, which is 1m tokens for this call: a request may only lower it"}
{"status":"denied","exit_code":6,"error":"policy denied: file /etc/hostname is outside the working directory: askx serve reads only files inside it"}
{"status":"incomplete","exit_code":4,"error":"token budget 100 used up: 138 tokens spent over 1 turn(s)"}
```

A file name of `-`, an empty name, a name with a NUL byte or a name with a `$` is exit 2: the server has no stdin and no shell.

### Approvals

With the default `approve: deny`, a call that needs an approval is denied (exit 6). If the server's config has `approve: ask`, a request with no `session` is denied too, because nobody can be asked. A request with a `session` stops instead: the reply is exit 7 with the request in `pending`, and a person answers it on the machine where the server runs. Here the model asked to run `ls` in `/etc`, which is outside the working directory:

```bash
curl -sS http://127.0.0.1:7711/v1/ask -H "Authorization: Bearer $ASKX_SERVE_TOKEN" \
  -d '{"prompt":"list /etc","session":"deploy"}' | jq -c '{status, session, pending, exit_code}'
```

```json
{"status":"pending","session":"deploy","pending":{"id":"26b7604d45ac49c3","kind":"approval","prompt":"Approve the call to bash? (outside working directory: /etc)","data":{"arguments":{"command":"ls","workdir":"/etc"},"reason":"outside working directory: /etc","tool":"bash"}},"exit_code":7}
```

```bash
askx session approve deploy 26b7604d45ac49c3
askx session decline deploy 26b7604d45ac49c3 "not now"
```

See [Policy and approval](/askx/policy/) for what is asked about and [Sessions](/askx/sessions/).

## MCP

`POST /mcp` is a JSON-RPC 2.0 endpoint in the plain form of the Streamable HTTP transport, with the same bearer token. It offers tools only.

- It answers `initialize`, `ping`, `tools/list` and `tools/call`. `initialize` answers with the protocol version the client named when it is `2025-06-18`, `2025-03-26` or `2024-11-05`, and `2025-06-18` otherwise.
- A request with an `Origin` that is not a page of this machine (`localhost` or a loopback address) is 403. An `MCP-Protocol-Version` header that names another version than the three above is 400, and the message lists the three. `initialize` is answered whatever that header says, because it is where the version is agreed; in a batch, what came with it is refused. A client that sends neither is served.
- Each message gets one JSON answer, an array for a batch. A notification gets `202` and no body. There is no stream and no `Mcp-Session-Id`.
- An agent is a tool named `askx_<agent>`. A tool name longer than 64 characters is not listed, and image and video agents are not offered.
- A tool takes `prompt` (required) and `files` for every agent; `schema`, `tools`, `budget` and `session` for a text agent; and `pick`, `rank` and `filter` for a decision agent. It takes no other argument. A call is the request of `/v1/ask` or `/v1/decide` for that agent.

```bash
curl -sS http://127.0.0.1:7711/mcp -H "Authorization: Bearer $ASKX_SERVE_TOKEN" \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"0"}}}'
```

```json
{"jsonrpc":"2.0","id":1,"result":{"capabilities":{"tools":{"listChanged":false}},"protocolVersion":"2025-06-18","serverInfo":{"name":"askx","version":"0.1.0-dev"}}}
```

The `version` is the one `askx version` prints for your build. `tools/list` returns one tool for each agent, with the agent's `description` and an input schema with `additionalProperties` set to `false`. Calling one:

```bash
curl -sS http://127.0.0.1:7711/mcp -H "Authorization: Bearer $ASKX_SERVE_TOKEN" \
  -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"askx_reviewer","arguments":{"prompt":"check this diff","files":["notes.md"]}}}'
```

```json
{"jsonrpc":"2.0","id":3,"result":{"content":[{"text":"The notes list three tasks: write the spec, build the command and publish the docs.","type":"text"}],"isError":false}}
```

- The result is the answer as text, and also as `structuredContent` when the answer is a JSON object (a call with a `schema`, or a decision's `data`).
- A call that ends with any exit code but 0, 8 and 9 is a result with `isError` set to `true` and the error as its text. For a run waiting for an approval the text also holds the request and the two commands that answer it. A decision's no and unsure are answers, not errors.
- An unknown tool, or an argument the tool does not take, is the protocol error `-32602`; an unknown method is `-32601`; a message that is not JSON-RPC 2.0 is `-32600`; a body that is not JSON is HTTP 400 with `-32700`.

```json
{"jsonrpc":"2.0","id":5,"result":{"content":[{"text":"budget 5m would raise the server's budget, which is 1m tokens for this call: a request may only lower it","type":"text"}],"isError":true}}
{"jsonrpc":"2.0","id":6,"error":{"code":-32602,"message":"unknown tool \"askx_nope\""}}
```

An MCP client needs the URL, `http://127.0.0.1:7711/mcp`, and the header `Authorization: Bearer TOKEN`. How a client takes them depends on the client.

## Chat page

```bash
askx config set chat.enabled true    # once: the page is off by default
cd ~/work/shop-site                  # the folder the agents work in
askx serve --chat
```

Open `http://localhost:7711/chat/` and write. The conversation goes to your default agent; the chips below its name, or the name at the top right, choose another one.

- **One agent per conversation.** A conversation stays with the agent or profile it began with. Choosing another starts a new one. A council, and an agent that makes images or videos, keeps no memory: each message stands alone.
- **Runs belong to the server.** Close the page and the run goes on; open the conversation again and the answer is there. Stopping the server stops its runs.
- **Stop** ends a run. Files it changed stay changed. Your next message tells the agent what it had done and which files it changed, so you can write "go on". The same holds for a run that reached a limit, was refused or failed on the way.
- **Notifications.** When an answer is ready, or an agent needs yours, and the page is not in front of you, the computer Askx runs on shows a notification. A click opens the conversation. On Linux the click needs libnotify 0.8 or later. To turn them off, use the notification settings of your system. **Settings** has a button that sends a test.
- **Approvals.** With `askx config set approve ask`, a run that needs an approval waits, and the page shows the tool and what it wants to do, to approve or decline. A part that looks like a secret is hidden, and **Show all of it** comes before **Approve**. A request that has expired, or is too long to show, can only be declined. With the default, `deny`, such a call is refused and the page says so. The page cannot change this setting.
- **Attach files** with the + button, by dropping them or by pasting: up to 10 for a message, 100 MB each. A picture, a PDF or a short text goes into the message where the model can take it. An agent with tools also gets the path of every file, so one that runs an image or video tool can use a picture as a reference. An image profile called directly takes words only; a video profile takes one picture to start from.
- **Rewrite** has your default agent word your message better, with a prompt made for an image or a video when that is what comes out. You see it before anything is sent, and **Undo rewrite** puts your own words back. For an agent that makes pictures or clips with a tool, say so in its file: `makes: image` or `makes: video`.
- **Settings** makes, changes and removes your own agents and sets which one a new conversation starts with. A removed agent's file is kept in `agents/removed/`. Agents of a project are changed in their files.
- **Copy** takes one answer, or a code block; `/copy` takes the whole conversation. Both give Markdown.
- **What it runs on.** Each agent has the product next to its name, such as Claude Code or OpenRouter, read from its profile. A logo is shown only where its owner allows that. Other known products have two letters, such as Cl for Claude Code, and a tool Askx does not know has a terminal icon.
- **Files.** What a run made is under its answer: pictures, video, audio and PDF to look at, a short preview of text, and a download for each file. Files that changed in the folder but may be someone else's are behind a closed line. A file up to 64 MB is copied into the conversation; a larger one is shown from where it is, until it is changed or removed. A file that looks like it holds a secret has no preview.
- **Images and videos.** Ask an image or video agent or profile and each message makes one, within your budget. It can cost money, and the page says so. A video can take minutes; Stop ends the wait, but the provider may still charge for it.
- **Branch** goes on from an answer in a copy of the conversation, with the memory up to there. The first stays as it was. Both work in the same folder.
- **Commands and shortcuts.** Type `/` for the commands. ⌘/ or Ctrl+/ lists the shortcuts, such as ⌘K or Ctrl+K to choose an agent.
- **Not every profile streams.** The answer of a coding CLI arrives in one piece. A [council](/askx/council/) shows its members' turns when it has finished, and does not remember earlier messages.
- **An ACP agent runs without asking**, under its own rules. The page marks it. It cannot wait for an approval either: a call to one of Askx's own tools that needs one is refused.

### Who has to sign in

| The page is opened | Sign-in |
|---|---|
| at `localhost` or `127.0.0.1` on the same computer | none, and no token is needed |
| at any other address, this computer's own IP included | the token, at least 20 characters |
| anywhere, with `--sign-in` | the token |

Use `--sign-in` when other people have an account on the computer, or behind a tunnel. A sign-in lasts 30 days, until you sign out or start the server with another token. The page does not store the token. Without a token set, `/v1` and `/mcp` answer 401 to everything.

At `localhost`, a program that runs as you can use the page as you can. Do not leave it running where you would not leave a terminal open.

### What is stored

Conversations are in `$ASKX_HOME/chats/`, prompts and answers included, in files only you can read. **Delete** at the top of a conversation, or `/delete` on a phone, removes it with the files kept there and its memory in Askx. Files an agent made or changed in your folder stay, and so do the [audit log](/askx/audit/) and a history that an agent's own program keeps.

### From another device

```bash
export ASKX_SERVE_TOKEN=$(openssl rand -hex 24)
askx serve --chat --addr 0.0.0.0:7711
```

This opens the page to your network at the computer's IP address, over plain HTTP: do it only on a network you trust. For https, and to install the page as an app on a phone, put a proxy that ends TLS in front (Tailscale Serve and Caddy are two) and name the address:

```bash
askx serve --chat --origin https://mac.example.ts.net
```

A request from any other address is refused. Whoever has the token can run your agents on this computer. This was tested in a desktop browser at phone size, not on a phone, in Safari or through such a proxy.

## Warm sessions

A session of an ACP agent, or of a CLI profile that streams `stream-json`, keeps one process warm between calls, so the next call on that session does not start it again.

- There is one process for each Askx session. The calls of a session take turns on its process.
- It is closed after 10 minutes with no call, when a call on it fails or is cancelled, and when the server stops.
- A call with no `session` starts its own process, as on the command line.
- The process is started before the call it serves, so Askx gives it `ASKX_HOME` and `ASKX_CALL_FILE`: a file the server rewrites with the variables of each call before the call starts and removes when it ends. What the process runs through a shell belongs to the run of the call it is serving (see [Composition](/askx/composition/)).
- A change to the profile or to the session starts a new process, and the old one closes when it has been idle.

Checked on 2026-12-19 against scripted local endpoints (no hosted provider): the routes, the token, what a request may and may not do, MCP and the warm sessions (`TestS11_Serve_*`, `TestS11_MCP_*`, `TestS11_Warm_*`).
