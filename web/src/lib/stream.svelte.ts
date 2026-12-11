// Una sola conexión SSE (/api/stream?topics=...) para toda la UI. Cada vista se suscribe a
// los topics que usa mientras está abierta; cuando cambia el conjunto, se reconecta con la
// lista nueva (así el server sabe quién mira qué y mide caro solo si hace falta).
//
// Los topics son exactos: el server manda `event: <topic>` y acá se escucha cada nombre.

import type { BusEvent } from "./types";
import { trDeep } from "./i18n";

export type StreamStatus = "connecting" | "live" | "reconnecting";

export const stream = $state({
  status: "connecting" as StreamStatus,
  /** ts (ms) del último evento recibido, según el server. */
  lastTs: 0,
  /** Demora entre que el server publicó el último evento y que llegó (ms). */
  latency: null as number | null,
  /** Desde cuándo está caído (ms), para el texto de la statusline. */
  downSince: 0,
  /** Cuántas veces volvió después de cortarse. El server se reinicia en cada versión nueva:
   *  quien quiera enterarse mira este número (ver lib/app.svelte.ts). */
  restored: 0,
});

type Handler = (e: BusEvent) => void;

const handlers = new Map<string, Set<Handler>>();
const last = new Map<string, BusEvent>();
let es: EventSource | null = null;
let current = "";
let pending = 0;
/** Topics que ya mandaron algo en esta conexión. Al conectarse, el server repite el último
 *  evento de cada topic (puede ser viejo): ese no cuenta para la latencia. */
const seen = new Set<string>();

function dispatch(ev: BusEvent) {
  const prev = last.get(ev.topic);
  if (prev && prev.ts >= ev.ts) return; // repetido al reconectar: ya lo teníamos
  last.set(ev.topic, ev);
  stream.lastTs = Math.max(stream.lastTs, ev.ts);
  if (seen.has(ev.topic)) {
    // Suavizado: la latencia salta mucho de un evento a otro.
    const lat = Math.max(0, Date.now() - ev.ts);
    stream.latency = stream.latency == null ? lat : Math.round(stream.latency * 0.7 + lat * 0.3);
  }
  seen.add(ev.topic);
  handlers.get(ev.topic)?.forEach((h) => h(ev));
}

function onRaw(m: MessageEvent) {
  try {
    const ev = JSON.parse(m.data) as BusEvent;
    if (!ev.topic) ev.topic = m.type;
    // Los textos del server, en el idioma de la página (salvo las líneas de log).
    if (!ev.topic.startsWith("logs.")) ev.data = trDeep(ev.data);
    dispatch(ev);
  } catch {
    /* evento roto: se ignora */
  }
}

function connect() {
  const topics = [...handlers.keys()].sort().join(",");
  if (topics === current && es) return;
  es?.close();
  es = null;
  current = topics;
  seen.clear();
  if (!topics) return;
  if (stream.status === "live") stream.status = "connecting";
  es = new EventSource(`/api/stream?topics=${encodeURIComponent(topics)}`);
  es.onopen = () => {
    if (stream.status === "reconnecting") stream.restored++;
    stream.status = "live";
    stream.downSince = 0;
  };
  es.onerror = () => {
    // EventSource reintenta solo; si se cerró del todo, reintentamos nosotros.
    if (stream.status !== "reconnecting") stream.downSince = Date.now();
    stream.status = "reconnecting";
    if (es?.readyState === EventSource.CLOSED) {
      current = "";
      setTimeout(connect, 3000);
    }
  };
  es.onmessage = onRaw;
  for (const t of handlers.keys()) es.addEventListener(t, onRaw as EventListener);
}

function schedule() {
  clearTimeout(pending);
  pending = window.setTimeout(connect, 40);
}

/** Escucha un topic. Devuelve la función para dejar de escuchar (sirve como cleanup de $effect). */
export function subscribe<T = unknown>(topic: string, fn: (data: T, ev: BusEvent<T>) => void): () => void {
  let set = handlers.get(topic);
  const isNew = !set;
  if (!set) handlers.set(topic, (set = new Set()));
  const h: Handler = (e) => fn(e.data as T, e as BusEvent<T>);
  set.add(h);
  const prev = last.get(topic);
  if (prev) queueMicrotask(() => h(prev));
  if (isNew) schedule();
  return () => {
    set!.delete(h);
    if (set!.size === 0) {
      handlers.delete(topic);
      schedule();
    }
  };
}
