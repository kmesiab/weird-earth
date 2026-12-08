# Product and interaction spec

## Audience and job

The user is watching an autonomous explorer move through Google Street View and wants to understand both **what it is looking at** and **where it has gone**. The frame is the model's visual field; the UI should make this a watchable expedition, not a monitoring dashboard made of equal-sized cards.

## Information hierarchy

1. **Current panorama:** largest, highest-contrast surface, center of attention.
2. **Public narration:** a short, readable bubble visually attached to the current panorama. New sentences arrive in order; they describe visible details, uncertainty, and the next intended action in user-facing language.
3. **Walking map:** compact, persistent context for current location and the route already walked.
4. **Turn/status controls:** compact chrome; never compete with the frame.
5. **Scene details, transcript-free diagnostics, and memory:** secondary/collapsible material outside the main viewing area.

## Core interaction

- Live mode follows the latest frame, camera pose, narration, and map marker.
- While the next public field note is being composed, show a small chat-native “Thinking” typing bubble (three dots) over the pano, adjacent to the last public note. Hide it as soon as public narration starts streaming or the turn finishes. This is an activity indicator only, not a claim to expose hidden reasoning.
- A public field note bubble remains long enough to read; users can pause/resume narration. Reduce or remove entrance animation when `prefers-reduced-motion` is set.
- The map uses numbered steps for actual road/panorama visits. Selecting a Journey field note previews that turn's frame and position/route state; Return to live and Escape restore the latest state.
- A `search_address` relocation is a jump, not a walked edge. Communicate that visually and do not connect it to the previous route segment.
- Keep existing Live/Journey/Summary navigation and copy-pose/frame affordances unless a small viewport requires a compact arrangement.

## Visual direction

Adapt the useful grammar of God's Eye View: immersive map/photo canvas, restrained HUD metadata, dark surface, and selective cyan/blue accents. Do not copy its surveillance framing, dense layer controls, visual modes, or false telemetry. This explorer has one real image feed and a simple walking route.

Use the existing palette and system fonts. Favor legibility over glow, glass, or all-caps. Show only verified camera/map data; do not imply a live GPS track or real-world camera when displaying a Street View pano.

## Out of scope

- Replacing Street View, changing map providers, or adding a 3D globe.
- New model/tool capabilities, user accounts, data layers, route planning, or map search.
- Exposing raw/private reasoning tokens. The user's wish to watch the model explore is met through the deliberately public narration stream and visible actions.
- Restructuring Journey or Summary beyond preserving existing behavior.
