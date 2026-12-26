// Help: what the words mean, for whoever asks. It opens below the bar, at
// the same place in every view, and stays until it is closed.

import { S, el, byId, fill, button } from "./core.js";
import { lab, beginner, managedMode } from "./words.js";
import { report } from "./details.js";
import { homeAnswers, newFolder } from "./home.js";

function answers() {
  const up = lab("upload");
  const out = [
    S.state.arrived ? newFolder : null,
    managedMode() && S.state.editor ? ["How do I work with this?",
      "Work in " + S.state.editor + " as always, and save there with Ctrl+S. Come back here to save a checkpoint. Its own Git menu is not needed; Gitbox does that part."] : null,
    [beginner() ? "What is a checkpoint?" : "What does " + lab("save") + " do?",
      "It keeps your whole project as it is at that moment, with a sentence on what you did. Nobody else sees it yet."],
    ["What does " + up + " do?",
      managedMode() ? "It puts your checkpoints into the team\u2019s project on GitHub. From then on everybody in the team can get them."
        : "It puts your checkpoints on GitHub. Until then they are only on this computer."],
  ];
  if (S.state.backup) {
    out.push(["Who can see my backup?",
      "Everyone who can see " + S.state.repo + " on GitHub can see it. It changes nothing in the team\u2019s project."]);
  }
  out.push(["What does combining do?",
    "It puts your team\u2019s new work and yours together on this " + (managedMode() ? "PC" : "computer") + ". Where both changed the same lines, you choose what stays."]);
  return out;
}

export function copyReport() {
  const b = button("Copy a report", async () => {
    try {
      await navigator.clipboard.writeText(report());
      b.textContent = "Copied";
    } catch (e) {
      b.textContent = "The browser refused";
    }
    setTimeout(() => { b.textContent = "Copy a report"; }, 2000);
  }, "small");
  return b;
}

export function drawHelp() {
  const b = byId("help");
  b.setAttribute("aria-expanded", String(!!S.help));
  const box = byId("help-box");
  box.hidden = !S.help || byId("ledger").hidden;
  if (box.hidden) return fill(box);
  fill(box, el("div", { class: "in" },
    el("header", {}, el("h2", { id: "help-h", tabindex: "-1", text: "Help" }), button("Close", () => showHelp(false), "small")),
    el("dl", {}, (S.state.home ? homeAnswers() : answers()).filter(Boolean).map(([q, a]) => el("div", {}, el("dt", { text: q }), el("dd", { text: a })))),
    S.state.home ? null : el("div", { class: "help-foot" },
      el("p", {}, el("kbd", { text: "Ctrl+Enter" }), " saves the checkpoint you are writing. ", el("kbd", { text: "Ctrl+S" }), " goes to its text box."),
      el("p", {}, "Somebody helps you with a problem? Give them a report on this session. It has no passwords. ", copyReport()))));
}

export function showHelp(on) {
  S.help = on;
  drawHelp();
  if (on) byId("help-h").focus();
  else byId("help").focus();
}
