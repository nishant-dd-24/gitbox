// Words, numbers and times, and who is reading them.

import { S } from "./core.js";

export const plural = (n, w) => (n === 1 ? "1 " + w : n + " " + w + (/(s|x|sh|ch)$/.test(w) ? "es" : "s"));

// size is roughly how much it is, as Windows says it.
export const size = (n) => (n < 1000 ? plural(n, "byte") : n < 1e6 ? Math.round(n / 1e3) + " KB" : n < 1e9 ? (n / 1e6).toFixed(1) + " MB" : (n / 1e9).toFixed(1) + " GB");

const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const at = (t) => (typeof t === "number" ? new Date(t * 1000) : new Date(t));
const unknown = (d) => isNaN(d) || d.getFullYear() < 2000;

// day is "Today", "Yesterday", "23 Dec", with the year if it was another.
export function day(t) {
  const d = at(t);
  if (unknown(d)) return "At an unknown time";
  const ago = new Date();
  if (d.toDateString() === ago.toDateString()) return "Today";
  const year = d.getFullYear() === ago.getFullYear() ? "" : " " + d.getFullYear();
  ago.setDate(ago.getDate() - 1);
  return d.toDateString() === ago.toDateString() ? "Yesterday" : d.getDate() + " " + months[d.getMonth()] + year;
}

export const clock = (t) => (unknown(at(t)) ? "" : [at(t).getHours(), at(t).getMinutes()].map((n) => String(n).padStart(2, "0")).join(":"));

// when says it as Gitbox does (uiview.Clock): "today at 13:05"; "" when it
// is not known.
export const when = (t) => (unknown(at(t)) ? "" : day(t).replace("Today", "today").replace("Yesterday", "yesterday") + " at " + clock(t));

export const lab = (op) => (S.state.labels[op] || { label: op }).label;

export const beginner = () => S.state.level === "beginner";

// A student who may never have used Git: the API writes its sentences
// without Git's words then, and this page its own.
export const plain = () => !!(S.state && S.state.plain);

export const say = (git, student) => (plain() ? student : git);

export function managedMode() {
  return !!(S.state && S.state.trusted && S.state.trusted.managed);
}
