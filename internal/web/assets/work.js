// Work: what is, what comes next, where the work is, and what changed
// (docs/product-ux/DESIGN_SYSTEM.md, section 6.1). It changes in place. The
// words of the state come from Gitbox (internal/uiview).

import { drawHome } from "./home.js";
import { drawArrived } from "./arrived.js";
import { S, el, byId, update, button, api } from "./core.js";
import { plural, lab, plain, beginner, managedMode } from "./words.js";
import { problem, lines, setMain, sign, working, waiting, focusHeading, headline } from "./parts.js";
import { signIn, putOff, bring, drop, dropTask } from "./connect.js";
import { drawFacts, saveInEditor } from "./facts.js";
import { drawChanges, loadCounts } from "./rows.js";
import { startOp, reviewTask, undoTask, setMessage } from "./review.js";
import { goSettle, finishCombining } from "./combine.js";
import { openProject, pickTask } from "./open.js";
import { bringBack, bringTask, bringWord } from "./bring.js";

export function drawWork() {
  setMain(el("div", { class: "work" },
    el("section", { class: "task", id: "task", "aria-labelledby": "headline", onpointerleave: () => { S.over = false; if (S.waits) drawTask(); } },
      el("div", { class: "lead", "data-key": "lead" }, headline(S.state.repo.split("/").pop())), waiting(3, "Still reading the project.", loadStatus)),
    el("aside", { class: "where", id: "where", "aria-labelledby": "where-h", hidden: true }),
    el("section", { class: "changes", id: "changes", "aria-labelledby": "changes-h", hidden: true })));
  S.said = "";
  if (S.status) drawAll();
  loadStatus().then(() => {
    const copy = S.toBring;
    S.toBring = null;
    if (copy) bringBack(copy);
  });
  loadEditor();
}

export function drawAll() {
  if (S.view === "home") return drawHome();
  if (S.view === "arrived") return drawArrived();
  if (S.view !== "work" || !S.status) return;
  drawTask();
  drawFacts();
  drawChanges();
}

// What a finished action left stays until the project changes again.
const mark = (st) => JSON.stringify([st.head, st.ahead, st.behind, st.files.map((f) => f.path + f.code)]);

// newest is the last that Gitbox said of the state. Its answers come in any
// order, and an older one may not know what is unsaved in the editor.
export function newest(next) {
  if (!S.next || !(next.nr < S.next.nr)) S.next = next;
  return S.next;
}

// done: what S.doing names is finished, and this is the state after it.
export async function loadStatus(done) {
  const seq = S.statusSeq = (S.statusSeq || 0) + 1;
  let st;
  try {
    st = await api("status");
  } catch (e) {
    if (seq !== S.statusSeq || S.view !== "work" || !byId("task")) return;
    S.status = null; // what was known is not true any more
    byId("where").hidden = byId("changes").hidden = true;
    update(byId("task"), el("div", { class: "lead", "data-key": "lead" }, headline("Gitbox cannot read the project")),
      problem(e), el("div", { class: "actions" }, button("Try again", loadStatus, "primary")));
    return;
  }
  if (seq !== S.statusSeq) return;
  S.status = st;
  st.next = newest(st.next);
  if (done === true) {
    S.doing = "";
    S.pressed = true;
  }
  const paths = new Set(st.files.map((f) => f.path));
  if (!S.known) S.selected = new Set(paths);
  else {
    for (const p of [...S.selected]) if (!paths.has(p)) S.selected.delete(p);
    for (const p of paths) if (!S.known.has(p)) S.selected.add(p);
  }
  S.known = paths;
  if (!paths.size) S.choosing = S.undoing = false;
  if (!st.combining) {
    S.results.clear();
    S.kept = {};
  }
  if (S.told) {
    const now = mark(st);
    if (S.told.mark && S.told.mark !== now) S.told = null;
    else if (!S.doing) S.told.mark = now;
  }
  drawAll();
  loadCounts();
  loadDatabases();
}

// What the user's editor has not saved. Typing changes nothing on the
// disk that Gitbox could watch, so it asks when the page is looked at.
export async function loadEditor() {
  if (!S.state || !S.state.editor || S.view !== "work") return;
  try {
    gotEditor(await api("editor"));
  } catch {
    return; // the next look asks again
  }
}

export function gotEditor(r) {
  S.editor = r;
  const next = r.next && newest(r.next);
  if (next && S.status) S.status.next = next;
  if (S.view === "work" && S.status) {
    drawTask();
    drawFacts();
  }
}

