// The way of a folder on this PC to GitHub (DESIGN.md, A3): what is in it,
// the empty project for it there, and Gitbox let in. The page sends words
// only; the folder and GitHub's addresses stay in Gitbox.

import { S, el, byId, button, api } from "./core.js";
import { plural, size } from "./words.js";
import { headline, problem, names, ownPC } from "./parts.js";
import { ask, drawHome, findField, many, most, trouble } from "./home.js";

// chooseFolder has the student choose a folder, or takes the one that fits better.
export function chooseFolder(what) {
  S.keep = null;
  S.all.clear();
  S.visited = null;
  return ask("home/folder", what || {});
}

const cancel = () => button("Cancel", () => ask("home/leave", {}), "quiet");
const another = (main) => button("Choose another folder", () => chooseFolder(), main ? "primary" : "");
const again = (main) => button("Look again", () => ask("home/refresh", {}), main ? "primary" : "quiet");
const lead = (title, ...more) => el("div", { class: "lead", "data-key": "lead" }, headline(title), more);
const acts = (...b) => el("div", { class: "actions next", "data-key": "acts" }, b);
const path = (text) => el("p", { class: "path", dir: "ltr", text });

export function placeViews(h) {
  const p = h.placing;
  return { look, make, allow, wait, which }[p.stage](p, h);
}

// ---- The folder. ----

// One question at a time, and each is answered once for a folder.
function look(p, h) {
  const f = p.folder;
  if (f.unsaved.length || f.held.length) return held(f, h);
  if (S.keep !== f.folder) {
    if (f.above) return above(f, h);
    if (!f.project) return noProject(f, h);
  }
  return ready(p, h);
}

const keep = (label, f) => button(label, () => {
  S.keep = f.folder;
  drawHome();
});

function held(f, h) {
  return [lead("Save everything and close Visual Studio first", el("p", { text: "Otherwise a part of your work would be missing on GitHub." }), path(f.folder)),
    trouble(h),
    acts(button("Look again", () => chooseFolder({ again: true }), "primary"), another(), cancel()),
    el("ul", { class: "stays", "data-key": "held" },
      kind("Not saved yet", "", f.unsaved, "unsaved", "h2"),
      kind("Open in another program", "", f.held, "held", "h2"))];
}

const above = (f, h) => [lead("The solution is one folder up", el("p", { text: "Visual Studio opens a project by its solution. The folder that you chose has none." })),
  trouble(h),
  el("ul", { class: "stays", "data-key": "two" }, kind("The folder with the solution", "", [f.above], "above", "h2"), kind("The folder that you chose", "", [f.folder], "chosen", "h2")),
  acts(button("Use that folder", () => chooseFolder({ up: true }), "primary"), keep("Keep this one", f), cancel())];

const noProject = (f, h) => [lead("There is no Visual Studio project in this folder", el("p", { text: "It has " + plural(f.files, "file") + "." }), path(f.folder)),
  trouble(h),
  acts(another(true), keep("Use it all the same", f), cancel())];

function ready(p, h) {
  const f = p.folder;
  const [owner, name] = p.into ? p.into.split("/") : ["", p.name];
  const n = f.solutions.length;
  return [lead(name + " is ready to go to GitHub",
    el("p", { text: (f.files === 1 ? "1 file goes" : plural(f.files, "file") + " go") + " to GitHub. " + (n > 1 ? "There are " + n + " solutions in the folder." : n ? "" : "There is no solution in the folder.") }),
    p.into ? el("p", {}, "It goes into ", el("span", { class: "name", dir: "auto", text: owner + "/" + name }), ", which looks empty.") : null,
    path(f.folder)),
  trouble(h),
  acts(button("Put it on GitHub", () => ask("home/make", {}), "primary"), another(), cancel()),
  el("section", { class: "lines", "data-key": "copy" }, el("h2", { text: "What Gitbox does" }),
    el("p", { text: "Gitbox copies the project into a new folder on this PC, " + size(f.bytes) + "." }),
    el("p", { text: "You work there from then on. The old folder stays as it is." }),
    f.history ? el("p", { text: "Its files come along. Its history does not, and stays in the old folder." }) : null),
  stays(f)];
}

// stays is what GitHub does not get, each kind once, with its reason.
function stays(f) {
  const kinds = [
    kind("Passwords and keys", "Whoever sees the project could use them.", f.secrets, "secrets"),
    kind(f.databases.length === 1 ? "The database" : "Databases", "It stays on this PC. You can put a copy of it on GitHub later.", f.databases, "databases"),
    kind("Files over 100 MB", "GitHub takes none that large.", f.large, "large"),
    kind("Links to other folders", "Gitbox does not copy what is behind them.", f.links, "links"),
    kind("What Visual Studio makes by itself", "It makes these again when you build.", f.machine, "machine"),
  ].filter(Boolean);
  return kinds.length ? el("section", { class: "lines", "data-key": "stays" }, el("h2", { text: "What stays off GitHub" }), el("ul", { class: "stays" }, kinds)) : null;
}

const kind = (title, why, list, key, tag) => (!list.length ? null : el("li", { "data-key": key },
  el(tag || "h3", { text: title }), why ? el("p", { class: "second", text: why }) : null, names(list, key)));

// ---- The empty project on GitHub. ----

