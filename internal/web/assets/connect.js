// The sign-in to GitHub, and the backup that needs it (spec B). No QR yet,
// P-ADR-12 waits.

import { S, el, byId, fill, button, api } from "./core.js";
import { mmss } from "./words.js";
import { problem, working, focusHeading } from "./parts.js";
import { drawAll, drawTask, loadStatus, showChanges } from "./work.js";
import { drawFacts } from "./facts.js";
import { runReview, tell } from "./review.js";
import { askEnd } from "./finish.js";

export function drawSignIn() {
  const box = byId("signin");
  clearInterval(S.tick);
  const c = S.signIn;
  if (!c || S.ending) {
    box.hidden = true;
    fill(box);
    return;
  }
  const backup = S.state && S.state.backup;
  const later = backup ? button("Not now", async () => {
    later.disabled = true;
    await putOff();
    later.disabled = false;
  }) : null;
  const code = el("p", { class: "code", text: c.code });
  const left = el("p", { class: "when", role: "timer", "aria-live": "off" });
  const copy = button("Copy code", async () => {
    try {
      await navigator.clipboard.writeText(c.code);
      copy.textContent = "Code copied";
    } catch (e) {
      copy.textContent = "The browser refused; select the code to copy it";
    }
  });
  fill(box, el("section", { class: "gate", "aria-labelledby": "signin-h" },
    el("h2", { id: "signin-h", text: "Sign in to GitHub on your phone, not on this computer" }),
    el("p", { text: (backup ? "" : "The operation that is running needs GitHub. ") + "On your phone, open this address and type the code:" }),
    el("p", { class: "uri", text: c.uri }),
    code,
    el("div", { class: "actions" }, copy, later, left),
    backup ? el("p", { text: backup.explain }) : null,
    el("p", { class: "second small", text: "Gitbox goes on by itself once GitHub accepts the code. Your GitHub password is typed only on GitHub." })));
  const tick = () => {
    const s = Math.round((new Date(c.expires) - Date.now()) / 1000);
    if (s > 0) {
      left.textContent = "Expires in " + mmss(s);
      return;
    }
    left.textContent = "This code has expired. If the operation does not show a new one, start it again.";
    code.classList.add("expired");
    clearInterval(S.tick);
  };
  tick();
  S.tick = setInterval(tick, 1000);
  box.hidden = false;
  if (S.wantCode) focusHeading(box);
  S.wantCode = false;
}

// ---- Signing in and out, and work from elsewhere (Managed Mode). ----

// signIn starts a sign-in to GitHub. The keyboard goes to the code once it
// is there.
export async function signIn() {
  if (S.view === "end") S.endWaits = true;
  if (S.signIn) return focusHeading(byId("signin")); // the code is there
  S.wantCode = true;
  S.stepProblem = null;
  try {
    await api("backup/signin", {});
  } catch (e) {
    S.wantCode = false;
    S.stepProblem = e;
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
  S.pressed = true;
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
    if (S.view === "workbench") loadStatus();
  }, "small");
  out.disabled = S.ending;
  return out;
}

export function gotBackup(b) {
  S.state.backup = b;
  if (S.view === "workbench") drawFacts();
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
  return [el("div", { class: "lead", "data-key": "lead" }, el("h1", { id: "headline", tabindex: "-1", text: "Delete this backup on GitHub?" }),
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
