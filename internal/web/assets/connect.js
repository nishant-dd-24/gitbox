// Signing in to GitHub with the phone: a view of its own while a code waits
// (DESIGN_SYSTEM.md, section 6.9), and what else belongs to the account.

import { S, el, byId, button, api } from "./core.js";
import { problem, working, setMain, focusHeading, headline } from "./parts.js";
import { drawAll, drawTask, loadStatus, showChanges } from "./work.js";
import { drawFacts } from "./facts.js";
import { runReview, tell } from "./review.js";
import { askEnd } from "./finish.js";
import { route, drawLedger } from "./main.js";

const over = (c) => new Date(c.expires) - Date.now() <= 0;

// drawSignIn follows the code that waits: with one the page shows it, and
// without one it goes back to where the student was.
export function drawSignIn() {
  if (S.ending) return;
  const c = S.signIn;
  if (c && !over(c)) {
    if (S.view !== "connect") S.cameFrom = S.view;
    S.view = "connect";
    S.shownCode = c;
    S.signInProblem = null;
    return drawConnect(c);
  }
  if (S.view !== "connect") return;
  // A code that ran out is not taken away without a word.
  if (!c && S.shownCode && over(S.shownCode) && !signedIn() && !S.putOff) return drawConnect(null);
  leave();
}

const signedIn = () => !!(S.state.backup && S.state.backup.signOut);

function leave() {
  clearTimeout(S.tick);
  const from = S.cameFrom;
  S.shownCode = S.cameFrom = null;
  if (from !== "end") {
    S.view = "";
    return route();
  }
  S.view = "end";
  if (!S.endWaits) askEnd(); // else the end goes on once GitHub has said yes
}

