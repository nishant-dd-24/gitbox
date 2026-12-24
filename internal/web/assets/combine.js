// Combining: the files that both sides changed (D-086 x). One is open at a
// time; the API writes the words and the choices.

import { S, el, byId, fill, button, api } from "./core.js";
import { plural, lab } from "./words.js";
import { problem, focusHeading } from "./parts.js";
import { syncPaneTabs, loadStatus, markShown } from "./work.js";
import { startOp, refusal, nextStep, showResult } from "./review.js";

export function goSettle() {
  S.shown = "";
  S.pane = "diff";
  syncPaneTabs();
  markShown();
  drawSettle();
  focusHeading(byId("pane"));
}

export async function drawSettle() {
  const pane = byId("pane");
  const c = S.status && S.status.combining;
  if (!pane || !c) return;
  S.paneMode = "settle";
  S.settling = c.conflicts.join("\n");
  if (!c.conflicts.includes(S.open)) S.open = c.conflicts[0] || "";
  const back = button("Go back to before combining", () => startOp("abort"));
  const done = c.conflicts.length ? null : button(lab("finish"), finishCombining, "primary");
  for (const b of [back, done]) if (b) b.disabled = S.ending;
  const slot = el("div", { id: "settle-problem", role: "status" });
  const open = el("div", { class: "versions-of" }, el("p", { class: "second", text: "Reading both versions." }));
  fill(pane, el("section", { class: "settle", "aria-labelledby": "settle-h" },
    el("h2", { id: "settle-h", text: c.conflicts.length ? plural(c.conflicts.length, "file") + " to settle" : "Every file is settled" }),
    el("div", { class: "lines" }, c.words.map((w, i) => el("p", { class: i ? "second small" : null, text: w }))),
    c.conflicts.length ? el("ul", { class: "rows" }, c.conflicts.map((p) => el("li", {},
      el("h3", { class: "mono", text: p }),
      p === S.open ? open : el("div", { class: "actions" }, button("Show both versions", () => {
        S.open = p;
        drawSettle();
      }))))) : null,
    slot,
    el("div", { class: "actions" }, done, back)));
  if (!S.open) return;
  const path = S.open;
  let v;
  try {
    v = await api("conflict?theirs=" + encodeURIComponent(c.theirs) + "&path=" + encodeURIComponent(path));
  } catch (e) {
    fill(open, problem(e), el("div", { class: "actions" }, button("Try again", drawSettle)));
    return;
  }
  if (S.open !== path) return;
  const acts = el("div", { class: "actions" }, v.choices.map((x) => button(x.label, async () => {
    for (const b of acts.querySelectorAll("button")) b.disabled = true;
    try {
      await api("settle", { path, take: x.take });
    } catch (e) {
      fill(slot, problem(e));
      for (const b of acts.querySelectorAll("button")) b.disabled = false;
      return;
    }
    await loadStatus();
    focusHeading(byId("pane"));
  })));
  fill(open, v.words.map((w) => el("p", { text: w })), v.lines.length ? versions(v.lines, c.theirs) : null, acts);
}

// versions draws every place where two versions differ. Whose a line is
// stands beside it in words, once for each run of lines.
function versions(ls, theirs) {
  let was = "";
  return el("div", { class: "diff versions", role: "region", "aria-label": "Where the two versions differ", tabindex: "0" }, ls.map((l) => {
    const who = l.kind === was ? "" : l.kind === "mine" ? "Yours" : l.kind === "theirs" ? theirs : "";
    was = l.kind;
    return el("div", { class: "dl " + l.kind }, el("span", { class: "who", text: who }), el("span", { class: "t", text: l.text || (l.kind === "gap" ? "…" : "") }));
  }));
}

export async function finishCombining() {
  const slot = byId("settle-problem");
  try {
    const r = await api("finish", {});
    showResult("Combine your work with GitHub's", r.lines);
  } catch (e) {
    S.pane = "diff";
    syncPaneTabs();
    if (slot) fill(slot, problem(e), el("div", { class: "actions" }, nextStep(e, finishCombining)));
    else refusal(byId("pane"), e, finishCombining);
  }
}
