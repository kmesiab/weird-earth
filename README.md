# weird-earth

An LLM wanders Google Street View with no destination, looking for **strange, curious, or unusual things**.

It perceives only through pictures it takes, moves with a handful of simple verbs, remembers where it has been and what it has seen, and when something is genuinely odd it **drops anchor**: the frame and a written observation are saved as a captain's-log entry in SQLite. A live dashboard shows its current frame, public field notes, actions, and walking route.

![Live dashboard with a Street View panorama, public field note, and compact numbered walking map](docs/images/dashboard-live-panorama.png)

This is the Street View port of the "human harness" robot-body experiment: same idea (a mind with a tiny action vocabulary and no direct world access), but the body is a Street View camera and the backend executes the verbs.

## The loop

```
             ┌──────────── system prompt: standing curiosity directive + memory digest ───────────┐
 model ──► one tool call ──► Harness.Step(verb, args) ──► Tool.Execute(ctx, *Camera, args) ──► Observation
   ▲                                                                                            │
   └──────────── text (+ the JPEG for take_picture) back as the tool result ◄───────────────────┘
```

After each picture the model decides: drop anchor, take a note, or drive on. There is no rubric and no goal state.

## Verbs → APIs

| verb | effect | API |
|---|---|---|
| `turn_left` / `turn_right` | heading ∓ `TurnStep` (default **90°**, mod 360) | none |
| `pan_up` / `pan_down` | pitch ± `PitchStep` (default **30°**, clamp −90..90) | none |
| `zoom_in` / `zoom_out` | fov ∓ `FOVStep` (default **20°**, clamp 20..120; smaller = zoomed in) | none |
| `go_forward` | take the road link with the smallest angular difference to the heading (≤ 67.5°); set pano, refresh lat/lng, keep heading/pitch/fov | Map Tiles API `POST /v1/createSession {"mapType":"streetview"}` → `GET /v1/streetview/metadata?session&key&panoId` (`links[]`). Fallback if Tiles is unavailable: probe Static metadata 12/25/45 m ahead |
| `take_picture` | capture → disk → one Gemini pass → embed → memory | `GET maps.googleapis.com/maps/api/streetview?size=640x640&pano&heading&pitch&fov&key` |
| `search_address {query}` | geocode, then snap to nearest pano | Geocoding API (fallback Nominatim) → Static metadata `?location=lat,lng&radius=50` (the metadata endpoint *is* the pano resolver) |
| `drop_anchor {title, observation}` | picture (reuses the active one) → dedup check → save captain's-log entry + image | SQLite |
| `take_notes {note}` | scratchpad: append to `journal.md`, bind to scene memory, buffer for the next log entry | none |
| `recall {query}` | memory search, no camera change | sqlite-vec kNN + entity match + proximity |

Each verb is a `loop.Tool` (`Name / Description / Schema / Execute(ctx, *Camera, args)`); the OpenAI-style tool schema is generated from them. Clients sit behind interfaces (`StreetView`, `Geocoder`, `Vision`, `Embedder`, `Context`, `Memory`) so any of them can be swapped.

## Perception: one structured Gemini pass per scene

`internal/vision` sends the frame once to a Gemini Flash model on OpenRouter with `response_format: json_object` and gets:

```json
{ "description": "…", "proper_nouns": [{"entity": "MODI", "type": "business"}], "objects": ["billboard", "street lamp"] }
```

No bounding boxes, no separate detector or NER call.

## Memory

