const $ = (id) => document.getElementById(id);
const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
const t = (ts) => new Date(ts).toLocaleTimeString();
const td = (ts) => new Date(ts).toLocaleString();
const stripToolCall = (text) => String(text ?? "").replace(/\s*(?:go_forward|take_picture|search_address|drop_anchor|take_notes|recall|turn_left|turn_right|pan_up|pan_down|zoom_in|zoom_out)\s*\([^)]*\)[.!?]*\s*$/i, "").trim();
const toolCallStart = /\b(?:go_forward|take_picture|search_address|drop_anchor|take_notes|recall|turn_left|turn_right|pan_up|pan_down|zoom_in|zoom_out)\s*\(/i;

// ---- session state ----
let sessionStart = Date.now();
let currentTurn = 0;
let liveMode = true; // true = showing the most recent frame; false = viewing a past thought

// ---- map (MapLibre + OpenFreeMap Liberty, keyless) ----
let map = null;
let maplibre = null;
let mapReady = false;
let historyDirty = false;

const pathCoords = [];
const crumbs = [];
const historyPts = [];
let position = null;

// ---- walking-map state ----
let walkStepCount = 0;
let walkSegments = [];     // [{type:"LineString", coordinates:[[lng,lat],...]}] per completed segment
let currentSegmentCoords = null;  // accumulating coords for the live (incomplete) segment
let jumpCoords = [];       // [lng,lat] for each jump start
let stepMeta = [];         // {number,lat,lng,pano,jump} per visit event

// ---- journey + log ----
const framesByTurn = {};   // turn -> base64 jpeg
const camerasByTurn = {};  // turn -> camera pose captured with the frame
const novelties = {};         // scene id -> novelty event {status, similarity, threshold}
function renderNovelty(id) {
  const d = novelties[id];
  const chips = $("scenes").querySelector(`.scene .chips[data-scene="${id}"]`);
  if (!d || !chips) return;
  chips.querySelector(".novelty")?.remove();
  const sim = typeof d.similarity === "number" ? ` ${d.similarity.toFixed(2)}` : "";
  const thr = typeof d.threshold === "number" ? ` / ${d.threshold.toFixed(2)}` : "";
  chips.insertAdjacentHTML("afterbegin", `<span class="chip flag novelty" title="closest prior scene similarity / familiar threshold">${esc(d.status)}${sim}${thr}</span>`);
}
const thoughts = [];       // {turn, text, ts, camera, sceneId}
const journey = [];        // {type: thought|visit|note|anchor, ts, ...} chronological
const logs = [];           // anchor entries for the Captain's log tab, newest first
let selectedTurn = null;
let selectedThoughtTurn = null;
let latestFrameTurn = null;
let latestCamera = null; // most recent camera pose from any SSE event
let latestThought = null;
const sentences = new Intl.Segmenter("en", { granularity: "sentence" });
const narration = { text: "", offset: 0, shown: "", queue: [] };
let narrationTimer;
let narrationPaused = false;
let streamActive = false; // true while next public field note is being generated

// ---- loading-bubble helpers (null-safe: element may not exist yet) ----
function setThinkingBubble(visible) {
  const el = $("narration-thinking");
  if (!el) return;
  el.hidden = !visible;
}

function tryShowNextSentence() {
  // Safe no-op: does nothing while a dwell timer is active, or outside live mode, or paused.
  if (liveMode && !narrationPaused && !narrationTimer) showNarration();
}

function collectNarration(event) {
  // Always process thought stream segments regardless of current mode so the
  // accumulated narration.text + queue are ready when the user returns to live.
  if (event.start) {
    narration.text = "";
    narration.offset = 0;
    narration.queue = [];
    clearTimeout(narrationTimer);
    narrationTimer = undefined;
    streamActive = true;
    // Only show the thinking bubble while in live mode.
    if (liveMode) setThinkingBubble(true);
  } else if (event.delta) {
    if (streamActive) {
      streamActive = false;
      // Hide loader as soon as text arrives, but only visually while live.
      if (liveMode) setThinkingBubble(false);
    }
    narration.text += event.delta;
  }
  // Cleanup (hide loader, stop active state) — ONLY on final completion.
  if (event.final) {
    // Record authoritative text on final; leave progressive text otherwise.
    if (event.text && event.text !== "(no public field note)") {
      narration.text = event.text;
    } else {
      narration.text = "";
    }
    setThinkingBubble(false);
    streamActive = false;
  }
  let rest = narration.text.slice(narration.offset);
  const toolStart = rest.search(toolCallStart);
  if (toolStart !== -1) rest = rest.slice(0, toolStart);
  for (const { segment, index } of sentences.segment(rest)) {
    // The final segment may still grow as more tokens arrive.
    if (!event.final && index + segment.length === rest.length) break;
    const sentence = stripToolCall(segment);
    if (sentence) {
      narration.queue.push(sentence);
      // Signal the UI to pick up this newly completed sentence (only in live).
      if (liveMode) tryShowNextSentence();
    }
    narration.offset += segment.length;
  }
}

function showNarration() {
  if (!liveMode || narrationPaused) return;
  const sentence = narration.queue.shift();
  if (!sentence) return;
  const line = $("narration-text");
  narration.shown = sentence;
  line.textContent = sentence;
  line.scrollTop = 0;
  if (!matchMedia("(prefers-reduced-motion: reduce)").matches) {
    line.animate([{ opacity: 0.4 }, { opacity: 1 }], { duration: 240 });
  }
  const dwell = Math.max(4000, sentence.split(/\s+/).length * 300);
  narrationTimer = setTimeout(() => {
    narrationTimer = undefined;
    showNarration(); // pop next sentence from queue
  }, dwell);
}

function resetNarration() {
  clearTimeout(narrationTimer);
  narrationTimer = undefined;
  if (!liveMode) {
    // History browsing: show the stored thought text; preserve any queued live
    // sentences so they resume in order when returning to live.
    // Preserve underlying streamActive so future live return picks it up correctly.
    setThinkingBubble(false);
    $("narration-text").textContent = thoughts.find((entry) => entry.turn === selectedThoughtTurn)?.text || "No field note for this captured frame.";
    return;
  }
  // Live mode — preserve queued sentences (they may finish rendering after pause/resume).
  if (streamActive) {
    // Restore current live note text so a previous historical selection doesn't linger,
    // then show the thinking-bubble loader.
    $("narration-text").hidden = false;
    $("narration-pause").disabled = false;
    $("narration-text").textContent = narration.shown || "Waiting for a field note…";
    setThinkingBubble(true);
    return;
  }
  setThinkingBubble(false);
  $("narration-text").hidden = false;
  $("narration-pause").disabled = false;
  $("narration-text").textContent = narration.shown || "Waiting for a field note…";
  tryShowNextSentence();
}

function sessionElapsed() {
  return ((Date.now() - sessionStart) / 1000).toFixed(1);
}
function updateSessionBadge() {
  $("session").textContent = `turn ${currentTurn} · ${sessionElapsed()}s`;
}

function scrollAtBottom() {
  const el = $("thought-timeline");
  return el.scrollHeight - el.scrollTop - el.clientHeight < 24;
}

// ---- tabs ----
function switchTab(name) {
  document.querySelectorAll(".tab").forEach((b) => b.classList.toggle("active", b.dataset.tab === name));
  document.querySelectorAll(".view").forEach((v) => v.classList.toggle("hidden", v.id !== "v-" + name));
  if (name === "journey") {
    const el = $("thought-timeline");
    el.scrollTop = el.scrollHeight;
  }
}

function journeyMatches(e, q) {
  if (!q) return true;
  const needle = q.toLowerCase();
  return (e.text || "").toLowerCase().includes(needle)
    || (e.title || "").toLowerCase().includes(needle)
    || (e.note || "").toLowerCase().includes(needle)
    || (`t${e.turn ?? ""}`).includes(needle)
    || e.type.includes(needle)
    || (e.camera && `${e.camera.Heading.toFixed(0)}`.includes(needle));
}

function journeyEntryHTML(e) {
  const ts = e.ts ? `<span class="ts dim">${t(e.ts)}</span>` : "";
  if (e.type === "thought") {
    const pose = e.camera ? `${e.camera.Heading.toFixed(0)}° hdg` : "";
    const sceneTag = e.sceneId != null ? ` · scene #${e.sceneId}` : "";
    const frameTurn = frameTurnForThought(e);
    const capture = frameTurn === null ? " · no captured frame at this camera" : ` · frame t${frameTurn}`;
    return `<div class="entry-meta"><span class="turn">t${e.turn}</span>${ts}<span class="pose dim">${pose}${sceneTag}${capture}</span></div><div class="entry-text">${esc(e.text)}</div>`;
  }
  if (e.type === "visit") {
    const coords = hasValidCoords(e.lat, e.lng) ? `${e.lat.toFixed(5)}, ${e.lng.toFixed(5)}` : "location unavailable";
    return `<div class="entry-meta"><span class="type visit">move${e.jump ? " (jump)" : ""}</span>${ts}<span class="pose dim">${esc(e.pano || "")} · ${coords}</span></div>`;
  }
  if (e.type === "note") {
    return `<div class="entry-meta"><span class="type note">note</span>${ts}<span class="pose dim">hdg ${e.heading.toFixed(0)}°</span></div><div class="entry-text">${esc(e.note)}</div>`;
  }
  if (e.type === "tool") {
    const args = Object.entries(e.args || {}).map(([k, v]) => `${k}=${JSON.stringify(v)}`).join(", ");
    return `<div class="entry-meta"><span class="type tool">${esc(e.verb)}</span>${ts}<span class="pose dim">turn ${e.turn}</span></div><div class="entry-text">${esc(args)}${e.result ? `<br>${esc(e.result)}` : ""}</div>`;
  }
  return `<div class="entry-meta"><span class="type anchor">anchor</span>${ts}<span class="pose dim">⚓ #${esc(e.id)}</span></div><div class="entry-text"><b>${esc(e.title)}</b>${e.observation ? `<div>${esc(e.observation)}</div>` : ""}</div>`;
}

function renderJourney() {
  const el = $("thought-timeline");
  el.replaceChildren();
  const q = $("timeline-search").value;
  const visible = journey.filter((e) => journeyMatches(e, q)).sort((a, b) => new Date(a.ts || 0) - new Date(b.ts || 0));
  for (const e of visible) {
    const frameTurn = e.type === "thought" ? frameTurnForThought(e) : null;
    const div = document.createElement("div");
    div.className = "thought-entry" + (frameTurn !== null ? " clickable" : "") + (selectedThoughtTurn === e.turn && e.type === "thought" ? " active" : "");
    if (e.type === "thought") {
      div.dataset.turn = e.turn;
      if (frameTurn !== null) div.dataset.frameTurn = frameTurn;
      if (frameTurn !== null) {
        div.tabIndex = 0;
        div.setAttribute("role", "button");
        div.setAttribute("aria-label", `Show captured frame ${frameTurn} with field note from turn ${e.turn}: ${e.text}`);
      }
    }
    div.innerHTML = journeyEntryHTML(e);
    if (frameTurn !== null) {
      div.onclick = () => { switchTab("live"); showTurn(frameTurn, e.turn); };
      div.onkeydown = (event) => {
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          switchTab("live");
          showTurn(frameTurn, e.turn);
        }
      };
    }
    el.appendChild(div);
  }
  if (scrollAtBottom()) el.scrollTop = el.scrollHeight;
}

