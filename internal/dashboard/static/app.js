"use strict";
const $ = (id) => document.getElementById(id);
const esc = (s) => String(s ?? "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
const t = (ts) => new Date(ts).toLocaleTimeString();

// ---- map ----
const map = L.map("map", { zoomControl: true, attributionControl: true }).setView([35.6595, 139.7005], 16);
L.tileLayer("https://tile.openstreetmap.org/{z}/{x}/{y}.png", {
  maxZoom: 19, attribution: "&copy; OpenStreetMap contributors", className: "dark-tiles",
}).addTo(map);
const path = L.polyline([], { color: "#58a6ff", weight: 3, opacity: 0.85 }).addTo(map);
let me = null;
function visit(lat, lng, jump) {
  if (jump) path.addLatLng([lat, lng]); else path.addLatLng([lat, lng]);
  L.circleMarker([lat, lng], { radius: 4, color: "#58a6ff", fillColor: "#0d1117", fillOpacity: 1, weight: 2 }).addTo(map);
  if (!me) me = L.circleMarker([lat, lng], { radius: 7, color: "#ff7eb6", fillColor: "#ff7eb6", fillOpacity: 0.9 }).addTo(map);
  me.setLatLng([lat, lng]);
  map.panTo([lat, lng], { animate: true });
}

// ---- handlers ----
const H = {
  camera(d) { $("pose").textContent = `${d.Pano} · ${d.Lat.toFixed(5)}, ${d.Lng.toFixed(5)} · hdg ${d.Heading.toFixed(0)}° · pitch ${d.Pitch.toFixed(0)}° · fov ${d.FOV.toFixed(0)}°`; },
  frame(d) {
    const img = $("frame"); img.src = "data:image/jpeg;base64," + d.image; img.style.display = "block"; $("frame-empty").style.display = "none";
    const c = d.camera; $("frame-meta").textContent = `${c.Pano} · hdg ${c.Heading.toFixed(0)}° pitch ${c.Pitch.toFixed(0)}° fov ${c.FOV.toFixed(0)}° · ${c.Copyright || ""}`;
    H.camera(c);
  },
  thought(d) {
    const el = $("thought");
    if (d.start) { el.textContent = ""; }
    if (d.delta) { el.textContent += d.delta; }
    if (d.reasoning) { el.textContent += d.reasoning; }
    if (d.final) { el.textContent = d.text || el.textContent || "(no visible reasoning)"; }
  },
  tool(d) {
    const args = Object.entries(d.args || {}).map(([k, v]) => `${k}=${JSON.stringify(v)}`).join(", ");
    $("tool").innerHTML = `<span class="verb">t${d.turn} ${esc(d.verb)}</span>(${esc(args)})\n${esc(d.result)}`;
  },
  visit(d) { visit(d.lat, d.lng, d.jump); },
  history(d) { // prior sessions, from long-term memory
    for (const v of d.visits || []) L.circleMarker([v.lat, v.lng], { radius: 3, color: "#6e7681", weight: 1, fillOpacity: 0.6 }).addTo(map);
    for (const a of d.anchors || []) H.anchor(a, a.ts);
    for (const n of d.notes || []) H.note(n, n.ts);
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
    L.marker([d.lat, d.lng], { title: d.title }).addTo(map).bindPopup(`<b>${esc(d.title)}</b><br>${esc((d.sha || "").slice(0, 12))}`);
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

const es = new EventSource("/events");
es.onopen = () => { $("status").textContent = "live"; $("status").className = "pill on"; };
es.onerror = () => { $("status").textContent = "reconnecting…"; $("status").className = "pill off"; };
for (const kind of Object.keys(H)) {
  es.addEventListener(kind, (m) => { const e = JSON.parse(m.data); H[kind](e.data, e.ts); });
}