export async function loadDatabases() {
  if (!S.state || !S.state.databases || !["work", "arrived"].includes(S.view)) return;
  try {
    S.databases = (await api("databases")).databases;
  } catch {
    return; // the next look asks again
  }
  if (S.view === "arrived") drawArrived();
  else if (S.view === "work" && S.status) drawFacts();
}

// ---- The task: one headline, one sentence, one main button. ----

// act does what a button of the state stands for.
export function act(what) {
  switch (what) {
    case "save": return startOp("save");
    case "connect-save": return startOp("save", { connect: true });
    case "discard":
      S.undoing = true;
      drawAll();
      return focusHeading(byId("task"));
    case "connect": return signIn();
    case "later": return putOff();
    case "bring": return bring();
    case "decline": return drop();
    case "settle": return goSettle();
    case "finish": return finishCombining();
    case "editor": return saveInEditor();
    case "again": return loadStatus();
    case "repair": return repair();
    case "open": return openProject("editor");
    case "folder": return openProject("folder");
  }
  return startOp(what);
}

// repair takes another program's history out of the folder; saving goes on
// after it.
async function repair() {
  if (S.doing) return;
  S.doing = "repair";
  S.stepProblem = null;
  drawTask();
  try {
    const r = await api("repair", {});
    S.told = { said: r.said, lines: [{ kind: "", text: r.more }] };
  } catch (e) {
    S.stepProblem = e;
  }
  await loadStatus(true);
}

export function drawTask() {
  const box = byId("task");
  if (!box || !S.status) return;
  const n = S.status.next;
  const main = [S.review && S.review.id, S.undoing, S.dropping, !!S.picking, !!S.bringing, n.main && n.main.do].join();
  // What the pointer is about to press does not become something else.
  if (S.over && S.mainWas !== main && !S.pressed) {
    S.waits = true;
    return;
  }
  S.waits = S.pressed = false;
  S.mainWas = main;
  if (S.review || S.undoing || S.dropping) S.picking = S.bringing = null;
  const task = S.review ? reviewTask(S.review) : S.undoing ? undoTask() : S.dropping ? dropTask() : S.bringing ? bringTask(S.bringing) : S.picking ? pickTask(S.picking) : stateTask(n);
  const asks = S.review || S.undoing || S.dropping || S.picking || S.bringing;
  update(box, told(), ...task, asks ? null : hint(n.hint));
  if (!asks) {
    const name = S.state.repo.split("/").pop();
    document.title = !n.title || n.title === name ? name : n.title.endsWith(", " + name) ? n.title : n.title + ", " + name;
  }
  const said = [S.told && S.told.said, byId("headline").textContent].filter(Boolean).join(". ") + ".";
  if (S.said && S.said !== said) byId("live").textContent = said;
  S.said = said;
}

// told is what was just done, with the way back.
export function told() {
  const t = S.told;
  if (!t) return null;
  const undo = t.undo ? button(S.doing === "undo" ? working("Undo", "Undoing") : "Undo", takeBack, "small") : null;
  if (undo) undo.disabled = !!S.busy && S.doing !== "undo" || S.ending;
  const back = t.bring ? button(S.doing === "bring-files" ? working(bringWord(t.files), "Bringing back") : bringWord(t.files), () => bringBack(t.bring), "small") : null;
  if (back) back.disabled = !!S.busy && S.doing !== "bring-files" || S.ending;
  return el("div", { class: "told", "data-key": "told:" + t.said },
    el("p", { class: "said" }, sign("ok"), el("span", { dir: "auto", text: t.said + (undo || back ? "" : ".") }), undo, back),
    t.problem ? problem(t.problem) : null,
    t.lines.length ? lines(t.lines) : null);
}

// hint is what somebody new is told once. Those that no step of theirs ends
// can be closed.
function hint(h) {
  if (!h) return null;
  return el("div", { class: "hint", "data-key": "hint:" + h.id }, el("p", { text: h.text }), !h.close ? null : button("Got it", async () => {
    S.status.next.hint = null;
    drawTask();
    focusHeading(byId("task"));
    try {
      await api("hint", { id: h.id });
    } catch {
      return; // it comes once more
    }
  }, "quiet small"));
}

async function takeBack() {
  if (S.doing) return;
  const t = S.told;
  S.doing = "undo";
  drawTask();
  try {
    const r = await api("undo", { id: t.undo });
    if (r.text !== undefined) setMessage(t.text || r.text);
    S.told = { said: r.said, lines: r.lines };
  } catch (e) {
    S.told = { ...t, undo: "", problem: e, mark: "" };
  }
  await loadStatus(true);
  S.doing = "";
}

