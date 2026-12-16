// pagecheck runs the page's own app.js against a running Gitbox web
// server, in a small stand-in for a browser's DOM, and checks what it
// draws (PLAN 16.3, 16.4). It is not a browser: layout, fonts, colours
// and focus rings are not checked here. Node's standard library only.
//
// Environment: GITBOX_BASE (http address), GITBOX_COOKIE (name=value),
// GITBOX_ASSETS (the assets directory), SCENARIO. It prints one JSON
// object: {"failures": [...], "seen": [...]}.

import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";

const base = process.env.GITBOX_BASE;
const cookie = process.env.GITBOX_COOKIE;
const assets = process.env.GITBOX_ASSETS;
const scenario = process.env.SCENARIO;
const failures = [];
const seen = [];

// ---- A small DOM: enough for app.js, checked by what it draws. ----

class Node {
  constructor() { this.childNodes = []; this.parentNode = null; }
  remove() {
    if (!this.parentNode) return;
    const a = this.parentNode.childNodes;
    a.splice(a.indexOf(this), 1);
    this.parentNode = null;
  }
}

class Text extends Node {
  constructor(t) { super(); this.nodeType = 3; this.data = String(t); }
  get textContent() { return this.data; }
  set textContent(v) { this.data = String(v); }
}

const kebab = (k) => k.replace(/[A-Z]/g, (c) => "-" + c.toLowerCase());

