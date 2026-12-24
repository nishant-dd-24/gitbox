// The workbench (spec C): files, message, the one main action.

import { S, el, byId, fill, update, button, api } from "./core.js";
import { plural, middle, lab, beginner, plain, say } from "./words.js";
import { problem, setMain } from "./parts.js";
import { backupNote } from "./connect.js";
import { loadDiff } from "./changes.js";
import { startOp, drawReview, setMessage, showResult } from "./review.js";
import { goSettle, drawSettle, finishCombining } from "./combine.js";

export function syncPaneTabs() {
  const split = byId("split");
  if (!split) return;
  split.dataset.pane = S.pane;
  for (const b of split.querySelectorAll(".panes-tabs button")) b.setAttribute("aria-pressed", String(b.dataset.pane === S.pane));
}

export function drawWorkbench() {
  S.paneMode = S.review ? "review" : "diff";
  const tabs = el("div", { class: "panes-tabs", role: "group", "aria-label": "Show" },
    el("button", { type: "button", "data-pane": "files", id: "tab-files", onclick: () => { S.pane = "files"; syncPaneTabs(); } }, "Files"),
    el("button", { type: "button", "data-pane": "diff", onclick: () => { S.pane = "diff"; syncPaneTabs(); } }, say("Diff", "Changes")));
  const rail = el("aside", { class: "rail", "aria-label": "Changed files" },
    el("div", { class: "rail-head", id: "rail-head" }, el("p", { class: "second", text: say("Reading the workspace.", "Reading the project.") })),
    el("div", { class: "composer", id: "composer" }),
    el("div", { class: "files", id: "files" }));
  const pane = el("section", { class: "pane", id: "pane", "aria-label": "Changes" });
  setMain(el("div", { class: "split", id: "split" }, el("h1", { class: "visually-hidden", text: "Workbench" }), tabs, rail, pane));
  syncPaneTabs();
  if (S.review && S.review.refused && !S.review.refused.stands) S.review = null;
  if (S.review) drawReview();
  else if (S.told) {
    const t = S.told;
    S.told = null;
    return showResult(t.title, t.lines);
  }
  loadStatus();
  loadEditor();
}

export async function loadStatus() {
  let st;
  try {
    st = await api("status");
  } catch (e) {
    if (byId("rail-head")) fill(byId("rail-head"), problem(e), el("div", { class: "actions" }, button("Try again", loadStatus)));
    return;
  }
  S.status = st;
  const paths = new Set(st.files.map((f) => f.path));
  if (!S.known) S.selected = new Set(paths);
  else {
    for (const p of [...S.selected]) if (!paths.has(p)) S.selected.delete(p);
    for (const p of paths) if (!S.known.has(p)) S.selected.add(p);
  }
  S.known = paths;
  if (S.view !== "workbench") return;
  drawRail();
  drawActions();
  if (S.paneMode === "settle" && !st.combining) S.paneMode = "diff"; // finished elsewhere
  if (S.paneMode === "settle") {
    if (S.settling !== st.combining.conflicts.join("\n")) drawSettle();
  } else if (S.paneMode === "diff") {
    if (st.combining && !S.shown) drawSettle();
    else loadDiff();
  }
  loadDatabases();
}

// What the user's editor has not saved. Typing changes nothing on the
// disk that Gitbox could watch, so it asks when the page is looked at.
export async function loadEditor() {
  if (!S.state || !S.state.editor || S.view !== "workbench") return;
  try {
    S.editor = await api("editor");
  } catch {
    return; // the next look asks again
  }
  if (S.view === "workbench" && S.status) drawRail();
}

export function editorButton(then, cls) {
  const b = button("Save in " + S.state.editor, async (ev) => {
    ev.currentTarget.disabled = true;
    ev.currentTarget.textContent = "Saving in " + S.state.editor;
    try {
      S.editor = await api("editor/save", {});
      S.editorProblem = null;
    } catch (e) {
      S.editorProblem = e;
    }
    await loadStatus();
    if (then) then();
  }, cls);
  // Not while busy: a review is drawn before the page hears that reading
  // it is over, and nothing would switch the button on again. Pressed too
  // early, Gitbox says what is still running.
  b.disabled = S.ending;
  return b;
}