function renderLog() {
  const q = $("log-search").value.toLowerCase();
  const visible = logs.filter((d) => !q
    || (d.title || "").toLowerCase().includes(q)
    || (d.observation || "").toLowerCase().includes(q)
    || (d.description || "").toLowerCase().includes(q)
    || (d.region || "").toLowerCase().includes(q));
  const places = new Set(logs.map((d) => d.region).filter(Boolean));
  $("log-summary").innerHTML = `<div class="summary-stat"><b>${logs.length}</b><span>entries loaded</span></div><div class="summary-stat"><b>${places.size}</b><span>regions represented</span></div>`;
  $("log-list").innerHTML = visible.map((d) => {
    const image = d.id != null && d.has_image ? `<img class="log-image" src="/anchor-images/${encodeURIComponent(d.id)}" alt="Saved captain's-log scene">` : "";
    const notes = (d.notes || []).map((note) => `<li>${esc(note)}</li>`).join("");
    const entities = (d.entities || []).map((e) => `<span class="chip noun">${esc(e.entity)} · ${esc(e.type)}</span>`).join("");
    const objects = (d.objects || []).map((o) => `<span class="chip obj">${esc(o)}</span>`).join("");
    const sceneDetails = d.description || d.pano || d.weather || entities || objects ? `<details><summary>Scene details</summary>
      ${d.description ? `<p class="dim">${esc(d.description)}</p>` : ""}
      <div class="log-meta">${esc(d.pano || "")}${d.weather ? ` · ${esc(d.weather)}` : ""}${d.heading != null ? ` · hdg ${d.heading.toFixed(0)}° · pitch ${d.pitch.toFixed(0)}° · fov ${d.fov.toFixed(0)}°` : ""}</div>
      <div class="chips">${entities}${objects}</div></details>` : "";
    return `<article class="log-card">
      ${image}
      <div class="log-meta">${td(d.ts)}</div>
      <h3>${esc(d.title)}</h3>
      ${d.region ? `<div class="log-region dim small">${esc(d.region)}</div>` : ""}
      ${d.observation ? `<p>${esc(d.observation)}</p>` : ""}
      ${sceneDetails}
      ${notes ? `<details><summary>Field notes</summary><ul>${notes}</ul></details>` : ""}
      <div class="log-coords mono dim small">${d.lat != null ? `${d.lat.toFixed(5)}, ${d.lng.toFixed(5)} · hdg ${d.heading?.toFixed(0) ?? "0"}°` : ""}${d.copyright ? ` · ${esc(d.copyright)}` : ""}</div>
    </article>`;
  }).join("");
  $("log-empty").style.display = visible.length ? "none" : "block";
  $("log-empty").textContent = logs.length ? "Nothing matches that search." : "No anchors logged yet.";
}

