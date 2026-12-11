// Resumen de Seguridad en vivo (topic security.summary), para la sidebar, la paleta, el
// Resumen y la vista Seguridad. Se escucha siempre que el server tenga el módulo: el topic es
// chico y solo cambia al escanear o al hacer accept.
import { errText, get, post } from "./api";
import { subscribe } from "./stream.svelte";
import { clearNavCount, setNavCount } from "./navcounts.svelte";
import { toast } from "./toast.svelte";
import type { Tone } from "../components/StateBadge.svelte";
import type { SecCategory, SecSeverity, SecuritySummary } from "./types";
import { tr } from "./i18n";

export const security = $state({ ready: false, error: "", data: null as SecuritySummary | null });

/** La cuenta de Seguridad en la sidebar: crit + warn abiertos (sin los accepted). */
function navCount(d: SecuritySummary) {
  const { crit, warn } = d.counts;
  if (!crit && !warn) return clearNavCount("seguridad");
  setNavCount("seguridad", { text: String(crit + warn), tone: crit ? "crit" : "warn", title: tr("{0} critical, {1} warn abiertos", crit, warn) });
}

export function setSecurity(d: SecuritySummary) {
  security.data = d;
  security.ready = true;
  security.error = "";
  navCount(d);
}

export function loadSecurity() {
  return get<SecuritySummary>("/api/security/summary")
    .then(setSecurity)
    .catch((e) => {
      security.error = errText(e);
      security.ready = true;
    });
}

let on = false;
export function startSecurity() {
  if (on) return;
  on = true;
  loadSecurity();
  subscribe<SecuritySummary>("security.summary", setSecurity);
}

/** POST /api/security/scan. Sin opciones es el escaneo normal; con lan_ports o cves, el extra. */
export async function scanSecurity(opts: { lan_ports?: boolean; cves?: boolean } = {}) {
  try {
    const d = await post<SecuritySummary>("/api/security/scan", opts.lan_ports || opts.cves ? opts : undefined);
    setSecurity(d);
    toast(opts.lan_ports ? tr("Escaneando los puertos de la LAN") : opts.cves ? tr("Buscando CVEs en las imágenes") : tr("Escaneando…"), "info");
  } catch (e) {
    toast(errText(e), "crit", 5000);
  }
}

export const SEC_LABEL: Record<SecSeverity | "skip" | "error", string> = { ok: "Ok", info: "Info", warn: "Warn", crit: "Critical", skip: "Skip", error: "Error" };
export const SEC_TONE: Record<SecSeverity | "skip" | "error", Tone> = { ok: "ok", info: "info", warn: "warn", crit: "crit", skip: "off", error: "crit" };

/** Categorías en el orden de la vista. */
export const SEC_CATEGORIES: { id: SecCategory; label: string }[] = [
  { id: "server", label: "Server" },
  { id: "docker", label: "Docker" },
  { id: "net", label: tr("Red") },
  { id: "tailscale", label: "Tailscale" },
  { id: "home", label: "Home Assistant" },
  { id: "sentinel", label: "Sentinel" },
  { id: "agents", label: tr("Agentes") },
];
