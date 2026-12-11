// Versión del agente de cada host frente a la que pide el server (required: la última que cambió
// algo del agente; una versión que solo toca la web no lo marca atrasado) y el pedido de
// actualización, que instala la última, latest (POST /api/hosts/{id}/agent-update). Ver
// docs/PLAN.md, "Auto-update del agente".

import { post } from "./api";
import { hostsLive } from "./live.svelte";
import type { HostSummary } from "./types";

/** Compara dos versiones X.Y.Z (con o sin "v"): -1, 0 o 1. Las inválidas van primero. */
export function cmpVersion(a: string, b: string): number {
  const p = (s: string) => {
    const m = /^v?(\d+)\.(\d+)\.(\d+)$/.exec(s.trim());
    return m ? m.slice(1).map(Number) : null;
  };
  const x = p(a),
    y = p(b);
  if (!x || !y) return x ? 1 : y ? -1 : 0;
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] < y[i] ? -1 : 1;
  return 0;
}

export const vtag = (v: string) => (v ? (v.startsWith("v") ? v : `v${v}`) : "");

export type AgentVerKind = "server" | "unknown" | "uptodate" | "updating" | "failed" | "behind" | "manual" | "offline";

export interface AgentVer {
  kind: AgentVerKind;
  version: string;
  latest: string;
  /** La versión de agente que pide el server: desde esa, al día. */
  required: string;
  /** Comando para el update manual (solo en "manual"). */
  cmd?: string;
  error?: string;
}

/**
 * Comando para actualizar a mano. Un agente de Linux anterior al auto-update (self_update null)
 * necesita dos pasadas: la primera baja el binario nuevo con el código viejo y la segunda, ya
 * con el nuevo, instala las units del auto-update.
 */
export function manualCmd(h: HostSummary): string {
  if (h.os === "windows") return `& "$env:ProgramFiles\\Sentinel\\sentinel.exe" agent update`;
  return h.self_update == null ? "sudo sentinel agent update && sudo sentinel agent update" : "sudo sentinel agent update";
}

export function agentVer(h: HostSummary): AgentVer {
  const version = h.version ?? "";
  const latest = h.latest ?? "";
  // Un server anterior a required compara contra latest, como antes.
  const required = h.required || latest;
  const v = { version, latest, required };
  if (h.kind === "server") return { kind: "server", ...v };
  if (!version || !latest) return { kind: "unknown", ...v };
  const u = h.update;
  if (u?.state === "updating") return { kind: "updating", ...v, latest: u.version };
  if (cmpVersion(version, required) >= 0) return { kind: "uptodate", ...v };
  if (u?.state === "failed" && u.version === latest && h.self_update) return { kind: "failed", ...v, error: u.error };
  if (h.self_update !== true) {
    // Sin noticias desde que arrancó el server no se sabe: offline, no "manual".
    if (!h.online && h.self_update == null) return { kind: "offline", ...v };
    return { kind: "manual", ...v, cmd: manualCmd(h) };
  }
  if (!h.online) return { kind: "offline", ...v };
  return { kind: "behind", ...v };
}

/** Se puede pedir el update desde acá (para "Update all"). */
export const canUpdate = (h: HostSummary) => ["behind", "failed"].includes(agentVer(h).kind);

/** Pide el update y pone el resumen que devuelve el server en hostsLive (el SSE lo confirma). */
export async function requestUpdate(h: HostSummary): Promise<HostSummary> {
  const s = await post<HostSummary>(`/api/hosts/${encodeURIComponent(h.id)}/agent-update`);
  const cur = hostsLive[h.id];
  if (cur) cur.host = { ...cur.host, update: s.update, latest: s.latest, required: s.required };
  return s;
}
