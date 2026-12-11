// Idioma de la interfaz. Los textos se escriben en castellano en el código y tr() los
// traduce con i18n/en.json cuando el idioma es inglés: tr("Hola {0}", nombre).
//
// El idioma es un setting del server (core.language), así las notificaciones salen en el
// mismo. Esta página guarda una copia en localStorage para saberlo antes de pedir nada; si
// el server dice otro (lo cambiaron desde otro navegador), syncLang recarga. Cambiar de
// idioma recarga la página: los textos se resuelven una vez, al cargar cada módulo.
//
// Los textos que manda el server (ayudas de Settings, alertas, hallazgos, errores) se
// traducen al llegar con trApi/trDeep e i18n/api-en.json: cada clave es el texto exacto o un
// formato de Go (%s, %d, %.1f…) que se compara como patrón.

export type Lang = "es" | "en";
export const LANGS: Lang[] = ["es", "en"];
const KEY = "sentinel.lang";

function initial(): Lang {
  // En el mock, ?lang=en elige el idioma sin pasar por Settings (para las capturas).
  if (import.meta.env.MODE === "mock" || import.meta.env.VITE_MOCK === "1") {
    const q = new URLSearchParams(location.search).get("lang");
    if (q === "es" || q === "en") {
      localStorage.setItem(KEY, q);
      return q;
    }
  }
  return localStorage.getItem(KEY) === "en" ? "en" : "es";
}

export const lang: Lang = initial();
/** Para Intl (números y fechas). */
export const locale = lang === "en" ? "en-US" : "es-AR";

let ui: Record<string, string> = {};
let api: Record<string, string> = {};
if (lang === "en") {
  // Solo se bajan en inglés: en castellano no pesan nada.
  const [u, a] = await Promise.all([import("./i18n/en.json"), import("./i18n/api-en.json")]);
  ui = u.default as Record<string, string>;
  api = a.default as Record<string, string>;
  // Textos que solo inventa el mock (no salen del server): aparte, para no ensuciar el catálogo.
  if (import.meta.env.MODE === "mock" || import.meta.env.VITE_MOCK === "1") {
    api = { ...api, ...((await import("./mock/en.json")).default as Record<string, string>) };
  }
}

function fill(s: string, args: unknown[]): string {
  return args.length ? s.replace(/\{(\d+)\}/g, (m, i) => (+i < args.length ? String(args[+i]) : m)) : s;
}

/** El texto en el idioma de la página, con {0}, {1}… reemplazados por args. */
export function tr(key: string, ...args: unknown[]): string {
  return fill(ui[key] ?? key, args);
}

/** Cambia el idioma de esta página y recarga. El setting del server se guarda aparte. */
export function setLang(l: Lang) {
  if (l === lang) return;
  localStorage.setItem(KEY, l);
  location.reload();
}

/** Se llama con el idioma que informa el server: si no es el de esta página, recarga. */
export function syncLang(server: string | undefined) {
  if ((server === "es" || server === "en") && server !== lang) setLang(server);
}

// ---------- textos del server ----------

interface Pattern {
  re: RegExp;
  /** Literal más largo de la clave: si no está en el texto, ni se prueba la regex. */
  lit: string;
  en: string;
}
let patterns: Pattern[] | null = null;

// Verbos de fmt de Go (%s, %d, %.1f, %q, %w, %[2]s…). Sin el flag de espacio: "10 % de" no es un verbo.
const VERB = /%(\[\d+\])?[-+#0]*\d*(\.\d+)?[sdvqfgxw]|%%/g;

function escapeRe(s: string) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function compile(): Pattern[] {
  const out: Pattern[] = [];
  for (const [k, en] of Object.entries(api)) {
    if (!/%(\[\d+\])?[-+#0\d.]*[sdvqfgxw]/.test(k)) continue;
    let re = "";
    let pos = 0;
    let lit = "";
    for (const m of k.matchAll(VERB)) {
      const piece = k.slice(pos, m.index);
      if (piece.length > lit.length) lit = piece;
      re += escapeRe(piece);
      if (m[0] === "%%") re += "%";
      else if (/[dx]$/.test(m[0])) re += "(-?[\\d.,]+)";
      else if (/[fg]$/.test(m[0])) re += "(-?[\\d.,]+)";
      else re += "(.+?)";
      pos = m.index! + m[0].length;
    }
    const tail = k.slice(pos);
    if (tail.length > lit.length) lit = tail;
    re += escapeRe(tail);
    // Sin al menos una palabra fija, el patrón agarraría cualquier cosa.
    if (!/[A-Za-zÁÉÍÓÚáéíóúñ]{3,}/.test(lit)) continue;
    out.push({ re: new RegExp(`^${re}$`, "s"), lit, en });
  }
  // Los más largos primero: son los más específicos.
  return out.sort((a, b) => b.lit.length - a.lit.length);
}

/** Pone los valores capturados en el formato en inglés (que puede usar %[2]s para reordenar). */
function format(en: string, vals: string[]): string {
  let next = 0;
  return en.replace(VERB, (v, idx) => {
    if (v === "%%") return "%";
    const i = idx ? +idx.slice(1, -1) - 1 : next;
    next = i + 1;
    return trApi(vals[i] ?? "");
  });
}

/** Un texto del server en el idioma de la página. */
export function trApi(s: string): string {
  if (lang !== "en" || !s) return s;
  const hit = api[s];
  if (hit !== undefined) return hit;
  if (s.length < 6 || !/\s/.test(s)) return s;
  patterns ??= compile();
  for (const p of patterns) {
    if (!s.includes(p.lit)) continue;
    const m = p.re.exec(s);
    if (m) return format(p.en, m.slice(1));
  }
  return s;
}

/** Traduce todos los strings de una respuesta del server (las claves de los objetos no). */
export function trDeep<T>(v: T): T {
  if (lang !== "en") return v;
  return walk(v) as T;
}
function walk(v: unknown): unknown {
  if (typeof v === "string") return trApi(v);
  if (Array.isArray(v)) {
    for (let i = 0; i < v.length; i++) v[i] = walk(v[i]);
    return v;
  }
  if (v && typeof v === "object") {
    const o = v as Record<string, unknown>;
    for (const k of Object.keys(o)) o[k] = walk(o[k]);
  }
  return v;
}
