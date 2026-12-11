// Alertas abiertas en vivo (topic alerts.active), para la barra lateral, la statusline, el
// Resumen y la vista Alertas. Se escucha siempre que el server tenga el módulo: el topic es
// chico y se publica igual aunque nadie mire.
import { get } from "./api";
import { subscribe } from "./stream.svelte";
import { clearNavCount, setNavCount } from "./navcounts.svelte";
import type { Tone } from "../components/StateBadge.svelte";
import type { Alert, AlertsActive, Severity } from "./types";
import { tr, locale } from "./i18n";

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
      ? tr("{0} {1}, {2} firing (la más grave: {3})", d.total, d.total === 1 ? tr("abierta") : tr("abiertas"), firing, SEV_LABEL[d.top as Severity])
      : tr("{0} {1}, todas con mute o ack", d.total, d.total === 1 ? tr("abierta") : tr("abiertas")),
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

export const SEV_LABEL: Record<Severity, string> = { info: "Info", warn: "Warn", crit: "Critical" };
export const SEV_TONE: Record<Severity, Tone> = { info: "info", warn: "warn", crit: "crit" };

/** Las que cuentan: firing, sin mute ni ack. */
export const unhandled = (a: Alert) => a.state === "firing";

export function stateLabel(a: Alert, now = Date.now()): string {
  switch (a.state) {
    case "silenced":
      if (a.silenced_resolve) return tr("Muted hasta que se resuelva");
      return `Muted ${a.silenced_until ? tr("hasta las ") + new Date(a.silenced_until).toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit", hour12: false }) : ""}`.trim();
    case "acknowledged":
      return "Acked";
    case "resolved":
      return "Resolved";
  }
  void now;
  return "Firing";
}

// ---------- alertas guardadas antes del glosario (v1.1.0) ----------
// El historial guarda el título y el valor como estaban al disparar: los de antes de v1.1.0
// tienen los textos viejos en castellano ("detenida", "Equipo X desconectado"). Se muestran
// con el término de ahora cuando se puede derivar sin dudas.
const LEGACY_TEXT: Record<string, string> = {
  detenida: "stopped",
  detenido: "stopped",
  "reiniciándose": "restarting",
  "con errores": "unhealthy",
  andando: "running",
  "en pausa": "paused",
  "sin respuesta": tr("no contesta"),
};
const LEGACY_RULE: Record<string, string> = {
  "Equipo desconectado": "Host offline",
  "Temperatura alta": tr("Temp alta"),
  "App o contenedor parado": tr("App o container parado"),
  "Enchufe sin respuesta": tr("Enchufe offline"),
  "Home Assistant desconectado": "Home Assistant offline",
};
const LEGACY_TITLE: [RegExp, string][] = [
  [/^Equipo (.+) desconectado$/, "Host $1 offline"],
  [/^Enchufe (.+) sin respuesta$/, tr("Enchufe $1 offline")],
  [/^Contenedor (.+) de (.+) parado$/, tr("Container $1 de $2 parado")],
  [/^Home Assistant desconectado$/, "Home Assistant offline"],
  [/^Temperatura alta en (.+)$/, tr("Temp alta en $1")],
];

export function normalizeLegacy(a: Alert): Alert {
  const text = LEGACY_TEXT[a.text] ?? a.text;
  const rule_name = LEGACY_RULE[a.rule_name] ?? a.rule_name;
  let title = a.title;
  for (const [re, to] of LEGACY_TITLE)
    if (re.test(title)) {
      title = title.replace(re, to);
      break;
    }
  const link = a.link?.replace(/^#\/equipos\b/, "#/hosts");
  return text === a.text && title === a.title && rule_name === a.rule_name && link === a.link ? a : { ...a, text, title, rule_name, link };
}

/** "#/hosts/hub" → partes para el link de la UI (los links ya vienen con #). */
export const alertHref = (a: Alert) => a.link || "#/alertas";
