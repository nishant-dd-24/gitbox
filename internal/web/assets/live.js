// Events (SSE): sign-in codes, notes, teardowns, the level, what is running,
// and the end; and noticing that Gitbox no longer answers.

import { S, el, byId, fill, toSignIn } from "./core.js";
import { managedMode } from "./words.js";
import { drawSignIn, signInFailed, asked, gotBackup } from "./connect.js";
import { loadStatus, drawAll, newest } from "./work.js";
import { loadRecovery } from "./history.js";
import { drawDetails } from "./details.js";
import { drawEnding } from "./finish.js";
import { gotHome } from "./home.js";
import { drawBusy, drawLedger, refreshState, route, setTheme } from "./main.js";

// lostContact is called when the stream of events breaks. A browser goes on
// trying by itself and says nothing, so the page asks Gitbox directly: after
// three seconds and after six. Without an answer it says that Gitbox is
// closed, and goes on asking, as it may have been only the PC that slept.
export async function lostContact(wait) {
  if (S.asking || S.ending) return;
  S.asking = true;
  const later = (ms) => new Promise((done) => setTimeout(done, ms));
  await later(wait);
  let there = await answers();
  if (!there && wait) {
    await later(wait);
    there = await answers();
  }
  while (!there && !S.ending) {
    showClosed();
    await later(3000);
    there = await answers();
  }
  S.asking = false;
  if (S.ending) return;
  if (S.events && S.events.readyState === EventSource.CLOSED) openEvents();
  if (S.closed) {
    hideClosed();
    try {
      await refreshState(); // or to the sign-in page, for another Gitbox
      if (S.view !== "end") route();
    } catch (e) {
      lostContact(3000);
    }
  }
}

// answers asks once, for at most two seconds.
async function answers() {
  const stop = new AbortController();
  const t = setTimeout(() => stop.abort(), 2000);
  try {
    const r = await fetch("/api/state", { credentials: "same-origin", cache: "no-store", signal: stop.signal });
    // The page took a break: say so, and do not look like a page that works.
    if (r.status === 401 && managedMode()) toSignIn();
    return r.ok || r.status === 401;
  } catch (e) {
    return false;
  } finally {
    clearTimeout(t);
  }
}

const below = () => [...document.body.children].filter((e) => e.id !== "closed" && e.tagName !== "SCRIPT");

function showClosed() {
  if (S.closed) return;
  S.closed = true;
  clearTimeout(S.tick);
  const w = S.state.stopped;
  const b = S.state.backup;
  const typed = S.message.trim();
  fill(byId("closed"), el("h2", { text: w.what }),
    el("p", { text: w.safe + (b ? " " + b.stopped : "") }),
    el("p", { text: w.next }),
    typed ? el("p", { class: "typed second" }, "The message you were writing: ", el("span", { text: typed })) : null);
  byId("closed").hidden = false;
  for (const e of below()) e.setAttribute("inert", "");
  document.title = w.what;
}

export function hideClosed() {
  S.closed = false;
  byId("closed").hidden = true;
  fill(byId("closed"));
  for (const e of below()) e.removeAttribute("inert");
  document.title = "Gitbox";
}

export function openEvents() {
  const es = new EventSource("/api/events");
  S.events = es;
  const on = (kind, f) => es.addEventListener(kind, (e) => {
    let d = null;
    try {
      d = JSON.parse(e.data);
    } catch (x) {
      return;
    }
    f(d);
  });
  on("note", (line) => {
    S.state.notes.push(line);
    S.lastNote = line;
    drawBusy();
    const log = byId("log");
    if (log) log.textContent = S.state.notes.join("\n");
  });
  on("signin", (c) => {
    S.signIn = c;
    asked();
    if (c) S.renewing = false;
    if (S.renewing) return; // the old code went, the new one comes
    drawSignIn();
  });
  on("signinfailed", signInFailed);
  on("backup", (b) => {
    gotBackup(b);
    if (!byId("ledger").hidden) drawLedger(); // who is signed in
    if (b.signOut && S.view === "connect" && !S.signIn) drawSignIn();
  });
  on("home", gotHome);
  // The project's own page is at this address now.
  on("opened", () => { es.close(); location.reload(); });
  on("next", (n) => {
    const next = newest(n);
    if (S.status) S.status.next = next;
    drawAll();
  });
  on("teardown", (t) => {
    S.state.teardowns.push(t);
    if (!t.destroyed) S.state.broken++;
    drawBusy();
    if (S.view === "details") drawDetails();
  });
  on("level", async (level) => {
    if (level === S.state.level) return;
    await refreshState();
    if (S.view !== "end" && S.view !== "preflight") route();
  });
  on("theme", setTheme);
  on("busy", (what) => {
    const was = S.busy;
    S.busy = what || "";
    if (!S.busy) S.lastNote = "";
    drawBusy();
    drawAll();
    if (was && !S.busy && !S.ending) {
      loadRecovery();
      if (S.view === "work" && !S.doing) loadStatus();
    }
  });
  // Trusted Mode: another program changed the repository.
  on("changed", () => {
    if (S.view === "work" && !S.busy && !S.doing && !S.ending) loadStatus();
  });
  on("ending", () => { if (!S.endAsked) drawEnding(null, false); });
  es.onerror = () => lostContact(3000);
}
