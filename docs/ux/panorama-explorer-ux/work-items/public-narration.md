# Existing contract: public narration boundary

Read `../README.md`, `../product.md`, and `../narration-and-privacy.md` first.

## Current status

This work item is retained as a privacy contract. No backend narration changes are requested for the Explorer Console visual work; the existing application already emits public field-note content separately from private reasoning.

## Required result

- Preserve public `delta.content` / final field-note events so the UI can stream the user's intended user-facing narration.
- Stop enabling, publishing, logging token-by-token, or newly persisting provider `delta.reasoning`.
- Ensure `memory.History`/startup history payloads never return legacy stored reasoning. Do not destructively migrate or erase old databases.
- Keep using the existing test coverage for the public/private content boundary.

## Checks

- If a future change touches these boundaries, add sentinel tests and run focused `internal/loop` and `internal/memory` tests.
- Never use a live model to test the privacy boundary.
