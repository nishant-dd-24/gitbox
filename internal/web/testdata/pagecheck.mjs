// pagecheck runs the page's own scripts against a running Gitbox web
// server, in a small stand-in for a browser's DOM, and checks what it
// draws (PLAN 16.3, 16.4), including the contrast of every piece of text
// as the stylesheet paints it. It is not a browser: layout, fonts and
// focus rings are not checked here. Node's standard library only.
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

// ---- A small DOM: enough for the page, checked by what it draws. ----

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
  getAttributeNames() { return [...this.attrs.keys()]; }
  insertBefore(n, ref) {
    n.remove();
    const at = ref ? this.childNodes.indexOf(ref) : this.childNodes.length;
    if (at < 0) throw new Error("insertBefore: not a child");
    n.parentNode = this;
    this.childNodes.splice(at, 0, n);
  }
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
  get content() { return this; } // of a template
  get firstElementChild() { return this.children[0] || null; }
  cloneNode() {
    const e = new Element(this.tagName);
    for (const [k, v] of this.attrs) e.setAttribute(k, v);
    for (const c of this.childNodes) e.append(c.nodeType === 3 ? new Text(c.data) : c.cloneNode());
    return e;
  }
  dispatch(type, more = {}) {
    const ev = { type, target: this, currentTarget: this, preventDefault() {}, ...more };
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
    if (!voids.has(tag) && !m[0].endsWith("/>")) cur = e;
  }
}

const doc = {
  documentElement: new Element("html"),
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
  reload() { this.reloads = (this.reloads || 0) + 1; },
};
const clip = [];

