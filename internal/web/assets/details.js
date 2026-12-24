// The inspector (spec E), and the preflight before the work (spec A): it
// fails closed, and the level is presentation.

import { S, el, byId, fill, button, api } from "./core.js";
import { plural, when, beginner } from "./words.js";
import { problem, setMain, focusHeading } from "./parts.js";
import { askEnd, removeOffer } from "./finish.js";
import { chooseLevel, refreshState, route } from "./main.js";

// levelChoice is the choice of the level where it is no question before the
// work: it takes effect at once.
function levelChoice() {
  return el("fieldset", { id: "levels" },
    el("legend", { text: "How much should Gitbox show?" }),
    S.state.levels.map((l) => el("label", { class: "choice" },
      el("input", { type: "radio", name: "level", value: l.id, checked: l.id === S.state.level, onchange: () => chooseLevel(l.id) }),
      el("span", { class: "strong", text: l.name }),
      el("span", { class: "second", text: l.summary }))),
    el("p", { class: "second small", text: "This changes the words and how much is shown, nothing else." }));
}

// ---- A. Preflight (spec A): fail closed, level as presentation. ----

export function drawPreflight() {
  byId("ledger").hidden = true;
  byId("strip").hidden = byId("earlier").hidden = true;
  const st = S.state;
  const blocked = st.blocked.length > 0;
  const managed = !!(st.trusted && st.trusted.managed);
  let choice = st.level;
  const levels = el("fieldset", {},
    el("legend", { text: "How much should Gitbox show?" }),
    st.levels.map((l) => el("label", { class: "choice" },
      el("input", { type: "radio", name: "level", value: l.id, checked: l.id === st.level, onchange: () => { choice = l.id; } }),
      el("span", { class: "strong", text: l.name }),
      el("span", { class: "second", text: l.summary }))),
    el("p", { class: "second small", text: "This changes the words and how much is shown, " + (managed ? "nothing else." : "never what the sandbox allows.") + " The Experience menu at the top changes it later." }));
  const rows = st.contract
    ? el("ul", { class: "checklist" }, st.contract.rows.map((r) => el("li", {},
      el("span", { class: "mark " + (r.enforced ? "ok" : "warn"), text: r.enforced ? "PASS" : "NOT ENFORCED" }),
      el("span", { text: r.what }))))
    : null;
  const out = el("div", { class: "lines", role: "status" });
  const cont = button(blocked ? "Keep this level" : "Continue to the workbench", async () => {
    cont.disabled = true;
    try {
      await api("level", { level: choice });
      await refreshState();
      if (blocked) {
        cont.disabled = false;
        fill(out, el("p", { class: "ok", text: "Gitbox will use the " + choice + " level." }));
      } else {
        location.hash = "#workbench";
        route();
      }
    } catch (e) {
      cont.disabled = false;
      fill(out, problem(e));
    }
  }, blocked ? "" : "primary");
  const again = st.canDiagnose ? button("Check this computer again", async () => {
    again.disabled = true;
    fill(out, el("p", { class: "second", text: "Checking." }));
    try {
      const r = await api("diagnose", {});
      fill(out, el("pre", { class: "log", text: r.lines.join("\n") }),
        r.problem ? el("p", { class: "danger", text: r.problem }) : null,
        el("p", { class: "second", text: "After a fix, end this session and run 'gitbox ui --web' again; the sandbox is chosen when Gitbox starts." }));
    } catch (e) {
      fill(out, problem(e));
    }
    again.disabled = false;
  }) : null;
  const gate = el("div", { class: "gate" },
    el("header", {},
      el("h1", { class: "mono", text: managed ? st.repo : "gitbox " + st.version + " · PREFLIGHT" }),
      el("p", { text: blocked ? "No sandbox can start for " + st.repo + " on this computer as it is set up now. Gitbox does not fall back to running Git without one." : managed ? "Gitbox is ready. The project is in " + st.trusted.path + "." : "A sandbox can start for " + st.repo + " on this computer." })),
    st.sandbox && !managed ? el("p", {}, el("span", { class: "second", text: "Sandbox: " }), st.sandbox) : null,
    rows,
    blocked ? el("div", { class: "problem", role: "alert" },
      el("p", { class: "what", text: "FAIL" }),
      st.blocked.map((b) => el("p", { text: b }))) : null,
    levels,
    el("div", { class: "actions" }, cont, again, blocked ? button("End session", askEnd) : null),
    out);
  setMain(gate);
  focusHeading(gate);
}

