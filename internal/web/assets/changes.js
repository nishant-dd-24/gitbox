// What changed since the last checkpoint.

import { S, el, byId, fill, update, button, api } from "./core.js";
import { plural, managedMode } from "./words.js";
import { problem } from "./parts.js";
import { markShown } from "./work.js";

// D-070: the page starts nothing on this computer; it shows the
// command that opens an editor, to copy into a terminal.
function editHint(command, lead) {
  if (!command) return null;
  return el("div", { class: "edit-cmd" },
    el("p", { class: "second small", text: lead }),
    el("code", { class: "mono", text: command }));
}

export async function loadDiff() {
  const pane = byId("pane");
  const st = S.status;
  if (!pane || !st) return;
  if (!st.files.length) {
    S.shown = "";
    fill(pane, el("section", { "aria-labelledby": "clean-h", class: "lines" },
      el("h2", { id: "clean-h", text: "No changes since the last checkpoint" }),
      el("p", { text: st.sync }),
      st.ahead > 0 ? el("p", { class: "second", text: S.state.backup ? (st.ahead === 1 ? "Upload it when it is ready for others." : "Upload them when they are ready for others.")
        : plural(st.ahead, "checkpoint") + " on " + st.branch + (st.ahead === 1 ? " is on this computer only until you upload it." : " are on this computer only until you upload them.") }) : null,
      editHint(S.state.edit, "Open the editor: run this in a terminal. It edits the workspace in a sandbox of its own.")));
    return;
  }
  if (S.shown && !st.files.some((f) => f.path === S.shown)) S.shown = "";
  markShown();
  const seq = ++S.diffSeq;
  if (!pane.querySelector("#diff-h")) fill(pane, el("p", { class: "second", text: "Reading the changes." }));
  let d;
  try {
    d = await api(S.shown ? "diff?path=" + encodeURIComponent(S.shown) : "diff");
  } catch (e) {
    if (seq === S.diffSeq && S.paneMode === "diff") fill(pane, problem(e), el("div", { class: "actions" }, button("Try again", loadDiff)));
    return;
  }
  if (seq !== S.diffSeq || S.paneMode !== "diff") return;
  const same = JSON.stringify([S.shown, d]);
  if (S.drawnDiff === same && pane.querySelector("#diff-h")) return;
  S.drawnDiff = same;
  const f = st.files.find((x) => x.path === S.shown);
  const kids = [el("h2", { id: "diff-h", class: S.shown ? "mono" : "", text: S.shown || "All changes since the last checkpoint" })];
  if (S.shown) kids.push(el("div", { class: "actions" }, button("Show all changes", () => { S.shown = ""; markShown(); loadDiff(); })));
  if (f) kids.push(editHint(f.edit, "To edit this file, run this in a terminal. The editor runs in a sandbox of its own."));
  if (d.files.length) {
    kids.push(el("ul", { class: "diff-files" }, d.files.map((x) => el("li", {},
      el("span", { class: "mono", text: x.path }),
      x.large || x.binary ? el("span", { class: "second", text: x.large ? "too large to show" : "not a text file" }) : [
        el("span", { class: "mono add", text: "+" + x.added }), el("span", { class: "mono del", text: "−" + x.deleted })]))));
  }
  if (!d.lines.length) {
    kids.push(el("p", { class: "second", text: f && f.code === "?" && !d.files.some((x) => x.large || x.binary) ? "This file is new and empty." : "There are no changed lines to show here." }));
  } else {
    const box = el("div", { class: "diff", role: "region", "aria-label": "Changed lines", tabindex: "0" });
    const frag = document.createDocumentFragment();
    for (const l of d.lines) {
      frag.append(el("div", { class: "dl " + l.kind },
        el("span", { class: "n", text: l.old || "" }),
        el("span", { class: "n", text: l.new || "" }),
        el("span", { class: "t", text: l.text })));
    }
    box.append(frag);
    kids.push(box);
  }
  if (d.more > 0 || d.truncated) {
    kids.push(el("p", { class: "second small", text: (d.more > 0 ? "And " + plural(d.more, "more line") + ". " : "Gitbox stopped reading this diff early. ") + (managedMode() ? "Click a file to see its changes alone." : "'gitbox git diff' in the terminal shows all of it.") }));
  }
  update(pane, ...kids);
}

// ---- D. Activity and work areas (spec D). ----