function loadFrame(turn) {
  const img = $("frame");
  const data = framesByTurn[turn];
  img.onerror = null;
  img.onload = null;
  if (!data) {
    img.style.display = "none";
    $("frame-empty").style.display = "block";
    $("frame-empty").textContent = "frame unavailable";
    return;
  }
  img.onerror = () => {
    img.style.display = "none";
    $("frame-empty").style.display = "block";
    $("frame-empty").textContent = "frame unavailable";
  };
  img.src = "data:image/jpeg;base64," + data;
  img.style.display = "block";
  $("frame-empty").style.display = "none";
}

function sameCamera(a, b) {
  return !!a && !!b && a.Pano === b.Pano
    && a.Heading === b.Heading && a.Pitch === b.Pitch && a.FOV === b.FOV;
}

function frameTurnForThought(entry) {
  if (!entry?.camera) return null;
  return Object.keys(camerasByTurn)
    .map(Number)
    .sort((a, b) => b - a)
    .find((turn) => framesByTurn[turn] && sameCamera(camerasByTurn[turn], entry.camera)) ?? null;
}

function thoughtTurnForFrame(turn) {
  const camera = camerasByTurn[turn];
  if (!camera) return null;
  for (let i = thoughts.length - 1; i >= 0; i--) {
    if (sameCamera(thoughts[i].camera, camera)) return thoughts[i].turn;
  }
  return null;
}

function renderLiveNoteMeta(entry = latestThought) {
  const meta = $("live-note-meta");
  if (!meta) return;
  if (!entry) {
    meta.textContent = "Field note: waiting";
    return;
  }
  const frameTurn = frameTurnForThought(entry);
  meta.textContent = frameTurn === null
    ? `Field note t${entry.turn} · no capture at this camera`
    : `Field note t${entry.turn} · captured frame t${frameTurn}`;
}

function renderFrameDetails(turn) {
  const frameCamera = camerasByTurn[turn];
  const meta = $("frame-meta");
  const status = $("frame-status");
  if (!frameCamera) {
    meta.textContent = "Capture position unavailable";
    status.hidden = true;
    return;
  }
  meta.textContent = `${frameCamera.Pano} · hdg ${frameCamera.Heading.toFixed(0)}° pitch ${frameCamera.Pitch.toFixed(0)}° fov ${frameCamera.FOV.toFixed(0)}° · ${frameCamera.Copyright || ""} (captured t${turn})`;
  const currentCamera = liveMode ? latestCamera : camerasByTurn[selectedTurn];
  const moved = currentCamera && !sameCamera(frameCamera, currentCamera);
  status.hidden = !moved;
  status.textContent = moved ? `Camera moved · still showing captured frame from turn ${turn}` : "";
}

