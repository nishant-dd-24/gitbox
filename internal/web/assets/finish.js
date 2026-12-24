// Ending (spec F; D-069), and taking the project off this PC.

import { S, el, byId, fill, button, api } from "./core.js";
import { managedMode } from "./words.js";
import { problem, lines, setMain, focusHeading } from "./parts.js";
import { signInButton } from "./connect.js";
import { editorButton, editorNote } from "./facts.js";
import { hideClosed } from "./live.js";
import { drawLedger, route } from "./main.js";

export async function askEnd() {
  if (S.ending) return;
  S.view = "end";
  S.endWaits = S.help = false;
  byId("strip").hidden = true;
  if (!byId("ledger").hidden) drawLedger();
  const gate = el("div", { class: "gate" }, el("h1", { text: "End this session" }), el("p", { class: "second", role: "status", text: !managedMode() ? "Reading what is not saved." : S.state.backup && S.state.backup.signOut ? "Backing up your work to GitHub, and looking at what is only on this PC." : "Looking at what is only on this PC." }));
  setMain(gate);
  focusHeading(gate);
  let r;
  try {
    if (S.state.editor) S.editor = await api("editor");
    r = await api("end", { confirm: false });
  } catch (e) {
    fill(gate, el("h1", { text: "End this session" }), problem(e), el("div", { class: "actions" }, button("Keep working", keepWorking)));
    return;
  }
  if (S.view !== "end") return;
  if (r.title) return askLeave(gate, r);
  const go = button("End session", confirmEnd, "primary");
  fill(gate, el("h1", { text: "End this session" }), editorNote(askEnd), lines(r.lines),
    el("p", { class: "second", text: endingMeans() }),
    el("div", { class: "actions" }, go, button("Keep working", keepWorking)),
    removeOffer());
  focusHeading(gate);
}

export function removeOffer() {
  return S.state.removable ? el("section", { class: "lines" },
    el("p", { text: "Finished with this project here? Gitbox can take it off this PC once GitHub has all of it." }),
    el("div", { class: "actions" }, button("See what would be removed", askRemove, "small"))) : null;
}

// askLeave asks only when something would stay on this PC. The main button
// is the safe way, and ends the session once the work is on GitHub.
function askLeave(gate, r) {
  const unsaved = S.editor && S.editor.unsaved;
  if (!r.ask && !unsaved) return confirmEnd();
  const safe = unsaved ? null
    : r.connect ? signInButton("primary", "Sign in to GitHub and back up")
    : r.again ? button("Try the backup again", askEnd, "primary") : null;
  fill(gate, el("h1", { text: r.title }), lines(r.lines),
    unsaved ? el("div", { class: "actions" }, editorButton(askEnd, "primary")) : null,
    S.editorProblem ? problem(S.editorProblem) : null,
    el("p", { class: "second", text: (r.connect ? "Signed in, Gitbox backs everything up, signs you out again and ends. " : "") + endingMeans() }),
    el("div", { class: "actions" }, safe, button("End anyway", confirmEnd, safe || unsaved ? "" : "primary"), button("Keep working", keepWorking)),
    removeOffer());
  focusHeading(gate);
}

function endingMeans() {
  if (!managedMode()) return "Ending stops this web interface and removes its sign-in file. The workspace and its files stay on this computer.";
  const b = S.state.backup;
  return "Ending " + (b && b.signOut ? "backs up your work, signs you out of GitHub and stops this page." : "stops this page.") + " The project's folder stays on this PC.";
}

async function askRemove() {
  S.view = "end";
  const title = "Remove the project from this PC";
  const gate = el("div", { class: "gate" }, el("h1", { text: title }), el("p", { class: "second", role: "status", text: "Bringing your work to GitHub, and looking at what is only on this PC." }));
  setMain(gate);
  focusHeading(gate);
  let r;
  try {
    r = await api("remove", { confirm: false });
  } catch (e) {
    fill(gate, el("h1", { text: title }), problem(e),
      el("div", { class: "actions" }, button("Check again", askRemove), button("Keep the project", askEnd)));
    focusHeading(gate);
    return;
  }
  if (S.view !== "end" || S.ending) return;
  const stay = button("Keep the project", askEnd);
  const go = button(r.risky ? "Remove it and lose these files" : "Remove from this PC", async () => {
    go.disabled = stay.disabled = true;
    go.textContent = "Removing";
    try {
      await api("remove", { confirm: true });
    } catch (e) {
      fill(gate, el("h1", { text: title }), problem(e),
        el("div", { class: "actions" }, button("Check again", askRemove), button("Keep the project", askEnd)));
      focusHeading(gate);
      return;
    }
    confirmEnd(true);
  }, "danger");
  fill(gate, el("h1", { text: title }), lines(r.lines), el("div", { class: "actions" }, go, stay));
  focusHeading(gate);
}

