// The page starts here: the bar at the top, and which view is shown.

import { S, el, byId, fill, api } from "./core.js";
import { plural, managedMode } from "./words.js";
import { problem, setMain, focusHeading } from "./parts.js";
import { drawSignIn } from "./connect.js";
import { drawWork, loadEditor, toMessage } from "./work.js";
import { loadRecovery, drawActivity } from "./history.js";
import { drawPreflight, drawInspector } from "./details.js";
import { askEnd, drawEnding } from "./finish.js";
import { openEvents } from "./live.js";

function isolation() {
  const st = S.state;
  const c = st.contract;
  if (st.trusted) {
    // Trusted and Managed Mode work on the user's own folder; the bar
    // says so on every view (addendum §6).
    if (st.trusted.managed) return "Managed Mode · your own folder";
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

export function drawLedger() {
  const st = S.state;
  byId("ledger").hidden = false;
  byId("repo").textContent = st.repo;
  for (const v of ["workbench", "activity", "inspector"]) {
    const a = byId("nav-" + v);
    if (S.view === v) a.setAttribute("aria-current", "page");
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
  byId("level-label").hidden = managedMode(); // the Inspector has it
  byId("end").onclick = askEnd;
  drawBusy();
}

export function drawBusy() {
  const b = byId("busy");
  fill(b);
  if (S.busy) {
    b.append(el("span", { text: "Running: " + S.busy + "." }));
    if (S.lastNote) b.append(" ", el("span", { class: "second", text: S.lastNote }));
  } else if (S.state && S.state.broken > 0) {
    b.append(el("span", { class: "danger", text: plural(S.state.broken, "sandbox") + " not fully taken apart. " }),
      el("a", { href: "#inspector", text: "See the Inspector" }));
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

// ---- Routing. ----

export async function refreshState() {
  S.state = await api("state");
  S.busy = S.state.busy || "";
  S.signIn = S.state.signIn || null;
}

export function route() {
  if (S.ending) return;
  const st = S.state;
  if (st.blocked.length || !st.levelChosen) {
    S.view = "preflight";
    return drawPreflight();
  }
  const v = location.hash.slice(1);
  S.view = v === "activity" || v === "inspector" ? v : "workbench";
  drawLedger();
  if (S.signIn && !S.putOff) {
    drawSignIn();
    if (S.view === "connect") return;
  }
  loadRecovery();
  if (S.view === "workbench") drawWork();
  else if (S.view === "activity") drawActivity();
  else drawInspector();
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
  window.addEventListener("hashchange", () => {
    if (S.ending || S.view === "preflight") return;
    route();
    // The menu keeps the keyboard otherwise, two stops before the new view.
    focusHeading(byId("main"));
  });
  route();
}

start();
