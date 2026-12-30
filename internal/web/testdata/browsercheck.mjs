// browsercheck opens the page in an installed Chrome or Edge and checks
// what the stand-in of pagecheck.mjs cannot see: where things are, how
// large they are, whether focus shows, and what really happens to typing
// (docs/product-ux/IMPLEMENTATION_ROADMAP.md, F-09). It drives the browser
// over a pipe of its own, so no port is opened. Node's standard library
// only.
//
// Environment: GITBOX_BROWSER (the program), GITBOX_SCENES (JSON: for each
// scene its base address, cookie and control address), GITBOX_PROFILE (an
// empty directory for the browser), GITBOX_SHOTS (optional: a directory for
// pictures). It prints one JSON object: {"failures": [{"issue", "said"}],
// "seen": [...]}.

import { spawn } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

const scenes = JSON.parse(process.env.GITBOX_SCENES);
const shots = process.env.GITBOX_SHOTS || "";
const failures = [];
const seen = [];
const fail = (issue, said) => failures.push({ issue, said });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// ---- The browser. ----

const args = ["--headless=new", "--remote-debugging-pipe", "--no-first-run", "--no-default-browser-check",
  "--disable-extensions", "--disable-sync", "--disable-background-networking", "--disable-component-update", "--force-device-scale-factor=1"];
const waiting = new Map();
const pages = new Map();
let browser = null;
let trouble = "";
let gone = true;
let ids = 0;

function start(profile) {
  const b = spawn(process.env.GITBOX_BROWSER, [...args, "--user-data-dir=" + profile, "about:blank"], { stdio: ["ignore", "ignore", "pipe", "pipe", "pipe"] });
  browser = b;
  trouble = "";
  gone = false;
  const stop = () => {
    if (browser !== b) return; // an earlier try
    gone = true;
    for (const w of [...waiting.values()]) w.no(new Error("the browser ended: " + trouble));
    waiting.clear();
  };
  b.stderr.on("data", (d) => { trouble = (trouble + d).slice(-2000); });
  b.on("error", (e) => { trouble += e.message; stop(); });
  b.on("exit", stop);
  b.stdio[3].on("error", () => {});
  let buf = Buffer.alloc(0);
  b.stdio[4].on("error", () => {});
  b.stdio[4].on("data", (d) => {
    buf = Buffer.concat([buf, d]);
    for (let i; (i = buf.indexOf(0)) >= 0;) {
      const m = JSON.parse(buf.subarray(0, i).toString("utf8"));
      buf = buf.subarray(i + 1);
      const w = m.id && waiting.get(m.id);
      if (w) {
        if (m.error) w.no(new Error(w.method + ": " + m.error.message));
        else w.ok(m.result);
      } else if (m.method === "Runtime.exceptionThrown" && pages.has(m.sessionId)) {
        const x = m.params.exceptionDetails;
        pages.get(m.sessionId).errors.push((x.exception && x.exception.description) || x.text);
      } else if (pages.has(m.sessionId)) {
        const { asked } = pages.get(m.sessionId), x = m.params;
        if (m.method === "Network.requestWillBeSent") asked.set(x.requestId, x.request.url);
        else if (m.method === "Network.loadingFinished") asked.delete(x.requestId);
        else if (m.method === "Network.loadingFailed") asked.set(x.requestId, asked.get(x.requestId) + " (" + x.errorText + ")");
      }
    }
  });
}

// send asks the browser. One that does not answer is a failure with a name,
// not a test that hangs.
function send(method, params = {}, sessionId, ms = 30000) {
  if (gone) return Promise.reject(new Error("the browser ended: " + trouble));
  const id = ++ids;
  return new Promise((ok, no) => {
    const done = (f) => (x) => { clearTimeout(late); waiting.delete(id); f(x); };
    const late = setTimeout(() => waiting.get(id).no(new Error(method + ": no answer from the browser in " + ms / 1000 + " s. " + trouble)), ms);
    waiting.set(id, { ok: done(ok), no: done(no), method });
    browser.stdio[3].write(JSON.stringify({ id, method, params, sessionId }) + "\0");
  });
}

