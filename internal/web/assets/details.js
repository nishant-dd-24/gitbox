// Details: what somebody needs once, and what helps whoever helps. Before the
// work, where a sandbox is needed, the preflight (spec A): it fails closed,
// and the level is presentation.

import { S, el, byId, fill, update, button, api } from "./core.js";
import { plural, when, beginner, managedMode } from "./words.js";
import { problem, setMain, focusHeading } from "./parts.js";
import { askEnd, removeOffer } from "./finish.js";
import { chooseLevel, refreshState, route, setTheme } from "./main.js";
import { signInButton, signOutButton } from "./connect.js";
import { copyReport } from "./help.js";

// ---- A. Preflight (spec A): fail closed, level as presentation. ----

export function drawPreflight() {
  byId("ledger").hidden = true;
  byId("strip").hidden = true;
  const st = S.state;
  const blocked = st.blocked.length > 0;
  const managed = !!(st.trusted && st.trusted.managed);
  let choice = st.level;
  const levels = el("div", { class: "lines" }, el("h2", { text: "How much should Gitbox show?" }),
    choices("levels", "How much should Gitbox show?", st.levels, st.level, (l) => { choice = l; }),
    el("p", { class: "second small", text: "This changes the words and how much is shown, " + (managed ? "nothing else." : "never what the sandbox allows.") + " The Experience menu at the top changes it later." }));
  const rows = st.contract
    ? el("ul", { class: "checklist" }, st.contract.rows.map((r) => el("li", {},
      el("span", { class: "mark " + (r.enforced ? "ok" : "warn"), text: r.enforced ? "PASS" : "NOT ENFORCED" }),
      el("span", { text: r.what }))))
    : null;
  const out = el("div", { class: "lines", role: "status" });
  const cont = button(blocked ? "Keep this level" : "Continue to the project", async () => {
    cont.disabled = true;
    try {
      await api("level", { level: choice });
      await refreshState();
      if (blocked) {
        cont.disabled = false;
        fill(out, el("p", { class: "ok", text: "Gitbox will use the " + choice + " level." }));
      } else {
        location.hash = "#work";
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
      el("h1", { class: "mono", text: managed ? st.repo : st.version + " · PREFLIGHT" }),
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

export function report() {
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

// ---- The choices: how much is shown, and how it looks. ----

function choices(id, name, all, now, choose) {
  return el("fieldset", { id }, el("legend", { class: "visually-hidden", text: name }), all.map((c) => el("label", { class: "choice", "data-key": c.id },
    el("input", { type: "radio", name: id, value: c.id, checked: c.id === now, onchange: () => choose(c.id) }),
    el("span", { class: "strong", text: c.name }),
    c.summary ? el("span", { class: "second", text: c.summary[0].toUpperCase() + c.summary.slice(1) + "." }) : null)));
}

const themes = [{ id: "", name: "Same as " }, { id: "light", name: "Light" }, { id: "dark", name: "Dark" }];

async function chooseTheme(theme) {
  const was = S.state.theme;
  setTheme(theme);
  S.themeNote = null;
  try {
    S.themeNote = (await api("theme", { theme })).note || null;
  } catch (e) {
    setTheme(was);
    S.themeNote = e.what;
  }
  if (S.view === "details") drawDetails();
}

// ---- The page. ----

const part = (id, title, ...kids) => el("section", { class: "part", "data-key": id, "aria-labelledby": id + "-h" }, el("h2", { id: id + "-h", text: title }), el("div", { class: "body" }, kids));

const fact = (name, value, mono) => el("div", {}, el("dt", { text: name }), el("dd", { class: mono ? "mono" : null, dir: "auto", text: value }));

function github() {
  const b = S.state.backup;
  if (!b) return null;
  return part("github", "GitHub",
    el("p", { text: b.account ? "You are signed in as " + b.account + "." : "Nobody is signed in to GitHub here." }),
    el("p", { class: "second", text: b.explain }),
    el("div", { class: "actions" }, b.signOut ? signOutButton() : b.signIn ? signInButton() : null));
}

// isolation is what the sandboxes of this computer enforce, and what became
// of those that ran. Managed Mode has none.
function isolation() {
  const st = S.state;
  const c = st.contract;
  const checked = (d) => [el("pre", { class: "log", text: d.lines.join("\n") }), d.problem ? el("p", { class: "danger", text: d.problem }) : null, el("p", { class: "second small", text: "Checked " + when(d.at) + "." })];
  const diag = el("div", { role: "status", class: "lines wide", "data-key": "diag" }, S.diagnosis ? checked(S.diagnosis) : el("p", { class: "second", text: "Not checked again in this session." }));
  const rerun = st.canDiagnose ? button("Re-run security check", async (ev) => {
    const b = ev.currentTarget;
    b.disabled = true;
    fill(byId("diag"), el("p", { class: "second", text: "Checking this computer." }));
    try {
      S.diagnosis = await api("diagnose", {});
      fill(byId("diag"), checked(S.diagnosis));
    } catch (e) {
      fill(byId("diag"), problem(e));
    }
    b.disabled = false;
  }) : null;
  diag.setAttribute("id", "diag");
  const full = [
    part("prot", "Protections", el("p", { class: "second", text: c ? "Checked " + (when(c.checked) || "at an unrecorded time") + "." : "Never checked." }),
      c ? contractRows(c) : el("p", { class: "second", text: "No sandbox has been set up; the preflight check says why." })),
    part("lim", "Limits and network",
      c && c.limits.length ? el("ul", {}, c.limits.map((l) => el("li", { text: l }))) : el("p", { class: "second", text: "None listed." }),
      el("p", { class: "second", text: "Each operation's sandbox lasts only as long as the operation, so there are no live meters here; these are what every sandbox gets." })),
    part("td", "Sandboxes taken apart", teardownList(st.teardowns)),
    part("diagnosis", "This computer, checked again", diag, el("div", { class: "actions" }, rerun))];
  if (!beginner()) return full;
  const on = c ? c.rows.filter((r) => r.enforced).length : 0;
  const done = st.teardowns.filter((t) => t.destroyed).length;
  return part("iso", "Isolation",
    st.trusted ? null : el("p", { text: c ? "Each operation runs in its own sandbox (" + st.sandbox + "), which is taken apart when the operation ends." : "No sandbox can start on this computer yet." }),
    c ? el("p", { text: on + " of " + plural(c.rows.length, "protection") + " are enforced on this computer." }) : null,
    el("p", { class: st.broken ? "danger" : "", text: plural(done, "sandbox") + " taken apart so far in this session" + (st.broken ? "; " + st.broken + " not fully, which the details below show." : ".") }),
    el("p", { text: "Network access from a sandbox goes only to the hosts its profile allows." }),
    el("details", {}, el("summary", { text: "Inspect technical details" }), full));
}

export function drawDetails() {
  const st = S.state;
  const t = st.trusted;
  const managed = managedMode();
  const system = managed ? "Windows" : "the system";
  const view = [el("h1", { text: "Details" }),
    part("project", "This project",
      el("dl", { class: "about" }, fact("Name", st.repo.split("/").pop()), t ? fact("Folder", t.path, true) : null, st.repo.includes("/") ? fact("On GitHub", "github.com/" + st.repo, true) : null,
        st.aside.length ? fact("Set aside", st.aside.join("\n"), true) : null),
      st.aside.length ? el("p", { class: "second fine", text: "What another program had made in the folder. A note beside it says how to bring it back." }) : null,
      st.removable ? removeOffer() : null),
    github(),
    part("how", "How much to show", choices("levels", "How much to show", st.levels, st.level, chooseLevel),
      el("p", { class: "second", text: "This changes the words and how much is shown, nothing else." })),
    part("look", "How it looks", choices("themes", "How it looks", themes.map((x) => (x.id ? x : { id: "", name: x.name + system })), st.theme || "", chooseTheme),
      S.themeNote ? el("p", { class: "warn", role: "status", text: S.themeNote }) : null),
    t ? part("mode", managed ? "How Gitbox works here" : t.name, t.facts.map((f) => el("p", { text: f })),
      managed ? null : el("p", { text: st.contract ? "Uploads and fetches run in a sandbox (" + st.sandbox + ") that holds only a copy made for them." : "This repository has no GitHub repository, so nothing is uploaded or fetched." })) : null,
    managed ? null : isolation(),
    part("support", "For support", el("p", { text: "Gitbox " + st.version.replace(/^gitbox /, "") + ". A report has what happened in this session, and never a password." }),
      el("details", {}, el("summary", { text: "What happened in this session" }), el("pre", { class: "log", id: "log", text: st.notes.join("\n") || "Nothing yet." })),
      el("div", { class: "actions" }, copyReport()))];
  const there = S.view === "details" && byId("details-page");
  if (there) return update(there, view);
  setMain(el("div", { class: "page", id: "details-page" }, view));
}
