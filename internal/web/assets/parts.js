// Parts that every view uses.

import { S, el, byId } from "./core.js";
import { plain } from "./words.js";

export function problem(p) {
  return el("div", { class: "problem", role: "alert" },
    el("p", { class: "what", text: p.what || "Gitbox could not do that." }),
    p.safe ? el("p", { text: p.safe }) : null,
    p.next ? el("p", { text: p.next }) : null,
    !p.details ? null : plain() ? el("details", {}, el("summary", { text: "Details for somebody who helps you" }), el("pre", { class: "details", text: p.details }))
      : el("pre", { class: "details", text: p.details }));
}

// Lines the API wrote for a review or a result (D-069).
export function lines(ls) {
  return el("div", { class: "lines" }, (ls || []).map((l) => {
    switch (l.kind) {
      case "item":
        return el("p", { class: "item" }, el("span", { class: "state", text: l.state }), l.text);
      case "commit":
        return el("p", { class: "commit" }, l.id ? el("span", { class: "id", text: l.id }) : null, l.text);
      case "path":
        return el("p", { class: "path", text: l.text });
      case "strong": case "ok": case "warn": case "danger": case "second":
        return el("p", { class: l.kind, text: l.text });
      default:
        return el("p", { text: l.text });
    }
  }));
}

export function setMain(...kids) {
  const m = el("main", { id: "main", class: "view", inert: !!S.closed }, kids);
  byId("main").replaceWith(m);
  return m;
}

// Focus moves to a new heading so a screen reader hears where it is.
export function focusHeading(node) {
  const h = node && node.querySelector("h1, h2");
  if (h) {
    h.setAttribute("tabindex", "-1");
    h.focus({ preventScroll: false });
  }
}

// ---- The ledger bar (spec C; disclosure matrix, top ledger). ----
