const $ = (id) => document.getElementById(id);
const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
const t = (ts) => new Date(ts).toLocaleTimeString();
const td = (ts) => new Date(ts).toLocaleString();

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

// ---- journey + log ----
const framesByTurn = {};   // turn -> base64 jpeg
const thoughts = [];       // {turn, text, ts, camera, sceneId}
const journey = [];        // {type: thought|visit|note|anchor, ts, ...} chronological
const logs = [];           // anchor entries for the Captain's log tab, newest first
let selectedTurn = null;
let latestFrameTurn = null;
const sentences = new Intl.Segmenter("en", { granularity: "sentence" });
const narration = {
  thought: { text: "", offset: 0, pending: "", shown: "" },
  reasoning: { text: "", offset: 0, pending: "", shown: "" },
};
let narrationTimer;
let narrationPaused = false;

function collectNarration(kind, event) {
  const stream = narration[kind];
  const active = $("narration-source").value === kind;
  if (event.start) {
    stream.text = "";
    stream.offset = 0;
  }
  if (event.delta) stream.text += event.delta;
  if (event.final && event.text && event.text !== "(no public field note)") stream.text = event.text;
  const rest = stream.text.slice(stream.offset);
  for (const { segment, index } of sentences.segment(rest)) {
    // The final segment may still grow as more tokens arrive.
    if (!event.final && index + segment.length === rest.length) break;
    if (segment.trim()) {
      stream.pending = segment.trim();
      if (active) showNarration();
    }
    stream.offset += segment.length;
  }
}

function showNarration() {
  const stream = narration[$("narration-source").value];
  if (!liveMode || !stream?.pending || narrationPaused || narrationTimer) return;
  const line = $("narration-text");
  stream.shown = stream.pending;
  line.textContent = stream.shown;
  line.scrollTop = 0;
  if (!matchMedia("(prefers-reduced-motion: reduce)").matches) {
    line.animate([{ opacity: 0.4 }, { opacity: 1 }], { duration: 240 });
  }
  const dwell = Math.max(4000, stream.pending.split(/\s+/).length * 300);
  stream.pending = "";
  narrationTimer = setTimeout(() => {
    narrationTimer = undefined;
    showNarration();
  }, dwell);
}