export function editorNote(then) {
  const e = S.editor;
  if (!e || (!e.words.length && !S.editorProblem)) return null;
  return el("div", { class: "editor-note", role: "status" },
    e.words.map((w) => el("p", { class: "warn small", text: w })),
    S.editorProblem ? problem(S.editorProblem) : null,
    e.unsaved ? el("div", { class: "actions" }, editorButton(then)) : null);
}

async function loadDatabases() {
  if (!S.state || !S.state.databases || S.view !== "workbench") return;
  try {
    S.databases = (await api("databases")).databases;
  } catch {
    return; // the next look asks again
  }
  if (S.view === "workbench" && S.status) drawRail();
}

function databaseNote() {
  const all = S.databases || [];
  if (!all.length) return null;
  return el("div", { class: "editor-note" }, all.map((d) => {
    const working = S.databaseBusy === d.path;
    const b = button(working ? "Working" : d.do, async () => {
      S.databaseBusy = d.path;
      S.databaseProblem = null;
      drawRail();
      try {
        await api("database", { path: d.path, make: !d.here });
      } catch (e) {
        S.databaseProblem = { path: d.path, e };
      }
      S.databaseBusy = null;
      await loadDatabases();
      await loadStatus();
    });
    b.disabled = !!S.databaseBusy || !!S.busy || S.ending;
    const failed = S.databaseProblem;
    return [el("p", { class: "second small", text: d.words }),
      failed && failed.path === d.path ? problem(failed.e) : null,
      el("div", { class: "actions" }, b)];
  }).flat());
}

export function drawRail() {
  const st = S.status;
  const head = byId("rail-head");
  if (!head) return;
  update(head,
    plain() ? el("p", { class: "state-line", text: st.sync }) : [
      el("p", { class: "branch", text: st.branch || "Not on a branch" }),
      el("p", { class: "second small", text: st.sync })],
    plain() && st.branch && !["main", "master"].includes(st.branch) ? el("p", { class: "second small", text: "Work area: " + st.branch }) : null,
    st.middle ? el("p", { class: "warn small", text: st.middle }) : null,
    editorNote(),
    backupNote(), databaseNote());
  const tab = byId("tab-files");
  if (tab) tab.textContent = "Files (" + st.files.length + ")";
  const box = byId("files");
  if (!st.files.length) {
    update(box, el("p", { class: "second small rail-section", text: "No changes since the last checkpoint." }));
    return;
  }
  const all = el("input", { type: "checkbox", id: "pick-all", onchange: (ev) => {
    const on = ev.currentTarget.checked;
    S.selected = on ? new Set(S.status.files.map((f) => f.path)) : new Set();
    for (const c of byId("files").querySelectorAll("input[data-path]")) c.checked = on;
    countChosen();
    drawActions();
  } });
  const list = el("ul", { "aria-label": "Changed files" }, st.files.map((f) => {
    const i = f.path.lastIndexOf("/");
    const name = f.path.slice(i + 1);
    const dir = f.orig ? "from " + f.orig : i >= 0 ? f.path.slice(0, i) : "";
    const pick = el("input", { type: "checkbox", "data-path": f.path, "aria-label": "Include " + f.path, onchange: (ev) => {
      if (ev.currentTarget.checked) S.selected.add(f.path);
      else S.selected.delete(f.path);
      countChosen();
      drawActions();
    } });
    pick.checked = S.selected.has(f.path);
    const code = f.code === "?" ? "Q" : f.code;
    return el("li", { class: "file" + (S.shown === f.path ? " shown" : ""), "data-file": f.path, "data-key": f.path },
      st.combining ? el("span") : el("label", { class: "pick" }, pick),
      el("button", { type: "button", class: "open", title: f.path, "aria-label": "Show changes to " + f.path + ", " + f.state,
        onclick: () => { S.shown = f.path; S.pane = "diff"; syncPaneTabs(); markShown(); backToChanges(); } },
        el("span", { class: "name", text: name }),
        dir ? el("span", { class: "dir", text: middle(dir, 44) }) : null),
      el("span", { class: "st st-" + code, title: f.state, "aria-hidden": "true", text: f.code === "?" ? say("?", "N") : f.code }));
  }));
  update(box,
    st.combining ? null : el("div", { class: "all", "data-key": "all" }, all, el("label", { for: "pick-all", id: "pick-count" })),
    list);
  countChosen();
}

