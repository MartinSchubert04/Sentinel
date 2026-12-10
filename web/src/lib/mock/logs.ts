// Mock de la sección Logs: líneas inventadas de los últimos 3 días y una versión chica del
// parser de búsqueda de internal/logs/query.go (mismas claves, mismos mensajes de error).
// Nombres e IPs de mentira (192.0.2.x): el repo es público.
import type { LogFacet, LogFacets, LogHistogram, LogLevel, LogLine, LogSearch, LogTailEvent } from "../types";

const LEVELS: LogLevel[] = ["debug", "info", "notice", "warn", "error", "crit"];
const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

// ---------- datos ----------

type Gen = { host: string; source: string; unit: string; w: number; msgs: [LogLevel, string][] };

const GENS: Gen[] = [
  { host: "server", source: "docker", unit: "homeassistant", w: 8, msgs: [
    ["info", "2026-12-10 10:00:01.120 INFO (MainThread) [homeassistant.components.automation] Automatización «Luz del pasillo» disparada"],
    ["warn", "2026-12-10 10:00:02.512 WARNING (MainThread) [homeassistant.components.mqtt] Mensaje sin entidad en zigbee2mqtt/sensor_cocina"],
    ["error", "2026-12-10 10:00:03.001 ERROR (MainThread) [homeassistant.components.tuya] Error doing job: Task exception was never retrieved"],
    ["info", "2026-12-10 10:00:04.888 INFO (Recorder) [homeassistant.components.recorder] Purga terminada en 1.2 s"],
  ] },
  { host: "server", source: "docker", unit: "frigate", w: 10, msgs: [
    ["info", "frigate.video INFO : patio: detectado persona (score 0.82)"],
    ["warn", "frigate.watchdog WARNING : cochera: sin frames hace 20 s, reiniciando ffmpeg"],
    ["error", "frigate.video ERROR : cochera: ffmpeg terminó con código 1"],
    ["info", "frigate.record INFO : grabación guardada: patio 2026-12-10 10:00:00 (31 s)"],
  ] },
  { host: "server", source: "docker", unit: "mosquitto", w: 5, msgs: [
    ["info", "New connection from 192.0.2.31:51234 on port 1883."],
    ["info", "Client zigbee2mqtt disconnected."],
    ["warn", "Client esp-living has exceeded timeout, disconnecting."],
  ] },
  { host: "server", source: "docker", unit: "adguard", w: 4, msgs: [
    ["info", "[info] dnsproxy: upstream https://dns.example/dns-query respondió en 34 ms"],
    ["warn", "[error] dnsproxy: exchange failed upstream=192.0.2.53:53 err=i/o timeout"],
  ] },
  { host: "server", source: "journald", unit: "docker.service", w: 2, msgs: [
    ["info", "Container frigate: health check ok"],
    ["warn", "Health check for container cochera-cam failed: timeout"],
  ] },
  { host: "server", source: "journald", unit: "ssh.service", w: 2, msgs: [
    ["info", "Accepted publickey for usuario from 192.0.2.40 port 50322 ssh2"],
    ["notice", "Disconnected from user usuario 192.0.2.40 port 50322"],
  ] },
  { host: "server", source: "journald", unit: "kernel", w: 1, msgs: [
    ["warn", "nvme0n1: I/O 312 QID 4 timeout, completion polled"],
    ["info", "r8169 0000:03:00.0 enp3s0: Link is Up - 1Gbps/Full"],
  ] },
  { host: "server", source: "sentinel", unit: "power", w: 2, msgs: [
    ["info", "enchufe conectado"],
    ["warn", "el enchufe no responde"],
  ] },
  { host: "server", source: "sentinel", unit: "hosts", w: 1, msgs: [["info", "agente conectado"]] },
  { host: "hub", source: "journald", unit: "touchkio.service", w: 3, msgs: [
    ["info", "Página cargada: http://192.0.2.10:8123/kiosco"],
    ["warn", "GPU process isn't usable. Goodbye."],
  ] },
  { host: "hub", source: "docker", unit: "zigbee2mqtt", w: 5, msgs: [
    ["info", "Zigbee2MQTT:info  MQTT publish: topic 'zigbee2mqtt/sensor_cocina', payload '{\"temperature\":22.4}'"],
    ["error", "Zigbee2MQTT:error Publish 'set' 'state' to 'enchufe_tele' failed: 'Error: Timeout'"],
    ["debug", "Zigbee2MQTT:debug Received Zigbee message from 'sensor_cocina', type 'attributeReport'"],
  ] },
  // Salidas multilínea de un container de Node, ya juntadas por el server (internal/logs/multiline.go).
  { host: "server", source: "docker", unit: "postulador", w: 2, msgs: [
    ["error", "Error: connect ECONNREFUSED 192.0.2.5:5432\n    at TCPConnectWrap.afterConnect [as oncomplete] (node:net:1555:16)\n    at Pool.connect (/app/node_modules/pg-pool/index.js:45:11)\n    at async main (/app/src/index.js:12:3)"],
    ["info", "err: {\n  \"message\": \"fetch failed\",\n  \"stack\": [\n    \"TypeError: fetch failed\",\n    \"    at node:internal/deps/undici/undici:13502:13\"\n  ]\n}"],
    ["info", "postulación enviada: 3 avisos nuevos"],
  ] },
  { host: "hub", source: "journald", unit: "NetworkManager.service", w: 1, msgs: [["info", "device (wlan0): state change: activated -> deactivating"]] },
  { host: "main", source: "journald", unit: "sentinel-agent.service", w: 1, msgs: [
    ["info", "agente main: empujando a https://sentinel.example.ts.net cada 10s"],
    ["crit", "push: el server rechazó el token (401/403)"],
  ] },
];

