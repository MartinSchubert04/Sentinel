// Formatos de números, unidades y fechas, según el idioma (lib/i18n): es-AR (coma decimal,
// punto de miles) o en-US.
import { tr, locale } from "./i18n";

const nf = (min: number, max: number) => new Intl.NumberFormat(locale, { minimumFractionDigits: min, maximumFractionDigits: max });
const n0 = nf(0, 0);
const n1 = nf(0, 1);
const n1f = nf(1, 1);
const n2 = nf(0, 2);
const n2f = nf(2, 2);

export const num = (v: number, dec = 0) => (dec === 0 ? n0 : dec === 1 ? n1 : n2).format(v);
export const fixed = (v: number, dec: 1 | 2) => (dec === 1 ? n1f : n2f).format(v);

/** Valor y unidad por separado, para pintar la unidad tenue. */
export interface Parts {
  v: string;
  u: string;
}

export const join = (p: Parts) => (p.u ? `${p.v} ${p.u}` : p.v);

export function watts(w: number | null | undefined): Parts {
  if (w == null || !isFinite(w)) return { v: "—", u: "" };
  if (Math.abs(w) >= 10000) return { v: n1f.format(w / 1000), u: "kW" };
  if (Math.abs(w) >= 100) return { v: n0.format(w), u: "W" };
  return { v: n1.format(w), u: "W" };
}

export function kwh(v: number | null | undefined): Parts {
  if (v == null || !isFinite(v)) return { v: "—", u: "" };
  if (Math.abs(v) >= 1000) return { v: n0.format(v), u: "kWh" };
  if (Math.abs(v) >= 100) return { v: n1.format(v), u: "kWh" };
  return { v: n2.format(v), u: "kWh" };
}

let currency = "ARS";
export const setCurrency = (c: string | undefined) => c && (currency = c);

/** Plata: sin centavos desde $ 1.000. Devuelve el símbolo como unidad (adelante). */
export function money(v: number | null | undefined): Parts {
  if (v == null || !isFinite(v)) return { v: "—", u: "" };
  const f = new Intl.NumberFormat(locale, {
    style: "currency",
    currency,
    currencyDisplay: "narrowSymbol",
    minimumFractionDigits: Math.abs(v) >= 1000 ? 0 : 2,
    maximumFractionDigits: Math.abs(v) >= 1000 ? 0 : 2,
  });
  const parts = f.formatToParts(v);
  const u = parts.find((p) => p.type === "currency")?.value ?? "$";
  // El signo va antes del símbolo y con el menos tipográfico: "−$ 1.807", no "$ -1.807".
  const val = parts
    .filter((p) => p.type !== "currency" && p.type !== "literal" && p.type !== "minusSign")
    .map((p) => p.value)
    .join("");
  return { v: val, u: v < 0 ? `−${u}` : u };
}
export const moneyText = (v: number | null | undefined) => {
  const p = money(v);
  // Espacio que no corta: "$" y el número quedan en el mismo renglón.
  return p.u ? `${p.u}\u00a0${p.v}` : p.v;
};

