// Cómo se nombra cada estado en la UI: tono (color + ícono) y palabra.
import type { Tone } from "../components/StateBadge.svelte";
import type { AppState, DeviceState, Forecast, HostSummary } from "./types";
import { ago, isoDay, join, kwh, num } from "./format";

export function hostStatus(h: HostSummary, now = Date.now()): { tone: Tone; label: string } {
  if (h.online) return { tone: "ok", label: "En línea" };
  return { tone: "crit", label: h.last_seen ? `Sin respuesta · ${ago(h.last_seen, now)}` : "Sin respuesta" };
}

export function deviceStatus(s: DeviceState): { tone: Tone; label: string } {
  switch (s) {
    case "ok":
      return { tone: "ok", label: "Midiendo" };
    case "off":
      return { tone: "off", label: "Apagado" };
    case "no_response":
      return { tone: "crit", label: "Sin respuesta" };
    default:
      return { tone: "warn", label: "Sin configurar" };
  }
}

export function appStatus(s: AppState): { tone: Tone; label: string } {
  switch (s) {
    case "running":
      return { tone: "ok", label: "Andando" };
    case "stopped":
      return { tone: "off", label: "Detenida" };
    case "restarting":
      return { tone: "warn", label: "Reiniciando" };
    case "unhealthy":
      return { tone: "crit", label: "Con errores" };
    default:
      return { tone: "info", label: "Desconocido" };
  }
}

export const appHasProblem = (s: AppState) => s !== "running";

export function containerStatus(state: string, health: string): { tone: Tone; label: string } {
  if (state === "running" && health === "unhealthy") return { tone: "crit", label: "Con errores" };
  if (state === "running" && health === "starting") return { tone: "info", label: "Arrancando" };
  if (state === "running") return { tone: "ok", label: "Andando" };
  if (state === "restarting") return { tone: "warn", label: "Reiniciando" };
  if (state === "exited" || state === "stopped") return { tone: "off", label: "Detenido" };
  if (state === "paused") return { tone: "off", label: "En pausa" };
  return { tone: "info", label: state || "Desconocido" };
}

export const OS_LABEL: Record<string, string> = { linux: "Linux", windows: "Windows", darwin: "macOS" };

export const MODULE_LABEL: Record<string, string> = {
  core: "General",
  power: "Energía",
  billing: "Facturas",
  hosts: "Equipos",
  apps: "Apps",
  logs: "Logs",
  home: "Hogar",
  netmap: "Red",
  alerts: "Alertas",
};

/** Una línea sobre el tope del subsidio en el período en curso. */
export function capLine(fc: Forecast | null | undefined): string {
  if (!fc) return "";
  const sub = fc.subsidy;
  if (sub.cap.source === "no_subsidy") return "La última factura no tiene kWh con subsidio";
  if (sub.cap_kwh == null) return `No se sabe el tope del subsidio: ninguna factura lo pasó (es al menos ${join(kwh(sub.cap.kwh_day))} por día)`;
  if (sub.passed) return `Ya pasaste el tope del subsidio (${join(kwh(sub.cap_kwh))} en el período)`;
  const left = `Faltan ${join(kwh(sub.kwh_left ?? 0))} para pasar el tope del subsidio`;
  return sub.will_pass && sub.cap_date ? `${left}; a este ritmo se pasa el ${isoDay(sub.cap_date)}` : left;
}

/** Temperaturas en un renglón: "CPU 38° · GPU 40°" si el equipo tiene GPU, si no "38 °C". */
export function tempsText(h: HostSummary): string {
  const gpu = h.metrics?.gpu;
  if (!gpu) return h.temp != null ? `${num(h.temp)} °C` : "—";
  return [h.temp != null ? `CPU ${num(h.temp)}°` : "", `GPU ${num(gpu.temp_c)}°`].filter(Boolean).join(" · ");
}
