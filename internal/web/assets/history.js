// Activity (spec D), and the copies that Gitbox kept.

import { S, el, byId, fill, update, button, api } from "./core.js";
import { plural, when, beginner, plain, say, managedMode } from "./words.js";
import { problem, lines, setMain, focusHeading } from "./parts.js";
import { syncPaneTabs, backToChanges } from "./work.js";

export async function loadRecovery() {
  try {
    S.recovery = await api("recovery");
  } catch (e) {
    S.recovery = null;
  }
  drawStrip();
}

function newestSnapshot() {
  const r = S.recovery;
  if (!r) return null;
  return r.snapshots.find((s) => s.usable && s.why === "kept from an interrupted session") || r.snapshots.find((s) => s.usable) || null;
}

function drawStrip() {
  const box = byId("strip");
  const r = S.recovery;
  if (!r || S.ending || S.view === "preflight" || S.view === "end" || r.outstanding === 0) {
    box.hidden = true;
    return;
  }
  const s = newestSnapshot();
  let text = "Nothing has been lost. ";
  if (r.snapshots.length) {
    text += "Gitbox kept " + plural(r.snapshots.length, say("recovery snapshot", "copy")).replace("copys", "copies") + " of your files on this computer";
    const which = s && s.why === "kept from an interrupted session" ? "the one from an interrupted session" : "the newest usable one";
    text += s && when(s.when) ? "; " + which + " is from " + when(s.when) + "." : ".";
  }
  update(box,
    el("p", {}, text, r.interrupted.map((l) => el("span", { class: "second", text: " " + l }))),
    s && plain() ? el("div", { class: "actions" }, button("Look at the copy", () => showSnapshot(s.id, "restore"))) : s ? el("div", { class: "actions" },
      button("Review changes", () => showSnapshot(s.id)),
      button("Restore work", () => showSnapshot(s.id, "restore")),
      beginner() ? null : button("Discard snapshot", () => showSnapshot(s.id, "discard"))) : null);
  box.hidden = false;
}

async function showSnapshot(id, intent) {
  if (S.view !== "workbench" && S.view !== "activity") {
    location.hash = "#workbench";
    return;
  }
  const s = S.recovery && S.recovery.snapshots.find((x) => x.id === id);
  const pane = byId("pane");
  if (!s || !pane) return;
  S.paneMode = "snapshot";
  S.pane = "diff";
  syncPaneTabs();
  const out = el("div", { role: "status" });
  const sec = el("section", { class: "review", "aria-labelledby": "snap-h" },
    el("h2", { id: "snap-h", text: say("Recovery snapshot " + s.id, "Copy from " + when(s.when)) }),
    el("p", { class: "second", text: say(when(s.when) + " · " + s.why, s.why) }),
    el("p", { text: s.summary }),
    s.usable ? null : problem({ what: say("This snapshot cannot be used.", "This copy cannot be used."), details: s.problem }));
  const details = el("div", {}, el("p", { class: "second", text: "Reading what it holds." }));
  sec.append(details);
  const restore = s.usable ? button("Restore into a new folder", async () => {
    restore.disabled = true;
    try {
      const r = await api("recovery/restore", { id: s.id });
      fill(out, lines(r.lines));
    } catch (e) {
      fill(out, problem(e));
    }
    restore.disabled = false;
  }, intent === "restore" ? "primary" : "") : null;
  sec.append(el("p", { class: "second small", text: say("Restoring writes the snapshot's files into a new folder; nothing in the workspace is overwritten.", "Restoring puts these files into a new folder. Nothing in your project is written over.") }),
    el("div", { class: "actions" }, restore, button("Back to changes", backToChanges)), out);
  if (!beginner()) {
    const typed = el("input", { type: "text", id: "snap-typed", autocomplete: "off", spellcheck: "false", class: "mono" });
    const del = button("Delete this snapshot for good", async () => {
      del.disabled = true;
      try {
        const r = await api("recovery/discard", { id: s.id, typed: typed.value });
        fill(out, lines(r.lines));
        await loadRecovery();
      } catch (e) {
        fill(out, problem(e));
        del.disabled = false;
      }
    }, "danger");
    sec.append(el("div", { class: "review danger-review" },
      el("label", { for: "snap-typed", text: "To delete it, type its id, " + s.id + ":" }), typed,
      el("div", { class: "actions" }, del)));
    if (intent === "discard") setTimeout(() => typed.focus(), 0);
  }
  fill(pane, sec);
  if (intent !== "discard") focusHeading(pane);
  try {
    const d = await api("recovery/details?id=" + encodeURIComponent(s.id));
    fill(details, el("pre", { class: "log", text: d.lines.join("\n") }));
  } catch (e) {
    fill(details, problem(e));
  }
}

// ---- C. The workbench (spec C). ----

const isRecovery = (op) => op.startsWith("recover") || op === "kept" || op === "forget-kept";

function reach(e) {
  if (plain()) {
    if (e.remote) return { text: "On GitHub", cls: "word" };
    if (e.reversible === "no") return { text: "Cannot be undone", cls: "word danger" };
    return e.undo ? { text: "Can be undone", cls: "word ok" } : null; // else there is no way to it here
  }
  if (e.remote) return { text: "REMOTE · PUBLISHED", cls: "warn" };
  if (e.reversible === "yes") return { text: "LOCAL · REVERSIBLE", cls: "ok" };
  if (e.reversible === "partly") return { text: "LOCAL · PARTLY REVERSIBLE", cls: "warn" };
  return { text: "LOCAL · NOT REVERSIBLE", cls: "danger" };
}

