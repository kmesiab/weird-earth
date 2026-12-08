# Agent work item: public narration boundary

Read `../README.md`, `../product.md`, and `../narration-and-privacy.md` first.

## Scope

Update only Go event/driver/memory code and their directly related Go tests. Do not edit `internal/dashboard/static/*`, unrelated packages, dependencies, or other docs.

## Required result

- Preserve public `delta.content` / final field-note events so the UI can stream the user's intended user-facing narration.
- Stop enabling, publishing, logging token-by-token, or newly persisting provider `delta.reasoning`.
- Ensure `memory.History`/startup history payloads never return legacy stored reasoning. Do not destructively migrate or erase old databases.
- Update tests to feed a private sentinel and public field note, and assert only the public note is exposed/persisted/returned.
- Keep behavior for tool calls, `TurnPause`, and explicit final public note intact.

## Checks

- Run focused tests for `internal/loop`, `internal/memory`, and `internal/dashboard` if touched.
- No live model calls, Docker, or persistent user-data mutation.
