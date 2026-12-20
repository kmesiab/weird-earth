# Agent work item: live console behavior

Read `../README.md`, `../product.md`, `../layout.md`, `../walking-map.md`, and `../narration-and-privacy.md` first.

## Scope

Own `internal/dashboard/static/app.js` only. Do not modify HTML/CSS, Go files, docs, or dependencies. Use the DOM contract from `../layout.md`; coordinate any mismatch with the integrating agent before changing IDs.

## Required result

- Wire `#btn-map-toggle` to show/hide `#map-window`, update `aria-expanded`, and call `map.resize()` after it becomes visible. Preserve updates to route state while the map is hidden.
- Keep the floating map bound to the live route/current marker; when browsing historic current-session captures, map position must follow the selected thought camera. Returning to Live restores the newest camera.
- Render only actual frames in `framesByTurn` into `#frame-strip`; each entry is a semantic button labelled by turn. A missing frame is not an enabled scrubber item. Show selected/live edge states, keyboard-operable controls, and horizontal scrolling.
- Reuse `showTurn()` and `returnToLive()`. Selecting a captured turn synchronizes frame, public field note, pose, and map; Return to Live and Escape restore the live state.
- Keep current-camera pose separate from displayed-frame metadata. A camera/visit update without a new frame must preserve the displayed image's pano/capture pose and clearly say the camera moved since capture.
- Match a field note to a captured frame by camera pose, not turn number (the driver publishes a note before the next tool, while frame/tool turns increment during execution). Journey entries with no matching captured frame remain readable but are not replay buttons.
- Do not leave raw tool-call syntax (for example `go_forward()`) at the end of public narration; strip only a trailing known tool-call expression and provide a neutral no-note status if nothing user-facing remains.
- Keep `thought`, `tool`, `visit`, `scene`, `novelty`, and `stats` grounded in their existing SSE handlers. Never synthesize demo telemetry or read private reasoning.
- Keep `Journey` search/selection and `Summary` search/cards intact. Public past notes with no corresponding frame may remain in Journey but must not be presented as replayable filmstrip items.
- Preserve jump segmentation (no line across `jump: true`) and the text route-step fallback if MapLibre fails.
- Avoid external dependencies and unsafe HTML construction; preserve escaping for user/provider strings.

## Suggested automated coverage

No JS test harness exists. Do not add a dependency just for these controls. The integration agent will run real Docker + Playwright checks for toggle state, overlay dimensions, frame-strip selection, Escape/Live restore, and console/network health.

## Delivery note

Report changed files and any contract assumptions. Do not claim browser/runtime verification; those belong to integration.