/** Precio por kWh: siempre con centavos. */
export function price(v: number | null | undefined): string {
  if (v == null || !isFinite(v)) return "—";
  return new Intl.NumberFormat(locale, { style: "currency", currency, currencyDisplay: "narrowSymbol", minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(v).replace(/^-\s*/, "−");
}

const UNITS = ["B", "KB", "MB", "GB", "TB", "PB"];
export function bytes(b: number | null | undefined, dec = 1): Parts {
  if (b == null || !isFinite(b)) return { v: "—", u: "" };
  let i = 0;
  let v = b;
  while (Math.abs(v) >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  return { v: i === 0 ? n0.format(v) : nf(0, v >= 100 ? 0 : dec).format(v), u: UNITS[i] };
}
export const bytesText = (b: number | null | undefined, dec = 1) => join(bytes(b, dec));

export function rate(bps: number | null | undefined): Parts {
  const p = bytes(bps);
  return p.u ? { v: p.v, u: `${p.u}/s` } : p;
}
export const rateText = (b: number | null | undefined) => join(rate(b));

export function pct(v: number | null | undefined, dec = 0): Parts {
  if (v == null || !isFinite(v)) return { v: "—", u: "" };
  return { v: (dec ? n1f : n0).format(v), u: "%" };
}
export const pctText = (v: number | null | undefined, dec = 0) => join(pct(v, dec));

export function temp(c: number | null | undefined): Parts {
  if (c == null || !isFinite(c)) return { v: "—", u: "" };
  return { v: n0.format(c), u: "°C" };
}

/** epoch en ms (si viene en segundos lo pasa a ms). */
export const toMs = (t: number) => (t < 1e12 ? t * 1000 : t);

export function ago(ts: number | null | undefined, now = Date.now()): string {
  if (!ts) return tr("nunca");
  const s = Math.max(0, Math.round((now - toMs(ts)) / 1000));
  if (s < 5) return tr("recién");
  if (s < 60) return tr("hace {0} s", s);
  const m = Math.round(s / 60);
  if (m < 60) return tr("hace {0} min", m);
  const h = Math.round(m / 60);
  if (h < 48) return tr("hace {0} h", h);
  return tr("hace {0} días", Math.round(h / 24));
}

/** Como ago, para columnas angostas: "12s", "4m", "6h", "3d" (como mucho 3 caracteres hasta 99 días). */
export function agoShort(ts: number | null | undefined, now = Date.now()): string {
  if (!ts) return "—";
  const s = Math.max(0, Math.round((now - toMs(ts)) / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h}h`;
  return `${Math.round(h / 24)}d`;
}

export function duration(sec: number | null | undefined): string {
  if (sec == null || !isFinite(sec)) return "—";
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (d) return `${d} d ${h} h`;
  if (h) return `${h} h ${m} min`;
  return `${m} min`;
}

const tf = new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
const hm = new Intl.DateTimeFormat(locale, { hour: "2-digit", minute: "2-digit", hour12: false });
const df = new Intl.DateTimeFormat(locale, { day: "numeric", month: "short" });
const dfy = new Intl.DateTimeFormat(locale, { day: "numeric", month: "short", year: "numeric" });
const mf = new Intl.DateTimeFormat(locale, { month: "short", year: "2-digit" });
const mo = new Intl.DateTimeFormat(locale, { month: "short" });

export const clock = (ts: number) => tf.format(toMs(ts));
export const hourMin = (ts: number) => hm.format(toMs(ts));
export const day = (ts: number) => df.format(toMs(ts)).replace(".", "");
export const dayYear = (ts: number) => dfy.format(toMs(ts)).replace(".", "");
export const month = (ts: number) => mf.format(toMs(ts)).replace(".", "");
/** Solo el mes ("oct"); en enero, con el año ("ene 27") para que se vea el cambio. */
export const monthShort = (ts: number) => {
  const d = new Date(toMs(ts));
  return d.getMonth() === 0 ? month(ts) : mo.format(d).replace(".", "");
};

/** "AAAA-MM-DD" a fecha local (sin correrse por zona horaria). */
export function isoDate(s: string): number {
  const [y, m, d] = s.split("-").map(Number);
  return new Date(y, (m || 1) - 1, d || 1).getTime();
}
export const isoDay = (s: string) => (s ? dayYear(isoDate(s)) : "—");

/** Momento de un punto de /api/power/history: `t` (epoch) o `l` (AAAA-MM-DD o AAAA-MM, hora local). */
export function pointMs(p: { t?: number; l?: string }): number {
  if (p.t) return toMs(p.t);
  if (!p.l) return 0;
  const [y, m, d] = p.l.split("-").map(Number);
  return new Date(y, (m || 1) - 1, d || 1).getTime();
}

/** El modelo de la CPU sin lo que sobra: "Intel(R) Core(TM) i5-10400F CPU @ 2.90GHz" →
 *  "i5-10400F", "AMD Ryzen 7 5800X 8-Core Processor" → "Ryzen 7 5800X",
 *  "ARMv8 Processor rev 1 (v8l)" → "ARMv8". El nombre completo va en el tooltip. */
export function shortCpu(name: string): string {
  const s = name
    .replace(/\((R|TM|tm|r)\)|[®™]/g, "")
    .replace(/@.*$/, "")
    .replace(/\b\d+(st|nd|rd|th) Gen\b/gi, "")
    .replace(/\bwith Radeon.*$|\bw\/ Radeon.*$/i, "")
    .replace(/\b\d+-Core\b/gi, "")
    .replace(/\bProcessor\b.*$/i, "")
    .replace(/\b(CPU|APU)\b/g, "")
    .replace(/^\s*(Intel|AMD|Apple|Qualcomm|Broadcom)\b/i, "")
    .replace(/\bCore\b(?=\s+(i\d|Ultra)\b)/, "")
    // En una Raspberry Pi el "nombre de la CPU" es la placa: "Raspberry Pi 5 Model B Rev 1.1".
    .replace(/^(Raspberry Pi \S+)\s+Model\b.*$/i, "$1")
    .replace(/\s+/g, " ")
    .trim();
  return s || name.trim();
}

/** Id a partir de un nombre: "PC del escritorio" → "pc-del-escritorio". */
export const slugId = (name: string) =>
  name
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "")
    .slice(0, 32);
