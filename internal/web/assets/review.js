// An action from the question to the answer.

import { S, el, byId, fill, update, button, api } from "./core.js";
import { plural, lab, beginner, say, managedMode } from "./words.js";
import { problem, lines, focusHeading } from "./parts.js";
import { signInButton } from "./connect.js";
import { syncPaneTabs, loadStatus, editorButton, backToChanges } from "./work.js";
import { goSettle } from "./combine.js";
import { loadRecovery } from "./history.js";

export async function startOp(op, from) {
  const pane = byId("pane");
  if (!pane) return;
  let paths = [];
  if (op === "save" || op === "discard") {
    if (!S.selected.size) S.selected = new Set(S.status.files.map((f) => f.path));
    paths = from && from.paths || [...S.selected];
    if (op === "save" && paths.length === S.status.files.length && paths.length > 10000) paths = [];
  }
  S.paneMode = "review";
  S.pane = "diff";
  syncPaneTabs();
  fill(pane, el("p", { class: "second", role: "status", text: "Reading what this would do." }));
  try {
    S.review = await api("plan", { op, paths });
    S.review.paths = paths;
    S.review.note = from && from.note;
    drawReview();
    focusHeading(byId("pane"));
  } catch (e) {
    S.review = null;
    refusal(pane, e, () => startOp(op, from));
  }
}

// refusal shows why something was not done, with the button that leads on
// and the way back.
export function refusal(node, e, again) {
  fill(node, problem(e), el("div", { class: "actions" }, nextStep(e, again), button("Back to changes", backToChanges)));
}

// nextStep is the button for the step that solves a refusal, which the API
// names (app.Lead). again does once more what was refused.
export function nextStep(e, again) {
  const st = S.status;
  const op = { get: "get", combine: S.state.combines && "combine", save: "save", upload: "upload" }[e.do];
  if (op) return S.view === "workbench" ? button(lab(op), () => startOp(op), "primary") : null;
  switch (e.do) {
    case "connect":
      return signInButton("primary");
    case "editor":
      return S.state.editor ? editorButton(() => { if (!S.editorProblem && again) again(); }, "primary") : null;
    case "settle":
      return st && st.combining && st.combining.conflicts.length ? button("Settle " + plural(st.combining.conflicts.length, "file"), goSettle, "primary") : null;
    case "again":
      return again ? button("Try again", again, "primary") : null;
  }
  return null;
}

// A review stays in S.review from the question to the answer: running,
// refused (and why), or waiting for a sign-in to GitHub.
export function drawReview() {
  const rv = S.review;
  const pane = byId("pane");
  if (!rv || !pane) return;
  S.paneMode = "review";
  let msg = null;
  if (rv.input !== undefined) {
    if (rv.text === undefined) rv.text = S.message.trim() || rv.input;
    msg = el("textarea", { id: "review-msg", rows: 3, maxlength: 2000, oninput: (ev) => {
      rv.text = ev.currentTarget.value;
      setMessage(rv.text);
    } });
    msg.value = rv.text;
  }
  const no = rv.refused;
  const over = no && !no.stands; // a review is used once
  const yes = over || no && no.do === "connect" ? null : button(rv.yes, runReview, rv.danger ? "danger" : "primary");
  const back = button(over ? "Back to changes" : "Go back", backToChanges);
  if (yes) yes.disabled = !!rv.running;
  back.disabled = !!rv.running;
  const managed = managedMode();
  const said = rv.running ? el("p", { class: "second", text: managed ? "Running. " + say("Git", "Gitbox") + " finishes what it has begun, even if this page is closed." : S.state.trusted ? "Running. Git runs as you; an upload or fetch gets a sandbox of its own." : "Running. Each operation gets its own sandbox, taken apart when it ends." })
    : no ? [problem(no), rv.waiting ? el("p", { class: "second", text: "Once you are signed in, Gitbox goes on with this by itself." }) : null] : null;
  const answer = el("div", { role: "status", id: "rv-said" }, said);
  const acts = el("div", { class: "actions", "data-key": "rv-acts" }, yes, no && no.status !== 400 && (over || no.do === "connect") ? nextStep(no, () => startOp(rv.op, rv)) : null, back);
  const sec = el("section", { class: "review" + (rv.danger ? " danger-review" : ""), "aria-labelledby": "rv-h", "data-key": rv.id },
    el("h2", { id: "rv-h", tabindex: "-1", text: rv.title }),
    rv.note ? el("p", { class: "warn", "data-key": "note", text: rv.note }) : null,
    no ? [answer, acts] : null, // why not, and the way on, before the long list
    rv.explain ? el("p", { class: "second", text: rv.explain }) : null,
    lines(rv.lines),
    rv.editor ? el("div", { class: "actions" }, editorButton(() => startOp(rv.op, rv))) : null,
    msg ? el("div", {}, el("label", { for: "review-msg", text: beginner() ? "Checkpoint message" : "Commit message" }), msg) : null,
    rv.network ? el("p", { class: "second small", text: "This reaches GitHub. If Gitbox has no sign-in for it yet, a code to type on your phone appears at the top of this page." }) : null,
    rv.command ? el("p", {}, el("span", { class: "second small", text: "Git command: " }), el("code", { class: "command", text: rv.command })) : null,
    no ? null : [answer, acts]);
  update(pane, sec);
}

