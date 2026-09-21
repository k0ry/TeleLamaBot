## Why

The bot already talks to Ollama and vLLM but throws away usage, latency, and tool timing. Operators and users cannot see how expensive a question was, how context grew across agent turns, or whether `search_documents` dominates the next prompt. Telegram is the only UI this process has, so usage has to show up as a command, not a web dashboard.

## What Changes

- Record every LLM HTTP call (`Generate` and `Chat`, including agent rerank) and every `search_documents` execution as structured events.
- Persist events in a dedicated SQLite file that survives process restart, with global monotonic task IDs.
- Expose `/usage` (personal totals), `/usage <id>` (one task timeline), and admin-only `/usage all` (process totals).
- Scope `/usage*` to private chats. Never store prompt text, tool arguments, or tool payloads — sizes and provider token counts only.
- Parse provider usage when present (`prompt_eval_count` / `eval_count` on Ollama; `usage` on vLLM). Treat cached tokens, reasoning tokens, and estimated cost as optional.

## Non-goals

- Web UI, TUI, HTTP metrics endpoint, or log-only dashboard.
- Wiring `Agent.Reply` into `cmd/bot` / `Handler` (the live bot still uses `Generate`; instrumentation covers both so `/usage` is not empty).
- A real tokenizer, price table, or non-zero `estimated_cost` (show n/a / omit the row).
- Storing usage in the documents/sqlite-vec database.
- New tools (`read_file`, `git_diff`, tests). Only `search_documents` exists.
- Per-user leaderboards or dumping other users' questions to admins.

## Capabilities

### New Capabilities

- `usage-recording`: Create a usage task per user question, wrap LLM and tool calls, persist token/size/latency events in SQLite without storing payloads.
- `usage-command`: Telegram `/usage` views for the caller and `/usage all` for configured admins, rendered as Russian ASCII summaries and per-task timelines.

### Modified Capabilities

- (none — main specs are empty; command handling is specified here rather than as a delta on an unpublished bot-commands spec)

## Impact

- New package `internal/usage` (store + recorder). `internal/storage` stays documents-only.
- `internal/llm`: decode usage from Ollama/vLLM responses; wrap `Client` / `ChatClient` to emit events.
- `internal/agent`: attach task/turn context; wrap `search_documents` (and nested rerank Chat).
- `internal/bot`: `/usage`, `/usage show`, `/usage all`, `/usage <id>`; `/start` help line; private-chat gate.
- `internal/config`: `USAGE_DB_PATH`, `USAGE_ADMIN_IDS`.
- `cmd/bot`: open the usage DB and inject the recorder (usage works even when RAG is off).
- `cmd/eval`: same recorder so eval runs produce tasks.
- Dependency: existing `mattn/go-sqlite3` (CGO), not sqlite-vec.
- Tests: fake LLM/tool clients asserting events, command ACL, and rendered text. No live Telegram/LLM.
