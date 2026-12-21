# Multi-Agent Engine Integration Roadmap

## Goal

Evolve the current Antigravity + Codex gateway into a multi-engine gateway that
can add OpenCode and later agents without making every new engine another
special case in the shared UI and request-routing code. Existing Antigravity
and Codex behavior remains the compatibility baseline.

## Integration contract

Each engine has a stable, lowercase ID (`antigravity`, `codex`, `opencode`,
...). The ID is used consistently by the desktop engine selector, mobile
profile, request routing, preferences/cache namespaces, and diagnostics. A
display name is separate from the ID.

An engine adapter owns only engine-specific responsibilities:

- discover or connect to its local runtime and report readiness;
- expose capabilities (sessions, streaming, models, approvals, tools, etc.);
- translate the runtime's session, message, event, and interaction protocol to
  the gateway's existing client-facing contract;
- keep engine-specific caches and preferences namespaced by engine ID;
- fail closed for unsupported routes rather than falling through to another
  engine.

Shared gateway/UI code owns engine selection, capability-aware presentation,
common session navigation, and transport to the selected adapter. An adapter
must not read or mutate another engine's sessions, credentials, caches, or
settings.

## Incremental delivery

### Phase 0 — establish boundaries

- Keep current Antigravity and Codex paths working as-is.
- Inventory the existing `antigravity`/`codex` assumptions before refactoring.
- Introduce/agree on stable engine IDs, capability metadata, and adapter
  ownership before adding another engine's behavior.

### Phase 1 — OpenCode connection and read-only discovery

- Connect to a locally running OpenCode server using its HTTP API.
- Configure/discover the server endpoint without embedding credentials.
- Report connection/readiness and enumerate projects, agents, models, and
  sessions where the installed server API supports them.
- Keep OpenCode state and UI selection isolated from Antigravity and Codex.

### Phase 2 — basic conversation

- Create/select an OpenCode session, send a user message, and consume its event
  stream into the existing conversation UI.
- Add only the minimum capability-aware UI needed for this flow.

### Phase 3 — interactions and parity

- Add approvals, tool details, model selection, attachments, and other features
  individually after verifying the corresponding OpenCode API semantics.
- Do not imply parity for capabilities that an adapter does not implement.

## OpenCode-specific notes

- Use the locally hosted OpenCode HTTP API and its event stream; do not model
  it as Codex's JSON-RPC app-server protocol.
- Treat the published OpenCode HTTP API as experimental and isolate endpoint
  assumptions inside the OpenCode adapter.
- Start with read-only connection/discovery, then add conversation behavior.
- Do not expose server credentials or API keys to the Android client or logs.

## Acceptance criteria for each phase

- Existing Antigravity and Codex flows retain their current routing and
  preference isolation.
- The new engine is selected by stable ID and unsupported features are
  explicitly represented rather than silently routed elsewhere.
- Focused tests cover the adapter contract and engine-selection isolation for
  the changed phase.
- Any web asset changes update the relevant cache/version manifests.
