// Ayudas de la sección Logs: links con una búsqueda armada, el topic del tail y el manejo
// de filtros clave:valor dentro del texto de la búsqueda.
import { href } from "./router.svelte";
import type { LogLevel } from "./types";

/** Link a Logs con una búsqueda: #/logs?q=host:hub */
export const logsHref = (q: string) => href("logs") + "?q=" + encodeURIComponent(q);

/** La búsqueda que viene en el hash (#/logs?q=...). */
export function hashQuery(): string {
  const i = location.hash.indexOf("?");
  if (i < 0) return "";
  return new URLSearchParams(location.hash.slice(i + 1)).get("q") ?? "";
}

/** Igual que logs.TailTopic en Go: logs.tail.<base64url sin relleno>. */
export function tailTopic(q: string): string {
  const bytes = new TextEncoder().encode(q.trim());
  let bin = "";
  for (const b of bytes) bin += String.fromCharCode(b);
  return "logs.tail." + btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "") + ".";
}

/** Separa la búsqueda en palabras respetando las comillas (como el parser de Go). */
export function splitQuery(q: string): string[] {
  return q.match(/-?(?:[a-zA-Z]+:)?"[^"]*"?|\S+/g) ?? [];
}

const quote = (v: string) => (/\s/.test(v) ? `"${v}"` : v);

/** El filtro clave:valor tal como se escribe. */
export const filterToken = (key: string, value: string) => `${key}:${quote(value)}`;

/** ¿La búsqueda tiene exactamente ese filtro? */
export function hasFilter(q: string, key: string, value: string): boolean {
  return splitQuery(q).includes(filterToken(key, value));
}

/** Agrega el filtro si no está, o lo saca si está. */
export function toggleFilter(q: string, key: string, value: string): string {
  const tok = filterToken(key, value);
  const parts = splitQuery(q);
  const i = parts.indexOf(tok);
  if (i >= 0) parts.splice(i, 1);
  else parts.push(tok);
  return parts.join(" ");
}

/** Saca todos los filtros de una clave (por ejemplo since: al elegir un rango a mano). */
export function dropKey(q: string, key: string): string {
  const re = new RegExp(`^-?${key}:`, "i");
  return splitQuery(q)
    .filter((p) => !re.test(p))
    .join(" ");
}

export const LEVELS: LogLevel[] = ["debug", "info", "notice", "warn", "error", "crit"];

/** Grupos del histograma, de abajo hacia arriba: el color es el de estado (DESIGN.md §2). */
export const LEVEL_GROUPS: { id: string; label: string; levels: LogLevel[]; color: string }[] = [
  { id: "debug", label: "Debug", levels: ["debug"], color: "--off" },
  { id: "info", label: "Info", levels: ["info", "notice"], color: "--info" },
  { id: "warn", label: "Advertencia", levels: ["warn"], color: "--warn" },
  { id: "error", label: "Error", levels: ["error", "crit"], color: "--crit" },
];

/** Color de cada nivel en la lista (el texto del nivel va al lado: nunca color solo). */
export const LEVEL_COLOR: Record<LogLevel, string> = {
  debug: "--off",
  info: "--info",
  notice: "--info",
  warn: "--warn",
  error: "--crit",
  crit: "--crit",
};
