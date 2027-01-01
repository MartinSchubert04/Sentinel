// Mock del backend para trabajar en la UI sin el server: reemplaza fetch (solo /api/...) y
// EventSource por versiones que responden con datos inventados y "en vivo", con las mismas
// formas que los handlers de Go (ver lib/types.ts).
// Se activa con `npm run dev:mock` o con VITE_MOCK=1; en el build de producción no entra.
//
// Para probar la reconexión del stream: en la consola, __sentinelMock.drop(8000).
// Para probar el aviso de versión nueva: __sentinelMock.upgrade("1.2.3") (corta el stream y
// vuelve con otra versión, como un server que se reinicia).

import type { Agent, App, AppOverride, Bill, BusEvent, Field, HostPoint, HostRange, HostSummary, Plug, PlugInput, PowerPoint, PowerRange } from "../types";
import * as D from "./data";
import { homeEntity, homeHandle, homeTick } from "./home";
import { netHandle, netLoop } from "./net";
import * as L from "./logs";
import { alertsActive, alertsHandle } from "./alerts";
import { securityHandle, securityLoop } from "./security";

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

const r1 = (v: number) => Math.round(v * 10) / 10;
const r2 = (v: number) => Math.round(v * 100) / 100;

// ---------- curvas de consumo (W) por enchufe, en función de la hora ----------

const noise = (t: number, seed: number) => {
  const x = Math.sin(t / 97_000 + seed * 12.9898) * 43758.5453;
  return x - Math.floor(x) - 0.5;
};
const hourOf = (t: number) => new Date(t).getHours() + new Date(t).getMinutes() / 60;

type Sample = { w: number; cpu_w?: number; gpu_w?: number };

const curves: Record<string, (t: number) => Sample> = {
  rack: (t) => ({ w: 44 + 6 * noise(t, 1), cpu_w: 13 + 4 * noise(t, 2) }),
  escritorio: (t) => {
    const h = hourOf(t);
    const on = (h >= 9 && h < 13) || h >= 15;
    if (!on) return { w: 3.2 + noise(t, 3), cpu_w: 0, gpu_w: 0 };
    const gpu = 70 + 90 * Math.max(0, Math.sin(t / 1_700_000)) + 20 * noise(t, 4);
    const cpu = 40 + 25 * noise(t, 5);
    return { w: 95 + cpu + gpu + 10 * noise(t, 6), cpu_w: cpu, gpu_w: gpu };
  },
  heladera: (t) => ({ w: (t / MIN) % 40 < 15 ? 112 + 6 * noise(t, 7) : 1.8 }),
  lavarropas: (t) => {
    const d = new Date(t);
    const h = hourOf(t);
    return { w: d.getDay() % 3 === 0 && h >= 10 && h < 11.2 ? 380 + 120 * noise(t, 8) : 0 };
  },
  tele: (t) => {
    const h = hourOf(t);
    return { w: h >= 20 && h < 23.5 ? 92 + 8 * noise(t, 9) : 0.6 };
  },
};

const offBelow = () => Number(D.settings.values["power.off_below_w"] ?? 1);

/** Un enchufe en t, como lo registraría el backend (apagado o sin respuesta = 0 W). */
function sample(id: string, t: number): Sample {
  const p = D.plugs.find((x) => x.id === id);
  if (!p || !p.has_key) return { w: 0 };
  const s = curves[id]?.(t) ?? { w: 0 };
  return s.w < offBelow() ? { w: 0 } : s;
}

/** Total de la casa (device vacío) o un enchufe: W y desglose CPU/GPU si hay. */
function sampleAll(device: string, t: number): Sample {
  if (device) return sample(device, t);
  const out: Sample = { w: 0 };
  for (const p of D.plugs) {
    const s = sample(p.id, t);
    out.w += s.w;
    if (s.cpu_w != null) out.cpu_w = (out.cpu_w ?? 0) + s.cpu_w;
    if (s.gpu_w != null) out.gpu_w = (out.gpu_w ?? 0) + s.gpu_w;
  }
  return out;
}

const pad = (n: number) => String(n).padStart(2, "0");
const dayLabel = (t: number) => {
  const d = new Date(t);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
};

/** Precio del kWh para el costo; null sin facturas (como el backend). */
const cost = (kwh: number) => {
  const p = D.priceKWh();
  return p == null ? null : r2(kwh * p);
};

function bucket(device: string, t: number, step: number, sub: number): Omit<PowerPoint, "t" | "l"> {
  let w = 0,
    cpu = 0,
    gpu = 0,
    hasCpu = false,
    hasGpu = false;
  for (let i = 0; i < sub; i++) {
    const s = sampleAll(device, t + (i * step) / sub);
    w += s.w;
    if (s.cpu_w != null) {
      hasCpu = true;
      cpu += s.cpu_w;
    }
    if (s.gpu_w != null) {
      hasGpu = true;
      gpu += s.gpu_w;
    }
  }
  w /= sub;
  const kwh = (w * step) / HOUR / 1000;
  return { w: r1(w), cpu_w: hasCpu ? r1(cpu / sub) : null, gpu_w: hasGpu ? r1(gpu / sub) : null, kwh, cost: cost(kwh) };
}

