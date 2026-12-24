// History: what happened, by day, with names; and the copies that Gitbox
// kept, beside it (docs/product-ux/INFORMATION_ARCHITECTURE.md, section 4).

import { S, el, byId, fill, update, button, api } from "./core.js";
import { plural, day, clock, when, beginner, plain, say, managedMode } from "./words.js";
import { problem, lines, setMain, focusHeading, waiting, empty, sign } from "./parts.js";
import { setMessage } from "./review.js";
import { bringBack, bringWord } from "./bring.js";

export async function loadRecovery() {
  try {
    S.recovery = await api("recovery");
  } catch (e) {
    S.recovery = null;
  }
  drawStrip();
}

const capital = (s) => s.slice(0, 1).toUpperCase() + s.slice(1);
const cutOff = (s) => s.usable && s.why === "kept from an interrupted session";

// The strip says that there is work from a session that was cut off. A
// student sees it on Work, until they looked at the copy or closed it.
function drawStrip() {
  const box = byId("strip");
  const r = S.recovery;
  const s = r && (r.snapshots.find(cutOff) || r.snapshots.find((x) => x.usable));
  const quiet = !r || r.outstanding === 0 || plain() && (S.stripSeen || S.view !== "work");
  box.hidden = quiet || S.ending || ["preflight", "end", "connect"].includes(S.view);
  if (box.hidden) return;
  let text = "Nothing has been lost. ";
  if (r.snapshots.length) {
    text += "Gitbox kept " + (plain() ? (r.snapshots.length === 1 ? "1 copy" : r.snapshots.length + " copies") : plural(r.snapshots.length, "recovery snapshot")) + " of your files on this computer";
    text += s && when(s.when) ? "; " + (cutOff(s) ? "the one from an interrupted session" : "the newest usable one") + " is from " + when(s.when) + "." : ".";
  }
  const seen = (then) => () => {
    S.stripSeen = true;
    then();
  };
  update(box, el("div", { class: "in" },
    el("p", {}, text, r.interrupted.map((l) => el("span", { class: "second", text: " " + l }))),
    el("div", { class: "actions" }, !s ? null : plain() ? button("Look at the copy", seen(() => showSnapshot(s.id, "restore")), "small") : [
      button("Review changes", () => showSnapshot(s.id), "small"),
      button("Restore work", () => showSnapshot(s.id, "restore"), "small"),
      beginner() ? null : button("Discard snapshot", () => showSnapshot(s.id, "discard"), "small")],
    plain() ? button("Close", seen(drawStrip), "quiet small") : null)));
}

async function showSnapshot(id, intent) {
  if (S.view !== "history") {
    S.toShow = { id, intent };
    location.hash = "#history";
    return;
  }
  const s = S.recovery && S.recovery.snapshots.find((x) => x.id === id);
  const pane = byId("events");
  if (!s || !pane) return;
  const out = el("div", { role: "status" });
  const sec = el("section", { class: "review", "data-key": "copy", "aria-labelledby": "snap-h" },
    el("h2", { id: "snap-h", text: say("Recovery snapshot " + s.id, "Copy from " + when(s.when)) }),
    el("p", { class: "second", text: say([when(s.when), s.why].filter(Boolean).join(" · "), capital(s.why)) }),
    el("p", { text: s.summary }),
    s.usable ? null : problem({ what: say("This snapshot cannot be used.", "This copy cannot be used."), details: s.problem }));
  const details = el("div", {}, waiting(3, "Still reading what it holds."));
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
    el("div", { class: "actions" }, restore, button("Back to the list", drawHistory)), out);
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

// ---- The events. ----

function reach(e) {
  if (e.remote) return { text: "REMOTE · PUBLISHED", cls: "warn" };
  if (e.reversible === "yes") return { text: "LOCAL · REVERSIBLE", cls: "ok" };
  if (e.reversible === "partly") return { text: "LOCAL · PARTLY REVERSIBLE", cls: "warn" };
  return { text: "LOCAL · NOT REVERSIBLE", cls: "danger" };
}

const long = (e) => e.what.length > 160;
const keyOf = (e) => e.id || e.time + e.what;

function row(e) {
  const li = el("li", { class: "event" });
  const draw = () => update(li, parts(e, draw));
  draw();
  return li;
}

