"use strict";
// Gitbox's page (PLAN 16.3; D-067, D-069). The API composes every
// sentence; this file only draws it. Text is always set as text, never
// as markup, and nothing here reaches another origin.
(function () {
  const S = {
    csrf: "", state: null, view: "", status: null, recovery: null,
    selected: new Set(), known: null, shown: "", message: "",
    busy: "", lastNote: "", signIn: null, tick: 0,
    pane: "files", paneMode: "diff", review: null, filter: "all",
    diffSeq: 0, ending: false, events: null, diagnosis: null,
  };

  // el builds an element. Strings among the children become text nodes.
  function el(tag, props, ...kids) {
    const e = document.createElement(tag);
    for (const [k, v] of Object.entries(props || {})) {
      if (v === null || v === undefined || v === false) continue;
      if (k === "class") e.className = v;
      else if (k === "text") e.textContent = v;
      else if (k.startsWith("on")) listen(e, k.slice(2), v);
      else e.setAttribute(k, v === true ? "" : String(v));
    }
    for (const c of kids.flat(Infinity)) {
      if (c === null || c === undefined || c === false) continue;
      e.append(c instanceof Node ? c : document.createTextNode(String(c)));
    }
    return e;
  }
  // listen keeps the handler on the element, so that update can give it a
  // newer one. A handler that changes its own button takes it from the
  // event: the one that was drawn last may not be the one on the page.
  function listen(e, type, f) {
    if (!e.handlers) e.handlers = {};
    if (!e.handlers[type]) e.addEventListener(type, (ev) => e.handlers[type].call(e, ev));
    e.handlers[type] = f;
  }
  const byId = (id) => document.getElementById(id);
  // fill replaces a node's children; empty parts are left out (the DOM
  // itself would show null as text).
  const fill = (node, ...kids) => node.replaceChildren(...kids.flat(Infinity).filter((k) => k !== null && k !== undefined && k !== false));
  // update makes a node's children what is given, like fill, but keeps every
  // element that is there already and changes only what is different: the
  // keyboard, the cursor and what is being typed stay (UX-02). Elements are
  // known by data-key or id, others by their place.
  function update(node, ...kids) {
    const next = document.createElement(node.tagName);
    fill(next, ...kids);
    morphKids(node, next);
  }
  const keyOf = (n) => (n.nodeType === 1 ? n.getAttribute("data-key") || n.getAttribute("id") || "" : "");
  const alike = (a, b) => a.nodeType === b.nodeType && (a.nodeType === 3 || (a.tagName === b.tagName && keyOf(a) === keyOf(b)));
  function morphKids(old, next) {
    const want = [...next.childNodes];
    const keys = new Set(want.map(keyOf).filter(Boolean));
    for (const n of [...old.childNodes]) if (keyOf(n) && !keys.has(keyOf(n))) n.remove();
    const known = new Map([...old.childNodes].filter(keyOf).map((n) => [keyOf(n), n]));
    want.forEach((w, i) => {
      let at = old.childNodes[i];
      if (!at || !alike(at, w)) {
        const there = known.get(keyOf(w));
        at = there && alike(there, w) ? there : null;
        old.insertBefore(at || w, old.childNodes[i] || null);
        if (!at) return;
      }
      if (at.nodeType === 3) {
        if (at.data !== w.data) at.data = w.data;
      } else morph(at, w);
    });
    while (old.childNodes.length > want.length) old.childNodes[old.childNodes.length - 1].remove();
  }
  function morph(old, next) {
    for (const k of old.getAttributeNames()) if (!next.hasAttribute(k)) old.removeAttribute(k);
    for (const k of next.getAttributeNames()) if (old.getAttribute(k) !== next.getAttribute(k)) old.setAttribute(k, next.getAttribute(k));
    for (const [type, f] of Object.entries(next.handlers || {})) listen(old, type, f);
    if (next.tagName === "INPUT") {
      old.checked = next.checked;
      old.indeterminate = next.indeterminate;
    } else if (next.tagName === "TEXTAREA") {
      if (old.value !== next.value) old.value = next.value;
      return; // its children are only what it held at first
    }
    morphKids(old, next);
  }
  const button = (text, onclick, cls) => el("button", { type: "button", class: cls, onclick }, text);

  // api calls /api/<path>; a body makes it a POST with the CSRF header.
  // A refusal, {"problem": {what, safe, next, details}}, is thrown as
  // what is in it.
  async function api(path, body) {
    const opt = { credentials: "same-origin", headers: {} };
    if (body !== undefined) {
      opt.method = "POST";
      opt.headers["Content-Type"] = "application/json";
      opt.headers["X-Gitbox-CSRF"] = S.csrf;
      opt.body = JSON.stringify(body);
    }
    let res;
    try {
      res = await fetch("/api/" + path, opt);
    } catch (e) {
      lostContact(0);
      throw { what: "Gitbox did not answer.", next: "If it has stopped, this page says so in a moment.", gone: true };
    }
    if (res.status === 401) {
      location.assign("/login");
      throw { what: "This page took a break.", next: "Open it again." };
    }
    let data = null;
    try {
      data = await res.json();
    } catch (e) {
      data = null;
    }
    if (!res.ok) {
      const p = data && data.problem && data.problem.what ? data.problem : { what: "Gitbox refused that (" + res.status + ")." };
      p.status = res.status;
      throw p;
    }
    return data;
  }

  // Words and numbers.
  const plural = (n, w) => (n === 1 ? "1 " + w : n + " " + w + (/(s|x|sh|ch)$/.test(w) ? "es" : "s"));
  function when(t) {
    const d = typeof t === "number" ? new Date(t * 1000) : new Date(t);
    return isNaN(d) || d.getFullYear() < 2000 ? "" : d.toLocaleString();
  }
  function mmss(s) {
    const m = Math.floor(s / 60);
    const r = s % 60;
    return m + ":" + (r < 10 ? "0" : "") + r;
  }
  function middle(s, n) {
    if (s.length <= n) return s;
    const k = Math.floor((n - 1) / 2);
    return s.slice(0, k) + "…" + s.slice(s.length - (n - 1 - k));
  }
  const lab = (op) => (S.state.labels[op] || { label: op }).label;
  const beginner = () => S.state.level === "beginner";
  // A student who may never have used Git: the API writes its sentences
  // without Git's words then, and this page its own.
  const plain = () => !!(S.state && S.state.plain);
  const say = (git, student) => (plain() ? student : git);

  function problem(p) {
    return el("div", { class: "problem", role: "alert" },
      el("p", { class: "what", text: p.what || "Gitbox could not do that." }),
      p.safe ? el("p", { text: p.safe }) : null,
      p.next ? el("p", { text: p.next }) : null,
      !p.details ? null : plain() ? el("details", {}, el("summary", { text: "Details for somebody who helps you" }), el("pre", { class: "details", text: p.details }))
        : el("pre", { class: "details", text: p.details }));
  }

  // Lines the API wrote for a review or a result (D-069).
  function lines(ls) {
    return el("div", { class: "lines" }, (ls || []).map((l) => {
      switch (l.kind) {
        case "item":
          return el("p", { class: "item" }, el("span", { class: "state", text: l.state }), l.text);
        case "commit":
          return el("p", { class: "commit" }, l.id ? el("span", { class: "id", text: l.id }) : null, l.text);
        case "path":
          return el("p", { class: "path", text: l.text });
        case "strong": case "ok": case "warn": case "danger": case "second":
          return el("p", { class: l.kind, text: l.text });
        default:
          return el("p", { text: l.text });
      }
    }));
  }

  function setMain(...kids) {
    const m = el("main", { id: "main", class: "view", inert: !!S.closed }, kids);
    byId("main").replaceWith(m);
    return m;
  }

  // Focus moves to a new heading so a screen reader hears where it is.
  function focusHeading(node) {
    const h = node && node.querySelector("h1, h2");
    if (h) {
      h.setAttribute("tabindex", "-1");
      h.focus({ preventScroll: false });
    }
  }

  // ---- The ledger bar (spec C; disclosure matrix, top ledger). ----

  function isolation() {
    const st = S.state;
    const c = st.contract;
    if (st.trusted) {
      // Trusted and Managed Mode work on the user's own folder; the bar
      // says so on every view (addendum §6).
      if (st.trusted.managed) return "Managed Mode · your own folder";
      if (!c) return "Trusted Mode · your own folder · local only";
      switch (st.level) {
        case "beginner":
          return "Trusted Mode · your own folder";
        case "advanced":
          return "Trusted Mode · Git as you · uploads in " + c.backend;
        default:
          return "Trusted Mode · Git as you · uploads and fetches in " + c.backend + " · " + c.profile;
      }
    }
    if (!c) return "No sandbox yet";
    const on = c.rows.filter((r) => r.enforced).length;
    switch (st.level) {
      case "beginner":
        return "Isolated · " + c.backend;
      case "advanced":
        return c.backend + " · " + c.profile + " profile · " + on + "/" + c.rows.length + " protections";
      default:
        return c.backend + " · " + c.profile + " · " + on + "/" + c.rows.length + " enforced · one sandbox per operation";
    }
  }

  function drawLedger() {
    const st = S.state;
    byId("ledger").hidden = false;
    byId("repo").textContent = st.repo;
    for (const v of ["workbench", "activity", "inspector"]) {
      const a = byId("nav-" + v);
      if (S.view === v) a.setAttribute("aria-current", "page");
      else a.removeAttribute("aria-current");
    }
    byId("isolation").textContent = isolation();
    byId("isolation").classList.toggle("trusted", !!st.trusted);
    const sel = byId("level");
    if (!sel.options.length) {
      for (const l of st.levels) sel.append(el("option", { value: l.id, text: l.name }));
      sel.addEventListener("change", () => chooseLevel(sel.value));
    }
    sel.value = st.level;
    byId("level-label").hidden = managedMode(); // the Inspector has it
    byId("end").onclick = askEnd;
    drawBusy();
  }

  function drawBusy() {
    const b = byId("busy");
    fill(b);
    if (S.busy) {
      b.append(el("span", { text: "Running: " + S.busy + "." }));
      if (S.lastNote) b.append(" ", el("span", { class: "second", text: S.lastNote }));
    } else if (S.state && S.state.broken > 0) {
      b.append(el("span", { class: "danger", text: plural(S.state.broken, "sandbox") + " not fully taken apart. " }),
        el("a", { href: "#inspector", text: "See the Inspector" }));
    }
  }

  async function chooseLevel(level) {
    try {
      const r = await api("level", { level });
      await refreshState();
      if (r.note) S.levelNote = r.note;
      route();
    } catch (e) {
      fill(byId("busy"), el("span", { class: "danger", text: e.what }));
    }
  }

  // ---- Routing. ----

  async function refreshState() {
    S.state = await api("state");
    S.busy = S.state.busy || "";
    S.signIn = S.state.signIn || null;
  }

  function route() {
    if (S.ending) return;
    const st = S.state;
    if (st.blocked.length || !st.levelChosen) {
      S.view = "preflight";
      return drawPreflight();
    }
    const v = location.hash.slice(1);
    S.view = v === "activity" || v === "inspector" ? v : "workbench";
    drawLedger();
    drawSignIn();
    drawEarlier();
    loadRecovery();
    if (S.view === "workbench") drawWorkbench();
    else if (S.view === "activity") drawActivity();
    else drawInspector();
  }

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

  function drawPreflight() {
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

  function drawSignIn() {
    const box = byId("signin");
    clearInterval(S.tick);
    const c = S.signIn;
    if (!c || S.ending) {
      box.hidden = true;
      fill(box);
      return;
    }
    const backup = S.state && S.state.backup;
    const later = backup ? button("Not now", async () => {
      later.disabled = true;
      if (S.review) S.review.waiting = false;
      S.endWaits = false;
      try {
        await api("backup/later", {});
      } catch (e) {
        later.disabled = false; // the code runs out by itself
      }
    }) : null;
    const code = el("p", { class: "code", text: c.code });
    const left = el("p", { class: "when", role: "timer", "aria-live": "off" });
    const copy = button("Copy code", async () => {
      try {
        await navigator.clipboard.writeText(c.code);
        copy.textContent = "Code copied";
      } catch (e) {
        copy.textContent = "The browser refused; select the code to copy it";
      }
    });
    fill(box, el("section", { class: "gate", "aria-labelledby": "signin-h" },
      el("h2", { id: "signin-h", text: "Sign in to GitHub on your phone, not on this computer" }),
      el("p", { text: (backup ? "" : "The operation that is running needs GitHub. ") + "On your phone, open this address and type the code:" }),
      el("p", { class: "uri", text: c.uri }),
      code,
      el("div", { class: "actions" }, copy, later, left),
      backup ? el("p", { text: backup.explain }) : null,
      el("p", { class: "second small", text: "Gitbox goes on by itself once GitHub accepts the code. Your GitHub password is typed only on GitHub." })));
    const tick = () => {
      const s = Math.round((new Date(c.expires) - Date.now()) / 1000);
      if (s > 0) {
        left.textContent = "Expires in " + mmss(s);
        return;
      }
      left.textContent = "This code has expired. If the operation does not show a new one, start it again.";
      code.classList.add("expired");
      clearInterval(S.tick);
    };
    tick();
    S.tick = setInterval(tick, 1000);
    box.hidden = false;
    if (S.wantCode) focusHeading(box);
    S.wantCode = false;
  }

  // ---- The backup to GitHub (Managed Mode): where it stands is beside
  // the files, and earlier backups are above them. ----

  // signInButton starts a sign-in to GitHub. The keyboard goes to the code
  // once it is there.
  function signInButton(cls, text) {
    const b = button(text || "Sign in to GitHub", async (ev) => {
      if (S.view === "end") S.endWaits = true;
      if (S.signIn) return focusHeading(byId("signin")); // the code is there
      const pressed = ev.currentTarget;
      pressed.disabled = true;
      S.wantCode = true;
      try {
        await api("backup/signin", {});
      } catch (e) {
        S.wantCode = false;
        pressed.disabled = false;
      }
    }, cls);
    b.disabled = S.ending;
    return b;
  }

  function backupNote() {
    const b = S.state && S.state.backup;
    if (!b) return null;
    const out = button(S.signingOut ? "Signing out" : "Sign out of GitHub", async () => {
      S.signingOut = true;
      drawRail();
      let b = null;
      let failed = null;
      try {
        b = (await api("backup/signout", {})).backup;
      } catch (e) {
        failed = e;
      }
      S.signingOut = false;
      gotBackup(b || S.state.backup);
      const here = byId("backup-note");
      if (failed && here) here.append(problem(failed));
    });
    out.disabled = !!S.signingOut || S.ending;
    return el("div", { id: "backup-note", class: "editor-note", role: b.safe ? null : "status" },
      b.words.map((w) => el("p", { class: (b.safe ? "second" : "warn") + " small", text: w })),
      b.signIn ? el("div", { class: "actions" }, signInButton()) : null,
      b.signOut ? el("div", { class: "actions" }, out) : null);
  }

  // ---- Databases (Managed Mode): Git ignores them, and a copy is a file
  // like any other. ----

  async function loadDatabases() {
    if (!S.state || !S.state.databases || S.view !== "workbench") return;
    try {
      S.databases = (await api("databases")).databases;
    } catch {
      return; // the next look asks again
    }
    if (S.view === "workbench" && S.status) drawRail();
  }

  function databaseNote() {
    const all = S.databases || [];
    if (!all.length) return null;
    return el("div", { class: "editor-note" }, all.map((d) => {
      const working = S.databaseBusy === d.path;
      const b = button(working ? "Working" : d.do, async () => {
        S.databaseBusy = d.path;
        S.databaseProblem = null;
        drawRail();
        try {
          await api("database", { path: d.path, make: !d.here });
        } catch (e) {
          S.databaseProblem = { path: d.path, e };
        }
        S.databaseBusy = null;
        await loadDatabases();
        await loadStatus();
      });
      b.disabled = !!S.databaseBusy || !!S.busy || S.ending;
      const failed = S.databaseProblem;
      return [el("p", { class: "second small", text: d.words }),
        failed && failed.path === d.path ? problem(failed.e) : null,
        el("div", { class: "actions" }, b)];
    }).flat());
  }

  function gotBackup(b) {
    S.state.backup = b;
    drawEarlier();
    if (S.view === "workbench" && S.status) drawRail();
    connected();
  }

  function drawEarlier() {
    const box = byId("earlier");
    const b = S.state && S.state.backup;
    const e = b && b.earlier[0];
    const told = S.earlier || {};
    if (S.ending || S.view === "preflight" || S.view === "end" || (!e && !told.lines)) {
      box.hidden = true;
      return;
    }
    const act = (path) => async () => {
      S.earlier = { id: e.id, working: true };
      drawEarlier();
      try {
        const r = await api(path, { id: e.id });
        S.earlier = { lines: r.lines };
        if (r.backup) S.state.backup = r.backup;
      } catch (x) {
        S.earlier = { id: e.id, problem: x };
      }
      drawEarlier();
    };
    const set = (v) => () => {
      S.earlier = v;
      drawEarlier();
    };
    if (told.lines) {
      update(box, el("div", { class: "strip-text", role: "status" }, lines(told.lines)), el("div", { class: "actions" }, button("Close", set(null))));
      box.hidden = false;
      return;
    }
    const mine = told.id === e.id ? told : {};
    const others = b.earlier.length - 1;
    const bring = button(mine.working ? "Working" : "Bring it back", act("backup/bring"));
    const del = e.local ? button("Keep the saved version", act("backup/delete")) : button("Delete the backup", set({ id: e.id, sure: true }));
    const sure = button("Delete it for good", act("backup/delete"), "danger");
    for (const x of [bring, del, sure]) x.disabled = !!mine.working || !!S.busy;
    update(box,
      el("div", { class: "strip-text" },
        el("p", {}, e.words, others > 0 ? el("span", { class: "second", text: " " + plural(others, "older backup") + " after this one." }) : null),
        mine.sure ? el("p", { class: "danger", text: "This deletes the backup on GitHub. Nobody can bring it back after that." }) : null,
        mine.problem ? problem(mine.problem) : null,
        mine.problem && mine.problem.do !== "again" ? el("div", { class: "actions" }, nextStep(mine.problem, act("backup/bring"))) : null),
      mine.sure ? el("div", { class: "actions" }, sure, button("Keep it", set(null))) : el("div", { class: "actions" }, bring, del));
    box.hidden = false;
  }

  // ---- The recovery strip (spec C) and a snapshot's page. ----

  async function loadRecovery() {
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

  function syncPaneTabs() {
    const split = byId("split");
    if (!split) return;
    split.dataset.pane = S.pane;
    for (const b of split.querySelectorAll(".panes-tabs button")) b.setAttribute("aria-pressed", String(b.dataset.pane === S.pane));
  }

  function drawWorkbench() {
    S.paneMode = S.review ? "review" : "diff";
    const tabs = el("div", { class: "panes-tabs", role: "group", "aria-label": "Show" },
      el("button", { type: "button", "data-pane": "files", id: "tab-files", onclick: () => { S.pane = "files"; syncPaneTabs(); } }, "Files"),
      el("button", { type: "button", "data-pane": "diff", onclick: () => { S.pane = "diff"; syncPaneTabs(); } }, say("Diff", "Changes")));
    const rail = el("aside", { class: "rail", "aria-label": "Changed files" },
      el("div", { class: "rail-head", id: "rail-head" }, el("p", { class: "second", text: say("Reading the workspace.", "Reading the project.") })),
      el("div", { class: "composer", id: "composer" }),
      el("div", { class: "files", id: "files" }));
    const pane = el("section", { class: "pane", id: "pane", "aria-label": "Changes" });
    setMain(el("div", { class: "split", id: "split" }, el("h1", { class: "visually-hidden", text: "Workbench" }), tabs, rail, pane));
    syncPaneTabs();
    if (S.review && S.review.refused && !S.review.refused.stands) S.review = null;
    if (S.review) drawReview();
    else if (S.told) {
      const t = S.told;
      S.told = null;
      return showResult(t.title, t.lines);
    }
    loadStatus();
    loadEditor();
  }

  async function loadStatus() {
    let st;
    try {
      st = await api("status");
    } catch (e) {
      if (byId("rail-head")) fill(byId("rail-head"), problem(e), el("div", { class: "actions" }, button("Try again", loadStatus)));
      return;
    }
    S.status = st;
    const paths = new Set(st.files.map((f) => f.path));
    if (!S.known) S.selected = new Set(paths);
    else {
      for (const p of [...S.selected]) if (!paths.has(p)) S.selected.delete(p);
      for (const p of paths) if (!S.known.has(p)) S.selected.add(p);
    }
    S.known = paths;
    if (S.view !== "workbench") return;
    drawRail();
    drawActions();
    if (S.paneMode === "settle" && !st.combining) S.paneMode = "diff"; // finished elsewhere
    if (S.paneMode === "settle") {
      if (S.settling !== st.combining.conflicts.join("\n")) drawSettle();
    } else if (S.paneMode === "diff") {
      if (st.combining && !S.shown) drawSettle();
      else loadDiff();
    }
    loadDatabases();
  }

  // What the user's editor has not saved. Typing changes nothing on the
  // disk that Gitbox could watch, so it asks when the page is looked at.
  async function loadEditor() {
    if (!S.state || !S.state.editor || S.view !== "workbench") return;
    try {
      S.editor = await api("editor");
    } catch {
      return; // the next look asks again
    }
    if (S.view === "workbench" && S.status) drawRail();
  }

  function editorButton(then, cls) {
    const b = button("Save in " + S.state.editor, async (ev) => {
      ev.currentTarget.disabled = true;
      ev.currentTarget.textContent = "Saving in " + S.state.editor;
      try {
        S.editor = await api("editor/save", {});
        S.editorProblem = null;
      } catch (e) {
        S.editorProblem = e;
      }
      await loadStatus();
      if (then) then();
    }, cls);
    // Not while busy: a review is drawn before the page hears that reading
    // it is over, and nothing would switch the button on again. Pressed too
    // early, Gitbox says what is still running.
    b.disabled = S.ending;
    return b;
  }

  function editorNote(then) {
    const e = S.editor;
    if (!e || (!e.words.length && !S.editorProblem)) return null;
    return el("div", { class: "editor-note", role: "status" },
      e.words.map((w) => el("p", { class: "warn small", text: w })),
      S.editorProblem ? problem(S.editorProblem) : null,
      e.unsaved ? el("div", { class: "actions" }, editorButton(then)) : null);
  }

  function drawRail() {
    const st = S.status;
    const head = byId("rail-head");
    if (!head) return;
    update(head,
      plain() ? el("p", { class: "state-line", text: st.sync }) : [
        el("p", { class: "branch", text: st.branch || "Not on a branch" }),
        el("p", { class: "second small", text: st.sync })],
      plain() && st.branch && !["main", "master"].includes(st.branch) ? el("p", { class: "second small", text: "Work area: " + st.branch }) : null,
      st.middle ? el("p", { class: "warn small", text: st.middle }) : null,
      editorNote(),
      backupNote(), databaseNote());
    const tab = byId("tab-files");
    if (tab) tab.textContent = "Files (" + st.files.length + ")";
    const box = byId("files");
    if (!st.files.length) {
      update(box, el("p", { class: "second small rail-section", text: "No changes since the last checkpoint." }));
      return;
    }
    const all = el("input", { type: "checkbox", id: "pick-all", onchange: (ev) => {
      const on = ev.currentTarget.checked;
      S.selected = on ? new Set(S.status.files.map((f) => f.path)) : new Set();
      for (const c of byId("files").querySelectorAll("input[data-path]")) c.checked = on;
      countChosen();
      drawActions();
    } });
    const list = el("ul", { "aria-label": "Changed files" }, st.files.map((f) => {
      const i = f.path.lastIndexOf("/");
      const name = f.path.slice(i + 1);
      const dir = f.orig ? "from " + f.orig : i >= 0 ? f.path.slice(0, i) : "";
      const pick = el("input", { type: "checkbox", "data-path": f.path, "aria-label": "Include " + f.path, onchange: (ev) => {
        if (ev.currentTarget.checked) S.selected.add(f.path);
        else S.selected.delete(f.path);
        countChosen();
        drawActions();
      } });
      pick.checked = S.selected.has(f.path);
      const code = f.code === "?" ? "Q" : f.code;
      return el("li", { class: "file" + (S.shown === f.path ? " shown" : ""), "data-file": f.path, "data-key": f.path },
        st.combining ? el("span") : el("label", { class: "pick" }, pick),
        el("button", { type: "button", class: "open", title: f.path, "aria-label": "Show changes to " + f.path + ", " + f.state,
          onclick: () => { S.shown = f.path; S.pane = "diff"; syncPaneTabs(); markShown(); backToChanges(); } },
          el("span", { class: "name", text: name }),
          dir ? el("span", { class: "dir", text: middle(dir, 44) }) : null),
        el("span", { class: "st st-" + code, title: f.state, "aria-hidden": "true", text: f.code === "?" ? say("?", "N") : f.code }));
    }));
    update(box,
      st.combining ? null : el("div", { class: "all", "data-key": "all" }, all, el("label", { for: "pick-all", id: "pick-count" })),
      list);
    countChosen();
  }

  // countChosen writes how many files are chosen, beside the box for all.
  function countChosen() {
    const all = byId("pick-all");
    if (!all) return;
    const n = S.status.files.length;
    byId("pick-count").textContent = S.selected.size + " of " + plural(n, "file") + " chosen";
    all.checked = S.selected.size === n;
    all.indeterminate = S.selected.size > 0 && S.selected.size < n;
  }

  function markShown() {
    for (const li of document.querySelectorAll("li.file")) li.classList.toggle("shown", li.dataset.file === S.shown);
  }

  // The single primary action rule (spec C; D-069 for the clean case).
  function drawActions() {
    const box = byId("composer");
    const st = S.status;
    if (!box || !st) return;
    const n = st.files.length;
    const sel = S.selected.size;
    const off = !!S.busy || S.ending;
    if (st.combining) {
      const left = st.combining.conflicts.length;
      return update(box, el("div", { class: "actions" }, left
        ? el("button", { type: "button", class: "primary", onclick: goSettle }, "Settle " + plural(left, "file"))
        : el("button", { type: "button", class: "primary", disabled: off, onclick: finishCombining }, lab("finish"))));
    }
    const kids = [];
    const both = S.state.combines && st.ahead > 0 && st.behind > 0;
    let primary = "";
    if (n > 0) primary = "save";
    else if (both) primary = "combine";
    else if (st.ahead > 0 || st.fresh) primary = "upload";
    if (n > 0) {
      const msg = el("textarea", { id: "msg", rows: 2, maxlength: 2000, placeholder: "Optional here; the review suggests one",
        oninput: (ev) => setMessage(ev.currentTarget.value) });
      msg.value = S.message;
      kids.push(el("label", { for: "msg", "data-key": "msg-label", text: beginner() ? "Checkpoint message" : "Commit message" }), msg);
    }
    const acts = el("div", { class: "actions", "data-key": "acts" });
    const upload = lab("upload") + " " + (st.fresh ? "this branch" : plural(st.ahead, "checkpoint"));
    // Each button is known by what it does, so it stays while others come and go.
    const act = (op, text, more) => acts.append(el("button", { type: "button", "data-key": op, class: op === primary ? "primary" : null, onclick: () => startOp(op), ...more }, text));
    const none = sel === 0;
    if (primary === "save") act("save", lab("save"), { disabled: off || none });
    if (both) act("combine", lab("combine"), { disabled: off });
    else if (st.ahead > 0 || st.fresh) act("upload", upload, { disabled: off });
    act("get", lab("get"), { disabled: off });
    if (n > 0) act("discard", lab("discard"), { disabled: off || none, class: "danger" });
    kids.push(acts);
    if (n > 0 && sel === 0) kids.push(el("p", { class: "second small", text: "Choose at least one file to save or undo." }));
    if (S.state.explain && primary) kids.push(el("p", { class: "second small", text: S.state.labels[primary].explain }));
    update(box, ...kids);
  }

  async function startOp(op, from) {
    const pane = byId("pane");
    if (!pane) return;
    let paths = [];
    if (op === "save" || op === "discard") {
      if (!S.selected.size) S.selected = new Set(S.status.files.map((f) => f.path));
      paths = from && from.paths || [...S.selected];
      if (op === "save" && paths.length === S.status.files.length && paths.length > 10000) paths = [];
    }
    S.paneMode = "review";
    S.pane = "diff";
    syncPaneTabs();
    fill(pane, el("p", { class: "second", role: "status", text: "Reading what this would do." }));
    try {
      S.review = await api("plan", { op, paths });
      S.review.paths = paths;
      S.review.note = from && from.note;
      drawReview();
      focusHeading(byId("pane"));
    } catch (e) {
      S.review = null;
      refusal(pane, e, () => startOp(op, from));
    }
  }

  // refusal shows why something was not done, with the button that leads on
  // and the way back.
  function refusal(node, e, again) {
    fill(node, problem(e), el("div", { class: "actions" }, nextStep(e, again), button("Back to changes", backToChanges)));
  }

  // nextStep is the button for the step that solves a refusal, which the API
  // names (app.Lead). again does once more what was refused.
  function nextStep(e, again) {
    const st = S.status;
    const op = { get: "get", combine: S.state.combines && "combine", save: "save", upload: "upload" }[e.do];
    if (op) return S.view === "workbench" ? button(lab(op), () => startOp(op), "primary") : null;
    switch (e.do) {
      case "connect":
        return signInButton("primary");
      case "editor":
        return S.state.editor ? editorButton(() => { if (!S.editorProblem && again) again(); }, "primary") : null;
      case "settle":
        return st && st.combining && st.combining.conflicts.length ? button("Settle " + plural(st.combining.conflicts.length, "file"), goSettle, "primary") : null;
      case "again":
        return again ? button("Try again", again, "primary") : null;
    }
    return null;
  }

  // A review stays in S.review from the question to the answer: running,
  // refused (and why), or waiting for a sign-in to GitHub.
  function drawReview() {
    const rv = S.review;
    const pane = byId("pane");
    if (!rv || !pane) return;
    S.paneMode = "review";
    let msg = null;
    if (rv.input !== undefined) {
      if (rv.text === undefined) rv.text = S.message.trim() || rv.input;
      msg = el("textarea", { id: "review-msg", rows: 3, maxlength: 2000, oninput: (ev) => {
        rv.text = ev.currentTarget.value;
        setMessage(rv.text);
      } });
      msg.value = rv.text;
    }
    const no = rv.refused;
    const over = no && !no.stands; // a review is used once
    const yes = over || no && no.do === "connect" ? null : button(rv.yes, runReview, rv.danger ? "danger" : "primary");
    const back = button(over ? "Back to changes" : "Go back", backToChanges);
    if (yes) yes.disabled = !!rv.running;
    back.disabled = !!rv.running;
    const managed = managedMode();
    const said = rv.running ? el("p", { class: "second", text: managed ? "Running. " + say("Git", "Gitbox") + " finishes what it has begun, even if this page is closed." : S.state.trusted ? "Running. Git runs as you; an upload or fetch gets a sandbox of its own." : "Running. Each operation gets its own sandbox, taken apart when it ends." })
      : no ? [problem(no), rv.waiting ? el("p", { class: "second", text: "Once you are signed in, Gitbox goes on with this by itself." }) : null] : null;
    const answer = el("div", { role: "status", id: "rv-said" }, said);
    const acts = el("div", { class: "actions", "data-key": "rv-acts" }, yes, no && no.status !== 400 && (over || no.do === "connect") ? nextStep(no, () => startOp(rv.op, rv)) : null, back);
    const sec = el("section", { class: "review" + (rv.danger ? " danger-review" : ""), "aria-labelledby": "rv-h", "data-key": rv.id },
      el("h2", { id: "rv-h", tabindex: "-1", text: rv.title }),
      rv.note ? el("p", { class: "warn", "data-key": "note", text: rv.note }) : null,
      no ? [answer, acts] : null, // why not, and the way on, before the long list
      rv.explain ? el("p", { class: "second", text: rv.explain }) : null,
      lines(rv.lines),
      rv.editor ? el("div", { class: "actions" }, editorButton(() => startOp(rv.op, rv))) : null,
      msg ? el("div", {}, el("label", { for: "review-msg", text: beginner() ? "Checkpoint message" : "Commit message" }), msg) : null,
      rv.network ? el("p", { class: "second small", text: "This reaches GitHub. If Gitbox has no sign-in for it yet, a code to type on your phone appears at the top of this page." }) : null,
      rv.command ? el("p", {}, el("span", { class: "second small", text: "Git command: " }), el("code", { class: "command", text: rv.command })) : null,
      no ? null : [answer, acts]);
    update(pane, sec);
  }

  // runReview carries the review out that is shown.
  async function runReview() {
    const rv = S.review;
    if (!rv || rv.running) return;
    const box = byId("review-msg");
    if (box && rv.input !== undefined) rv.text = box.value;
    rv.running = true;
    rv.refused = null;
    rv.waiting = false;
    if (S.paneMode === "review") drawReview();
    let r;
    try {
      r = await api("run", { id: rv.id, text: rv.text || "" });
    } catch (e) {
      rv.running = false;
      if (S.review && S.review !== rv) return;
      if (!S.review) { // they looked at a file meanwhile; this comes first
        S.review = rv;
        S.paneMode = "review";
      }
      if (e.kind === "changed-after-review" && S.view === "workbench") {
        return startOp(rv.op, { paths: rv.paths, note: e.what + " This is how it looks now." });
      }
      rv.refused = e;
      if (e.status === 400) e.stands = true; // only the message is missing
      rv.waiting = e.do === "connect" && !!e.stands;
      if (S.paneMode === "review") drawReview();
      if (e.status === 400 && byId("review-msg")) byId("review-msg").focus();
      else if (S.paneMode === "review" && byId("pane")) focusHeading(byId("pane")); // the button that was pressed is gone
      if (!e.stands) loadStatus();
      return;
    }
    if (rv.op === "save") setMessage("");
    if (S.review === rv) S.review = null;
    if (!r.lines.length) return backToChanges(); // files to settle: the page shows them
    if (S.view === "workbench") showResult(rv.title, r.lines);
    else S.told = { title: rv.title, lines: r.lines }; // for when they come back
  }

  // connected goes on with what was refused for want of a sign-in, once:
  // refused again, it waits for a button.
  function connected() {
    const rv = S.review;
    const b = S.state.backup;
    if (S.signIn || S.ending || !b || !b.signOut) return;
    if (S.view === "end") {
      if (S.endWaits) askEnd();
      return;
    }
    if (rv && rv.waiting && !rv.running) runReview();
  }

  // The message is kept until a checkpoint has it: through refusals, other
  // views and, by Gitbox, for a page that is opened again.
  function setMessage(text) {
    S.message = text;
    clearTimeout(S.draft);
    S.draft = setTimeout(() => api("draft", { text }).catch(() => {}), text ? 300 : 0);
  }

  function showResult(title, ls) {
    const pane = byId("pane");
    S.paneMode = "result";
    if (!pane) return;
    const sec = el("section", { class: "review", "aria-labelledby": "res-h" },
      el("h2", { id: "res-h", text: title + ": done" }),
      lines(ls),
      el("div", { class: "actions" }, button("Back to changes", backToChanges)));
    fill(pane, sec);
    focusHeading(pane);
    loadStatus();
    loadRecovery();
  }

  // ---- Combining: the files that both sides changed (D-086 x). One is
  // open at a time; the API writes the words and the choices. ----

  function goSettle() {
    S.shown = "";
    S.pane = "diff";
    syncPaneTabs();
    markShown();
    drawSettle();
    focusHeading(byId("pane"));
  }

  async function drawSettle() {
    const pane = byId("pane");
    const c = S.status && S.status.combining;
    if (!pane || !c) return;
    S.paneMode = "settle";
    S.settling = c.conflicts.join("\n");
    if (!c.conflicts.includes(S.open)) S.open = c.conflicts[0] || "";
    const back = button("Go back to before combining", () => startOp("abort"));
    const done = c.conflicts.length ? null : button(lab("finish"), finishCombining, "primary");
    for (const b of [back, done]) if (b) b.disabled = S.ending;
    const slot = el("div", { id: "settle-problem", role: "status" });
    const open = el("div", { class: "versions-of" }, el("p", { class: "second", text: "Reading both versions." }));
    fill(pane, el("section", { class: "settle", "aria-labelledby": "settle-h" },
      el("h2", { id: "settle-h", text: c.conflicts.length ? plural(c.conflicts.length, "file") + " to settle" : "Every file is settled" }),
      el("div", { class: "lines" }, c.words.map((w, i) => el("p", { class: i ? "second small" : null, text: w }))),
      c.conflicts.length ? el("ul", { class: "rows" }, c.conflicts.map((p) => el("li", {},
        el("h3", { class: "mono", text: p }),
        p === S.open ? open : el("div", { class: "actions" }, button("Show both versions", () => {
          S.open = p;
          drawSettle();
        }))))) : null,
      slot,
      el("div", { class: "actions" }, done, back)));
    if (!S.open) return;
    const path = S.open;
    let v;
    try {
      v = await api("conflict?theirs=" + encodeURIComponent(c.theirs) + "&path=" + encodeURIComponent(path));
    } catch (e) {
      fill(open, problem(e), el("div", { class: "actions" }, button("Try again", drawSettle)));
      return;
    }
    if (S.open !== path) return;
    const acts = el("div", { class: "actions" }, v.choices.map((x) => button(x.label, async () => {
      for (const b of acts.querySelectorAll("button")) b.disabled = true;
      try {
        await api("settle", { path, take: x.take });
      } catch (e) {
        fill(slot, problem(e));
        for (const b of acts.querySelectorAll("button")) b.disabled = false;
        return;
      }
      await loadStatus();
      focusHeading(byId("pane"));
    })));
    fill(open, v.words.map((w) => el("p", { text: w })), v.lines.length ? versions(v.lines, c.theirs) : null, acts);
  }

  // versions draws every place where two versions differ. Whose a line is
  // stands beside it in words, once for each run of lines.
  function versions(ls, theirs) {
    let was = "";
    return el("div", { class: "diff versions", role: "region", "aria-label": "Where the two versions differ", tabindex: "0" }, ls.map((l) => {
      const who = l.kind === was ? "" : l.kind === "mine" ? "Yours" : l.kind === "theirs" ? theirs : "";
      was = l.kind;
      return el("div", { class: "dl " + l.kind }, el("span", { class: "who", text: who }), el("span", { class: "t", text: l.text || (l.kind === "gap" ? "…" : "") }));
    }));
  }

  async function finishCombining() {
    const slot = byId("settle-problem");
    try {
      const r = await api("finish", {});
      showResult("Combine your work with GitHub's", r.lines);
    } catch (e) {
      S.pane = "diff";
      syncPaneTabs();
      if (slot) fill(slot, problem(e), el("div", { class: "actions" }, nextStep(e, finishCombining)));
      else refusal(byId("pane"), e, finishCombining);
    }
  }

  function backToChanges() {
    S.review = null;
    if (S.view !== "workbench") {
      location.hash = "#workbench";
      return;
    }
    S.paneMode = "diff";
    loadStatus();
  }

  // D-070: the page starts nothing on this computer; it shows the
  // command that opens an editor, to copy into a terminal.
  function editHint(command, lead) {
    if (!command) return null;
    return el("div", { class: "edit-cmd" },
      el("p", { class: "second small", text: lead }),
      el("code", { class: "mono", text: command }));
  }

  async function loadDiff() {
    const pane = byId("pane");
    const st = S.status;
    if (!pane || !st) return;
    if (!st.files.length) {
      S.shown = "";
      fill(pane, el("section", { "aria-labelledby": "clean-h", class: "lines" },
        el("h2", { id: "clean-h", text: "No changes since the last checkpoint" }),
        el("p", { text: st.sync }),
        st.ahead > 0 ? el("p", { class: "second", text: S.state.backup ? (st.ahead === 1 ? "Upload it when it is ready for others." : "Upload them when they are ready for others.")
          : plural(st.ahead, "checkpoint") + " on " + st.branch + (st.ahead === 1 ? " is on this computer only until you upload it." : " are on this computer only until you upload them.") }) : null,
        editHint(S.state.edit, "Open the editor: run this in a terminal. It edits the workspace in a sandbox of its own.")));
      return;
    }
    if (S.shown && !st.files.some((f) => f.path === S.shown)) S.shown = "";
    markShown();
    const seq = ++S.diffSeq;
    if (!pane.querySelector("#diff-h")) fill(pane, el("p", { class: "second", text: "Reading the changes." }));
    let d;
    try {
      d = await api(S.shown ? "diff?path=" + encodeURIComponent(S.shown) : "diff");
    } catch (e) {
      if (seq === S.diffSeq && S.paneMode === "diff") fill(pane, problem(e), el("div", { class: "actions" }, button("Try again", loadDiff)));
      return;
    }
    if (seq !== S.diffSeq || S.paneMode !== "diff") return;
    const same = JSON.stringify([S.shown, d]);
    if (S.drawnDiff === same && pane.querySelector("#diff-h")) return;
    S.drawnDiff = same;
    const f = st.files.find((x) => x.path === S.shown);
    const kids = [el("h2", { id: "diff-h", class: S.shown ? "mono" : "", text: S.shown || "All changes since the last checkpoint" })];
    if (S.shown) kids.push(el("div", { class: "actions" }, button("Show all changes", () => { S.shown = ""; markShown(); loadDiff(); })));
    if (f) kids.push(editHint(f.edit, "To edit this file, run this in a terminal. The editor runs in a sandbox of its own."));
    if (d.files.length) {
      kids.push(el("ul", { class: "diff-files" }, d.files.map((x) => el("li", {},
        el("span", { class: "mono", text: x.path }),
        x.large || x.binary ? el("span", { class: "second", text: x.large ? "too large to show" : "not a text file" }) : [
          el("span", { class: "mono add", text: "+" + x.added }), el("span", { class: "mono del", text: "−" + x.deleted })]))));
    }
    if (!d.lines.length) {
      kids.push(el("p", { class: "second", text: f && f.code === "?" && !d.files.some((x) => x.large || x.binary) ? "This file is new and empty." : "There are no changed lines to show here." }));
    } else {
      const box = el("div", { class: "diff", role: "region", "aria-label": "Changed lines", tabindex: "0" });
      const frag = document.createDocumentFragment();
      for (const l of d.lines) {
        frag.append(el("div", { class: "dl " + l.kind },
          el("span", { class: "n", text: l.old || "" }),
          el("span", { class: "n", text: l.new || "" }),
          el("span", { class: "t", text: l.text })));
      }
      box.append(frag);
      kids.push(box);
    }
    if (d.more > 0 || d.truncated) {
      kids.push(el("p", { class: "second small", text: (d.more > 0 ? "And " + plural(d.more, "more line") + ". " : "Gitbox stopped reading this diff early. ") + (managedMode() ? "Click a file to see its changes alone." : "'gitbox git diff' in the terminal shows all of it.") }));
    }
    update(pane, ...kids);
  }

  // ---- D. Activity and work areas (spec D). ----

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

  async function drawActivity() {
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

  function drawInspector() {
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

  async function askEnd() {
    if (S.ending) return;
    S.view = "end";
    S.endWaits = false;
    byId("strip").hidden = byId("earlier").hidden = true;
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

  function removeOffer() {
    return S.state.removable ? el("section", { class: "lines" },
      el("p", { text: "Finished with this project here? Gitbox can take it off this PC once GitHub has all of it." }),
      el("div", { class: "actions" }, button("See what would be removed", askRemove))) : null;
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

  function managedMode() {
    return !!(S.state && S.state.trusted && S.state.trusted.managed);
  }

  // ---- Taking the project off this PC (Managed Mode). ----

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
    location.hash = "#workbench";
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
    drawEnding(r.steps || null, true, r.last);
  }

  // drawEnding shows the last steps as PENDING and marks one done only
  // when the page sees it: when Gitbox stops answering.
  function drawEnding(steps, mine, last) {
    if (S.endingShown) return;
    S.ending = S.endingShown = true;
    clearTimeout(S.draft);
    if (S.closed) hideClosed();
    clearInterval(S.tick);
    if (S.events) S.events.close();
    byId("ledger").hidden = true;
    byId("strip").hidden = byId("earlier").hidden = true;
    byId("signin").hidden = true;
    const marks = [];
    const list = steps ? el("ol", { class: "checklist" }, steps.map((s) => {
      const m = el("span", { class: "mark second", text: s.state });
      marks.push({ name: s.name, m });
      return el("li", {}, m, el("span", { text: s.name }));
    })) : null;
    const said = el("p", { role: "status", class: "second", text: "Waiting for Gitbox to stop answering." });
    const gate = el("div", { class: "gate" }, el("h1", { text: "Ending the session" }),
      steps ? null : el("p", { text: mine ? "This session is ending." : "This session is ending; it was ended from another tab or " + (managedMode() ? "from Gitbox's window." : "the terminal.") }),
      last && last.length ? lines(last) : null,
      list, said);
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
        said.textContent = managedMode() ? "Gitbox has stopped. You can close this tab."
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

  // ---- Events (SSE): sign-in codes, notes, teardowns, the level,
  // what is running, and the end. ----

  // lostContact is called when the stream of events breaks. A browser goes on
  // trying by itself and says nothing, so the page asks Gitbox directly: after
  // three seconds and after six. Without an answer it says that Gitbox is
  // closed, and goes on asking, as it may have been only the PC that slept.
  async function lostContact(wait) {
    if (S.asking || S.ending) return;
    S.asking = true;
    const later = (ms) => new Promise((done) => setTimeout(done, ms));
    await later(wait);
    let there = await answers();
    if (!there && wait) {
      await later(wait);
      there = await answers();
    }
    while (!there && !S.ending) {
      showClosed();
      await later(3000);
      there = await answers();
    }
    S.asking = false;
    if (S.ending) return;
    if (S.events && S.events.readyState === EventSource.CLOSED) openEvents();
    if (S.closed) {
      hideClosed();
      try {
        await refreshState(); // or to the sign-in page, for another Gitbox
        if (S.view !== "end") route();
      } catch (e) {
        lostContact(3000);
      }
    }
  }

  // answers asks once, for at most two seconds.
  async function answers() {
    const stop = new AbortController();
    const t = setTimeout(() => stop.abort(), 2000);
    try {
      const r = await fetch("/api/state", { credentials: "same-origin", cache: "no-store", signal: stop.signal });
      // The page took a break: say so, and do not look like a page that works.
      if (r.status === 401 && managedMode()) location.assign("/login");
      return r.ok || r.status === 401;
    } catch (e) {
      return false;
    } finally {
      clearTimeout(t);
    }
  }

  const below = () => [...document.body.children].filter((e) => e.id !== "closed" && e.tagName !== "SCRIPT");

  function showClosed() {
    if (S.closed) return;
    S.closed = true;
    clearInterval(S.tick);
    const w = S.state.stopped;
    const b = S.state.backup;
    const typed = S.message.trim();
    fill(byId("closed"), el("h2", { text: w.what }),
      el("p", { text: w.safe + (b ? " " + b.stopped : "") }),
      el("p", { text: w.next }),
      typed ? el("p", { class: "typed second" }, "The message you were writing: ", el("span", { text: typed })) : null);
    byId("closed").hidden = false;
    for (const e of below()) e.setAttribute("inert", "");
    document.title = w.what;
  }

  function hideClosed() {
    S.closed = false;
    byId("closed").hidden = true;
    fill(byId("closed"));
    for (const e of below()) e.removeAttribute("inert");
    document.title = "Gitbox";
  }

  function openEvents() {
    const es = new EventSource("/api/events");
    S.events = es;
    const on = (kind, f) => es.addEventListener(kind, (e) => {
      let d = null;
      try {
        d = JSON.parse(e.data);
      } catch (x) {
        return;
      }
      f(d);
    });
    on("note", (line) => {
      S.state.notes.push(line);
      S.lastNote = line;
      drawBusy();
      const log = byId("log");
      if (log) log.textContent = S.state.notes.join("\n");
    });
    on("signin", (c) => {
      S.signIn = c;
      drawSignIn();
      if (S.state.backup) gotBackup(S.state.backup);
      if (S.view === "workbench" && S.paneMode === "review" && S.review && S.review.refused) drawReview(); // its button
    });
    on("backup", gotBackup);
    on("teardown", (t) => {
      S.state.teardowns.push(t);
      if (!t.destroyed) S.state.broken++;
      drawBusy();
      if (S.view === "inspector") drawInspector();
    });
    on("level", async (level) => {
      if (level === S.state.level) return;
      await refreshState();
      if (S.view !== "end" && S.view !== "preflight") route();
    });
    on("busy", (what) => {
      const was = S.busy;
      S.busy = what || "";
      if (!S.busy) S.lastNote = "";
      drawBusy();
      if (S.view === "workbench") drawActions();
      drawEarlier();
      if (was && !S.busy && !S.ending) {
        loadRecovery();
        if (S.view === "workbench") loadStatus();
      }
    });
    // Trusted Mode: another program changed the repository.
    on("changed", () => {
      if (S.view === "workbench" && !S.busy && !S.ending) loadStatus();
    });
    on("ending", () => { if (!S.endAsked) drawEnding(null, false); });
    es.onerror = () => lostContact(3000);
  }

  async function start() {
    try {
      const s = await api("session");
      S.csrf = s.csrf;
      await refreshState();
    } catch (e) {
      const gate = el("div", { class: "gate" }, el("h1", { text: "Gitbox" }), problem(e));
      setMain(gate);
      return;
    }
    S.message = S.state.draft || "";
    if (S.state.ending) return drawEnding(null);
    openEvents();
    // The user comes back from the editor to this page.
    window.addEventListener("focus", loadEditor);
    window.addEventListener("hashchange", () => {
      if (S.ending || S.view === "preflight") return;
      route();
      // The menu keeps the keyboard otherwise, two stops before the new view.
      focusHeading(byId("main"));
    });
    route();
  }

  start();
})();