function renderFrameStrip() {
  const strip = $("frame-strip");
  if (!strip) return;
  const focusedTurn = strip.contains(document.activeElement)
    ? document.activeElement.dataset.turn
    : null;
  const turns = Object.keys(framesByTurn)
    .map(Number)
    .filter((turn) => Number.isFinite(turn) && framesByTurn[turn])
    .sort((a, b) => a - b);
  strip.setAttribute("role", "group");
  strip.setAttribute("aria-label", "Captured frames");
  strip.replaceChildren();
  for (const turn of turns) {
    const button = document.createElement("button");
    const isLiveEdge = turn === latestFrameTurn;
    const isSelected = liveMode ? isLiveEdge : turn === selectedTurn;
    button.type = "button";
    button.className = `frame-strip-item${isLiveEdge ? " live-edge" : ""}${isSelected ? " selected" : ""}`;
    button.dataset.turn = String(turn);
    button.setAttribute("aria-label", `Turn ${turn}${isLiveEdge ? liveMode ? ", selected live frame" : ", latest frame, return to live" : ""}`);
    button.setAttribute("aria-pressed", String(isSelected));
    const thumbnail = document.createElement("img");
    thumbnail.src = `data:image/jpeg;base64,${framesByTurn[turn]}`;
    thumbnail.alt = "";
    thumbnail.setAttribute("aria-hidden", "true");
    thumbnail.draggable = false;
    thumbnail.style.cssText = "display:block;width:96px;height:54px;object-fit:cover;border-radius:3px";
    const label = document.createElement("span");
    label.textContent = `Turn ${turn}${isLiveEdge ? " · Live" : ""}`;
    button.append(thumbnail, label);
    button.onclick = () => isLiveEdge ? returnToLive() : showTurn(turn);
    strip.appendChild(button);
  }
  if (focusedTurn !== null) {
    const focused = [...strip.children].find((button) => button.dataset.turn === focusedTurn);
    focused?.focus({ preventScroll: true });
  }
}

function returnToLive() {
  liveMode = true;
  selectedTurn = null;
  selectedThoughtTurn = null;
  if (latestFrameTurn !== null) loadFrame(latestFrameTurn);
  // Prefer the most recent camera pose from any event (visit/frame/camera/SSE).
  // Fall back to the last completed thought's camera if no newer pose exists.
  const cam = latestCamera || (thoughts.length ? thoughts[thoughts.length - 1].camera : null);
  if (cam) {
    $("pose").textContent = `${cam.Pano} · ${cam.Lat.toFixed(5)}, ${cam.Lng.toFixed(5)} · hdg ${cam.Heading.toFixed(0)}° · pitch ${cam.Pitch.toFixed(0)}° · fov ${cam.FOV.toFixed(0)}°`;
    // Restore the pink current-position marker to latest coordinates.
    position = point(cam.Lng, cam.Lat);
    // Re-center the map so the viewport also moves to the live position.
    try {
      if (mapReady && map) {
        map.flyTo({ center: [cam.Lng, cam.Lat], zoom: Math.max(map.getZoom(), 15), duration: 500 });
      }
    } catch (_) {}
  }
  if (latestFrameTurn !== null) renderFrameDetails(latestFrameTurn);
  renderLiveNoteMeta();
  document.querySelectorAll("#thought-timeline .thought-entry").forEach((el) => el.classList.remove("active"));
  $("btn-return-live").style.display = "none";
  // Restore thinking-bubble visibility if a thought is still being generated.
  if (streamActive) setThinkingBubble(true);
  resetNarration();
  // Re-sync map so the marker snaps back to the live position.
  syncMap();
  renderFrameStrip();
}

function showTurn(turn, thoughtTurn = thoughtTurnForFrame(turn)) {
  liveMode = false;
  loadFrame(turn);
  selectedTurn = turn;
  selectedThoughtTurn = thoughtTurn;
  const entry = thoughts.find((e) => e.turn === thoughtTurn);
  const camera = camerasByTurn[turn] || entry?.camera;
  if (camera) {
    const c = camera;
    renderFrameDetails(turn);
    $("pose").textContent = `${c.Pano} · ${c.Lat.toFixed(5)}, ${c.Lng.toFixed(5)} · hdg ${c.Heading.toFixed(0)}° · pitch ${c.Pitch.toFixed(0)}° · fov ${c.FOV.toFixed(0)}°`;
    if (map) map.flyTo({ center: [c.Lng, c.Lat], zoom: Math.max(map.getZoom(), 15), duration: 500 });
    // Sync the pink current-position marker to this historical coordinate.
    position = point(c.Lng, c.Lat);
    syncMap();
  }
  resetNarration();
  renderLiveNoteMeta(entry);
  $("btn-return-live").style.display = "inline-block";
  document.querySelectorAll("#thought-timeline .thought-entry").forEach((el) => {
    const active = parseInt(el.dataset.turn, 10) === thoughtTurn;
    el.classList.toggle("active", active);
    if (active) el.scrollIntoView({ behavior: "smooth", block: "center" });
  });
  renderFrameStrip();
}

function copyFrame(turn) {
  const data = framesByTurn[turn];
  if (!data) return;
  navigator.clipboard.writeText(data).then(() => {
    const btn = $("btn-copy-frame");
    const old = btn.textContent;
    btn.textContent = "✓";
    setTimeout(() => { btn.textContent = old; }, 1200);
  });
}

const fc = (features) => ({ type: "FeatureCollection", features });
const point = (lng, lat) => ({ type: "Feature", properties: {}, geometry: { type: "Point", coordinates: [lng, lat] } });
function pathData() {
  if (pathCoords.length < 2) return fc([]);
  return { type: "Feature", properties: {}, geometry: { type: "LineString", coordinates: pathCoords } };
}
function walkSegmentPaths() {
  const segments = [...walkSegments];
  // Include the live (incomplete) segment if it has enough points to form a visible line.
  if (currentSegmentCoords && currentSegmentCoords.length >= 2) {
    segments.push({ type: "LineString", coordinates: [...currentSegmentCoords] });
  }
  // Wrap bare geometries as valid GeoJSON Features for FeatureCollection compliance.
  return fc(segments.map((g) => ({ type: "Feature", properties: {}, geometry: g })));
}
function jumpPoints() {
  if (!jumpCoords.length) return fc([]);
  return fc(jumpCoords.map((c) => point(c[0], c[1])));
}

