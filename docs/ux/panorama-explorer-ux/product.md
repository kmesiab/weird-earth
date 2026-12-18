# Product and interaction spec — Explorer Console

## Audience and job

The user is watching an autonomous explorer move through Google Street View and wants to understand both **what it is looking at** and **where it has gone**. The frame is the model's visual field; the UI should make this a watchable expedition, not a monitoring dashboard made of equal-sized cards.

## Information hierarchy

1. **Current panorama:** largest, highest-contrast surface, center of attention.
2. **Public narration:** a short, readable caption bubble over the lower edge of the current panorama. New sentences arrive in order; they describe visible details, uncertainty, and the next intended action in user-facing language.
3. **Current action and place:** compact telemetry rail for action, turn, location, and factual scene/memory status.
4. **Walking map:** a floating, independently toggleable route window; contextual, never a competing page column.
5. **Captured-moment filmstrip:** a shallow timeline of real frames from this session, with a clear live edge.
6. **Scene details, transcript-free diagnostics, and memory:** secondary/collapsible material outside the main viewing area.

## Core interaction

- Live mode follows the latest frame, camera pose, narration, and map marker.
- Frame metadata describes the exact image currently displayed; live camera position is separate state. If the explorer moves without capturing again, keep the old image and its capture pose intact and visibly flag that the camera has moved since capture.
- Associate each field note with its camera pose, not the next tool's incremented turn. Journey previews only when a real captured frame exists at that note's camera; otherwise keep the note readable but not replayable.
- The map toggle opens/closes the floating route map. It must continue to track live visits while hidden; reopening resizes and reveals the current route/position.
- Selecting a filmstrip item previews a frame that was actually captured in the current session. Do not create thumbnails, fill missing turns, or pretend old DB-only notes have an image.
- Return to live and Escape restore the latest frame, field note, camera pose, and map position.
- While the next public field note is being composed, show a small chat-native “Thinking” typing bubble (three dots) over the pano, adjacent to the last public note. Hide it as soon as public narration starts streaming or the turn finishes. This is an activity indicator only, not a claim to expose hidden reasoning.
- A public field note bubble remains long enough to read; users can pause/resume narration. Reduce or remove entrance animation when `prefers-reduced-motion` is set.
- Keep the public field note directly over its associated captured image like a caption. Place the floating route map in the opposing upper corner so it does not overlap the caption.
- The map uses numbered steps for actual road/panorama visits. Selecting a Journey field note previews that turn's frame and position/route state; Return to live and Escape restore the latest state.
- A `search_address` relocation is a jump, not a walked edge. Communicate that visually and do not connect it to the previous route segment.
- Keep existing Live/Journey/Summary navigation and copy-pose/frame affordances unless a small viewport requires a compact arrangement.

## Visual direction

Adapt the useful grammar of God's Eye View: immersive map/photo canvas, restrained HUD metadata, dark surface, and selective cyan/blue accents. Do not copy its surveillance framing, dense layer controls, visual modes, or false telemetry. This explorer has one real image feed and a simple walking route.

Use a dark, cinematic visual hierarchy, concise instrument-style labels, existing system fonts, and restrained cyan/blue accents. Favor legibility over glow or glass. Show only verified camera/map data; explicitly identify this as Google Street View imagery, not a live GPS camera feed.

The Street View request should be delivered at its native cinematic aspect ratio (target 640×360; Google Static API permits dimensions up to 640×640) rather than stretching/cropping square imagery in CSS. Keep the generated frame's copyright visible.

## Out of scope

- Replacing Street View, changing map providers, or adding a 3D globe.
- New model/tool capabilities, user accounts, data layers, route planning, or map search.
- Exposing raw/private reasoning tokens. The user's wish to watch the model explore is met through the deliberately public narration stream and visible actions.
- Restructuring Journey or Summary beyond preserving existing behavior.
- New camera/control simulation, fake sample data, feed layers, or UI-only fake timeline states.