// runReview carries the review out that is shown.
export async function runReview() {
  const rv = S.review;
  if (!rv || rv.running) return;
  const box = byId("review-msg");
  if (box && rv.input !== undefined) rv.text = box.value;
  rv.running = true;
  rv.refused = null;
  rv.waiting = false;
  if (S.paneMode === "review") drawReview();
  let r;
  try {
    r = await api("run", { id: rv.id, text: rv.text || "" });
  } catch (e) {
    rv.running = false;
    if (S.review && S.review !== rv) return;
    if (!S.review) { // they looked at a file meanwhile; this comes first
      S.review = rv;
      S.paneMode = "review";
    }
    if (e.kind === "changed-after-review" && S.view === "workbench") {
      return startOp(rv.op, { paths: rv.paths, note: e.what + " This is how it looks now." });
    }
    rv.refused = e;
    if (e.status === 400) e.stands = true; // only the message is missing
    rv.waiting = e.do === "connect" && !!e.stands;
    if (S.paneMode === "review") drawReview();
    if (e.status === 400 && byId("review-msg")) byId("review-msg").focus();
    else if (S.paneMode === "review" && byId("pane")) focusHeading(byId("pane")); // the button that was pressed is gone
    if (!e.stands) loadStatus();
    return;
  }
  if (rv.op === "save") setMessage("");
  if (S.review === rv) S.review = null;
  if (!r.lines.length) return backToChanges(); // files to settle: the page shows them
  if (S.view === "workbench") showResult(rv.title, r.lines);
  else S.told = { title: rv.title, lines: r.lines }; // for when they come back
}

// The message is kept until a checkpoint has it: through refusals, other
// views and, by Gitbox, for a page that is opened again.
export function setMessage(text) {
  S.message = text;
  clearTimeout(S.draft);
  S.draft = setTimeout(() => api("draft", { text }).catch(() => {}), text ? 300 : 0);
}

export function showResult(title, ls) {
  const pane = byId("pane");
  S.paneMode = "result";
  if (!pane) return;
  const sec = el("section", { class: "review", "aria-labelledby": "res-h" },
    el("h2", { id: "res-h", text: title + ": done" }),
    lines(ls),
    el("div", { class: "actions" }, button("Back to changes", backToChanges)));
  fill(pane, sec);
  focusHeading(pane);
  loadStatus();
  loadRecovery();
}

// ---- Combining: the files that both sides changed (D-086 x). One is
// open at a time; the API writes the words and the choices. ----
