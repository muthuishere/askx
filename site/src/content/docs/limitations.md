---
title: Limitations
description: What Askx does not do, where its guarantees end, and what has not been run.
---

This page lists what Askx does not do and where its checks stop. Each item is stated by the specification or visible in the code, and the page it links to says more.

## Not built

- **No background server.** `askx serve` runs in the foreground until SIGINT or SIGTERM. See [Server and MCP](/askx/serve/).
- **Askx does not control a CLI that uses its own tools.** A CLI profile runs Askx's tools, unless a `provider: cli` profile or its agent says [`tools: own`](/askx/tools/#a-cli-with-its-own-tools). Askx's approval and deny list do not reach such a program. What a CLI program does on its own is covered under [Tokens and cost](#tokens-and-cost) and [Safety](#safety).
- **No automatic routing.** Askx does not choose an agent or a model for a call. A call names a profile or an agent, or uses the default for its type.
- **A follow-up does not continue the last conversation.** A call continues one only when you pass `--session NAME`. See [Sessions](/askx/sessions/).
- **No prices.** Askx ships none, so a USD budget needs a price from a profile's `price`, `default_price`, a price hook or the library's `Price`. A rate of zero is not a price. A USD limit on a profile that nothing prices is exit 3 before any call, even where the provider would report a cost. See [Budget and cost](/askx/budget/).
- **Four types.** `does` is `text`, `image`, `video` or `decision`. Speech, music and transcription are not built.
- **A tool that asks for input is not answered, apart from approvals.** Askx answers only the approval requests it raises itself. MCP elicitation is not built: a call in which a tool asks for anything else ends with exit 1 and the error `a tool asked for input (KIND): askx answers only the approvals it raises`.
- **No command writes a project agent.** `askx agent add` and `askx agent remove` write and delete global agents. A project agent is a file in the repository: create it, or delete it, yourself.
- **No setting for reasoning effort or sampling.** The keys of a profile are the ones in the [reference](/askx/reference/#a-profile), and none sets them.
- **No chat in the terminal.** Each call is one question and one result, and `--session` carries a conversation from one call to the next. To talk, open the [chat page](/askx/serve/#chat-page).

## Safety

- **`bash` is not a sandbox.** The deny list catches obvious accidents (`rm -rf` on `/` or `~`, `sudo`, `curl | sh` and the like), and `bash` can still change anything you can. A model that runs `env -i askx ...`, or `unset ASKX_RUN_ID`, in its own shell starts a run at the top with a budget of its own. The deny list does not try to catch that, and the keys such a call would need are already in the model's environment. Use `--tools none` or a container for work that must not be able to. See [Policy and approval](/askx/policy/).
- **The risk guard is an extra net.** With `guard: on` a classifier rates each tool call, and the guard can only raise a decision, never lower one. A classifier interprets and never authorises: the deny list, the working-directory confinement and the approval mode remain the controls.
- **ACP profiles start in bypass.** `approve: ask` has no effect on what an ACP agent does inside its own session, and under `approve: deny` an ACP profile still runs. The tools Askx itself runs for it still go through the deny list, the workdir rules and the audit, and the record says `bypass (acp)`. Use an API profile when you want strict approval.
- **Some runs never stop for approval.** A freehand or code run, a call made inside code mode and an ACP profile cannot be paused. Under `ask`, with nobody who can answer, a call that needs approval is denied (exit 6).
- **One approval for each round.** When a turn holds several calls that need approval, the first stops the run. The model is told the others were not run and asks again, and each repeat is a request of its own.
- **A CLI or ACP program may use tools of its own.** Askx offers such a profile its tools and runs them under policy. When the program runs its own tool turns, Askx sees only the prompt and the final answer, so the policy and the audit record cover those two and nothing between them.

## Tokens and cost

- **An estimate is a floor.** When a provider reports no usage, which is the case for agent CLIs, ACP agents and the `devin` provider, Askx estimates the tokens from the text sent and received, one for every four bytes, and sets `estimated`. The framing an adapter wraps around a request and the prompt a harness adds are not counted. When an external CLI runs its own tool turns the estimate can undercount heavily.
- **A provider's own cost is read from one place.** Askx reads the cost a provider reports from the reply to a call that is not streamed, on the OpenAI wire (the `usage.cost` field some gateways add). A streamed call and the Anthropic wire show Askx no cost, so they are priced from rates.
- **A decision can pass its limit.** Up to 16 questions are in flight at once and each is counted when its answer arrives, so a ranking or a filter can pass a limit by at most 16 questions.
- **A council can pass its limit.** The members answer the first round at the same time, and each is counted when its answer arrives, so that round can pass a limit by what those calls spend.
- **The turn limit is fixed.** A run that calls tools for 10 turns without an answer stops with exit 4 and the error `stopped by limit maxTurns before an answer`. A message on the [chat page](/askx/serve/#chat-page) may take 50. No flag or key changes it.

## Decide

- A decision reads images, audio, video and PDFs only when its provider does. `gemini` takes all of them, `typesafe`, `openrouter` and `openai` PNG and JPEG, and a text profile none; anything else is exit 3 and nothing is sent.
- Files are not redacted before they are sent, and Askx does not split a long video or PDF: past the provider's limit the call fails.
- A ranking or a filter takes at most 1,000 items and a pick at most 255 options. A pick or a rank needs at least two distinct items.
- A decision made with a text profile is not calibrated: the probabilities are not real, and `data` says `calibrated: false`.
- A decision profile's key is read from the process environment or from [sec](/askx/profiles/#keys-from-sec). A key that is only in `$ASKX_HOME/.env` is not found, and the call is exit 3 naming the variable.
- With a key from sec, `--stream` is not live and the terminal is not asked to approve a tool call, because sec shows the output when the call ends.
- A filter keeps the items that are yes. A no and an unsure are both dropped, and `data.items` says which each was.

See [Decide](/askx/decide/).

## Images and video

- **A reply that is only a URL is an error.** It is exit 1, because Askx makes no request of its own to an address a provider names. A URL you name as an attachment is a different case: Askx fetches it ([Attachments](/askx/attachments/)).
- **No video from `openrouter`, `codex-cli` and `agy-cli`.** Their clients make images only, and `does: video` with them is exit 3 when the config is read.
- **`profile test` makes no live call** for an image or video profile, because a generation is paid for. It runs the checks that cost nothing.
- **`askx serve` does not serve image or video agents,** because a file needs `-o` and a request names none.

See [Images and video](/askx/media/).

## Streaming and servers

- A one-shot `cli` profile cannot stream: exit 3. Images and PDFs cannot be sent with `--stream`: exit 2.
- `POST /mcp` is the plain form of the Streamable HTTP transport. It offers tools only, has no stream and no `Mcp-Session-Id`, and `GET /mcp` is 405.
- A request to `askx serve` has no field for the model, a key, the approval mode, the deny list or the working directory. They come from the config and from where the server was started.
- Warm processes are kept for the sessions of ACP agents and of CLIs that stream `stream-json`, and for nothing else.
- `askx serve` speaks plain HTTP. On an address that is not loopback the token is the only protection, and TLS belongs in front of it.

## Sessions

- `askx session rewind`, `drop` and `branch`, and the library's `SessionRewind`, `SessionDrop` and `SessionBranch`, change the conversation only. Files, shell commands, MCP calls and the other effects of the removed turns are not undone.

## Platforms and tests

- **Windows.** Askx builds for Windows: `GOOS=windows go build ./cmd/askx` succeeded on 2026-12-19. The installers and basic commands were run on Windows on 2026-12-25; the test suite was not. There is no `env` utility on Windows, so a call keeps its variables in the process environment until it ends, and calls of one process that need that run one at a time.
- **The tests use scripted local endpoints.** No test needs a network, a key or an installed CLI, so the suite has not called a hosted provider or an agent CLI. It passed on 2026-12-19 (`go test ./...`). `askx profile test NAME` makes one live call to check a profile of your own.
