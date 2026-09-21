## 1. Config

- [x] 1.1 Add `USAGE_DB_PATH` (default `data/usage.sqlite`) and `USAGE_ADMIN_IDS` (comma-separated Telegram user ids, default empty) to bot `internal/config`, with tests for parsing, empty list, and invalid ids. Verify `go test ./internal/config` passes.
- [x] 1.2 Document the new variables in `.env.example`. Verify the file lists both names with safe placeholders.

## 2. Usage store

- [x] 2.1 Create `internal/usage` with SQLite open/migrate for `tasks`, `llm_calls`, and `tool_calls` as in design.md (WAL, busy timeout, no sqlite-vec). Verify a temp-file test opens twice and still sees the schema.
- [x] 2.2 Implement `StartTask`, `Finish`, `RecordLLM`, and `RecordTool` so writes never store prompt or payload text. Verify tests insert a task with a unique secret string in the question path and that `sqlite_master` plus table scans do not contain that string.
- [x] 2.3 Implement summary and timeline queries (filter by `user_id` or all users) including tool-share percentages and omitted zero optional fields. Verify tests with two users: personal query returns only one user; all-users query sums both; reopen the DB file to prove restart durability.

## 3. LLM usage decoding

- [x] 3.1 Add `llm.Usage` and change `Client.Generate` / `ChatClient.Chat` to return it. Parse Ollama `prompt_eval_count`/`eval_count` and vLLM `usage` plus optional cached/reasoning details. Verify `go test ./internal/llm` covers present tokens, missing optional fields, and that existing chat/generate tests compile against the new signatures.

## 4. Recorder wrappers

- [x] 4.1 Add `usage` wrappers around `Generate` and `Chat` that time the call, read task/turn/purpose from context, and record an LLM event; nil recorder is a passthrough. Verify a fake inner client with a started task produces one `llm_calls` row with latency and tokens, and that a call without a task does not insert.
- [x] 4.2 If `StartTask` or `Record*` fails, the wrapper/caller MUST still return the model result. Verify a test with a closed DB still gets the inner Generate/Chat result.

## 5. Agent recording

- [x] 5.1 In `Agent.Reply`, start a `documents` task, set turn numbers on each loop iteration, record `search_documents` by byte sizes and `len([]rune)/4`, and mark rerank Chat as purpose `rerank` on the same turn. Verify `go test ./internal/agent` covers: one task per Reply, tool row without query text, rerank row on turn 2, and existing citation/history tests still pass after Chat signature updates.

## 6. Telegram commands

- [x] 6.1 Start a `generate` task around `Handler` `Generate` (turn 1, purpose `generate`) and finish it on success or LLM error. Verify a private-text Handle test creates one task and that `/usage` / `/start` do not.
- [x] 6.2 Implement `/usage`, `/usage show`, `/usage <id>`, `/usage show <id>`, and `/usage all` in `handleCommand`: private-chat only, personal vs admin ACL via `USAGE_ADMIN_IDS`, Russian summary/timeline/empty/denied/not-found/help copy, `/start` mentions `/usage` but not `/usage all`. Verify `go test ./internal/bot` covers group refusal, two-user isolation, non-admin `/usage all`, empty admin list, owner timeline, stranger not-found (no token digits), and unknown commands unchanged.

## 7. Process wiring

- [x] 7.1 Open the usage DB from `cmd/bot`; on open failure log and use a no-op recorder. Inject wrappers into the handler. Verify `go test` still passes and `make vet` is clean; `/usage` with a failed open replies that usage is unavailable (handler test with nil/noop query).
- [x] 7.2 Wire the same recorder into `cmd/eval` when `-llm` runs `Agent.Reply`. Verify eval still compiles (`go test ./cmd/eval` or `go build ./cmd/eval`).

## 8. Docs and suite

- [x] 8.1 Update README command table and `/start` description for `/usage`. Verify the docs mention private chat and do not document `/usage all` as a public command.
- [x] 8.2 Run `make test` and `make vet` and confirm both pass.
