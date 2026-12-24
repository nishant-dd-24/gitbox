// Bringing files back that an undo took away, from the copy that Gitbox made
// before it (T-04). A file that was changed since is asked about.

import { S, el, byId, button, api } from "./core.js";
import { plural } from "./words.js";
import { problem, working, focusHeading, headline } from "./parts.js";
import { drawAll, drawTask, loadStatus, showChanges } from "./work.js";
import { loadRecovery } from "./history.js";

export const bringWord = (n) => (n === 1 ? "Bring it back" : "Bring them back");

// bringBack does it at once where nothing has to be decided. On another view
// it goes to Work first, where the result is shown.
export async function bringBack(copy) {
  if (S.doing) return;
  if (S.view !== "work") {
    S.toBring = copy;
    location.hash = "#work";
    return;
  }
  await go(copy, { over: [], leave: [] });
}

async function go(copy, answers) {
  S.doing = "bring-files";
  S.pressed = true;
  drawAll();
  let r;
  try {
    r = await api("bring", { copy, ...answers });
  } catch (e) {
    S.doing = "";
    S.pressed = true;
    if (S.bringing) S.bringing.problem = e;
    else if (S.told && S.told.bring === copy) S.told = { ...S.told, problem: e, mark: "" };
    else S.stepProblem = e;
    drawAll();
    return;
  }
  if (r.ask) {
    S.doing = "";
    S.pressed = true;
    S.told = null;
    S.bringing = { copy, ask: r.ask, files: r.files, keep: new Map(r.ask.map((q) => [q.path, "now"])) };
    drawAll();
    focusHeading(byId("task"));
    return;
  }
  S.bringing = null;
  S.told = r;
  await loadStatus(true);
  S.doing = "";
  drawAll();
  loadRecovery();
}

// bringTask asks, file by file, which one to keep.
export function bringTask(b) {
  const on = S.doing === "bring-files";
  const back = b.files - [...b.keep.values()].filter((k) => k === "now").length;
  const yes = el("button", { type: "button", class: "primary", "data-key": "yes", "aria-disabled": on ? "true" : null, onclick: () => {
    if (S.doing) return;
    b.problem = null;
    const pick = (what) => b.ask.map((q) => q.path).filter((p) => b.keep.get(p) === what);
    go(b.copy, { over: pick("copy"), leave: pick("now") });
  } }, on ? working("Bring back " + plural(back, "file"), "Bringing back\u2026") : back ? "Bring back " + plural(back, "file") : "Keep all of them as they are");
  const no = button("Go back", () => { S.bringing = null; showChanges(); }, "quiet");
  no.disabled = on;
  return [el("div", { class: "lead", "data-key": "lead" }, headline(b.ask.length === 1 ? "Which one do you want to keep?" : "Which ones do you want to keep?"),
    el("p", { text: (b.ask.length === 1 ? "This file was" : "These files were") + " changed after the undo. Gitbox makes a copy of what is there now first." })),
  el("div", { class: "asked", "data-key": "bring" },
    b.ask.map((q, i) => el("fieldset", { class: "keep", "data-key": q.path }, el("legend", { dir: "auto", text: q.path }), el("p", { class: "second small", text: q.what }),
      [["now", "Keep what is there now"], ["copy", q.back]].map(([v, text]) => {
        const radio = el("input", { type: "radio", name: "keep" + i, value: v, onchange: () => { b.keep.set(q.path, v); drawTask(); } });
        radio.checked = b.keep.get(q.path) === v;
        return el("label", { class: "pick" }, radio, " " + text);
      }))),
    b.problem ? problem(b.problem) : null,
    el("div", { class: "actions" }, yes, no))];
}