function drawConnect(c) {
  clearTimeout(S.tick);
  const backup = S.state.backup;
  if (!byId("ledger").hidden) drawLedger();
  const step = (n, title, ...more) => el("li", {}, el("span", { class: "no", "aria-hidden": "true", text: n }), el("div", {}, el("p", { class: "t", text: title }), more));
  const left = el("span", { role: "timer", "aria-live": "off" });
  const copy = button("Copy the code", async () => {
    try {
      await navigator.clipboard.writeText(c.code);
      copy.textContent = "Copied";
    } catch (e) {
      copy.textContent = "Select the code to copy it";
    }
    setTimeout(() => { copy.textContent = "Copy the code"; }, 2000);
  }, "small");
  const fresh = backup ? button("Get a new code", newCode, c ? "small" : "primary") : null;
  const address = (c || S.shownCode || { uri: "github.com/login/device" }).uri.replace(/^https:\/\//, "");
  const body = c ? [el("p", { class: "code", text: c.code }), el("p", { class: "second" }, left), el("div", { class: "actions" }, copy, fresh)]
    : [S.signInProblem ? problem(S.signInProblem) : el("p", { class: "second", text: "This code no longer works." }), el("div", { class: "actions" }, fresh)];
  const known = address === "github.com/login/device";
  const view = el("div", { class: "page" }, el("h1", { text: "Sign in to GitHub with your phone" }), c && c.why ? el("p", { text: c.why }) : null,
    el("div", { class: "connect" },
      el("ol", { class: "steps" },
        step("1", known ? "Scan the picture with your phone\u2019s camera" : "Open this address on your phone", el("p", { class: "second" }, known ? "Or open " : "", el("span", { class: "uri", text: address }), known ? " on the phone." : "")),
        step("2", "Type this code there", body),
        step("3", "Press Authorize", el("p", { class: "second", text: "This page goes on by itself." }))),
      known ? el("div", { class: "qr" }, byId("qr").content.firstElementChild.cloneNode(true)) : null),
    el("p", { class: "second fine", text: (backup ? backup.explain + " " : "What you started needs GitHub, and goes on after this. ") + "Your password stays on your phone." }),
    backup ? el("div", { class: "actions" }, button("Not now", putOff)) : null,
    c && known && S.state.browse ? ownPC(c) : null);
  setMain(view);
  focusHeading(view);
  if (!c) return;
  const tick = () => {
    if (S.closed) return; // nobody waits for the answer any more
    const s = (new Date(c.expires) - Date.now()) / 1000;
    if (s <= 0) return drawConnect(null);
    left.textContent = worksFor(Math.floor(s / 60));
    S.tick = setTimeout(tick, Math.min(s, s % 60 || 60) * 1000 + 50);
  };
  tick();
}

export const worksFor = (min) => !min ? "Works for less than a minute." : min === 1 ? "Works for one more minute." : "Works for " + min + " more minutes.";

// ownPC is the way without a phone, for a PC that nobody else uses.
function ownPC(c) {
  const out = el("p", { class: "second fine", role: "status" });
  const go = button("This is my own PC", async () => {
    let copied = true;
    try {
      await navigator.clipboard.writeText(c.code);
    } catch (e) {
      copied = false;
    }
    try {
      await api("backup/browse", {});
    } catch (e) {
      out.replaceChildren(problem(e));
      return;
    }
    out.textContent = "GitHub is open in your browser. " + (copied ? "The code is copied: paste it there with Ctrl+V." : "Type the code there.");
  }, "quiet");
  return el("section", { class: "own" }, el("p", { class: "second fine", text: "Without your phone: Gitbox opens GitHub in the browser of this PC. Do that only on a PC of your own, because the browser stays signed in to GitHub." }),
    el("div", { class: "actions" }, go), out);
}

// newCode lets the code go that waits, and asks for another.
async function newCode(ev) {
  ev.currentTarget.disabled = true;
  S.renewing = true;
  try {
    await api("backup/later", { renew: true });
    await api("backup/signin", {});
  } catch (e) {
    S.renewing = false;
    S.signInProblem = e;
    drawConnect(null);
  }
}

// asked: GitHub has answered, one way or the other.
export function asked() {
  if (S.doing === "connect") S.doing = "";
}

// signInFailed: GitHub or the way there said no. The view stays, with why.
export function signInFailed(p) {
  S.renewing = false;
  asked();
  S.signInProblem = p;
  if (S.view === "connect") return drawConnect(null);
  S.stepProblem = p;
  drawAll();
}

// ---- Signing in and out, and work from elsewhere (Managed Mode). ----

// signIn starts a sign-in to GitHub. The keyboard goes to the code once it
// is there.
export async function signIn() {
  if (S.view === "end") S.endWaits = true;
  S.putOff = false;
  S.stepProblem = null;
  if (S.signIn) return drawSignIn(); // the code is there
  S.doing = S.doing || "connect";
  drawTask();
  try {
    await api("backup/signin", {});
  } catch (e) {
    S.stepProblem = e;
    asked();
    drawTask();
  }
}

export function signInButton(cls, text) {
  const b = button(text || "Sign in to GitHub", signIn, cls);
  b.disabled = S.ending;
  return b;
}

// putOff is "Not now": what waits for the sign-in does not wait on.
export async function putOff() {
  if (S.review) S.review.waiting = false;
  S.endWaits = false;
  S.pressed = S.putOff = true;
  if (S.view === "connect" && !S.signIn) leave(); // the code is gone already
  try {
    await api("backup/later", {});
  } catch (e) {
    S.stepProblem = e;
    drawTask();
  }
}

export function signOutButton() {
  const b = S.state && S.state.backup;
  if (!b || !b.signOut) return null;
  const out = button(S.signingOut ? working("Sign out of GitHub", "Signing out\u2026") : "Sign out of GitHub", async () => {
    if (S.signingOut) return;
    S.signingOut = true;
    S.stepProblem = null;
    drawFacts();
    let b = null;
    try {
      b = (await api("backup/signout", {})).backup;
    } catch (e) {
      S.stepProblem = e;
    }
    S.signingOut = false;
    gotBackup(b || S.state.backup);
    if (S.view === "work") loadStatus();
  }, "small");
  out.disabled = S.ending;
  return out;
}

export function gotBackup(b) {
  if (b.account && S.state.backup && !S.state.backup.signOut && !S.review) S.told = { said: "Signed in to GitHub as " + b.account, lines: [] };
  S.state.backup = b;
  asked();
  drawAll();
  connected();
}

// ---- Work from another PC, or typing that was never saved: the state
// offers it, and these carry the answer out. ----

const earlier = () => S.state.backup && S.state.backup.earlier[0];

async function answer(path, doing) {
  const e = earlier();
  if (!e || S.doing) return;
  S.doing = doing;
  S.pressed = true;
  S.stepProblem = null;
  drawAll();
  let r = { said: "", lines: [] };
  try {
    r = await api(path, { id: e.id });
    if (r.backup) S.state.backup = r.backup;
    S.dropping = false;
  } catch (x) {
    S.stepProblem = x;
  }
  await tell(r);
}

export const bring = () => answer("backup/bring", "bring");

// drop declines it. What only GitHub has is gone then, so that asks once.
export function drop() {
  if (!earlier()) return;
  if (earlier().local) return answer("backup/delete", "decline");
  S.dropping = true;
  S.pressed = true;
  drawAll();
  focusHeading(byId("task"));
}

export function dropTask() {
  const on = S.doing === "decline";
  const go = button(on ? working("Delete the backup", "Deleting\u2026") : "Delete the backup", () => answer("backup/delete", "decline"), "danger filled");
  const keep = button("Keep it", showChanges);
  keep.disabled = on;
  return [el("div", { class: "lead", "data-key": "lead" }, headline("Delete this backup on GitHub?"),
    el("p", { text: "Nobody can bring it back after that. The files in this folder stay as they are." })),
  S.stepProblem ? problem(S.stepProblem) : null,
  el("div", { class: "actions next", "data-key": "drop" }, go, keep)];
}

// connected goes on with what was refused for want of a sign-in, once:
// refused again, it waits for a button.
function connected() {
  const rv = S.review;
  const b = S.state.backup;
  if (S.signIn || S.ending || !b || !b.signOut) return;
  if (S.view === "end") {
    if (S.endWaits) askEnd();
    return;
  }
  if (rv && rv.waiting && !S.doing) runReview();
}
