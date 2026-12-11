// Piezas comunes de la vista Seguridad: íconos de cada categoría y textos cortos.
import { Server, Container, Network, Waypoints, House, Eye, Cpu } from "@lucide/svelte";
import type { Component } from "svelte";
import type { SecCategory } from "../../lib/types";
import { num, duration } from "../../lib/format";
import { tr } from "../../lib/i18n";

export const CAT_ICON: Record<SecCategory, Component<{ size?: number }>> = {
  server: Server,
  docker: Container,
  net: Network,
  tailscale: Waypoints,
  home: House,
  sentinel: Eye,
  agents: Cpu,
};

/** "3,4 s", "0,4 s" o "2 min" si pasó el minuto. */
export function took(ms: number): string {
  if (ms >= 60_000) return duration(ms / 1000);
  return `${num(ms / 1000, 1)} s`;
}

/** Texto del link de un hallazgo según la ruta ("#/hosts/hub" → "Ver hub"). */
export function linkLabel(link: string): string {
  const [a, b] = link.replace(/^#\/?/, "").split("/");
  if (a === "hosts" && b) return tr("Ver el host {0}", decodeURIComponent(b));
  if (a === "red") return tr("Ver en Red");
  if (a === "apps") return tr("Ver Apps");
  if (a === "hogar") return tr("Ver Hogar");
  if (a === "settings") return tr("Ir a Settings");
  return tr("Ver en Sentinel");
}

export const TRIGGER: Record<string, string> = { start: tr("al arrancar"), timer: tr("automático"), manual: tr("a mano") };
