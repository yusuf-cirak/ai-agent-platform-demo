# AAOP Cockpit — Design Brief & Build Prompt

> A complete, self-contained brief for designing (and generating) the AAOP Cockpit: a
> responsive **web + mobile** app (React + shadcn/ui + Tailwind, packaged with Capacitor for
> iOS/Android) that is the power-user control center for an **Autonomous AI Organization
> Platform** (AAOP). Hand this to a designer or an AI design tool. Everything below is grounded
> in the real backend that already exists (endpoints, live event stream, data models).

---

## 1. What the product is

AAOP runs **fleets of autonomous AI agents** for an organization. Agents have their own model,
system prompt, tools, MCP integrations, knowledge bases (RAG), and "soul" (personality). They
run **sessions** (a task → a live, streaming, tool-calling agent loop that can pause for human
approval), collaborate in **works** (multi-agent task DAGs), and are governed by budgets,
permission policies, and guardrails. Everything is **multi-tenant** (org → workspace → user with
roles), **model-agnostic** (any model via a tenant's own API key), and **event-sourced** (every
token, tool call, and human intervention is a durable, replayable event).

**The Cockpit** is the human's window into this: watch agents work live, approve their tool
calls, ask the whole fleet a question by voice, launch tasks, and see cost/quality/latency
analytics — from a desk (web) or a phone (native app with push).

### Positioning / personality
A **power-user cockpit**: dense, data-rich, fast, keyboard-driven on web; thumb-friendly and
notification-driven on mobile. Think "Linear meets Grafana meets a mission-control console."
Not a consumer chatbot. The user is an **ops engineer / platform admin / AI-fleet operator**
who supervises many agents at once and needs to act in seconds.

---

## 2. Users & jobs-to-be-done

- **Fleet operator** — "What is every agent doing right now? Something needs my approval — let
  me approve it from my phone. Ask the whole fleet for a status update by voice."
- **Platform admin** — "Set budgets and permission policies. Add a provider key. Manage members
  and workspaces. Wire a webhook trigger."
- **Builder / power user** — "Configure an agent (model, tools, KB, prompt). Plan a multi-agent
  work. Launch a task and iterate until it meets a rubric."
- **Analyst** — "Where is the money going? Which agents are reliable? Where are failures and
  latency coming from?"

All four are often the **same person** switching modes — so the cockpit must make mode-switching
instant (command palette, right-rail, deep-linkable).

---

## 3. Platforms & tech

- **One responsive codebase**: React + TypeScript, **shadcn/ui** (Radix + Tailwind) components,
  Tailwind for layout, **Capacitor** to ship the same app as native iOS/Android.
- **Web** target: desktop-first density, but works down to tablet. Multi-pane.
- **Mobile** target: iOS + Android via Capacitor; native push, home-screen widgets, offline
  cache, haptics, native voice (mic + TTS), biometric-free (uses **TOTP 2FA** instead).
- **Realtime**: WebSocket to the backend for live session streams + control.
- **Design must specify both breakpoints** for every screen (web multi-pane ↔ mobile single-pane
  + bottom tabs).

---

## 4. Visual language

