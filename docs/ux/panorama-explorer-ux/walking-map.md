# Floating walking-map behavior

## Purpose

Keep a small, floating, toggleable map that answers “where has the explorer walked?” It is a supporting route sketch, not a navigation or GPS product.

## Data semantics

- Consume the existing `visit` SSE events and camera coordinates; do not add a new map provider or API.
- A non-jump `visit` is one walked panorama step. Assign a visible, chronological 1-based step number, show the current step distinctly, and connect only consecutive walked steps within one route segment.
- A `jump: true` visit (currently `search_address`) starts a new segment. It gets a “Jump”/relocation affordance and marker, but no path line from the prior location. The next walked visit starts the new route segment.
- If coordinates are missing/invalid, omit that marker/segment rather than failing the stream.
- Preserve prior-session visit display as subdued history if available; don't let it distort the active session's numbered steps.

## DOM contract

- `#map-window` is the floating overlay shell; `#map` remains the MapLibre container inside it.
- `#btn-map-toggle` opens/closes the overlay and exposes `aria-expanded`/`aria-controls` accurately.
- `#walk-steps` is a small textual legend/list for the active session's most recent walked steps (or an equivalent `<ol>`). Entries include step number, concise position or pano identifier when available, and a clear Jump marker for relocations.
- Keep the list short (for example, latest 5–8 items) to fit the inset; the full Journey remains the historical record.
- `#map` and step list must remain useful if MapLibre/WebGL fails. Show the existing unavailable state and retain textual step information. If the map is closed, do not leave a modal/backdrop blocking the scene.

## Interaction and rendering

- On each visit, update route/position even when the overlay is hidden. On opening, resize MapLibre after display and render the latest route/position. Do not add unbounded DOM markers; use the existing GeoJSON sources/layers.
- In live mode, pan to current position without repeatedly zooming. When a Journey item is selected, center on the selected turn's coordinate; Escape/Return to live returns to the latest.
- Map remains compact but has usable zoom controls and attribution. Position the desktop overlay in a lower scene corner away from the centered subject and field note. At narrow widths it may default closed; when open it stays inside the viewport/photo bounds, fits touch targets, and has no horizontal overflow.

## Tests

Cover walked step numbering, jump segmentation (no connecting line across jumps), invalid-coordinate tolerance, map unavailable fallback, historical route treatment, and live/history camera synchronization where existing test seams allow.
