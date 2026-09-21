## Purpose

Records LLM and tool-call usage for each user question so token counts, latency, and context growth survive process restart without storing prompt or tool payloads.

## ADDED Requirements

### Requirement: Task per user question
The system SHALL open one usage task for each user question sent to the language model, including one-shot generation and agent replies. A task MUST have a process-wide monotonic positive integer identifier, the Telegram `from.id` of the asking user, the model name, and an agent identifier distinguishing one-shot generation from the documents agent. Commands that do not call the language model, including `/usage`, MUST NOT create a task.

#### Scenario: One-shot generation creates a task
- **WHEN** a user sends ordinary text that is forwarded to the language model
- **THEN** the system creates exactly one task owned by that user with a new global id

#### Scenario: Usage command does not create a task
- **WHEN** a user sends `/usage` or `/usage all`
- **THEN** no new task is created

### Requirement: LLM call events
The system SHALL record an LLM event for every language-model HTTP call that belongs to a task, including one-shot generation, each agent chat turn, and nested rerank calls. Each event MUST include timestamp, task id, agent identifier, model, turn number, purpose (`generate`, `chat`, or `rerank`), latency, and token counts when the provider returns them (`input`, `output`, and optionally `cached` and `reasoning`). Estimated cost MAY be stored as zero when no price map is configured. A nested rerank call MUST use the current turn number and purpose `rerank`; it MUST NOT increment the turn number.

#### Scenario: Provider returns token usage
- **WHEN** Ollama or vLLM returns prompt and completion token counts
- **THEN** the LLM event stores those counts as input and output tokens

#### Scenario: Optional token fields absent
- **WHEN** the provider omits cached or reasoning tokens
- **THEN** the event is still stored and those fields are empty rather than invented

#### Scenario: Rerank stays on the same turn
- **WHEN** the documents agent reranks search hits with an extra chat call during turn 2
- **THEN** that call is recorded as purpose `rerank` with turn number 2

### Requirement: Tool call events
The system SHALL record a tool event for every `search_documents` execution that belongs to a task. Each event MUST include tool name, turn number, input size in bytes, output size in bytes, duration, and an approximate output token count derived from output rune length divided by four (integer division). The system MUST NOT persist tool argument text or tool result text.

#### Scenario: Search is recorded by size
- **WHEN** the agent calls `search_documents` with a query and receives a JSON hit list
- **THEN** a tool event stores the name `search_documents`, byte sizes of the argument JSON and result JSON, duration, and approximate output tokens, without the query string or hit text

### Requirement: Payload privacy
Usage storage MUST NOT contain user message text, system prompts, assistant text, tool argument values, or tool result payloads. Only numeric measurements, model name, agent identifier, tool name, timestamps, turn numbers, and Telegram user ids are allowed.

#### Scenario: Database has no prompt text
- **WHEN** a question containing unique private wording is handled
- **THEN** that wording is absent from the usage database

### Requirement: Durable SQLite store
The system SHALL persist tasks and events in a SQLite database file dedicated to usage, independent of the documents database. Data MUST remain available after process restart. If a usage write fails, the user-facing language-model reply MUST still proceed; the failure MUST be logged without secrets.

#### Scenario: Survives restart
- **WHEN** tasks exist on disk and the process restarts
- **THEN** `/usage` still reports those tasks

#### Scenario: Usage write failure is non-fatal
- **WHEN** the usage database is temporarily unavailable during a question
- **THEN** the user still receives the model reply (or the usual model-error message) and the process logs the usage error