let nextSeq = 0;
const lines: LogLine[] = [];

function makeLine(ts: number, rnd: () => number): LogLine {
  let x = rnd() * GENS.reduce((a, g) => a + g.w, 0);
  const g = GENS.find((g) => (x -= g.w) < 0) ?? GENS[0];
  const [level, msg] = g.msgs[Math.floor(rnd() * g.msgs.length)];
  const l: LogLine = { id: ts * 1024 + (LEVELS.indexOf(level) << 7) + (nextSeq++ % 128), ts, host: g.host, source: g.source, unit: g.unit, level, msg };
  if (g.source === "docker") l.fields = { image: `example/${g.unit}:latest`, ...(level === "error" ? { stream: "stderr" } : {}) };
  if (g.source === "journald") l.fields = { pid: String(1000 + Math.floor(rnd() * 9000)), identifier: g.unit.replace(/\.service$/, "") };
  if (rnd() < 0.06) {
    l.repeat = 2 + Math.floor(rnd() * 40);
    l.last_ts = ts + 50_000;
  }
  return l;
}

function seed() {
  let s = 7;
  const rnd = () => ((s = (s * 16807) % 2147483647) - 1) / 2147483646;
  const now = Date.now();
  // Más tráfico de día, un pico de errores de frigate hace 5 horas.
  for (let t = now - 3 * DAY; t < now; ) {
    const h = new Date(t).getHours();
    t += (h >= 8 && h < 24 ? 40_000 : 110_000) * (0.3 + rnd());
    lines.push(makeLine(Math.round(t), rnd));
    if (Math.abs(t - (now - 5 * HOUR)) < 20 * MIN && rnd() < 0.7)
      lines.push({ ...makeLine(Math.round(t + 100), rnd), host: "server", source: "docker", unit: "frigate", level: "error", msg: "frigate.video ERROR : cochera: ffmpeg terminó con código 1", id: Math.round(t + 100) * 1024 + (4 << 7) + (nextSeq++ % 128) });
  }
  lines.sort((a, b) => a.id - b.id);
}
seed();

// ---------- búsqueda ----------

interface Q {
  terms: { text: string; neg: boolean; prefix: boolean }[];
  sets: Record<"host" | "source" | "unit", { in: string[]; out: string[] }>;
  levels: Set<LogLevel> | null;
  since: number;
}

class SyntaxError extends Error {}

function levelMask(v: string): LogLevel[] {
  const m = v.match(/^(>=|<=|>|<|=)?(.*)$/)!;
  const alias: Record<string, LogLevel> = { warning: "warn", err: "error", critical: "crit", fatal: "crit", trace: "debug" };
  const name = (alias[m[2].toLowerCase()] ?? m[2].toLowerCase()) as LogLevel;
  const n = LEVELS.indexOf(name);
  if (n < 0) throw new SyntaxError(`nivel desconocido "${m[2]}": usá debug, info, notice, warn, error o crit`);
  const op = m[1] ?? "=";
  const out = LEVELS.filter((_, i) => (op === ">=" ? i >= n : op === ">" ? i > n : op === "<=" ? i <= n : op === "<" ? i < n : i === n));
  if (!out.length) throw new SyntaxError(`level:${v} no deja pasar ningún nivel`);
  return out;
}