**Dark-first** (the platform's heritage is a GitHub-dark palette). Provide **light + dark**;
dark is the default and the hero.

- **Base palette (dark):** bg `#0d1117`, surface `#161b22`, border `#30363d`, text `#e6edf3`,
  muted `#8b949e`, accent/primary `#2f81f7` (blue). Success `#3fb950`, warning `#d29922`,
  danger `#f85149`, info `#a371f7` (purple), running/live `#2f81f7` pulsing.
- **Status color system** (used everywhere — pills, borders, dots): running=blue(pulse),
  completed=green, failed=red, suspended=amber, pending/queued=grey, satisfied=green,
  needs-revision=amber.
- **Agent avatars** are a signature element: each agent gets a **deterministic color + emoji
  icon** derived from its name (12-color palette, ~18 emoji), plus an optional group color.
  Avatars appear as chips/tiles across fleet, sessions, reports, DAG nodes. Design them as a
  reusable component (sizes: xs 16px … xl 48px; with/without name; with group ring).
- **Typography:** a clean UI sans (Inter) for chrome; **monospace** (JetBrains Mono / ui-mono)
  for tokens, ids, costs, code, streamed model output, and metrics — the monospace is part of
  the "console" feel.
- **Density:** compact by default (power-user). Provide a "comfortable" toggle. Small paddings,
  tabular numbers for metrics, sticky headers, virtualized long lists.
- **Motion:** purposeful, fast (150–250ms). Live token stream types in; status pills pulse when
  live; approvals slide in; DAG nodes animate on state change; number counters roll. Respect
  `prefers-reduced-motion`.
- **Data-viz:** sparklines, bar/area charts (cost/tokens over time), a hand-drawn-feel **DAG
  graph** (status-colored nodes with token/tool counts, bezier edges), a fleet **heatmap**,
  gauges (budget runway). Keep charts legible in both themes.
- **Iconography:** lucide (ships with shadcn). Emoji only for agent avatars + provider marks.
- **i18n:** ship **English + Turkish** (the platform already has Turkish ops strings). All copy
  externalized; RTL not required.

---

## 5. Information architecture & navigation

### Web (≥1024px): 3-zone cockpit
```
┌──────────────────────────────────────────────────────────────────────────┐
│  Top bar:  [⌘K command] [workspace ▾] [env/health dot]   [🔔 inbox] [user▾]│
├───────────┬──────────────────────────────────────────┬────────────────────┤
│  Left nav │           MAIN (routed content)          │  Right rail         │
│ (icons +  │                                          │  (contextual):      │
│  labels)  │                                          │  • Inbox / actions  │
│           │                                          │  • or Live mini-view│
│  Home     │                                          │  • or agent detail  │
│  Fleet    │                                          │                     │
│  Sessions │                                          │  collapsible        │
│  Work     │                                          │                     │
│  Agents   │                                          │                     │
│  Analytics│                                          │                     │
│  Knowledge│                                          │                     │
│  Admin    │                                          │                     │
└───────────┴──────────────────────────────────────────┴────────────────────┘
```
The **right rail** is the cockpit's superpower: it holds the **Inbox/action center** by default
and can pin a **live session mini-view** or an **agent detail** while you work elsewhere. It is
collapsible and, on wide screens, can show two stacked panels.

### Mobile (<768px): bottom tab bar + drill + command
- Bottom tabs (5): **Home · Fleet · Inbox · Work · More**. ("More" = Agents, Analytics,
  Knowledge, Admin, Settings.)
- **Command bar** reachable from a persistent top search affordance.
- **Inbox** gets its own tab (it's the mobile heartbeat — driven by push).
- Everything drills into full-screen detail; back-swipe. Right-rail content becomes a bottom
  sheet or a full screen.

### Tablet (768–1024px): 2-zone (nav rail collapses to icons; right rail becomes an overlay sheet).

---

## 6. Global systems (cross-cutting — design once, used everywhere)

1. **Command palette (⌘K / long-press search on mobile):**
   - Quick-launch: type a task → pick an agent → launch a session (with optional outcome rubric).
   - Jump-to: fuzzy search agents, sessions, works, KBs, screens.
   - NL ops query: "how much did agent X spend this week?" → answered from report facts.
   - Recent + suggested actions.
2. **Notifications & Inbox (see APP-12):** in-app toasts + the Inbox feed + **push to phone &
   email** (free channels). Every actionable event (tool approval, needs-input, task
   completed/failed/suspended, budget breach, trigger fired) becomes an inbox item and,
   per user prefs, a push/email. Design: notification item states (unread/acted), quiet hours,
   per-channel + per-event-type preference matrix, and a rich push layout (agent avatar + task +
   inline Approve/Reject actions on the notification itself where the OS allows).
3. **2FA (TOTP / authenticator):** enroll flow (QR + secret + verify 6-digit + backup codes),
   challenge on login, "trust this device", manage in Settings. No biometrics.
4. **Auth & tenancy chrome:** workspace switcher (memberships + roles), role-aware UI (viewer
   can watch but not control/edit; admin/owner see governance), current-user menu.
5. **States:** every screen needs designed **empty**, **loading (skeleton)**, **error/offline**,
   and **no-permission** states. Live data has a **reconnecting** state.
6. **Offline (mobile):** cached read views (last dashboards/reports/agent list) with an "offline"
   banner; actions taken offline queue and show a pending state.
7. **Theming & density toggles**, **haptics** (mobile: on approve/complete/error), **share/deep
   link** any session/work/report.

---

## 7. Screens (module by module)

For each: **purpose · web layout · mobile layout · key components · live/data · actions · states.**
All data/endpoints named are real.

### 7.1 Home / Overview  (`GET /dashboard`, `GET /reports/timeseries`)
- **Purpose:** 5-second situational awareness.
- **Web:** top row of **KPI cards** — Running sessions, Today's cost, **Budget runway** (gauge:
  spend vs budget, projected days left at current burn), Pending approvals (count → jumps to
  Inbox), Success rate (7-day). Below: a **live sessions strip** (horizontally scrollable agent
  avatar + task + status pulse), a **spend/tokens area chart** (14-day, toggle tokens/cost), and
  an **alerts** list (anomalies, near-budget, stuck sessions).
- **Mobile:** KPI cards as a 2-col grid; live strip; chart; alerts. Pull-to-refresh.
- **Live:** poll `/dashboard` (3s) + `/reports/timeseries`.
- **Actions:** tap a live session → Live view; tap pending → Inbox; tap alert → target.

### 7.2 Fleet console  ⭐ (workflow screen — real-time; `POST /report`, per-worker WS, fleet poll)
- **Purpose:** "What is every agent doing **right now**?" + **ask the whole fleet one question**.
- **Web:** left = **fleet grid/list grouped by agent group** (colored group headers), each worker
  tile = avatar, agent name, **current task**, status pulse, live token/step meta, elapsed time.
  An **"Org overseer"** target sits at top. Right = a **conversation pane**: pick the overseer
  (asks org status via `POST /report` with your question) or a specific worker (injects into its
  live session via WS). A prominent **voice control**: hold-to-talk mic (native SpeechRecognition,
  red pulse while listening) + a **"broadcast"** mode that sends one spoken/typed question to the
  overseer/all, with **spoken answers** (TTS toggle 🔊).
- **Mobile:** fleet as a vertical list of live worker cards (avatar + task + pulse); a floating
  **mic button** for voice broadcast; tap a worker → its live session. Voice is first-class here.
- **Live:** fleet refresh ~2.5s; per-worker WS for the selected one.
- **Actions:** broadcast question (voice/text) → overseer answer (spoken); drop into any worker;
  quick pause/resume from the tile.
- **States:** empty fleet ("no agents running — launch one"), mic-permission-denied, TTS off.

### 7.3 Sessions — Live view  (WS `GET /sessions/{id}/watch?last_seq=`)
- **Purpose:** watch one agent think + act, and intervene.
- **Web:** center = **streaming transcript**: model tokens type into a growing line
  (`StreamDelta`), finalized per turn (`StepCompleted` with usage shown as a subtle token/cost
  chip). Tool calls render as **cards**: `ToolRequested` → if **gated**, an approval panel
  (Approve / Approve-always-this-tool / Approve-as-org-rule / Reject-with-feedback / Reject-and-
  end); if **ask_user**, a structured **question form** (radio/checkbox options + optional
  comment). `ToolExecuted` shows result/error. `OutcomeEvaluation` renders a verdict row
  (✓ satisfied / ✗ revise · iteration · score/100 · feedback). Right = **control rail**: role
  badge (controller/viewer), Acquire/Release control, Pause/Resume/Cancel/Suspend, Inject
  message, Resume-suspended, 👍/👎 feedback, and session meta (agent, model, tokens, cost,
  trace → deep link to Jaeger). A **time-travel scrubber** replays events up to seq N.
- **Mobile:** full-screen transcript; control rail becomes a bottom action bar + sheet; approval
  panels are big tap targets; **push deep-links land here** with the approval pre-focused.
- **Live:** WS with durable backfill (`last_seq`) then live tail; **reconnecting** state.
- **Sessions list** (sibling screen): filter by status/agent/work; live ● on running; open any.

### 7.4 Sessions — Chat  (simple mode)
- **Purpose:** a clean chat with one agent (bubbles), for conversational tasks.
- Bubbles (user/agent/tool/system), agent picker, tool-call chips, new-chat reset. Follow-ups
  inject into the running session. Mobile-first chat ergonomics.

### 7.5 Work / DAG  (`/loops*`, `/loops/{id}/graph`, `/reports/loops*`)
- **Purpose:** design + run multi-agent task DAGs.
- **Web:** left = works list (goal, status, live ●, task counts, cost); center = **graph canvas**
  — status-colored task nodes (title, @agent avatar, tokens, tool count), bezier dependency
  edges with arrowheads, auto-layered by depth; a **node drawer** (metadata, open live session,
  time-travel). Toolbar: **✨ LLM-plan** the DAG from the goal, add task (title/agent/depends-on),
  **Start**, **Fork** the whole work, **rollback** a task + downstream.
- **Mobile:** works list; graph in a pan/zoom canvas (pinch); node tap → bottom sheet.
- **Live:** poll graph ~3s.

### 7.6 Agents  (`/agents*`, `/groups*`, `/models`, `/skills`, `/mcp`, `/kb`)
- **Purpose:** configure agents.
- **Web:** left = grouped agent list (avatar + model); right = **config form** in sections:
  Identity (name, **character**: color picker + emoji icon + group, live avatar preview, "soul"
  personality text), Brain (**model** — grouped dropdown by provider with icons from `/models`,
  only providers the tenant has a key for), Prompt (system prompt), Capabilities (tools toggles,
  **MCP servers** checkboxes + inline add, **Knowledge bases** multiselect, **Skills** checkboxes).
  A **per-agent Analytics tab** (sessions, cost, success rate, feedback, tool usage).
- **Mobile:** list → full-screen editor with collapsible sections; sticky Save.
- **Actions:** create/edit/delete; create group inline.

### 7.7 Analytics  (`/reports/*`, `/dashboard`, credit.go math, event data, trace ids)
- **Purpose:** where money/quality/latency go.
- **Tabs / sections:**
  - **Cost:** stacked area/bars by **model / agent / workspace / day**; **budget runway** gauge +
    burn-rate; **cost per successful task**; **BYOK vs platform** split (BYOK = tenant pays, $0
    platform). Uses real `response_cost`.
  - **Quality:** success-rate trend, **eval pass-rate** over time, **feedback** 👍/👎 ratio,
    **outcome-iteration histogram** (how many retries to satisfy a rubric), **failure taxonomy**
    (cluster `TaskFailed.error`).
  - **Latency:** turn latency, time-to-first-token, tool latency, session-duration distribution
    (from event timestamps + Jaeger trace deep-links).
  - **Tools:** most-used tools, tool error rate, gated-approval frequency, denied-by-policy.
  - **Leaderboards:** agents by activity / reliability / cheapest-per-task / most interventions.
  - **Heatmap:** fleet activity by hour × day.
  - **Anomalies:** cost spikes, failure spikes, sessions looping (many iterations), stuck-
    suspended.
- **Web:** rich multi-chart dashboards with filters (date range, agent, workspace, model).
- **Mobile:** one metric group per card, swipeable; tap → full chart.

### 7.8 Knowledge  (`/kb*`, `/kb/search`)
- KB list (name + chunk count); **markdown wiki editor** (file tree, wikilinks, edit/save/delete);
  **upload** (.md/.zip); **semantic search** (distance + path/heading + snippet). Mobile: KB →
  file list → editor; search as a modal.

### 7.9 Admin  (`/governance`, `/system/limits`, `/workspace/budget`, `/permission_rules`,
`/providers*`, `/secrets*`, `/oauth*`, `/mcp*`, `/triggers*`, `/skills`, `/evals*`, `/workspaces*`)
- A settings hub with sub-sections (accordion on mobile, left sub-nav on web):
  - **Governance & budgets:** org + workspace **budget** (spend vs cap progress, color at
    80/100%), **max workers/loops** (org + system), **permission mode** (auto/ask/readonly/plan),
    **gate-all** toggle, **permission rules** (allow/deny/ask glob patterns), base loop prompt,
    **ops model** selector, "generate autonomous status report".
  - **Providers / BYOK:** per-provider cards (label, "get free key" link, configured state),
    paste key → **Test** → Save / Remove. Keys never displayed.
  - **Secrets:** encrypted secret store (name/kind/write-only value), **access audit log**.
  - **Members & workspaces:** workspaces list, members table (email/name/role), add/remove,
    role change.
  - **Triggers:** cron + webhook triggers (spec, agent, task template with `{{body}}`), enable/
    disable, copyable webhook URL, last/next run.
  - **Integrations / MCP:** OAuth connect (github…), MCP catalog (add via modal), custom MCP
    (http/sse/stdio, headers/env/secret refs).
  - **Skills:** reusable prompt fragments.
  - **Evals:** golden cases (agent + task + rubric), Run all, runs table (score/verdict),
    pass-rate %.

