// Piezas comunes de la vista Seguridad: íconos de cada categoría y textos cortos.
import { Server, Container, Network, Waypoints, House, Eye, Cpu } from "@lucide/svelte";
import type { Component } from "svelte";
import type { SecCategory } from "../../lib/types";
import { num, duration } from "../../lib/format";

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
  if (a === "hosts" && b) return `Ver el host ${decodeURIComponent(b)}`;
  if (a === "red") return "Ver en Red";
  if (a === "apps") return "Ver Apps";
  if (a === "hogar") return "Ver Hogar";
  if (a === "settings") return "Ir a Settings";
  return "Ver en Sentinel";
}

export const TRIGGER: Record<string, string> = { start: "al arrancar", timer: "automático", manual: "a mano" };
