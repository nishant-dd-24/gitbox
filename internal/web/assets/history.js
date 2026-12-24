// History: what happened, by day, with names; and the copies that Gitbox
// kept, beside it (docs/product-ux/INFORMATION_ARCHITECTURE.md, section 4).

import { S, el, byId, fill, update, button, api } from "./core.js";
import { plural, day, clock, when, beginner, plain, say, managedMode } from "./words.js";
import { problem, lines, setMain, focusHeading, waiting, empty } from "./parts.js";
import { setMessage } from "./review.js";

export async function loadRecovery() {
  try {
    S.recovery = await api("recovery");
  } catch (e) {
    S.recovery = null;
  }
  drawStrip();
}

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
    el("p", { class: "second", text: say([when(s.when), s.why].filter(Boolean).join(" · "), s.why) }),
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

const seconds = (t) => new Date(t).getTime() / 1000;

// eventsOf makes one list of the checkpoints and of what Gitbox did. That a
// checkpoint was saved is said by the checkpoint itself.
function eventsOf(h, done, branches, recovery) {
  const now = branches.find((b) => b.current && !b.remote);
  // The first ones wait for an upload, as far as they follow each other;
  // behind two that were combined the order says nothing.
  let ahead = now && h[0] && now.head && h[0].id.startsWith(now.head) ? now.ahead : 0;
  const left = [...done];
  const events = h.map((c, i) => {
    const e = { time: c.when, who: c.mine ? "You" : c.author, what: c.subject, checkpoint: true, id: c.short };
    if (ahead > 0) {
      e.note = "Not uploaded yet";
      if (i === 0 && c.parents === 1) e.undo = c.id;
      ahead = c.parents === 1 ? ahead - 1 : 0;
    }
    // Without a copy on GitHub all of it is here only.
    if (i === 0 && now && now.head && c.id.startsWith(now.head) && c.parents === 1 && !branches.some((b) => b.remote)) e.undo = c.id;
    const n = left.findIndex((x) => x.op === "save" && seconds(x.time) - c.when >= 0 && seconds(x.time) - c.when < 60);
    if (n >= 0) e.entry = left.splice(n, 1)[0];
    return e;
  });
  for (const x of left) {
    if (plain() && x.op === "save") continue; // taken back since
    const time = seconds(x.time);
    const copy = x.undo && recovery && time > 0 ? recovery.snapshots.find((s) => s.usable && time - seconds(s.when) >= 0 && time - seconds(s.when) < 120) : null;
    events.push({ time, who: managedMode() ? "This PC" : "You", what: x.summary.replace(/\.$/, ""), entry: x, copy: copy && copy.id });
  }
  return events.map((e, i) => ({ e, i })).sort((a, b) => b.e.time - a.e.time || a.i - b.i).map((x) => x.e);
}

const long = (e) => e.what.length > 160;

function row(e) {
  const x = !plain() && e.entry;
  const r = x && reach(x);
  const undo = e.undo ? button("Undo", (ev) => takeBack(ev.currentTarget, e.undo), "small") : null;
  if (undo) undo.disabled = !!S.busy || S.ending;
  return el("li", { class: "event" },
    el("time", { text: clock(e.time) }),
    el("span", { class: "who", dir: "auto", text: e.who }),
    el("span", { class: "what" + (e.checkpoint ? " own" : ""), dir: "auto" }, long(e) ? [e.what.slice(0, 120).trimEnd() + "\u2026 ", button("Show all", (ev) => ev.currentTarget.parentNode.replaceChildren(e.what), "link")] : e.what),
    el("span", { class: "do" }, e.note ? el("span", { class: "second small", text: e.note }) : null, undo,
      e.copy ? button("Look at the copy", () => showSnapshot(e.copy, "restore"), "small") : null),
    x || !plain() && e.id ? el("div", { class: "more" },
      el("p", {}, e.id ? el("span", { class: "mono", text: e.id }) : null, r ? el("span", { class: "tag " + r.cls, text: r.text }) : null,
        x && x.branch ? el("span", { class: "mono", text: x.branch }) : null, x && x.stopped ? el("span", { class: "warn", text: "Stopped part-way" }) : null),
      x && x.files.length ? el("p", { class: "mono", text: x.files.join("  ") + (x.moreFiles ? "  and " + x.moreFiles + " more" : "") }) : null,
      x && x.undo ? el("p", { text: (x.remote ? "Published, so undoing means a new checkpoint that reverses it: " : "To undo: ") + x.undo }) : null) : null);
}

// takeBack is Undo for the newest checkpoint. What it held is on Work then.
async function takeBack(b, id) {
  b.disabled = true;
  try {
    const r = await api("undo", { id });
    if (!S.message) setMessage(r.text);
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
  const [b, a, h] = await Promise.allSettled([api("branches"), api("activity?limit=200"), api("history?limit=" + limit), S.recovery ? null : loadRecovery()]);
  if (S.view !== "history" || n !== S.historySeq || !byId("events")) return;
  drawAside(b);
  const events = eventsOf(h.value ? h.value.commits : [], a.value ? a.value.entries : [], b.value ? b.value.branches : [], S.recovery);
  const list = () => {
    const some = events.filter((e) => S.filter !== "checkpoints" || e.checkpoint);
    const days = [];
    for (const e of some) {
      const d = day(e.time);
      if (!days.length || days[days.length - 1].d !== d) days.push({ d, es: [] });
      days[days.length - 1].es.push(e);
    }
    const p = S.historyProblem;
    const bad = a.value ? a.value.unreadable : 0;
    update(byId("events"), p ? problem(p) : null,
      [h, a].map((x) => (x.status === "rejected" ? el("div", { class: "failed" }, problem(x.reason), button("Try again", drawHistory)) : null)),
      days.length || h.status === "rejected" ? null : empty(say("Checkpoints will appear here.", "Your checkpoints will appear here. Save the first one on Work."), "Go to Work", () => { location.hash = "#work"; }),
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
    rec && rec.snapshots.length ? el("ul", { class: "copies" }, rec.snapshots.map((s) => el("li", {},
      el("button", { type: "button", class: "link", onclick: () => showSnapshot(s.id) }, s.when && when(s.when) ? day(s.when) + " at " + clock(s.when) : say(s.id, "At an unknown time")),
      el("p", { class: "v", text: s.why + (s.usable ? "" : ", cannot be used") }))))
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