All in `memory.db` (SQLite + [sqlite-vec](https://github.com/asg017/sqlite-vec), loaded through the cgo bindings on `mattn/go-sqlite3`).

* **Long-term / semantic**: each scene is embedded (`openai/text-embedding-3-small`, 1536-d, via OpenRouter) over the visual text `NOTE ⧺ VISUAL description ⧺ NAMES ⧺ OBJECTS`. Latitude, longitude, weather (Open-Meteo), and region (Nominatim reverse) are stored on the scene and returned with retrieval, but they are not part of the embedding. On every new scene, a kNN query compares that visual embedding against memory: cosine similarity ≥ 0.80 is **FAMILIAR**; a lower score is **NOVEL** and prompts the model to inspect what is distinctive. An exact panorama revisit is reported separately. Failed similarity lookup is **UNKNOWN**, never assumed novel.
* **Entities**: proper nouns go into `entities(scene_id, entity, entity_norm, type)`. A repeated name is reported as **RECURRING NAME** context and does not determine novelty or salience. `recall` matches names exactly, by substring, and fuzzily (Levenshtein ≥ 0.75).
* **Spatial**: every pano visit goes into `visits`. Road lines name each link `unexplored` or `visited` with a visit count. A `LOOP` line is added when the recent window stays inside a small set of panoramas; it recommends an unexplored link, `recall`, or `search_address`, and the model still chooses. `recall "near here"` does a bounding-box prefilter in SQL plus an exact haversine check.
* **Place vs picture**: `internal/novelty` is the only similarity gate. Visual cosine ≥ 0.80 is **FAMILIAR**. The same panorama, or another scene within 12 m, is reported separately as **PANORAMA REVISIT** or **PLACE REVISIT**. `drop_anchor` uses the same gate at cosine ≥ 0.92, and only against anchored scenes.
* **Anchors**: complete captain's-log records in `anchors`, including the observation, field notes, image bytes, and a link to the scene's stored context. `drop_anchor` refuses a duplicate: the same pano, or cosine ≥ 0.92 to an anchored scene.
* **Short-term**: a rolling window of raw observations in process. The LLM driver keeps the last 2 frames as images; `working` rows let the next session's digest say how the last one ended.
* **Notes**: a note binds to the *active scene* (the last picture, if the camera hasn't moved) and that scene is re-embedded right away. With no active scene, it binds to the next scene captured. Notes also ride into the next database-backed log entry.

Tables: `sessions, visits, scenes(… objects JSON, note …), scene_vec (vec0 float[1536], cosine), entities, anchors(… notes JSON, copyright, image BLOB …), working, thoughts, meta`.

Schema changes are versioned with [goose](https://github.com/pressly/goose) and embedded in the binary (`internal/memory/migrations`, `embed.FS`). `0001` creates the baseline tables, `0002` adds anchor columns when an older database lacks them, `0003` backfills legacy anchor images and notes, `0004` creates the `vec0` table at the configured embedding dimension, and `0005` adds the per-scene `embed_format` marker and the `scene_vec_retired` table. Goose is the path that runs: this sqlite-vec build accepts `CREATE VIRTUAL TABLE` inside goose's transaction. `PRAGMA user_version` is set to the latest version after a successful open. Databases created before goose have `user_version` 0; the idempotent migrations adopt them without dropping rows. If goose returns an error, the same steps replay from `user_version` (`ApplyFallback`). The embedding model and dimension are still pinned in `meta` before the store is used.

Repositories are split by aggregate (`store.go`, `scene.go`, `visit.go`, `entity.go`, `anchor.go`, `working.go`, `history.go`). Tools in `internal/loop` take narrow interfaces and are constructed in `Harness.Init`. `internal/explore` computes road facts; `internal/policy` holds behavior policies (`LoopDetectingPolicy` adds the `LOOP` line) and the `Engine` the harness calls to evaluate them.

## Captain's log

The captain's log is stored only in SQLite. Each `anchors` row stores its title, observation, field notes, image BLOB, copyright, and timestamp; its linked scene supplies location, camera pose, description, entities, objects, weather, and region. Opening the database runs the goose migrations, which add missing anchor columns and copy legacy frame or log images and field notes into SQLite when the old files are still available. Old log files are left untouched; new entries are never written to Git.

## Dashboard

`http://localhost:8099/dashboard` (`-http` to change). Go SSE (`/events`) from an in-process event bus, assets embedded with `embed.FS`. Tabs: Live (current frame, public field note, map, latest scene, memory) · Journey (searchable field notes, actions, visits, notes, and anchors) · Summary (searchable captain's-log entries).

Screenshots from the updated live console (captured from the real Docker run):

![Explorer Console with a cinematic Street View hero and floating route map](docs/ux/panorama-explorer-ux/screenshots/desktop-live-map-open.png)

![Explorer Console with the floating map closed](docs/ux/panorama-explorer-ux/screenshots/desktop-live-map-closed.png)

![Explorer Console on a mobile viewport with the floating map open](docs/ux/panorama-explorer-ux/screenshots/mobile-live-map-open.png)

See the [standalone Explorer Console UX and verification report](docs/ux/panorama-explorer-ux/report.html), with desktop/mobile screenshots and measured browser/check results.

The **Live** tab streams the current public field note and frame. **Journey** is a searchable timeline of field notes, moves, notes, tool calls, and log entries; selecting a field note with a matching captured frame returns to that frame and map location. Notes without a captured frame remain readable but are not presented as replayable. **Summary** lets you search captain's-log observations and expand their scene descriptions. Set `WEIRD_TURN_PAUSE` (e.g. `2s`) to pause after each field note so you can read it before the agent moves on.

Live view presents the current Street View frame as the hero, with the public field note overlaid as a caption and current camera/capture details in a side rail. The MapLibre route floats over the image and can be toggled open/closed. The captured-frame strip links only to real images from the active session. Frame metadata stays tied to the displayed capture; if the camera moves without a new image, the UI labels that distinction. Expand **Scene details** for the pano id, capture pose, and photo credit.

The map is [MapLibre GL JS](https://maplibre.org/), loaded pinned from the unpkg CDN (`maplibre-gl@6.21.0`, the ES module and the CSS, no key). It renders [OpenFreeMap](https://openfreemap.org/)'s hosted Liberty vector style at `https://tiles.openfreemap.org/styles/liberty`. The stack is fully keyless: no registration and no tile-provider key. The walking map shows numbered visited steps, walked route segments, jump markers, current position, and anchor markers. If the map cannot load, it shows an unavailable state while the rest of the dashboard remains live on the same SSE stream.

## Quickstart (Docker)

1. In the Google Cloud Console API Library, enable exactly three APIs: **Street View Static API**, **Map Tiles API**, and **Geocoding API**. No other Google API is needed. There is no separate "Street View Metadata API" — panorama metadata comes from the Street View Static API and the Map Tiles API.
2. Under **Credentials > Create Credentials > API key**, create one API key. That single value is `GOOGLE_MAPS_API_KEY`.
3. Add your OpenRouter key as `OPENROUTER_API_KEY`.
4. Copy the template and fill in both keys:

```bash
cp env.template .env
# edit .env with your two keys
docker compose up --build
```

5. Open http://localhost:8099/dashboard

The compose file mounts a named volume (`weird-earth-data`) at `/data`, so the SQLite memory (including captain's-log entries and images), frames, and journal survive `docker compose down`.

## Configuration

Set these in `.env`:

| Variable | Purpose |
|---|---|
| `GOOGLE_MAPS_API_KEY` | Google Maps Platform key (required for live Street View) |
| `OPENROUTER_API_KEY` | OpenRouter key for vision, embeddings, and the LLM driver (required) |
| `WEIRD_TURNS` | Max moves per session before the session ends (default 20) |
| `WEIRD_TURN_PAUSE` | Pause after each final public field note so it's readable on the dashboard (e.g. `2s`). Empty = no pause. |
| `WEIRD_MODEL_TIER` | Model tier: `free`, `cheap`, `mid`, or `top` (see Model tiers). Empty = built-in defaults. A shell value at `docker compose up` time overrides `.env`. |

The session starts at a random location by default. Override with `-seed "<place>"` (e.g. `docker compose up --build` passes no seed; run the binary directly with `-seed`).

Flags: `-turn-step -pitch-step -fov-step -vision-model -vision-max-tokens -embed-model -driver-model -model-tier -db -data -seed -hold`.

`-hold` keeps the dashboard listening after the exploration loop returns. On a loop error the process logs `session ended with error`, leaves the dashboard up for the whole hold window so the failed run can be inspected, then exits with that error. A clean session logs the anchor count and memory stats, holds the same way, and exits 0. The default is `-hold 0`: the process returns immediately and the dashboard comes down with it. An interrupt during the hold ends the wait early. Docker passes `-hold 8760h`.

Transient Street View image or vision failures (timeouts, connection resets, HTTP 408, 429, and 5xx) are retried up to two times with backoff, honoring `Retry-After` up to 10 seconds. If they keep failing, or if a permanent error such as 401/402 occurs, exploration stops and reports the cause instead of asking the model to retry indefinitely. The dashboard's last tool call shows the failure while `-hold` keeps the session available for inspection.

`OPENROUTER_API_KEY` is required: vision, embeddings and the driver model all use it, and the process exits at startup without it.

## Tests

`go test -race ./...` makes no network calls. Only the external endpoints are mocked: `internal/apimock` starts httptest servers for Google (Street View Static image and metadata, Map Tiles session and metadata, Geocoding), OpenRouter (vision chat and embeddings), and Open-Meteo / Nominatim. Tests point the production clients at them through their base-URL fields, so the agent loop, tools, and walker run unmodified. Each test lays out its own panoramas.

## Docker

Multi-stage build. `golang:1.27` compiles the cgo binary (`mattn/go-sqlite3` + sqlite-vec). The runtime image is `gcr.io/distroless/base-debian12:nonroot`, so the process runs as non-root and listens on port 8099. Dashboard assets stay embedded in the binary.

No secrets are baked into the image. `.dockerignore` keeps `.env`, key files, database files, `journal.md`, and `frames` out of the build context. Keys arrive only as environment variables at runtime.

`docker-compose.yml` builds the image, loads a gitignored `.env` (`env_file: .env`; the template is `.env.example`/`env.template`), publishes `8099:8099`, and sets `restart: unless-stopped`. The named volume `weird-earth-data` is mounted at `/data`. The process starts with `-db /data/memory.db -data /data -hold 8760h`. The volume holds the SQLite store (`memory.db` plus the `-wal` and `-shm` sidecars), including all captain's-log text and images, plus `journal.md` and captured frames. It survives `docker compose down` and is mounted again on the next `up`.

```bash
cp env.template .env    # fill in GOOGLE_MAPS_API_KEY and OPENROUTER_API_KEY
docker compose up --build
```

The dashboard is then at http://localhost:8099/dashboard. `-hold 8760h` applies on a clean session and on a loop error: the dashboard stays up for the hold, and the process still exits with the real error code when the hold ends.

## Deploy

A small always-on host is an AWS Lightsail 2 GB bundle (`small_3_0`: 2 vCPU / 2 GB, about $12/month), Ubuntu, in `us-west-2`. Clone `main` on the instance, copy `.env.example` to `.env`, and run `docker compose up -d`. Open the instance firewall for TCP 8099. The dashboard is then at `http://<public-ip>:8099/dashboard`, with no tunnel.

## Model tiers

Pick a tier at Docker startup — the shell value wins over `.env`:

```bash
WEIRD_MODEL_TIER=cheap docker compose up --build   # or set it in .env
```

Equivalently `-model-tier cheap` (or `WEIRD_MODEL_TIER`) on the binary. A tier only sets the `-driver-model` / `-vision-model` defaults; an explicit flag still wins, and with no tier the built-in defaults below are unchanged. Unknown tiers fail at startup. Embeddings never change tier: `-embed-model` stays `openai/text-embedding-3-small` (1536-d is pinned in the existing database, so swapping it would orphan stored vectors).

Selection, checked against OpenRouter's live model list (`GET openrouter.ai/api/v1/models`) on 2026-12-18. Every pick accepts image input, returns text, supports tool calling (driver) and `response_format` JSON (vision), and allows `reasoning:{enabled:false}` — both calls disable reasoning, and OpenRouter returns 400 for mandatory-reasoning models (e.g. Claude Fable 5.2, Gemini 4 Neon), so those flagships are excluded despite higher general benchmarks. Prices are $ per 1M input/output tokens; "intel" is OpenRouter's Artificial Analysis intelligence index where published.

| Tier | Driver (tools + narration) | Vision (scene JSON) | Price (in/out) | Why |
|---|---|---|---|---|
| `free` | `nvidia/nemotron-3.5-super-vl:free` | same | $0 / $0 | Highest-rated free model meeting all constraints (intel 14; the only other free qualifiers, Gemma 4 free, score 4). 1M context, built for long-running visual agents. Mind the free cap: 20 req/min, 50/day (1,000/day after $10 lifetime credits) — a 20-turn session uses ~40 free calls. |
| `cheap` | `deepseek/deepseek-v4.1-flash-1214` | `qwen/qwen3.8-flash` | $0.034/$0.55 · $0.15/$0.47 | DeepSeek Flash: intel 41 at flash prices, strong tool calling. Qwen3.8 Flash succeeds the previous default `qwen3.7-flash` for vision: visual understanding and multilingual sign-reading at $0.15/$0.47. |
| `mid` | `openai/gpt-6.1-terra` | `qwen/qwen4-max` | $1.00/$5.00 · $1.425/$4.27 | Terra: intel 51 — the highest of any reasoning-optional model — and strong at screenshot/image understanding. Qwen4 Max is Qwen's flagship vision-language model (1M context) for the detailed scene pass. |
| `top` | `anthropic/claude-opus-5` | same | $5.00/$25.00 | Anthropic's flagship for long-horizon agentic work and visual analysis; best prose quality for field notes and observations among reasoning-optional models. |

**Live check (2026-12-18, real OpenRouter calls through the production `llm`/`vision` request shapes, one synthetic JPEG with legible signs):** `cheap`, `mid`, and `top` passed both roles — vision returned parseable JSON reading "CAFE MOONLIGHT" / "RUE DE LA PAIX", and the driver streamed field notes and emitted a tool call, all with reasoning disabled. `free` is **not** live-verified for images: the free Nemotron endpoint repeatedly returned Nvidia `503 content safety screening is temporarily unavailable` for image requests (text-only requests succeed, and the paid twin `nvidia/nemotron-3.5-super-vl` passed the same vision probe, so the model is compatible — the free image provider was down; the Gemma 4 free alternates were `429` rate-limited upstream at the same time). Treat `free` as best-effort and expect provider flakiness; re-probe it before relying on a free session.

## API cost

With no tier, the driver defaults to `nvidia/nemotron-3.5-super-vl:free` and scene vision to `qwen/qwen3.7-flash`. Both are independently configurable with `-driver-model` and `-vision-model`. Select a vision model that accepts image input and JSON output. Vision requests disable hidden reasoning and allow up to 4096 response tokens by default; override the budget with `-vision-max-tokens` for models that need more. Empty model responses include finish reason and token usage to help diagnose incompatible models or exhausted budgets. The driver's concise public field-note narration streams to the dashboard before each tool action; private provider reasoning is not shown or stored in new session records. Embeddings use `-embed-model` (default `openai/text-embedding-3-small`). Google Maps usage (Street View Static and Geocoding) is inside the free monthly tier: $0.00 to date. List price once that tier is exceeded: Street View Static about $7 / 1000 requests, Geocoding about $5 / 1000.

## Terms

Google Maps Platform terms restrict caching Street View imagery and using Maps content for ML/"machine interpretation". This is a personal experiment. Keep the copyright line that each entry shows. Saved frames are a redistribution question under those terms.