function parts(e, draw) {
  const x = !plain() && e.entry;
  const r = x && reach(x);
  const can = !!(e.id || e.rows.length || e.copy);
  const open = can && S.opened.has(keyOf(e));
  const text = long(e) && !open ? e.what.slice(0, 120).trimEnd() + "\u2026" : e.what;
  const act = (word, f) => {
    const b = button(word, f, "small");
    b.disabled = !!S.busy || S.ending;
    return b;
  };
  return [
    el("time", { text: clock(e.time) }),
    el("span", { class: "who", dir: "auto", text: e.who }),
    can ? el("button", { type: "button", class: "what" + (e.checkpoint ? " own" : ""), "aria-expanded": String(open), title: null, onclick: () => {
      if (!S.opened.delete(keyOf(e))) S.opened.add(keyOf(e));
      draw();
      if (e.id && !e.read && S.opened.has(keyOf(e))) read(e, draw);
    } }, sign("row"), el("span", { dir: "auto", text }))
      : el("span", { class: "what", dir: "auto", text }),
    el("span", { class: "do" }, e.shared === "no" ? el("span", { class: "second small", text: "Not uploaded yet" }) : null,
      e.undo ? act("Undo", (ev) => takeBack(ev.currentTarget, { id: e.undo })) : null,
      e.bring ? act(bringWord(e.rows.reduce((n, p) => n + p.files.length, e.more || 0)), () => bringBack(e.bring)) : null),
    open ? el("div", { class: "opened", "data-key": "opened" }, opened(e, draw)) : null,
    x || !plain() && e.short ? el("div", { class: "more", "data-key": "more" },
      el("p", {}, e.short ? el("span", { class: "mono", text: e.short }) : null, r ? el("span", { class: "tag " + r.cls, text: r.text }) : null,
        x && x.branch ? el("span", { class: "mono", text: x.branch }) : null, x && x.stopped ? el("span", { class: "warn", text: "Stopped part-way" }) : null),
      x && x.files.length ? el("p", { class: "mono", text: x.files.join("  ") + (x.moreFiles ? "  and " + x.moreFiles + " more" : "") }) : null,
      x && x.undo ? el("p", { text: (x.remote ? "Published, so undoing means a new checkpoint that reverses it: " : "To undo: ") + x.undo }) : null) : null];
}

async function read(e, draw) {
  try {
    e.read = await api("event?id=" + encodeURIComponent(e.id));
  } catch (err) {
    e.read = { problem: err, rows: [] };
  }
  draw();
  if (e.read.problem) e.read = null; // opened again, it is asked again
}

// opened is which pages a line changed, and what else can be done about it.
function opened(e, draw) {
  const d = e.id ? e.read : { rows: e.rows };
  if (!d) return waiting(2, "Still reading what it changed.");
  if (d.problem) return [problem(d.problem), el("div", { class: "actions" }, button("Try again", () => read(e, draw)))];
  const some = d.rows.slice(0, 30);
  const rest = d.rows.length - some.length + (e.more || 0);
  const fresh = e.new ? button("Undo with a new checkpoint", (ev) => takeBack(ev.currentTarget, { id: e.id, new: true }), "small") : null;
  if (fresh) fresh.disabled = !!S.busy || S.ending;
  const copy = e.copy ? button("Look at the copy", () => showSnapshot(e.copy, "restore"), "small") : null;
  return [
    d.first ? el("p", { class: "second", text: "This is the first checkpoint. It has every file of the project." }) : null,
    some.length ? el("ul", { class: "touched" }, some.map((p) => el("li", {}, el("span", { dir: "auto", text: p.name }), p.short ? el("span", { class: "second small", dir: "auto", text: p.short }) : null))) : null,
    rest > 0 ? el("p", { class: "second small", text: "And " + rest + " more." }) : null,
    e.id && !d.first && !some.length ? el("p", { class: "second", text: "It changed no file." }) : null,
    e.shared === "yes" ? el("p", { class: "second small", text: "On GitHub." }) : null,
    !e.id && copy ? el("p", { class: "second small", text: "Gitbox kept a copy of your files from just before." }) : null,
    fresh || copy ? el("div", { class: "actions" }, fresh, copy) : null];
}

// takeBack undoes a line. What that leaves is on Work then.
async function takeBack(b, what) {
  b.disabled = true;
  try {
    const r = await api("undo", what);
    if (r.text !== undefined && !S.message) setMessage(r.text);
    S.told = { said: r.said, lines: r.lines };
    location.hash = "#work";
  } catch (e) {
    S.historyProblem = e;
    drawHistory();
  }
}

