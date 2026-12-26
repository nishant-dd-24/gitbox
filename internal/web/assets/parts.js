// Parts that every view uses.

import { S, el, byId, button } from "./core.js";
import { plain } from "./words.js";
import { drawAll } from "./work.js";

// sign copies one of the drawn signs from the page (DESIGN_SYSTEM.md, 6.13).
// The words beside it say the same.
export const sign = (name) => byId("sign-" + name).content.firstElementChild.cloneNode(true);

// headline is the first thing a view says. New words fade in at the place of
// the old ones; the heading itself stays, with the keyboard if it is there, which only a script can put there.
export const headline = (text) => el("h1", { id: "headline", dir: "auto", tabindex: "-1" }, el("span", { class: "fresh", "data-key": text, text }));

// working is a label while its button works: the old one still takes its
// place, so the button keeps its width.
export const working = (label, now) => el("span", { class: "working" }, el("span", { class: "was", "aria-hidden": "true", text: label }), el("span", { text: now }));

export function problem(p) {
  return el("div", { class: "problem", role: "alert" }, sign("stop"),
    el("p", { class: "what", text: p.what || "Gitbox could not do that." }),
    p.safe ? el("p", { text: p.safe }) : null,
    p.next ? el("p", { text: p.next }) : null,
    p.ask ? message(p.ask) : null,
    !p.details ? null : plain() ? el("details", {}, el("summary", { text: "Details for somebody who helps you" }), el("pre", { class: "details", text: p.details }))
      : el("pre", { class: "details", text: p.details }));
}

// message is a text for somebody else, ready to be sent.
function message(text) {
  const copy = button("Copy the message", async () => {
    try {
      await navigator.clipboard.writeText(text);
      copy.textContent = "Copied";
    } catch (e) {
      copy.textContent = "Select the text to copy it";
    }
    setTimeout(() => { copy.textContent = "Copy the message"; }, 2000);
  }, "small");
  return el("div", { class: "message" }, el("p", { class: "words", text }), el("div", { class: "actions" }, copy));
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

// names are files, the first few of them until all are asked for.
export function names(list, key) {
  const all = S.all.has(key);
  const few = 4;
  const toggle = list.length <= few + 1 ? null : button(all ? "Show fewer" : "Show all " + list.length, () => {
    if (!S.all.delete(key)) S.all.add(key);
    drawAll();
  }, "quiet small");
  if (toggle) toggle.setAttribute("aria-expanded", String(all));
  return el("div", { class: "names" }, el("p", { class: "path" }, (all || !toggle ? list : list.slice(0, few)).map((n, i) => [i ? ", " : null, el("bdi", { text: n })])), toggle);
}

// ownPC is the way without a phone, for a PC that nobody else uses. said is
// what came of it: words, or an element.
export const ownPC = (press, said) => el("section", { class: "own", "data-key": "own" },
  el("p", { class: "second fine", text: "Without your phone: Gitbox opens GitHub in the browser of this PC. Do that only on a PC of your own, because the browser stays signed in to GitHub." }),
  el("div", { class: "actions" }, button("This is my own PC", press, "quiet")),
  el("div", { class: "second fine", role: "status" }, said || null));

// waiting stands where an answer will be. The style sheet shows the outline
// after 0.3 seconds, so that nothing blinks, says after 3 seconds what takes
// so long, and after 10 offers to ask again.
export function waiting(rows, doing, again) {
  return el("div", { class: "waiting", "data-key": "waiting", "aria-busy": "true" },
    el("div", { class: "outline", "aria-hidden": "true" }, Array.from({ length: rows }, () => el("span", {}))),
    el("p", { class: "second long", role: "status", text: doing }),
    again ? el("div", { class: "longer actions" }, el("p", { class: "second", text: "It takes longer than usual. Your files are safe meanwhile." }), el("button", { type: "button", onclick: again }, "Ask again")) : null);
}

// empty says what will be here, and leads to where it comes from.
export const empty = (text, label, onclick) => el("div", { class: "empty", "data-key": "empty" }, el("p", { class: "second", text }),
  label ? el("div", { class: "actions" }, el("button", { type: "button", onclick }, label)) : null);

export function setMain(...kids) {
  const m = el("main", { id: "main", class: "view", inert: !!S.closed }, kids);
  byId("main").replaceWith(m);
  return m;
}

// Focus moves to a new heading so a screen reader hears where it is. The
// end and the sign-in have no other name for the window.
export function focusHeading(node) {
  const h = node && node.querySelector("h1, h2");
  if (h) {
    if (S.view === "end" || S.view === "connect") document.title = [h.textContent, (S.state.repo || "").split("/").pop()].filter(Boolean).join(", ");
    h.setAttribute("tabindex", "-1");
    h.focus({ preventScroll: false });
  }
}
