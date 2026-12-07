# weird-earth

[![CI](https://github.com/kmesiab/weird-earth/actions/workflows/ci.yml/badge.svg)](https://github.com/kmesiab/weird-earth/actions/workflows/ci.yml)

An LLM wanders Google Street View with no destination, looking for **strange, curious, or unusual things**.
It perceives only through pictures it takes, moves with a handful of simple verbs, remembers where it has been and what
it has seen, and when something is genuinely odd it **drops anchor**: the frame and a written observation are committed
as a dated post to the captain's-log in this repo. A live dashboard shows what it sees and thinks.

This is the Street View port of the "human harness" robot-body experiment: same idea (a mind with a tiny action
vocabulary and no direct world access), but the body is a Street View camera and the backend executes the verbs.

<img alt="The weird-earth captain's console during a session in northern Iceland: Live view, Agent thought, Map, Scene output, Notes feed, and Memory." src="docs/images/dashboard-full.png" width="960">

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
| `take_picture` | capture → disk → one Gemini pass → embed → memory | `GET maps.googleapis.com/maps/api/streetview?size=640x640&pano&heading&pitch&fov&key[&signature]` |
| `search_address {query}` | geocode, then snap to nearest pano | Geocoding API (fallback Nominatim) → Static metadata `?location=lat,lng&radius=50` (the metadata endpoint *is* the pano resolver) |
| `drop_anchor {title, observation}` | picture (reuses the active one) → dedup check → captain's-log commit | GitHub `PUT /repos/kmesiab/weird-earth/contents/...` |
| `take_notes {note}` | scratchpad: append to `journal.md`, bind to scene memory, buffer for the next log entry | none |
| `recall {query}` | memory search, no camera change | sqlite-vec kNN + entity match + proximity |

Each verb is a `loop.Tool` (`Name / Description / Schema / Execute(ctx, *Camera, args)`); the OpenAI-style tool
schema is generated from them. Clients sit behind interfaces (`StreetView`, `Geocoder`, `Vision`, `Embedder`,
`Context`, `Memory`, `CaptainsLog`) so any of them can be swapped.

## Perception: one structured Gemini pass per scene

`internal/vision` sends the frame once to a Gemini Flash model on OpenRouter with `response_format: json_object` and gets:

```json
{ "description": "…", "proper_nouns": [{"entity": "MODI", "type": "business"}], "objects": ["billboard", "street lamp"] }
```

No bounding boxes, no separate detector or NER call.

## Memory

All in `/workspace/weird-earth/memory.db` (SQLite + [sqlite-vec](https://github.com/asg017/sqlite-vec), loaded through
the cgo bindings on `mattn/go-sqlite3`).

* **Long-term / semantic**: each scene is embedded (`openai/text-embedding-3-small`, 1536-d, via OpenRouter) over
  `NOTE ⧺ VISUAL description ⧺ NAMES ⧺ OBJECTS ⧺ LATLNG ⧺ WEATHER (Open-Meteo) ⧺ REGION (Nominatim reverse)`.
  On every new scene, a kNN query surfaces **FAMILIAR** ("you've seen something like this before", cosine ≥ 0.80).
* **Entities**: proper nouns go into `entities(scene_id, entity, entity_norm, type)`. A new scene that shares a name
  with an older one is flagged **SALIENT**. `recall` matches names exactly, by substring, and fuzzily (Levenshtein ≥ 0.75).
* **Spatial**: every pano visit goes into `visits`; road hints mark each direction `visited` / `UNEXPLORED`;
  `recall "near here"` does a bounding-box prefilter in SQL plus an exact haversine check.
* **Anchors**: logged oddities. `drop_anchor` refuses a duplicate: the same pano, or cosine ≥ 0.92 to an anchored scene.
* **Short-term**: a rolling window of raw observations in process. The LLM driver keeps the last 2 frames as images;
  `working` rows let the next session's digest say how the last one ended.
* **Notes**: a note binds to the *active scene* (the last picture, if the camera hasn't moved) and that scene is
  re-embedded right away. With no active scene, it binds to the next scene captured. Notes also ride into the next log entry.

Tables: `sessions, visits, scenes(… objects JSON, note …), scene_vec (vec0 float[1536], cosine), entities, anchors, working, meta`.

## Captain's log

Each anchor becomes `log/YYYY/MM/<utc-stamp>-<slug>.md` + `.jpg`: position, heading, a pano link, why it stopped,
the Gemini description, the proper nouns, the objects, weather and region, and any field notes. Before creating or
writing anything, the GitHub sink checks that the token's `GET /user` is **kmesiab** (type User). It creates the repo
only through `POST /user/repos` (never an org), public, with default branch **main**, and it refuses if the repo is
owned by someone else or an organization. An existing repo is used as-is (public or private).
With no token it commits to a local git repo instead (`/workspace/weird-earth/captains-log`).

## Dashboard

`http://localhost:8099/dashboard` (`-http` to change). Go SSE (`/events`) from an in-process event bus, assets embedded with `embed.FS`.
Panels: live view · agent thought (streamed tokens/reasoning) · map · Gemini scene output · notes + captain's log · memory stats + recent recalls.

Live view is the current Street View frame and the pose line under it: pano id, heading, pitch, fov, and the photo credit. This frame is the Hverir geothermal area.

<img alt="Live view panel showing the Street View photo of the Hverir geothermal area, captioned with the pano id, heading, pitch, field of view, and photographer credit." src="docs/images/live-view-panel.png" width="720">

The map is [MapLibre GL JS](https://maplibre.org/), loaded pinned from the unpkg CDN (`maplibre-gl@6.21.0`, the ES module and the CSS, no key).
It renders [OpenFreeMap](https://openfreemap.org/)'s hosted Liberty vector style at `https://tiles.openfreemap.org/styles/liberty`.
The stack is fully keyless: no registration and no tile-provider key. The Leaflet map and its OSM raster tiles are gone.
The panel draws the walked path, visit points, and anchor markers. MapLibre 6 needs WebGL2; without it the map panel says so and the other panels keep running on the same SSE stream.

<img alt="Map panel on OpenFreeMap Liberty tiles of northern Iceland around Akureyri and Húsavík: a blue exploration path with breadcrumb dots, a pink current-position marker, and two teal anchor pins." src="docs/images/map-panel-closeup.png" width="576">

OpenFreeMap Liberty tiles, northern Iceland (Akureyri / Húsavík). The blue line is the walked path, the dots along it are breadcrumbs, the pink marker is the current position, and the teal pins are anchors.

## Configure & run

Copy [`.env.example`](.env.example) to a gitignored `.env`, fill in values, and export them (`set -a && source .env && set +a`). The binary reads secrets only from the process environment at runtime — it does not load `.env` itself.

```bash
sudo apt-get install -y libsqlite3-dev          # header for the sqlite-vec cgo build
export OPENROUTER_API_KEY=…                     # vision (google/gemini-3.5-flash), embeddings, LLM driver
export GOOGLE_MAPS_API_KEY=…                    # enable: Street View Static API, Map Tiles API, Geocoding API
export GOOGLE_MAPS_SIGNING_SECRET=…             # optional URL signing
export GITHUB_TOKEN=…                           # kmesiab; classic `repo` or fine-grained Contents RW
make check                                      # gofmt, vet, staticcheck, golangci-lint, test -race, build
./bin/weird-earth -driver llm -turns 30         # live Street View, model drives
./bin/weird-earth -mode mock -driver script     # offline fixture + scripted demo (still uses real Gemini if keyed)
./bin/weird-earth publish                       # push this source tree to kmesiab/weird-earth (one commit)
```

Flags: `-turn-step -pitch-step -fov-step -vision-model -embed-model -driver-model -db -data -seed -log auto|github|local -hold`.

`-hold` keeps the dashboard listening after the exploration loop returns. On a loop error the process logs `session ended with error`, leaves the dashboard up for the whole hold window so the failed run can be inspected, then exits with that error. A clean session logs the anchor count and memory stats, holds the same way, and exits 0. The default is `-hold 0`: the process returns immediately and the dashboard comes down with it. An interrupt during the hold ends the wait early. Docker passes `-hold 8760h`.

Build the binary you run from merged `main`: clone the repo or check out `main`, then `go build` (or `make build`). A hand-patched working tree is not the copy to leave running. A clone initialized with SHA-256 objects cannot fetch this repo — GitHub serves SHA-1 — so that checkout is recovered with a fresh clone of `main`.

Without `OPENROUTER_API_KEY` the harness falls back to a stub perceiver and a hashing embedder, so the whole loop still runs.

## Docker

Multi-stage build. `golang:1.27` compiles the cgo binary (`mattn/go-sqlite3` + sqlite-vec). The runtime image is `gcr.io/distroless/base-debian12:nonroot`, so the process runs as non-root and listens on port 8099. Dashboard assets stay embedded in the binary. Distroless has no package manager, so `git` — the binary, its templates, and the two libraries it needs beyond glibc — is copied in from a `debian:bookworm-slim` stage for the local captain's log.

No secrets are baked into the image. `.dockerignore` keeps `.env`, key files, database files, `journal.md`, `frames`, and `captains-log` out of the build context. Keys arrive only as environment variables at runtime.

`docker-compose.yml` builds the image, loads a gitignored `.env` (`env_file: .env`; the template is [`.env.example`](.env.example)), publishes `8099:8099`, and sets `restart: unless-stopped`. The named volume `weird-earth-data` is mounted at `/data`. The process starts with `-db /data/memory.db -data /data -hold 8760h`. The volume holds the SQLite store (`memory.db` plus the `-wal` and `-shm` sidecars), `journal.md`, captured frames, and the local captain's log (`captains-log`, the git repo used when no GitHub token is set). It survives `docker compose down` and is mounted again on the next `up`.

```bash
cp .env.example .env    # fill in GOOGLE_MAPS_API_KEY and OPENROUTER_API_KEY
docker compose up --build
```

The dashboard is then at http://localhost:8099/dashboard. `-hold 8760h` applies on a clean session and on a loop error: the dashboard stays up for the hold, and the process still exits with the real error code when the hold ends.

Live Street View needs `GOOGLE_MAPS_API_KEY` in `.env`. With that variable unset, `-mode auto` uses the offline mock, which reads `./fixtures/photos`; those fixtures are not copied into the image.

## Deploy

A small always-on host is an AWS Lightsail 2 GB bundle (`small_3_0`: 2 vCPU / 2 GB, about $12/month), Ubuntu, in `us-west-2`. Clone `main` on the instance, copy `.env.example` to `.env`, and run `docker compose up -d`. Open the instance firewall for TCP 8099. The dashboard is then at `http://<public-ip>:8099/dashboard`, with no tunnel.

## API cost

As of Dec 6, 2026. OpenRouter cumulative usage is about $1.67, under a $10 weekly cap. The vision and driver model is `google/gemini-3.5-flash`. Google Maps usage (Street View Static and Geocoding) is inside the free monthly tier: $0.00 to date. List price once that tier is exceeded: Street View Static about $7 / 1000 requests, Geocoding about $5 / 1000.

## Terms

Google Maps Platform terms restrict caching Street View imagery and using Maps content for ML/"machine
interpretation". This is a personal experiment. Keep the copyright line that each entry shows. Live-mode frames
committed to this public repo are a redistribution question under those terms; the bundled mock fixtures are
CC0 Wikimedia Commons photos and are fine to ship.
