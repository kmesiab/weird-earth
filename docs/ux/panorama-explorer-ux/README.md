# Panorama Explorer Console — agent work plan

This is the task source of truth for the cinematic Street View console. Read `product.md`, `layout.md`, `narration-and-privacy.md`, and `walking-map.md` before implementation. Each work item below has a bounded file set; do not edit another agent's files.

## Product direction

Adapt God's Eye View's immersive, instrument-panel feel to Weird Earth's actual product: a real Street View scene is the explorer's visual field. The panorama is the hero with public narration overlaid as a caption. A telemetry rail explains the current camera/action. The route map is a floating window with an explicit, accessible toggle. A real-frame filmstrip lets viewers preview captured moments and return to live.

## Work items and ownership

- `work-items/panorama-shell.md` — shell agent owns `internal/dashboard/static/index.html` and `style.css` only.
- `work-items/live-console-behavior.md` — interaction agent owns `internal/dashboard/static/app.js` only, including floating-map state, frame strip, and live/history synchronization.
- `work-items/landscape-frame.md` — imagery agent owns `internal/streetview/streetview.go` and directly related request tests only; change Static API frame dimensions to widescreen while preserving dimensions as a configurable client field.
- `work-items/browser-evidence-report.md` — integration agent owns `docs/ux/panorama-explorer-ux/screenshots/` and the standalone `report.html` only. It records final evidence; it must not substitute demo or fixture output.
- `product.md`, `layout.md`, and this checklist are owned by the integrating agent.

The integrating agent provisions a fresh Docker Compose project/volume, runs a short real exploration with the user's authorized API credentials, checks the rendered browser DOM, images, console and network, captures desktop/mobile screenshots, runs all required checks, reviews the full diff, and opens the final PR as a draft. Do not introduce a fixture route, demo mode, fake provider, scripted SSE event, or sample content to make the screen look populated. `work-items/public-narration.md` remains the privacy contract/source of truth, but its Go work is not assigned: the existing backend already emits public narration only.

## Shared rules

1. Preserve Go, embedded assets, vanilla JS, MapLibre, and existing SSE/event sources; no new frontend dependency.
2. Keep Street View primary. The map is a movable-looking (static-position) floating overlay with a toggle; no new globe, sensor layers, or map provider.
3. Render only public `thought` field notes. Never expose or request private model reasoning.
4. A route line connects walked visits only. `search_address` jumps remain visibly distinct and unconnected.
5. Existing Live, Journey, and Summary tabs remain functional. The frame strip contains only turns with real captured frames; it must not imply an unavailable past image can be replayed.
6. Use the real provider-backed Docker application for final browser evidence. The user authorized actual API use during development; keep the real run short (target no more than 3 turns), use a unique Compose project and fresh named volume, and never print, stage, or include `.env`.
7. Browser evidence must come from the real app and Playwright MCP. Inspect DOM/accessibility, decoded image, console, and network failures—not screenshots alone.
8. Final report is one self-contained HTML file, with screenshots embedded as data URLs, and a concise verification/limitations table.

## Acceptance checklist

- [ ] At 1440×900, a real Street View frame is the unmistakable hero, with no large letterbox gutters; the note/telemetry rail stays subordinate.
- [ ] A real MapLibre route map floats above the scene on desktop, can be opened/closed by mouse and keyboard, exposes correct `aria-expanded`, and resizes correctly after opening.
- [ ] At 390×844 and 200% zoom, the frame remains first and usable, the map can be toggled without horizontal overflow, and controls have visible focus.
- [ ] Field note, action, turn, pose, and novelty use actual SSE data; no fabricated telemetry or placeholder examples appear after the real run starts.
- [ ] The bottom filmstrip shows only frames received in the current session. Selecting an older available frame synchronizes image, note, pose, and map; Return to Live and Escape restore the latest frame.
- [ ] Route steps and jump markers match actual visit events; the route does not bridge address jumps; the text step list remains when map tiles fail.
- [ ] Existing Journey search/selection, Summary search/cards, narration pause, and scene details still work.
- [ ] No private reasoning content appears in rendered text, accessible names, or the report.
- [ ] `go build ./...`, `go vet ./...`, `go test ./...`, CI lint/format/staticcheck, and fresh-volume Docker + Playwright checks pass.
- [ ] PR includes the self-contained report and screenshot evidence; final PR gates pass.
