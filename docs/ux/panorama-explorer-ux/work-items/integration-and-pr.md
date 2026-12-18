# Agent work item: integration, verification, and PR

## Owner

Integrating agent (the main task coordinator).

## Scope

- Reconcile the panorama shell, JavaScript behavior, and landscape image changes without expanding into unrelated refactors.
- Own all cross-workstream edits, automated test additions that span tasks, README screenshot link, `docs/ux/panorama-explorer-ux/screenshots/`, `report.html`, and PR lifecycle.

## Required work

1. Review the tasks and all changes; verify they use only real SSE/application state.
2. Add/adjust only the minimal UI automated coverage needed beyond Playwright MCP checks.
3. Run Go build, vet, tests, gofmt/staticcheck/linter, and git diff checks.
4. Use the fresh-volume Docker procedure in `browser-evidence-report.md`. With the authorized keys, run the actual app for at most 3 turns, at a fixed seed, and stop once real frames have populated the interface.
5. Use Playwright MCP against the real app. Capture desktop, map closed/open, and mobile evidence; assert decoded image dimensions, live SSE, map visibility/ARIA/resize, frame-strip behavior, timeline/history restore, console errors, failed requests, and no mobile overflow.
6. Save raw screenshot PNGs in `screenshots/`. Create a standalone HTML report with embedded screenshots and an evidence table; no external resources.
7. Point the README's primary dashboard screenshot at the real new desktop screenshot (retain the old file unless explicitly obsolete).
8. Push topic branch and open a draft PR. Keep it draft until every required check passes on latest head and there are no unresolved findings/conflicts.

## Report exact statuses

For every acceptance item and CI gate record PASS / FAIL / BLOCKED with objective evidence. Do not claim a browser assertion from a screenshot alone; inspect DOM, network, and console via Playwright MCP.
