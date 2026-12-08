# Layout and DOM contract

## Desktop

- Keep the existing sticky header and Live/Journey/Summary navigation compact.
- On Live, let the pano stage occupy the available viewport width and most of its height. Avoid the current two equal-weight card columns.
- Place the public narration bubble inside the photo area near the lower edge on a dark translucent surface with a clear “Field note” label. Center it and constrain its width so it stays within the visible image; allow text to wrap and scroll only when necessary.
- Add a compact chat-style “Thinking” typing bubble near the field note. Show it only during model response generation before public text arrives; three animated dots are enough. Retain the previous note while the loader is visible, then hide the loader when the next public sentence begins. Respect reduced-motion preferences.
- Place the compact walking map in a narrow side rail beside the pano (approximately 260–300 CSS px wide, with a 160–220 px map). Keep attribution visible and never cover the photographed area or narration bubble.
- Move scene details and memory into a compact, secondary strip below the stage or collapsed details. Do not render raw provider transcript/reasoning.

## Mobile/narrow viewport

- Keep the pano first and full-width. Put narration immediately below or as a safe bottom overlay; do not cover the image center.
- Place the map as a compact, clearly labeled block below the pano/narration rather than an overlay that obscures the view.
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
- Map steps must be identifiable without color alone. Provide a textual step number and distinguish jumps with a label/icon and/or dashed connection.
- Buttons need accessible names and visible keyboard focus. Ensure all controls remain usable at 200% zoom.