// ---- walk-step helpers ----
function hasValidCoords(lat, lng) {
  return typeof lat === "number" && typeof lng === "number"
    && isFinite(lat) && isFinite(lng)
    && Math.abs(lat) <= 90 && Math.abs(lng) <= 180;
}
function renderWalkStepsUI() {
  const el = $("walk-steps");
  if (!el) return;
  const items = stepMeta.slice(-7);
  if (!items.length) {
    el.innerHTML = '<span class="dim">No walked steps yet</span>';
    return;
  }
  el.innerHTML = "<ul style=\"list-style:none;margin:0;padding:0\">" + items.map((s) => {
    const label = s.jump ? `<span class="chip flag" style="margin-left:2px">Jump</span>` : `<span style="color:#58a6ff;font-weight:700">${s.number}</span>`;
    const loc = s.pano ? esc(s.pano) : `${s.lat.toFixed(4)}, ${s.lng.toFixed(4)}`;
    return `<li>${label} ${loc}</li>`;
  }).join("") + "</ul>";
}
function buildStepMarkers() {
  const stepFeatures = stepMeta.filter((m) => !m.jump && hasValidCoords(m.lat, m.lng)).map((m) => ({
    type: "Feature", properties: { num: String(m.number), type: "step" }, geometry: { type: "Point", coordinates: [m.lng, m.lat] }
  }));
  const jumpFeatures = stepMeta.filter((m) => m.jump && hasValidCoords(m.lat, m.lng)).map((m) => ({
    type: "Feature", properties: { num: "J", type: "jump" }, geometry: { type: "Point", coordinates: [m.lng, m.lat] }
  }));
  if (!mapReady || !map) return;
  try { map.getSource("step-markers").setData(fc(stepFeatures)); } catch (_) {}
  try { map.getSource("jump-markers").setData(fc(jumpFeatures)); } catch (_) {}
}
function mapUnavailable() {
  map = null;
  mapReady = false;
  const el = $("map");
  el.replaceChildren();
  el.classList.add("map-unavailable");
  el.textContent = "Map unavailable — the map couldn't be loaded. The rest of the console is still live.";
  const steps = $("walk-steps");
  steps.classList.add("walk-steps-fallback");
  $("p-view").insertBefore(steps, document.querySelector(".view-actions"));
  renderWalkStepsUI();
}
function syncMap() {
  if (!mapReady || !map) return;
  // When step data exists, show segmented walk steps + jumps instead of raw path/crumbs.
  const hasSteps = walkSegments.length > 0 || jumpCoords.length > 0;
  if (hasSteps) {
    map.getSource("walk-segments").setData(walkSegmentPaths());
    map.getSource("jumps").setData(jumpPoints());
    try { map.setLayoutProperty("path", "visibility", "none"); } catch (_) {}
    try { map.setLayoutProperty("crumbs", "visibility", "none"); } catch (_) {}
  } else {
    map.getSource("path").setData(pathData());
    map.getSource("crumbs").setData(fc(crumbs));
    try { map.setLayoutProperty("path", "visibility", "visible"); } catch (_) {}
    try { map.setLayoutProperty("crumbs", "visibility", "visible"); } catch (_) {}
  }
  if (historyDirty) {
    map.getSource("history-pts").setData(fc(historyPts));
    historyDirty = false;
  }
  map.getSource("position").setData(position ? fc([position]) : fc([]));
}
function onMapLoad() {
  if (!map) return;
  // Legacy path + crumbs — hidden once stepped rendering takes over.
  map.addSource("path", { type: "geojson", data: pathData() });
  map.addLayer({
    id: "path", type: "line", source: "path",
    layout: { "line-cap": "round", "line-join": "round" },
    paint: { "line-color": "#58a6ff", "line-width": 3, "line-opacity": 0.85 },
  });
  map.addSource("history-pts", { type: "geojson", data: fc([]) });
  map.addLayer({
    id: "history-pts", type: "circle", source: "history-pts",
    paint: {
      "circle-radius": 3, "circle-color": "#6e7681", "circle-opacity": 0.6,
      "circle-stroke-width": 1, "circle-stroke-color": "#6e7681",
    },
  });
  map.addSource("crumbs", { type: "geojson", data: fc(crumbs) });
  map.addLayer({
    id: "crumbs", type: "circle", source: "crumbs",
    paint: { "circle-radius": 4, "circle-color": "#0d1117", "circle-stroke-width": 2, "circle-stroke-color": "#58a6ff" },
  });
  map.addSource("position", { type: "geojson", data: fc([]) });
  map.addLayer({
    id: "position", type: "circle", source: "position",
    paint: {
      "circle-radius": 7, "circle-color": "#ff7eb6", "circle-opacity": 0.9,
      "circle-stroke-width": 3, "circle-stroke-color": "#ff7eb6",
    },
  });
  // Segmented walk steps — visible line segments between consecutive walked visits (green).
  map.addSource("walk-segments", { type: "geojson", data: walkSegmentPaths() });
  map.addLayer({
    id: "walk-segments", type: "line", source: "walk-segments",
    layout: { "line-cap": "round", "line-join": "round" },
    paint: { "line-color": "#3fb950", "line-width": 2.5, "line-opacity": 0.8 },
  });
  // Jump start points — orange circles with white stroke.
  map.addSource("jumps", { type: "geojson", data: jumpPoints() });
  map.addLayer({
    id: "jumps", type: "circle", source: "jumps",
    paint: { "circle-radius": 6, "circle-color": "#f0883e", "circle-stroke-width": 2, "circle-stroke-color": "#fff" },
  });
  // Numbered step markers on the canvas (blue circles with white text).
  map.addSource("step-markers", { type: "geojson", data: fc([]) });
  map.addLayer({
    id: "step-markers-bg", type: "circle", source: "step-markers",
    paint: {
      "circle-radius": 9, "circle-color": "#58a6ff", "circle-opacity": 0.9,
      "circle-stroke-width": 2, "circle-stroke-color": "#fff",
    },
  });
  map.addLayer({
    id: "step-markers-text", type: "symbol", source: "step-markers",
    layout: {
      "icon-allow-overlap": true,
      "text-field": "{num}",
      "text-size": 11,
      "text-font": ["Noto Sans Regular"],
      "text-offset": [0, 0],
      "text-anchor": "center",
      "text-ignore-placement": false,
    },
    paint: { "text-color": "#fff", "text-halo-color": "rgba(0,0,0,0.5)", "text-halo-width": 1 },
  });
  // Jump "J" markers on the canvas (orange circles with white text).
  map.addSource("jump-markers", { type: "geojson", data: fc([]) });
  map.addLayer({
    id: "jump-markers", type: "circle", source: "jump-markers",
    paint: {
      "circle-radius": 9, "circle-color": "#f0883e", "circle-opacity": 0.9,
      "circle-stroke-width": 2, "circle-stroke-color": "#fff",
    },
  });
  map.addLayer({
    id: "jump-markers-text", type: "symbol", source: "jump-markers",
    layout: {
      "text-field": "J",
      "text-size": 13,
      "text-font": ["Noto Sans Regular"],
      "text-offset": [0, 0],
      "text-anchor": "center",
    },
    paint: { "text-color": "#fff", "text-halo-color": "rgba(0,0,0,0.5)", "text-halo-width": 1 },
  });
  mapReady = true;
  if (historyPts.length) historyDirty = true;
  buildStepMarkers();
  syncMap();
  map.resize();
  if (position) map.jumpTo({ center: position.geometry.coordinates });
}
// MapLibre fires "error" for every failed resource, including one cancelled or
// failed tile or sprite request. Only a startup failure (the style never loaded)
// is fatal, and even then bootMap is retried with backoff before giving up.
const MAP_BOOT_MAX_RETRIES = 4;
let mapBootRetries = 0;
function onMapError(m, err) {
  if (m !== map) return;            // stale event from a map we already replaced
  if (mapReady || (err && err.tile)) return; // after load, or a single tile: keep the map
  let styleLoaded = false;
  try { styleLoaded = m.isStyleLoaded() || !!m.getStyle(); } catch (_) {}
  if (styleLoaded) return;         // style arrived; later resource errors (TileJSON, sprites) are not fatal
  retryMapBoot();
}
function retryMapBoot() {
  const old = map;
  map = null;
  mapReady = false;
  if (old) { try { old.remove(); } catch (_) {} }
  if (mapBootRetries >= MAP_BOOT_MAX_RETRIES) { mapUnavailable(); return; }
  const delay = 300 * 2 ** mapBootRetries;
  mapBootRetries++;
  const el = $("map");
  el.classList.remove("map-unavailable");
  setTimeout(bootMap, delay);
}
async function bootMap() {
  try {
    const { Map, Marker, NavigationControl, Popup } = await import("https://unpkg.com/maplibre-gl@6.21.0/dist/maplibre-gl.mjs");
    maplibre = { Marker, Popup };
    map = new Map({
      container: "map",
      style: "https://tiles.openfreemap.org/styles/liberty",
      center: [139.7005, 35.6595], // lng, lat (Shibuya)
      zoom: 16,
    });
    map.addControl(new NavigationControl(), "top-left");
    map.on("load", onMapLoad);
    map.on("error", (err) => { console.error("map error", err); onMapError(map, err); });
  } catch (err) {
    console.error(err);
    retryMapBoot();
  }
}

