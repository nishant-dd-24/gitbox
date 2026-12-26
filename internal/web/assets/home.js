// Home: before a project is open (DESIGN_SYSTEM.md, p6). The projects on this
// PC, and the way to one that is not here yet. Nothing opens by itself.

import { S, el, byId, button, api, update } from "./core.js";
import { plural } from "./words.js";
import { sign, headline, problem, working, waiting, setMain, focusHeading } from "./parts.js";
import { middle, drawLedger } from "./main.js";
import { drawEnding } from "./finish.js";
import { chooseFolder, placeViews } from "./place.js";

const home = () => S.state.home;

// how many of the account's projects stand on the page at once; from ten on
// there is a field to find one.
export const many = 10, most = 40;

export function drawHome() {
  if (S.ending) return;
  if (!byId("home")) setMain(el("div", { class: "page", id: "home" }));
  S.view = "home";
  drawLedger();
  const h = home();
  document.title = h.doing ? h.doing.said.replace(/\.$/, "") : "Gitbox";
  const before = byId("headline") && byId("headline").textContent;
  update(byId("home"), h.doing ? busy(h.doing) : h.placing ? placeViews(h) : h.rows.length || h.unread ? list(h) : first(h));
  if (h.placing && !h.doing) document.title = byId("headline").textContent;
  // What replaced the view is told once, and the keyboard is not lost.
  if (before && byId("headline").textContent !== before && (!document.activeElement || document.activeElement === document.body)) focusHeading(byId("home"));
}

// homeBar is what the bar at the top has here: no places, and the way out.
export function homeBar() {
  const h = home();
  byId("repo").textContent = "Gitbox";
  byId("who").textContent = h.account ? middle(h.account, 24) : "";
  const end = byId("end");
  end.textContent = h.account ? "Sign out" : "Close Gitbox";
  end.disabled = !!h.doing;
  end.onclick = h.account ? signOut : close;
}

export async function ask(path, body) {
  S.homeProblem = S.stepProblem = null;
  try {
    return await api(path, body);
  } catch (e) {
    if (!e.gone) S.homeProblem = e;
    drawHome();
    return null;
  }
}

const signOut = () => ask("backup/signout", {});

async function close() {
  S.endAsked = true;
  if (await ask("end", { confirm: true })) drawEnding(null, true);
  else S.endAsked = false;
}

const connect = () => {
  S.putOff = false;
  return ask("backup/signin", {});
};

// ---- What is under way. ----

const busyWords = { pick: "The window may be behind this one.", put: "Leave Gitbox open, and leave the old folder as it is meanwhile." };

function busy(d) {
  const mb = (d.bytes / 1e6).toFixed(1);
  return [el("div", { class: "lead", "data-key": "lead" }, headline(d.said.replace(/\.$/, "")),
    el("p", { role: "status", text: d.what === "get" ? (d.bytes ? "" : "Asking GitHub for the project.") : busyWords[d.what] || "This takes a moment." }),
    d.bytes ? el("p", { class: "amount", text: mb + " MB so far" }) : null),
  d.stop ? el("div", { class: "actions", "data-key": "stop" }, button("Stop", () => ask("home/stop", {}))) : null];
}

// ---- With projects on this PC. ----

function list(h) {
  return [said(h),
    el("div", { class: "lead", "data-key": "lead" }, headline("Projects on this PC")),
    h.unread ? problem({ what: "Gitbox cannot read the list of projects.", safe: "The projects themselves are as they were.", details: h.unread }) : null,
    el("ul", { class: "projects", "data-key": "here", "aria-label": "Projects on this PC" }, h.rows.map(row)),
    trouble(h),
    h.account ? others(h, "Your other projects on GitHub")
      : el("div", { class: "actions", "data-key": "more" },
        h.canSign ? button(h.signing ? working("Get another project from GitHub", "Asking GitHub\u2026") : "Get another project from GitHub", connect) : null,
        addressToggle()),
    address(), notYet(h)];
}

function row(r) {
  const go = r.act ? button(r.act, () => ask(r.state === "open" ? "home/show" : "home/open", { id: r.id }).then((x) => { if (x && x.shown) shown(x.shown); }), r.main ? "primary" : "") : null;
  if (go) go.setAttribute("aria-label", r.act + ", " + r.name);
  return el("li", { "data-key": r.id },
    el("div", {}, el("h2", { dir: "auto", text: r.name }),
      r.where ? el("p", { class: "path second", text: r.where }) : null,
      r.state === "reading" ? el("p", { class: "second", text: "Looking at it." }) : el("p", { class: "second", text: r.words })),
    go);
}