// fetch goes to the real server, with the cookie a browser would send
// and, for a POST, the page's own Origin.
let inflight = 0;
let dead = false; // Gitbox does not answer
let fast = false; // waits of a second and more are cut to a twentieth
let answer = null; // answers some requests in the place of Gitbox
const says = (v, status = 200) => new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });
let state = null; // what the page was told last: is it a student's?
async function pageFetch(p, opt = {}) {
  if (dead) throw new TypeError("Failed to fetch");
  const instead = answer && await answer(p, opt);
  if (instead) return instead;
  const headers = { ...(opt.headers || {}), Cookie: cookie };
  if (opt.method === "POST") headers.Origin = base;
  inflight++;
  try {
    const r = await fetch(base + p, { ...opt, headers });
    if (p === "/api/state" && r.ok) state = await r.clone().json();
    return r;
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
  setTimeout: (f, ms) => setTimeout(f, fast && ms >= 1000 ? ms / 20 : ms), clearTimeout, AbortController, setInterval, clearInterval, Date, Promise, JSON, Math, Set, Map, Array, Object, String, Number, Error, encodeURIComponent, isNaN,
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
  // A student does not know what a terminal is (UX-23).
  const managed = !!(state && state.trusted && state.trusted.managed);
  if (managed && /terminal/i.test(shown())) failures.push(scenario + ": " + step + ": the page speaks of a terminal");
  // Nor what Git calls things (F-07; the list is that of words_test.go). The
  // Details may, and so may what is behind "Details", and names of files.
  if (managed && state.plain && hash !== "#details") {
    const skip = (n) => n.tagName === "DETAILS" || n.tagName === "TEXTAREA" || n.id === "ledger" || /\b(name|dir|mono|path|commit|t|n|f)\b/.test(n.className || "") || (n.hidden === true);
    const read = (n) => n.childNodes.map((c) => (c.nodeType === 3 ? c.data : skip(c) ? "" : read(c))).join(" ");
    const said = read(doc.body).replace(/"Create Git Repository"|its own Git menu/gi, "").replace(/(I pressed |Press |pressed )Create repository|(All|Only select) repositories/g, "").replace(/Visual Studio has a Git menu/g, "");
    const w = said.match(/.{0,60}\b(git|origin\/\S*|HEAD|staged|tracked|untracked|diff|hunks?|revert(ed)?|reset|amend(ed)?|commit(s|ted)?|snapshots?|sandbox(es)?|repositor(y|ies)|workspaces?|merg(e|es|ed|ing)|conflicts?|branch(es)?|fetch(ed)?|push(ed)?|pull|rebase|abort|recovery strip)\b.{0,60}/i);
    if (w) failures.push(scenario + ": " + step + ": Git's words on a student's page: \"" + w[0].trim() + "\"");
  }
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
  const heads = doc.body.querySelectorAll("h1, h2, h3, h4, h5, h6").filter(visible);
  if (heads.filter((h) => h.tagName === "H1").length !== 1) failures.push(step + ": " + heads.filter((h) => h.tagName === "H1").length + " visible h1 headings, not one");
  for (let i = 1; i < heads.length; i++) {
    if (Number(heads[i].tagName[1]) > Number(heads[i - 1].tagName[1]) + 1) failures.push(step + ": heading levels skip from " + heads[i - 1].tagName + " to " + heads[i].tagName);
  }
  for (const n of doc.body.querySelectorAll("nav, aside").filter(visible)) {
    if (!n.getAttribute("aria-label") && !n.getAttribute("aria-labelledby")) failures.push(step + ": a " + n.tagName.toLowerCase() + " landmark with no name");
  }
  contrast(step);
  keyboard(step);
}

// ---- Contrast: what the stylesheet paints each piece of text with. ----
//
// A small cascade over app.css and tokens.css: selectors with the
// descendant and child combinators, classes, ids, attributes and the
// pseudo-classes the stylesheet uses (:hover, :disabled, :checked,
// :not(), :has(), and :focus-visible for the element given as focused,
// none when checking text), with specificity and source order. Every piece of text is
// checked with each element above it hovered in turn and at a wide and
// a narrow width and in both themes, so none of them can hide a pair. The
// colour is inherited, the background is the nearest painted one, and
// a link the stylesheet does not colour gets the browser's own blue,
// which is a failure in itself. WCAG AA for body text: 4.5:1.

function cssRules(text, media, out) {
  text = text.replace(/\/\*[\s\S]*?\*\//g, "");
  let i = 0;
  while (i < text.length) {
    const open = text.indexOf("{", i);
    if (open < 0) break;
    const prelude = text.slice(i, open).trim();
    let depth = 1, j = open + 1;
    for (; j < text.length && depth > 0; j++) {
      if (text[j] === "{") depth++;
      else if (text[j] === "}") depth--;
    }
    const body = text.slice(open + 1, j - 1);
    i = j;
    if (prelude.startsWith("@media")) cssRules(body, prelude, out);
    else if (prelude.startsWith("@")) continue;
    else {
      const decls = {};
      for (const d of body.split(";")) {
        const k = d.indexOf(":");
        if (k > 0) decls[d.slice(0, k).trim()] = d.slice(k + 1).trim();
      }
      out.push({ selectors: splitTop(prelude, ",").map((x) => parseSelector(x.trim())), decls, media, order: out.length });
    }
  }
  return out;
}
function splitTop(s, ch) {
  const out = [];
  let depth = 0, cur = "";
  for (const c of s) {
    if (c === "(") depth++;
    if (c === ")") depth--;
    if (c === ch && depth === 0) { out.push(cur); cur = ""; } else cur += c;
  }
  out.push(cur);
  return out;
}
// parseSelector gives compounds from left to right, each with the
// combinator that joins it to the one before.
function parseSelector(sel) {
  const parts = [];
  let comb = " ", i = 0;
  sel = sel.replace(/\s*>\s*/g, " > ");
  for (const tok of splitTop(sel, " ").filter(Boolean)) {
    if (tok === ">") { comb = ">"; continue; }
    parts.push({ comb, c: parseCompound(tok) });
    comb = " ";
    i++;
  }
  return { parts, spec: parts.reduce((a, p) => add(a, p.c.spec), [0, 0, 0]) };
}
const add = (a, b) => [a[0] + b[0], a[1] + b[1], a[2] + b[2]];
const more = (a, b) => (a[0] - b[0]) || (a[1] - b[1]) || (a[2] - b[2]);
function parseCompound(s) {
  const c = { tag: null, tests: [], spec: [0, 0, 0] };
  let m = /^(\*|[a-z][a-z0-9]*)/i.exec(s);
  if (m) {
    if (m[1] !== "*") { c.tag = m[1].toUpperCase(); c.spec = add(c.spec, [0, 0, 1]); }
    s = s.slice(m[0].length);
  }
  while (s) {
    if ((m = /^#([\w-]+)/.exec(s))) { const v = m[1]; c.tests.push((e) => e.id === v); c.spec = add(c.spec, [1, 0, 0]); }
    else if ((m = /^\.([\w-]+)/.exec(s))) { const v = m[1]; c.tests.push((e) => e.classList.contains(v)); c.spec = add(c.spec, [0, 1, 0]); }
    else if ((m = /^\[([\w-]+)(?:="([^"]*)")?\]/.exec(s))) {
      const k = m[1], v = m[2];
      c.tests.push((e) => e.hasAttribute(k) && (v === undefined || e.getAttribute(k) === v));
      c.spec = add(c.spec, [0, 1, 0]);
    } else if ((m = /^::placeholder/.exec(s))) c.tests.push(() => false); // browsercheck.mjs measures it
    else if ((m = /^::/.exec(s))) throw new Error("pseudo-element in the stylesheet, not handled: " + s);
    else if ((m = /^:([\w-]+)/.exec(s))) {
      const name = m[1];
      let arg = null, len = m[0].length;
      if (s[len] === "(") {
        let depth = 0, j = len;
        for (; j < s.length; j++) { if (s[j] === "(") depth++; if (s[j] === ")" && --depth === 0) break; }
        arg = s.slice(len + 1, j);
        len = j + 1;
      }
      m = [s.slice(0, len)];
      if (name === "hover") { c.tests.push((e, x) => x.hovered.has(e)); c.spec = add(c.spec, [0, 1, 0]); }
      else if (name === "disabled") { c.tests.push((e) => e.disabled); c.spec = add(c.spec, [0, 1, 0]); }
      else if (name === "checked") { c.tests.push((e) => e.checked); c.spec = add(c.spec, [0, 1, 0]); }
      else if (name === "focus-visible" || name === "focus") { c.tests.push((e, x) => x.focused === e); c.spec = add(c.spec, [0, 1, 0]); }
      else if (name === "empty") { c.tests.push((e) => !e.childNodes.length); c.spec = add(c.spec, [0, 1, 0]); }
      else if (name === "first-child") { c.tests.push((e) => !!e.parentNode && e.parentNode.children[0] === e); c.spec = add(c.spec, [0, 1, 0]); }
      else if (name === "nth-child") c.tests.push(() => false); // only of outlines, which hold no text
      else if (name === "active") { c.tests.push((e, x) => x.hovered.has(e)); c.spec = add(c.spec, [0, 1, 0]); }
      else if (name === "is") {
        const inner = splitTop(arg, ",").map((x) => parseSelector(x.trim()));
        c.tests.push((e, x) => inner.some((s) => matchSel(e, s, x)));
        c.spec = add(c.spec, inner[0].spec);
      } else if (name === "not") {
        const inner = parseSelector(arg);
        c.tests.push((e, x) => !matchSel(e, inner, x));
        c.spec = add(c.spec, inner.spec);
      } else if (name === "has") {
        const own = arg.startsWith(">"), inner = parseSelector(arg.replace(/^>\s*/, ""));
        c.tests.push((e, x) => (own ? e.children : e.querySelectorAll("*")).some((d) => matchSel(d, inner, x)));
        c.spec = add(c.spec, inner.spec);
      } else throw new Error("pseudo-class not handled: :" + name);
    } else throw new Error("selector not handled: " + s);
    s = s.slice(m[0].length);
  }
  return c;
}
let htmlEl = null;
const up = (e) => (e === doc.body ? htmlEl : e === htmlEl ? null : e.parentNode);
function matchCompound(e, c, x) {
  return e && e.nodeType === 1 && (!c.tag || e.tagName === c.tag) && c.tests.every((t) => t(e, x));
}
function matchSel(e, sel, x, k = sel.parts.length - 1) {
  if (!matchCompound(e, sel.parts[k].c, x)) return false;
  if (k === 0) return true;
  if (sel.parts[k].comb === ">") return matchSel(up(e), sel, x, k - 1);
  for (let a = up(e); a; a = up(a)) if (matchSel(a, sel, x, k - 1)) return true;
  return false;
}
let styles = null, tokens = null, theme = "light";
function loadStyles() {
  tokens = new Map();
  const t = fs.readFileSync(path.join(assets, "tokens.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  const root = /:root\s*\{([^}]*)\}/.exec(t)[1];
  for (const m of root.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) tokens.set(m[1], m[2].trim());
  styles = cssRules(fs.readFileSync(path.join(assets, "app.css"), "utf8"), null, []);
  htmlEl = new Element("html");
}
function value(e, prop, x) {
  let best = null;
  for (const r of styles) {
    if (!(prop in r.decls)) continue;
    if (r.media && !(x.narrow && /max-width/.test(r.media))) continue;
    for (const sel of r.selectors) {
      if (!matchSel(e, sel, x)) continue;
      if (!best || more(sel.spec, best.spec) > 0 || (more(sel.spec, best.spec) === 0 && r.order > best.order)) best = { spec: sel.spec, order: r.order, v: r.decls[prop] };
    }
  }
  return best && best.v;
}
function token(v) {
  const m = /^var\((--[\w-]+)\)$/.exec(v);
  if (!m || !tokens.has(m[1])) return null;
  const both = /^light-dark\((#[0-9a-f]{6}), (#[0-9a-f]{6})\)$/i.exec(tokens.get(m[1]));
  const hex = both ? both[theme === "light" ? 1 : 2] : tokens.get(m[1]);
  return /^#[0-9a-f]{6}$/i.test(hex) ? { name: m[1], hex } : null;
}
function inkOf(e, x) {
  for (let a = e; a; a = up(a)) {
    const v = value(a, "color", x);
    if (v && v !== "inherit") return token(v) || { name: "untokened " + v };
    if (a.tagName === "A") return { name: "the browser's link blue", hex: "#0000EE", ua: true };
  }
  return { name: "the browser's default black", hex: "#000000", ua: true };
}
function paperOf(e, x) {
  for (let a = e; a; a = up(a)) {
    const v = value(a, "background", x);
    if (v && v !== "none" && v !== "transparent") return token(v) || { name: "untokened " + v };
  }
  return { name: "the browser's default white", hex: "#FFFFFF", ua: true };
}
function lum(hex) {
  const ch = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  return 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
}
function ratio(a, b) {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}
const contrastSeen = new Map();
let contrastChecked = 0;
function sig(e) {
  const parts = [];
  for (let a = e; a; a = up(a)) {
    const at = [...a.attrs].filter(([k]) => /^(id|class|disabled|aria-pressed|aria-current|data-pane|type)$/.test(k)).map(([k, v]) => k + "=" + v).join(",");
    const checked = a.checked ? "+checked" : "";
    const has = a.querySelector && a.querySelectorAll("input").some((i) => i.checked) ? "+has" : "";
    parts.push(a.tagName + "[" + at + "]" + checked + has);
  }
  return parts.join("<");
}
// keyboard checks that everything the page answers a click on can be
// reached and used from the keyboard (a native control, no positive
// tabindex), and that each such control, focused, has the focus line,
// which no other rule may take away or draw as a shadow.
const focusable = (e) => (e.tagName === "A" && e.hasAttribute("href")) || ["BUTTON", "INPUT", "SELECT", "TEXTAREA", "SUMMARY"].includes(e.tagName);
const ringSeen = new Set();
function keyboard(step, sink = failures) {
  if (!styles) loadStyles();
  for (const e of doc.body.querySelectorAll("*").filter(visible)) {
    const ti = e.getAttribute("tabindex");
    if (ti !== null && Number(ti) > 0) sink.push(step + ": a positive tabindex on " + e.tagName.toLowerCase());
    if ((e._onclick || (e.listeners.click || []).length) && !focusable(e)) sink.push(step + ": a " + e.tagName.toLowerCase() + " answers clicks but cannot be reached from the keyboard: " + e.textContent.slice(0, 40));
    if (!focusable(e) || e.disabled || (e.tagName === "INPUT" && e.getAttribute("type") === "hidden")) continue;
    const key = sig(e);
    if (ringSeen.has(key)) continue;
    ringSeen.add(key);
    for (const narrow of [false, true]) {
      const x = { narrow, hovered: new Set(), focused: e };
      const outline = value(e, "outline", x);
      if (!outline || !/^var\(--focus-width\) solid var\(--accent-primary\)$/.test(outline)) sink.push(step + ": " + e.tagName.toLowerCase() + " \"" + e.textContent.trim().slice(0, 30) + "\" shows no focus line when focused (outline: " + outline + ")" + (narrow ? ", narrow" : ""));
    }
  }
}

function contrast(step, sink = failures) {
  if (!styles) loadStyles();
  const walk = (n) => {
    for (const c of n.childNodes) {
      if (c.nodeType === 3) {
        if (!c.data.trim()) continue;
        const e = n;
        const key = sig(e);
        if (contrastSeen.has(key)) continue;
        contrastSeen.set(key, true);
        contrastChecked++;
        const chain = [];
        for (let a = e; a; a = up(a)) chain.push(a);
        for (const [narrow, th] of [[false, "light"], [true, "light"], [false, "dark"], [true, "dark"]]) {
          theme = th;
          for (let h = -1; h < chain.length; h++) {
            const x = { narrow, hovered: new Set(h < 0 ? [] : chain.slice(h)) };
            const ink = inkOf(e, x), paper = paperOf(e, x);
            const where = (h < 0 ? "" : ", " + chain[h].tagName.toLowerCase() + (chain[h].className ? "." + chain[h].className.split(/\s+/).join(".") : "") + " hovered") + (narrow ? ", narrow" : "") + ", " + theme;
            if (ink.ua || paper.ua || !ink.hex || !paper.hex) {
              sink.push(step + ": \"" + c.data.trim().slice(0, 40) + "\" is drawn in " + ink.name + " on " + paper.name + where);
              continue;
            }
            const r = ratio(ink.hex, paper.hex);
            if (r < 4.5) sink.push(step + ": \"" + c.data.trim().slice(0, 40) + "\" is " + ink.name + " on " + paper.name + " at " + r.toFixed(2) + ":1" + where);
          }
        }
      } else if (c.nodeType === 1 && !c.hidden && c.tagName !== "NOSCRIPT" && c.tagName !== "OPTION" && !c.classList.contains("visually-hidden")) walk(c);
    }
  };
  walk(doc.body);
}

async function go(h) {
  loc.hash = h;
  await sleep(5);
  await settle();
}

// ---- Scenarios. ----

const headline = () => (doc.getElementById("headline") || { textContent: "" }).textContent;
const mainAct = () => doc.body.querySelectorAll("main button.primary").filter(visible).map((b) => b.textContent.trim()).join("|");
const facts = () => shown(doc.getElementById("where"));
const rowNamed = (name) => doc.body.querySelectorAll("button.row").find((b) => b.querySelector(".n").textContent === name);
async function until(what, f, ms = 3000) {
  for (let t = 0; t < ms; t += 50) {
    if (f()) return settle();
    await sleep(50);
  }
  expect(false, what + "; the page shows: " + shown().slice(0, 700));
}

const scenarios = {
  // Opening the project: with nothing to do it is the next step.
  async opens() {
    expect(mainAct() === "Open in Visual Studio" && buttonNamed("Show the folder"), "the next step: " + headline() + ", " + mainAct());
    expect(doc.body.querySelectorAll(".openers").length === 0, "the same buttons twice");
    audit("nothing to do");
    await press("Open in Visual Studio");
    expect(headline() === "Which one do you want to open?" && has("Import & Export.sln") && has("in tools"), "the choice: " + shown().slice(0, 600));
    expect(doc.activeElement && doc.activeElement.id === "headline", "the keyboard is not at the question");
    audit("which one");
    await press("Open none");
    expect(mainAct() === "Open in Visual Studio" && doc.activeElement.id === "headline", "back from the choice: " + headline());
    await press("Open in Visual Studio");
    await press("Import & Export.sln");
    expect(has("Visual Studio is starting.") || has("Visual Studio is starting") && has("It can take a minute until you see its window."), "what was done: " + shown().slice(0, 600));
    expect(mainAct() === "Open in Visual Studio", "after opening: " + headline());
    audit("starting");
    await press("Show the folder");
    expect(has("The folder is open") && !has("Visual Studio is starting"), "the folder: " + shown().slice(0, 600));
    audit("the folder");
  },
  // Another program's history in the folder: one press, also after a failure.
  async repair() {
    expect(headline() === "Saving is paused" && mainAct() === "Repair the folder" && has("2 checkpoints of its own, the newest from today at") && has("deletes nothing"), "paused: " + shown().slice(0, 600));
    audit("paused");
    await press("Repair the folder");
    expect(has("Another program is using that history right now.") && mainAct() === "Repair the folder", "in use: " + shown().slice(0, 600));
    audit("in use");
    await press("Repair the folder");
    expect(has("The folder is repaired.") && has("set-aside") && headline() === "You changed 3 files since your last checkpoint" && !has("Another program is using"), "repaired: " + shown().slice(0, 700));
    audit("repaired");
  },
  // Without Visual Studio the folder is the main button; it can fail.
  async opensFolder() {
    expect(mainAct() === "Show the folder" && !has("Open in Visual Studio"), "the next step: " + mainAct());
    await press("Show the folder");
    expect(has("The folder did not open.") && has("Your files are as they were.") && mainAct() === "Show the folder", "the failure: " + shown().slice(0, 600));
    audit("no folder");
  },
  // Work, a checkpoint and its way back, undoing, History, Details, the end.
  async workbench() {
    expect(doc.getElementById("ledger").hidden === false, "the ledger bar is hidden");
    expect(doc.getElementById("isolation").textContent === "Isolated · bwrap", "beginner ledger: " + doc.getElementById("isolation").textContent);
    expect(headline() === "You changed 3 files since your last checkpoint" && mainAct() === "Save checkpoint", "the task: " + headline() + ", " + mainAct());
    expect(doc.title === "3 files to save, hello", "the window's title: " + doc.title);
    expect(doc.body.querySelectorAll("button.row").length === 3 && rowNamed("a.go").textContent.includes("1 place"), "three rows, with the places counted: " + shown(doc.getElementById("changes")));
    expect(facts().includes("3 files are in no checkpoint yet") && facts().includes("2 checkpoints to upload") && facts().includes("On main"), "the facts: " + facts());
    expect(has("Nothing has been lost."), "no recovery strip");
    expect(!buttonNamed("Discard snapshot"), "a beginner sees Discard snapshot");
    audit("workbench");
    // Leaving everything out disables saving, and says why.
    await press("Leave something out");
    for (const c of doc.body.querySelectorAll("#changes input")) c.click();
    await settle();
    expect(buttonNamed("Save checkpoint").disabled && has("Choose at least one file below."), "nothing chosen, yet Save is enabled");
    audit("nothing chosen");
    await press("Choose everything again");
    expect(!buttonNamed("Save checkpoint").disabled && !doc.body.querySelector("#changes input"), "everything chosen again");
    // A row opens in place, and the list is one stop for the keyboard.
    rowNamed("a.go").click();
    await settle();
    expect(doc.body.querySelectorAll(".dl.add").length === 1 && doc.body.querySelectorAll(".dl.del").length === 1, "the diff's lines");
    const ed = doc.body.querySelector("#changes .edit-cmd code");
    expect(ed && ed.textContent === "gitbox edit --config '/home/n/my config.json' octo/hello -- a.go", "the command that edits the file: " + (ed && ed.textContent));
    expect(rowNamed("a.go").getAttribute("aria-expanded") === "true", "an open row does not say so");
    const stops = () => doc.body.querySelectorAll("button.row").filter((b) => b.getAttribute("tabindex") === "0").length;
    rowNamed("a.go").focus();
    rowNamed("a.go").dispatch("keydown", { key: "ArrowDown" });
    expect(doc.activeElement === rowNamed("new.txt") && stops() === 1, "the arrow does not move to the next row");
    audit("one row open");
    rowNamed("a.go").click();
    // One press saves, with a message of Gitbox's if there is none.
    await press("Save checkpoint");
    expect(has("Saved “Update a.go” as 01234567") && buttonNamed("Undo") && !doc.getElementById("review-msg"), "the result of a checkpoint: " + shown().slice(0, 600));
    audit("saved");
    await press("Undo");
    expect(has("Took back “Update a.go”. Its changes are among your files again.") && doc.getElementById("msg").value === "Update a.go" && !buttonNamed("Undo"), "taking it back: " + shown().slice(0, 600));
    audit("taken back");
    doc.getElementById("msg").value = "Second try"; doc.getElementById("msg").dispatch("input");
    doc.getElementById("msg").dispatch("keydown", { key: "Enter", ctrlKey: true });
    await settle();
    expect(has("Saved “Second try”") && doc.getElementById("msg").value === "", "Ctrl+Enter does not save");
    // Undoing asks which, and going back undoes nothing.
    await press("Undo changes");
    expect(headline() === "Undo which changes?" && buttonNamed("Undo changes to 3 files").className === "danger filled" && has("Files that are new since then are deleted."), "the question before undoing: " + shown().slice(0, 600));
    audit("undo, the question");
    doc.body.querySelectorAll("#changes input")[1].click();
    await settle();
    expect(buttonNamed("Undo changes to 2 files"), "the button names the number");
    await press("Keep my changes");
    expect(mainAct() === "Save checkpoint" && !doc.body.querySelector("#changes input"), "back at the work");
    // The recovery strip's snapshot.
    await press("Review changes");
    await until("the snapshot page", () => has("Recovery snapshot 20270105-abc") && has("Restore into a new folder"));
    expect(!buttonNamed("Delete this snapshot for good"), "a beginner can delete a snapshot");
    await press("Restore into a new folder");
    expect(has("/tmp/restored-20270105-abc"), "where the snapshot was restored");
    audit("snapshot");
    await press("Back to the list");
    // History: one list by day; a checkpoint and that it was saved are one.
    expect(doc.title === "History, hello" && has("REMOTE · PUBLISHED") && has("LOCAL · REVERSIBLE"), "reversibility labels");
    expect(has("main (current)") && has("↑2 ↓0"), "the work areas");
    expect(has("1 line of the activity log could not be read and is left out."), "unreadable lines are not counted");
    audit("history");
    await press("Only checkpoints");
    expect(!has("REMOTE · PUBLISHED") && has("Old work"), "only the checkpoints");
    await press("Everything");
    // Details.
    await go("#details");
    expect(doc.title === "Details, hello" && has("Inspect technical details") && has("1 of 2 protections are enforced") && has("0 sandboxes taken apart"), "a beginner's details");
    await press("Re-run security check");
    expect(has("user namespaces"), "the host check's lines");
    await press("Copy a report");
    expect(clip.some((c) => c.includes("NOT ENFORCED  memory limit")) && buttonNamed("Copied"), "the copied report");
    audit("details");
    // Help is at the same place in every view, and Escape closes it.
    await press("Help");
    expect(doc.getElementById("help").getAttribute("aria-expanded") === "true" && has("What is a checkpoint?") && has("What does combining do?") && !has("Who can see my backup?") && doc.activeElement.id === "help-h", "help: " + shown(doc.getElementById("help-box")));
    audit("help");
    await go("#work");
    expect(has("What is a checkpoint?"), "help closes by itself");
    for (const f of winListeners.keydown) f({ key: "Escape", preventDefault() {} });
    expect(!has("What is a checkpoint?") && doc.activeElement.id === "help", "Escape does not close help");
    // The first stop leads to what is to do.
    doc.getElementById("skip").click();
    expect(doc.activeElement.id === "msg", "the first stop leads to " + doc.activeElement.id);
    // The old addresses lead to the new places.
    for (const [old, now] of [["#activity", "nav-history"], ["#inspector", "nav-details"], ["#workbench", "nav-work"]]) {
      await go(old);
      expect(doc.getElementById(now).getAttribute("aria-current") === "page", old + " does not lead to " + now);
    }
    // The level, from the ledger: words change, the sandbox does not.
    const sel = doc.getElementById("level");
    sel.value = "expert";
    sel.dispatch("change");
    await settle();
    await sleep(100);
    await settle();
    await go("#work");
    expect(buttonNamed("Commit") && buttonNamed("Pull") && buttonNamed("Discard changes"), "expert labels");
    expect(doc.getElementById("isolation").textContent.startsWith("bwrap · strict · 1/2 enforced"), "expert ledger: " + doc.getElementById("isolation").textContent);
    expect(buttonNamed("Discard snapshot"), "an expert does not see Discard snapshot");
    await press("Commit");
    expect(has("Git command: git commit") && has("It will save 3 files") && doc.getElementById("review-msg").value === "Update a.go", "the command preview at expert");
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
    expect(!has("another tab"), "the tab that ended the session is told another tab did");
    audit("end, beat 2");
    for (let i = 0; i < 60 && !has("Gitbox has stopped answering"); i++) await sleep(100);
    expect(has("DONE") && has("Gitbox has stopped answering") && has("PENDING"), "only what the page saw is DONE");
    audit("ended");
  },

  async blocked() {
    expect(doc.getElementById("ledger").hidden, "the ledger shows behind a blocked preflight");
    expect(has("PREFLIGHT") && has("FAIL") && has("bwrap is missing."), "the blocked preflight");
    expect(!buttonNamed("Continue to the project"), "a blocked preflight offers to continue");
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
    await press("Continue to the project");
    expect(buttonNamed("Commit") && doc.getElementById("isolation").textContent === "bwrap · strict profile · 1/2 protections", "advanced after choosing: " + doc.getElementById("isolation").textContent);
    audit("chosen");
  },

  async extremes() {
    expect(doc.body.querySelectorAll("button.row").length === 40 && buttonNamed("Show 110 more"), "40 of 150 rows: " + doc.body.querySelectorAll("button.row").length);
    expect(headline() === "Stopped part-way through combining another branch" && !mainAct(), "the conflict state: " + headline());
    audit("40 rows");
    await press("Show 110 more");
    expect(doc.body.querySelectorAll("button.row").length === 150 && rowNamed("both.go").textContent.includes("Two versions") && doc.activeElement === doc.body.querySelectorAll("button.row")[40], "all 150");
    audit("150 rows");
    await go("#history");
    expect(!shown().includes("x".repeat(200)), "a message of 500 characters takes the whole view");
    const line = doc.body.querySelectorAll(".event button").find((b) => b.textContent.includes("x".repeat(100)));
    expect(line && line.getAttribute("aria-expanded") === "false", "the long line does not open");
    line.click();
    await settle();
    expect(shown().includes("x".repeat(500)), "a message of 500 characters in full");
    audit("long subject");
  },

  async clean() {
    expect(headline() === "2 checkpoints are not uploaded yet" && mainAct() === "Upload 2 checkpoints", "nothing to save, two to upload: " + headline());
    expect(!doc.getElementById("msg") && doc.getElementById("changes").hidden, "a message box with nothing to save");
    expect(facts().includes("Everything is in a checkpoint"), "the facts: " + facts());
    audit("clean");
    await press("Upload 2 checkpoints");
    expect(has("Uploaded 2 checkpoints; GitHub now has main at bbbbbbbb."), "the result of the upload: " + shown().slice(0, 500));
    audit("uploaded");
  },

  async branch() {
    expect(headline() === "This is not on GitHub yet" && has("contact-form") && !has("up to date"), "a branch that GitHub does not have: " + shown().slice(0, 400));
    expect(mainAct() === "Upload it", "uploading is not the main thing: " + mainAct());
    audit("new branch");
    await press("End session");
    for (let i = 0; i < 40 && !buttonNamed("Keep working"); i++) await sleep(50);
    expect(has("The branch contact-form is not uploaded.") && has("It stays in the workspace") && !has("Nothing is unsaved"), "the end names the branch");
    audit("new branch, end");
  },

  async teardown() {
    expect(has("1 sandbox not fully taken apart."), "the ledger does not say a sandbox was left");
    audit("teardown, Work");
    await go("#details");
    expect(has("1 sandbox taken apart so far in this session; 1 not fully"), "the beginner's summary of teardowns");
    expect(has("NOT FULLY TAKEN APART") && has("FAILED remove the session directory") && has("device or resource busy") && has("(3 tries)"), "the failed step");
    audit("teardown, details");
    // Another tab ends the session: this one hears it on the stream.
    const { csrf } = await (await fetch(base + "/api/session", { headers: { Cookie: cookie } })).json();
    const res = await fetch(base + "/api/end", { method: "POST", headers: { Cookie: cookie, Origin: base, "Content-Type": "application/json", "X-Gitbox-CSRF": csrf }, body: JSON.stringify({ confirm: true }) });
    expect(res.ok, "the other tab's end was refused: " + res.status);
    for (let i = 0; i < 40 && !has("Ending the session"); i++) await sleep(50);
    expect(has("it was ended from another tab or the terminal"), "a tab that did not end the session is told who did");
    audit("ended elsewhere");
  },

  // A Managed session on Windows has no sandbox: no view speaks of one,
  // but for the facts and the report, which say that there is none.
  async managed() {
    const speaks = () => /sandbox/i.test(shown());
    // Nothing is asked before the work (UX-18).
    expect(!has("PREFLIGHT") && !has("How much should Gitbox show?") && buttonNamed("Save checkpoint") && doc.body.querySelectorAll("button.row").length === 3, "the first page is not the work: " + shown().slice(0, 400));
    expect(doc.getElementById("mode").hidden, "the level is still in the bar");
    for (const v of ["#work", "#history", "#details"]) {
      await go(v);
      expect(doc.getElementById("mode").hidden, v + ": the bar names the mode");
      expect(!speaks(), "a sandbox in " + v);
      audit("managed, " + v);
    }
    expect(has("How Gitbox works here") && has("C:\\") && has("Third fact."), "what Details says");
    await press("Copy a report");
    expect(clip.some((c) => c.includes("Mode: Managed: Gitbox's own Git on C:")), "the report names the mode");
    // The level is chosen in Details, and takes effect at once.
    expect(has("How much to show"), "no choice of the level");
    doc.body.querySelectorAll("input").find((i) => i.getAttribute("value") === "advanced").click();
    await settle();
    expect(doc.body.querySelectorAll("input").find((i) => i.getAttribute("value") === "advanced").checked, "the chosen level is not shown");
    await go("#work");
    expect(buttonNamed("Commit"), "the level has no effect");
  },

  async typing() {
    expect(headline() === "You typed something that was never saved" && has("When Gitbox ended here on 23 Dec 2026, 09:05, Default.aspx.cs, Site.css had typing that was not saved in Visual Studio."), "what was never saved is named: " + shown().slice(0, 500));
    expect(mainAct() === "Bring it back" && buttonNamed("Keep the saved version") && !buttonNamed("Delete the backup"), "the two ways on");
    audit("typing, offered");
    await press("Bring it back");
    expect(has("The work is back, on main.") && has("on 23 Dec 2026, 08:05, Site.css had typing"), "it is back, and the one before: " + shown().slice(0, 500));
    await press("Keep the saved version");
    expect(has("The files stay as they were saved. The text is still in the recovery copy from 23 Dec 2026, 08:05.") && !has("never saved"), "declined");
    audit("typing, declined");
  },

  async backup() {
    expect(has("ABCD-1234") && has("Everyone who can see octo/web on GitHub can see it") && !has("The operation that is running"), "the code, and who can see a backup");
    expect(doc.body.querySelector(".qr svg") && has("Works for 13 more minutes.") && has("Press Authorize") && has("Your password stays on your phone."), "the three steps: " + shown().slice(0, 800));
    audit("backup, sign-in");
    await press("Get a new code");
    await until("a new code", () => has("WXYZ-5678"));
    expect(!has("ABCD-1234"), "the old code is still there");
    // The code runs out: it goes, and the way to a new one stays.
    for (const f of FakeEventSource.last.listeners.signin) f({ data: JSON.stringify({ uri: "github.com/login/device", code: "RUNS-OUT0", expires: new Date(Date.now() + 300).toISOString() }) });
    expect(has("RUNS-OUT0") && has("Works for less than a minute."), "the last minute");
    await until("a code that ran out", () => has("This code no longer works."));
    expect(!has("RUNS-OUT0") && mainAct() === "Get a new code", "an old code stays: " + shown().slice(0, 500));
    audit("backup, code over");
    for (const f of FakeEventSource.last.listeners.signinfailed) f({ data: JSON.stringify({ what: "GitHub cannot be reached.", safe: "Your files are as they were.", next: "Check the internet connection." }) });
    expect(has("GitHub cannot be reached.") && mainAct() === "Get a new code", "why there is no code");
    audit("backup, no code");
    await press("Not now");
    await until("the code is gone once it is put off", () => doc.getElementById("headline") && headline() !== "Sign in to GitHub first");
    expect(facts().includes("Your work is only on this PC"), "nothing is backed up yet: " + facts());
    audit("backup, not now");
    await press("Sign in to GitHub");
    await until("the work from another PC", () => headline() === "You have newer work from another PC");
    expect(facts().includes("23 Dec at 09:05, with everything") && !buttonNamed("Sign in to GitHub"), "where the backup stands: " + facts());
    expect(!/on this computer (only )?until/.test(shown()), "work in the backup is said to be on this computer only");
    expect(has("It was made on another PC, or in another folder, on main."), "the earlier backup");
    audit("backup, earlier");
    await press("Bring it back");
    expect(has("changes of its own that are in no checkpoint") && buttonNamed("Bring it back"), "why it cannot be brought back now");
    audit("backup, refused");
    await press("Bring it back");
    expect(has("The work is back, on main."), "it is back");
    expect(headline() === "You have work from before Gitbox was cut off" && has("Gitbox was cut off here after 23 Dec 2026, 09:05, while a.cs had typing"), "the next one: " + headline());
    audit("backup, back");
    await press("Delete the backup");
    expect(has("Nobody can bring it back after that") && buttonNamed("Keep it"), "deleting asks first");
    audit("backup, sure");
    await press("Keep it");
    expect(!has("Nobody can bring it back after that"), "kept");
    await press("Delete the backup");
    doc.getElementById("task").querySelectorAll("button").find((b) => b.className === "danger filled").click();
    await settle();
    expect(has("The backup is deleted on GitHub.") && !buttonNamed("Delete the backup"), "deleted");
    await press("End session");
    for (let i = 0; i < 40 && !buttonNamed("Keep working"); i++) await sleep(50);
    expect(has("Ending backs up your work, signs you out of GitHub and stops this page. The project's folder stays on this PC."), "what ending does");
    audit("backup, ending signed in");
    await press("Keep working");
    await until("the way to sign out", () => buttonNamed("Sign out of GitHub"));
    await press("Sign out of GitHub");
    await until("signed out", () => buttonNamed("Sign in to GitHub") || buttonNamed("Sign in again"));
    expect(headline() === "You are signed out of GitHub" && has("Gitbox signed out of GitHub at 09:07.") && has("What you changed since 23 Dec at 09:05 is only on this PC.") && !buttonNamed("Sign out of GitHub"), "signed out: " + shown().slice(0, 700));
    audit("backup, signed out");
    await press("End session");
    const end = doc.body.querySelectorAll("main button").find((b) => b.textContent === "End session");
    end.click();
    for (let i = 0; i < 40 && !has("NOT on GitHub"); i++) await sleep(50);
    expect(has("NOT on GitHub: 2 files") && has("The backup did not work") && has("You are signed out."), "what stays on this PC is said at the end");
    for (let i = 0; i < 60 && !has("Gitbox has stopped."); i++) await sleep(100);
    expect(has("Gitbox has stopped. You can close this window.") && has("Some of your work is only on this PC") && !has("DONE") && !has("PENDING") && !has("sign-in file"), "nothing looks unfinished to somebody who leaves: " + shown().slice(0, 600));
    audit("backup, end");
  },

  async remove() {
    for (let i = 0; i < 40 && !buttonNamed("Copy it to School.bak"); i++) await sleep(50);
    expect(has("The database School.mdf is only on this PC.") && has("Old.bak is the copy of a database, and Old.mdf is not on this PC.") && buttonNamed("Make Old.mdf from it"), "the databases");
    audit("databases");
    await press("Copy it to School.bak");
    expect(has("There is no new copy of App_Data/School.mdf."), "why there is no copy");
    await press("Copy it to School.bak");
    for (let i = 0; i < 40 && !buttonNamed("Copy it again"); i++) await sleep(50);
    expect(has("Its copy School.bak has it as it was on 24 Dec, 14:05.") && !has("There is no new copy"), "the copy is there");
    await press("End session");
    for (let i = 0; i < 40 && !buttonNamed("See what would be removed"); i++) await sleep(50);
    audit("remove, offered");
    await press("See what would be removed");
    expect(has("changes that are not saved, in Site.css") && has("Nothing was removed.") && buttonNamed("Keep the project"), "why the project stays");
    audit("remove, refused");
    await press("Check again");
    expect(has("under the name gitbox/recovery/00/auto-7") && has("would be lost. Copy what you need first:") && has("App_Data/Shop.mdf (3.0 MB)") && has("3 recovery copies"), "what would go");
    expect(buttonNamed("Remove it and lose these files") && !buttonNamed("Remove from this PC"), "the button says what it does");
    audit("remove, risky");
    await press("Keep the project");
    for (let i = 0; i < 40 && !buttonNamed("Keep working"); i++) await sleep(50);
    expect(has("End this session"), "back at the end of the session");
    await press("See what would be removed");
    await press("Remove from this PC");
    expect(has("A program still has the project open."), "a program is in the way");
    await press("Check again");
    await press("Remove from this PC");
    for (let i = 0; i < 40 && !has("is no longer on this PC"); i++) await sleep(50);
    expect(has("octo/web is no longer on this PC. GitHub has all your work.") && has("GitHub has your work"), "it is gone, and the session ends");
    audit("remove, done");
  },

  async combine() {
    await press("Get latest");
    expect(headline() === "Choose what to keep in 4 files" && mainAct() === "Choose", "one thing to do first: " + headline() + ", " + mainAct());
    expect(has("4 files with two versions") && has("Yours") && has("Rohan Iyer's") && has('<Content Include="Contact.aspx" />') && has("open the file in Visual Studio"), "both versions of the first file");
    expect(has("-- mine") && has("-- theirs \\x1b[31m") && !has("index 1..2"), "the lines without Git's own");
    expect(!buttonNamed("Save checkpoint") && !buttonNamed("Get latest") && !doc.body.querySelector("button.row"), "nothing else while it is not finished: " + shown().slice(0, 600));
    expect(has("Keeping one version keeps that whole file"), "what keeping one version means");
    audit("combine, settle");
    await press("Choose");
    expect(doc.activeElement && doc.activeElement.id === "changes-h", "Choose does not lead to the files");
    await press("Use the file as I edited it");
    expect(has("A file still has the marks between the two versions") && !buttonNamed("Keep both").disabled, "a refusal, and another try");
    audit("combine, markers left");
    await press("Go back to before combining");
    expect(has("What you chose for each file goes too.") && !has("4 files with two versions"), "what going back does");
    audit("combine, going back");
    await press("Go back");
    expect(has("4 files with two versions"), "back at the files");
    await press("Go back to before combining");
    await press("Go back to before");
    expect(has("Everything is as it was before combining."), "gone back");
    audit("combine, gone back");
    await press("Get latest");
    await press("Keep both");
    expect(has("Both kept") && has("This is how the file is now") && has('<Content Include="About.aspx" />') && has("by hand") && buttonNamed("Hide the result"), "the result of keeping both: " + shown().slice(0, 900));
    audit("combine, the result");
    await press("Hide the result");
    expect(!has("This is how the file is now"), "the result does not go");
    await press("Choose again");
    expect(buttonNamed("Keep your version") && buttonNamed("Keep both"), "nothing to choose again");
    await press("Keep both");
    expect(has("3 files with two versions") && headline() === "Choose what to keep in 3 files", "one settled: " + shown().slice(0, 300));
    await press("Keep Rohan Iyer's version");
    expect(has("logo.png") && has("This file is not text") && !buttonNamed("Keep both"), "a picture");
    audit("combine, a picture");
    await press("Keep your version");
    expect(has("You deleted this file, and Rohan Iyer's version has changes in it.") && buttonNamed("Leave it deleted"), "a deleted file");
    await press("Keep Rohan Iyer's version");
    expect(headline() === "Everything is chosen" && has("Finishing saves Rohan Iyer's work and yours together as a checkpoint."), "all settled");
    expect(mainAct() === "Finish combining", "finishing is next: " + mainAct());
    audit("combine, settled");
    await press("Finish combining");
    expect(has("Combined: the project here has Rohan Iyer's work and yours now.") && has("Run the project once") && mainAct() === "Upload 2 checkpoints", "done, and what is next: " + shown().slice(0, 500));
    audit("combine, done");
  },

  async unsaved() {
    await until("the file is named beside the work", () => facts().includes("Default.aspx.cs and 1 more are not saved in Visual Studio"));
    audit("unsaved, workbench");
    await press("End session");
    for (let i = 0; i < 40 && !buttonNamed("Keep working"); i++) await sleep(50);
    expect(has("End this session") && has("Not saved in Visual Studio: Default.aspx.cs, plain.css.") && buttonNamed("Save in Visual Studio"), "the end names what is not saved");
    audit("unsaved, ending");
    await press("Keep working");
    await until("back at the work", () => buttonNamed("Save checkpoint"));
    await press("Save checkpoint");
    expect(has("What is not saved in Visual Studio would be missing from the checkpoint.") && mainAct() === "Save in Visual Studio" && buttonNamed("Save without it"), "the one question: " + shown().slice(0, 600));
    audit("unsaved, the question");
    await press("Save in Visual Studio");
    await until("saved there, and then here", () => has("Saved “Update a.go”"));
    expect(!has("not saved in Visual Studio"), "something is still said to be unsaved");
    audit("unsaved, saved");
  },

  // Two answers have the state in words. The one that Gitbox made last
  // counts, not the one that came last.
  async overtaken() {
    const ask = async (p) => (await fetch(base + p, { headers: { Cookie: cookie } })).json();
    const older = await ask("/api/status");
    const newer = await ask("/api/editor");
    for (const f of older.next.facts) f.text = "Out of date";
    let told = null;
    const editorSaid = new Promise((done) => { told = done; });
    answer = async (p) => {
      if (p === "/api/editor") {
        setTimeout(told, 100);
        return says(newer);
      }
      return p === "/api/status" ? editorSaid.then(() => says(older)) : null;
    };
    await go("#history");
    await go("#work");
    await until("the changes", () => rowNamed("a.go"));
    expect(facts().includes("not saved in Visual Studio") && !facts().includes("Out of date"), "the older answer counts: " + facts());
    answer = null;
  },

  // A Trusted session: the bar says so on every view, Details gives
  // the addendum's three statements, the report names the mode.
  async trusted() {
    const iso = () => doc.getElementById("isolation");
    for (const v of ["#work", "#history", "#details"]) {
      await go(v);
      expect(iso().textContent === "Trusted Mode · your own folder" && iso().classList.contains("trusted"), v + ": the bar: " + iso().textContent);
    }
    expect(has("/home/ada/proj") && has("First fact.") && has("Second fact.") && has("Third fact."), "what Details says");
    expect(has("Uploads and fetches run in a sandbox (bwrap, strict profile)"), "where uploads run");
    expect(!has("Each operation runs in its own sandbox"), "an Isolated sentence in Trusted Mode");
    await press("Copy a report");
    expect(clip.some((c) => c.includes("Mode: Trusted, Git as you on /home/ada/proj")), "the report names the mode");
    audit("trusted, details");
    await go("#work");
    audit("trusted, Work");
    expect(doc.activeElement && doc.activeElement.tagName === "H1", "the keyboard goes to the new view's heading");
    // Another program changes files while somebody types: the same box is
    // there, with the keyboard and the text (UX-02).
    const box = doc.getElementById("msg");
    box.focus();
    box.value = "Registration page";
    box.dispatch("input");
    const save = buttonNamed("Save checkpoint");
    for (const f of FakeEventSource.last.listeners.changed) f({ data: "true" });
    await settle();
    expect(doc.getElementById("msg") === box && doc.activeElement === box && box.value === "Registration page", "the message box was made anew while somebody typed");
    expect(buttonNamed("Save checkpoint") === save, "the Save button was made anew");
    await press("Leave something out");
    const row = doc.body.querySelectorAll("ul.pages li")[1];
    row.querySelector("input").click();
    for (const f of FakeEventSource.last.listeners.changed) f({ data: "true" });
    await settle();
    expect(doc.body.querySelectorAll("ul.pages li")[1] === row && !row.querySelector("input").checked && has("2 of 3 files chosen"), "what was left out is chosen again");
    // Ctrl+S goes to the box, and not to the browser.
    doc.activeElement = null;
    let kept = false;
    for (const f of winListeners.keydown) f({ key: "s", ctrlKey: true, preventDefault: () => { kept = true; } });
    expect(kept && doc.activeElement === box, "Ctrl+S does not lead to the message");
    // The main button does not change under the pointer.
    save.dispatch("pointerenter");
    const next = { ...JSON.parse(JSON.stringify((await (await fetch(base + "/api/status", { headers: { Cookie: cookie } })).json()).next)), main: { do: "upload", label: "Upload 2 checkpoints" }, headline: "Other" };
    for (const f of FakeEventSource.last.listeners.next) f({ data: JSON.stringify(next) });
    expect(mainAct() === "Save checkpoint", "the button changed under the pointer");
    doc.getElementById("task").dispatch("pointerleave");
    expect(mainAct() === "Upload 2 checkpoints" && headline() === "Other", "the button does not change once the pointer is gone");
  },

  // The stream breaks. While Gitbox answers, nothing is said; when it does
  // not, the page says that it is closed; and it takes that back (UX-03).
  async lost() {
    fast = true;
    const main = () => doc.getElementById("main");
    const closed = () => doc.getElementById("closed");
    const breaks = (state) => { const es = FakeEventSource.last; es.readyState = state; es.onerror({}); return es; };
    expect(closed().hidden, "closed, at the start");
    const es = breaks(0);
    await sleep(600);
    expect(closed().hidden && !main().hasAttribute("inert"), "a Gitbox that answers is said to be closed");
    expect(FakeEventSource.last === es, "a second stream beside one that connects by itself");
    breaks(2);
    await sleep(600);
    await settle();
    expect(FakeEventSource.last !== es && closed().hidden, "a stream that was given up is not opened again");
    const box = doc.getElementById("msg");
    box.value = "Registration page"; box.dispatch("input");
    dead = true;
    breaks(0);
    for (let i = 0; i < 40 && closed().hidden; i++) await sleep(50);
    expect(!closed().hidden && has("Gitbox is closed") && has("Your files are on this PC. The last backup to GitHub was at 09:05. What you did after that is only on this PC.") && has("open Gitbox from the Start menu") && has("The message you were writing: Registration page"), "the closed band: " + shown().slice(0, 500));
    expect(main().hasAttribute("inert") && doc.getElementById("ledger").hasAttribute("inert") && closed().getAttribute("role") === "alert", "what is below can still be used");
    audit("closed");
    dead = false;
    for (let i = 0; i < 40 && !closed().hidden; i++) await sleep(50);
    await settle();
    expect(closed().hidden && !main().hasAttribute("inert") && !doc.getElementById("ledger").hasAttribute("inert") && headline().startsWith("You changed 3 files"), "Gitbox answers again, and the page does not say so");
    expect(doc.getElementById("msg").value === "Registration page", "the message is gone after the break");
    audit("closed, and back");
  },

  // Refusals say what happened, what is safe and what to do next, in the
  // API's words.
  async refused() {
    const bare = () => has("Gitbox refused that (");
    await press("Save checkpoint");
    expect(headline() === "The checkpoint is not saved yet" && has("A file has a control character in its name.") && has("Nothing was saved.") && has("Rename it, then try again.") && has("in dir/new.txt") && !bare(), "a refused checkpoint: " + shown());
    audit("refused before it began");
    await press("Go back");
    await press("Leave something out");
    for (const c of doc.body.querySelectorAll("#changes input").slice(1)) c.click();
    await settle();
    await press("Save checkpoint");
    expect(has("Gitbox could not do that.") && has("the disk is full") && !bare(), "a failed checkpoint: " + shown());
    audit("failed checkpoint");
    await press("Try again");
    expect(has("the disk is full") && buttonNamed("Try again"), "trying again: " + shown());
  },

  // Saving without a name: one press signs in and saves; the message stays,
  // and after the sign-in the checkpoint is saved by itself.
  async connect() {
    expect(headline() === "Sign in to GitHub first" && mainAct() === "Sign in to GitHub", "signing in comes first: " + headline());
    await press("Not now");
    const box = doc.getElementById("msg");
    box.value = "Registration page, with a photo"; box.dispatch("input");
    const draft = async () => (await (await fetch(base + "/api/state", { headers: { Cookie: cookie } })).json()).draft;
    for (let i = 0; i < 40 && (await draft()) !== "Registration page, with a photo"; i++) await sleep(50);
    expect((await draft()) === "Registration page, with a photo", "the message is not kept for a page that is opened again");
    await press("Save checkpoint");
    expect(headline() === "The checkpoint is not saved yet" && has("Gitbox does not know your name yet") && has("Gitbox goes on with this by itself") && mainAct() === "Sign in to GitHub", "the refusal: " + shown().slice(0, 600));
    audit("refused for want of a name");
    await go("#history");
    await go("#work");
    expect(mainAct() === "Sign in to GitHub" && has("Gitbox does not know your name yet"), "the refusal is gone after another view");
    await press("Go back");
    expect(doc.getElementById("msg").value === "Registration page, with a photo", "the refusal took the message away");
    await press("Save checkpoint");
    await press("Sign in to GitHub");
    await until("it goes on after the sign-in", () => has("Saved “Registration page, with a photo”"));
    for (let i = 0; i < 40 && (await draft()) !== ""; i++) await sleep(50);
    expect((await draft()) === "", "the message is still there after it was used");
    audit("saved after the sign-in");
  },

  // Ending while work is only on this PC: the way to make it safe comes
  // first, and once that is done Gitbox ends without another question.
  async leave() {
    const main = () => doc.body.querySelectorAll("main .actions button").map((b) => b.textContent.trim()).join("|");
    await press("End session");
    for (let i = 0; i < 40 && !buttonNamed("Keep working"); i++) await sleep(50);
    expect(has("Your work is only on this PC") && has("NOT on GitHub: 3 files.") && has("dir/new.txt"), "what would stay: " + shown().slice(0, 600));
    expect(main() === "Sign in to GitHub and back up|End anyway|Keep working", "the order of the buttons: " + main());
    expect(doc.title.startsWith("Your work is only on this PC, "), "the window's title: " + doc.title);
    expect(buttonNamed("Sign in to GitHub and back up").className === "primary" && buttonNamed("End anyway").className !== "primary", "the safe way is not the main one");
    audit("leaving, only on this PC");
    await press("Keep working");
    for (let i = 0; i < 40 && !buttonNamed("Save checkpoint"); i++) await sleep(50);
    await press("End session");
    for (let i = 0; i < 40 && !buttonNamed("Keep working"); i++) await sleep(50);
    await press("Sign in to GitHub and back up");
    for (let i = 0; i < 60 && !has("GitHub has all your work."); i++) await sleep(50);
    expect(has("GitHub has your work") && has("GitHub has all your work.") && !buttonNamed("End anyway"), "it did not end after the sign-in: " + shown().slice(0, 600));
    audit("leaving, safe");
  },

  // Ending by itself, while a request is still on its way when Gitbox
  // forgets the sign-in (lateRequest in page_test.go): its refusal must not
  // take the page to /login, where nothing answers any more.
  async endsLate() {
    await press("End session");
    await until("the page does not say that Gitbox has stopped", () => has("You can close this window."), 8000);
    expect(!loc.assigned, "a late refusal takes the page to " + loc.assigned);
    expect(has("GitHub has your work") && has("GitHub has all your work."), "what the end says: " + shown().slice(0, 500));
    audit("ended, with a late refusal");
  },

  // The same for the question whether Gitbox is still there, which the page
  // asks when its stream of events breaks.
  async endsBroken() {
    fast = true;
    let go;
    const held = new Promise((r) => { go = r; });
    const confirms = (p, opt) => p === "/api/end" && JSON.parse(opt.body).confirm;
    let refusals = 0;
    answer = (p, opt) => (p === "/api/state" ? (refusals++, new Response(null, { status: 401 })) : confirms(p, opt) ? held.then(() => null) : null);
    await press("End session");
    FakeEventSource.last.onerror({});
    await until("the page does not ask whether Gitbox is there", () => refusals > 0);
    expect(!loc.assigned, "a broken stream takes the page to " + loc.assigned);
    answer = null;
    go();
    await until("the page does not say that Gitbox has stopped", () => has("You can close this window."), 8000);
  },

  // The page's sign-in was over before the end was asked for: nothing ends,
  // and the page goes to sign in again.
  async endsSignedOut() {
    answer = (p, opt) => (p === "/api/end" && JSON.parse(opt.body).confirm ? new Response(null, { status: 401 }) : null);
    await press("End session");
    await until("the sign-in page does not open", () => loc.assigned === "/login");
  },

  async connectChanged() {
    await press("Not now");
    doc.getElementById("msg").value = "My own words"; doc.getElementById("msg").dispatch("input");
    await press("Save checkpoint");
    await press("Sign in to GitHub");
    await until("what changed meanwhile", () => has("This is how it looks now."));
    expect(has("The project changed after the review. This is how it looks now.") && buttonNamed("Save checkpoint") && !has("Saved “"), "a change after the question: " + shown().slice(0, 600));
    expect(doc.getElementById("review-msg").value === "My own words", "the message is gone: " + doc.getElementById("review-msg").value);
    audit("review again after a change");
  },

  async hints() {
    const hint = () => doc.body.querySelectorAll(".hint");
    const one = (words, close) => expect(hint().length === 1 && hint()[0].textContent.includes(words) && !!buttonNamed("Got it") === close, "the hint is not \"" + words + "\": " + hint().map((h) => h.textContent).join(" | "));
    // Files changed already, so what comes before that is known.
    one("A checkpoint keeps your project as it is now", false);
    audit("hint, checkpoint");
    await press("Save checkpoint");
    one("means that it is safe on GitHub", true);
    await press("Got it");
    one("Visual Studio has a Git menu of its own", true);
    audit("hint, Git menu");
    await press("Got it");
    expect(hint().length === 0, "a fifth hint");
    // The look: at once, and from now on in the page as it is sent.
    await go("#details");
    const pick = async (v) => {
      doc.getElementById("themes").querySelectorAll("input").find((i) => i.getAttribute("value") === v).click();
      await settle();
    };
    await pick("dark");
    expect(doc.documentElement.getAttribute("data-theme") === "dark", "the page is not dark");
    let sent = await (await fetch(base + "/", { headers: { Cookie: cookie } })).text();
    expect(sent.includes('<html lang="en" data-theme="dark">'), "the page is sent without the choice: " + sent.slice(0, 80));
    audit("details, dark");
    await pick("");
    sent = await (await fetch(base + "/", { headers: { Cookie: cookie } })).text();
    expect(!doc.documentElement.hasAttribute("data-theme") && sent.includes('<html lang="en">'), "the page does not follow Windows again");
    await pick("dark");
    expect(doc.getElementById("who").textContent === "asha-k" && doc.getElementById("repo").textContent === "CampusEvents", "who is here, and which project");
  },

  async bring() {
    const undo = async () => {
      await press("Undo changes");
      await press("Undo changes to 3 files");
    };
    await undo();
    expect(has("Undid the changes to 1 file") && buttonNamed("Bring it back"), "the way back, right there: " + shown().slice(0, 600));
    audit("undone");
    await press("Bring it back");
    expect(has("Brought back 2 files.") && !buttonNamed("Bring it back"), "it is back: " + shown().slice(0, 600));
    audit("brought back");
    // Two were changed since.
    let asked = 0;
    answer = (p) => (p === "/api/bring" && !asked++ ? says({ files: 2, ask: [{ path: "a.go", what: "It was changed after the undo.", back: "Bring the earlier one back" }, { path: "Gone.aspx", what: "You had deleted it before the undo, and it was changed since.", back: "Delete it again" }] })
      : p === "/api/bring" && asked === 2 ? says({ problem: { what: "Another program has files open.", safe: "Nothing was changed.", next: "Close them there, then try again." } }, 409) : null);
    await undo();
    await press("Bring it back");
    expect(headline() === "Which ones do you want to keep?" && buttonNamed("Keep all of them as they are") && has("Delete it again"), "the question: " + shown().slice(0, 600));
    audit("bring back, the question");
    const radios = doc.body.querySelectorAll("#task input");
    radios[1].checked = true;
    radios[1].dispatch("change");
    await settle();
    expect(buttonNamed("Bring back 1 file"), "the button names the number: " + shown().slice(0, 400));
    await press("Bring back 1 file");
    expect(has("Another program has files open.") && buttonNamed("Bring back 1 file"), "a refusal keeps the answers");
    audit("bring back, refused");
    await press("Bring back 1 file");
    expect(has("Brought back 1 file.") && mainAct() === "Save checkpoint", "done: " + shown().slice(0, 400));
  },

  async waits() {
    let open = null;
    const hold = new Promise((done) => { open = done; });
    // Slow: the outline of what comes, with what is being done.
    answer = async (p) => (p.startsWith("/api/history") ? hold.then(() => says({ events: [], failed: [], unreadable: 0, more: false })) : null);
    loc.hash = "#history";
    await until("the outline", () => doc.body.querySelector("#events .outline"));
    expect(has("Still reading the history.") && doc.body.querySelector("#events .waiting").getAttribute("aria-busy") === "true", "nothing says what it waits for");
    audit("history, slow");
    open();
    await settle();
    // Empty: what will be here, and the way to it.
    expect(has("Your checkpoints will appear here. Save the first one on Work.") && buttonNamed("Go to Work") && !buttonNamed("Everything"), "the empty history: " + shown().slice(0, 500));
    audit("history, empty");
    await press("Go to Work");
    expect(mainAct() === "Save checkpoint", "the button leads to Work");
    // Failing: why, and again.
    answer = (p) => (p.startsWith("/api/history") ? says({ problem: { what: "The history could not be read.", safe: "Your files are as they were." } }, 500) : null);
    await go("#history");
    expect(has("The history could not be read.") && buttonNamed("Try again"), "a history that fails");
    audit("history, failing");
    const now = Date.now() / 1000;
    const did = (time, who, what, more) => ({ time: now - time, who, what, checkpoint: false, rows: [], ...more });
    const events = [did(60, "You", "Registration page", { checkpoint: true, id: "1111aaaa", shared: "no", undo: "1111aaaa" }),
      did(100, "This PC", "Undid the changes to 2 files", { bring: "20270105-abc", rows: [{ id: "a", name: "Register page", files: ["Register.aspx", "Register.aspx.cs"], short: "Register.aspx, Register.aspx.cs" }] }),
      did(120, "Rohan Iyer", "Contact page", { checkpoint: true, id: "2222aaaa", shared: "yes", new: true }),
      did(130, "This PC", "Got 1 checkpoint from Rohan Iyer", { copy: "20270105-abc" }),
      did(90000, "Rohan Iyer", "x".repeat(300), { checkpoint: true, id: "3333aaaa", shared: "yes" })];
    let reads = 0;
    answer = (p) => (p.startsWith("/api/history") ? says({ events, failed: [], unreadable: 0, more: false })
      : p.startsWith("/api/event?id=2222") ? (reads++, says(reads === 1 ? { problem: { what: "It could not be read." } } : { rows: [{ id: "c", name: "Contact page", files: ["Contact.aspx"], short: "Contact.aspx" }], first: false }, reads === 1 ? 500 : 200))
      : p === "/api/undo" ? says({ text: "Registration page", said: "Took back \u201cRegistration page\u201d", lines: [] }) : null);
    await press("Try again");
    const seen = doc.body.querySelectorAll(".event").map((e) => e.textContent.replace(/^\d\d:\d\d/, ""));
    expect(JSON.stringify(seen) === JSON.stringify(["YouRegistration pageNot uploaded yetUndo", "This PCUndid the changes to 2 filesBring them back", "Rohan IyerContact page", "This PCGot 1 checkpoint from Rohan Iyer", "Rohan Iyer" + "x".repeat(120) + "\u2026"]), "the events: " + JSON.stringify(seen));
    audit("history");
    // A line opens in place, and says what can be done about it.
    const line = (what) => doc.body.querySelectorAll("button.what").find((b) => b.textContent === what);
    line("Contact page").click();
    await settle();
    expect(has("It could not be read.") && buttonNamed("Try again"), "a line that fails");
    await press("Try again");
    expect(line("Contact page").getAttribute("aria-expanded") === "true" && has("Contact.aspx") && has("On GitHub.") && buttonNamed("Undo with a new checkpoint"), "an open checkpoint: " + shown().slice(0, 600));
    line("Undid the changes to 2 files").click();
    await settle();
    expect(has("Register.aspx, Register.aspx.cs"), "an open action");
    expect(!buttonNamed("Look at the copy"), "the copy is offered before its line is open");
    line("Got 1 checkpoint from Rohan Iyer").click();
    await settle();
    expect(has("Gitbox kept a copy of your files from just before.") && buttonNamed("Look at the copy"), "the copy of a line");
    audit("history, open");
    line("Contact page").click();
    await settle();
    expect(!buttonNamed("Undo with a new checkpoint") && reads === 2, "it does not close, or was read " + reads + " times");
    await press("Undo");
    await until("Work, with what was taken back", () => has("Took back") && mainAct() === "Save checkpoint");
    audit("taken back in History");
    // The project itself cannot be read.
    answer = (p) => (p === "/api/status" ? says({ problem: { what: "The project's folder cannot be read." } }, 500) : null);
    await go("#details");
    await go("#work");
    expect(headline() === "Gitbox cannot read the project" && mainAct(true) !== "" && buttonNamed("Try again") && !has("Where your work is"), "Work, failing: " + shown().slice(0, 300));
    audit("work, failing");
    answer = null;
    await press("Try again");
    expect(mainAct() === "Save checkpoint", "Work, after trying again");
  },

  // Home, the first time: sign in, choose the one project, and its page.
  async homeFirst() {
    expect(headline() === "Get your project in three steps" && mainAct() === "Sign in to GitHub" && doc.title === "Gitbox" && !buttonNamed("How to begin"), "the first start: " + shown());
    expect(doc.getElementById("places").hidden && buttonNamed("Close Gitbox") && !buttonNamed("End session"), "the bar of Home: " + shown(doc.getElementById("ledger")));
    audit("home, the first time");
    await press("Or paste its address");
    expect(doc.activeElement === doc.getElementById("address"), "the keyboard is not in the address");
    await press("Sign in to GitHub");
    await until("the code", () => has("ABCD-1231"));
    audit("home, the code");
    await press("This is my own PC");
    expect(clip.at(-1) === "ABCD-1231" && has("GitHub is open in your browser. The code is copied: paste it there with Ctrl+V."), "signing in on this PC: " + shown().slice(0, 900));
    await press("Get a new code");
    await until("another code", () => has("ABCD-1232"));
    await until("the project to choose", () => headline() === "Where is your project?" && mainAct() === "On this PC");
    expect(has("CampusEvents") && has("of wad-lab") && has("asha-k") && buttonNamed("Sign out"), "the one project: " + shown());
    audit("home, one project");
    await press("Get");
    await until("the project's page", () => loc.reloads === 1);
  },

  // Without a sign-in there is the address: mistakes, a refusal, a stop.
  async homeAddress() {
    expect(mainAct() === "Get the project" && !buttonNamed("Sign in to GitHub"), "without a GitHub app: " + shown());
    const get = async (s) => { doc.getElementById("address").value = s; doc.body.querySelector("form").dispatch("submit"); await settle(); };
    await get("https://example.com/a b");
    expect(has("\u201chttps://example.com/a b\u201d is not the address of a project on GitHub.") && doc.getElementById("address").value === "https://example.com/a b", "a mistake is named and kept: " + shown());
    audit("home, a mistake");
    await get("");
    expect(has("There is no address yet."), "no address");
    await get("github.com/octo/Broken");
    await until("the refusal", () => has("GitHub did not allow that for octo/Broken.") && !has("Gitbox could not open the project."));
    expect(has("1. Add me.") && doc.body.querySelectorAll(".problem .message").length === 1, "the message to send: " + shown().slice(0, 900));
    await press("Copy the message");
    expect(clip.at(-1) === "Hello, I want to work on octo/Broken with Gitbox.\n\n1. Add me.\n2. Allow Gitbox.", "what was copied: " + JSON.stringify(clip.at(-1)));
    await get("octo/Slow");
    await until("the amount", () => has("12.4 MB so far") && headline() === "Getting Slow from GitHub");
    expect(doc.title === "Getting Slow from GitHub" && doc.getElementById("end").disabled, "the window while it downloads");
    audit("home, a download");
    await press("Stop");
    await until("the end of it", () => has("Stopped. Nothing was downloaded, and no folder is left behind."));
    audit("home, stopped");
    await get("octo/StudentWeb");
    await until("the project's page", () => loc.reloads === 1);
  },

  async homeList() {
    await until("the rows", () => has("Last used today at 13:20 by asha-k. GitHub has all of it."));
    expect(headline() === "Projects on this PC" && mainAct() === "" && buttonNamed("Get it again"), "nobody is signed in, so no project stands out: " + mainAct());
    audit("home, four projects");
    const open = (name) => doc.body.querySelectorAll("#home li button").find((b) => b.getAttribute("aria-label") === "Open, " + name);
    open("Sick").click();
    await until("why it did not open", () => has("Gitbox could not open the project."));
    expect(!shown().includes("access denied") || doc.body.querySelector("details"), "the details are put away");
    audit("home, not opened");
    await press("Get another project from GitHub");
    await until("the code", () => has("ABCD-1231") && has("Gitbox asks for a new one for each project."));
    await press("Not now");
    await until("the list again", () => headline() === "Projects on this PC");
    await press("Get another project from GitHub");
    await until("the account's projects", () => has("Your other projects on GitHub") && has("Project0"));
    expect(mainAct() === "Open" && open("CampusEvents").className === "primary", "the project that asha-k used last: " + mainAct());
    const get = () => doc.body.querySelectorAll(".others li").length;
    expect(get() === 40 && has("And 210 more projects."), "forty at first: " + get());
    audit("home, 250 projects");
    doc.getElementById("find").value = "project24"; doc.getElementById("find").dispatch("input");
    await settle();
    expect(get() === 11, "what is looked for: " + get());
    doc.getElementById("find").value = "xyz"; doc.getElementById("find").dispatch("input");
    await settle();
    expect(has("None of your projects has that in its name."), "nothing is found");
    await press("Help");
    expect(has("Why does it need my phone?") && !buttonNamed("Copy a report"), "Home's help");
    audit("home, help");
    await press("Sign out");
    await until("signed out", () => buttonNamed("Close Gitbox") && has("Signed out of GitHub."));
    open("CampusEvents").click();
    await until("the project's page", () => loc.reloads === 1);
  },

  // A folder goes to GitHub: chosen before the sign-in, looked at, a place
  // made for it, Gitbox let in, and waited for.
  async placeFolder() {
    expect(mainAct() === "Sign in to GitHub" && buttonNamed("On this PC"), "the first page: " + shown());
    await press("On this PC");
    await until("the look", () => headline() === "StudentWeb is ready to go to GitHub");
    expect(mainAct() === "Put it on GitHub" && buttonNamed("Choose another folder") && buttonNamed("Cancel"), "what can be done: " + mainAct());
    expect(has("212 files go to GitHub.") && has("4.1 MB") && has("Passwords and keys") && has("keys/key-0.pfx") && has("App_Data/School.mdf") && has("\u091b\u093e\u0924\u094d\u0930"), "what is in it: " + shown());
    expect(!has("keys/key-39.pfx") && !has("history") && !has("no solution"), "too much of it: " + shown());
    audit("place, ready");
    await press("Show all 40");
    expect(has("keys/key-39.pfx"), "all that stays");
    audit("place, all that stays");
    await press("Put it on GitHub");
    await until("the place for it", () => headline() === "Make a place for it on GitHub");
    expect(mainAct() === "I pressed Create repository" && has("github.com/new?name=StudentWeb&visibility=private") && has("Private") && doc.body.querySelectorAll(".qr svg").length === 1, "the way to GitHub: " + shown());
    expect(doc.body.querySelector(".qr svg").getAttribute("viewbox").startsWith("0 0 ") && doc.body.querySelector(".qr path").getAttribute("d").length > 500, "the picture");
    audit("place, make");
    await press("This is my own PC");
    expect(has("GitHub is open in your browser."), "on this PC: " + shown());
    audit("place, make, own PC");
    await press("I pressed Create repository");
    await until("the permission", () => headline() === "Let Gitbox use it");
    expect(mainAct() === "Look again" && has("All repositories") && has("Only select repositories") && has("github.com/apps/gitbox-lab/installations/new") && !has("GitHub is open in your browser."), "letting it in: " + shown());
    audit("place, allow");
    await press("This is my own PC");
    await press("Look again");
    await until("the waiting", () => headline() === "Waiting for StudentWeb to appear on GitHub");
    expect(mainAct() === "Look again" && buttonNamed("Cancel"), "waiting: " + shown());
    audit("place, wait");
    await press("Look again");
    await until("the project's page", () => loc.reloads === 1);
  },

  // Folders that are not ready, one after the other, and a copy that failed.
  async placeTroubles() {
    await press("Sign in to GitHub");
    await until("the question", () => headline() === "Where is your project?");
    expect(mainAct() === "On this PC" && has("On GitHub") && has("of asha-k. It looks empty.") && buttonNamed("Put my project in it") && buttonNamed("Start a new one"), "signed in: " + shown());
    audit("place, where");
    await press("On this PC");
    await until("no project", () => headline() === "There is no Visual Studio project in this folder");
    expect(mainAct() === "Choose another folder" && has("D:\\Photos"), "no project: " + mainAct());
    audit("place, no project");
    await press("Use it all the same");
    expect(headline() === "Photos is ready to go to GitHub" && has("no solution"), "all the same: " + shown());
    audit("place, no solution");
    await press("Choose another folder");
    await until("the folder above", () => headline() === "The solution is one folder up");
    expect(mainAct() === "Use that folder" && has("D:\\Shop\\Web"), "above: " + shown());
    audit("place, above");
    await press("Keep this one");
    expect(headline() === "Web is ready to go to GitHub", "kept: " + headline());
    await press("Choose another folder");
    await until("the folder above again", () => headline() === "The solution is one folder up");
    await press("Use that folder");
    await until("the open files", () => headline() === "Save everything and close Visual Studio first");
    expect(mainAct() === "Look again" && has("Default.aspx") && has("App_Data/Shop.mdf"), "held: " + shown());
    audit("place, held");
    await press("Look again");
    await until("the look at last", () => headline() === "Shop is ready to go to GitHub");
    expect(has("Its files come along. Its history does not, and stays in the old folder.") && has("12 solutions"), "history: " + shown());
    audit("place, history");
    await press("Cancel");
    expect(headline() === "Where is your project?" && doc.activeElement && doc.activeElement.id === "headline", "given up: " + headline());
    await press("Put my project in it");
    await until("the look for the empty one", () => headline() === "Broken is ready to go to GitHub");
    expect(has("asha-k/Broken"), "where it goes: " + shown());
    await press("Put it on GitHub");
    await until("why it failed", () => has("GitHub did not allow that for octo/Broken.") && headline() === "Broken is ready to go to GitHub");
    audit("place, failed");
  },

  // Gitbox was let in everywhere, so that many projects are new to it.
  async placeWhich() {
    await press("On this PC");
    await until("the look", () => headline() === "StudentWeb is ready to go to GitHub");
    await press("Put it on GitHub");
    await until("the place for it", () => headline() === "Make a place for it on GitHub");
    await press("I pressed Create repository");
    await until("the question", () => headline() === "Which one is it?");
    const rows = () => doc.body.querySelectorAll("#home li").length;
    expect(rows() === 40 && has("And 22 more projects.") && buttonNamed("Stud-Web") && has("of asha-k. It looks empty.") && buttonNamed("Cancel"), "the new ones: " + rows() + shown().slice(0, 500));
    audit("place, which");
    doc.getElementById("find").value = "stud"; doc.getElementById("find").dispatch("input");
    await settle();
    expect(rows() === 1, "what is looked for: " + rows());
    await press("Stud-Web");
    await until("the project's page", () => loc.reloads === 1);
  },

  // The only new project has another name than the one that Gitbox proposed.
  async placeOne() {
    await press("On this PC");
    await until("the look", () => headline() === "StudentWeb is ready to go to GitHub");
    await press("Put it on GitHub");
    await until("the place for it", () => headline() === "Make a place for it on GitHub");
    await press("I pressed Create repository");
    await until("the question", () => headline() === "Is this your new project?");
    expect(has("GitHub shows one new project, but it is not the one Gitbox proposed. Your files go into it if you choose it.") && !has("more than one"), "one new project: " + shown());
    audit("place, one");
    await press("Stud-Web");
    await until("the project's page", () => loc.reloads === 1);
  },

  // A new project without a folder.
  async placeNew() {
    await press("Sign in to GitHub");
    await until("the question", () => headline() === "Where is your project?");
    await press("Start a new one");
    const name = () => doc.getElementById("new-name");
    expect(doc.activeElement === name(), "the keyboard is not in the name");
    audit("place, a name");
    const send = async (v) => { name().value = v; doc.body.querySelector("form").dispatch("submit"); await settle(); };
    await send("\u091b\u093e\u0924\u094d\u0930");
    expect(has("GitHub needs a name with letters from A to Z, or digits.") && name().value === "\u091b\u093e\u0924\u094d\u0930", "a name in Hindi: " + shown());
    audit("place, a wrong name");
    await send("Shop 2");
    await until("the place for it", () => headline() === "Make a place for it on GitHub");
    expect(has("Shop-2"), "the name: " + shown());
    audit("place, make a new one");
    await press("I pressed Create repository");
    await until("the project's page", () => loc.reloads === 1);
  },

  // The last page of a first upload.
  async arrived() {
    expect(headline() === "Your project is on GitHub" && mainAct() === "Open in Visual Studio" && buttonNamed("Go to the project"), "arrived: " + headline() + ", " + mainAct());
    expect(has("Work in the new folder from now on:") && has("\u091b\u093e\u0924\u094d\u0930") && has("The old one stays as it was, and Gitbox does not look at it any more."), "where to work: " + shown());
    await until("the database", () => has("The database School.mdf is only on this PC.") && buttonNamed("Copy it to School.bak"));
    expect(has("keys/key-0.pfx") && !has("keys/key-39.pfx"), "what stayed: " + shown());
    audit("arrived");
    await press("Show all 40");
    expect(has("keys/key-39.pfx"), "all that stayed");
    await press("Copy it to School.bak");
    await until("the refusal", () => has("There is no new copy of App_Data/School.mdf."));
    audit("arrived, no copy");
    await press("Open in Visual Studio");
    expect(headline() === "Which one do you want to open?", "the choice: " + shown().slice(0, 600));
    audit("arrived, which one");
    await press("Open none");
    expect(headline() === "Your project is on GitHub" && doc.activeElement.id === "headline", "back: " + headline());
    await press("Open in Visual Studio");
    await press("Import & Export.sln");
    expect(has("Visual Studio is starting") && headline() === "Your project is on GitHub", "what was done: " + shown().slice(0, 600));
    audit("arrived, starting");
    await press("Help");
    expect(has("Why is there a new folder?"), "the help");
    await press("Close");
    await press("Go to the project");
    await until("Work", () => has("Where your work is"));
    expect(state.arrived === null || !has("Your project is on GitHub"), "Work: " + shown().slice(0, 300));
  },

  // Its files are here, but the upload failed. Another place ends the page.
  async arrivedNotUploaded() {
    expect(headline() === "Your project is here, but not on GitHub yet" && mainAct() === "Go to the project" && buttonNamed("Open in Visual Studio"), "not uploaded: " + headline() + ", " + mainAct());
    expect(has("GitHub did not take the upload."), "why: " + shown());
    audit("arrived, not uploaded");
    await go("#history");
    await go("#work");
    await until("Work", () => has("Where your work is"));
  },

  // Projects that are open in another window of Gitbox's.
  async homeOpen() {
    await until("the rows", () => has("It is open in a Gitbox window."));
    expect(mainAct() === "Show it", "the open one stands out: " + mainAct());
    const show = (name) => doc.body.querySelectorAll("#home li button").find((b) => b.getAttribute("aria-label") === "Show it, " + name).click();
    show("Dead");
    await until("that it did not answer", () => has("The window in which Dead is open did not answer."));
    audit("home, no answer");
    show("Live");
    await until("the last words", () => has("Live is open in its own window"));
    audit("home, shown");
  },

  async signin() {
    expect(has("Sign in to GitHub with your phone") && has("ABCD-1234") && has("Works for 14 more minutes.") && has("What you started needs GitHub, and goes on after this.") && !buttonNamed("Not now") && !buttonNamed("Get a new code"), "the device sign-in: " + shown().slice(0, 500));
    expect(doc.title.startsWith("Sign in to GitHub with your phone"), "the window's title: " + doc.title);
    await press("Copy the code");
    expect(clip.includes("ABCD-1234"), "the code was not copied");
    audit("signin");
  },
};

// load runs the page's modules as a browser does. A name that a module uses
// without importing it is a failure, also on a way that no scenario takes.
async function load(entry) {
  const mods = new Map();
  const src = new Map();
  const get = (name) => {
    if (!mods.has(name)) {
      src.set(name, fs.readFileSync(path.join(assets, name), "utf8"));
      mods.set(name, new vm.SourceTextModule(src.get(name), { context: ctx, identifier: name }));
    }
    return mods.get(name);
  };
  const m = get(entry);
  await m.link((spec) => get(spec.replace(/^\.\//, "")));
  const names = new Set([...src.values()].flatMap((s) => [...s.matchAll(/^export (?:async )?(?:function|const) (\w+)/gm)].map((x) => x[1])));
  for (const [file, s] of src) {
    const code = s.replace(/(^|\s)\/\/.*$/gm, "").replace(/"(?:[^"\\\n]|\\.)*"/g, '""');
    const own = new Set([...code.matchAll(/(?:function|const|let|for \(const) (\w+)/g)].map((x) => x[1]));
    for (const x of code.matchAll(/(?:const|let) [[{]([^\]}=]*)[\]}] =/g)) for (const n of x[1].split(/[\s,:]+/)) own.add(n);
    const taken = new Set([...code.matchAll(/^import \{([^}]*)\}/gm)].flatMap((x) => x[1].split(",").map((n) => n.trim())));
    for (const n of names) {
      const used = new RegExp("(?<![\\w.$])" + n + "\\(").test(code);
      if (used && !own.has(n) && !taken.has(n)) failures.push(file + " uses " + n + " without importing it");
      if (taken.has(n) && !new RegExp("(?<![\\w.$])" + n + "(?![\\w$])").test(code.replace(/^import .*$/gm, ""))) failures.push(file + " imports " + n + " for nothing");
    }
  }
  for (const f of fs.readdirSync(assets)) if (f.endsWith(".js") && !src.has(f)) failures.push(f + " is loaded by nothing");
  await m.evaluate();
  const { worksFor } = get("connect.js").namespace;
  for (const [min, said] of [[0, "Works for less than a minute."], [1, "Works for one more minute."], [2, "Works for 2 more minutes."], [11, "Works for 11 more minutes."]]) expect(worksFor(min) === said, min + " minutes: " + worksFor(min));
}

process.on("unhandledRejection", (e) => failures.push(scenario + ": unhandled: " + (e && e.stack ? e.stack : JSON.stringify(e))));
try {
  await load("main.js");
  await sleep(10);
  await settle();
  await sleep(50);
  await settle();
  await scenarios[scenario]();
} catch (e) {
  failures.push(scenario + ": " + (e && e.stack ? e.stack : String(e)));
}
if (FakeEventSource.last) FakeEventSource.last.close();
// The contrast check is checked too, on text put on the page after the
// scenario: ink in the colour of an edge must be refused, a link
// the stylesheet does not colour must be refused (the link rules are
// taken away for this), and a diff's added line must pass.
{
  const probe = new Element("header");
  probe.className = "help";
  const faint = new Element("span"); faint.className = "self-test-faint"; faint.append("too faint");
  if (!styles) contrast("self-test", []); // the scenario failed before the first look
  styles = [...styles, ...cssRules(".self-test-faint { color: var(--border-strong); }", null, [])];
  const a = new Element("a"); a.setAttribute("href", "#x"); a.append("a link");
  const line = new Element("div"); line.className = "dl add";
  const t = new Element("span"); t.className = "t"; t.append("added line"); line.append(t);
  probe.append(faint, a);
  doc.body.append(probe, line);
  const run = () => { contrastSeen.clear(); const got = []; contrast("self-test", got); return got.join("\n"); };
  let said = run();
  for (const th of ["light", "dark"]) if (!new RegExp('"too faint" is --border-strong on --bg-recessed at .*, ' + th).test(said)) failures.push("contrast self-test: faint ink was not refused, " + th + ": " + said);
  if (/"a link"|"added line"/.test(said)) failures.push("contrast self-test: a passing pair was refused: " + said);
  const kept = styles;
  styles = styles.filter((r) => !r.selectors.some((sel) => sel.parts.length === 1 && sel.parts[0].c.tag === "A"));
  said = run();
  styles = kept;
  if (!/"a link" is drawn in the browser's link blue/.test(said)) failures.push("contrast self-test: an uncoloured link was not refused: " + said);
  const got = [];
  ringSeen.clear();
  const plain = new Element("button"); plain.setAttribute("type", "button"); plain.append("plain");
  const div = new Element("div"); div.onclick = () => {}; div.append("clickable div");
  probe.append(plain, div);
  keyboard("self-test", got);
  said = got.join("\n");
  if (/"plain"/.test(said)) failures.push("keyboard self-test: a plain button was refused: " + said);
  if (!/a div answers clicks but cannot be reached/.test(said)) failures.push("keyboard self-test: a clickable div was not refused: " + said);
  const keptRules = styles;
  styles = styles.filter((r) => !r.selectors.some((sel) => sel.parts.some((p) => p.c.tests.length && /focus/.test(String(p.c.tests[p.c.tests.length - 1])))));
  ringSeen.clear();
  got.length = 0;
  keyboard("self-test", got);
  styles = keptRules;
  if (!/"plain" shows no focus line/.test(got.join("\n"))) failures.push("keyboard self-test: a button with no line was not refused: " + got.join("\n"));
  probe.remove(); line.remove();
}
seen.push("contrast: " + contrastChecked + " kinds of text checked");
process.stdout.write(JSON.stringify({ failures, seen }) + "\n");
process.exit(0);