function history(device: string, range: PowerRange): PowerPoint[] {
  const now = Date.now();
  const pts: PowerPoint[] = [];
  if (range === "15m") {
    // Un punto por minuto ya cerrado (el minuto en curso lo trae el stream), como el server.
    const end = Math.floor(now / MIN) * MIN;
    for (let t = end - 15 * MIN; t < end; t += MIN) pts.push({ t: t / 1000, ...bucket(device, t, MIN, 4) });
  } else if (range === "24h" || range === "7d") {
    const step = range === "24h" ? 10 * MIN : HOUR;
    const start = Math.floor((now - (range === "24h" ? DAY : 7 * DAY)) / step) * step;
    for (let t = start; t <= now; t += step) pts.push({ t: t / 1000, ...bucket(device, t, step, 4) });
  } else if (range === "30d") {
    const d = new Date(now);
    d.setHours(0, 0, 0, 0);
    for (let i = 29; i >= 0; i--) {
      const t = new Date(d.getFullYear(), d.getMonth(), d.getDate() - i).getTime();
      pts.push({ l: dayLabel(t), ...bucket(device, t, DAY, 48) });
    }
  } else {
    const d = new Date(now);
    for (let i = 11; i >= 0; i--) {
      const m = new Date(d.getFullYear(), d.getMonth() - i, 1);
      const days = new Date(d.getFullYear(), d.getMonth() - i + 1, 0).getDate();
      const b = bucket(device, m.getTime(), days * DAY, 96);
      const f = season(m.getTime());
      const kwh = r1(b.kwh * f);
      pts.push({ l: `${m.getFullYear()}-${pad(m.getMonth() + 1)}`, w: r1((kwh * 1000) / (days * 24)), cpu_w: b.cpu_w, gpu_w: b.gpu_w, kwh, cost: cost(kwh) });
    }
  }
  return pts;
}

/** Más consumo en verano (aire acondicionado): el mismo factor en las barras y en las líneas de 12m. */
const season = (t: number) => {
  const month = new Date(t).getMonth();
  return month <= 2 || month === 11 ? 1.35 : month >= 5 && month <= 7 ? 1.1 : 1;
};

/** view=power (como el server): 30d cada 2 h y 12m por día, de las horas; w, cpu_w y gpu_w
 *  promedio de las horas, w_max la hora más alta y kwh la suma. */
function powerHistory(device: string, range: PowerRange): PowerPoint[] {
  if (range !== "30d" && range !== "12m") return history(device, range);
  const now = Date.now();
  const d = new Date(now);
  const start = range === "30d" ? new Date(d.getFullYear(), d.getMonth(), d.getDate() - 29).getTime() : new Date(d.getFullYear(), d.getMonth() - 11, 1).getTime();
  const step = range === "30d" ? 2 * HOUR : DAY;
  const pts: PowerPoint[] = [];
  for (let t = start; t <= now; t += step) {
    const f = range === "12m" ? season(t) : 1;
    let w = 0,
      max = 0,
      cpu = 0,
      gpu = 0,
      nCpu = 0,
      nGpu = 0,
      n = 0;
    for (let h = t; h < t + step && h <= now; h += HOUR) {
      const b = bucket(device, h, HOUR, 6);
      w += b.w;
      max = Math.max(max, b.w);
      n++;
      if (b.cpu_w != null) {
        cpu += b.cpu_w;
        nCpu++;
      }
      if (b.gpu_w != null) {
        gpu += b.gpu_w;
        nGpu++;
      }
    }
    if (!n) continue;
    const kwh = (w * f) / 1000;
    pts.push({ t: t / 1000, w: r1((w / n) * f), w_max: r1(max * f), cpu_w: nCpu ? r1(cpu / nCpu) : null, gpu_w: nGpu ? r1(gpu / nGpu) : null, kwh, cost: cost(kwh) });
  }
  return pts;
}

function energyBetween(device: string, from: number, to: number) {
  let kwh = 0;
  const step = 10 * MIN;
  for (let t = from; t < to; t += step) kwh += (sampleAll(device, t).w * Math.min(step, to - t)) / HOUR / 1000;
  return kwh;
}

const startOfDay = () => {
  const d = new Date();
  d.setHours(0, 0, 0, 0);
  return d.getTime();
};
const startOfMonth = () => {
  const d = new Date();
  d.setDate(1);
  d.setHours(0, 0, 0, 0);
  return d.getTime();
};

function summary() {
  const now = Date.now();
  const amt = (kwh: number) => ({ kwh: r2(kwh), cost: cost(kwh) });
  const period = (from: number) => {
    const devices = D.plugs.map((p) => ({ id: p.id, name: p.name, ...amt(energyBetween(p.id, from, now)) }));
    const total = devices.reduce((a, d) => a + d.kwh, 0);
    return { total: amt(total), devices };
  };
  const month = period(startOfMonth());
  const elapsed = (now - startOfMonth()) / DAY;
  const days = new Date(new Date().getFullYear(), new Date().getMonth() + 1, 0).getDate();
  return {
    today: period(startOfDay()),
    month,
    forecast: amt((month.total.kwh / Math.max(elapsed, 0.1)) * days),
    days_measured: r2(elapsed),
  };
}

/** kWh por día que miden los enchufes (últimas 24 h): el ajuste de la proyección. */
const measuredPerDay = () => energyBetween("", Date.now() - DAY, Date.now());

// ---------- estado en vivo ----------

function tickPlugs() {
  const now = Date.now();
  for (const p of D.plugs) {
    if (!p.has_key) {
      p.state = "no_response";
      p.w = 0;
      continue;
    }
    const w = curves[p.id]?.(now).w ?? 0;
    p.state = w < offBelow() ? "off" : "ok";
    p.w = p.state === "ok" ? r1(w) : 0;
  }
}

const devices = () => D.plugs.map((p) => ({ id: p.id, name: p.name, kind: "plug" as const, ...(p.host_id ? { host_id: p.host_id } : {}), state: p.state, w: p.w }));

function tickHosts() {
  const now = Math.round(Date.now() / 1000);
  for (const h of D.hosts) {
    if (!h.online) {
      h.last_seen = h.last_seen || now - 27 * 3600;
      continue;
    }
    h.last_seen = now;
    const r = (v: number, d: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v + (Math.random() - 0.5) * 2 * d));
    h.cpu = r1(r(h.cpu, 6, 1, 97));
    h.ram = r1(r(h.ram, 0.6, 20, 92));
    if (h.temp != null) h.temp = r1(r(h.temp, 1.2, 35, 88));
    h.metrics = D.metrics(h);
    const plug = D.plugs.find((p) => p.host_id === h.id && (p.state === "ok" || p.state === "off"));
    h.power_w = plug ? plug.w : null;
    const ag = D.agents.find((a) => a.id === h.id);
    if (ag) ag.last_seen = now;
  }
}

