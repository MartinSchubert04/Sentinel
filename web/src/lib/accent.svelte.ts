// Color de acento: se elige en Settings → Theme y se guarda en este navegador
// (localStorage), como el tema. "Blanco" (el default) es el blanco de cada tema
// (--accent-white en themes.css); los demás pisan --accent y --accent-ink en <html>, así
// sirven con cualquier tema. Las derivadas (hover, muted, anillo de foco) salen de
// --accent en themes.css, solas.
import { tr } from "./i18n";

export interface AccentPreset {
  id: string;
  name: string;
  /** null: el blanco del tema. */
  hex: string | null;
}

export const ACCENTS: AccentPreset[] = [
  { id: "white", name: tr("Blanco"), hex: null },
  { id: "mint", name: tr("Menta"), hex: "#6ee7b7" },
  { id: "blue", name: tr("Azul"), hex: "#7aa2f7" },
  { id: "amber", name: tr("Ámbar"), hex: "#fbbf24" },
  { id: "violet", name: tr("Violeta"), hex: "#b392f0" },
  { id: "red", name: tr("Rojo"), hex: "#f87171" },
];

const KEY = "sentinel.accent";
const HEX = /^#[0-9a-f]{6}$/i;

/** "white", el id de un preset o un color libre (#rrggbb). */
function valid(v: string | null): string {
  if (v && (ACCENTS.some((a) => a.id === v) || HEX.test(v))) return v;
  return "white";
}

export const accent = $state({ value: valid(localStorage.getItem(KEY)) });

/** El color que corresponde a un valor guardado (null: el blanco del tema). */
export function accentHex(v: string): string | null {
  if (HEX.test(v)) return v.toLowerCase();
  return ACCENTS.find((a) => a.id === v)?.hex ?? null;
}

function luminance(hex: string): number {
  const n = parseInt(hex.slice(1), 16);
  const ch = (c: number) => {
    const s = c / 255;
    return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * ch((n >> 16) & 255) + 0.7152 * ch((n >> 8) & 255) + 0.0722 * ch(n & 255);
}

/** Texto encima del acento: casi negro o casi blanco, el que contraste más. */
export function inkFor(hex: string): string {
  const l = luminance(hex);
  const dark = (l + 0.05) / (luminance("#0c0c0c") + 0.05);
  const light = (luminance("#f5f5f5") + 0.05) / (l + 0.05);
  return dark >= light ? "#0c0c0c" : "#f5f5f5";
}

/** La tilde de las casillas va en el color del texto sobre el acento. */
function checkImage(ink: string): string {
  const svg = `<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='${ink}' stroke-width='3.5' stroke-linecap='round' stroke-linejoin='round'><path d='M20 6 9 17l-5-5'/></svg>`;
  return `url("data:image/svg+xml,${encodeURIComponent(svg)}")`;
}

/** Pone el acento en <html>. Se llama al arrancar (antes de montar la app), al cambiarlo y
 *  al cambiar de tema (el blanco depende del tema). */
export function applyAccent(v = accent.value) {
  const root = document.documentElement;
  const hex = accentHex(v);
  if (hex) {
    root.style.setProperty("--accent", hex);
    root.style.setProperty("--accent-ink", inkFor(hex));
  } else {
    root.style.removeProperty("--accent");
    root.style.removeProperty("--accent-ink");
  }
  const ink = hex ? inkFor(hex) : getComputedStyle(root).getPropertyValue("--accent-ink").trim() || "#0c0c0c";
  root.style.setProperty("--check", checkImage(ink));
}

export function setAccent(v: string) {
  accent.value = valid(v);
  localStorage.setItem(KEY, accent.value);
  applyAccent(accent.value);
}
