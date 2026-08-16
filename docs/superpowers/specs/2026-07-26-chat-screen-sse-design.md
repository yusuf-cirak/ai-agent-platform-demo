# Chat screen (SSE) — design

Date: 2026-07-26
Branch: saas-frontend

## Goal

Replace the split Sessions list + SessionWatch with a single ChatGPT/Gemini-style
chat screen where a session's whole life happens in one conversation surface:
every step streams in, ask_user renders a questionnaire, take-control and
approve/reject live inline (not a separate bar), and no frames are ever lost.
Chats are agent-optional — a chat starts immediately with a default agent;
skills and knowledge bases are the primary things a user attaches to a chat,
with a specific agent as an optional preset.

## Decisions (confirmed)

1. **Transport: SSE + POST control** (not hardened-WS). Streaming is one-way SSE
   with native `Last-Event-ID` resume; control (take-control, ask answer, inject,
   pause/resume/cancel, approve/reject) goes over POST.
2. **Screen: Sessions becomes the chat.** Left rail = session list + New chat;
   center = the selected session's chat; bottom = composer. No standalone
   SessionWatch/SessionsList afterward.
3. **Agent-optional chats.** A chat runs with no bound agent (generic worker:
   default model + bash/file/kb_write). Attaching skills/KBs (and optionally an
   agent) is the point; agents are presets for special jobs.
4. **Attachments via an ephemeral per-chat agent.** Selecting skills/KB/model on a
   chat writes them to a hidden `kind='chat'` agent bound to the session, so the
   existing GetAgent + skills-materialization + kb_write paths work unchanged.
   Picking an existing agent uses it directly.
5. **Phased.** Phase 1 = SSE + POST control + chat UI + ask_user + reliability
   (agent-optional: none or an existing agent). Phase 2 = per-chat skills/KB/model
   attach via the ephemeral agent.
6. **WS kept temporarily.** The `/watch` WS stays during Phase 1 for back-compat,
   then is removed once the chat screen is the only consumer.

## Architecture

### Transport (backend)

**`GET /api/sessions/{id}/stream` (SSE).** On connect, read persisted events after
the resume point (`Last-Event-ID` header, falling back to `?last_seq=`), emit each
as `id: <seq>\ndata: <json-frame>\n\n`, then subscribe to the in-process event bus
and live-tail new events the same way. `Content-Type: text/event-stream`, no
buffering, periodic `: keep-alive` comment every ~15s. Auth mirrors the WS: a valid
session cookie, or `?token=<clerk-jwt>` for EventSource (which can't set headers).
The role (controller/viewer) is sent as an initial `event: control` frame.

Because each frame carries `id: <seq>` and EventSource auto-reconnects sending
`Last-Event-ID`, a dropped connection resumes exactly at the next unseen seq — this
is the "receive all frames" guarantee, replacing the WS hook's single-retry /
always-last_seq=0 behavior.

**`POST /api/sessions/{id}/control` (control).** Body `{action, cmd, payload}`,
identical to the WS `Msg` shape, so the existing hub switch (acquire/release/
intervene) and `CommandRouter.Push` are reused. Handles: acquire, release, and
intervene with cmd ∈ {pause, resume, cancel, inject_message, approve_tool,
reject_tool, answer}. Returns `{ok, role?, error?}`. The worker side is unchanged
(same commands over the same router).

**Control lock without a WS connection.** The lock currently keys on the WS conn id;
with stateless POSTs it keys on the acquiring user with a short lease (renewed by
any control POST). One human operator per session; `// ponytail: userID-keyed lock,
per-conn if multi-operator contention appears`. Viewers (role=viewer) are refused
control POSTs, same as today.

### Chat UI (`apps/web/src/features/chat/`)

- **`useSessionStream(id)`** — EventSource wrapper replacing `useSessionWatch`.
  Yields `{frames, status, role}`; dedupes by `seq` (native resume can re-deliver
  a boundary event); native reconnect (no manual retry logic). Control is separate
  POST mutations, not a `send()` on the stream.
- **`useControl(id)` / `useAnswer(id) / useInject(id)`** — POST mutations to
  `/control`. Thin `react-query` mutations.
- **`ChatScreen`** — 3-zone: left `SessionRail` (list from `dashboard.sessions` +
  New chat), center `ChatThread`, bottom `Composer`.
- **`ChatThread`** — maps `buildTranscript(frames)` (reused verbatim) into chat
  bubbles: assistant left, injected-user right, tool/step/kb/system as inline
  step rows; StreamDelta types live. Auto-scroll.
- **`Questionnaire`** — renders an awaiting `ask_user` item: question + options
  (single/multi via radio/checkbox) + optional comment box (when `allow_comment`);
  submit → `useAnswer` `{request_id, selected, comment}`. This UI does not exist in
  apps/web today and is the main net-new component.
- **`ToolCard`** (moved from SessionWatch) — gated tool inline with Approve/Reject
  when controller and awaiting.
- **`Composer`** — message box (Enter to send). Ongoing session → inject_message;
  new chat → create session with the first message. Attach chips (Agent / Skills /
  Knowledge) are present but wired in Phase 2.
- **Inline controls** — take/release control + pause/resume/cancel rendered in a
  compact header of the thread, not a separate footer bar.

### Attachments (Phase 2)

A new chat with no explicit agent creates a hidden `agents` row (`kind='chat'`,
excluded from the Agents list) owned by the session; the composer's Skills /
Knowledge / model pickers write that agent's bindings (reusing SetAgentSkills /
SetAgentKnowledge / model). GetAgent, skills file-materialization, and kb_write
then apply with zero worker change. Selecting an existing agent binds the session
to it directly and skips the ephemeral row. `agents` gains `kind TEXT DEFAULT
'user'` (idempotent ALTER); ListAgents filters `kind='user'`.

## Data flow

new chat: Composer → `POST /sessions {task, chat:true, agent_id?}` → session id →
navigate → `useSessionStream` opens SSE → backfill + live steps.
ask_user: worker emits ToolRequested{ask_user} → SSE frame → Questionnaire →
`POST /control {cmd:"answer", payload:{request_id, selected, comment}}` →
CommandRouter → worker `_await_answer` unblocks.
take control: `POST /control {action:"acquire"}` → lock → controller frame.

## Error handling

- SSE disconnect → EventSource native reconnect with Last-Event-ID; UI shows a
  "reconnecting" pill, frames resume with no gap or dup (seq dedupe).
- Control POST when not controller / viewer → 403, toast.
- ask_user answer after timeout (worker already moved on) → control POST returns
  ok but no-op; UI clears the questionnaire on the next frame.
- Backfill query failure → stream still opens live; UI notes history may be partial.

## Testing

- Backend: SSE handler emits `id:`/`data:` and honors Last-Event-ID (unit over the
  formatter + a fake bus); `POST /control` routes each cmd to the router (reuse the
  hub switch test shape); lock acquire/lease/viewer-refusal.
- Frontend: `buildTranscript` unchanged (existing coverage); a small test that the
  Questionnaire builds the right answer payload; seq-dedupe in the stream hook.
- Manual: open a chat, stream steps live; ask_user → answer; gated tool → approve;
  close/reopen the tab mid-run → no missed frames; `go test ./...` + `pnpm build`.

## Out of scope (this spec)

- Removing the WS `/watch` path (done after Phase 1 proves out).
- Voice / ops-console features (separate).
- Multi-operator control contention (userID lock is enough now).
