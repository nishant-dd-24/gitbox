// The page starts here: the bar at the top, and which view is shown.

import { S, el, byId, fill, api } from "./core.js";
import { plural, managedMode } from "./words.js";
import { problem, setMain, focusHeading } from "./parts.js";
import { drawSignIn } from "./connect.js";
import { drawWork, loadEditor, toMessage } from "./work.js";
import { loadRecovery, drawHistory } from "./history.js";
import { drawPreflight, drawDetails } from "./details.js";
import { drawHelp, showHelp } from "./help.js";
import { askEnd, drawEnding } from "./finish.js";
import { openEvents } from "./live.js";
import { drawHome, homeBar } from "./home.js";
import { drawArrived, leaveArrived } from "./arrived.js";

function isolation() {
  const st = S.state;
  const c = st.contract;
  if (st.trusted) {
    // Trusted Mode works on the user's own folder; the bar says so on every
    // view (addendum §6). In Managed Mode there is no other: Details says it.
    if (st.trusted.managed) return "";
    if (!c) return "Trusted Mode · your own folder · local only";
    switch (st.level) {
      case "beginner":
        return "Trusted Mode · your own folder";
      case "advanced":
        return "Trusted Mode · Git as you · uploads in " + c.backend;
      default:
        return "Trusted Mode · Git as you · uploads and fetches in " + c.backend + " · " + c.profile;
    }
  }
  if (!c) return "No sandbox yet";
  const on = c.rows.filter((r) => r.enforced).length;
  switch (st.level) {
    case "beginner":
      return "Isolated · " + c.backend;
    case "advanced":
      return c.backend + " · " + c.profile + " profile · " + on + "/" + c.rows.length + " protections";
    default:
      return c.backend + " · " + c.profile + " · " + on + "/" + c.rows.length + " enforced · one sandbox per operation";
  }
}

// middle shortens a long name in its middle: what tells two of them apart is
// mostly at the end.
export const middle = (s, n) => (s.length <= n ? s : s.slice(0, Math.ceil(n / 2) - 1) + "\u2026" + s.slice(-Math.floor(n / 2)));

export function drawLedger() {
  const st = S.state;
  byId("ledger").hidden = false;
  byId("ledger").classList.toggle("at-home", !!st.home);
  byId("places").hidden = !!st.home;
  byId("mode").hidden = managedMode(); // Details has the level; the buttons say what runs
  byId("help").onclick = () => showHelp(!S.help);
  if (st.home) {
    homeBar();
    return drawHelp();
  }
  const name = managedMode() ? st.repo.split("/").pop() : st.repo;
  byId("repo").textContent = middle(name, 24); // the whole of it is in Details
  for (const v of ["work", "history", "details"]) {
    const a = byId("nav-" + v);
    if (S.view === v || (v === "work" && S.view === "arrived")) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  }
  byId("isolation").textContent = isolation();
  byId("isolation").classList.toggle("trusted", !!st.trusted);
  const sel = byId("level");
  if (!sel.options.length) {
    for (const l of st.levels) sel.append(el("option", { value: l.id, text: l.name }));
    sel.addEventListener("change", () => chooseLevel(sel.value));
  }
  sel.value = st.level;
  byId("end").onclick = askEnd;
  byId("who").textContent = st.backup ? middle(st.backup.account, 24) : "";
  drawBusy();
  drawHelp();
}

export function drawBusy() {
  const b = byId("busy");
  fill(b);
  if (S.busy) {
    b.append(el("span", { text: "Running: " + S.busy + "." }));
    if (S.lastNote) b.append(" ", el("span", { class: "second", text: S.lastNote }));
  } else if (S.state && S.state.broken > 0) {
    b.append(el("span", { class: "danger", text: plural(S.state.broken, "sandbox") + " not fully taken apart. " }),
      el("a", { href: "#details", text: "See Details" }));
  }
}

export async function chooseLevel(level) {
  try {
    const r = await api("level", { level });
    await refreshState();
    if (r.note) S.levelNote = r.note;
    route();
  } catch (e) {
    fill(byId("busy"), el("span", { class: "danger", text: e.what }));
  }
}

// setTheme shows the page in light or dark; "" is what Windows has. The
// server sends the page with it, so this is only for a change (W-12).
export function setTheme(theme) {
  S.state.theme = theme;
  if (theme) document.documentElement.setAttribute("data-theme", theme);
  else document.documentElement.removeAttribute("data-theme");
}

// ---- Routing. ----

export async function refreshState() {
  S.state = await api("state");
  S.busy = S.state.busy || "";
  S.signIn = S.state.signIn || null;
}

export function route() {
  if (S.ending) return;
  const st = S.state;
  if (st.home) {
    if (S.signIn && !S.putOff) drawSignIn();
    if (S.view !== "connect") drawHome();
    return;
  }
  if (st.blocked.length || !st.levelChosen) {
    S.view = "preflight";
    return drawPreflight();
  }
  const v = location.hash.slice(1);
  // The end of a first upload stands until the student goes anywhere.
  if (st.arrived && v) leaveArrived();
  S.view = st.arrived ? "arrived" : v === "history" || v === "activity" ? "history" : v === "details" || v === "inspector" ? "details" : "work";
  drawLedger();
  if (S.signIn && !S.putOff) {
    drawSignIn();
    if (S.view === "connect") return;
  }
  loadRecovery();
  if (S.view === "arrived") return drawArrived();
  if (S.view === "work") return drawWork();
  document.title = (S.view === "history" ? "History" : "Details") + ", " + st.repo.split("/").pop();
  if (S.view === "history") drawHistory();
  else drawDetails();
}

// next is what the first stop of the page leads to: where something is to
// be written or pressed, or the heading if nothing is.
function next(ev) {
  ev.preventDefault();
  const to = byId("msg") || byId("main-act") || byId("main").querySelector("button.primary");
  if (to && !to.disabled) to.focus();
  else focusHeading(byId("main"));
}

async function start() {
  try {
    const s = await api("session");
    S.csrf = s.csrf;
    await refreshState();
  } catch (e) {
    const gate = el("div", { class: "gate" }, el("h1", { text: "Gitbox" }), problem(e));
    setMain(gate);
    return;
  }
  S.message = S.state.draft || "";
  if (S.state.ending) return drawEnding(null);
  openEvents();
  // The user comes back from the editor to this page.
  window.addEventListener("focus", loadEditor);
  window.addEventListener("keydown", toMessage);
  window.addEventListener("keydown", (ev) => { if (ev.key === "Escape" && S.help) showHelp(false); });
  byId("skip").addEventListener("click", next);
  window.addEventListener("hashchange", () => {
    if (S.ending || S.view === "preflight") return;
    route();
    // The menu keeps the keyboard otherwise, two stops before the new view.
    focusHeading(byId("main"));
  });
  route();
}

start();
