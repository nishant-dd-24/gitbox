// Home: before a project is open (DESIGN_SYSTEM.md, p6). The projects on this
// PC, and the way to one that is not here yet. Nothing opens by itself.

import { S, el, byId, button, api, update } from "./core.js";
import { plural } from "./words.js";
import { sign, headline, problem, working, waiting, setMain, focusHeading } from "./parts.js";
import { middle, drawLedger } from "./main.js";
import { drawEnding } from "./finish.js";

const home = () => S.state.home;

// how many of the account's projects stand on the page at once; from ten on
// there is a field to find one.
const many = 10, most = 40;

export function drawHome() {
  if (S.ending) return;
  if (!byId("home")) setMain(el("div", { class: "page", id: "home" }));
  S.view = "home";
  drawLedger();
  const h = home();
  document.title = h.doing ? h.doing.said.replace(/\.$/, "") : "Gitbox";
  const before = byId("headline") && byId("headline").textContent;
  update(byId("home"), h.doing ? busy(h.doing) : h.rows.length || h.unread ? list(h) : first(h));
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

async function ask(path, body) {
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

function busy(d) {
  const mb = (d.bytes / 1e6).toFixed(1);
  return [el("div", { class: "lead", "data-key": "lead" }, headline(d.said.replace(/\.$/, "")),
    el("p", { role: "status", text: d.what === "get" ? (d.bytes ? "" : "Asking GitHub for the project.") : "This takes a moment." }),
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
    address(), begin()];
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

const trouble = (h) => {
  const p = S.homeProblem || S.stepProblem || h.problem;
  return p ? el("div", { "data-key": "problem" }, problem(p), p.ask ? message(p.ask) : null) : null;
};

// ---- The first time. ----

function first(h) {
  if (h.account) return [said(h), el("div", { class: "lead", "data-key": "lead" }, headline("Choose your project"), el("p", { text: "Gitbox puts it on this PC, in a folder for Visual Studio." })), trouble(h), others(h, ""), address(), begin()];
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
    begin()];
}

// ---- The account's projects on GitHub. ----

function others(h, title) {
  const find = (S.find || "").trim().toLowerCase();
  const fit = h.repos.filter((r) => r.toLowerCase().includes(find));
  const get = (r) => {
    const [owner, name] = r.split("/");
    const b = button("Get", () => ask("home/get", { address: r }), h.repos.length === 1 && !h.rows.length ? "primary" : "");
    b.setAttribute("aria-label", "Get " + name + ", of " + owner);
    return el("li", { "data-key": "r-" + r }, el("div", {}, el("h3", { dir: "auto", text: name }), el("p", { class: "second", text: "of " + owner })), b);
  };
  return el("section", { class: "others", "data-key": "others" },
    title ? el("h2", { text: title }) : el("h2", { class: "visually-hidden", text: "Your projects on GitHub" }),
    h.listing ? waiting(3, "Asking GitHub for your projects.")
      : h.reposWhy ? problem({ what: "GitHub did not say which projects are yours.", safe: "The projects on this PC are as they were.", next: "Paste the address of your project instead, or sign out and in again.", details: h.reposWhy })
      : !h.repos.length ? none(h) : [
        h.repos.length >= many ? el("label", { class: "field" }, "Find a project", el("input", { type: "text", id: "find", autocomplete: "off", spellcheck: "false", oninput: (ev) => { S.find = ev.currentTarget.value; drawHome(); } })) : null,
        el("ul", { class: "projects", "aria-label": "Projects on GitHub" }, fit.slice(0, most).map(get)),
        fit.length > most ? el("p", { class: "second", text: "And " + plural(fit.length - most, "more project") + ". Type a part of the name to find one." }) : null,
        !fit.length ? el("p", { class: "second", text: "None of your projects has that in its name." }) : null],
    el("div", { class: "actions" }, addressToggle(), button("Look again", () => ask("home/refresh", {}), "quiet")));
}

function none(h) {
  if (h.rows.length) return el("p", { class: "second", text: "Every project that Gitbox may open for you is on this PC already. If one is missing, its owner has to allow Gitbox for it once." });
  return el("p", { class: "second", text: "GitHub shows Gitbox no project of yours yet. The owner of the project has to allow Gitbox for it once." });
}

// message is a text for somebody else, ready to be sent.
function message(text) {
  const copy = button("Copy the message", async () => {
    try {
      await navigator.clipboard.writeText(text);
      copy.textContent = "Copied";
    } catch (e) {
      copy.textContent = "Select the text to copy it";
    }
    setTimeout(() => { copy.textContent = "Copy the message"; }, 2000);
  }, "small");
  return el("div", { class: "message" }, el("p", { class: "words", text }), el("div", { class: "actions" }, copy));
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

// ---- A project that is only in a folder so far (S-09). ----

function begin() {
  const open = !!S.beginning;
  const b = button("How to begin", () => { S.beginning = !S.beginning; drawHome(); }, "quiet");
  b.setAttribute("aria-expanded", String(open));
  b.setAttribute("aria-controls", "begin");
  return el("section", { class: "begin", "data-key": "begin" },
    el("p", { class: "second" }, "You started in Visual Studio and have no project on GitHub yet? ", b),
    el("ol", { id: "begin", hidden: !open }, [
      "Create an empty project on github.com, with the button New. Leave everything there as it is.",
      "Get it here with Gitbox, by its address. It arrives as an empty folder.",
      "Close Visual Studio, and copy everything from your old folder into the new one.",
      "Open the project in Gitbox and save the first checkpoint. Then upload it.",
    ].map((t, i) => el("li", {}, el("span", { class: "no", "aria-hidden": "true", text: String(i + 1) }), el("p", { text: t })))));
}

// gotHome is news from Gitbox.
export function gotHome(d) {
  const was = home();
  S.state.home = d;
  if (d.doing && !(was && was.doing)) S.byAddress = S.find = "";
  if (S.view === "home" || (d.doing && S.view === "connect")) drawHome();
}

export const homeAnswers = () => [
  ["What is Gitbox?", "It keeps the steps of your work, brings your project to this PC, and puts your work on GitHub. You work in Visual Studio as always."],
  ["What is GitHub?", "The place on the internet where your project is. Your team and your teacher see there what you upload."],
  ["Why does it need my phone?", "You sign in on your phone, so no password is typed on this PC, which others use too."],
  ["Which project is mine?", "The one with your team\u2019s name. If several are here, the line below each says who used it last."],
];
