// Combining: the files that both sides changed (D-086 x). One is open at a
// time; the API writes the words and the choices.

import { S, el, byId, fill, button, api } from "./core.js";
import { plural } from "./words.js";
import { problem, focusHeading } from "./parts.js";
import { loadStatus, drawAll } from "./work.js";
import { tell } from "./review.js";

export function goSettle() {
  drawSettle();
  focusHeading(byId("changes"));
}

export async function drawSettle() {
  const box = byId("changes");
  const c = S.status && S.status.combining;
  if (!box || !c) return;
  S.settling = c.conflicts.join("\n");
  if (!c.conflicts.includes(S.settle)) S.settle = c.conflicts[0] || "";
  const slot = el("div", { id: "settle-problem", role: "status" });
  const open = el("div", { class: "versions-of" }, el("p", { class: "second", text: "Reading both versions." }));
  fill(box, el("div", { class: "settle" },
    el("h2", { id: "changes-h", "data-settle": "", text: c.conflicts.length ? plural(c.conflicts.length, "file") + " with two versions" : "Every file has one version" }),
    el("div", { class: "lines" }, c.words.map((w, i) => el("p", { class: i ? "second small" : null, text: w }))),
    c.conflicts.length ? el("ul", { class: "rows" }, c.conflicts.map((p) => el("li", {},
      el("h3", { class: "mono", text: p }),
      p === S.settle ? open : el("div", { class: "actions" }, button("Show both versions", () => {
        S.settle = p;
        drawSettle();
      }))))) : null,
    slot));
  if (!S.settle) return;
  const path = S.settle;
  let v;
  try {
    v = await api("conflict?theirs=" + encodeURIComponent(c.theirs) + "&path=" + encodeURIComponent(path));
  } catch (e) {
    fill(open, problem(e), el("div", { class: "actions" }, button("Try again", drawSettle)));
    return;
  }
  if (S.settle !== path) return;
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
    focusHeading(byId(S.status.combining && S.status.combining.conflicts.length ? "changes" : "task"));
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
  if (S.doing) return;
  S.doing = "finish";
  S.pressed = true;
  S.review = null;
  drawAll();
  let r;
  try {
    r = await api("finish", {});
  } catch (e) {
    S.doing = "";
    S.pressed = true;
    S.review = { op: "finish", refused: e, retry: finishCombining };
    drawAll();
    focusHeading(byId("task"));
    return;
  }
  await tell(r);
}
