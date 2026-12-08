# Panorama Explorer UX — agent work plan

This directory is the source of truth for the panorama-first dashboard redesign. Read `product.md`, `layout.md`, and `narration-and-privacy.md` before changing code. Read `walking-map.md` for the route behavior.

## Product intent

Make the current Street View panorama the unmistakable focal point. Show the explorer's public field-note narration as brief, sequential bubbles over the pano, and keep a compact map visible to explain where the explorer has walked.

## Work items

- `work-items/panorama-shell.md` — own `internal/dashboard/static/index.html` and `style.css` only.
- `work-items/walking-map.md` — own `internal/dashboard/static/app.js` map/path rendering only; keep the HTML contract in `layout.md`.
- `work-items/public-narration.md` — own Go event/driver/memory code and related Go tests only; never expose private model reasoning.

Each agent must follow its work-item file, avoid editing another work item's files, run relevant tests, and report exact files/checks. The integrating agent owns cross-workstream integration, full checks, browser verification, diff review, and PR creation.

## Shared rules

1. Preserve the existing Go, embedded-static-asset, vanilla JS, MapLibre, SSE, and accessibility patterns. Do not add dependencies.
2. Keep the panorama as the primary visual surface at desktop and mobile sizes. The walk map is supporting context, not a competing panel.
3. Display only concise public field notes (`thought` events) as narration. Never display, persist anew, or send provider chain-of-thought/reasoning to the browser. Do not label public narration “chain of thought.”
4. Distinguish actual `go_forward` visits from `search_address` jumps: a jump is a new location, not a walked route segment.
5. Keep the existing Live, Journey, and Summary workflows; selecting an earlier field note must still restore its pano and map position, and Escape must return to live.
6. No live exploration, paid API calls, persistent app data mutations, secrets, or changes outside assigned scope for implementation/tests.
7. Verify layout/accessibility at desktop and narrow mobile sizes. Do not claim browser verification without using the repository Playwright workflow and checking DOM, image, console, and failed requests.

## Acceptance checklist

- [ ] Pano is the primary canvas; its loaded frame remains visible and correctly credited.
- [ ] Public field note appears as an unobtrusive bubble over the pano as it streams; pause/reading behavior remains usable.
- [ ] A chat-native “Thinking” loader appears only while a public field note is being generated, then yields to the narration; it exposes no private reasoning text and respects reduced motion.
- [ ] Small map shows current position, numbered walked steps, route segments, and jump distinction.
- [ ] The map remains legible and usable on narrow screens without covering the pano/narration.
- [ ] No UI control or SSE response exposes private model reasoning; old stored reasoning is not read into new responses.
- [ ] Journey selection, Return to live, Escape, and current SSE behavior still work.
- [ ] Automated checks and browser verification pass, or any blockers are stated plainly.
