// Opening the project: in Visual Studio, or its folder. The page says which
// of the two, and Gitbox finds what to open (D-088).

import { S, el, byId, button, api } from "./core.js";
import { problem, headline, focusHeading, working } from "./parts.js";
import { drawAll } from "./work.js";

export async function openProject(what, choice) {
  if (S.doing) return;
  const picked = !!choice;
  S.doing = what === "folder" ? "folder" : "open";
  S.openProblem = null;
  drawAll();
  let asks = false;
  try {
    const r = await api("open", choice ? { what: "editor", choice } : { what });
    asks = !!r.choose;
    S.picking = r.choose || null;
    if (r.said) {
      // A way back that is still open stays.
      S.told = S.told && S.told.undo ? { ...S.told, lines: [{ kind: "", text: r.said + ". " + r.more }] } : { said: r.said, lines: [{ kind: "", text: r.more }] };
    }
  } catch (e) {
    S.picking = null;
    S.openProblem = e;
  }
  S.doing = "";
  S.pressed = true;
  drawAll();
  if (["work", "arrived"].includes(S.view) && (asks || picked)) focusHeading(byId("main"));
}

// pickTask asks which solution, where there are several.
export function pickTask(names) {
  return [el("div", { class: "lead", "data-key": "lead" }, headline("Which one do you want to open?"),
    el("p", { text: "This project has more than one solution." })),
    el("ul", { class: "picks", "data-key": "picks" }, names.map((n, i) => {
      const cut = n.lastIndexOf("/") + 1;
      const b = el("button", { type: "button", dir: "auto", disabled: !!S.doing || S.ending, onclick: () => openProject("editor", i + 1) }, n.slice(cut));
      return el("li", { "data-key": n }, b, cut ? el("span", { class: "second small", dir: "auto", text: "in " + n.slice(0, cut - 1) }) : null);
    })),
    el("div", { class: "actions", "data-key": "pick-acts" }, button("Open none", () => {
      S.picking = null;
      S.pressed = true;
      drawAll();
      focusHeading(byId("main"));
    }, "quiet"))];
}

// openers stand under the facts while the next step is another one.
export function openers(main) {
  if (!S.state.opens || main === "open" || main === "folder" || S.picking) return null;
  const one = (what, label) => {
    const on = S.doing === what;
    const b = button(on ? working(label, "Opening\u2026") : label, () => openProject(what === "open" ? "editor" : "folder"), "small");
    b.disabled = !on && (!!S.doing || !!S.busy) || S.ending || !!S.review;
    b.setAttribute("data-key", what);
    return b;
  };
  return el("div", { class: "openers", "data-key": "openers" }, S.openProblem ? problem(S.openProblem) : null,
    el("div", { class: "actions", "data-key": "openers-acts" }, S.state.opens === "editor" ? one("open", "Open in " + S.state.editor) : null, one("folder", "Show the folder")));
}