const step = (n, title, ...more) => el("li", {}, el("span", { class: "no", "aria-hidden": "true", text: n }), el("div", {}, el("p", { class: "t", text: title }), more));

// github is a page of GitHub's: the picture for the phone, the steps beside
// it, and the way on this PC below.
function github(what, link, says, steps, next) {
  let pic = null;
  if (link.path) {
    pic = byId("qr").content.firstElementChild.cloneNode(true);
    pic.setAttribute("viewBox", "0 0 " + link.size + " " + link.size);
    pic.setAttribute("aria-label", "QR picture of " + says);
    pic.querySelector("path").setAttribute("d", link.path);
  }
  const address = el("span", { class: "uri", text: link.address.replace(/^https:\/\//, "") });
  const open = pic ? step("1", "Scan the picture with your phone\u2019s camera", el("p", { class: "second" }, "Or open ", address, " on the phone."))
    : step("1", "Open this address on your phone", el("p", { class: "second" }, address));
  const v = S.visited && S.visited.what === what ? S.visited : null;
  return [el("div", { class: "connect", "data-key": what },
    el("ol", { class: "steps" }, open, steps),
    pic ? el("div", { class: "qr" }, pic) : null),
  next,
  ownPC(() => visit(what), v && (v.problem ? problem(v.problem) : "GitHub is open in your browser."))];
}

async function visit(what) {
  try {
    await api("home/visit", { what });
    S.visited = { what };
  } catch (e) {
    S.visited = { what, problem: e };
  }
  drawHome();
}

const make = (p, h) => [lead("Make a place for it on GitHub", el("p", { text: "It is an empty project" + (p.folder ? ", and your files go into it." : ". Gitbox brings it to this PC afterwards.") })),
  trouble(h),
  github("new", p.new, "GitHub\u2019s page for a new project",
    [step("2", "Check the name and Private", el("p", { class: "second" }, "The name is ", el("span", { class: "name", text: p.name }), ". Private means that only you see the project."),
      el("p", { class: "second", text: "Both are filled in. Leave everything else as it is." })),
    step("3", "Press Create repository", el("p", { class: "second", text: "Then go on here." }))],
    acts(button("I pressed Create repository", () => ask("home/made", {}), "primary"), cancel()))];

const allow = (p, h) => [lead("Let Gitbox use it", el("p", { text: "GitHub shows Gitbox only the projects that you allow." })),
  trouble(h), stuck(p),
  ...(p.allow.address ? github("allow", p.allow, "GitHub\u2019s page for Gitbox",
    [step("2", "Choose All repositories", el("p", { class: "second", text: "Then you do this only once." }),
      el("p", { class: "second", text: "Only select repositories works too. You do it again for each new project then." })),
    step("3", "Press Install or Save", el("p", { class: "second", text: "This page goes on by itself." }))],
    acts(again(true), cancel()))
    : [el("p", { "data-key": "by-hand", text: "Open github.com, and allow Gitbox for this project in the settings of your account." }), acts(again(true), cancel())])];

const wait = (p, h) => [lead("Waiting for " + p.name + " to appear on GitHub",
  p.waiting ? el("p", { role: "status", text: "Gitbox looks every few seconds, and goes on by itself." }) : null,
  el("p", { text: "Did you press the green button on GitHub? The project is there only after that." })),
trouble(h), stuck(p), acts(again(true), cancel())];

// stuck is why the looking has not led on.
function stuck(p) {
  if (p.why) return el("div", { "data-key": "why" }, problem({ what: "GitHub did not say which projects are yours.", safe: "Your folder is as it was.", next: p.waiting ? "Gitbox asks again by itself." : "Look again.", details: p.why }));
  return p.waiting ? null : el("p", { "data-key": "why", role: "status", text: "Gitbox stopped looking after a while. Look again once you are done on GitHub." });
}

function which(p, h) {
  const find = (S.find || "").trim().toLowerCase();
  const fit = p.fresh.filter((r) => r.name.toLowerCase().includes(find));
  const one = p.fresh.length === 1;
  return [lead(one ? "Is this your new project?" : "Which one is it?", el("p", { text: one
    ? "GitHub shows one new project, but it is not the one Gitbox proposed. " + (p.folder ? "Your files go into it if you choose it." : "Gitbox gets it if you choose it.")
    : "GitHub shows more than one new project. " + (p.folder ? "Your files go into the one you choose." : "Gitbox gets the one you choose.") })),
    trouble(h), stuck(p),
    p.fresh.length >= many ? findField() : null,
    el("ul", { class: "picks", "data-key": "picks" }, fit.slice(0, most).map((r) => {
      const [owner, name] = r.name.split("/");
      return el("li", { "data-key": r.name }, el("button", { type: "button", dir: "auto", onclick: () => ask("home/pick", { repo: r.name }) }, name),
        el("span", { class: "second small", dir: "auto", text: "of " + owner + ". " + (r.empty ? "It looks empty." : "It has files.") }));
    })),
    fit.length > most ? el("p", { class: "second", "data-key": "more", text: "And " + plural(fit.length - most, "more project") + ". Type a part of the name to find one." }) : null,
    fit.length ? null : el("p", { class: "second", "data-key": "none", text: "None of them has that in its name." }),
    el("div", { class: "actions", "data-key": "acts" }, again(), cancel())];
}
