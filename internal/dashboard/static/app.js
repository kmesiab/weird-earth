import { Map, Marker, NavigationControl, Popup } from "https://unpkg.com/maplibre-gl@6.21.0/dist/maplibre-gl.mjs";

const $ = (id) => document.getElementById(id);
const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
const t = (ts) => new Date(ts).toLocaleTimeString();

// ---- map (MapLibre + OpenFreeMap Liberty, keyless) ----
// https://openfreemap.org/quick_start/ — style URL confirmed there.
// MapLibre 6 throws if WebGL2 is missing. That must not stop the SSE panels.
let map = null;
let mapReady = false;
let historyDirty = false;

const pathCoords = [];
const crumbs = [];
const historyPts = [];
let position = null;

// ---- thought timeline ----
const framesByTurn = {};   // turn -> base64 jpeg
const thoughts = [];       // {turn, text, ts, camera}
let selectedTurn = null;
let liveText = "";
let building = false;
const renderedTurns = new Set();
let userScrolled = false;

function scrollAtBottom() {
  const el = $("thought-timeline");
  return el.scrollHeight - el.scrollTop - el.clientHeight < 24;
}

function appendThoughtEntry(e) {
  const el = $("thought-timeline");
  const div = document.createElement("div");
  div.className = "thought-entry" + (selectedTurn === e.turn ? " active" : "");
  div.dataset.turn = e.turn;
  const ts = e.ts ? t(e.ts) : "";
  const pose = e.camera ? `${e.camera.Heading.toFixed(0)}° hdg` : "";
  div.innerHTML = `<div class="entry-meta"><span class="turn">t${e.turn}</span><span class="ts dim">${ts}</span><span class="pose dim">${pose}</span></div><div class="entry-text">${esc(e.text)}</div>`;
  div.onclick = () => showTurn(e.turn);
  el.appendChild(div);
  renderedTurns.add(e.turn);
  // auto-scroll to bottom for new thoughts unless the user is reading back
  if (scrollAtBottom()) el.scrollTop = el.scrollHeight;
}

function renderTimeline() {
  const el = $("thought-timeline");
  el.replaceChildren();
  renderedTurns.clear();
  // oldest first so newest sits at the bottom of the scroll feed
  for (const e of thoughts) appendThoughtEntry(e);
  el.scrollTop = el.scrollHeight;
}