function hostHistory(h: HostSummary, range: HostRange): { range: HostRange; points: HostPoint[] } {
  const now = Date.now();
  const step = range === "1h" ? MIN : range === "24h" ? 10 * MIN : range === "7d" ? HOUR : range === "30d" ? 6 * HOUR : DAY;
  const span = range === "1h" ? HOUR : range === "24h" ? DAY : range === "7d" ? 7 * DAY : range === "30d" ? 30 * DAY : 365 * DAY;
  const plug = D.plugs.find((p) => p.host_id === h.id);
  const total = D.RAM_TOTAL[h.id];
  const points: HostPoint[] = [];
  for (let t = Math.floor((now - span) / step) * step; t <= now; t += step) {
    // El equipo apagado no tiene puntos desde que dejó de mandar.
    if (!h.online && t > now - 27 * HOUR) continue;
    const dev = h.kind === "device";
    const cpu = Math.max(1, (h.cpu || 8) + 10 * Math.sin(t / 3_600_000 + h.id.length) + 6 * noise(t, h.id.length));
    const ram = (h.ram || 40) + 3 * Math.sin(t / 9_000_000);
    const s = plug ? curves[plug.id]?.(t) : undefined;
    points.push({
      t: t / 1000,
      cpu: dev ? null : r1(cpu),
      load1: r2(cpu / 20),
      ram_used: Math.round((total * ram) / 100),
      ram_total: total,
      swap_used: h.metrics.swap_used,
      temp: h.temp == null ? null : r1(h.temp + 4 * Math.sin(t / 3_600_000) + noise(t, 3)),
      net_rx: Math.round(h.metrics.net_rx * (1 + 0.5 * Math.sin(t / 5_000_000))),
      net_tx: Math.round(h.metrics.net_tx * (1 + 0.5 * Math.cos(t / 5_000_000))),
      disk_used: h.metrics.disk_used,
      disk_total: h.metrics.disk_total,
      w: s ? r1(s.w) : null,
      cpu_w: h.id === "hub" || dev ? null : r1(s?.cpu_w ?? 14 + 4 * noise(t, 2)),
      gpu_w: h.id === "escritorio" ? r1(s?.gpu_w ?? 0) : null,
      gpu_util: h.id === "escritorio" ? r1(Math.min(100, (s?.gpu_w ?? 0) / 2)) : null,
      gpu_temp: h.id === "escritorio" ? r1(45 + (s?.gpu_w ?? 0) / 10) : null,
      containers: h.metrics.containers,
      fan_rpm: h.metrics.fan_rpm ?? null,
    });
  }
  return { range, points };
}

// ---------- apps ----------

function applyOverride(a: App) {
  const o = a.override ?? {};
  a.name = o.name || a.auto.name;
  a.desc = o.desc || a.auto.desc;
  a.url = o.url || a.auto.url;
  a.hidden = !!o.hidden;
}

function visibleApps(all: boolean): App[] {
  const showSvc = D.settings.values["apps.show_services"] !== false;
  const showStopped = D.settings.values["apps.show_stopped"] !== false;
  return D.apps.filter((a) => all || !(a.hidden || (!a.web && !showSvc) || (a.state === "stopped" && !showStopped)));
}

// ---------- SSE ----------

const sources = new Set<MockEventSource>();
let downUntil = 0;

class MockEventSource extends EventTarget {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;
  readonly CONNECTING = 0;
  readonly OPEN = 1;
  readonly CLOSED = 2;
  url: string;
  readyState = 0;
  withCredentials = false;
  topics: string[];
  onopen: ((e: Event) => void) | null = null;
  onmessage: ((e: MessageEvent) => void) | null = null;
  onerror: ((e: Event) => void) | null = null;

  constructor(url: string | URL) {
    super();
    this.url = String(url);
    this.topics = (new URL(this.url, location.href).searchParams.get("topics") ?? "").split(",").filter(Boolean);
    sources.add(this);
    setTimeout(() => this.open(), 250);
  }

  open() {
    if (this.readyState === 2) return;
    if (Date.now() < downUntil) {
      setTimeout(() => this.open(), 1500);
      return;
    }
    this.readyState = 1;
    this.onopen?.(new Event("open"));
    // Como Bus.Subscribe: arranca con el último evento conocido de cada topic que le interesa.
    for (const [t, e] of lastEvents) if (this.wants(t)) this.emit(e);
  }

  /** Como core.Bus: los topics pedidos son prefijos (ninguno = todos). */
  wants(topic: string) {
    return this.topics.length === 0 || this.topics.some((p) => topic.startsWith(p));
  }

  emit(e: BusEvent) {
    if (this.readyState !== 1) return;
    const m = new MessageEvent(e.topic, { data: JSON.stringify(e) });
    this.dispatchEvent(m);
  }

  drop() {
    if (this.readyState !== 1) return;
    this.readyState = 0;
    this.onerror?.(new Event("error"));
    setTimeout(() => this.open(), Math.max(1500, downUntil - Date.now() + 200));
  }

  close() {
    this.readyState = 2;
    sources.delete(this);
  }
}

const lastEvents = new Map<string, BusEvent>();

function publish(topic: string, data: unknown) {
  const e: BusEvent = { topic, ts: Date.now() - Math.round(20 + Math.random() * 60), data: structuredClone(data) };
  lastEvents.set(topic, e);
  for (const s of sources) if (s.wants(topic)) s.emit(e);
}