function visit(lat, lng, jump, pano) {
  // Tolerate invalid / missing coordinates: skip map updates but preserve session state.
  const valid = hasValidCoords(lat, lng);
  if (!valid) {
    console.warn("visit() skipped: invalid coordinates", { lat, lng, jump });
    return;
  }

  // --- walk-step bookkeeping ---
  if (jump) {
    // Finalise the prior segment (if long enough to be visible).
    if (currentSegmentCoords && currentSegmentCoords.length >= 2) {
      walkSegments.push({ type: "LineString", coordinates: [...currentSegmentCoords] });
    }
    // Discard stale single-point segment left by a previous jump.
    // Seed a fresh segment at the jump location; do NOT connect to anything before it.
    currentSegmentCoords = [[lng, lat]];
    jumpCoords.push([lng, lat]);
    pathCoords.length = 0;
    crumbs.length = 0;
  } else {
    if (currentSegmentCoords === null) {
      currentSegmentCoords = [];
    }
    currentSegmentCoords.push([lng, lat]);
    pathCoords.push([lng, lat]);
    crumbs.push(point(lng, lat));
  }

  // Step metadata for markers + legend
  if (jump) {
    stepMeta.push({ number: "", lat, lng, pano: pano || "", jump: true });
  } else {
    walkStepCount++;
    stepMeta.push({ number: walkStepCount, lat, lng, pano: pano || "", jump: false });
  }

  // Keep the selected historical position pinned while live SSE continues updating.
  if (liveMode) position = point(lng, lat);
  syncMap();

  // Update numbered step markers and textual legend
  buildStepMarkers();
  renderWalkStepsUI();

  if (!mapReady || !map || !liveMode) return;
  try {
    if (jump) map.jumpTo({ center: [lng, lat] });
    else map.panTo([lng, lat], { animate: true });
  }
  catch (err) { console.error(err); }
}
function anchorMarker(d) {
  if (!map || !maplibre) return;
  try {
    const marker = new maplibre.Marker()
      .setLngLat([d.lng, d.lat])
      .setPopup(new maplibre.Popup().setHTML(`<b>${esc(d.title)}</b><br>Captain's log #${esc(d.id)}`))
      .addTo(map);
    if (d.title) marker.getElement().title = d.title;
  } catch (err) {
    console.error(err);
  }
}

