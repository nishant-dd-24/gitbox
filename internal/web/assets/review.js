// An action from the press to the answer. Where there is nothing to decide,
// the press was the decision and it is carried out at once (W-04).

import { S, el, byId, button, api } from "./core.js";
import { plural, lab, beginner, managedMode } from "./words.js";
import { problem, lines, working, focusHeading } from "./parts.js";
import { signIn, signInButton } from "./connect.js";
import { drawAll, drawTask, loadStatus, showChanges, undoWord } from "./work.js";
import { editorButton } from "./facts.js";
import { goSettle } from "./combine.js";
import { loadRecovery } from "./history.js";

const nothing = { save: "The checkpoint is not saved yet", upload: "Nothing was uploaded", get: "Nothing new was brought in", combine: "Nothing was combined",
  discard: "Nothing was undone", abort: "Nothing was changed", finish: "Combining is not finished" };

const chosen = () => (S.selected.size ? [...S.selected] : S.status.files.map((f) => f.path));

// startOp asks Gitbox what op would do, and does it, or shows what there is
// to decide. look shows it in any case, with note; connect signs in to
// GitHub if that is what is missing.
export async function startOp(op, { paths, note, look, connect, again } = {}) {
  if (S.doing) return;
  if (op === "save" || op === "discard") paths = paths || chosen();
  else paths = [];
  S.doing = op;
  S.pressed = true;
  S.stepProblem = null;
  if (!look) S.review = null;
  drawAll();
  let rv;
  try {
    rv = await api("plan", { op, paths });
  } catch (e) {
    return show({ op, paths, refused: e });
  }
  Object.assign(rv, { paths, note, look, connect, again });
  if (rv.input !== undefined) rv.text = S.message.trim() || rv.input;
  S.review = rv;
  if (rv.quick && !look || op === "discard" && S.undoing) return runReview();
  show(rv);
}

// show puts a question or a refusal in the place of the state.
function show(rv) {
  S.doing = "";
  S.review = rv;
  S.pressed = true;
  if (S.view !== "workbench") return;
  drawAll();
  focusHeading(byId("task"));
}

// nextStep is the button for the step that solves a refusal, which the API
// names (app.Lead). again does once more what was refused.
function nextStep(e, again) {
  const st = S.status;
  const op = { get: "get", combine: S.state.combines && "combine", save: "save", upload: "upload" }[e.do];
  if (op) return button(lab(op), () => startOp(op), "primary");
  switch (e.do) {
    case "connect":
      return signInButton("primary");
    case "editor":
      return S.state.editor ? editorButton(() => { if (!S.editorProblem) again(); }, "primary") : null;
    case "settle":
      return st && st.combining && st.combining.conflicts.length ? button("Choose", () => { showChanges(); goSettle(); }, "primary") : null;
    case "again":
      return button("Try again", again, "primary");
  }
  return null;
}

// reviewTask is a question or a refusal, in the place of the state.
export function reviewTask(rv) {
  const no = rv.refused;
  const again = () => (rv.op === "finish" ? rv.retry() : startOp(rv.op, { paths: rv.paths, connect: rv.connect }));
  const back = button("Go back", showChanges, "quiet");
  back.disabled = !!S.doing;
  const lead = (title) => el("div", { class: "lead", "data-key": "lead" }, el("h1", { id: "headline", tabindex: "-1", text: title }),
    rv.note ? el("p", { text: rv.note }) : null);
  if (no) {
    const yes = no.stands && no.do !== "connect" && rv.id ? yesButton(rv) : null;
    return [lead(nothing[rv.op] || rv.title), el("div", { class: "asked", "data-key": "no:" + rv.id }, problem(no),
      rv.waiting ? el("p", { text: "Once you are signed in, Gitbox goes on with this by itself." }) : null,
      el("div", { class: "actions" }, yes || nextStep(no, again), back))];
  }
  if (rv.ask) return [lead(rv.title), el("div", { class: "asked", "data-key": "ask:" + rv.id }, rv.ask.map((a) => el("p", { text: a })), answers(rv, back))];
  let msg = null;
  if (rv.input !== undefined) {
    msg = el("textarea", { id: "review-msg", rows: 3, maxlength: 2000, dir: "auto", oninput: (ev) => {
      rv.text = ev.currentTarget.value;
      setMessage(rv.text);
    } });
    msg.value = rv.text;
  }
  return [lead(rv.title), el("div", { class: "asked", "data-key": rv.id },
    rv.explain ? el("p", { class: "second", text: rv.explain }) : null, lines(rv.lines),
    msg ? el("div", {}, el("label", { for: "review-msg", text: beginner() ? "Checkpoint message" : "Commit message" }), msg) : null,
    rv.network && !managedMode() ? el("p", { class: "second small", text: "This reaches GitHub. If Gitbox has no sign-in for it yet, a code to type on your phone appears at the top of this page." }) : null,
    rv.command ? el("p", {}, el("span", { class: "second small", text: "Git command: " }), el("code", { class: "command", text: rv.command })) : null,
    el("div", { class: "actions" }, yesButton(rv), back))];
}

