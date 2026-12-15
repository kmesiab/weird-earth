---
name: Playwright
description: Automate a real browser with @playwright/cli to view and inspect the weird-earth dashboard. Auto-loaded for every session.
---

# Playwright

Use this skill to open a real Chromium browser against the running weird-earth dashboard (`http://localhost:8099/dashboard`) so you can observe the live view, agent thought timeline, map, and scene output exactly as a human would.

This skill is **auto-loaded** for every OpenCode session. No setup is required beyond starting the weird-earth server.

## Prerequisites

- Start the real Weird Earth service using Docker Compose on a fresh test volume. Use only application-generated data and events. If the real service cannot run with authorized credentials, mark the dependent browser checks blocked.
- `@playwright/cli` is installed globally: `npm install -g @playwright/cli`
- Chromium is installed (handled by `playwright-cli install --skills=agents`).

## Core commands

| Command | Purpose |
|---|---|
| `playwright-cli open http://localhost:8099/dashboard` | Open the dashboard in a real browser |
| `playwright-cli goto <url>` | Navigate to a URL |
| `playwright-cli snapshot` | Capture a page snapshot (YAML) — preferred over screenshots to conserve tokens |
| `playwright-cli screenshot` | Take a viewport screenshot (rarely needed) |
| `playwright-cli find "text"` | Search the current snapshot for text |
| `playwright-cli click e<N>` | Click the element with ref `e<N>` from the last snapshot |
| `playwright-cli press Escape` | Press a key (useful for "return to live") |
| `playwright-cli close` | Close the browser |

## Typical dashboard research flow

```bash
# 1. Start weird-earth (in another terminal)
docker compose up --build

# 2. Open the dashboard in a real browser
playwright-cli open http://localhost:8099/dashboard

# 3. Wait for SSE to go live, then snapshot
playwright-cli snapshot

# 4. Click a thought entry to re-sync the view (use the ref from the snapshot)
playwright-cli click e16

# 5. Return to live
playwright-cli press Escape

# 6. Close when done
playwright-cli close
```

## What to verify

- Status pill turns green ("live") after SSE connects.
- The live view frame populates with a base64 JPEG.
- The explorer's field-note panel streams public explanations and populates the journey timeline; private reasoning tokens are not exposed.
- Clicking a thought entry re-syncs the frame image and map pose to that moment.
- `Escape` returns to the live view.
- The map renders (or gracefully shows "Map unavailable" without breaking other panels).
- Copy buttons (pose, frame) work and show brief "✓" feedback.

## Notes

- If the map fails to load (no WebGL2), the rest of the dashboard still functions — that's by design.
- Snapshots are saved to `.playwright-cli/` (gitignored, may contain credentials).
- Use `playwright-cli close` when done to free the browser process.