// ---- handlers ----
const H = {
  camera(d) {
    // Always record the latest camera so returnToLive() can use it even
    // if it arrives after the last completed thought.
    latestCamera = d;
    // Only paint the visible #pose field while in live mode; during history
    // browsing the user is looking at a past turn, so a new camera SSE must
    // not overwrite their selected pose display.
    if (liveMode) {
      $("pose").textContent = `${d.Pano} · ${d.Lat.toFixed(5)}, ${d.Lng.toFixed(5)} · hdg ${d.Heading.toFixed(0)}° · pitch ${d.Pitch.toFixed(0)}° · fov ${d.FOV.toFixed(0)}°`;
      if (latestFrameTurn !== null) renderFrameDetails(latestFrameTurn);
    }
  },
  frame(d) {
    framesByTurn[d.turn] = d.image;
    if (d.camera) camerasByTurn[d.turn] = d.camera;
    latestFrameTurn = d.turn;
    currentTurn = d.turn;
    updateSessionBadge();
    // Always record latest camera pose so returnToLive() can use it even
    // if the frame SSE arrives while browsing history.
    if (d.camera) latestCamera = d.camera;
    if (liveMode) {
      loadFrame(d.turn);
      $("live-action").textContent = `Last action: Take picture · turn ${d.turn}`;
      const c = d.camera;
      renderFrameDetails(d.turn);
      renderLiveNoteMeta();
      H.camera(c);
      selectedTurn = null;
      selectedThoughtTurn = null;
      $("btn-return-live").style.display = "none";
      document.querySelectorAll("#thought-timeline .thought-entry").forEach((el) => el.classList.remove("active"));
    }
    renderJourney();
    renderFrameStrip();
  },
  thought(d, ts) {
    collectNarration(d);
    if (d.final) {
      const text = stripToolCall(d.text || narration.text) || "No public field note for this turn.";
      narration.text = "";
      narration.offset = 0;
      const entry = { turn: d.turn, text, ts: d.ts || ts, camera: d.camera, sceneId: d.scene };
      thoughts.push(entry);
      latestThought = entry;
      journey.push({ type: "thought", ...entry });
      if (d.camera && !camerasByTurn[d.turn]) camerasByTurn[d.turn] = d.camera;
      currentTurn = d.turn;
      updateSessionBadge();
      renderJourney();
      if (liveMode) renderLiveNoteMeta(entry);
      if (liveMode && selectedTurn === null && d.camera) {
        const c = d.camera;
        $("pose").textContent = `${c.Pano} · ${c.Lat.toFixed(5)}, ${c.Lng.toFixed(5)} · hdg ${c.Heading.toFixed(0)}° · pitch ${c.Pitch.toFixed(0)}° · fov ${c.FOV.toFixed(0)}°`;
        if (latestFrameTurn !== null) renderFrameDetails(latestFrameTurn);
      } else if (!liveMode && selectedThoughtTurn === d.turn) {
        const frameTurn = frameTurnForThought(entry);
        if (frameTurn !== null) showTurn(frameTurn, d.turn);
      }
    }
  },
  tool(d, ts) {
    const verb = d.verb.replaceAll("_", " ");
    $("live-action").textContent = `Last action: ${verb.charAt(0).toUpperCase()}${verb.slice(1)} · turn ${d.turn}`;
    journey.push({ type: "tool", ts, turn: d.turn, verb: d.verb, args: d.args, result: d.result });
    renderJourney();
  },
  visit(d, ts) {
    visit(d.lat, d.lng, d.jump, d.pano);
    journey.push({ type: "visit", ts: d.ts || ts || Date.now(), pano: d.pano, lat: d.lat, lng: d.lng, jump: d.jump });
    renderJourney();
  },
  history(d) {
    const before = historyPts.length;
    for (const v of d.visits || []) if (hasValidCoords(v.lat, v.lng)) historyPts.push(point(v.lng, v.lat));
    if (historyPts.length !== before) historyDirty = true;
    syncMap();
    for (const v of [...(d.visits || [])].reverse()) journey.push({ type: "visit", ts: v.ts, pano: v.pano, lat: v.lat, lng: v.lng, jump: false });
    for (const a of [...(d.anchors || [])].reverse()) H.anchor(a, a.ts);
    for (const n of [...(d.notes || [])].reverse()) H.note(n, n.ts);
    renderJourney();
    renderLog();
  },
  scene(d) {
    const s = d.structured || {};
    const nouns = (s.proper_nouns || []).map((n) => `<span class="chip noun">${esc(n.entity)} · ${esc(n.type)}</span>`).join("");
    const objs = (s.objects || []).map((o) => `<span class="chip obj">${esc(o)}</span>`).join("");
    const flags = (d.familiar ? `<span class="chip flag">familiar ×${d.familiar}</span>` : "") + (d.shared ? `<span class="chip flag">shared name ×${d.shared}</span>` : "");
    const div = document.createElement("div"); div.className = "scene";
    div.innerHTML = `<div class="hdr">#${d.id} · ${esc(d.pano)} · ${esc(d.region)} · ${esc(d.weather)}</div>
      <div>${esc(s.description)}</div>${d.note ? `<div class="noted small">note: ${esc(d.note)}</div>` : ""}
      <div class="chips" data-scene="${d.id}">${flags}${nouns}${objs}</div>`;
    $("scenes").replaceChildren(div);
    renderNovelty(d.id);
    // link this scene to the most recent thought at the same turn
    const idx = thoughts.findIndex((e) => e.turn === d.turn && e.sceneId == null);
    if (idx >= 0) thoughts[idx].sceneId = d.id;
  },
  novelty(d) {
    novelties[d.scene_id] = d;
    renderNovelty(d.scene_id);
  },
  note(d, ts) {
    journey.push({ type: "note", ts, note: d.note, lat: d.lat, lng: d.lng, heading: d.heading });
    renderJourney();
  },
  anchor(d, ts) {
    anchorMarker(d);
    journey.push({ type: "anchor", ts, title: d.title, observation: d.observation, id: d.id });
    renderJourney();
    logs.unshift({ ...d, ts });
    renderLog();
  },
  stats(d) {
    const order = ["embeddings", "scenes", "entities", "visits", "anchors", "noted_scenes"];
    $("stats").innerHTML = order.map((k) => `<div class="stat"><b>${d[k] ?? 0}</b><span>${k.replace("_", " ")}</span></div>`).join("");
  },
  recall(d, ts) {
    const hits = (d.hits || []).map((h) => `<li>#${h.scene} <b>${h.sim.toFixed(3)}</b>${h.noted ? ' <span class="noted">[noted]</span>' : ""} ${esc(h.desc)}</li>`).join("");
    const div = document.createElement("div"); div.className = "recall";
    div.innerHTML = `<div class="small"><span class="ts">${t(ts)}</span> <span class="q">“${esc(d.query)}”</span> · ${d.entityHits} entity hit(s)</div><ol>${hits}</ol>`;
    $("recall-empty")?.remove();
    $("recalls").prepend(div);
    while ($("recalls").children.length > 4) $("recalls").lastChild.remove();
  },
};