function showTurn(turn) {
  const img = $("frame");
  const data = framesByTurn[turn];
  if (data) {
    img.classList.remove("fade-in");
    void img.offsetWidth; // reflow to retrigger transition
    img.src = "data:image/jpeg;base64," + data;
    img.classList.add("fade-in");
    img.style.display = "block";
    $("frame-empty").style.display = "none";
  }
  const entry = thoughts.find((e) => e.turn === turn);
  if (entry && entry.camera) {
    const c = entry.camera;
    $("frame-meta").textContent = `${c.Pano} · hdg ${c.Heading.toFixed(0)}° pitch ${c.Pitch.toFixed(0)}° fov ${c.FOV.toFixed(0)}° · ${c.Copyright || ""} (t${turn})`;
    $("pose").textContent = `${c.Pano} · ${c.Lat.toFixed(5)}, ${c.Lng.toFixed(5)} · hdg ${c.Heading.toFixed(0)}° · pitch ${c.Pitch.toFixed(0)}° · fov ${c.FOV.toFixed(0)}°`;
  }
  selectedTurn = turn;
  userScrolled = true;
  document.querySelectorAll("#thought-timeline .thought-entry").forEach((el) => {
    el.classList.toggle("active", parseInt(el.dataset.turn, 10) === turn);
    if (parseInt(el.dataset.turn, 10) === turn) el.scrollIntoView({ behavior: "smooth", block: "center" });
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
}
function bootMap() {
  try {
    map = new Map({
      container: "map",
      style: "https://tiles.openfreemap.org/styles/liberty",
      center: [139.7005, 35.6595], // lng, lat (Shibuya)
      zoom: 16,
    });
    map.addControl(new NavigationControl(), "top-left");
    map.on("load", onMapLoad);
  } catch (err) {
    console.error(err);
    mapUnavailable();
  }
}

function visit(lat, lng, _jump) {
  pathCoords.push([lng, lat]);
  crumbs.push(point(lng, lat));
  position = point(lng, lat);
  syncMap();
  if (!map) return;
  try { map.panTo([lng, lat], { animate: true }); }
  catch (err) { console.error(err); }
}
function anchorMarker(d) {
  if (!map) return;
  try {
    const marker = new Marker()
      .setLngLat([d.lng, d.lat])
      .setPopup(new Popup().setHTML(`<b>${esc(d.title)}</b><br>${esc((d.sha || "").slice(0, 12))}`))
      .addTo(map);
    if (d.title) marker.getElement().title = d.title;
  } catch (err) {
    console.error(err);
  }
}

// ---- handlers ----
const H = {
  camera(d) { $("pose").textContent = `${d.Pano} · ${d.Lat.toFixed(5)}, ${d.Lng.toFixed(5)} · hdg ${d.Heading.toFixed(0)}° · pitch ${d.Pitch.toFixed(0)}° · fov ${d.FOV.toFixed(0)}°`; },
  frame(d) {
    framesByTurn[d.turn] = d.image;
    const img = $("frame"); img.classList.remove("fade-in"); void img.offsetWidth; img.src = "data:image/jpeg;base64," + d.image; img.classList.add("fade-in"); img.style.display = "block"; $("frame-empty").style.display = "none";
    const c = d.camera; $("frame-meta").textContent = `${c.Pano} · hdg ${c.Heading.toFixed(0)}° pitch ${c.Pitch.toFixed(0)}° fov ${c.FOV.toFixed(0)}° · ${c.Copyright || ""}`;
    H.camera(c);
    selectedTurn = null;
    document.querySelectorAll("#thought-timeline .thought-entry").forEach((el) => el.classList.remove("active"));
  },
  thought(d) {
    const live = $("thought-live");
    if (d.start) { liveText = ""; building = true; live.textContent = ""; }
    if (d.delta) { liveText += d.delta; live.textContent = liveText; }
    if (d.reasoning) { liveText += d.reasoning; live.textContent = liveText; }
    if (d.final) {
      building = false;
      const text = d.text || liveText || "(no visible reasoning)";
      thoughts.push({ turn: d.turn, text, ts: d.ts, camera: d.camera });
      live.textContent = text;
      appendThoughtEntry({ turn: d.turn, text, ts: d.ts, camera: d.camera });
      if (selectedTurn === null) showTurn(d.turn);
    }
  },
  tool(d) {
    const args = Object.entries(d.args || {}).map(([k, v]) => `${k}=${JSON.stringify(v)}`).join(", ");
    $("tool").innerHTML = `<span class="verb">t${d.turn} ${esc(d.verb)}</span>(${esc(args)})\n${esc(d.result)}`;
  },
  visit(d) { visit(d.lat, d.lng, d.jump); },
  history(d) { // prior sessions, from long-term memory
    const before = historyPts.length;
    for (const v of d.visits || []) historyPts.push(point(v.lng, v.lat));
    if (historyPts.length !== before) historyDirty = true;
    syncMap();
    for (const a of d.anchors || []) H.anchor(a, a.ts);
    for (const n of d.notes || []) H.note(n, n.ts);
    renderTimeline();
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
  },
  note(d, ts) {
    const li = document.createElement("li");
    li.innerHTML = `<div class="ts">${t(ts)} · ${d.lat.toFixed(5)}, ${d.lng.toFixed(5)} · hdg ${d.heading.toFixed(0)}°</div>${esc(d.note)}`;
    $("notes").prepend(li);
  },
  anchor(d, ts) {
    anchorMarker(d);
    const li = document.createElement("li");
    const link = d.url && d.url.startsWith("http") ? `<a href="${esc(d.url)}" target="_blank">${esc(d.sha.slice(0, 12))}</a>` : `<span class="mono">${esc((d.sha || "").slice(0, 12))}</span>`;
    li.innerHTML = `<div class="ts">${t(ts)} · ⚓ ${link}</div><b>${esc(d.title)}</b>`;
    $("anchors").prepend(li);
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

try { bootMap(); } catch (err) { console.error("map boot failed", err); mapUnavailable(); }

// If the map dies asynchronously (e.g. no WebGL2), keep the rest of the console live.
if (map) map.on("error", (err) => { console.error("map error", err); mapUnavailable(); });
