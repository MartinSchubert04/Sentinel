// Tema de la interfaz: se elige en Settings → Theme y se guarda en este navegador
// (localStorage), no en el server. Cada tema es un bloque de variables en styles/themes.css.
import { applyAccent } from "./accent.svelte";
import { tr } from "./i18n";

export interface ThemeInfo {
  id: string;
  name: string;
  desc: string;
  /** Muestras para la tarjeta del selector: fondo, panel, texto, acento. */
  swatch: [string, string, string, string];
}

export const THEMES: ThemeInfo[] = [
  { id: "neovim", name: "Neovim", desc: tr("Negro casi puro y grises neutros. El de siempre."), swatch: ["#0c0c0c", "#121212", "#d4d4d4", "#e4e4e4"] },
  { id: "ethereon", name: "Ethereon", desc: tr("Grises fríos, como el default de Ethereon."), swatch: ["#0d0f14", "#151920", "#e7e9ee", "#eef0f4"] },
  { id: "tokyo", name: "Tokyo Night", desc: tr("Texto azulado, como las primeras versiones."), swatch: ["#0d0f14", "#12151c", "#c0caf5", "#d5dcfa"] },
  { id: "nord", name: "Nord", desc: tr("Gris azulado claro."), swatch: ["#242933", "#2e3440", "#eceff4", "#eceff4"] },
  { id: "catppuccin", name: "Catppuccin", desc: tr("Mocha: lavanda sobre azul noche."), swatch: ["#11111b", "#1e1e2e", "#cdd6f4", "#dfe5f9"] },
];

const KEY = "sentinel.theme";
const valid = (id: string | null) => (id && THEMES.some((t) => t.id === id) ? id : "neovim");

export const theme = $state({ id: valid(localStorage.getItem(KEY)) });

/** Pone el tema en <html>. Se llama al arrancar (antes de montar la app) y al cambiarlo. */
export function applyTheme(id = theme.id) {
  document.documentElement.dataset.theme = id;
  // El blanco del acento depende del tema (y la tilde de las casillas, de su tinta).
  applyAccent();
  const bg = getComputedStyle(document.documentElement).getPropertyValue("--bg").trim();
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", bg);
}

export function setTheme(id: string) {
  theme.id = valid(id);
  localStorage.setItem(KEY, theme.id);
  applyTheme(theme.id);
}