// ---- SSE (always established, even if the map fails) ----
const es = new EventSource("/events");
es.onopen = () => { $("status").textContent = "live"; $("status").className = "pill on"; };
es.onerror = () => { $("status").textContent = "reconnecting…"; $("status").className = "pill off"; };
for (const kind of Object.keys(H)) {
  es.addEventListener(kind, (m) => { const e = JSON.parse(m.data); H[kind](e.data, e.ts); });
}

// ---- UI wiring ----
$("btn-return-live").onclick = returnToLive;
const mapToggle = $("btn-map-toggle");
const mapWindow = $("map-window");
if (mapToggle && mapWindow) {
  mapToggle.setAttribute("aria-controls", "map-window");
  const isMapVisible = () => !mapWindow.hidden
    && getComputedStyle(mapWindow).display !== "none"
    && getComputedStyle(mapWindow).visibility !== "hidden";
  const syncMapVisibility = () => {
    const visible = isMapVisible();
    mapToggle.setAttribute("aria-expanded", String(visible));
    if (visible) requestAnimationFrame(() => {
      if (!isMapVisible() || !mapReady || !map) return;
      try {
        map.resize();
        syncMap();
      } catch (_) {}
    });
  };
  syncMapVisibility();
  matchMedia("(max-width: 650px)").addEventListener("change", syncMapVisibility);
  mapToggle.onclick = () => {
    const visible = !isMapVisible();
    mapWindow.hidden = !visible;
    mapWindow.style.display = visible ? "block" : "none";
    syncMapVisibility();
  };
}
renderFrameStrip();
$("narration-pause").onclick = () => {
  narrationPaused = !narrationPaused;
  $("narration-pause").setAttribute("aria-pressed", String(narrationPaused));
  if (!narrationPaused) showNarration(); // resume from whatever remains in queue
};
$("btn-copy-pose").onclick = () => {
  const poseText = $("pose").textContent;
  navigator.clipboard.writeText(poseText).then(() => {
    const btn = $("btn-copy-pose"); const old = btn.textContent;
    btn.textContent = "✓"; setTimeout(() => { btn.textContent = old; }, 1200);
  });
};
$("btn-copy-frame").onclick = () => {
  const turn = liveMode ? latestFrameTurn : selectedTurn;
  if (turn == null) return;
  copyFrame(turn);
};
$("timeline-search").oninput = renderJourney;
$("log-search").oninput = renderLog;
document.querySelectorAll(".tab").forEach((b) => { b.onclick = () => switchTab(b.dataset.tab); });

// keyboard navigation: arrow keys move through journey entries, Escape returns to live
document.addEventListener("keydown", (ev) => {
  if (ev.target.tagName === "INPUT" || ev.target.tagName === "TEXTAREA" || ev.target.isContentEditable) return;
  if (ev.key === "Escape") {
    returnToLive();
    switchTab("live");
    return;
  }
  if (ev.target.closest?.("#frame-strip")) {
    if (ev.key === "ArrowLeft" || ev.key === "ArrowRight") {
      const buttons = [...$("frame-strip").querySelectorAll("button")];
      const index = buttons.indexOf(ev.target.closest("button"));
      const next = buttons[index + (ev.key === "ArrowRight" ? 1 : -1)];
      ev.preventDefault();
      if (next) {
        next.focus();
        next.scrollIntoView({ block: "nearest", inline: "nearest" });
      }
      return;
    }
    return;
  }
  if (ev.key === "ArrowRight" || ev.key === "ArrowDown" || ev.key === "ArrowLeft" || ev.key === "ArrowUp") {
    ev.preventDefault();
    switchTab("journey");
    const entries = document.querySelectorAll("#thought-timeline .thought-entry.clickable");
    if (!entries.length) return;
    const fwd = ev.key === "ArrowRight" || ev.key === "ArrowDown";
    let idx = selectedThoughtTurn === null ? (fwd ? -1 : entries.length) : entries.findIndex((el) => parseInt(el.dataset.turn, 10) === selectedThoughtTurn);
    idx = (idx + (fwd ? 1 : -1) + entries.length) % entries.length;
    showTurn(parseInt(entries[idx].dataset.frameTurn, 10), parseInt(entries[idx].dataset.turn, 10));
  }
});

// Keep map loading independent so a CDN/import failure cannot disable live frames.
bootMap();
