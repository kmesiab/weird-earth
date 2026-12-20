# Layout and DOM contract — Explorer Console

## Desktop (1440×900 reference)

- Keep the compact sticky header and existing Live/Journey/Summary navigation.
- On Live, use a scene-first grid: a dominant 16:9-ish Street View stage plus a narrow (280–320 CSS px) information rail. At this viewport the real landscape frame should fill the stage without black side-bars or meaningful crop.
- Place the public “Field note” as a caption over the lower edge of the panorama, with its action, pause control, and note-to-capture label inside the caption. Keep it centered, readable against variable imagery, and distinct from the image source/copyright.
- The right rail contains compact current location/pose and verified scene/novelty facts. Put verbose details and memory in collapsed sections; do not repeat the field-note bubble there.
- Keep a small floating route-map window in the upper-left stage by default on desktop, with an explicit “Map” toggle in the scene controls. Target roughly 300×210 CSS px. It must stay inside the photo frame, preserve visible attribution/controls, and never overlap the bottom caption.
- Place a shallow, horizontally scrollable filmstrip below the image stage. It contains only captured frames from this session, each with a turn label; the selected turn has a clear state, and a live edge/Return to Live is always available. It must not invent thumbnails for old database-only notes.
- A compact “Thinking” typing status may appear with the last public note while a new public note is being generated. Three decorative dots only; never expose private reasoning. Respect reduced motion.

## Mobile/narrow viewport (390×844 and 200% zoom)

- Keep the pano first and full-width, maintaining the landscape source aspect ratio. The note/telemetry rail becomes content below the scene or a compact, collapsible section.
- Keep the map toggle operable and the overlay fully bounded within the scene. It may default closed on narrow screens; opening it must not create horizontal page overflow or cover the only map close/toggle control.
- Let the frame strip scroll horizontally with touch and keyboard. Keep Return to Live reachable when a historic current-session frame is selected.
- Preserve operable controls, readable text, visible focus, and no horizontal page overflow.

## Existing IDs / integration contract

Keep these IDs stable unless all existing JS callers are updated in the same workstream:

- Frame and stage: `#frame`, `#frame-empty`, `#frame-meta`, `#pose`, `#p-view`, `#v-live`.
- Public note: `#live-action`, `#narration-text`, `#narration-pause` (and `#narration-source` only if still useful; no private-reasoning option).
- Map: `#map`.
- Return to live and journey: `#btn-return-live`, `#thought-timeline`, `.thought-entry`, `#timeline-search`.
- Secondary content: `#scenes`, `#stats`, `#recalls`.

If a numbered step list is added, use the explicit `#walk-steps` element contract in `walking-map.md`; gracefully handle a missing/invalid map library.

## Semantics and accessibility

- Keep one top-level page heading and section headings in order. Give the pano an informative alt text and the map an accessible name.
- Public narration uses a polite live region and must not announce every token; batch/announce complete sentence-sized units.
- Map toggle is a real button with an accessible name, visible focus and accurate `aria-expanded`; MapLibre must be resized after the window is shown.
- Each frame-strip item is a semantic button with a turn/time label; keyboard focus and selection are apparent without relying on color.
- Map steps must be identifiable without color alone. Provide a textual step number and distinguish jumps with a label/icon and/or dashed connection.
- Buttons need accessible names and visible keyboard focus. Ensure all controls remain usable at 200% zoom.
