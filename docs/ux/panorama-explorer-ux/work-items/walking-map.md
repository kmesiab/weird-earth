# Agent work item: numbered walking map

Read `../README.md`, `../product.md`, `../layout.md`, and `../walking-map.md` first.

## Scope

Implement route/step rendering in `internal/dashboard/static/app.js` only. Do not edit HTML/CSS, Go code, tests outside this file, dependencies, or other docs. The shell work item provides `#map` and `#walk-steps`.

## Required result

- Add compact numbered markers for active-session non-jump `visit` events and a small textual recent-step list.
- Break route lines at `jump: true`; visibly label jumps, never draw a walked edge across them.
- Keep existing map provider, path, anchor, and current position behavior. Handle unavailable map / bad coordinates gracefully.
- Keep Journey selection and Escape/Return-to-live map sync intact.
- Do not render or request `reasoning` data. The narration UI should consume public `thought` content only.
- The shell removes the reasoning-source selector. Make narration render directly from the public `thought` stream (no required `#narration-source` control); remove reasoning-event handlers/state and avoid null-element errors.
- Preserve every complete public narration sentence in order; do not overwrite queued sentences when model deltas arrive faster than the bubble dwell time. Keep the current pause/resume affordance useful.
- Show `#narration-thinking` on `thought` start while live, then hide on the first public delta/final. Track its state so live/history navigation does not reveal it in historical mode; returning to live restores the current state.

## Checks

- Use any existing JS test harness if present; otherwise add no new dependency and provide a brief manual checklist for the integrator.
- Do not run Docker or use credentials/live exploration.