### 7.10 Settings (personal)
- Profile, **2FA (TOTP)** management, **notification preferences** (per-channel × per-event-type
  matrix, quiet hours), theme + density, language (EN/TR), devices/sessions, sign out.

---

## 8. Notifications — free channels (design + copy)  (APP-12)

Actionable events → Inbox + optional **push to phone** + **email**, using **free** services:
- **Email:** a free SMTP tier (e.g. Brevo 300/day, Resend 100/day free, or Gmail app-password).
  Design a clean transactional email template (agent avatar, task, event, one-tap action link).
- **Phone (free, not carrier SMS):** **Telegram bot** (user links their Telegram once → messages
  are free/unlimited) and/or **ntfy.sh** (free topic-based push with its own iOS/Android app).
  Design the "link your Telegram / ntfy topic" onboarding + the message layout. **Note for the
  team:** real carrier **SMS is not free** — if true SMS is required later it needs a paid
  provider (Twilio etc.); the free path is Telegram/ntfy + email + the app's own native push.
- **Native app push** (Capacitor) for installed users, with inline Approve/Reject actions.
- **Preference matrix:** rows = event types (tool-approval, needs-input, completed, failed,
  suspended, budget-breach, trigger-fired); columns = channels (in-app, push, email, Telegram/
  ntfy); + quiet hours + per-workspace scoping. Dedupe so one event isn't 4 buzzes.

