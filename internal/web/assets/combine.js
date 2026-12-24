// Combining: the files that both sides changed (D-086 x). One is open at a
// time; the API writes the words and the choices.

import { S, el, byId, fill, button, api } from "./core.js";
import { plural } from "./words.js";
import { problem, focusHeading, waiting, sign } from "./parts.js";
import { loadStatus, drawAll } from "./work.js";
import { tell } from "./review.js";

export function goSettle() {
  drawSettle();
  focusHeading(byId("changes"));
}

// drawSettle lists the files with two versions, one of them open, and those
// that are settled: each can be looked at and chosen again until the end.
export async function drawSettle() {
  const box = byId("changes");
  const c = S.status && S.status.combining;
  if (!box || !c) return;
  S.settling = settlingOf(c);
  if (!c.conflicts.includes(S.settle) && !(S.chooseAgain && c.settled.includes(S.settle))) S.settle = c.conflicts[0] || "";
  if (!c.settled.includes(S.settle)) S.chooseAgain = false;
  const slot = el("div", { id: "settle-problem", role: "status" });
  const open = el("div", { class: "versions-of" }, waiting(3, "Still reading both versions."));
  const results = [];
  const settled = (p) => {
    const at = S.settle === p ? open : S.results.has(p) ? el("div", { class: "versions-of" }, waiting(3, "Still reading the result.")) : null;
    if (at && at !== open) results.push([p, at]);
    return el("li", {}, el("div", { class: "settled" }, sign("ok"),
      el("div", {}, el("h3", { class: "mono", text: p }), el("p", { class: "second small", text: S.kept[p] || "Chosen" })),
      S.settle === p ? null : el("div", { class: "actions" },
        button(S.results.has(p) ? "Hide the result" : "Look at the result", () => {
          if (!S.results.delete(p)) S.results.add(p);
          drawSettle();
        }, "quiet small"),
        button("Choose again", () => {
          S.settle = p;
          S.chooseAgain = true;
          drawSettle();
        }, "quiet small"))), at);
  };
  fill(box, el("div", { class: "settle" },
    el("h2", { id: "changes-h", "data-settle": "", text: c.conflicts.length ? plural(c.conflicts.length, "file") + " with two versions" : "Every file has one version" }),
    el("div", { class: "lines" }, c.words.map((w, i) => el("p", { class: i ? "second small" : null, text: w }))),
    c.conflicts.length ? el("ul", { class: "rows" }, c.conflicts.map((p) => el("li", {},
      el("h3", { class: "mono", text: p }),
      p === S.settle ? open : el("div", { class: "actions" }, button("Show both versions", () => {
        S.settle = p;
        S.chooseAgain = false;
        drawSettle();
      }))))) : null,
    c.settled.length ? el("ul", { class: "rows" + (c.conflicts.length ? " chosen" : ""), "aria-label": "Chosen" }, c.settled.map(settled)) : null,
    slot));
  for (const [p, at] of results) showResult(p, at, c.theirs);
  if (!S.settle) return;
  const path = S.settle;
  let v;
  try {
    v = await api("conflict?path=" + encodeURIComponent(path));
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
    S.kept[path] = { mine: "Your version", theirs: x.label.replace(/^Keep /, "").replace(/^./, (l) => l.toUpperCase()), both: "Both kept", edited: "As you edited it" }[x.take];
    if (x.take === "both" || c.conflicts.length <= 1) S.results.add(path); // it may not be what it was meant to be
    S.chooseAgain = false;
    S.settling = "";
    await loadStatus();
    focusHeading(byId(S.status.combining && S.status.combining.conflicts.length ? "changes" : "task"));
  })));
  fill(open, v.words.map((w) => el("p", { text: w })), v.lines.length ? versions(v.lines, c.theirs) : null, acts);
}

export const settlingOf = (c) => c.conflicts.join("\n") + "\n\n" + c.settled.join("\n");

async function showResult(path, at, theirs) {
  let v;
  try {
    v = await api("conflict?result=1&path=" + encodeURIComponent(path));
  } catch (e) {
    fill(at, problem(e));
    return;
  }
  fill(at, v.words.map((w) => el("p", { text: w })), v.lines.length ? versions(v.lines, theirs, "How the file is now") : null);
}

// versions draws every place where two versions differ. Whose a line is
// stands beside it in words, once for each run of lines.
function versions(ls, theirs, name) {
  let was = "";
  return el("div", { class: "diff versions", role: "region", "aria-label": name || "Where the two versions differ", tabindex: "0" }, ls.map((l) => {
    const who = l.kind === was ? "" : l.kind === "mine" ? "Yours" : l.kind === "theirs" ? theirs : l.kind === "new" ? "New" : "";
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
