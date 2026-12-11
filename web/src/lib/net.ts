// Ayudas de la sección Red: nombres de los tipos y de las fuentes en castellano, el ícono de
// cada tipo y cómo mostrar un lado de una conexión.
import { Router, Server, Cpu, Monitor, Laptop, Smartphone, Tv, Gamepad2, Plug, Cctv, Printer, CircleQuestionMark, Globe, Cloud, Container, Cog } from "@lucide/svelte";
import type { Component } from "svelte";
import { ago } from "./format";
import type { NetDevice, NetEndpoint, NetKind, NetMapNode, NetSource } from "./types";
import { tr } from "./i18n";

type Icon = Component<{ size?: number; strokeWidth?: number }>;

/** Tipos en el orden en que se muestran (el mismo que netmap.Kinds). */
export const KINDS: NetKind[] = ["router", "server", "raspberry", "pc", "laptop", "phone", "tv", "console", "iot", "camera", "printer", "other"];

export const KIND_LABEL: Record<NetKind, string> = {
  router: "Router",
  server: "Server",
  raspberry: "Raspberry Pi",
  pc: "PC",
  laptop: tr("Notebook"),
  phone: tr("Celular o tablet"),
  tv: tr("Tele o media"),
  console: tr("Consola"),
  iot: tr("IoT / enchufe"),
  camera: tr("Cámara"),
  printer: tr("Impresora"),
  other: tr("Otro"),
};

const KIND_ICON: Record<string, Icon> = {
  router: Router,
  server: Server,
  raspberry: Cpu,
  pc: Monitor,
  laptop: Laptop,
  phone: Smartphone,
  tv: Tv,
  console: Gamepad2,
  iot: Plug,
  camera: Cctv,
  printer: Printer,
  other: CircleQuestionMark,
  internet: Globe,
  tailnet: Cloud,
  container: Container,
  process: Cog,
};

export const kindLabel = (k: string) => KIND_LABEL[k as NetKind] ?? k;
export const kindIcon = (k: string): Icon => KIND_ICON[k] ?? CircleQuestionMark;

export const SOURCE_LABEL: Record<string, string> = {
  neigh: tr("Vecinos (ARP)"),
  nmap: tr("Escaneo nmap"),
  ha: "Home Assistant",
  adguard: "AdGuard Home",
  tailscale: "Tailscale",
  sentinel: "Sentinel",
  self: tr("El server"),
  conntrack: tr("Conexiones (conntrack)"),
};
export const sourceLabel = (s: NetSource | string) => SOURCE_LABEL[s] ?? s;

export const NAME_FROM: Record<string, string> = {
  user: tr("puesto a mano"),
  sentinel: tr("host de Sentinel"),
  ha: "Home Assistant",
  adguard: "AdGuard",
  tailscale: "Tailscale",
  dns: "DNS",
  vendor: "fabricante",
  ip: "IP",
};

/** Nombre de un lado de una conexión: dispositivo, contenedor, proceso o dominio; si no, la IP. */
export function endpointName(e: NetEndpoint): string {
  return e.name || e.ip || "—";
}

export const ENDPOINT_KIND: Record<string, string> = {
  device: "Device",
  server: tr("El server"),
  container: "Container",
  process: tr("Proceso del server"),
  internet: "Internet",
  other: tr("Otro"),
};

export function endpointIcon(e: NetEndpoint, devs?: Map<string, NetDevice>): Icon {
  if (e.kind === "device") return kindIcon(devs?.get(e.device_id ?? "")?.kind ?? "other");
  if (e.kind === "server") return Server;
  if (e.kind === "container") return Container;
  if (e.kind === "process") return Cog;
  if (e.kind === "internet") return Globe;
  return CircleQuestionMark;
}

export const nodeIcon = (n: NetMapNode): Icon => kindIcon(n.kind);

/** "Última vez": "—" si ninguna fuente lo vio desde que Sentinel mira la red. */
export function seenText(ts: number, now: number): string {
  return ts ? ago(ts, now) : "—";
}
export const NEVER_SEEN = tr("Ninguna fuente lo vio desde que Sentinel empezó a mirar la red.");

/** Nombre corto de un container: el servicio de compose, o el nombre sin el prefijo del proyecto. */
export function serviceName(n: { name: string; project?: string; service?: string }): string {
  if (n.service) return n.service;
  const p = n.project;
  if (p && n.name.startsWith(p) && /[-_]/.test(n.name.charAt(p.length))) {
    return n.name.slice(p.length + 1).replace(/[-_]\d+$/, "") || n.name;
  }
  return n.name;
}

/** Para ordenar IPv4 por número y no por texto. */
export function ipKey(ip?: string): string {
  if (!ip) return "~";
  const p = ip.split(".");
  if (p.length === 4) return p.map((x) => x.padStart(3, "0")).join(".");
  return ip;
}

/** Quita tildes y pasa a minúsculas (para buscar). */
export const fold = (s: string) => s.normalize("NFD").replace(/\p{Diacritic}/gu, "").toLowerCase();

/** Texto de un atributo de HA, si viene. */
export function attrText(v: unknown): string {
  if (v == null || v === "") return "";
  if (typeof v === "number") return String(v);
  return String(v);
}

/** Las últimas 24 horas de a una, con null donde no hay dato (para las columnas por hora). */
export function hourly(hours: { t: number; queries: number }[], now = Date.now()): { x: number[]; y: (number | null)[] } {
  const H = 3_600_000;
  const end = Math.floor(now / H) * H;
  const by = new Map(hours.map((h) => [h.t, h.queries]));
  const x: number[] = [];
  const y: (number | null)[] = [];
  for (let t = end - 23 * H; t <= end; t += H) {
    x.push(t);
    y.push(by.get(t) ?? null);
  }
  return { x, y };
}
