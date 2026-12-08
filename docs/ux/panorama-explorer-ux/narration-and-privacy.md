# Narration and privacy contract

## What the user sees

The bubble is **public field-note narration**: concise text intentionally written for a person following the expedition. It should communicate observations, uncertainty, and a planned next action. The driver prompt already asks for 2–4 plain-language sentences before exactly one tool call; the UI should present that content as it streams and retain the final sentence(s) for the current turn.

It is not a transcript of hidden model reasoning. Never call it “chain of thought,” “private thoughts,” or imply the bubble reveals every internal computation. Do not synthesize invented reasoning to fill a quiet interval.

## Private reasoning boundary

- Provider `delta.reasoning` is private chain-of-thought. It must not be enabled for display, published as an SSE event, written to new persistent records, logged token-by-token, or included in dashboard history/API payloads.
- Existing databases may contain a legacy `thoughts.reasoning` value. Leave the legacy column/data intact to avoid destructive migrations, but do not read or return it to the browser or user-facing history.
- Only `delta.content` intended as public assistant content may feed the narration bubble. Continue to emit an explicit final public note for the turn.
- Do not put reasoning into `thought`, `tool`, or other events as a workaround.

## UI behavior

- Remove the “Model thoughts” selection and any live reasoning transcript from Live.
- Label narration “Field note” or “Explorer narration.” The user can pause/resume it; `Hidden` is optional if it can be retained simply.
- A “Thinking” typing bubble may communicate that a public note is being composed. It must contain no private reasoning text and should disappear when public narration begins.
- Journey remains a history of public notes, moves, tools, and anchors, not private internal analysis.
- If no public note arrives, show a neutral status such as “Observing…” / “Waiting for a field note…” rather than exposing provider internals.

## Verification

Use a mocked model stream containing a recognizable private sentinel (for example `SECRET_PRIVATE_REASONING`) and a separate public field note. Assert the public note reaches the UI/event and the sentinel appears nowhere in SSE history, persistence results, or rendered DOM. Never use a live model to test this.
