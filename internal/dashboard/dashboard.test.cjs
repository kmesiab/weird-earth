const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");

const source = fs.readFileSync(path.join(__dirname, "static/app.js"), "utf8");

function narrationContext() {
  const helpers = source.slice(source.indexOf("const stripToolCall"), source.indexOf("// ---- session state"));
  const narration = source.slice(source.indexOf("const sentences ="), source.indexOf("function sessionElapsed"));
  const context = vm.createContext({
    Intl, clearTimeout, setTimeout,
    liveMode: true,
    $: () => ({ hidden: false }),
  });
  vm.runInContext(`${helpers}\n${narration}\nnarrationPaused = true;`, context);
  return context;
}

function collect(context, event) {
  context.event = event;
  vm.runInContext("collectNarration(event)", context);
}

function queued(context) {
  return Array.from(vm.runInContext("narration.queue", context));
}

test("final text preserves streaming offsets with leading whitespace", () => {
  const context = narrationContext();
  const text = "\n\nA shop. A sign.";
  collect(context, { start: true });
  collect(context, { delta: text });
  collect(context, { final: true, text });
  assert.deepEqual(queued(context), ["A shop.", "A sign."]);
});

test("streamed tool calls are held back at every chunk boundary", () => {
  const text = `A shop. search_address("St. Peter's Square")`;
  for (let split = 1; split < text.length; split++) {
    const context = narrationContext();
    collect(context, { start: true });
    collect(context, { delta: text.slice(0, split) });
    collect(context, { delta: text.slice(split) });
    assert.ok(queued(context).every((sentence) => !sentence.includes("search_address")), `split ${split}`);
    collect(context, { final: true, text });
    assert.deepEqual(queued(context), ["A shop."], `split ${split}`);
  }
});

test("replayable Journey entries expose their field notes", () => {
  const entry = { type: "thought", turn: 3, text: "A shop on the corner." };
  const timeline = { replaceChildren() {}, appendChild(node) { this.entry = node; } };
  const context = vm.createContext({
    journey: [entry],
    selectedThoughtTurn: null,
    journeyMatches: () => true,
    frameTurnForThought: () => 2,
    journeyEntryHTML: () => "",
    scrollAtBottom: () => false,
    $: (id) => id === "thought-timeline" ? timeline : { value: "" },
    document: { createElement: () => ({
      dataset: {},
      setAttribute(name, value) { this[name] = value; },
    }) },
  });
  vm.runInContext(source.slice(source.indexOf("function renderJourney()"), source.indexOf("function renderLog()")) + "\nrenderJourney();", context);
  assert.match(timeline.entry["aria-label"], /A shop on the corner\./);
});

test("responsive map visibility updates aria-expanded", () => {
  let narrow = false;
  let onChange;
  const toggle = { setAttribute(name, value) { this[name] = value; } };
  const mapWindow = { hidden: false, style: {} };
  const context = vm.createContext({
    $: (id) => id === "btn-map-toggle" ? toggle : mapWindow,
    getComputedStyle: () => ({ display: mapWindow.style.display || (narrow ? "none" : "block"), visibility: "visible" }),
    matchMedia: () => ({ addEventListener: (_, listener) => { onChange = listener; } }),
    requestAnimationFrame: () => {},
  });
  vm.runInContext(source.slice(source.indexOf('const mapToggle ='), source.indexOf("renderFrameStrip();", source.indexOf('const mapToggle ='))), context);
  assert.equal(toggle["aria-expanded"], "true");
  narrow = true;
  onChange();
  assert.equal(toggle["aria-expanded"], "false");
  toggle.onclick();
  assert.equal(toggle["aria-expanded"], "true");
  narrow = false;
  onChange();
  assert.equal(toggle["aria-expanded"], "true");
  toggle.onclick();
  onChange();
  assert.equal(toggle["aria-expanded"], "false");
});

test("map failure moves route steps outside the image overlay", () => {
  const steps = { classList: { add(name) { this.name = name; } } };
  const map = { classList: { add() {} }, replaceChildren() {} };
  const actions = {};
  const scene = { insertBefore(node, before) { this.node = node; this.before = before; } };
  let rendered = false;
  const context = vm.createContext({
    map: {}, mapReady: true,
    $: (id) => ({ map, "walk-steps": steps, "p-view": scene })[id],
    document: { querySelector: () => actions },
    renderWalkStepsUI: () => { rendered = true; },
  });
  vm.runInContext(source.slice(source.indexOf("function mapUnavailable()"), source.indexOf("function syncMap()")) + "\nmapUnavailable();", context);
  assert.equal(scene.node, steps);
  assert.equal(scene.before, actions);
  assert.equal(steps.classList.name, "walk-steps-fallback");
  assert.equal(rendered, true);
});
