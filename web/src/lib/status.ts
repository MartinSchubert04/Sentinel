// Cómo se nombra cada estado en la UI: tono (color + ícono) y palabra.
import type { Tone } from "../components/StateBadge.svelte";
import type { AppState, DeviceState, Forecast, HostSummary } from "./types";
import { ago, isoDay, join, kwh, num } from "./format";
import { tr } from "./i18n";

export function hostStatus(h: HostSummary, now = Date.now()): { tone: Tone; label: string } {
  if (h.online) return { tone: "ok", label: "Online" };
  return { tone: "crit", label: h.last_seen ? `Offline · ${ago(h.last_seen, now)}` : "Offline" };
}

export function deviceStatus(s: DeviceState): { tone: Tone; label: string } {
  switch (s) {
    case "ok":
      return { tone: "ok", label: tr("Midiendo") };
    case "off":
      return { tone: "off", label: tr("Apagado") };
    case "no_response":
      return { tone: "crit", label: "Offline" };
    default:
      return { tone: "warn", label: tr("Sin configurar") };
  }
}

export function appStatus(s: AppState): { tone: Tone; label: string } {
  switch (s) {
    case "running":
      return { tone: "ok", label: "Running" };
    case "stopped":
      return { tone: "off", label: "Stopped" };
    case "restarting":
      return { tone: "warn", label: "Restarting" };
    case "unhealthy":
      return { tone: "crit", label: "Unhealthy" };
    default:
      return { tone: "info", label: "Unknown" };
  }
}

export const appHasProblem = (s: AppState) => s !== "running";

export function containerStatus(state: string, health: string): { tone: Tone; label: string } {
  if (state === "running" && health === "unhealthy") return { tone: "crit", label: "Unhealthy" };
  if (state === "running" && health === "starting") return { tone: "info", label: "Starting" };
  if (state === "running") return { tone: "ok", label: "Running" };
  if (state === "restarting") return { tone: "warn", label: "Restarting" };
  if (state === "exited" || state === "stopped") return { tone: "off", label: "Stopped" };
  if (state === "paused") return { tone: "off", label: "Paused" };
  return { tone: "info", label: state || "Unknown" };
}

export const OS_LABEL: Record<string, string> = { linux: "Linux", windows: "Windows", darwin: "macOS", esp32: "ESP32" };

/** Señal WiFi de una placa, en palabras. */
export const wifiLabel = (rssi: number) => (rssi >= -60 ? tr("Muy buena") : rssi >= -67 ? tr("Buena") : rssi >= -75 ? tr("Regular") : tr("Mala"));

const RESET: Record<string, string> = {
  "power on": tr("Arrancó al enchufarla"),
  "reset pin": tr("Arrancó con el botón de reset"),
  software: tr("Se reinició sola (por programa)"),
  panic: tr("Se reinició por un error del programa"),
  watchdog: tr("Se reinició porque se colgó"),
  "deep sleep": tr("Se despertó"),
  brownout: tr("Se reinició por falta de tensión"),
};
/** Motivo del último arranque de una placa. */
export const resetLabel = (r: string) => RESET[r] ?? tr("Arranque sin motivo conocido");

export const MODULE_LABEL: Record<string, string> = {
  core: "General",
  power: tr("Energía"),
  billing: tr("Facturas"),
  hosts: "Hosts",
  apps: "Apps",
  logs: "Logs",
  home: tr("Hogar"),
  netmap: tr("Red"),
  alerts: tr("Alertas"),
};

/** Una línea sobre el tope del subsidio en el período en curso. */
export function capLine(fc: Forecast | null | undefined): string {
  if (!fc) return "";
  const sub = fc.subsidy;
  if (sub.cap.source === "no_subsidy") return tr("La última factura no tiene kWh con subsidio");
  if (sub.cap_kwh == null) return tr("No se sabe el tope del subsidio: ninguna factura lo pasó (es al menos {0} por día)", join(kwh(sub.cap.kwh_day)));
  if (sub.passed) return tr("Ya pasaste el tope del subsidio ({0} en el período)", join(kwh(sub.cap_kwh)));
  const left = tr("Faltan {0} para pasar el tope del subsidio", join(kwh(sub.kwh_left ?? 0)));
  return sub.will_pass && sub.cap_date ? tr("{0}; a este ritmo se pasa el {1}", left, isoDay(sub.cap_date)) : left;
}

/** Temperaturas en un renglón: "CPU 38° · GPU 40°" si el host tiene GPU, si no "38 °C". */
export function tempsText(h: HostSummary): string {
  const gpu = h.metrics?.gpu;
  if (!gpu) return h.temp != null ? `${num(h.temp)} °C` : "—";
  return [h.temp != null ? `CPU ${num(h.temp)}°` : "", `GPU ${num(gpu.temp_c)}°`].filter(Boolean).join(" · ");
}