---

## 9. Responsive & mobile-native behaviors (APP-14)

- **Same components, adaptive layout:** multi-pane (web) ↔ stacked + bottom-tabs (mobile).
- **Push** wakes the app to a deep link (usually a Live session with the approval focused).
- **Home-screen widgets:** today's cost, running count, pending-approvals badge.
- **Offline:** read-cache + queued actions with pending state.
- **Haptics** on approve/complete/error; **native voice** in Fleet console; **share/deep-link**.
- **Biometric-free:** rely on TOTP 2FA + OS app-lock.

---

## 10. Component inventory (shadcn/ui based — design as a kit)

Avatar (agent, with color/emoji/group ring), StatusPill, StatusDot(pulse), KPICard, MetricNumber
(mono, tabular), Sparkline, AreaChart/BarChart, Gauge (budget runway), DAGNode + DAGCanvas,
Heatmap, DataTable (sortable, virtualized, expandable rows), CommandPalette, Toast, InboxItem,
ApprovalCard, AskUserForm, ToolCallCard, StreamLine (typing), ControlRail/ActionBar, WorkspaceSwitcher,
RoleBadge, ProviderCard, SecretRow, TriggerRow, PermissionRuleRow, ChartFilters, EmptyState,
Skeleton, OfflineBanner, MicButton (listening state), TTSToggle, NotificationPrefMatrix, TOTPEnroll,
BottomTabBar, RightRail, PageHeader. Provide **light + dark** and **compact + comfortable** for each.

