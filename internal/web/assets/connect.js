// The sign-in to GitHub, and the backup that needs it (spec B). No QR yet,
// P-ADR-12 waits.

import { S, el, byId, fill, update, button, api } from "./core.js";
import { plural, mmss } from "./words.js";
import { problem, lines, focusHeading } from "./parts.js";
import { drawRail } from "./work.js";
import { nextStep, runReview } from "./review.js";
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
    if (S.review) S.review.waiting = false;
    S.endWaits = false;
    try {
      await api("backup/later", {});
    } catch (e) {
      later.disabled = false; // the code runs out by itself
    }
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

// ---- The backup to GitHub (Managed Mode): where it stands is beside
// the files, and earlier backups are above them. ----

// signInButton starts a sign-in to GitHub. The keyboard goes to the code
// once it is there.
export function signInButton(cls, text) {
  const b = button(text || "Sign in to GitHub", async (ev) => {
    if (S.view === "end") S.endWaits = true;
    if (S.signIn) return focusHeading(byId("signin")); // the code is there
    const pressed = ev.currentTarget;
    pressed.disabled = true;
    S.wantCode = true;
    try {
      await api("backup/signin", {});
    } catch (e) {
      S.wantCode = false;
      pressed.disabled = false;
    }
  }, cls);
  b.disabled = S.ending;
  return b;
}

export function backupNote() {
  const b = S.state && S.state.backup;
  if (!b) return null;
  const out = button(S.signingOut ? "Signing out" : "Sign out of GitHub", async () => {
    S.signingOut = true;
    drawRail();
    let b = null;
    let failed = null;
    try {
      b = (await api("backup/signout", {})).backup;
    } catch (e) {
      failed = e;
    }
    S.signingOut = false;
    gotBackup(b || S.state.backup);
    const here = byId("backup-note");
    if (failed && here) here.append(problem(failed));
  });
  out.disabled = !!S.signingOut || S.ending;
  return el("div", { id: "backup-note", class: "editor-note", role: b.safe ? null : "status" },
    b.words.map((w) => el("p", { class: (b.safe ? "second" : "warn") + " small", text: w })),
    b.signIn ? el("div", { class: "actions" }, signInButton()) : null,
    b.signOut ? el("div", { class: "actions" }, out) : null);
}

// ---- Databases (Managed Mode): Git ignores them, and a copy is a file
// like any other. ----

export function gotBackup(b) {
  S.state.backup = b;
  drawEarlier();
  if (S.view === "workbench" && S.status) drawRail();
  connected();
}

export function drawEarlier() {
  const box = byId("earlier");
  const b = S.state && S.state.backup;
  const e = b && b.earlier[0];
  const told = S.earlier || {};
  if (S.ending || S.view === "preflight" || S.view === "end" || (!e && !told.lines)) {
    box.hidden = true;
    return;
  }
  const act = (path) => async () => {
    S.earlier = { id: e.id, working: true };
    drawEarlier();
    try {
      const r = await api(path, { id: e.id });
      S.earlier = { lines: r.lines };
      if (r.backup) S.state.backup = r.backup;
    } catch (x) {
      S.earlier = { id: e.id, problem: x };
    }
    drawEarlier();
  };
  const set = (v) => () => {
    S.earlier = v;
    drawEarlier();
  };
  if (told.lines) {
    update(box, el("div", { class: "strip-text", role: "status" }, lines(told.lines)), el("div", { class: "actions" }, button("Close", set(null))));
    box.hidden = false;
    return;
  }
  const mine = told.id === e.id ? told : {};
  const others = b.earlier.length - 1;
  const bring = button(mine.working ? "Working" : "Bring it back", act("backup/bring"));
  const del = e.local ? button("Keep the saved version", act("backup/delete")) : button("Delete the backup", set({ id: e.id, sure: true }));
  const sure = button("Delete it for good", act("backup/delete"), "danger");
  for (const x of [bring, del, sure]) x.disabled = !!mine.working || !!S.busy;
  update(box,
    el("div", { class: "strip-text" },
      el("p", {}, e.words, others > 0 ? el("span", { class: "second", text: " " + plural(others, "older backup") + " after this one." }) : null),
      mine.sure ? el("p", { class: "danger", text: "This deletes the backup on GitHub. Nobody can bring it back after that." }) : null,
      mine.problem ? problem(mine.problem) : null,
      mine.problem && mine.problem.do !== "again" ? el("div", { class: "actions" }, nextStep(mine.problem, act("backup/bring"))) : null),
    mine.sure ? el("div", { class: "actions" }, sure, button("Keep it", set(null))) : el("div", { class: "actions" }, bring, del));
  box.hidden = false;
}

// ---- The recovery strip (spec C) and a snapshot's page. ----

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
  if (rv && rv.waiting && !rv.running) runReview();
}