function parse(q: string): Q {
  const out: Q = { terms: [], sets: { host: { in: [], out: [] }, source: { in: [], out: [] }, unit: { in: [], out: [] } }, levels: null, since: 0 };
  if ((q.match(/"/g)?.length ?? 0) % 2) throw new SyntaxError(`faltan cerrar las comillas que abren en «${q.slice(q.lastIndexOf('"'), q.lastIndexOf('"') + 20)}»`);
  const neglv = new Set<LogLevel>();
  for (const raw of q.match(/-?(?:[a-zA-Z]+:)?"[^"]*"|\S+/g) ?? []) {
    const neg = raw.startsWith("-") && raw.length > 1;
    const tok = neg ? raw.slice(1) : raw;
    const kv = tok.match(/^([a-zA-Z]+):(.*)$/);
    if (kv && !tok.includes("://")) {
      const key = kv[1].toLowerCase();
      const val = kv[2].replace(/^"|"$/g, "");
      if (!["host", "source", "unit", "level", "since"].includes(key)) {
        if (!val) {
          out.terms.push({ text: tok, neg, prefix: false });
          continue;
        }
        throw new SyntaxError(`filtro desconocido "${key}:": los filtros son host, source, unit, level y since. Para buscar el texto, ponelo entre comillas`);
      }
      if (!val) throw new SyntaxError(`falta el valor después de "${key}:"`);
      if (key === "level") {
        const lv = val.split("|").flatMap(levelMask);
        if (neg) lv.forEach((l) => neglv.add(l));
        else out.levels = new Set([...(out.levels ?? []), ...lv]);
      } else if (key === "since") {
        const m = val.match(/^(\d+(?:\.\d+)?)([smhdw])$/i);
        if (!m) throw new SyntaxError(`since:${val} no es una duración: usá un número y s, m, h, d o w (since:15m, since:1h, since:7d)`);
        out.since = Number(m[1]) * { s: 1e3, m: MIN, h: HOUR, d: DAY, w: 7 * DAY }[m[2].toLowerCase() as "s"];
      } else {
        const vals = val.split("|").map((v) => (key === "unit" ? v : v.toLowerCase()));
        out.sets[key as "host"][neg ? "out" : "in"].push(...vals);
      }
      continue;
    }
    const text = tok.replace(/^"|"$/g, "");
    if (/[\p{L}\p{N}]/u.test(text)) out.terms.push({ text: text.replace(/\*$/, "").toLowerCase(), neg, prefix: text.endsWith("*") });
  }
  if (neglv.size) {
    out.levels = new Set([...(out.levels ?? LEVELS)].filter((l) => !neglv.has(l)));
    if (!out.levels.size) throw new SyntaxError("los filtros de nivel no dejan pasar ningún nivel");
  }
  return out;
}

const fold = (s: string) => s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
const glob = (p: string, v: string) => new RegExp("^" + p.replace(/[.+^${}()|[\]\\?]/g, "\\$&").replace(/\*/g, ".*") + "$").test(v);
const unitOK = (p: string, u: string) => glob(p, u) || (!/[*.]/.test(p) && u === p + ".service");

function setOK(s: { in: string[]; out: string[] }, v: string, unit = false) {
  const eq = (p: string) => (unit ? unitOK(p, v) : p === v);
  return !s.out.some(eq) && (!s.in.length || s.in.some(eq));
}

function metaOK(q: Q, l: LogLine, skip = "") {
  return (
    (skip === "host" || setOK(q.sets.host, l.host)) &&
    (skip === "source" || setOK(q.sets.source, l.source)) &&
    (skip === "unit" || setOK(q.sets.unit, l.unit, true)) &&
    (skip === "level" || !q.levels || q.levels.has(l.level))
  );
}

function textOK(q: Q, l: LogLine) {
  if (!q.terms.length) return true;
  const hay = fold(l.msg + " " + l.unit);
  return q.terms.every((t) => hay.includes(fold(t.text)) !== t.neg);
}

/** Devuelve [Q, from, to] o un error de sintaxis como el backend (400). */
function prepare(params: URLSearchParams): { q: Q; from: number; to: number } | { error: string } {
  try {
    const q = parse(params.get("q") ?? "");
    const to = Number(params.get("to")) || Date.now();
    let from = Number(params.get("from")) || to - DAY;
    if (q.since) from = Math.max(from, to - q.since);
    return { q, from, to };
  } catch (e) {
    return { error: (e as Error).message };
  }
}

const inRange = (l: LogLine, from: number, to: number) => l.ts >= from && l.ts <= to;

export function search(params: URLSearchParams): LogSearch | { error: string } {
  const p = prepare(params);
  if ("error" in p) return p;
  const limit = Math.min(Number(params.get("limit")) || 200, 1000);
  const before = Number(params.get("before")) || Infinity;
  const all = lines.filter((l) => inRange(l, p.from, p.to) && metaOK(p.q, l) && textOK(p.q, l));
  const page: LogLine[] = [];
  for (let i = all.length - 1; i >= 0 && page.length < limit; i--) if (all[i].id < before) page.push(all[i]);
  const tq = (params.get("q") ?? "").trim();
  const b64 = btoa(String.fromCharCode(...new TextEncoder().encode(tq))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  return {
    lines: structuredClone(page),
    next: page.length === limit ? page[page.length - 1].id : null,
    total: all.length,
    took_ms: 3,
    from: p.from,
    to: p.to,
    tail: `logs.tail.${b64}.`,
  };
}

const STEPS = [10e3, 30e3, MIN, 5 * MIN, 10 * MIN, 15 * MIN, 30 * MIN, HOUR, 3 * HOUR, 6 * HOUR, 12 * HOUR, DAY];

export function histogram(params: URLSearchParams): LogHistogram | { error: string } {
  const p = prepare(params);
  if ("error" in p) return p;
  const step = STEPS.find((s) => (p.to - p.from) / s <= 120) ?? DAY;
  const off = -new Date().getTimezoneOffset() * MIN;
  const first = Math.floor((p.from + off) / step) * step - off;
  const n = Math.floor((p.to - first) / step) + 1;
  const oldest = lines[0]?.ts ?? Infinity;
  const points = Array.from({ length: n }, (_, i) => ({ t: first + i * step, n: first + (i + 1) * step > oldest ? [0, 0, 0, 0, 0, 0] : null }));
  for (const l of lines) {
    if (!inRange(l, p.from, p.to) || !metaOK(p.q, l) || !textOK(p.q, l)) continue;
    const pt = points[Math.floor((l.ts - first) / step)];
    if (pt?.n) pt.n[LEVELS.indexOf(l.level)]++;
  }
  return { from: p.from, to: p.to, step, levels: LEVELS, points, took_ms: 2 };
}

export function facets(params: URLSearchParams): LogFacets | { error: string } {
  const p = prepare(params);
  if ("error" in p) return p;
  const count = (key: "host" | "source" | "unit" | "level") => {
    const m = new Map<string, number>();
    for (const l of lines) if (inRange(l, p.from, p.to) && textOK(p.q, l) && metaOK(p.q, l, key)) m.set(l[key], (m.get(l[key]) ?? 0) + 1);
    const out: LogFacet[] = [...m].map(([value, n]) => ({ value, n }));
    return key === "level" ? out.sort((a, b) => LEVELS.indexOf(a.value as LogLevel) - LEVELS.indexOf(b.value as LogLevel)) : out.sort((a, b) => b.n - a.n || a.value.localeCompare(b.value));
  };
  const total = lines.filter((l) => inRange(l, p.from, p.to) && textOK(p.q, l) && metaOK(p.q, l)).length;
  return { hosts: count("host"), sources: count("source"), units: count("unit"), levels: count("level"), total, dropped: { rate: { hub: 120 }, queue: 0 }, took_ms: 4 };
}

// ---------- tail ----------

/** Cada pocos segundos aparecen líneas nuevas; se mandan a los logs.tail.<filtro>. que alguien mira. */
export function tailLoop(topics: () => string[], publish: (topic: string, data: LogTailEvent) => void) {
  let s = 99;
  const rnd = () => ((s = (s * 16807) % 2147483647) - 1) / 2147483646;
  setInterval(() => {
    const fresh: LogLine[] = [];
    for (let i = 0, n = Math.floor(rnd() * 4); i < n; i++) {
      const l = makeLine(Date.now() - Math.floor(rnd() * 500), rnd);
      delete l.repeat;
      delete l.last_ts;
      fresh.push(l);
    }
    fresh.sort((a, b) => a.id - b.id);
    lines.push(...fresh);
    for (const t of topics()) {
      if (!t.startsWith("logs.tail.") || !t.endsWith(".")) continue;
      let q: Q;
      try {
        const b64 = t.slice(10, -1).replace(/-/g, "+").replace(/_/g, "/");
        q = parse(new TextDecoder().decode(Uint8Array.from(atob(b64), (c) => c.charCodeAt(0))));
      } catch {
        continue;
      }
      const match = fresh.filter((l) => metaOK(q, l) && textOK(q, l));
      if (match.length) publish(t, { lines: structuredClone(match) });
    }
  }, 1500);
}
