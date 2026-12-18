# Agent work item: cinematic panorama shell

Read `../README.md`, `../product.md`, `../layout.md`, and `../narration-and-privacy.md` first.

## Scope

Implement the stage and responsive layout in `internal/dashboard/static/index.html` and `internal/dashboard/static/style.css` only. Do not edit `app.js`, Go code, tests, dependencies, or other docs. Coordinate DOM IDs/data attributes directly from `layout.md` and this shared contract.

## Required result

- Use a cinematic desktop composition: dominant 16:9 scene at left, narrow live-status/narration rail at right, shallow actual-frame strip on the bottom edge.
- Keep the current Street View frame at its delivered aspect ratio with `object-fit: contain` only if necessary; do not crop away field content. Frame should fill the stage naturally.
- Place public narration in the right-side field-note card; retain `#live-action`, `#narration-text`, and `#narration-pause`.
- Provide an in-scene floating map window, compact map toggle button (`#btn-map-toggle`), map window (`#map-window`), and its existing map/steps targets (`#map`, `#walk-steps`). Map should be open on desktop initially, with a `<button>` toggle and `aria-expanded`; the behavior agent wires it.
- Provide a filmstrip `<div id="frame-strip">` target with controls created by JS. Do not include hardcoded/example frame items.
- Keep `#narration-thinking` hidden initially, with a visible “Thinking” label and decorative dots (`aria-hidden`). JS controls its visibility. Respect reduced motion.
- Remove any UI choice/text that invites raw model-reasoning display. Do not include a model transcript panel.
- Keep Live/Journey/Summary tabs and existing IDs in the layout contract stable.
- Mobile: frame first, note/telemetry below it or a non-obscuring compact overlay; map can start closed and when opened must remain within frame bounds. No horizontal document overflow at 390px or 200% zoom.
- Add visible focus rings, appropriate labels, and preserve MapLibre attribution/control visibility.

## Checks

- Run no Docker or browser work; integration agent owns real-app/browser validation.
- Report exact files and confirm the documented DOM contract is present.