class Element extends Node {
  constructor(tag) {
    super();
    this.nodeType = 1;
    this.tagName = tag.toUpperCase();
    this.attrs = new Map();
    this.listeners = {};
    this._value = "";
    this.checked = false;
    this.indeterminate = false;
    const self = this;
    this.dataset = new Proxy({}, {
      get: (_, k) => self.getAttribute("data-" + kebab(String(k))) ?? undefined,
      set: (_, k, v) => { self.setAttribute("data-" + kebab(String(k)), v); return true; },
    });
    this.classList = {
      contains: (c) => self.className.split(/\s+/).includes(c),
      add: (c) => { if (!self.classList.contains(c)) self.className = (self.className + " " + c).trim(); },
      remove: (c) => { self.className = self.className.split(/\s+/).filter((x) => x && x !== c).join(" "); },
      toggle: (c, force) => {
        const on = force === undefined ? !self.classList.contains(c) : force;
        if (on) self.classList.add(c); else self.classList.remove(c);
        return on;
      },
    };
  }
  get id() { return this.getAttribute("id") || ""; }
  get className() { return this.getAttribute("class") || ""; }
  set className(v) { this.setAttribute("class", v); }
  setAttribute(k, v) {
    k = k.toLowerCase();
    this.attrs.set(k, String(v));
    if (k === "checked") this.checked = true;
    if (k === "value") this._value = String(v);
  }
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  get hidden() { return this.attrs.has("hidden"); }
  set hidden(v) { if (v) this.attrs.set("hidden", ""); else this.attrs.delete("hidden"); }
  get disabled() { return this.attrs.has("disabled"); }
  set disabled(v) { if (v) this.attrs.set("disabled", ""); else this.attrs.delete("disabled"); }
  get value() {
    if (this.tagName === "SELECT" && !this._value) {
      const o = this.querySelector("option");
      return o ? o.getAttribute("value") : "";
    }
    return this._value;
  }
  set value(v) { this._value = String(v); }
  get options() { return this.querySelectorAll("option"); }
  get children() { return this.childNodes.filter((n) => n.nodeType === 1); }
  get textContent() { return this.childNodes.map((c) => c.textContent).join(""); }
  set textContent(v) { this.replaceChildren(); if (String(v) !== "") this.append(new Text(v)); }
  set innerHTML(_) { failures.push("the page set innerHTML"); }
  append(...ns) {
    for (let n of ns) {
      if (!(n instanceof Node)) n = new Text(n);
      if (n.isFragment) {
        for (const c of [...n.childNodes]) this.append(c);
        continue;
      }
      n.remove();
      n.parentNode = this;
      this.childNodes.push(n);
    }
  }
  replaceChildren(...ns) {
    for (const c of this.childNodes) c.parentNode = null;
    this.childNodes = [];
    this.append(...ns);
  }
  replaceWith(n) {
    const p = this.parentNode;
    n.remove();
    p.childNodes[p.childNodes.indexOf(this)] = n;
    n.parentNode = p;
    this.parentNode = null;
  }
  addEventListener(t, f) { (this.listeners[t] ||= []).push(f); }
  set onclick(f) { this._onclick = f; }
  get onclick() { return this._onclick; }
  dispatch(type) {
    const ev = { type, target: this, preventDefault() {} };
    for (const f of this.listeners[type] || []) f.call(this, ev);
    if (type === "click" && this._onclick) this._onclick(ev);
  }
  click() {
    if (this.disabled) throw new Error("clicked a disabled " + this.tagName + ": " + this.textContent);
    if (this.tagName === "INPUT" && (this.getAttribute("type") === "checkbox" || this.getAttribute("type") === "radio")) {
      this.checked = this.getAttribute("type") === "radio" ? true : !this.checked;
      this.dispatch("change");
    }
    this.dispatch("click");
  }
  focus() { doc.activeElement = this; }
  querySelectorAll(sel) {
    const out = [];
    const walk = (n) => {
      for (const c of n.childNodes) {
        if (c.nodeType !== 1) continue;
        if (matches(c, sel)) out.push(c);
        walk(c);
      }
    };
    walk(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

// Selectors: tag, #id, .class, [attr], [attr="v"], comma lists and the
// descendant space.
function compound(el, s) {
  if (s === "*") return true;
  const re = /^([a-z0-9]+)?((?:#[\w-]+|\.[\w-]+|\[[\w-]+(?:="[^"]*")?\])*)$/i;
  const m = re.exec(s);
  if (!m) throw new Error("selector not handled: " + s);
  if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
  for (const part of m[2].match(/#[\w-]+|\.[\w-]+|\[[^\]]+\]/g) || []) {
    if (part[0] === "#" && el.id !== part.slice(1)) return false;
    if (part[0] === "." && !el.classList.contains(part.slice(1))) return false;
    if (part[0] === "[") {
      const [k, v] = part.slice(1, -1).split("=");
      if (!el.hasAttribute(k)) return false;
      if (v !== undefined && el.getAttribute(k) !== JSON.parse(v)) return false;
    }
  }
  return true;
}
function matches(el, sel) {
  return sel.split(",").some((one) => {
    const parts = one.trim().split(/\s+/);
    if (!compound(el, parts[parts.length - 1])) return false;
    let i = parts.length - 2;
    for (let p = el.parentNode; p && i >= 0; p = p.parentNode) {
      if (p.nodeType === 1 && compound(p, parts[i])) i--;
    }
    return i < 0;
  });
}

// parse reads the body of index.html: tags, attributes and text.
function parse(html, into) {
  html = html.replace(/<!--[\s\S]*?-->/g, "");
  const voids = new Set(["meta", "link", "input", "br", "img"]);
  let cur = into;
  const re = /<\/?([a-z0-9]+)([^>]*)>|([^<]+)/gi;
  let m;
  while ((m = re.exec(html))) {
    if (m[3] !== undefined) {
      if (m[3].trim()) cur.append(new Text(m[3]));
      continue;
    }
    const tag = m[1].toLowerCase();
    if (m[0][1] === "/") {
      cur = cur.parentNode || cur;
      continue;
    }
    const e = new Element(tag);
    for (const a of m[2].matchAll(/([\w-]+)(?:="([^"]*)")?/g)) e.setAttribute(a[1], a[2] ?? "");
    cur.append(e);
    if (!voids.has(tag)) cur = e;
  }
}

const doc = {
  activeElement: null,
  body: new Element("body"),
  createElement: (t) => new Element(t),
  createTextNode: (t) => new Text(t),
  createDocumentFragment: () => { const f = new Element("fragment"); f.isFragment = true; return f; },
  getElementById: (id) => doc.body.querySelector("#" + id),
  querySelector: (s) => doc.body.querySelector(s),
  querySelectorAll: (s) => doc.body.querySelectorAll(s),
};
const html = fs.readFileSync(path.join(assets, "index.html"), "utf8");
parse(html.slice(html.indexOf("<body>") + 6, html.indexOf("</body>")), doc.body);

const winListeners = {};
let hash = "";
const loc = {
  assigned: "",
  get hash() { return hash; },
  set hash(v) {
    v = v.startsWith("#") ? v : "#" + v;
    if (v === hash) return;
    hash = v;
    setTimeout(() => (winListeners.hashchange || []).forEach((f) => f({})), 0);
  },
  assign(u) { this.assigned = u; },
};
const clip = [];

// fetch goes to the real server, with the cookie a browser would send
// and, for a POST, the page's own Origin.
let inflight = 0;
async function pageFetch(p, opt = {}) {
  const headers = { ...(opt.headers || {}), Cookie: cookie };
  if (opt.method === "POST") headers.Origin = base;
  inflight++;
  try {
    return await fetch(base + p, { ...opt, headers });
  } finally {
    inflight--;
  }
}

// EventSource over fetch: the real /api/events stream, parsed.
class FakeEventSource {
  constructor(p) {
    this.readyState = 0;
    this.listeners = {};
    this.ctl = new AbortController();
    FakeEventSource.last = this;
    this.run(p);
  }
  addEventListener(k, f) { (this.listeners[k] ||= []).push(f); }
  close() { this.readyState = 2; this.ctl.abort(); }
  async run(p) {
    try {
      const res = await fetch(base + p, { headers: { Cookie: cookie }, signal: this.ctl.signal });
      if (!res.ok) throw new Error("events: " + res.status);
      this.readyState = 1;
      if (this.onopen) this.onopen({});
      const dec = new TextDecoder();
      let buf = "";
      for await (const chunk of res.body) {
        buf += dec.decode(chunk, { stream: true });
        let i;
        while ((i = buf.indexOf("\n\n")) >= 0) {
          const block = buf.slice(0, i);
          buf = buf.slice(i + 2);
          let kind = "message";
          let data = "";
          for (const line of block.split("\n")) {
            if (line.startsWith("event: ")) kind = line.slice(7);
            if (line.startsWith("data: ")) data += line.slice(6);
          }
          if (data) for (const f of this.listeners[kind] || []) f({ data });
        }
      }
    } catch (e) {
      if (this.readyState === 2) return;
    }
    this.readyState = 2;
    if (this.onerror) this.onerror({});
  }
}
FakeEventSource.CLOSED = 2;

const win = {
  document: doc, location: loc, navigator: { clipboard: { writeText: async (t) => { clip.push(t); } } },
  fetch: pageFetch, EventSource: FakeEventSource, console,
  setTimeout, clearTimeout, setInterval, clearInterval, Date, Promise, JSON, Math, Set, Map, Array, Object, String, Number, Error, encodeURIComponent, isNaN,
  addEventListener: (k, f) => { (winListeners[k] ||= []).push(f); },
  Node,
};
win.window = win;
const ctx = vm.createContext(win);

// ---- Helpers for the scenarios. ----

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function settle() {
  let quiet = 0;
  for (let i = 0; i < 400 && quiet < 3; i++) {
    await sleep(15);
    quiet = inflight === 0 ? quiet + 1 : 0;
  }
}
function visible(e) {
  for (let p = e; p; p = p.parentNode) if (p.nodeType === 1 && p.hidden) return false;
  return true;
}
function shown(root = doc.body) {
  const out = [];
  const walk = (n) => {
    for (const c of n.childNodes) {
      if (c.nodeType === 3) out.push(c.data);
      else if (!c.hidden && c.tagName !== "NOSCRIPT") walk(c);
    }
  };
  walk(root);
  return out.join(" ").replace(/\s+/g, " ").trim();
}
const expect = (ok, msg) => { if (!ok) failures.push(scenario + ": " + msg); };
function buttonNamed(text, root = doc.body) {
  const bs = root.querySelectorAll("button").filter((b) => visible(b) && b.textContent.trim() === text);
  return bs[0] || null;
}
async function press(text) {
  const b = buttonNamed(text);
  if (!b) {
    failures.push(scenario + ": no visible button \"" + text + "\"; the page shows: " + shown().slice(0, 600));
    return false;
  }
  b.click();
  await settle();
  return true;
}
const has = (s) => shown().includes(s);

// audit runs after every step: what any view must hold (spec §5, §6).
function audit(step) {
  const text = shown();
  seen.push(step + ": " + text.slice(0, 2000));
  const bad = text.match(/\bundefined\b|\bNaN\b|\[object [A-Za-z]+\]|\bnull\b|Invalid Date/);
  if (bad) failures.push(step + ": the page shows \"" + bad[0] + "\"");
  const ban = text.match(/\bSubmit\b|\bOK\b/) || text.match(/click here|something went wrong|lorem ipsum|John Doe/i);
  if (ban) failures.push(step + ": banned wording \"" + ban[0] + "\" (spec §5)");
  const all = doc.body.querySelectorAll("*");
  const ids = new Map();
  for (const e of all) {
    if (e.hasAttribute("style")) failures.push(step + ": a style attribute on " + e.tagName + " (the CSP forbids it)");
    if (e.id) {
      if (ids.has(e.id)) failures.push(step + ": two elements have id " + e.id);
      ids.set(e.id, e);
    }
  }
  for (const e of all.filter(visible)) {
    if (e.tagName === "BUTTON" && !e.textContent.trim() && !e.getAttribute("aria-label")) failures.push(step + ": a button with no name");
    if (["INPUT", "SELECT", "TEXTAREA"].includes(e.tagName)) {
      let named = !!e.getAttribute("aria-label") || (e.id && doc.body.querySelectorAll("label").some((l) => l.getAttribute("for") === e.id));
      for (let p = e.parentNode; p && !named; p = p.parentNode) if (p.tagName === "LABEL") named = true;
      if (!named) failures.push(step + ": a " + e.tagName.toLowerCase() + " with no label");
    }
    if (e.tagName === "A" && !(e.getAttribute("href") || "").startsWith("#")) failures.push(step + ": a link out of the page: " + e.getAttribute("href"));
  }
  if (doc.body.querySelectorAll("main").length !== 1) failures.push(step + ": not exactly one main landmark");
  if (!doc.body.querySelectorAll("h1, h2").some(visible)) failures.push(step + ": no heading");
}

async function go(h) {
  loc.hash = h;
  await sleep(5);
  await settle();
}

// ---- Scenarios. ----

const scenarios = {
  // The workbench, a checkpoint, undo, activity, inspector, ending.
  async workbench() {
    expect(doc.getElementById("ledger").hidden === false, "the ledger bar is hidden");
    expect(doc.getElementById("isolation").textContent === "Isolated · bwrap", "beginner ledger: " + doc.getElementById("isolation").textContent);
    expect(doc.body.querySelectorAll("li.file").length === 3, "three files listed");
    expect(has("Nothing has been lost."), "no recovery strip");
    expect(!buttonNamed("Discard snapshot"), "a beginner sees Discard snapshot");
    expect(doc.body.querySelectorAll(".dl.add").length === 1 && doc.body.querySelectorAll(".dl.del").length === 1, "the diff's lines");
    expect(buttonNamed("Save checkpoint") && buttonNamed("Save checkpoint").className === "primary", "Save checkpoint is not the primary action");
    audit("workbench");
    // Choosing no files disables saving and undoing.
    doc.getElementById("pick-all").click();
    await settle();
    expect(buttonNamed("Save checkpoint").disabled && buttonNamed("Undo changes").disabled, "nothing chosen, yet Save or Undo is enabled");
    expect(has("0 of 3 files chosen"), "the count of chosen files");
    doc.getElementById("pick-all").click();
    await settle();
    // One file's diff.
    doc.body.querySelectorAll("li.file button.open")[0].click();
    await settle();
    expect(doc.body.querySelector("#pane h2").textContent === "a.go", "the diff names the file shown");
    audit("one file");
    // Save: review, then run.
    await press("Save checkpoint");
    expect(has("Save a checkpoint") && has("It will save 3 files"), "the review of a checkpoint");
    expect(doc.getElementById("review-msg").value === "Update a.go", "the suggested message");
    audit("review");
    const yes = doc.body.querySelectorAll("#pane button").find((b) => b.textContent === "Save checkpoint");
    yes.click();
    await settle();
    expect(has("Save a checkpoint: done") && has("Saved checkpoint 01234567."), "the result of a checkpoint");
    audit("result");
    await press("Back to changes");
    // Undo: a danger review; going back runs nothing.
    await press("Undo changes");
    expect(doc.body.querySelector(".danger-review") && has("This undoes every change"), "the undo review is not marked as danger");
    audit("undo review");
    await press("Go back");
    // The recovery strip's snapshot.
    await press("Review changes");
    expect(has("Recovery snapshot 20270105-abc") && has("Restore into a new folder"), "the snapshot page");
    expect(!buttonNamed("Delete this snapshot for good"), "a beginner can delete a snapshot");
    await press("Restore into a new folder");
    expect(has("/tmp/restored-20270105-abc"), "where the snapshot was restored");
    audit("snapshot");
    // Activity.
    await go("#activity");
    expect(has("REMOTE · PUBLISHED") && has("LOCAL · REVERSIBLE"), "reversibility labels");
    expect(has("main (current)") && has("↑2 ↓0"), "the work areas");
    expect(has("1 line of the activity log could not be read and is left out."), "unreadable lines are not counted");
    audit("activity");
    await press("Remote");
    expect(!has("LOCAL · REVERSIBLE") && has("REMOTE · PUBLISHED"), "the Remote filter");
    await press("All");
    // Inspector.
    await go("#inspector");
    expect(has("Inspect technical details") && has("1 of 2 protections are enforced") && has("0 sandboxes taken apart"), "the beginner's inspector");
    await press("Re-run security check");
    expect(has("user namespaces"), "the host check's lines");
    await press("Copy report");
    expect(clip.some((c) => c.includes("NOT ENFORCED  memory limit")), "the copied report");
    audit("inspector");
    // The level, from the ledger: words change, the sandbox does not.
    const sel = doc.getElementById("level");
    sel.value = "expert";
    sel.dispatch("change");
    await settle();
    await sleep(100);
    await settle();
    await go("#workbench");
    expect(buttonNamed("Commit") && buttonNamed("Pull"), "expert labels");
    expect(doc.getElementById("isolation").textContent.startsWith("bwrap · strict · 1/2 enforced"), "expert ledger: " + doc.getElementById("isolation").textContent);
    expect(buttonNamed("Discard snapshot"), "an expert does not see Discard snapshot");
    await press("Commit");
    expect(has("Git command: git commit"), "the command preview at expert");
    audit("expert review");
    await press("Go back");
    // Ending.
    await press("End session");
    expect(has("3 files have changes not in a checkpoint") && has("2 checkpoints on main are not uploaded"), "Beat 1 lists what is unsaved");
    audit("end, beat 1");
    const go2 = doc.body.querySelectorAll("main button").find((b) => b.textContent === "End session");
    go2.click();
    await settle();
    expect(has("PENDING"), "Beat 2 shows PENDING steps");
    audit("end, beat 2");
    for (let i = 0; i < 60 && !has("Gitbox has stopped answering"); i++) await sleep(100);
    expect(has("DONE") && has("Gitbox has stopped answering") && has("PENDING"), "only what the page saw is DONE");
    audit("ended");
  },

  async blocked() {
    expect(doc.getElementById("ledger").hidden, "the ledger shows behind a blocked preflight");
    expect(has("PREFLIGHT") && has("FAIL") && has("bwrap is missing."), "the blocked preflight");
    expect(!buttonNamed("Continue to the workbench"), "a blocked preflight offers to continue");
    audit("blocked");
    doc.body.querySelectorAll("input").find((i) => i.getAttribute("value") === "advanced").click();
    await press("Keep this level");
    expect(has("Gitbox will use the advanced level."), "the level was not kept");
    await press("Check this computer again");
    expect(has("user namespaces"), "the check again");
    audit("blocked, checked");
  },

  async choose() {
    expect(has("PREFLIGHT") && has("PASS") && has("NOT ENFORCED"), "the preflight checklist");
    audit("choose");
    doc.body.querySelectorAll("input").find((i) => i.getAttribute("value") === "advanced").click();
    await press("Continue to the workbench");
    expect(buttonNamed("Commit") && doc.getElementById("isolation").textContent === "bwrap · strict profile · 1/2 protections", "advanced after choosing: " + doc.getElementById("isolation").textContent);
    audit("chosen");
  },

  async extremes() {
    expect(doc.body.querySelectorAll("li.file").length === 150, "150 files listed: " + doc.body.querySelectorAll("li.file").length);
    expect(doc.body.querySelectorAll(".st-U").length === 1 && has("Stopped part-way through combining another branch"), "the conflict state");
    const long = doc.body.querySelectorAll("li.file .dir").map((d) => d.textContent).find((t) => t.includes("…"));
    expect(long && long.length === 44, "a long path is cut in the middle: " + long);
    audit("150 files");
    await go("#activity");
    expect(shown().includes("x".repeat(300)), "a 500-character commit subject");
    audit("long subject");
  },

  async clean() {
    expect(has("No changes since the last checkpoint"), "the clean summary");
    const up = buttonNamed("Upload 2 checkpoints");
    expect(up && up.className === "primary", "Upload 2 checkpoints is not the primary action");
    expect(!doc.getElementById("msg"), "a message box with nothing to save");
    audit("clean");
    await press("Upload 2 checkpoints");
    expect(has("This reaches GitHub"), "the upload review says it reaches GitHub");
    audit("upload review");
  },

  async teardown() {
    expect(has("1 sandbox not fully taken apart."), "the ledger does not say a sandbox was left");
    audit("teardown, workbench");
    await go("#inspector");
    expect(has("1 sandbox taken apart so far in this session; 1 not fully"), "the beginner's summary of teardowns");
    expect(has("NOT FULLY TAKEN APART") && has("FAILED remove the session directory") && has("device or resource busy") && has("(3 tries)"), "the failed step");
    audit("teardown, inspector");
  },

  async signin() {
    expect(has("Sign in to GitHub on your phone, not on this computer") && has("ABCD-1234") && /Expires in 1[34]:\d\d/.test(shown()), "the device sign-in");
    await press("Copy code");
    expect(clip.includes("ABCD-1234"), "the code was not copied");
    audit("signin");
  },
};

process.on("unhandledRejection", (e) => failures.push(scenario + ": unhandled: " + (e && e.stack ? e.stack : JSON.stringify(e))));
try {
  vm.runInContext(fs.readFileSync(path.join(assets, "app.js"), "utf8"), ctx, { filename: "app.js" });
  await sleep(10);
  await settle();
  await sleep(50);
  await settle();
  await scenarios[scenario]();
} catch (e) {
  failures.push(scenario + ": " + (e && e.stack ? e.stack : String(e)));
}
if (FakeEventSource.last) FakeEventSource.last.close();
process.stdout.write(JSON.stringify({ failures, seen }) + "\n");
process.exit(0);