// shown: another window has the project, and this one is not needed.
function shown(name) {
  S.ending = S.endingShown = true;
  if (S.events) S.events.close();
  byId("ledger").hidden = byId("help-box").hidden = true;
  document.title = "Gitbox";
  const gate = el("div", { class: "gate" }, el("h1", { text: name + " is open in its own window" }), el("p", { class: "second", text: "You can close this one." }));
  setMain(gate);
  focusHeading(gate);
}

const said = (h) => (h.told ? el("div", { class: "told", "data-key": "told", role: "status" }, el("p", { class: "said" }, sign("ok"), el("span", { text: h.told }))) : null);

export const trouble = (h) => {
  const p = S.homeProblem || S.stepProblem || h.problem;
  return p ? el("div", { "data-key": "problem" }, problem(p)) : null;
};

// ---- The first time. ----

function first(h) {
  if (h.account && h.canPlace) return [said(h),
    el("div", { class: "lead", "data-key": "lead" }, headline("Where is your project?"), el("p", { text: "If it is in a folder here and not on GitHub yet, choose On this PC." })),
    trouble(h),
    el("div", { class: "actions next", "data-key": "acts" }, onThisPC("primary")),
    others(h, "On GitHub"), address(),
    el("div", { class: "actions", "data-key": "new" }, startNew()), newName()];
  if (h.account) return [said(h), el("div", { class: "lead", "data-key": "lead" }, headline("Choose your project"), el("p", { text: "Gitbox puts it on this PC, in a folder for Visual Studio." })), trouble(h), others(h, ""), address()];
  const step = (n, title, ...more) => el("li", {}, el("span", { class: "no", "aria-hidden": "true", text: n }), el("div", {}, el("p", { class: "t", text: title }), more));
  const go = button(h.signing ? working("Sign in to GitHub", "Asking GitHub\u2026") : "Sign in to GitHub", connect, "primary");
  return [said(h),
    el("div", { class: "lead", "data-key": "lead" }, headline("Get your project in three steps")),
    trouble(h),
    el("ol", { class: "steps", "data-key": "steps" },
      h.canSign ? step("1", "Sign in to GitHub", el("p", { class: "second", text: "With your phone. You type no password on this PC." }), el("div", { class: "actions" }, go))
        : step("1", "Paste the address of your project", field(true)),
      h.canSign ? step("2", "Choose your project", el("p", { class: "second" }, "From the list of your projects there. ", addressToggle("Or paste its address")), address())
        : step("2", "Wait until it is here", el("p", { class: "second", text: "Gitbox downloads it into a folder for Visual Studio." })),
      step("3", "Open it in Visual Studio")),
    notYet(h)];
}

// ---- The account's projects on GitHub. ----

function others(h, title) {
  const find = (S.find || "").trim().toLowerCase();
  const fit = h.repos.filter((r) => r.name.toLowerCase().includes(find));
  const get = ({ name: r, empty }) => {
    const [owner, name] = r.split("/");
    const b = button("Get", () => ask("home/get", { address: r }), h.canPlace ? (empty ? "quiet" : "") : h.repos.length === 1 && !h.rows.length ? "primary" : "");
    b.setAttribute("aria-label", "Get " + name + ", of " + owner);
    const put = empty && h.canPlace ? button("Put my project in it", () => chooseFolder({ into: r })) : null;
    if (put) put.setAttribute("aria-label", "Put my project in it, " + name + " of " + owner);
    return el("li", { "data-key": "r-" + r }, el("div", {}, el("h3", { dir: "auto", text: name }), el("p", { class: "second", text: "of " + owner + (empty ? ". It looks empty." : "") })),
      put ? el("div", { class: "actions" }, put, b) : b);
  };
  return el("section", { class: "others", "data-key": "others" },
    title ? el("h2", { text: title }) : el("h2", { class: "visually-hidden", text: "Your projects on GitHub" }),
    h.listing ? waiting(3, "Asking GitHub for your projects.")
      : h.reposWhy ? problem({ what: "GitHub did not say which projects are yours.", safe: "The projects on this PC are as they were.", next: "Paste the address of your project instead, or sign out and in again.", details: h.reposWhy })
      : !h.repos.length ? none(h) : [
        h.repos.length >= many ? findField() : null,
        el("ul", { class: "projects", "aria-label": "Projects on GitHub" }, fit.slice(0, most).map(get)),
        fit.length > most ? el("p", { class: "second", text: "And " + plural(fit.length - most, "more project") + ". Type a part of the name to find one." }) : null,
        !fit.length ? el("p", { class: "second", text: "None of your projects has that in its name." }) : null],
    el("div", { class: "actions" }, addressToggle(), button("Look again", () => ask("home/refresh", {}), "quiet")));
}