function resetNarration() {
  clearTimeout(narrationTimer);
  narrationTimer = undefined;
  const source = $("narration-source").value;
  $("narration-text").hidden = !source;
  $("narration-pause").disabled = !source || !liveMode;
  const waiting = source === "reasoning" ? "Waiting for model thoughts…" : "Waiting for a field note…";
  $("narration-text").textContent = liveMode
    ? (narration[source]?.shown || waiting)
    : (thoughts.find((entry) => entry.turn === selectedTurn)?.text || "No field note for this turn.");
  if (liveMode) showNarration();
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
    return `<div class="entry-meta"><span class="turn">t${e.turn}</span>${ts}<span class="pose dim">${pose}${sceneTag}</span></div><div class="entry-text">${esc(e.text)}</div>`;
  }
  if (e.type === "visit") {
    return `<div class="entry-meta"><span class="type visit">move${e.jump ? " (jump)" : ""}</span>${ts}<span class="pose dim">${esc(e.pano || "")} · ${e.lat.toFixed(5)}, ${e.lng.toFixed(5)}</span></div>`;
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
    const div = document.createElement("div");
    div.className = "thought-entry" + (e.type === "thought" ? " clickable" : "") + (selectedTurn === e.turn && e.type === "thought" ? " active" : "");
    if (e.type === "thought") div.dataset.turn = e.turn;
    div.innerHTML = journeyEntryHTML(e);
    if (e.type === "thought") div.onclick = () => { switchTab("live"); showTurn(e.turn); };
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

function returnToLive() {
  liveMode = true;
  selectedTurn = null;
  const last = thoughts.length ? thoughts[thoughts.length - 1] : null;
  if (latestFrameTurn !== null) loadFrame(latestFrameTurn);
  if (last?.camera) {
    const c = last.camera;
    $("frame-meta").textContent = `${c.Pano} · hdg ${c.Heading.toFixed(0)}° pitch ${c.Pitch.toFixed(0)}° fov ${c.FOV.toFixed(0)}° · ${c.Copyright || ""} (live)`;
    $("pose").textContent = `${c.Pano} · ${c.Lat.toFixed(5)}, ${c.Lng.toFixed(5)} · hdg ${c.Heading.toFixed(0)}° · pitch ${c.Pitch.toFixed(0)}° · fov ${c.FOV.toFixed(0)}°`;
  }
  document.querySelectorAll("#thought-timeline .thought-entry").forEach((el) => el.classList.remove("active"));
  $("btn-return-live").style.display = "none";
  resetNarration();
}

function showTurn(turn) {
  liveMode = false;
  loadFrame(turn);
  const entry = thoughts.find((e) => e.turn === turn);
  if (entry && entry.camera) {
    const c = entry.camera;
    $("frame-meta").textContent = `${c.Pano} · hdg ${c.Heading.toFixed(0)}° pitch ${c.Pitch.toFixed(0)}° fov ${c.FOV.toFixed(0)}° · ${c.Copyright || ""} (t${turn})`;
    $("pose").textContent = `${c.Pano} · ${c.Lat.toFixed(5)}, ${c.Lng.toFixed(5)} · hdg ${c.Heading.toFixed(0)}° · pitch ${c.Pitch.toFixed(0)}° · fov ${c.FOV.toFixed(0)}°`;
    if (map) map.flyTo({ center: [c.Lng, c.Lat], zoom: Math.max(map.getZoom(), 15), duration: 500 });
  }
  selectedTurn = turn;
  resetNarration();
  $("btn-return-live").style.display = "inline-block";
  document.querySelectorAll("#thought-timeline .thought-entry").forEach((el) => {
    const active = parseInt(el.dataset.turn, 10) === turn;
    el.classList.toggle("active", active);
    if (active) el.scrollIntoView({ behavior: "smooth", block: "center" });
  });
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
function mapUnavailable() {
  map = null;
  mapReady = false;
  const el = $("map");
  el.replaceChildren();
  el.classList.add("map-unavailable");
  el.textContent = "Map unavailable — this browser has no WebGL2. The rest of the console is still live.";
}
function syncMap() {
  if (!mapReady || !map) return;
  map.getSource("path").setData(pathData());
  map.getSource("crumbs").setData(fc(crumbs));
  if (historyDirty) {
    map.getSource("history-pts").setData(fc(historyPts));
    historyDirty = false;
  }
  map.getSource("position").setData(position ? fc([position]) : fc([]));
}
function onMapLoad() {
  if (!map) return;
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
  mapReady = true;
  if (historyPts.length) historyDirty = true;
  syncMap();
  map.resize();
  if (position) map.jumpTo({ center: position.geometry.coordinates });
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
    map.on("error", (err) => { console.error("map error", err); mapUnavailable(); });
  } catch (err) {
    console.error(err);
    mapUnavailable();
  }
}

function visit(lat, lng, jump) {
  pathCoords.push([lng, lat]);
  crumbs.push(point(lng, lat));
  position = point(lng, lat);
  syncMap();
  if (!mapReady || !map) return;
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
    $("pose").textContent = `${d.Pano} · ${d.Lat.toFixed(5)}, ${d.Lng.toFixed(5)} · hdg ${d.Heading.toFixed(0)}° · pitch ${d.Pitch.toFixed(0)}° · fov ${d.FOV.toFixed(0)}°`;
  },
  frame(d) {
    framesByTurn[d.turn] = d.image;
    latestFrameTurn = d.turn;
    currentTurn = d.turn;
    updateSessionBadge();
    if (liveMode) {
      loadFrame(d.turn);
      const c = d.camera;
      $("frame-meta").textContent = `${c.Pano} · hdg ${c.Heading.toFixed(0)}° pitch ${c.Pitch.toFixed(0)}° fov ${c.FOV.toFixed(0)}° · ${c.Copyright || ""}`;
      H.camera(c);
      selectedTurn = null;
      $("btn-return-live").style.display = "none";
      document.querySelectorAll("#thought-timeline .thought-entry").forEach((el) => el.classList.remove("active"));
    }
  },
  thought(d, ts) {
    collectNarration("thought", d);
    if (d.final) {
      collectNarration("reasoning", { final: true });
      const text = d.text || narration.thought.text || "(no public field note)";
      narration.thought.text = "";
      narration.thought.offset = 0;
      const entry = { turn: d.turn, text, ts: d.ts || ts, camera: d.camera, sceneId: d.scene };
      thoughts.push(entry);
      journey.push({ type: "thought", ...entry });
      currentTurn = d.turn;
      updateSessionBadge();
      renderJourney();
      if (liveMode && selectedTurn === null && d.camera) {
        const c = d.camera;
        $("frame-meta").textContent = `${c.Pano} · hdg ${c.Heading.toFixed(0)}° pitch ${c.Pitch.toFixed(0)}° fov ${c.FOV.toFixed(0)}° · ${c.Copyright || ""} (live)`;
        $("pose").textContent = `${c.Pano} · ${c.Lat.toFixed(5)}, ${c.Lng.toFixed(5)} · hdg ${c.Heading.toFixed(0)}° · pitch ${c.Pitch.toFixed(0)}° · fov ${c.FOV.toFixed(0)}°`;
      }
    }
  },
  reasoning(d) {
    collectNarration("reasoning", d);
    if (d.delta) $("reasoning-live").textContent = narration.reasoning.text;
  },
  tool(d, ts) {
    const verb = d.verb.replaceAll("_", " ");
    $("live-action").textContent = `${verb.charAt(0).toUpperCase()}${verb.slice(1)} · turn ${d.turn}`;
    journey.push({ type: "tool", ts, turn: d.turn, verb: d.verb, args: d.args, result: d.result });
    renderJourney();
  },
  visit(d, ts) {
    visit(d.lat, d.lng, d.jump);
    journey.push({ type: "visit", ts: d.ts || ts || Date.now(), pano: d.pano, lat: d.lat, lng: d.lng, jump: d.jump });
    renderJourney();
  },
  history(d) {
    const before = historyPts.length;
    for (const v of d.visits || []) historyPts.push(point(v.lng, v.lat));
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
      <div class="chips">${flags}${nouns}${objs}</div>`;
    $("scenes").prepend(div);
    while ($("scenes").children.length > 6) $("scenes").lastChild.remove();
    // link this scene to the most recent thought at the same turn
    const idx = thoughts.findIndex((e) => e.turn === d.turn && e.sceneId == null);
    if (idx >= 0) thoughts[idx].sceneId = d.id;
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
$("narration-source").onchange = resetNarration;
$("narration-pause").onclick = () => {
  narrationPaused = !narrationPaused;
  $("narration-pause").setAttribute("aria-pressed", String(narrationPaused));
  if (!narrationPaused) showNarration();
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
  if (ev.target.tagName === "INPUT" || ev.target.tagName === "TEXTAREA") return;
  if (ev.key === "ArrowRight" || ev.key === "ArrowDown" || ev.key === "ArrowLeft" || ev.key === "ArrowUp") {
    ev.preventDefault();
    switchTab("journey");
    const entries = document.querySelectorAll("#thought-timeline .thought-entry.clickable");
    if (!entries.length) return;
    const fwd = ev.key === "ArrowRight" || ev.key === "ArrowDown";
    let idx = selectedTurn === null ? (fwd ? -1 : entries.length) : entries.findIndex((el) => parseInt(el.dataset.turn, 10) === selectedTurn);
    idx = (idx + (fwd ? 1 : -1) + entries.length) % entries.length;
    showTurn(parseInt(entries[idx].dataset.turn, 10));
  } else if (ev.key === "Escape") {
    returnToLive();
    switchTab("live");
  }
});

// Keep map loading independent so a CDN/import failure cannot disable live frames.
bootMap();