export async function drawActivity() {
  const rail = el("aside", { class: "rail", "aria-label": plain() ? "Copies on this PC" : beginner() ? "Work areas and recovery snapshots" : "Branches and recovery snapshots" });
  const pane = el("section", { class: "pane", id: "pane", "aria-labelledby": "act-h" });
  setMain(el("div", { class: "split", id: "split" }, el("h1", { class: "visually-hidden", text: "Activity" }), rail, pane));
  const [b, a, h] = await Promise.allSettled([api("branches"), api("activity?limit=200"), api("history?limit=50")]);
  if (S.view !== "activity") return;
  // The rail: work areas, then recovery snapshots.
  const areas = el("section", { class: "rail-section", "aria-labelledby": "areas-h" },
    el("h2", { id: "areas-h", class: "small", text: beginner() ? "Work areas" : "Branches" }));
  if (b.status === "rejected") areas.append(problem(b.reason));
  else {
    const local = b.value.branches.filter((x) => !x.remote);
    const remote = b.value.branches.filter((x) => x.remote);
    const row = (x) => el("li", {},
      el("span", { class: "b" + (x.current ? " current" : ""), title: x.name, text: x.name + (x.current ? " (current)" : "") }),
      el("span", { class: "mono second" + (x.gone ? " warn" : ""), text: x.gone ? "gone from GitHub" : "↑" + x.ahead + " ↓" + x.behind }));
    areas.append(el("ul", { class: "branches" }, local.map(row)));
    if (remote.length) areas.append(el("p", { class: "second small", text: "On GitHub, as last checked:" }), el("ul", { class: "branches" }, remote.map(row)));
    if (!managedMode()) areas.append(el("p", { class: "second small", text: "Starting, switching and deleting " + (beginner() ? "work areas" : "branches") + " is in the terminal interface ('gitbox ui') for now." }));
  }
  const snaps = el("section", { class: "rail-section", "aria-labelledby": "snaps-h" },
    el("h2", { id: "snaps-h", class: "small", text: say("Recovery snapshots", "Copies on this PC") }));
  const rec = S.recovery;
  if (!rec || !rec.snapshots.length) snaps.append(el("p", { class: "second small", text: "None kept." }));
  else {
    snaps.append(el("ul", { class: "snaps" }, rec.snapshots.map((s) => el("li", {},
      el("button", { type: "button", class: "link", onclick: () => showSnapshot(s.id) }, when(s.when) || s.id),
      el("span", { class: "second xs", text: s.why + (s.usable ? "" : " · cannot be used") })))));
  }
  // A student cannot do anything with work areas here yet (L-01).
  if (!plain()) rail.append(areas);
  rail.append(snaps);
  drawLedgerEntries(pane, a, h);
}

function drawLedgerEntries(pane, a, h) {
  const list = el("ul", { class: "rows" });
  const refill = () => {
    fill(list);
    if (a.status === "rejected") return list.append(el("li", {}, problem(a.reason)));
    const es = a.value.entries.filter((e) => S.filter === "all" || (S.filter === "remote" ? e.remote : S.filter === "local" ? !e.remote : isRecovery(e.op)));
    if (!es.length) list.append(el("li", { class: "second", text: "Nothing recorded here yet." }));
    for (const e of es) {
      const r = reach(e);
      list.append(el("li", {},
        el("div", { class: "row-head" },
          r ? el("span", { class: "tag " + r.cls, text: r.text }) : null,
          el("span", { class: "when", text: when(e.time) }),
          e.branch ? el("span", { class: "mono small", text: e.branch }) : null,
          e.stopped ? el("span", { class: "warn small", text: "Stopped part-way" }) : null),
        el("p", { text: e.summary }),
        e.files.length ? el("p", { class: "mono xs second", text: e.files.join("  ") + (e.moreFiles ? "  and " + e.moreFiles + " more" : "") }) : null,
        e.undo ? el("p", { class: "small second", text: (plain() ? "" : e.remote ? "Published, so undoing means a new checkpoint that reverses it: " : "To undo: ") + e.undo }) : null));
    }
  };
  const filters = el("div", { class: "filters", role: "group", "aria-label": "Show" },
    [["all", "All"], ["local", say("Local", "On this PC")], ["remote", say("Remote", "On GitHub")], ["recovery", say("Recovery", "Copies")]].map(([id, name]) => {
      const f = el("button", { type: "button", "aria-pressed": String(S.filter === id) }, name);
      f.addEventListener("click", () => {
        S.filter = id;
        for (const x of filters.children) x.setAttribute("aria-pressed", String(x === f));
        refill();
      });
      return f;
    }));
  refill();
  const hist = el("section", { "aria-labelledby": "hist-h", class: "lines" },
    el("h2", { id: "hist-h", text: plain() ? "Checkpoints" : beginner() ? "Checkpoints on this work area" : "Commits on this branch" }));
  if (h.status === "rejected") hist.append(problem(h.reason));
  else {
    hist.append(el("ul", { class: "rows" }, h.value.commits.map((c) => el("li", {},
      el("div", { class: "row-head" }, c.short ? el("span", { class: "mono small", text: c.short }) : null, el("span", { class: "when", text: when(c.when) }), el("span", { class: "second small", text: c.author })),
      el("p", { text: c.subject })))));
    if (h.value.more && !managedMode()) hist.append(el("p", { class: "second small", text: "Older ones: 'gitbox git log' in the terminal." }));
  }
  fill(pane, el("h2", { id: "act-h", text: "Activity" }), filters,
    a.status === "fulfilled" && a.value.unreadable ? el("p", { class: "warn small", text: a.value.unreadable === 1 ? "1 line of the activity log could not be read and is left out." : a.value.unreadable + " lines of the activity log could not be read and are left out." }) : null,
    list, hist);
}

// ---- E. The inspector (spec E). ----