// On Windows two accounts that start a browser at the same moment without a
// desktop, as in the test PC's SSH sessions, get in each other's way. The
// browser may then answer for itself, but none of its pages does.
async function startBrowser() {
  for (let n = 1; ; n++) {
    start(process.env.GITBOX_PROFILE + "/" + n);
    try {
      const version = await send("Browser.getVersion", {}, undefined, 15000);
      const { targetId } = await send("Target.createTarget", { url: "about:blank" }, undefined, 10000);
      const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true }, undefined, 10000);
      await send("Page.enable", {}, sessionId, 10000);
      await send("Target.closeTarget", { targetId }, undefined, 10000);
      return version;
    } catch (e) {
      browser.kill();
      if (n === 3) throw e;
      await sleep(1000 * n);
    }
  }
}

// open gives a page of its own, signed in to a scene, in a window of its own:
// scenes share an address, and so would share their cookies.
async function open(scene, { signedIn = true } = {}) {
  const { browserContextId } = await send("Target.createBrowserContext");
  const { targetId } = await send("Target.createTarget", { url: "about:blank", browserContextId });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const p = { scene, errors: [], asked: new Map(), name: scene.name };
  pages.set(sessionId, p);
  p.send = (m, x) => send(m, x, sessionId);
  await Promise.all([p.send("Page.enable"), p.send("Runtime.enable"), p.send("Network.enable"), p.send("Emulation.setFocusEmulationEnabled", { enabled: true })]);
  if (signedIn) {
    const [name, value] = scene.cookie.split("=");
    await p.send("Network.setCookie", { name, value, url: scene.base + "/", httpOnly: true, sameSite: "Strict" });
  }
  p.eval = async (f, ...a) => {
    const r = await p.send("Runtime.evaluate", { expression: "(" + f + ")(" + a.map((x) => JSON.stringify(x)).join(",") + ")", awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(scene.name + ": " + ((r.exceptionDetails.exception && r.exceptionDetails.exception.description) || r.exceptionDetails.text));
    return r.result.value;
  };
  p.until = async (f, ms, ...a) => {
    for (const end = Date.now() + ms; Date.now() < end; await sleep(50)) if (await p.eval(f, ...a).catch(() => false)) return true;
    return false;
  };
  p.size = (width, height, scale = 1) => p.send("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: scale, mobile: false });
  p.media = (o) => p.send("Emulation.setEmulatedMedia", { features: Object.entries(o).map(([name, value]) => ({ name, value })) });
  p.theme = (t) => p.eval((t) => { document.documentElement.dataset.theme = t; }, t);
  p.key = async (key, code, text) => {
    await p.send("Input.dispatchKeyEvent", { type: text ? "keyDown" : "rawKeyDown", key, code: key, windowsVirtualKeyCode: code, text });
    await p.send("Input.dispatchKeyEvent", { type: "keyUp", key, code: key, windowsVirtualKeyCode: code });
  };
  p.press = async (text, within = "body") => {
    const at = await p.eval((text, within) => {
      const b = [...document.querySelectorAll(within + " button, " + within + " a")].find((e) => e.getClientRects().length && !e.disabled && e.textContent.trim() === text);
      if (!b) return null;
      b.scrollIntoView({ block: "nearest" });
      const r = b.getBoundingClientRect();
      return { x: r.x + r.width / 2, y: r.y + r.height / 2 };
    }, text, within);
    if (!at) throw new Error(scene.name + ": nothing to press named " + text);
    for (const type of ["mouseMoved", "mousePressed", "mouseReleased"]) await p.send("Input.dispatchMouseEvent", { type, ...at, button: type === "mouseMoved" ? "none" : "left", clickCount: type === "mouseMoved" ? 0 : 1 });
  };
  p.shot = async (name) => {
    if (!shots) return;
    const { data } = await p.send("Page.captureScreenshot", { format: "png" });
    fs.writeFileSync(path.join(shots, name + ".png"), Buffer.from(data, "base64"));
  };
  p.go = async (to = "/") => {
    await p.send("Page.navigate", { url: scene.base + to });
    // An outline (.waiting) stands where an answer of Gitbox's is still to come.
    if (!(await p.until(() => document.readyState === "complete" && document.fonts.status === "loaded" && !document.querySelector("#loading, .waiting"), 20000))) throw new Error(scene.name + ": " + to + " did not open: " + await p.stands());
    await p.still();
  };
  // stands says how far a page came that did not open.
  p.stands = async () => {
    const at = await p.eval(() => {
      const w = document.querySelector("#loading, .waiting");
      return location.href + " is " + document.readyState + ", its fonts " + document.fonts.status + (w ? ", and it says: " + w.textContent : "");
    }).catch((e) => e.message);
    return at + "; no answer yet to: " + ([...p.asked.values()].join(" ") || "nothing");
  };
  // still waits until the page has stopped changing.
  p.still = () => p.eval(() => new Promise((done) => {
    let t = setTimeout(end, 150);
    const o = new MutationObserver(() => { clearTimeout(t); t = setTimeout(end, 150); });
    const last = setTimeout(end, 3000);
    function end() { o.disconnect(); clearTimeout(last); requestAnimationFrame(() => done(true)); }
    o.observe(document.documentElement, { subtree: true, childList: true, characterData: true, attributes: true });
  }));
  p.tell = async (what) => {
    const r = await fetch(scene.control + "/" + what, { method: "POST" });
    if (!r.ok) throw new Error(scene.name + ": the test would not " + what);
  };
  return p;
}

// ---- What is measured, in the page. ----

const box = (sel) => {
  const e = [...document.querySelectorAll(sel)].find((x) => x.getClientRects().length);
  if (!e) return null;
  const r = e.getBoundingClientRect();
  return { top: Math.round(r.top), bottom: Math.round(r.bottom), left: Math.round(r.left), right: Math.round(r.right), text: e.textContent.trim().slice(0, 40), w: innerWidth, h: innerHeight };
};
const wide = () => document.documentElement.scrollWidth - document.documentElement.clientWidth;
const visibleText = () => document.body.innerText;

// textSizes finds text and controls that are not in the size they were
// designed for (DESIGN_SYSTEM.md, sections 4 and 6.2).
const textSizes = () => {
  const out = new Set();
  const say = (e, what) => out.add(e.tagName.toLowerCase() + (typeof e.className === "string" && e.className ? "." + e.className.trim().split(/\s+/).join(".") : "") + ' "' + e.textContent.trim().replace(/\s+/g, " ").slice(0, 30) + '" ' + what);
  for (const e of document.body.querySelectorAll("*")) {
    if (!e.getClientRects().length || e.closest(".visually-hidden, option")) continue;
    const size = parseFloat(getComputedStyle(e).fontSize);
    if ([...e.childNodes].some((n) => n.nodeType === 3 && n.data.trim()) && size < 13) say(e, "is " + size + " pixels");
    if (e.tagName === "P" && !e.className && !e.closest(".small, .where, .told, .strip, .event, .help, .hint") && size !== 16) say(e, "is a sentence of " + size + " pixels");
    if (e.tagName === "BUTTON" && !e.matches(".link, .row, .small")) {
      const h = Math.round(e.getBoundingClientRect().height);
      if (size !== 15) say(e, "is a button with text of " + size + " pixels");
      if (h < 36) say(e, "is a button " + h + " pixels high");
    }
  }
  return [...out];
};

// edges finds fields whose edge has less than 3 to 1 against what is
// inside or around them.
const edges = () => {
  const rgb = (s) => { const m = s.match(/[\d.]+/g).map(Number); return { c: m.slice(0, 3), a: m.length > 3 ? m[3] : 1 }; };
  const lum = (c) => { const f = c.map((v) => { v /= 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; }); return 0.2126 * f[0] + 0.7152 * f[1] + 0.0722 * f[2]; };
  const ratio = (a, b) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05); };
  const paper = (e) => { for (; e; e = e.parentElement) { const b = rgb(getComputedStyle(e).backgroundColor); if (b.a > 0.99) return b.c; } return [255, 255, 255]; };
  const out = [];
  for (const e of document.querySelectorAll('textarea, select, input:not([type="checkbox"]):not([type="radio"])')) {
    if (!e.getClientRects().length) continue;
    if (e.placeholder) {
      const r = ratio(rgb(getComputedStyle(e, "::placeholder").color).c, paper(e));
      if (r < 4.5) out.push(e.tagName.toLowerCase() + "#" + e.id + ": the words in the empty field have " + r.toFixed(2) + " to 1");
    }
    const field = e.closest(".composer") || e; // its edge is that of the box
    const edge = rgb(getComputedStyle(field).borderTopColor).c;
    for (const [where, p] of [["inside", paper(e)], ["around", paper(field.parentElement)]]) {
      const r = ratio(edge, p);
      if (r < 3) out.push(e.tagName.toLowerCase() + "#" + e.id + ": " + r.toFixed(2) + " to 1 against what is " + where);
    }
  }
  return out;
};

const stopNow = () => {
  const e = document.activeElement;
  if (!e || e === document.body) return null;
  const c = getComputedStyle(e);
  return { at: [...document.querySelectorAll("*")].indexOf(e), name: e.tagName.toLowerCase() + ' "' + (e.getAttribute("aria-label") || (e.labels && e.labels[0] && e.labels[0].textContent) || e.textContent || e.id).trim().replace(/\s+/g, " ").slice(0, 40) + '"',
    seen: c.outlineStyle !== "none" && parseFloat(c.outlineWidth) >= 2 };
};

// ---- The checks. Each names the issue of docs/product-ux/UX_AUDIT.md. ----

const views = ["#work", "#history", "#details"];
const sizes = [[360, 740], [768, 1024], [1280, 800], [1440, 900]];

// lookAt takes a view in both themes and all sizes, and measures it. into
// is what the picture begins with.
const lookAt = (p) => async (where, into) => {
  for (const theme of ["light", "dark"]) {
    await p.theme(theme);
    for (const s of await p.eval(edges)) fail("UX-34", where + ", " + theme + ": " + s);
    for (const [w, h] of sizes) {
      await p.size(w, h);
      await p.still();
      const more = await p.eval(wide);
      if (more > 0) fail("", where + ", " + w + "x" + h + ": the page is " + more + " pixels wider than the window");
      if (into) await p.eval((s) => { document.querySelector(s).scrollIntoView(); }, into);
      await p.shot("steps-" + where + "-" + theme + "-" + w);
    }
  }
  for (const s of await p.eval(textSizes)) fail("UX-21", where + ": " + s);
  await p.theme("light");
  await p.size(1280, 800);
  await p.still();
};

const checks = {
  // UX-01: the button that saves is on the first screen.
  async place(p) {
    await p.go();
    for (const [w, h] of [[1280, 800], [1366, 768], [1440, 900]]) {
      await p.size(w, h);
      await p.still();
      const b = await p.eval(box, "button.primary");
      const at = p.name + ", Work, " + w + "x" + h;
      if (!b) fail("UX-01", at + ": there is no main button");
      else if (b.top < 0 || b.bottom > 370 || b.left < 0 || b.right > b.w) fail("UX-01", at + ': "' + b.text + '" ends at ' + b.bottom + " of " + b.h);
      await p.shot(p.name + "-" + w);
    }
    // Twice the text size: what is to do comes before what is to read.
    await p.size(640, 400, 2);
    await p.still();
    const b = await p.eval(box, "button.primary"), list = await p.eval(box, "button.row");
    const nav = await p.eval(box, ".bar nav"), end = await p.eval(box, ".bar #end");
    if (nav.top < end.bottom) fail("UX-39", p.name + ", Work at 200 %: the places are not below the way out");
    if (b && list && b.top > list.top) fail("UX-01", p.name + ', Work at 200 %: "' + b.text + '" comes after the list of files');
    await p.shot(p.name + "-200");
  },

  // Everything stands in the width of the window, in both themes.
  async fits(p) {
    for (const v of views) {
      await p.size(1280, 800);
      await p.go("/" + v);
      for (const theme of ["light", "dark"]) {
        await p.theme(theme);
        for (const [w, h] of [[320, 640], ...sizes]) {
          await p.size(w, h);
          await p.still();
          const more = await p.eval(wide);
          if (more > 0) fail("", p.name + ", " + v + ", " + w + "x" + h + ": the page is " + more + " pixels wider than the window");
          const bars = await p.eval(() => { const e = document.documentElement, m = document.getElementById("main"); return e.scrollHeight > e.clientHeight && m.scrollHeight > m.clientHeight + 1; });
          if (bars) fail("", p.name + ", " + v + ", " + w + "x" + h + ": two scroll bars");
          // UX-39: one row from 768 pixels, two below.
          const rows = await p.eval(() => new Set([...document.querySelectorAll(".bar .repo, .bar a, .bar button")].filter((e) => e.getClientRects().length).map((e) => { const r = e.getBoundingClientRect(); return Math.round((r.top + r.bottom) / 20); })).size);
          if (rows !== (w < 768 ? 2 : 1)) fail("UX-39", p.name + ", " + v + ", " + w + ": the bar has " + rows + " rows");
          await p.shot(p.name + "-" + v.slice(1) + "-" + theme + "-" + w);
        }
      }
    }
  },

  // UX-21: text and controls have the size they were designed for. UX-34:
  // the edge of a field can be seen.
  async measures(p) {
    await p.size(1280, 800);
    for (const v of [...views, "end"]) {
      if (v === "end") {
        await p.press("End session", "header");
        await p.until(() => /Keep working/.test(document.body.innerText), 5000);
        await p.still();
      } else await p.go("/" + v);
      for (const s of await p.eval(textSizes)) fail("UX-21", p.name + ", " + v + ": " + s);
      for (const theme of ["light", "dark"]) {
        await p.theme(theme);
        for (const s of await p.eval(edges)) fail("UX-34", p.name + ", " + v + ", " + theme + ": " + s);
      }
    }
  },
  async login(p) {
    await p.size(1280, 800);
    await p.go("/login");
    for (const s of await p.eval(textSizes)) fail("UX-21", "the sign-in page: " + s);
    for (const theme of ["light", "dark"]) {
      await p.theme(theme);
      for (const s of await p.eval(edges)) fail("UX-34", "the sign-in page, " + theme + ": " + s);
      await p.shot("login-" + theme);
    }
    await stops(p, "the sign-in page");
  },

  // The views that have no address: a refusal, the end, and the level.
  async steps(p) {
    const look = lookAt(p);
    await p.size(1280, 800);
    await p.go();
    await look("connect");
    await p.tell("code");
    await p.until(() => !!document.querySelector(".qr"), 5000);
    await p.still();
    await look("phone");
    await p.tell("nocode");
    await p.until(() => !!document.getElementById("headline"), 5000);
    await p.press("Not now");
    await p.until(() => !!document.getElementById("msg"), 5000);
    await p.press("Undo changes");
    await p.until(() => /Undo which/.test(document.getElementById("headline").textContent), 5000);
    await p.still();
    await look("undo");
    // Undone, and back again: two files were changed since.
    const act = "#task button.primary, #task button.danger";
    await p.press((await p.eval(box, act)).text, "#task");
    await p.until(() => /Bring it back/.test(document.body.innerText), 5000);
    await p.still();
    await look("undone");
    await p.press("Bring it back");
    await p.until(() => /Which ones do you want/.test(document.body.innerText), 5000);
    await p.still();
    await look("which");
    await p.press("Bring back 1 file");
    await p.until(() => /Brought back/.test(document.body.innerText), 5000);
    await p.still();
    await look("brought");
    // Every kind of row, open: before and now, a new file, one of many files.
    await p.press("Register pageRegister.aspx, Register.aspx.cs, Register.aspx.designer.csNew");
    await p.until(() => !!document.querySelector(".ba"), 5000);
    await p.still();
    await look("open");
    await p.press("Save checkpoint");
    if (!(await p.until(() => /does not know your name/.test(document.getElementById("task").innerText), 5000))) fail("UX-12", "a save without a name is not refused");
    await look("refused");
    const b = await p.eval(box, "#task button.primary");
    if (!b || b.top < 0 || b.bottom > b.h) fail("UX-12", "the button that leads on is not on the first screen: " + JSON.stringify(b));
    await p.press("End session", "header");
    await p.until(() => /End anyway/.test(document.body.innerText), 5000);
    await look("leaving");
  },

  // What happened, with lines open, and the help over a view with a list.
  async history(p) {
    const look = lookAt(p);
    await p.size(1280, 800);
    await p.go("/#history");
    await p.until(() => !!document.querySelector(".event"), 5000);
    await look("history");
    await p.eval(() => { for (const b of document.querySelectorAll(".event button.what")) if (/Undid the changes|Registration page|a long message/.test(b.textContent)) b.click(); });
    await p.until(() => document.querySelectorAll(".event .touched").length >= 2, 5000);
    await p.still();
    await look("history-open");
    // Help, over a view with a list.
    await p.press("Help", "header");
    await look("help");
  },

  // Both sides changed the same files, and then the end with all of it safe.
  // Home: the first time, with projects, an account's list and a download.
  async home(p) {
    const look = lookAt(p);
    const shows = async (re) => { if (!(await p.until((s) => new RegExp(s).test(document.body.innerText), 6000, re))) fail("S-01", p.name + ": the page does not show " + re); await p.still(); };
    await p.size(1280, 800);
    await p.go();
    if (p.name === "home-first") {
      await shows("three steps");
      await p.press("Or paste its address");
      await p.still();
      await look("first");
      await p.press("Sign in to GitHub");
      await shows("ABCD-1231");
      await p.press("Get a new code");
      await shows("Where is your project");
      await look("choose");
      return;
    }
    await shows("GitHub has all of it");
    await look("list");
    await p.press("Get another project from GitHub");
    await shows("ABCD-1231");
    await look("again");
    await p.press("Get a new code");
    await shows("Your other projects");
    await look("others");
    await p.press("Paste an address");
    await p.send("Input.insertText", { text: "octo/Slow" });
    await p.press("Get the project");
    await shows("12.4 MB");
    await look("download");
    await p.press("Stop");
    await shows("Stopped");
    await look("stopped");
  },
  // The way of a folder to GitHub.
  async toGitHub(p) {
    const look = lookAt(p);
    const shows = async (re) => { if (!(await p.until((s) => new RegExp(s).test(document.body.innerText), 6000, re))) fail("S-06", p.name + ": the page does not show " + re); await p.still(); };
    await p.size(1280, 800);
    await p.go();
    await p.press("Sign in to GitHub");
    await shows("Where is your project");
    if (p.name === "place-not") {
      await p.press("On this PC");
      await shows("There is no Visual Studio project");
      await look("none");
      await p.press("Choose another folder");
      await shows("one folder up");
      await look("above");
      await p.press("Use that folder");
      await shows("Save everything");
      await look("held");
      return;
    }
    await look("where");
    await p.press("On this PC");
    await shows("is ready to go to GitHub");
    await look("ready");
    await stops(p, "a folder that is ready");
    await p.media({});
    await p.press("Put it on GitHub");
    await shows("Make a place for it");
    await look("make");
    await p.press("I pressed Create repository");
    await shows("Let Gitbox use it");
    await look("allow");
    await p.press("Look again");
    await shows("Waiting for");
    await look("wait");
    await p.press("Look again");
    await shows("Which one is it");
    await look("which");
  },
  async arrived(p) {
    const look = lookAt(p);
    await p.size(1280, 800);
    await p.go();
    if (!(await p.until(() => /Your old folder/.test(document.body.innerText), 6000))) fail("S-06", p.name + ": the last page is not there");
    await p.still();
    await look(p.name + "-end");
    await stops(p, p.name);
  },
  async combining(p) {
    const look = lookAt(p);
    await p.size(1280, 800);
    await p.go();
    await p.until(() => !!document.querySelector(".facts"), 5000);
    await p.press("Get latest", "#where");
    await p.until(() => !!document.querySelector(".versions"), 5000);
    await p.still();
    await look("combine");
    for (const [i, what] of ["Keep both", "Keep Rohan Iyer's version", "Keep your version", "Keep Rohan Iyer's version"].entries()) {
      await p.press(what);
      if (!(await p.until((n) => document.querySelectorAll(".settled").length === n && !document.querySelector(".waiting"), 10000, i + 1))) fail("", "combining: after " + what + " the next file does not open");
      await p.still();
      if (i === 0) await look("result", ".settled");
    }
    await look("chosen", ".settled");
    await p.press("Finish combining");
    await p.until(() => /Combined/.test(document.getElementById("task").innerText), 5000);
    await p.still();
    await look("combined");
    await p.press("End session", "header");
    if (!(await p.until(() => /You can close this window/.test(document.body.innerText), 10000))) fail("UX-09", "with everything on GitHub the session does not end by itself");
    await look("ended");
  },

  // The pages after a break.
  // Into Visual Studio: the next step when nothing waits, which solution,
  // and what was done.
  async opens(p) {
    const click = (label) => p.eval(`() => { const b = [...document.querySelectorAll("button")].find((b) => b.textContent.trim() === ${JSON.stringify(label)}); if (b) b.click(); return !!b; }`);
    const steps = [["done", null], ["which", "Open in Visual Studio"], ["started", "Import & Export.sln"]];
    await p.size(1280, 740);
    await p.go("/");
    for (const [name, label] of steps) {
      if (label && !(await click(label))) fail("", "opens: no button " + label);
      await p.still();
      for (const theme of ["light", "dark"]) {
        await p.theme(theme);
        for (const w of [360, 768, 1280]) {
          await p.size(w, 740);
          await p.still();
          if ((await p.eval(wide)) > 0) fail("", "opens " + name + ", " + w + ": wider than the window");
          for (const s of await p.eval(textSizes)) fail("UX-21", "opens " + name + ": " + s);
          await p.shot("opens-" + name + "-" + theme + "-" + w);
        }
      }
    }
  },
  async breaks(p) {
    for (const to of ["/login", "/login?opened", "/login?code"]) {
      await p.size(1280, 800);
      await p.go(to);
      const name = to.replace(/\W+/g, "-").slice(1);
      for (const s of await p.eval(textSizes)) fail("UX-21", to + ": " + s);
      for (const theme of ["light", "dark"]) {
        await p.theme(theme);
        for (const s of await p.eval(edges)) fail("UX-34", to + ", " + theme + ": " + s);
        for (const w of [360, 1280]) {
          await p.size(w, 740);
          await p.still();
          if ((await p.eval(wide)) > 0) fail("", to + ", " + w + ": wider than the window");
          await p.shot("break-" + name + "-" + theme + "-" + w);
        }
      }
      await stops(p, "break " + name, 1);
      await p.media({});
    }
  },

  // UX-24: with the keyboard one sees where one is, also in a contrast
  // theme of Windows, which draws no shadow.
  async focus(p) {
    await p.size(1280, 800);
    await p.go();
    await stops(p, p.name + ", Work");
  },

  // UX-02: what is typed stays, and so does the keyboard.
  async typing(p) {
    await p.size(1280, 800);
    await p.go();
    const text = "Registration page";
    const typeInto = async (id, where) => {
      await p.eval((id) => { const e = document.getElementById(id); e.focus(); e.value = ""; e.dispatchEvent(new Event("input")); }, id);
      for (const [i, c] of [...text].entries()) {
        await p.send("Input.insertText", { text: c });
        if (i % 2) await p.tell("changed");
        await sleep(25);
      }
      await p.still();
      const now = await p.eval((id) => { const e = document.getElementById(id); return { value: e && e.value, here: !!e && document.activeElement === e, at: e && e.selectionStart }; }, id);
      if (now.value !== text || !now.here || now.at !== text.length) fail("UX-02", where + ': of "' + text + '" the box has "' + now.value + '"' + (now.here ? "" : ", and the keyboard is elsewhere"));
    };
    await typeInto("msg", "the message box, while files change");
    // The keyboard on a row of the list, while a new file comes above it.
    const row = await p.eval(() => { const b = document.querySelectorAll("button.row")[2]; b.focus(); return b.dataset.row; });
    await p.tell("add");
    if (!(await p.until(() => /About\.aspx/.test(document.getElementById("changes").innerText), 5000))) fail("UX-02", "the list does not show a new file");
    await p.still();
    const now = await p.eval(() => { return document.activeElement && document.activeElement.dataset.row; });
    if (now !== row) fail("UX-02", "the list, after a new file came: the keyboard is on " + now + ", not on " + row);
    // Two arrows and Enter open the row two below.
    await p.key("ArrowDown", 40);
    await p.key("ArrowDown", 40);
    await p.key("Enter", 13, "\r");
    if (!(await p.until(() => document.activeElement.getAttribute("aria-expanded") === "true", 3000))) fail("UX-38", "the keyboard does not open a row");
    await p.still();
    await p.shot("typing");
  },

  // UX-03: the page says when Gitbox is no longer there.
  async closed(p) {
    await p.size(1280, 800);
    await p.go();
    const from = Date.now();
    await p.tell("stop");
    const told = await p.until(() => { const c = document.getElementById("closed"); return !!c && c.getClientRects().length > 0 && document.getElementById("main").inert; }, 10000);
    if (!told) fail("UX-03", "Work, 10 seconds after Gitbox stopped: the page still shows the old status as if it were true");
    else seen.push("closed after " + ((Date.now() - from) / 1000).toFixed(1) + " s: " + (await p.eval(() => document.getElementById("closed").innerText.replace(/\s+/g, " "))));
    await p.shot("closed");
  },
};

async function stops(p, where, least = 2) {
  for (const scheme of ["light", "dark"]) {
    await p.media({ "forced-colors": "active", "prefers-color-scheme": scheme });
    await p.eval(() => { if (document.activeElement) document.activeElement.blur(); });
    let first = null, n = 0, out = 0;
    for (let i = 0; i < 80; i++) {
      await p.key("Tab", 9);
      const s = await p.eval(stopNow);
      if (!s && ++out < 2) continue; // past the last stop, once round
      if (!s || s.at === first) break;
      if (first === null) first = s.at;
      n++;
      if (!s.seen) fail("UX-24", where + ", high contrast, " + scheme + ": nothing shows that the keyboard is on " + s.name);
    }
    if (n < least) fail("UX-24", where + ": Tab reached " + n + " places");
    seen.push(where + ", " + scheme + ": " + n + " stops");
    await p.shot(where.replace(/\W+/g, "-") + "-contrast-" + scheme);
  }
}

// ---- All scenes, side by side. ----

let code = 0;
try {
  await startBrowser();
  await Promise.all(scenes.map(async (s) => {
    const p = await open(s, { signedIn: s.check !== "login" && s.check !== "breaks" });
    try {
      await checks[s.check](p);
    } catch (e) {
      fail("", s.name + ": " + (e && e.stack ? e.stack : e));
    }
    for (const e of p.errors) fail("", s.name + ": the page's script failed: " + e);
  }));
  await Promise.race([send("Browser.close"), sleep(3000)]);
} catch (e) {
  fail("", String(e && e.stack ? e.stack : e));
  code = 1;
}
if (!gone) browser.kill();
process.stdout.write(JSON.stringify({ failures, seen }) + "\n", () => process.exit(code));
