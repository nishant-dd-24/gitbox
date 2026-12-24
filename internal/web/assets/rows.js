// What changed since the last checkpoint: a row for each page as Visual
// Studio knows it, which opens in place (DESIGN_SYSTEM.md, section 6.5).

import { S, el, byId, update, button, api } from "./core.js";
import { plural, managedMode } from "./words.js";
import { problem, sign } from "./parts.js";
import { act, drawAll, undoWord } from "./work.js";
import { drawSettle } from "./combine.js";

const most = 40;

export function drawChanges() {
  const box = byId("changes");
  const st = S.status;
  if (!box || !st) return;
  if (st.combining) {
    box.hidden = !!(S.review && !S.review.refused);
    if (S.settling !== st.combining.conflicts.join("\n") || !box.querySelector("[data-settle]")) drawSettle();
    return;
  }
  S.settling = undefined;
  // A question that lists its files itself stands alone.
  box.hidden = !st.files.length || !!S.dropping || !!(S.review && !S.review.refused);
  if (box.hidden) return update(box);
  const picking = S.choosing || S.undoing;
  const rows = S.allRows ? st.rows : st.rows.slice(0, most);
  const left = st.rows.length - rows.length;
  const now = st.rows.some((r) => r.id === S.row) ? S.row : st.rows[0].id;
  const off = !!S.doing || !!S.busy || S.ending || !!S.review;
  const quiet = (text, f) => {
    const b = button(text, f, "quiet");
    b.disabled = off;
    return b;
  };
  update(box,
    el("header", { "data-key": "head" }, el("h2", { id: "changes-h", text: "What changed" }),
      S.undoing ? null : el("div", { class: "actions" },
        st.rows.length < 2 ? null : quiet(S.choosing ? "Choose everything again" : "Leave something out", () => {
          S.choosing = !S.choosing;
          S.selected = new Set(st.files.map((f) => f.path));
          drawAll();
        }),
        quiet(undoWord(), () => act("discard")))),
    el("ul", { class: "pages", "data-key": "pages" }, rows.map((r) => row(r, now, picking))),
    left > 0 ? el("div", { class: "actions", "data-key": "more" }, button("Show " + left + " more", () => {
      S.allRows = true;
      S.row = st.rows[most].id;
      drawChanges();
      const b = byId("changes").querySelectorAll("button.row")[most];
      if (b) b.focus();
    })) : null);
}

function row(r, now, picking) {
  const open = S.open.has(r.id);
  let pick = null;
  if (picking) {
    pick = el("input", { type: "checkbox", "aria-label": (S.undoing ? "Undo " : "Include ") + r.name, onchange: (ev) => {
      for (const p of r.files) ev.currentTarget.checked ? S.selected.add(p) : S.selected.delete(p);
      drawAll();
    } });
    const n = r.files.filter((p) => S.selected.has(p)).length;
    pick.checked = n === r.files.length;
    pick.indeterminate = n > 0 && n < r.files.length;
  }
  return el("li", { "data-key": r.id }, el("div", { class: "row-line" }, picking ? el("label", { class: "pick" }, pick) : null,
    el("button", { type: "button", class: "row", "data-row": r.id, "aria-expanded": String(open), tabindex: r.id === now ? "0" : "-1", title: null,
      onclick: () => toggle(r), onfocus: () => { S.row = r.id; }, onkeydown: move },
      sign("row"), el("span", { class: "n", dir: "auto", text: r.name }), el("span", { class: "f", dir: "auto", text: r.short }),
      el("span", { class: "s", dir: "auto", text: (S.counts && S.counts[r.id]) || r.what }))),
  open ? el("div", { class: "place-list", "data-key": "body" }, body(r, S.open.get(r.id))) : null);
}

