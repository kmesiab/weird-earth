# Agent work item: browser evidence and standalone report

## Scope

This is the integrating agent's deliverable checklist. Own only `docs/ux/panorama-explorer-ux/screenshots/` and `docs/ux/panorama-explorer-ux/report.html`. Do not make dashboard implementation edits here.

## Required evidence

- Start the actual production Docker image from the topic worktree, with a unique Compose project and fresh named data volume.
- Use the authorized `.env` copied with permissions preserved from the primary checkout. Do not print, stage, or include it.
- Run a short real exploration (target ≤3 turns) so actual provider frames, notes, camera state, and route populate the UI. No mock servers, seeded events, fabricated data, or screenshot composites.
- Use Playwright MCP to inspect DOM/accessibility state, decoded frame size/source, console messages, failed network requests, map toggle state, mobile overflow, and timeline/live restoration.
- Capture desktop/map and narrow-mobile screenshots from the actual running application with the real Street View frame and visible attribution. Save them in `screenshots/` with descriptive names.
- Create a clean standalone `report.html` with embedded screenshots (`data:image/png;base64,...`) and a concise summary, evidence matrix (check / evidence / result), checks, and known limitations. It must open offline without external fonts, scripts, stylesheets, or image files.

## Safety and proof

- Docker Compose must use a fresh project/volume. Inspect resolved services/volumes before starting; do not reuse or delete other app volumes.
- The user authorized real API calls during development. Keep request count bounded; stop the run after enough real data exists for screenshots.
- Report actual measurements and any blocked assertion. A screenshot alone is not proof of SSE, image decode, toggle semantics, or console health.
- Do not claim final verification until required Go checks, repository CI checks, Docker runtime, Playwright assertions, and remote PR gates have actual results.