// countChosen writes how many files are chosen, beside the box for all.
function countChosen() {
  const all = byId("pick-all");
  if (!all) return;
  const n = S.status.files.length;
  byId("pick-count").textContent = S.selected.size + " of " + plural(n, "file") + " chosen";
  all.checked = S.selected.size === n;
  all.indeterminate = S.selected.size > 0 && S.selected.size < n;
}

export function markShown() {
  for (const li of document.querySelectorAll("li.file")) li.classList.toggle("shown", li.dataset.file === S.shown);
}

// The single primary action rule (spec C; D-069 for the clean case).
export function drawActions() {
  const box = byId("composer");
  const st = S.status;
  if (!box || !st) return;
  const n = st.files.length;
  const sel = S.selected.size;
  const off = !!S.busy || S.ending;
  if (st.combining) {
    const left = st.combining.conflicts.length;
    return update(box, el("div", { class: "actions" }, left
      ? el("button", { type: "button", class: "primary", onclick: goSettle }, "Settle " + plural(left, "file"))
      : el("button", { type: "button", class: "primary", disabled: off, onclick: finishCombining }, lab("finish"))));
  }
  const kids = [];
  const both = S.state.combines && st.ahead > 0 && st.behind > 0;
  let primary = "";
  if (n > 0) primary = "save";
  else if (both) primary = "combine";
  else if (st.ahead > 0 || st.fresh) primary = "upload";
  if (n > 0) {
    const msg = el("textarea", { id: "msg", rows: 2, maxlength: 2000, placeholder: "Optional here; the review suggests one",
      oninput: (ev) => setMessage(ev.currentTarget.value) });
    msg.value = S.message;
    kids.push(el("label", { for: "msg", "data-key": "msg-label", text: beginner() ? "Checkpoint message" : "Commit message" }), msg);
  }
  const acts = el("div", { class: "actions", "data-key": "acts" });
  const upload = lab("upload") + " " + (st.fresh ? "this branch" : plural(st.ahead, "checkpoint"));
  // Each button is known by what it does, so it stays while others come and go.
  const act = (op, text, more) => acts.append(el("button", { type: "button", "data-key": op, class: op === primary ? "primary" : null, onclick: () => startOp(op), ...more }, text));
  const none = sel === 0;
  if (primary === "save") act("save", lab("save"), { disabled: off || none });
  if (both) act("combine", lab("combine"), { disabled: off });
  else if (st.ahead > 0 || st.fresh) act("upload", upload, { disabled: off });
  act("get", lab("get"), { disabled: off });
  if (n > 0) act("discard", lab("discard"), { disabled: off || none, class: "danger" });
  kids.push(acts);
  if (n > 0 && sel === 0) kids.push(el("p", { class: "second small", text: "Choose at least one file to save or undo." }));
  if (S.state.explain && primary) kids.push(el("p", { class: "second small", text: S.state.labels[primary].explain }));
  update(box, ...kids);
}

export function backToChanges() {
  S.review = null;
  if (S.view !== "workbench") {
    location.hash = "#workbench";
    return;
  }
  S.paneMode = "diff";
  loadStatus();
}