/** Como Bus.Subscribers(topic) > 0: alguna pestaña abierta lo escucha. */
const watching = (topic: string) => [...sources].some((s) => s.readyState === 1 && s.wants(topic));

function powerLoop() {
  tickPlugs();
  const now = Date.now();
  const devs = D.plugs.map((p) => {
    const c = curves[p.id]?.(now);
    return {
      id: p.id,
      name: p.name,
      ...(p.host_id ? { host_id: p.host_id } : {}),
      w: p.w,
      ...(p.state === "ok" && c?.cpu_w != null ? { cpu_w: r1(c.cpu_w) } : {}),
      ...(p.state === "ok" && c?.gpu_w != null ? { gpu_w: r1(c.gpu_w) } : {}),
      state: p.state,
    };
  });
  publish("power.live", { devices: devs, total_w: r1(devs.reduce((a, d) => a + d.w, 0)) });
}

// Updates pedidos desde la UI: el mock los termina a los 12 s (el de "nas" queda Updating).
const mockUpdates = new Set<string>();
function finishUpdates() {
  const now = Math.round(Date.now() / 1000);
  for (const h of D.hosts) {
    const u = h.update;
    if (!u || u.state !== "updating" || !mockUpdates.has(h.id) || now - u.requested < 12) continue;
    mockUpdates.delete(h.id);
    h.version = u.version;
    h.update = { ...u, state: "done", finished: now };
    publish("hosts.agent_update", { id: h.id, name: h.name, version: u.version, state: "done", error: "" });
  }
}

let hostTick = 0;
function hostLoop() {
  finishUpdates();
  tickHosts();
  hostTick++;
  for (const h of D.hosts) {
    if (h.online || hostTick === 1) publish(`hosts.live.${h.id}`, h);
    const topic = `hosts.detail.${h.id}`;
    if (h.online && h.kind !== "device" && watching(topic)) {
      const d = D.detail(h);
      detailTs[h.id] = Math.round(Date.now() / 1000);
      lastDetail[h.id] = d;
      publish(topic, d);
    }
  }
}
const detailTs: Record<string, number> = {};
const lastDetail: Record<string, ReturnType<typeof D.detail>> = {};

let lastAppsSig = "";
function appsLoop() {
  // Los consumos se mueven un poco; la lista se publica solo si cambia algo que importa.
  for (const a of D.apps) if (a.cpu != null) a.cpu = r1(Math.max(0, a.cpu + (Math.random() - 0.5) * 0.4));
  const vis = visibleApps(false);
  const sig = JSON.stringify(vis.map((a) => [a.id, a.name, a.desc, a.url, a.state, a.hidden, a.icon]));
  if (sig !== lastAppsSig) {
    lastAppsSig = sig;
    publish("apps.list", vis);
  }
}

// ---------- HTTP ----------

const json = (data: unknown, status = 200) => new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });
const fail = (status: number, error: string) => json({ error }, status);
const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

function parseGoDuration(s: string): number | null {
  const re = /(\d+(?:\.\d+)?)(ms|s|m|h)/g;
  const t = s.trim();
  if (!t || !/^(\d+(?:\.\d+)?(ms|s|m|h))+$/.test(t)) return null;
  let sec = 0;
  for (const m of t.matchAll(re)) sec += Number(m[1]) * { ms: 0.001, s: 1, m: 60, h: 3600 }[m[2] as "ms" | "s" | "m" | "h"];
  return sec;
}

/** Como validate() de internal/server/settings.go: devuelve el valor normalizado o un error. */
function validate(f: Field, v: unknown): { v?: unknown; err?: string } {
  const range = (n: number) => (f.min != null && n < f.min ? `el mínimo es ${f.min}` : f.max != null && n > f.max ? `el máximo es ${f.max}` : "");
  switch (f.type) {
    case "number":
    case "bytes": {
      if (typeof v !== "number" || !isFinite(v)) return { err: "tiene que ser un número" };
      if (f.type === "bytes" && (v < 0 || !Number.isInteger(v))) return { err: "tiene que ser una cantidad entera de bytes" };
      const e = range(v);
      return e ? { err: e } : { v };
    }
    case "duration": {
      let n: number | null = typeof v === "number" && isFinite(v) ? v : null;
      if (n == null) {
        if (typeof v !== "string") return { err: 'tiene que ser una duración en segundos o como "10m"' };
        n = parseGoDuration(v);
        if (n == null) return { err: "duración inválida (ejemplos: 30s, 10m, 1h)" };
      }
      if (n < 0) return { err: "no puede ser negativa" };
      const e = range(n);
      return e ? { err: e } : { v: n };
    }
    case "bool":
      return typeof v === "boolean" ? { v } : { err: "tiene que ser verdadero o falso" };
    case "text":
    case "url":
    case "select": {
      if (typeof v !== "string") return { err: "tiene que ser texto" };
      const s = v.trim();
      if (f.type === "url" && s && !/^https?:\/\/[^/\s]+/.test(s)) return { err: "tiene que ser una URL http:// o https://" };
      if (f.type === "select" && !f.options?.some((o) => o.value === s)) return { err: "opción inválida" };
      return { v: s };
    }
    case "list": {
      if (!Array.isArray(v) || v.some((x) => typeof x !== "string")) return { err: "tiene que ser una lista de textos" };
      return { v: v.map((x: string) => x.trim()).filter(Boolean) };
    }
    case "secret":
      return { err: "los secretos se guardan con PUT /api/core/secret" };
  }
  return { err: `tipo de campo desconocido "${f.type}"` };
}

const ID_RE = /^[a-z0-9][a-z0-9_-]{0,31}$/;
const slug = (s: string) =>
  s
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]/g, "_")
    .replace(/^_+|_+$/g, "");