export const findField = () => el("label", { class: "field", "data-key": "find" }, "Find a project", el("input", { type: "text", id: "find", autocomplete: "off", spellcheck: "false", oninput: (ev) => { S.find = ev.currentTarget.value; drawHome(); } }));

function none(h) {
  if (h.rows.length) return el("p", { class: "second", text: "Every project that Gitbox may open for you is on this PC already. If one is missing, its owner has to allow Gitbox for it once." });
  return el("p", { class: "second", text: "GitHub shows Gitbox no project of yours yet. " + (h.canPlace ? "If your project is on this PC, choose On this PC." : "The owner of the project has to allow Gitbox for it once.") });
}

// ---- By address. ----

const addressToggle = (label) => (S.byAddress ? null : button(label || "Paste an address", () => {
  S.byAddress = true;
  drawHome();
  byId("address").focus();
}, "quiet"));

const address = () => (S.byAddress ? field(false) : null);

function field(main) {
  const go = async (ev) => {
    ev.preventDefault();
    S.putOff = false;
    await ask("home/get", { address: byId("address").value });
    if (S.homeProblem && byId("address")) byId("address").focus();
  };
  return el("form", { class: "address", "data-key": "address", onsubmit: go },
    el("label", { for: "address", text: "Address of the project on GitHub" }),
    el("div", { class: "actions" },
      el("input", { type: "text", id: "address", autocomplete: "off", spellcheck: "false", "aria-describedby": "address-hint", placeholder: "github.com/octo/StudentWeb" }),
      el("button", { type: "submit", class: main ? "primary" : null }, "Get the project")),
    el("p", { class: "second fine", id: "address-hint", text: "Open the project on github.com and copy the address from the top of the browser." }));
}

// ---- A project that is not on GitHub yet (S-06, S-09). ----

const onThisPC = (cls) => button("On this PC", () => chooseFolder(), cls);

// notYet leads there from a page that is about something else.
const notYet = (h) => (!h.canPlace ? null : el("section", { class: "others", "data-key": "not-yet" },
  el("h2", { text: "Not on GitHub yet?" }),
  el("p", { class: "second", text: "Your project may be in a folder on this PC. Gitbox puts it on GitHub." }),
  el("div", { class: "actions" }, onThisPC(), h.account ? startNew() : null), h.account ? newName() : null));

const startNew = () => (S.naming ? null : button("Start a new one", () => {
  S.naming = true;
  drawHome();
  byId("new-name").focus();
}, "quiet"));

function newName() {
  if (!S.naming) return null;
  const go = async (ev) => {
    ev.preventDefault();
    await ask("home/name", { name: byId("new-name").value });
    if (S.homeProblem && byId("new-name")) byId("new-name").focus();
  };
  return el("form", { class: "address", "data-key": "naming", onsubmit: go },
    el("label", { for: "new-name", text: "Name of the new project" }),
    el("div", { class: "actions" },
      el("input", { type: "text", id: "new-name", autocomplete: "off", spellcheck: "false", maxlength: 100, "aria-describedby": "new-name-hint", placeholder: "StudentWeb" }),
      el("button", { type: "submit" }, "Make the project")),
    el("p", { class: "second fine", id: "new-name-hint", text: "Use letters from A to Z and digits. A space becomes a dash." }));
}

// gotHome is news from Gitbox.
export function gotHome(d) {
  const was = home();
  S.state.home = d;
  if (d.doing && !(was && was.doing)) S.byAddress = S.naming = S.find = "";
  if (!d.placing && !d.doing) S.keep = S.visited = null;
  if (S.view === "home" || (d.doing && S.view === "connect")) drawHome();
}

export const newFolder = ["Why is there a new folder?", "Gitbox keeps the steps of your work in the new one. Your old folder stays as it was, so nothing in it can be lost."];

export const homeAnswers = () => [
  ["What is Gitbox?", "It keeps the steps of your work, brings your project to this PC, and puts your work on GitHub. You work in Visual Studio as always."],
  ["What is GitHub?", "The place on the internet where your project is. Your team and your teacher see there what you upload."],
  ["Why does it need my phone?", "You sign in on your phone, so no password is typed on this PC, which others use too."],
  ["Which project is mine?", "The one with your team\u2019s name. If several are here, the line below each says who used it last."],
  newFolder,
];