function yesButton(rv) {
  const on = S.doing === rv.op;
  return el("button", { type: "button", class: rv.danger ? "danger filled" : "primary", "aria-disabled": on ? "true" : null, onclick: () => { if (!S.doing) runReview(); } },
    on ? working(rv.yes, "Working\u2026") : rv.yes);
}

// answers are the ways on from what has to be decided: first the one that
// solves it.
function answers(rv, back) {
  const name = (ps) => (ps.length === 1 ? ps[0].slice(ps[0].lastIndexOf("/") + 1) : plural(ps.length, "file"));
  let solve = null;
  let other = "Save anyway";
  if (rv.editor) {
    solve = editorButton(() => { if (!S.editorProblem && !(S.editor && S.editor.unsaved)) startOp(rv.op, { paths: null }); else drawTask(); }, "primary");
    other = "Save without it";
  } else if (rv.whole) {
    solve = button("Include " + name(rv.whole), () => {
      for (const p of rv.whole) S.selected.add(p);
      startOp(rv.op, { paths: [...rv.paths, ...rv.whole] });
    }, "primary");
    other = "Save without it";
  } else if (rv.leave) {
    const rest = rv.paths.filter((p) => !rv.leave.includes(p));
    solve = rest.length ? button("Leave out " + name(rv.leave), () => {
      for (const p of rv.leave) S.selected.delete(p);
      S.choosing = true;
      startOp(rv.op, { paths: rest });
    }, "primary") : null;
  }
  const anyway = button(other, () => runReview());
  for (const b of [solve, anyway]) if (b) b.disabled = !!S.doing;
  return [S.editorProblem ? problem(S.editorProblem) : null,
    S.editorAsked && S.editor && S.editor.unsaved && rv.editor ? S.editor.words.map((w) => el("p", { text: w })) : null,
    el("div", { class: "actions" }, solve, anyway, back)];
}

// runReview carries out what was asked for.
export async function runReview() {
  const rv = S.review;
  if (!rv || S.doing && S.doing !== rv.op) return;
  S.doing = rv.op;
  rv.refused = null;
  rv.waiting = false;
  S.pressed = true;
  if (rv.quick && !rv.look) S.review = null; // the state stays, its button says what goes on
  drawAll();
  let r;
  try {
    r = await api("run", { id: rv.id, text: rv.text || "" });
  } catch (e) {
    return refused(rv, e);
  }
  S.review = null;
  S.undoing = false;
  if (rv.op === "save") {
    setMessage("");
    S.choosing = false;
    S.known = null; // what was left out is among the next changes
  }
  await tell(r, rv.text);
  loadRecovery();
}

// tell shows what an action left, together with the state after it.
export async function tell(r, text) {
  S.told = r.said ? { ...r, text } : null;
  await loadStatus(true);
  if (!S.doing) return;
  S.doing = ""; // a newer look at the project was faster
  drawAll();
}

function refused(rv, e) {
  rv.refused = e;
  if (e.kind === "changed-after-review") {
    S.doing = "";
    // Between two blinks nobody saw anything that could be out of date.
    if (rv.quick && !rv.waited && !rv.again) return startOp(rv.op, { paths: rv.paths, connect: rv.connect, again: true });
    return startOp(rv.op, { paths: rv.paths, note: e.what + " This is how it looks now.", look: true });
  }
  if (e.status === 400) e.stands = true; // only the message is missing
  rv.waiting = e.do === "connect" && !!e.stands;
  rv.waited = rv.waited || rv.waiting;
  show(rv);
  if (rv.connect && rv.waiting) signIn();
  if (!e.stands) loadStatus();
}

// ---- Undoing changes: choose, then one red button that names their number
// (DESIGN_SYSTEM.md, section 9). ----

export function undoTask() {
  const n = S.selected.size;
  const l = S.state.labels.discard;
  const label = undoWord() + (n ? " to " + plural(n, "file") : "");
  const on = S.doing === "discard";
  const go = el("button", { type: "button", class: "danger filled", "data-key": "undo", disabled: !n || !!S.busy && !on || S.ending, "aria-disabled": on ? "true" : null,
    onclick: () => { if (!S.doing) startOp("discard"); } }, on ? working(label, "Undoing\u2026") : label);
  const keep = button("Keep my changes", () => {
    S.selected = new Set(S.status.files.map((f) => f.path));
    showChanges();
  });
  keep.disabled = on;
  return [el("div", { class: "lead", "data-key": "lead" }, el("h1", { id: "headline", tabindex: "-1", text: "Undo which changes?" }), el("p", { text: l.explain })),
    el("div", { class: "actions next", "data-key": "undo-acts" }, go, keep),
    n ? null : el("p", { class: "second small", "data-key": "none", text: "Choose at least one below." }),
    l.command ? el("p", { "data-key": "cmd" }, el("span", { class: "second small", text: "Git command: " }), el("code", { class: "command", text: l.command })) : null];
}

// The message is kept until a checkpoint has it: through refusals, other
// views and, by Gitbox, for a page that is opened again.
export function setMessage(text) {
  S.message = text;
  clearTimeout(S.draft);
  S.draft = setTimeout(() => api("draft", { text }).catch(() => {}), text ? 300 : 0);
}