/** Como PlugInput.normalize en Go. */
function checkPlug(b: PlugInput, creating: boolean): string | null {
  b.name = (b.name ?? "").trim();
  b.ip = (b.ip ?? "").trim();
  b.device_id = (b.device_id ?? "").trim();
  b.local_key = (b.local_key ?? "").trim();
  if (!b.name) return "falta el nombre";
  if (!b.version) b.version = "3.5";
  if (b.version !== "3.4" && b.version !== "3.5") return "la versión del protocolo tiene que ser 3.4 o 3.5";
  if (b.ip && !/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.test(b.ip)) return "la IP tiene que ser IPv4, por ejemplo 192.0.2.10";
  if (b.local_key && b.local_key.length !== 16) return "la local_key tiene 16 caracteres";
  if (creating) {
    b.id = slug(b.id || b.name);
    if (!b.id) return "el nombre necesita letras o números";
  }
  return null;
}

/** Como Bill.Check en Go. */
function checkBill(b: Bill): string | null {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(b.from ?? "")) return "falta la fecha desde (AAAA-MM-DD)";
  if (!/^\d{4}-\d{2}-\d{2}$/.test(b.to ?? "")) return "falta la fecha hasta (AAAA-MM-DD)";
  if (b.to <= b.from) return "la fecha hasta tiene que ser posterior a la fecha desde";
  if (!b.days || b.days <= 0) b.days = D.daysBetween(b.from, b.to);
  if (b.kwh < 0) return "los kWh no pueden ser negativos";
  if (b.variable.some((v) => v.kwh < 0 || v.price_kwh < 0 || v.days < 0)) return "los tramos del cargo variable no pueden tener valores negativos";
  if (!b.provider) b.provider = String(D.settings.values["billing.provider"] ?? "edenor");
  return null;
}

const sortBills = () => D.bills.sort((a, b) => b.from.localeCompare(a.from));