// ---- B. Device sign-in to GitHub (spec B; no QR, P-ADR-12 waits). ----

function contractRows(c) {
  return el("ul", { class: "checklist" }, c.rows.map((r) => el("li", {},
    el("span", { class: "mark " + (r.enforced ? "ok" : "warn"), text: r.enforced ? "ENFORCED" : "NOT ENFORCED" }),
    el("span", { text: r.what }))));
}

function teardownList(tds) {
  if (!tds.length) return el("p", { class: "second small", text: "No operation has run yet in this session." });
  return el("ul", { class: "rows" }, tds.slice().reverse().map((t) => el("li", {},
    el("div", { class: "row-head" },
      el("span", { class: "tag " + (t.destroyed ? "ok" : "danger"), text: t.destroyed ? "TAKEN APART" : "NOT FULLY TAKEN APART" }),
      el("span", { class: "when", text: when(t.ended) }),
      el("span", { class: "small", text: t.what })),
    el("ul", {}, (t.steps || []).map((s) => {
      const st = s.state.toUpperCase();
      return el("li", { class: "small" },
        el("span", { class: "tag " + (st === "DONE" ? "ok" : st === "SKIPPED" ? "warn" : "danger"), text: st }), " ", s.name,
        s.err ? el("span", { class: "second", text: ": " + s.err }) : null,
        s.tries > 1 ? el("span", { class: "second", text: " (" + s.tries + " tries)" }) : null);
    })))));
}

function report() {
  const st = S.state;
  const out = ["Gitbox " + st.version + " · " + st.repo];
  if (st.trusted) out.push(st.trusted.managed ? "Mode: " + st.trusted.git : "Mode: Trusted, Git as you on " + st.trusted.path);
  out.push("Sandbox: " + (st.sandbox || "none"));
  if (st.contract) {
    out.push("Isolation contract, checked " + when(st.contract.checked) + ":");
    for (const r of st.contract.rows) out.push((r.enforced ? "  ENFORCED      " : "  NOT ENFORCED  ") + r.what);
    for (const l of st.contract.limits) out.push("  limit: " + l);
  }
  out.push("Sandboxes taken apart:");
  for (const t of st.teardowns) {
    out.push("  " + (t.destroyed ? "taken apart" : "NOT fully taken apart") + " · " + t.what + " · " + when(t.ended));
    for (const s of t.steps || []) out.push("    " + s.state + " " + s.name + (s.err ? ": " + s.err : ""));
  }
  out.push("Session log:");
  for (const n of S.state.notes) out.push("  " + n);
  return out.join("\n");
}