export async function drawHistory(limit) {
  if (typeof limit !== "number") limit = 50;
  if (!byId("events") || S.view !== "history") {
    setMain(el("div", { class: "work" },
      el("div", { class: "task head" }, el("h1", { text: "History" }), el("div", { class: "filters", id: "filters", role: "group", "aria-label": "Show" })),
      el("section", { class: "changes events", id: "events", "aria-label": "What happened" }, waiting(6, "Still reading the history.", drawHistory)),
      el("aside", { class: "where", id: "copies", "aria-label": plain() ? "Copies on this PC" : beginner() ? "Work areas and recovery snapshots" : "Branches and recovery snapshots" })));
  }
  const n = S.historySeq = (S.historySeq || 0) + 1;
  const [b, h] = await Promise.allSettled([plain() ? null : api("branches"), api("history?limit=" + limit), S.recovery ? null : loadRecovery()]);
  if (S.view !== "history" || n !== S.historySeq || !byId("events")) return;
  drawAside(b);
  const events = h.value ? h.value.events : [];
  const failed = h.value ? h.value.failed : [h.reason];
  const list = () => {
    const some = events.filter((e) => S.filter !== "checkpoints" || e.checkpoint);
    const days = [];
    for (const e of some) {
      const d = day(e.time);
      if (!days.length || days[days.length - 1].d !== d) days.push({ d, es: [] });
      days[days.length - 1].es.push(e);
    }
    const p = S.historyProblem;
    const bad = h.value ? h.value.unreadable : 0;
    update(byId("events"), p ? problem(p) : null,
      failed.map((x) => el("div", { class: "failed" }, problem(x), button("Try again", drawHistory))),
      days.length || failed.length ? null : empty(say("Checkpoints will appear here.", "Your checkpoints will appear here. Save the first one on Work."), "Go to Work", () => { location.hash = "#work"; }),
      days.map((x) => el("section", { class: "day" }, el("h2", { text: x.d }), el("ol", {}, x.es.map(row)))),
      h.value && h.value.more ? el("div", { class: "actions", "data-key": "older" }, limit < 500 ? button("Show older ones", (ev) => { ev.currentTarget.disabled = true; drawHistory(500); }) : el("p", { class: "second", text: "Only the newest " + limit + " are shown." })) : null,
      bad ? el("p", { class: "second small", text: plural(bad, "line") + " of the activity log could not be read and " + (bad === 1 ? "is" : "are") + " left out." }) : null);
    S.historyProblem = null;
  };
  update(byId("filters"), events.length ? [["all", "Everything"], ["checkpoints", "Only checkpoints"]].map(([id, name]) => el("button", { type: "button", class: "quiet", "aria-pressed": String(S.filter === id), onclick: () => {
    S.filter = id;
    for (const x of byId("filters").children) x.setAttribute("aria-pressed", String(x.textContent === name));
    list();
  } }, name)) : null);
  list();
  const t = S.toShow;
  S.toShow = null;
  if (t) showSnapshot(t.id, t.intent);
}

// drawAside shows the copies, and to whom can use them the work areas.
function drawAside(b) {
  const rec = S.recovery;
  const copies = el("section", { "aria-labelledby": "snaps-h" }, el("h2", { id: "snaps-h", text: say("Recovery snapshots", "Copies on this PC") }),
    rec && rec.snapshots.length ? el("ul", { class: "copies" }, rec.snapshots.slice(0, S.allCopies ? undefined : 8).map((s) => el("li", {},
      el("button", { type: "button", class: "link", onclick: () => showSnapshot(s.id) }, s.when && when(s.when) ? day(s.when) + " at " + clock(s.when) : say(s.id, "At an unknown time")),
      el("p", { class: "v", text: capital(s.why) + (s.usable ? "" : ", cannot be used") }))),
      rec.snapshots.length > 8 && !S.allCopies ? el("li", {}, button("Show all " + rec.snapshots.length, () => {
        S.allCopies = true;
        drawAside(b);
      }, "quiet small")) : null)
      : el("p", { class: "v", text: say("None kept.", "None yet. Gitbox makes one before it changes your files.") }));
  let areas = null;
  if (!plain()) {
    const list = (remote) => b.value.branches.filter((x) => x.remote === remote).map((x) => el("li", {},
      el("span", { class: "b" + (x.current ? " current" : ""), title: x.name, text: x.name + (x.current ? " (current)" : "") }),
      el("span", { class: "mono second" + (x.gone ? " warn" : ""), text: x.gone ? "gone from GitHub" : "↑" + x.ahead + " ↓" + x.behind })));
    const word = beginner() ? "work areas" : "branches";
    areas = el("section", { "aria-labelledby": "areas-h" }, el("h2", { id: "areas-h", text: beginner() ? "Work areas" : "Branches" }),
      b.status === "rejected" ? problem(b.reason) : [el("ul", { class: "branches" }, list(false)),
        b.value.branches.some((x) => x.remote) ? [el("p", { class: "v", text: "On GitHub, as last checked:" }), el("ul", { class: "branches" }, list(true))] : null,
        managedMode() ? null : el("p", { class: "v", text: "Starting, switching and deleting " + word + " is in the terminal interface ('gitbox ui') for now." })]);
  }
  update(byId("copies"), areas, copies);
}
