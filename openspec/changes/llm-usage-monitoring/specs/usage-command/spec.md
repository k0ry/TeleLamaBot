## Purpose

Shows persisted LLM and tool usage in Telegram as a personal summary, an admin-wide summary, and a per-task turn timeline, without exposing other users' questions.

## ADDED Requirements

### Requirement: Private-chat usage commands
The system SHALL handle `/usage`, `/usage show`, `/usage <id>`, `/usage show <id>`, and `/usage all` only in private chats. In a group or supergroup the system MUST refuse with a Russian message that usage is available only in a private chat with the bot. The `/start` help text MUST mention `/usage`. Unknown commands other than these MUST keep the existing unknown-command reply.

#### Scenario: Private /usage is accepted
- **WHEN** a user sends `/usage` in a private chat
- **THEN** the bot replies with that user's usage summary and does not call the language model

#### Scenario: Group /usage is refused
- **WHEN** a user sends `/usage` in a group chat
- **THEN** the bot replies that usage is available only in a private chat and does not reveal totals

### Requirement: Personal summary
`/usage` and `/usage show` with no id SHALL reply with a Russian ASCII summary for the calling Telegram user only: completed task count, summed input/output tokens, optional cached tokens, optional estimated cost, averages (tokens, turns, tool calls per completed task), optional cache-hit rate, and tool share by approximate output tokens. Rows whose values are unknown (cached tokens, cost, cache-hit rate) MUST be omitted rather than shown as zero. An empty personal history MUST say that there are no tasks yet.

#### Scenario: Caller sees only their totals
- **WHEN** user A has tasks and user B has other tasks, and A sends `/usage`
- **THEN** the reply counts only A's tasks

#### Scenario: Empty history
- **WHEN** the caller has no tasks
- **THEN** the reply states that there are no tasks yet and does not invent counts

#### Scenario: Omit unknown cost
- **WHEN** no price map is configured
- **THEN** the summary does not show a dollar cost row

### Requirement: Task timeline
`/usage <id>` and `/usage show <id>` SHALL reply with a Russian ASCII timeline for that global task id: each turn lists the chat/generate LLM token total for that turn, then each tool on that turn with its approximate output tokens. A nested rerank call MAY appear under the same turn. The owner of the task MAY view it. A configured admin MAY view any task. Any other user MUST receive a Russian not-found message that does not confirm whether the id exists. A non-numeric id other than `show` or `all` MUST receive a Russian usage-help message.

#### Scenario: Owner reads their timeline
- **WHEN** the owner sends `/usage 184` for their task
- **THEN** the reply lists turns with LLM token totals and tool lines

#### Scenario: Stranger cannot probe ids
- **WHEN** a non-admin user sends `/usage 184` for a task they do not own
- **THEN** the reply is a not-found message with no token numbers

### Requirement: Admin global summary
`/usage all` SHALL reply with the same summary shape as `/usage`, aggregated across all users, only when the caller's Telegram user id is listed in `USAGE_ADMIN_IDS`. Any other private-chat caller MUST receive a Russian access-denied message and MUST NOT see global totals. If `USAGE_ADMIN_IDS` is empty, nobody is an admin. The global summary MUST NOT list other users' questions, tool arguments, or a per-user leaderboard. `/start` MUST NOT advertise `/usage all`.

#### Scenario: Admin sees process totals
- **WHEN** an id in `USAGE_ADMIN_IDS` sends `/usage all` in a private chat
- **THEN** the reply sums tasks and tokens for every user

#### Scenario: Non-admin is denied
- **WHEN** a user whose id is not in `USAGE_ADMIN_IDS` sends `/usage all`
- **THEN** the reply is an access-denied message with no totals

#### Scenario: Empty admin list
- **WHEN** `USAGE_ADMIN_IDS` is unset or empty and anyone sends `/usage all`
- **THEN** the reply is an access-denied message
