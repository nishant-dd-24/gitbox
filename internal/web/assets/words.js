// Words and numbers, and who is reading them.

import { S } from "./core.js";

// Words and numbers.
export const plural = (n, w) => (n === 1 ? "1 " + w : n + " " + w + (/(s|x|sh|ch)$/.test(w) ? "es" : "s"));

export function when(t) {
  const d = typeof t === "number" ? new Date(t * 1000) : new Date(t);
  return isNaN(d) || d.getFullYear() < 2000 ? "" : d.toLocaleString();
}

export const lab = (op) => (S.state.labels[op] || { label: op }).label;

export const beginner = () => S.state.level === "beginner";

// A student who may never have used Git: the API writes its sentences
// without Git's words then, and this page its own.
export const plain = () => !!(S.state && S.state.plain);

export const say = (git, student) => (plain() ? student : git);

export function managedMode() {
  return !!(S.state && S.state.trusted && S.state.trusted.managed);
}
