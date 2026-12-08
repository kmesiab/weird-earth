# Agent work item: panorama-first shell

Read `../README.md`, `../product.md`, `../layout.md`, and `../narration-and-privacy.md` first.

## Scope

Implement the stage and responsive layout in `internal/dashboard/static/index.html` and `internal/dashboard/static/style.css` only. Do not edit `app.js`, Go code, tests, dependencies, or other docs.

## Required result

- Promote the pano to the primary full-width canvas.
- Place the public field-note surface over/next to the pano as described in the layout spec; retain `#live-action`, `#narration-text`, and `#narration-pause`.
- Add a hidden-by-default `#narration-thinking` chat-style typing indicator with visible “Thinking” label and decorative dots (`aria-hidden`); the JS work item controls its visibility. Respect reduced motion.
- Provide a small map inset and the `#walk-steps` list target for the map work item.
- Remove any UI choice/text that invites raw model-reasoning display. Do not include a model transcript panel.
- Keep the Live/Journey/Summary tabs and IDs in the layout contract stable.
- Make the layout adapt to mobile with the pano first and map below it; no horizontal overflow.

## Checks

- Validate HTML structure and CSS behavior at desktop and narrow mobile if browser tooling is available.
- Report only checks actually run. Do not run Docker or use credentials/live exploration.