export function drawInspector() {
  const st = S.state;
  const c = st.contract;
  const diag = el("div", { role: "status" });
  if (S.diagnosis) diag.append(el("pre", { class: "log", text: S.diagnosis.lines.join("\n") }), el("p", { class: "when", text: "Checked " + when(S.diagnosis.at) }));
  const rerun = st.canDiagnose ? button("Re-run security check", async () => {
    rerun.disabled = true;
    fill(diag, el("p", { class: "second", text: "Checking this computer." }));
    try {
      S.diagnosis = await api("diagnose", {});
      fill(diag, el("pre", { class: "log", text: S.diagnosis.lines.join("\n") }),
        S.diagnosis.problem ? el("p", { class: "danger", text: S.diagnosis.problem }) : null,
        el("p", { class: "when", text: "Checked " + when(S.diagnosis.at) }));
    } catch (e) {
      fill(diag, problem(e));
    }
    rerun.disabled = false;
  }) : null;
  const tables = el("div", { class: "grid2" },
    el("section", { "aria-labelledby": "prot-h" }, el("h2", { id: "prot-h", text: "Protections" }),
      c ? contractRows(c) : el("p", { class: "second", text: "No sandbox has been set up; the preflight check says why." })),
    el("section", { "aria-labelledby": "lim-h" }, el("h2", { id: "lim-h", text: "Limits and network" }),
      c && c.limits.length ? el("ul", {}, c.limits.map((l) => el("li", { class: "small", text: l }))) : el("p", { class: "second small", text: "None listed." }),
      el("p", { class: "second small", text: "Each operation's sandbox lasts only as long as the operation, so there are no live meters here; these are what every sandbox gets." })),
    el("section", { "aria-labelledby": "td-h" }, el("h2", { id: "td-h", text: "Sandboxes taken apart" }), teardownList(st.teardowns)),
    el("section", { "aria-labelledby": "diag-h" }, el("h2", { id: "diag-h", text: "This computer, checked again" }),
      diag.childNodes.length ? diag : (diag.append(el("p", { class: "second small", text: "Not checked again in this session." })), diag)));
  let body = tables;
  // Managed Mode has no sandbox, so there is nothing to list about one.
  const managed = !!(st.trusted && st.trusted.managed);
  if (managed) body = null;
  // A Trusted session says what it means before anything else.
  const mode = st.trusted ? el("section", { class: "lines", "aria-labelledby": "mode-h" },
    el("h2", { id: "mode-h", text: st.trusted.name + ", on " + st.trusted.path }),
    st.trusted.facts.map((f, i) => el("p", { class: i === st.trusted.facts.length - 1 ? "warn" : "", text: f })),
    st.trusted.managed ? null : el("p", { text: c ? "Uploads and fetches run in a sandbox (" + st.sandbox + ") that holds only a copy made for them." : "This repository has no GitHub repository, so nothing is uploaded or fetched." })) : null;
  if (beginner() && !managed) {
    const on = c ? c.rows.filter((r) => r.enforced).length : 0;
    const done = st.teardowns.filter((t) => t.destroyed).length;
    body = el("div", { class: "lines" },
      st.trusted ? null : el("p", { text: c ? "Each operation runs in its own sandbox (" + st.sandbox + "), which is taken apart when the operation ends." : "No sandbox can start on this computer yet." }),
      c ? el("p", { text: on + " of " + plural(c.rows.length, "protection") + " are enforced on this computer." }) : null,
      el("p", { class: st.broken ? "danger" : "", text: plural(done, "sandbox") + " taken apart so far in this session" + (st.broken ? "; " + st.broken + " not fully, which the details below show." : ".") }),
      el("p", { text: "Network access from a sandbox goes only to the hosts its profile allows." }),
      el("details", {}, el("summary", { text: "Inspect technical details" }), tables));
  }
  // What a student needs once is here, and not on the way to the work.
  const own = managed ? el("div", { class: "grid2" },
    el("section", { "aria-label": "How much Gitbox shows" }, levelChoice()),
    S.state.removable ? el("section", { "aria-labelledby": "off-h" }, el("h2", { id: "off-h", text: "Remove the project from this PC" }), removeOffer()) : null) : null;
  const log = el("pre", { class: "log", id: "log", text: st.notes.join("\n") || "Nothing logged yet." });
  const copy = button("Copy report", async () => {
    try {
      await navigator.clipboard.writeText(report());
      copy.textContent = "Report copied";
    } catch (e) {
      copy.textContent = "The browser refused; select the log to copy it";
    }
  });
  const pane = el("div", { class: "pane" },
    el("header", { class: "actions" },
      el("h1", { class: managed ? null : "mono", text: managed ? "This session" : "ISOLATION CONTRACT · VERIFIED AT " + (c ? when(c.checked) || "an unrecorded time" : "never") }), rerun),
    mode, own, body,
    el("section", { "aria-labelledby": "log-h", class: "lines" },
      el("h2", { id: "log-h", text: "Session log" }),
      el("p", { class: "second small", text: "What each operation's session wrote. Gitbox never writes tokens or passwords here." }),
      log, el("div", { class: "actions" }, copy)));
  setMain(pane);
}

// ---- F. Ending (spec F; D-069). ----