function keepWorking() {
  location.hash = "#work";
  S.view = "";
  route();
}

// The stream's "ending" event usually arrives before the answer to
// this request; this tab then waits for the answer, which lists the
// steps, rather than saying another tab ended the session.
async function confirmEnd(removed) {
  let r;
  S.endAsked = true;
  if (managedMode()) {
    const out = S.state.backup && S.state.backup.signOut;
    const now = removed === true ? "The project is off this PC." + (out ? " Signing you out of GitHub." : "")
      : out ? "Making a last copy of your work, backing it up to GitHub, and signing you out." : "Making a last copy of your work.";
    const gate = el("div", { class: "gate" }, el("h1", { text: "Ending the session" }), el("p", { role: "status", text: now + " Leave this page open." }));
    setMain(gate);
    focusHeading(gate);
  }
  try {
    r = await api("end", { confirm: true });
  } catch (e) {
    if (!e.gone) {
      S.endAsked = false;
      byId("main").append(problem(e));
      return;
    }
    drawEnding(null, true); // no answer: Gitbox may already have stopped
    return;
  }
  drawEnding(r.steps || null, true, r.last, r.safe);
}

// drawEnding shows the last steps as PENDING and marks one done only
// when the page sees it: when Gitbox stops answering.
export function drawEnding(steps, mine, last, safe) {
  if (S.endingShown) return;
  S.ending = S.endingShown = true;
  clearTimeout(S.draft);
  if (S.closed) hideClosed();
  clearTimeout(S.tick);
  if (S.events) S.events.close();
  byId("ledger").hidden = byId("strip").hidden = byId("help-box").hidden = true;
  const marks = [];
  const list = steps ? el("ol", { class: "checklist" }, steps.map((s) => {
    const m = el("span", { class: "mark second", text: s.state });
    marks.push({ name: s.name, m });
    return el("li", {}, m, el("span", { text: s.name }));
  })) : null;
  const student = managedMode();
  const said = el("p", { role: "status", class: "second", text: student ? "Gitbox is closing." : "Waiting for Gitbox to stop answering." });
  const known = student && last && last.length;
  document.title = known && !safe ? "Some work is only on this PC" : "Gitbox has ended";
  const gate = el("div", { class: "gate" }, el("h1", { text: !known ? "Ending the session" : safe ? "GitHub has your work" : "Some of your work is only on this PC" }),
    steps ? null : el("p", { text: mine ? "This session is ending." : "This session is ending; it was ended from another tab or " + (managedMode() ? "from Gitbox's window." : "the terminal.") }),
    last && last.length ? lines(last) : null,
    student ? null : list, said);
  setMain(gate);
  focusHeading(gate);
  const began = Date.now();
  let warned = false;
  const poll = async () => {
    try {
      await fetch("/api/state", { credentials: "same-origin", cache: "no-store" });
    } catch (e) {
      for (const x of marks) {
        if (x.name === "Stop answering on this address") {
          x.m.textContent = "DONE";
          x.m.className = "mark ok";
        }
      }
      said.textContent = managedMode() ? "Gitbox has stopped. You can close this window."
        : "Gitbox has stopped answering. This page cannot see the rest; the terminal where Gitbox ran says when its sign-in file and private directory are removed. This tab can be closed.";
      return;
    }
    if (!warned && Date.now() - began > 30000) {
      warned = true;
      said.className = "warn";
      said.textContent = "Gitbox is still answering after 30 seconds. " + (managedMode() ? "Its window says what it is waiting for." : "The terminal where it runs says what it is waiting for; Ctrl-C there stops it.");
    }
    setTimeout(poll, 500);
  };
  setTimeout(poll, 300);
}