async function handle(method: string, url: URL, body: unknown): Promise<Response> {
  const p = url.pathname;
  const q = url.searchParams;
  await wait(p === "/api/billing/parse" ? 1100 : 80 + Math.random() * 180);

  // core
  // El idioma lo elige la página (?lang= o Settings → General): el mock dice que es ese.
  if (p === "/api/core/info") return json({ ...D.info, lang: localStorage.getItem("sentinel.lang") === "en" ? "en" : "es" });
  if (p === "/api/core/settings" && method === "GET") {
    D.settings.values["core.language"] = localStorage.getItem("sentinel.lang") === "en" ? "en" : "es";
    return json(D.settings);
  }
  if (p === "/api/core/settings" && method === "PUT") {
    const errors: Record<string, string> = {};
    const ok: Record<string, unknown> = {};
    const fields = new Map<string, Field>(D.settings.sections.flatMap((s) => s.fields.map((f) => [f.key, f] as const)));
    for (const [k, v] of Object.entries(body as Record<string, unknown>)) {
      const f = fields.get(k);
      if (!f) {
        errors[k] = "setting desconocido";
        continue;
      }
      const r = validate(f, v);
      if (r.err) errors[k] = r.err;
      else ok[k] = r.v;
    }
    if (Object.keys(errors).length) return json({ error: "hay campos inválidos", errors }, 400);
    Object.assign(D.settings.values, ok);
    return json(D.settings);
  }
  if (p === "/api/core/secret" && method === "PUT") {
    const b = body as { key?: string; value?: string };
    if (!b?.key) return fail(400, "hace falta {key, value}");
    const f = D.settings.sections.flatMap((s) => s.fields).find((x) => x.key === b.key);
    const allowed = f ? f.type === "secret" : !b.key.startsWith("core.") && D.info.modules.some((m) => b.key!.startsWith(m + "."));
    if (!allowed) return fail(400, "clave de secreto desconocida");
    const set = !!(b.value ?? "").trim();
    D.settings.secrets[b.key] = set;
    return json({ key: b.key, set });
  }
  if (p === "/api/core/storage") {
    const s = D.storage();
    s.used_bytes = Math.round(s.modules.reduce((a, m) => a + m.bytes, 0) + 12 * 1024 ** 2);
    s.file_bytes = s.used_bytes + 20 * 1024 ** 2;
    return json(s);
  }

  // power
  if (p === "/api/power/devices") return json(devices());
  if (p === "/api/power/history") {
    const range = (q.get("range") || "24h") as PowerRange;
    if (!["15m", "24h", "7d", "30d", "12m"].includes(range)) return fail(400, "rango inválido (15m, 24h, 7d, 30d, 12m)");
    const device = q.get("device") ?? "";
    const view = q.get("view") ?? "";
    if (view === "power") return json({ range, device, view, points: powerHistory(device, range) });
    if (view) return fail(400, "view inválido (vacío o power)");
    return json({ range, device, points: history(device, range) });
  }
  if (p === "/api/power/summary") return json(summary());
  if (p === "/api/power/plugs" && method === "GET") return json(D.plugs);
  if (p === "/api/power/plugs" && method === "POST") {
    const b = { ...(body as PlugInput) };
    const err = checkPlug(b, true);
    if (err) return fail(400, err);
    if (D.plugs.some((x) => x.id === b.id)) return fail(400, `ya hay un enchufe con id "${b.id}"`);
    const plug: Plug = { id: b.id!, name: b.name, device_id: b.device_id, ip: b.ip, version: b.version, ...(b.host_id ? { host_id: b.host_id } : {}), has_key: !!b.local_key, state: "no_response", w: 0 };
    D.plugs.push(plug);
    return json(plug, 201);
  }
  let m = p.match(/^\/api\/power\/plugs\/([^/]+)$/);
  if (m) {
    const i = D.plugs.findIndex((x) => x.id === m![1]);
    if (i < 0) return fail(404, "no existe ese enchufe");
    if (method === "DELETE") {
      D.plugs.splice(i, 1);
      return json({ ok: true });
    }
    const b = { ...(body as PlugInput) };
    const err = checkPlug(b, false);
    if (err) return fail(400, err);
    const cur = D.plugs[i];
    D.plugs[i] = { ...cur, name: b.name, device_id: b.device_id, ip: b.ip, version: b.version, host_id: b.host_id || undefined, has_key: cur.has_key || !!b.local_key };
    if (!D.plugs[i].host_id) delete D.plugs[i].host_id;
    return json(D.plugs[i]);
  }

  // billing
  if (p === "/api/billing/bills" && method === "GET") return json(D.bills);
  if (p === "/api/billing/bills" && method === "POST") {
    const b = structuredClone(body as Bill);
    const err = checkBill(b);
    if (err) return fail(400, err);
    const other = D.bills.find((x) => x.from === b.from && x.to === b.to);
    if (other) return fail(409, `ya hay una factura de ese período (id ${other.id}): editala en vez de cargarla de nuevo`);
    b.id = D.nextBillId();
    b.created_at = b.updated_at = Date.now();
    D.bills.push(b);
    sortBills();
    publish("billing.changed", { id: b.id, action: "create" });
    return json({ bill: b, warnings: D.validateBill(b) }, 201);
  }
  m = p.match(/^\/api\/billing\/bills\/([^/]+)$/);
  if (m) {
    const id = Number(m[1]);
    if (!Number.isInteger(id) || id <= 0) return fail(400, "id inválido");
    const i = D.bills.findIndex((x) => x.id === id);
    if (i < 0) return fail(404, "no existe esa factura");
    if (method === "GET") return json({ bill: D.bills[i], warnings: D.validateBill(D.bills[i]) });
    if (method === "DELETE") {
      D.bills.splice(i, 1);
      publish("billing.changed", { id, action: "delete" });
      return new Response(null, { status: 204 });
    }
    const b = structuredClone(body as Bill);
    const err = checkBill(b);
    if (err) return fail(400, err);
    const other = D.bills.find((x) => x.id !== id && x.from === b.from && x.to === b.to);
    if (other) return fail(409, `ya hay otra factura de ese período (id ${other.id})`);
    b.id = id;
    b.created_at = D.bills[i].created_at;
    b.updated_at = Date.now();
    D.bills[i] = b;
    sortBills();
    publish("billing.changed", { id, action: "update" });
    return json({ bill: b, warnings: D.validateBill(b) });
  }
  if (p === "/api/billing/parse") {
    if (!(body instanceof FormData) || !body.get("file")) return fail(400, "falta el archivo (campo file) o pesa más de 20 MB");
    const b = D.parsedBill();
    return json({
      provider: "edenor",
      bill: b,
      warnings: ["no se encontró el segundo vencimiento: revisalo a mano", ...D.validateBill(b)].slice(0, 2),
      confidence: { from: 1, to: 1, kwh: 1, total: 1, taxes_total: 0.5, due_dates: 0 },
    });
  }
  if (p === "/api/billing/tariff") return D.bills.length ? json(D.tariff(measuredPerDay())) : fail(404, "todavía no hay facturas cargadas");
  if (p === "/api/billing/forecast") return D.bills.length ? json(D.forecast(measuredPerDay())) : fail(404, "todavía no hay facturas cargadas");

  // hosts
  if (p === "/api/hosts") return json(D.hosts);
  if (p === "/api/hosts/agents" && method === "GET") return json([...D.agents].sort((a, b) => a.name.localeCompare(b.name)));
  if (p === "/api/hosts/agents" && method === "POST") {
    const b = (body ?? {}) as { id?: string; name?: string; kind?: Agent["kind"] };
    const id = (b.id ?? "").trim().toLowerCase();
    if (!ID_RE.test(id)) return fail(400, "id inválido: minúsculas, números, - y _, hasta 32");
    if (id === "server") return fail(400, '"server" es el id del server mismo');
    if (D.agents.some((a) => a.id === id)) return fail(400, `ya existe un host con id "${id}"`);
    const agent: Agent = { id, name: (b.name ?? "").trim() || id, kind: b.kind ?? "agent", created: Math.round(Date.now() / 1000), last_seen: 0 };
    D.agents.push(agent);
    const token = "snt_" + Array.from(crypto.getRandomValues(new Uint8Array(32)), (x) => x.toString(16).padStart(2, "0")).join("");
    return json({ ...agent, token, ...(agent.kind === "device" ? { device_url: "http://192.0.2.10:8790" } : {}) }, 201);
  }
  m = p.match(/^\/api\/hosts\/agents\/([^/]+)$/);
  if (m && method === "DELETE") {
    const i = D.agents.findIndex((a) => a.id === m![1]);
    if (i < 0) return fail(404, "no existe ese agente");
    D.agents.splice(i, 1);
    const h = D.hosts.findIndex((x) => x.id === m![1]);
    if (h >= 0) D.hosts.splice(h, 1);
    return json({ ok: true });
  }
  if (p === "/api/hosts/eink/firmware" && method === "GET") return json(D.firmware);
  if (p === "/api/hosts/eink/repo" && method === "PUT") return json((D.firmware.repo = body as typeof D.firmware.repo));
  if (p === "/api/hosts/eink/build" && method === "POST") {
    const b = { state: "building" as const, started: Math.round(Date.now() / 1000), log: ["compilando 81dc046 Lista de imágenes", "Compiling .pio/build/c3/src/main.cpp.o"] };
    D.firmware.build = b;
    setTimeout(() => publish("hosts.build.eink", (D.firmware.build = { ...b, state: "done", finished: Math.round(Date.now() / 1000), log: [...b.log, "[SUCCESS] Took 62.10 seconds"] })), 5000);
    return json(b, 202);
  }
  m = p.match(/^\/api\/hosts\/eink\/firmware\/([^/]+)\/install$/);
  if (m && method === "POST") {
    const h = D.hosts.find((x) => x.id === "eink")!;
    const f = D.firmware.items.find((x) => x.id === m![1])!;
    h.update = { version: f.version, firmware: f.id, state: "updating", requested: Math.round(Date.now() / 1000) };
    // Los mismos pasos que internal/hosts/install.go.
    const kb = Math.floor(f.size / 1024);
    const inst: NonNullable<typeof D.firmware.install> = { state: "updating", firmware: f.id, version: f.version, started: h.update.requested, log: [] };
    const step = (ms: number, msg: string, device = false) =>
      setTimeout(() => {
        inst.log.push({ ts: Date.now(), level: "info", msg, device });
        publish("hosts.install.eink", (D.firmware.install = structuredClone(inst)));
      }, ms);
    step(0, `pedido: instalar ${f.version} (${kb} KB)`);
    step(0, `ahora corre ${h.version}: se espera su próximo envío`);
    step(1500, "la placa recibió el pedido");
    step(1600, "la placa empezó a bajar el firmware");
    for (let i = 1; i < 10; i++) step(1600 + i * 300, `bajó ${Math.floor((kb * i) / 10)} de ${kb} KB`);
    step(4600, "descarga completa en 3 s: la placa lo verifica y se reinicia");
    setTimeout(() => {
      h.version = f.version;
      h.device = { ...h.device!, firmware: f.id };
      h.update = { ...h.update!, state: "done" };
      inst.state = "done";
      inst.finished = Math.round(Date.now() / 1000);
    }, 6000);
    step(6010, "arranque (software)", true);
    step(6020, "la placa volvió con el firmware nuevo: instalado");
    step(8000, "firmware nuevo confirmado", true);
    publish("hosts.live.eink", h);
    return json(h, 202);
  }
  m = p.match(/^\/api\/hosts\/([^/]+)\/agent-update$/);
  if (m && method === "POST") {
    // Mismas reglas que internal/hosts/update.go; el mock lo da por hecho a los 12 s.
    const h = D.hosts.find((x) => x.id === m![1]);
    if (!h) return fail(404, "host desconocido");
    if (h.kind === "server") return fail(400, "el server no tiene agente propio: se actualiza con el deploy");
    if (h.update?.state === "updating") return json(h, 202);
    const hint = h.os === "windows" ? '& "$env:ProgramFiles\\Sentinel\\sentinel.exe" agent update (PowerShell como administrador)' : "sudo sentinel agent update";
    if (!h.online) return fail(409, "el host está offline: pedilo cuando vuelva");
    if (h.self_update == null) return fail(409, "este agente es anterior al auto-update: necesita un update manual una vez: " + hint);
    if (!h.self_update) return fail(409, "este agente necesita un update manual una vez: " + hint);
    if (h.version === D.AGENT_LATEST) return fail(409, `ya está en la última versión (${D.AGENT_LATEST})`);
    await wait(250);
    h.update = { version: D.AGENT_LATEST, state: "updating", requested: Math.round(Date.now() / 1000) };
    mockUpdates.add(h.id);
    publish(`hosts.live.${h.id}`, h);
    publish("hosts.agent_update", { id: h.id, name: h.name, version: D.AGENT_LATEST, state: "updating", error: "" });
    return json(h, 202);
  }
  m = p.match(/^\/api\/hosts\/([^/]+)\/ha-package\.yaml$/);
  if (m) {
    // Un package corto con la forma del que arma internal/hosts/ha.go.
    const h = D.hosts.find((x) => x.id === m![1]);
    if (!h) return fail(404, "host desconocido");
    const prefix = q.get("prefix") || h.name;
    const base = (q.get("url") || location.origin).replace(/\/+$/, "");
    const slug = (s: string) => s.toLowerCase().normalize("NFD").replace(/[̀-ͯ']/g, "").replace(/[^a-z0-9]+/g, "_").replace(/^_|_$/g, "");
    const sensor = (name: string, uid: string, tpl: string, extra: string) =>
      `      - name: "${prefix} ${name}" # sensor.${slug(prefix + " " + name)}\n        unique_id: "sentinel_${h.id}_${uid}"\n        value_template: "{{ value_json.${tpl} | default(none) }}"\n${extra}`;
    let y = `# Sentinel (mock) → Home Assistant: ${h.name} (${h.id})\nrest:\n  - resource: "${base}/api/hosts/${h.id}/ha"\n    scan_interval: ${q.get("scan") || 30}\n    timeout: 10\n    sensor:\n`;
    y += sensor("CPU usage", "cpu", "cpu", `        unit_of_measurement: "%"\n        state_class: "measurement"\n`);
    y += sensor("Memory usage", "ram", "ram", `        unit_of_measurement: "%"\n        state_class: "measurement"\n`);
    y += sensor("Uptime", "uptime", "uptime_since", `        device_class: "timestamp"\n`);
    if (q.get("tariff") !== "0")
      y += `  - resource: "${base}/api/billing/tariff"\n    scan_interval: 900\n    timeout: 10\n    sensor:\n      - name: "Sentinel precio del kWh" # sensor.sentinel_precio_del_kwh\n        unique_id: "sentinel_billing_kwh_price"\n        value_template: "{{ (value_json.marginal | default({}, true)).final | default(none) }}"\n        unit_of_measurement: "ARS/kWh"\n        state_class: "measurement"\n`;
    await wait(300);
    return new Response(y, { headers: { "Content-Type": "text/yaml; charset=utf-8" } });
  }
  m = p.match(/^\/api\/hosts\/([^/]+)(\/history)?$/);
  if (m) {
    const h = D.hosts.find((x) => x.id === m![1]);
    if (!h) return fail(404, "host desconocido");
    if (m[2]) {
      const range = (q.get("range") || "24h") as HostRange;
      if (!["1h", "24h", "7d", "30d", "12m"].includes(range)) return fail(400, "rango inválido (1h, 24h, 7d, 30d, 12m)");
      return json(hostHistory(h, range));
    }
    // El último detalle que llegó (puede ser viejo, o nulo si nadie miró el equipo todavía).
    if (h.online && h.kind !== "device" && !lastDetail[h.id]) {
      lastDetail[h.id] = D.detail(h);
      detailTs[h.id] = Math.round(Date.now() / 1000) - 40;
    }
    return json({ host: h, detail: lastDetail[h.id] ?? null, detail_ts: detailTs[h.id] ?? 0, temp_warn: 80 });
  }

  // apps
  if (p === "/api/apps" && method === "GET") {
    const all = q.get("all") === "1" || q.get("all")?.toLowerCase() === "true";
    return json(visibleApps(all));
  }
  m = p.match(/^\/api\/apps\/([^/]+)$/);
  if (m && method === "PUT") {
    const a = D.apps.find((x) => x.id === m![1]);
    if (!a) return fail(404, "No hay ninguna app con ese id.");
    const b = (body ?? {}) as AppOverride;
    const known = ["name", "desc", "icon", "url", "hidden"];
    if (Object.keys(b).some((k) => !known.includes(k))) return fail(400, "El cuerpo tiene que ser JSON con name, desc, icon, url o hidden.");
    const errors: Record<string, string> = {};
    const name = b.name?.trim();
    const desc = b.desc != null ? b.desc.trim().split(/\s+/).filter(Boolean).join(" ") : undefined;
    const icon = b.icon?.trim();
    const link = b.url?.trim();
    if (name != null && name.length > 40) errors.name = "El nombre va en un renglón y con 40 letras como mucho.";
    if (desc != null && desc.split(" ").filter(Boolean).length > 5) errors.desc = "La descripción tiene que tener 5 palabras como mucho.";
    else if (desc != null && desc.length > 60) errors.desc = "La descripción tiene que tener 60 letras como mucho.";
    if (icon && !(icon.includes("://") ? /^https?:\/\/[^/\s]+/.test(icon) : /^[a-z0-9][a-z0-9-]{0,63}$/.test(icon.toLowerCase().replace(/\.(svg|png)$/, ""))))
      errors.icon = "El ícono tiene que ser un slug de dashboard-icons (por ejemplo home-assistant) o una URL http(s) de una imagen.";
    if (link && !/^https?:\/\/[^/\s]+/.test(link)) errors.url = "El link tiene que empezar con http:// o https:// y tener un host.";
    if (Object.keys(errors).length) return json({ error: "Hay campos inválidos.", errors }, 400);
    const o: AppOverride = { ...(a.override ?? {}) };
    if (name != null) o.name = name || undefined;
    if (desc != null) o.desc = desc || undefined;
    if (icon != null) o.icon = icon || undefined;
    if (link != null) o.url = link || undefined;
    if (b.hidden != null) o.hidden = b.hidden || undefined;
    for (const k of Object.keys(o) as (keyof AppOverride)[]) if (o[k] === undefined) delete o[k];
    if (Object.keys(o).length) a.override = o;
    else delete a.override;
    applyOverride(a);
    appsLoop();
    return json(a);
  }
  if (p === "/api/apps/refresh" && method === "POST") return json(visibleApps(q.get("all") === "1"));

  const al = alertsHandle(method, p, q, body, D.settings, () => publish("alerts.active", alertsActive()));
  if (al) return json(al.body, al.status);
  const sec = securityHandle(method, p, q, body, D.settings, publish);
  if (sec) return json(sec.body, sec.status);
  const h = homeHandle(p, q);
  if (h) return json(h.body, h.status);
  const n = await netHandle(method, p, q, body);
  if (n) return json(n.body, n.status);
  // logs
  const logs = { "/api/logs/search": L.search, "/api/logs/histogram": L.histogram, "/api/logs/facets": L.facets }[p];
  if (logs) {
    const r = logs(q);
    return "error" in r ? fail(400, r.error) : json(r);
  }

  return fail(404, `El mock no conoce ${method} ${p}`);
}

export function install() {
  const realFetch = window.fetch.bind(window);
  window.fetch = async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === "string" || input instanceof URL ? String(input) : input.url, location.href);
    if (!url.pathname.startsWith("/api/")) return realFetch(input, init);
    let body: unknown = init?.body;
    if (typeof body === "string") body = JSON.parse(body);
    return handle((init?.method ?? "GET").toUpperCase(), url, body);
  };
  (window as unknown as { EventSource: unknown }).EventSource = MockEventSource;
  (window as unknown as { __sentinelMock: unknown }).__sentinelMock = {
    drop(ms = 6000) {
      downUntil = Date.now() + ms;
      sources.forEach((s) => s.drop());
    },
    upgrade(version = "9.9.9", ms = 2000) {
      D.info.version = version;
      downUntil = Date.now() + ms;
      sources.forEach((s) => s.drop());
    },
  };
  powerLoop();
  hostLoop();
  appsLoop();
  setInterval(powerLoop, 2000);
  setInterval(hostLoop, 3000);
  setInterval(appsLoop, 10_000);
  setInterval(homeLoop, 3000);
  netLoop(publish, watching);
  publish("alerts.active", alertsActive());
  securityLoop(publish, D.settings);
  setInterval(() => publish("alerts.active", alertsActive()), 15_000);
  L.tailLoop(
    () => [...sources].filter((s) => s.readyState === 1).flatMap((s) => s.topics),
    (t, data) => {
      publish(t, data);
      lastEvents.delete(t); // como Bus.Forget: el tail no se repite al conectarse
    },
  );
}

/** Como internal/home: home.states con lo que cambió y home.entity.<id> solo si alguien mira. */
function homeLoop() {
  const changed = homeTick();
  if (watching("home.states")) publish("home.states", { changed, removed: [] });
  for (const e of changed) {
    const topic = `home.entity.${e.id}`;
    if (watching(topic)) publish(topic, homeEntity(e.id));
  }
}
