// What every part of the page stands on: the state, building and changing
// elements, and asking Gitbox. Text is always set as text, never as markup,
// and nothing here reaches another origin (D-069).

import { lostContact } from "./live.js";

export const S = {
  csrf: "", state: null, view: "", status: null, recovery: null,
  selected: new Set(), known: null, open: new Map(), message: "",
  busy: "", doing: "", lastNote: "", signIn: null, tick: 0,
  review: null, told: null, bringing: null, results: new Set(), kept: {}, filter: "all", opened: new Set(), all: new Set(), ending: false, events: null, diagnosis: null,
};

// el builds an element. Strings among the children become text nodes.
export function el(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") e.className = v;
    else if (k === "text") e.textContent = v;
    else if (k.startsWith("on")) listen(e, k.slice(2), v);
    else e.setAttribute(k, v === true ? "" : String(v));
  }
  for (const c of kids.flat(Infinity)) {
    if (c === null || c === undefined || c === false) continue;
    e.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return e;
}

// listen keeps the handler on the element, so that update can give it a
// newer one. A handler that changes its own button takes it from the
// event: the one that was drawn last may not be the one on the page.
function listen(e, type, f) {
  if (!e.handlers) e.handlers = {};
  if (!e.handlers[type]) e.addEventListener(type, (ev) => e.handlers[type].call(e, ev));
  e.handlers[type] = f;
}

export const byId = (id) => document.getElementById(id);

// fill replaces a node's children; empty parts are left out (the DOM
// itself would show null as text).
export const fill = (node, ...kids) => node.replaceChildren(...kids.flat(Infinity).filter((k) => k !== null && k !== undefined && k !== false));

// update makes a node's children what is given, like fill, but keeps every
// element that is there already and changes only what is different: the
// keyboard, the cursor and what is being typed stay (UX-02). Elements are
// known by data-key or id, others by their place.
export function update(node, ...kids) {
  const next = document.createElement(node.tagName);
  fill(next, ...kids);
  morphKids(node, next);
}

const keyOf = (n) => (n.nodeType === 1 ? n.getAttribute("data-key") || n.getAttribute("id") || "" : "");

const alike = (a, b) => a.nodeType === b.nodeType && (a.nodeType === 3 || (a.tagName === b.tagName && keyOf(a) === keyOf(b)));

function morphKids(old, next) {
  const want = [...next.childNodes];
  const keys = new Set(want.map(keyOf).filter(Boolean));
  for (const n of [...old.childNodes]) if (keyOf(n) && !keys.has(keyOf(n))) n.remove();
  const known = new Map([...old.childNodes].filter(keyOf).map((n) => [keyOf(n), n]));
  want.forEach((w, i) => {
    let at = old.childNodes[i];
    if (!at || !alike(at, w)) {
      const there = known.get(keyOf(w));
      at = there && alike(there, w) ? there : null;
      old.insertBefore(at || w, old.childNodes[i] || null);
      if (!at) return;
    }
    if (at.nodeType === 3) {
      if (at.data !== w.data) at.data = w.data;
    } else morph(at, w);
  });
  while (old.childNodes.length > want.length) old.childNodes[old.childNodes.length - 1].remove();
}

function morph(old, next) {
  for (const k of old.getAttributeNames()) if (!next.hasAttribute(k)) old.removeAttribute(k);
  for (const k of next.getAttributeNames()) if (old.getAttribute(k) !== next.getAttribute(k)) old.setAttribute(k, next.getAttribute(k));
  for (const [type, f] of Object.entries(next.handlers || {})) listen(old, type, f);
  if (next.tagName === "INPUT") {
    old.checked = next.checked;
    old.indeterminate = next.indeterminate;
  } else if (next.tagName === "TEXTAREA") {
    if (old.value !== next.value) old.value = next.value;
    return; // its children are only what it held at first
  }
  morphKids(old, next);
}

export const button = (text, onclick, cls) => el("button", { type: "button", class: cls, onclick }, text);

// toSignIn opens the sign-in page after a refusal for want of a sign-in.
// While the session ends it stays here: Gitbox forgets the sign-in just
// before it stops, so a request that was still on its way is refused, and
// nothing answers at /login any more.
export function toSignIn() {
  if (!S.ending && !S.endAsked) location.assign("/login");
}

// api calls /api/<path>; a body makes it a POST with the CSRF header.
// A refusal, {"problem": {what, safe, next, details}}, is thrown as
// what is in it.
export async function api(path, body) {
  const opt = { credentials: "same-origin", headers: {} };
  if (body !== undefined) {
    opt.method = "POST";
    opt.headers["Content-Type"] = "application/json";
    opt.headers["X-Gitbox-CSRF"] = S.csrf;
    opt.body = JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch("/api/" + path, opt);
  } catch (e) {
    lostContact(0);
    throw { what: "Gitbox did not answer.", next: "If it has stopped, this page says so in a moment.", gone: true };
  }
  if (res.status === 401) {
    if (path === "end") S.endAsked = false; // refused, so nothing ends
    toSignIn();
    throw { what: "This page took a break.", next: "Open it again." };
  }
  let data = null;
  try {
    data = await res.json();
  } catch (e) {
    data = null;
  }
  if (!res.ok) {
    const p = data && data.problem && data.problem.what ? data.problem : { what: "Gitbox refused that (" + res.status + ")." };
    p.status = res.status;
    throw p;
  }
  return data;
}
