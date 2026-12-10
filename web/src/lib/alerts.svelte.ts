// Alertas abiertas en vivo (topic alerts.active), para la barra lateral, la statusline, el
// Resumen y la vista Alertas. Se escucha siempre que el server tenga el módulo: el topic es
// chico y se publica igual aunque nadie mire.
import { get } from "./api";
import { subscribe } from "./stream.svelte";
import { clearNavCount, setNavCount } from "./navcounts.svelte";
import type { Tone } from "../components/StateBadge.svelte";
import type { Alert, AlertsActive, Severity } from "./types";

export const alerts = $state({ ready: false, data: { alerts: [], counts: { info: 0, warn: 0, crit: 0 }, total: 0, top: "" } as AlertsActive });

/** La cuenta de Alertas en la sidebar: las abiertas, en rojo o ámbar si la más grave sin
 *  atender es crítica o aviso (las info, en gris). Sin alertas abiertas, no hay cuenta. */
function navCount(d: AlertsActive) {
  if (!d.total) return clearNavCount("alertas");
  const firing = d.counts.crit + d.counts.warn + d.counts.info;
  setNavCount("alertas", {
    text: String(d.total),
    tone: d.top === "crit" || d.top === "warn" ? d.top : undefined,
    title: firing
      ? `${d.total} ${d.total === 1 ? "abierta" : "abiertas"}, ${firing} firing (la más grave: ${SEV_LABEL[d.top as Severity]})`
      : `${d.total} ${d.total === 1 ? "abierta" : "abiertas"}, todas con mute o ack`,
  });
}

function set(d: AlertsActive) {
  alerts.data = d;
  alerts.ready = true;
  navCount(d);
}

let on = false;
export function startAlerts() {
  if (on) return;
  on = true;
  get<AlertsActive>("/api/alerts/active")
    .then((d) => {
      if (!alerts.ready) set(d);
    })
    .catch(() => {});
  subscribe<AlertsActive>("alerts.active", set);
}

export const SEV_LABEL: Record<Severity, string> = { info: "Info", warn: "Warn", crit: "Crit" };
export const SEV_TONE: Record<Severity, Tone> = { info: "info", warn: "warn", crit: "crit" };

/** Las que cuentan: firing, sin mute ni ack. */
export const unhandled = (a: Alert) => a.state === "firing";

export function stateLabel(a: Alert, now = Date.now()): string {
  switch (a.state) {
    case "silenced":
      if (a.silenced_resolve) return "Muted hasta que se resuelva";
      return `Muted ${a.silenced_until ? "hasta las " + new Date(a.silenced_until).toLocaleTimeString("es-AR", { hour: "2-digit", minute: "2-digit", hour12: false }) : ""}`.trim();
    case "acknowledged":
      return "Acked";
    case "resolved":
      return "Resolved";
  }
  void now;
  return "Firing";
}

/** "#/hosts/hub" → partes para el link de la UI (los links ya vienen con #). */
export const alertHref = (a: Alert) => a.link || "#/alertas";
