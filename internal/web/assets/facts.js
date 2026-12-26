// Where the work is: four facts, each with a sign, words, and the button
// that solves it. The facts come with the state from Gitbox.

import { S, el, byId, update, button, api } from "./core.js";
import { plain } from "./words.js";
import { problem, sign, working } from "./parts.js";
import { signOutButton } from "./connect.js";
import { openers } from "./open.js";
import { act, drawAll, gotEditor, loadStatus, loadDatabases } from "./work.js";

export function drawFacts() {
  const box = byId("where");
  const st = S.status;
  if (!box || !st) return;
  box.hidden = false;
  update(box,
    el("h2", { id: "where-h", text: "Where your work is" }),
    st.branch && (!plain() || !["main", "master"].includes(st.branch)) ? el("p", { class: "branch", "data-key": "branch" }, plain() ? "Work area: " : "On ", el("span", { class: "mono", text: st.branch }), plain() ? null : el("span", { class: "second", text: ", " + st.sync })) : null,
    el("ul", { class: "facts", "data-key": "facts" }, st.next.facts.map(fact)),
    openers(st.next.main && st.next.main.do),
    databases());
}

function fact(f) {
  const on = f.act && S.doing === f.act.do;
  const b = f.act ? button(on ? working(f.act.label, "Working\u2026") : f.act.label, () => { if (!S.doing) act(f.act.do); }, "small") : null;
  if (b) b.disabled = !on && (!!S.doing || !!S.busy) || S.ending || !!S.review;
  return el("li", { "data-key": f.key }, sign(f.sign),
    el("p", { class: "k", text: f.name }), el("p", { class: "v", dir: "auto", text: f.text }),
    f.key === "saved" ? editorTrouble() : null,
    b, f.key === "backup" ? signOutButton() : null);
}

// What the editor could not save, once it was asked to.
function editorTrouble() {
  const e = S.editor;
  if (S.editorProblem) return problem(S.editorProblem);
  if (!S.editorAsked || !e || !e.unsaved) return null;
  return el("div", { class: "v" }, e.words.map((w) => el("p", { text: w })));
}

// saveInEditor has the editor save, and then goes on with what waited.
export async function saveInEditor(then) {
  if (S.doing) return;
  S.doing = "editor";
  if (S.status) drawFacts();
  try {
    gotEditor(await api("editor/save", {}));
    S.editorProblem = null;
  } catch (e) {
    S.editorProblem = e;
  }
  S.editorAsked = true;
  S.doing = "";
  await loadStatus();
  if (typeof then === "function") then();
}

export function editorButton(then, cls) {
  const b = button("Save in " + S.state.editor, async (ev) => {
    ev.currentTarget.disabled = true;
    ev.currentTarget.textContent = "Saving in " + S.state.editor;
    await saveInEditor(then);
  }, cls);
  // Not while busy: a question is drawn before the page hears that reading
  // is over, and nothing would switch the button on again. Pressed too
  // early, Gitbox says what is still running.
  b.disabled = S.ending;
  return b;
}

export function editorNote(then) {
  const e = S.editor;
  if (!e || (!e.words.length && !S.editorProblem)) return null;
  return el("div", { class: "lines", role: "status" },
    e.words.map((w) => el("p", { text: w })),
    S.editorProblem ? problem(S.editorProblem) : null,
    e.unsaved ? el("div", { class: "actions" }, editorButton(then)) : null);
}

// Databases (Managed Mode): a checkpoint leaves them out, and a copy is a
// file like any other.
export function databases() {
  const all = S.databases || [];
  if (!all.length) return null;
  return el("section", { class: "databases", "data-key": "databases", "aria-labelledby": "db-h" }, el("h2", { id: "db-h", text: all.length === 1 ? "Database" : "Databases" }), all.map((d) => {
    const on = S.databaseBusy === d.path;
    const b = button(on ? working(d.do, "Working\u2026") : d.do, async () => {
      if (S.databaseBusy) return;
      S.databaseBusy = d.path;
      S.databaseProblem = null;
      drawAll();
      try {
        await api("database", { path: d.path, make: !d.here });
      } catch (e) {
        S.databaseProblem = { path: d.path, e };
      }
      S.databaseBusy = null;
      await loadDatabases();
      if (S.view === "work") await loadStatus();
    }, "small");
    b.disabled = !on && (!!S.databaseBusy || !!S.busy) || S.ending;
    const failed = S.databaseProblem;
    return el("div", { class: "lines", "data-key": d.path }, el("p", { class: "v", text: d.words }),
      failed && failed.path === d.path ? problem(failed.e) : null,
      el("div", { class: "actions" }, b));
  }));
}
