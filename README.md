# weird-earth

An LLM wanders Google Street View looking for strange, curious, or unusual things. It takes pictures, moves between panoramas, remembers what it has seen, and drops anchor (commits a frame + observation) when something is odd. A live dashboard at `http://localhost:8099/dashboard` shows what it sees and thinks.

<img alt="The weird-earth captain's console during a session: Live view, Agent thought, Map, Scene output, Notes feed, and Memory." src="docs/images/dashboard-full.png" width="960">

## Quickstart (Docker)

1. Enable three Google Cloud APIs: **Street View Static API**, **Map Tiles API**, and **Geocoding API**. Create one API key — that's `GOOGLE_MAPS_API_KEY`.
2. Get an OpenRouter key — that's `OPENROUTER_API_KEY`.
3. Copy the template and fill in both keys:

```bash
cp env.template .env
# edit .env with your two keys
docker compose up --build
```

4. Open http://localhost:8099/dashboard

The compose file mounts a named volume (`weird-earth-data`) at `/data`, so the SQLite memory, frames, journal, and captain's log survive `docker compose down`.

## Configuration

Set these in `.env`:

| Variable | Purpose |
|---|---|
| `GOOGLE_MAPS_API_KEY` | Google Maps Platform key (required) |
| `OPENROUTER_API_KEY` | OpenRouter key for vision, embeddings, and the LLM driver (required) |
| `WEIRD_TURNS` | Max moves per session (default 20) |
| `WEIRD_TURN_PAUSE` | Pause after each final agent thought so it's readable on the dashboard (e.g. `2s`). Empty = no pause. |

The session starts at a random location by default. Override with `-seed "<place>"` (e.g. `docker compose up --build` passes no seed; run the binary directly with `-seed`).

## Dashboard

Open http://localhost:8099/dashboard. The Agent thought panel streams the model's live reasoning and keeps a scrollable timeline of every finished thought (oldest at top, newest at bottom). Click any thought to re-sync the live view and map to the frame and pose the agent was seeing at that moment. Set `WEIRD_TURN_PAUSE` (e.g. `2s`) to pause after each thought so you can read it before the agent moves on.

<img alt="Live view panel showing the Street View photo, captioned with the pano id, heading, pitch, field of view, and photographer credit." src="docs/images/live-view-panel.png" width="720">

<img alt="Map panel showing the walked path, visit points, and anchor markers." src="docs/images/map-panel-closeup.png" width="576">

## What it does

- **Perceives** one structured Gemini pass per picture (description, named things, objects).
- **Remembers** scenes in SQLite + sqlite-vec (semantic + entity + spatial memory).
- **Drops anchor** on oddities, committing them to a local git captain's log under `/data/captains-log`.
- **Dashboard** (SSE, embedded assets): live view, agent thought, map, scene output, notes, memory stats.

## Notes

- No secrets are baked into the image; keys arrive only as environment variables. `.dockerignore` keeps `.env`, the DB, frames, journal, and captain's log out of the image.
- Google Maps Platform terms restrict caching Street View imagery and using Maps content for ML. This is a personal experiment; keep the copyright line each entry shows.
