// The end of a first upload (DESIGN.md, A3): where the project is now, and
// what stayed behind. It stands until the student goes on.

import { S, el, byId, update, button, api } from "./core.js";
import { problem, setMain, headline, names, working, focusHeading } from "./parts.js";
import { told, loadDatabases } from "./work.js";
import { databases } from "./facts.js";
import { openProject, pickTask } from "./open.js";
import { route } from "./main.js";

export function drawArrived() {
  const a = S.state.arrived;
  if (!byId("arrived")) {
    setMain(el("div", { class: "page", id: "arrived" }));
    loadDatabases();
  }
  update(byId("arrived"), told(), ...(S.picking ? pickTask(S.picking) : view(a)));
  document.title = byId("headline").textContent + (S.picking ? "" : ", " + a.name);
}

function view(a) {
  const main = a.uploaded && S.state.opens === "editor";
  const on = S.doing === "open";
  const open = button(on ? working("Open in " + S.state.editor, "Opening\u2026") : "Open in " + S.state.editor, () => openProject("editor"), main ? "primary" : "");
  const folder = button(S.doing === "folder" ? working("Show the folder", "Opening\u2026") : "Show the folder", () => openProject("folder"));
  const go = button("Go to the project", goOn, main ? "" : "primary");
  const opener = S.state.opens === "editor" ? open : S.state.opens ? folder : null;
  open.setAttribute("data-key", "open");
  folder.setAttribute("data-key", "folder");
  go.setAttribute("data-key", "go");
  for (const b of [open, folder, go]) b.disabled = S.ending;
  const dbs = databases();
  return [el("div", { class: "lead", "data-key": "lead" }, headline(a.uploaded ? "Your project is on GitHub" : "Your project is here, but not on GitHub yet"),
    el("p", { text: "Work in the new folder from now on:" }), el("p", { class: "path", text: a.folder })),
  a.problem ? el("div", { "data-key": "problem" }, problem(a.problem)) : null,
  S.openProblem ? el("div", { "data-key": "open-problem" }, problem(S.openProblem)) : null,
  el("div", { class: "actions next", "data-key": "acts" }, main ? [open, go] : [go, opener]),
  el("section", { class: "lines", "data-key": "old" }, el("h2", { text: "Your old folder" }),
    el("p", { text: "The old one stays as it was, and Gitbox does not look at it any more." }), el("p", { class: "path", text: a.old })),
  a.leftOut.length ? el("section", { class: "lines", "data-key": "left" }, el("h2", { text: "Only on this PC" }),
    el("p", { text: "These hold passwords or keys, or are too large for GitHub." }), names(a.leftOut, "left")) : null,
  dbs || (a.databases.length ? el("section", { class: "lines", "data-key": "databases" }, el("h2", { text: a.databases.length === 1 ? "Database" : "Databases" }),
    el("p", { text: "It stays on this PC. You can put a copy of it on GitHub later." }), names(a.databases, "dbs")) : null)];
}

// leaveArrived is that the student has seen it. It does not come again.
export function leaveArrived() {
  S.state.arrived = S.openProblem = S.picking = S.told = null;
  api("arrived/done", {}).catch(() => {}); // else it stands there once more after a reload
}

function goOn() {
  leaveArrived();
  route();
  focusHeading(byId("main"));
}