function stateTask(n) {
  const lead = el("div", { class: "lead", "data-key": "lead" },
    headline(n.headline),
    n.sentence ? el("p", { dir: "auto", text: n.sentence }) : null,
    n.note ? el("p", { text: n.note }) : null);
  if (!n.main) return [lead];
  if (n.main.do === "save" || n.main.do === "connect-save") return [lead, composer(n)];
  const trouble = S.stepProblem || ["open", "folder"].includes(n.main.do) && S.openProblem;
  return [lead,
    trouble ? el("div", { "data-key": "step-problem" }, problem(trouble)) : null,
    el("div", { class: "actions next", "data-key": "acts" }, mainButton(n.main), n.other ? n.other.map((o) => {
      const b = button(o.label, () => act(o.do), "quiet");
      b.setAttribute("data-key", o.do);
      b.disabled = !!S.doing || !!S.busy || S.ending;
      return b;
    }) : null),
    means(n.main.do),
    ["upload", "get", "combine", "bring"].includes(S.doing) ? el("p", { class: "second longer", "data-key": "longer", text: "This can take a few minutes on a slow connection. Leave Gitbox open; you can go on working meanwhile." }) : null];
}

const doingWords = { repair: "Moving it\u2026", open: "Opening\u2026", folder: "Opening\u2026", save: "Saving\u2026", upload: "Uploading\u2026", get: "Getting the latest\u2026", combine: "Combining\u2026", finish: "Finishing\u2026", bring: "Bringing it back\u2026", connect: "Asking GitHub\u2026" };

function mainButton(m) {
  const own = m.do === "connect-save" ? "save" : m.do;
  const on = S.doing === own;
  // Not disabled while it works: the keyboard would lose its place.
  return el("button", { type: "button", class: "primary", "data-key": "main", id: "main-act", "aria-disabled": on ? "true" : null,
    disabled: !on && (!!S.doing || !!S.busy || S.ending) || own === "save" && !S.selected.size,
    onpointerenter: () => { S.over = true; },
    onclick: () => { if (!S.doing) { S.pressed = true; act(m.do); } } }, on ? working(m.label, doingWords[own]) : m.label);
}

// means explains the operation to those whose words are Git's (D-062).
function means(op) {
  const l = S.state.labels[op];
  return !plain() && S.state.explain && l && l.explain ? el("p", { class: "second small means", "data-key": "means", text: l.explain }) : null;
}

// composer is the one box to fill in: what was done, and the button that
// saves it. An empty box is no mistake; Gitbox has words of its own then.
function composer(n) {
  const msg = el("textarea", { id: "msg", rows: 1, maxlength: 2000, dir: "auto", "aria-describedby": "msg-hint",
    oninput: (ev) => setMessage(ev.currentTarget.value),
    onkeydown: (ev) => {
      if (ev.key !== "Enter" || !(ev.ctrlKey || ev.metaKey)) return;
      ev.preventDefault();
      if (!S.doing && !S.busy && S.selected.size) act(n.main.do);
    } });
  msg.value = S.message;
  const all = S.status.files.length;
  const hint = !S.selected.size ? "Choose at least one file below."
    : S.selected.size < all ? S.selected.size + " of " + plural(all, "file") + " chosen"
      : !S.status.head ? "You can always come back to a checkpoint." : "Ctrl+Enter";
  return el("div", { class: "composer", "data-key": "composer" },
    el("label", { for: "msg", text: beginner() ? "What did you do?" : "Commit message" }), msg,
    el("div", { class: "foot" }, el("p", { class: "second small", id: "msg-hint", text: hint }), mainButton(n.main)));
}

// showChanges goes back to the state, from a question or a refusal.
export function showChanges() {
  S.review = null;
  S.undoing = S.dropping = false;
  S.picking = S.bringing = null;
  S.pressed = true;
  if (S.view !== "work") {
    location.hash = "#work";
    return;
  }
  drawAll();
  focusHeading(byId("task"));
  loadStatus();
}

// toMessage is Ctrl+S: there is one thing to save here, and it wants words.
export function toMessage(ev) {
  if (!(ev.ctrlKey || ev.metaKey) || ev.altKey || ev.shiftKey || ev.key.toLowerCase() !== "s") return;
  ev.preventDefault();
  if (byId("msg")) byId("msg").focus();
}

export const undoWord = () => (managedMode() || beginner() ? "Undo changes" : lab("discard"));
