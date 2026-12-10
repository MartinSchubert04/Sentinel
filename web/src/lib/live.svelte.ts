// Datos en vivo compartidos entre vistas: el consumo (power.live) y los equipos
// (hosts.live.<id>). Guardan un poco de historia para las sparklines y para no arrancar vacíos
// al volver a una vista.

import { get } from "./api";
import { subscribe } from "./stream.svelte";
import type { Device, HostMetrics, HostSummary, LiveDevice, PowerLive } from "./types";

export interface Pt {
  t: number; // ms
  v: number | null;
}

const KEEP = 15 * 60_000; // 15 min de historia en memoria

function push(arr: Pt[], p: Pt) {
  arr.push(p);
  const cut = p.t - KEEP;
  while (arr.length && arr[0].t < cut) arr.shift();
}

// ---------- energía ----------

export const power = $state({
  ready: false,
  ts: 0,
  devices: [] as LiveDevice[],
  meta: [] as Device[],
  totalW: null as number | null,
  /** total, y por equipo: historia corta para el gráfico en vivo */
  hist: {} as Record<string, { t: number; w: number | null; cpu?: number | null; gpu?: number | null }[]>,
});


let powerOn = false;
export function startPower() {
  if (powerOn) return;
  powerOn = true;
  get<Device[]>("/api/power/devices")
    .then((d) => {
      power.meta = d;
    })
    .catch(() => {});
  subscribe<PowerLive>("power.live", (data, ev) => {
    power.ready = true;
    power.ts = ev.ts;
    power.devices = data.devices;
    power.totalW = data.total_w;
    const put = (id: string, p: { t: number; w: number | null; cpu?: number | null; gpu?: number | null }) => {
      if (!power.hist[id]) power.hist[id] = [];
      const arr = power.hist[id];
      arr.push(p);
      while (arr.length && arr[0].t < p.t - KEEP) arr.shift();
    };
    put("", { t: ev.ts, w: power.totalW });
    for (const d of data.devices) put(d.id, { t: ev.ts, w: d.state === "ok" ? d.w : null, cpu: d.cpu_w ?? null, gpu: d.gpu_w ?? null });
  });
}

// ---------- equipos ----------

export interface HostState {
  host: HostSummary;
  metrics: HostMetrics;
  ts: number;
  cpu: Pt[];
}

export const hostsLive = $state<Record<string, HostState>>({});

export function seedHosts(list: HostSummary[]) {
  for (const h of list) {
    if (!hostsLive[h.id]) hostsLive[h.id] = { host: h, metrics: h.metrics, ts: 0, cpu: [] };
    else {
      hostsLive[h.id].host = h;
      hostsLive[h.id].metrics = h.metrics;
    }
  }
}

/** Escucha el resumen en vivo de esos equipos mientras la vista está abierta. */
export function watchHosts(ids: string[]): () => void {
  const offs = ids.map((id) =>
    subscribe<HostSummary>(`hosts.live.${id}`, (d, ev) => {
      if (!hostsLive[id]) hostsLive[id] = { host: d, metrics: d.metrics, ts: 0, cpu: [] };
      const s = hostsLive[id];
      s.host = d;
      s.metrics = d.metrics;
      s.ts = ev.ts;
      if (d.online) push(s.cpu, { t: ev.ts, v: d.cpu });
    }),
  );
  return () => offs.forEach((f) => f());
}
