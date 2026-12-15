---
name: Dashboard Debug
description: Debug and verify weird-earth dashboard fixes in a real browser using the configured Playwright MCP.
---

# Dashboard Debug

Use this skill when a dashboard bug needs browser-level reproduction or regression verification. In this repo, `playwright-cli` is the terminal interface to Playwright MCP. Use it for browser actions; do not substitute hand-written DOM emulation or claim verification without browser evidence.

## Setup and safety

- Use the running dashboard at `http://localhost:8099/dashboard` unless the user provides another URL. Use Docker Compose for application runtime/build as instructed by repository workflow.
- Do not trigger real exploration or paid API calls, or alter persistent app data, without explicit authorization. If Docker, credentials, or authorization is missing, report the affected browser checks as blocked. Use only frames and events emitted by the real application; never serve the assets from a fixture server or inject SSE events.
- If Playwright MCP (`playwright-cli`) is unavailable, say so rather than claiming a browser test passed.
- Use DOM inspection and browser console/network information as primary evidence; take a screenshot only when useful.

## Verify live-view photo fixes

1. Open the dashboard and wait for its SSE status to become `live`.
2. Wait for a frame event, then verify `#frame` is visible, successfully decoded (`complete` and `naturalWidth > 0`), and its source is a JPEG data URL. Also confirm `#frame-empty` is hidden.
3. Check browser errors and failed requests. Distinguish expected map/CDN failures from errors that prevent the dashboard module or SSE from running.
4. If a real map dependency fails during the run, verify the map shows its unavailable state while SSE and the photo still work. If no such failure occurs, report that failure path as not exercised.
5. If the timeline has entries, select an older thought and return to live with Escape or the UI button; verify the frame and pose return to the newest entry.
6. Report each assertion as pass, fail, or blocked, with the observed browser evidence. Do not report a photo check as passed if no frame arrived during the session.
