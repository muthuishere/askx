# Logos in the chat page

`chatweb/logo-NAME-light.svg` is for a light page and `logo-NAME-dark.svg` for a dark one. The logos of
other companies are their own files, unchanged except for the file name, taken on 26 December 2026.

**These marks belong to their owners. Showing one says which product answered; it does not mean that its
owner made, sponsors or endorses Askx. The MIT licence of Askx does not cover them.**

| Logo | File at the source | Source | Terms |
|---|---|---|---|
| Devin | `Devin_Symbol.svg`, `Devin_Symbol_Light.svg` | the brand kit at https://devin.ai/brand | Offered for download as "the official logos and motion assets for Devin and Cognition. Ready for whatever you're making." No other terms on the page |
| OpenCode | `opencode-logo-transparent-light.svg`, `-dark.svg` | the brand assets at https://opencode.ai/brand | A trademark of Anomaly. Not to suggest endorsement, not in a product or company name, not on merchandise. Tools that work with OpenCode "can say so" |
| OpenRouter | `glyph-ink.svg`, `glyph-cloud.svg` | the logos at https://openrouter.ai/brand | Offered for download, the glyph for small sizes. "Please don't stretch, recolor, or remix the marks." |
| Any tool or address Askx does not know | `logo-unknown-*.svg` | drawn for Askx | MIT, as Askx |

## Letters

A product Askx knows and has no logo of gets two letters on a square, drawn by the page (`.tile` in
`app.css`, letters in `chat_runs.go`). They are Askx's own: not the shape, colour or typeface of the
vendor. No two products share letters or colour.

| Letters | Product |
|---|---|
| Cl | Claude Code |
| Cx | Codex |
| Co | GitHub Copilot |
| Ge | Gemini |
| Ag | Antigravity |
| Gr | Grok |
| Fr | Freehand |
| OA | OpenAI |
| An | Anthropic |
| xA | xAI |
| Cf | Cloudflare |
| Gq | Groq |
| Ve | Vercel AI Gateway |
| DS | DeepSeek |
| Mi | Mistral |
| fa | fal |
| A2 | A2E |

## Why these have letters and no logo

Their terms, read on the same day, ask for permission first, or offer no file for this:

| Product | What the terms say |
|---|---|
| Claude Code, Anthropic | "You may only use our trademarks as specifically permitted by us and only in materials we approve beforehand." https://www.anthropic.com/legal/trademark-guidelines |
| Codex, OpenAI | "You may use the OpenAI trademarks solely for the purposes expressly authorized by OpenAI." https://openai.com/brand/ |
| GitHub Copilot | "Do not use GitHub trademarks, logos, or artwork without GitHub's prior written permission." There is no Copilot logo of its own since 2025. https://brand.github.com/foundations/logo |
| Gemini, Antigravity | A request to Google comes first; "Use plain text." https://about.google/brand-resource-center/ |
| Grok, xAI | Marks may be used to refer to the service, but only the files at the download link, and those hold no Grok logo. https://x.ai/legal/brand-guidelines |
| Cloudflare | Logos need written permission; the name in words does not. https://www.cloudflare.com/trademark/ |
| Groq | Not in a user interface without a licence. https://groq.com/trademark-policy |
| Vercel | Written permission first. https://vercel.com/geist/brands |
| DeepSeek | Written permission first (clause 6.2 of its terms of use) |
| Mistral | "Partners and collaborators are welcome to use our brand"; whether Askx is one is not clear. https://mistral.ai/brand |
| fal, A2E, Freehand | Not looked up |

To add one that is allowed, put its two files in `chatweb/` under the key in `chat_runs.go` (such as
`logo-claude-light.svg`) and add a row above. It takes the place of the letters, in older answers too.