---

## 11. What we need designed (deliverables)

1. **Design system / kit** (colors, type scale, spacing, the component inventory above, both
   themes + both densities, mobile + web variants).
2. **Every screen in §7**, at **web (≥1024)** and **mobile (<768)** breakpoints, including
   **empty / loading / error / offline / no-permission** states.
3. **The hero flows** as click-throughs: (a) push → approve a tool call from phone; (b) Fleet
   console voice-broadcast → spoken answer; (c) quick-launch a task from ⌘K; (d) plan + run a
   multi-agent Work and watch the DAG live; (e) configure an agent (model + tools + KB).
4. **Notification layouts** (in-app toast, push with actions, email template).
5. **Motion spec** for: live token stream, status pulse, approval slide-in, DAG state change,
   number roll, mic listening.
6. **App icon + splash** (dark, the 🤖 AAOP mark), and OS push/widget assets.

---

## 12. Grounding notes for the designer (so mocks match reality)

- Live data is an **event stream**; design should show *motion* (things are happening), not
  static tables. The signature moments are **a token stream typing** and **an approval sliding in
  that you can act on in one tap**.
- **Agent identity via color+emoji** is the through-line — use it to make dense fleets scannable.
- Costs/tokens/ids are **monospace + tabular**; status is **color + pulse**.
- The **right rail (web)** and the **Inbox tab + push (mobile)** are what make this a *cockpit*
  rather than a set of pages — keep action-at-hand no matter where the user is.
- Roles matter: **viewer** sees but cannot act (design the disabled/hidden states); **admin/
  owner** get governance.
- Two languages (EN/TR). Keep labels short; numbers/units locale-aware.
</content>