// The list is one stop for the keyboard: arrows move in it.
function move(ev) {
  const all = [...byId("changes").querySelectorAll("button.row")];
  const at = all.indexOf(ev.currentTarget);
  const to = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: all.length - 1 }[ev.key];
  if (to === undefined || !all[to]) return;
  ev.preventDefault();
  all[at].setAttribute("tabindex", "-1");
  all[to].setAttribute("tabindex", "0");
  all[to].focus();
}

function toggle(r) {
  S.row = r.id;
  if (S.open.has(r.id)) S.open.delete(r.id);
  else {
    S.open.set(r.id, null);
    read(r);
  }
  drawChanges();
}

async function read(r) {
  let d;
  try {
    d = await api("diff?" + r.files.map((p) => "path=" + encodeURIComponent(p)).join("&"));
  } catch (e) {
    d = { problem: e };
  }
  if (!S.open.has(r.id)) return;
  S.open.set(r.id, d);
  drawChanges();
}

// loadCounts reads how many places changed in each row, and what is open
// again: a file can change without another state.
export async function loadCounts() {
  const st = S.status;
  for (const id of [...S.open.keys()]) {
    const r = st.rows.find((x) => x.id === id);
    if (r) read(r);
    else S.open.delete(id);
  }
  if (!st.files.length || st.combining) return;
  try {
    S.counts = (await api("changes")).what;
  } catch {
    return; // the rows say less, and nothing wrong
  }
  if (S.view === "workbench" && S.status === st) drawChanges();
}

function body(r, d) {
  if (!d) return el("p", { class: "second small", text: "Reading what changed." });
  if (d.problem) return [problem(d.problem), el("div", { class: "actions" }, button("Try again", () => read(r)))];
  const more = d.more > 0 || d.truncated ? el("p", { class: "second small", text: (d.more > 0 ? "And " + plural(d.more, "more line") + "." : "That is not all of it.") + (managedMode() ? " The file itself has all of it." : " 'gitbox git diff' in the terminal shows all of it.") }) : null;
  if (d.places) {
    return [d.places.length ? d.places.map((p) => place(p, r.files.length > 1)) : el("p", { class: "second small", text: r.what === "New" ? "This file is new and empty." : "There is nothing to show here." }), more];
  }
  return [diff(d), S.status.files.filter((f) => r.files.includes(f.path) && f.edit).map((f) => editHint(f.edit)), more];
}

// place shows one changed place: what was there and what is there now.
function place(p, named) {
  const name = p.path.slice(p.path.lastIndexOf("/") + 1);
  const where = p.line && p.before ? (named ? name + ", line " : "Line ") + p.line : named ? name : "";
  const part = (cls, word, ls) => (ls ? [el("span", { class: cls, text: word }), el("code", { class: cls, dir: "auto", text: ls.join("\n") })] : null);
  return el("section", { class: "place" }, where ? el("h3", { dir: "auto", text: where }) : null,
    p.note ? el("p", { class: "second small", text: p.note })
      : el("div", { class: "ba" }, part("before", "Before", p.before), part("now", "Now", p.now)));
}

function diff(d) {
  const other = d.files.filter((x) => x.large || x.binary).map((x) => el("p", { class: "second small", text: x.path + (x.large ? " is too large to show." : " is not a text file.") }));
  if (!d.lines.length) return other.length ? other : el("p", { class: "second small", text: "There are no changed lines to show here." });
  return [other, el("div", { class: "diff", role: "region", "aria-label": "Changed lines", tabindex: "0" }, d.lines.map((l) => el("div", { class: "dl " + l.kind },
    el("span", { class: "n", text: l.old || "" }), el("span", { class: "n", text: l.new || "" }), el("span", { class: "t", text: l.text }))))];
}

// D-070: the page starts nothing on this computer; it shows the
// command that opens an editor, to copy into a terminal.
export function editHint(command) {
  return el("div", { class: "edit-cmd" }, el("p", { class: "second small", text: "To edit it, run this in a terminal. The editor runs in a sandbox of its own." }),
    el("code", { class: "mono", text: command }));
}
