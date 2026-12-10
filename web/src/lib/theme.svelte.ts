// Tema de la interfaz: se elige en Settings → Apariencia y se guarda en este navegador
// (localStorage), no en el server. Cada tema es un bloque de variables en styles/themes.css.

export interface ThemeInfo {
  id: string;
  name: string;
  desc: string;
  /** Muestras para la tarjeta del selector: fondo, panel, texto, acento. */
  swatch: [string, string, string, string];
}

export const THEMES: ThemeInfo[] = [
  { id: "ethereon", name: "Ethereon", desc: "Grises fríos y acento menta. El de siempre.", swatch: ["#0d0f14", "#161a21", "#e7e9ee", "#6ee7b7"] },
  { id: "neovim", name: "Neovim", desc: "Grises neutros casi negros.", swatch: ["#0c0c0c", "#131313", "#d4d4d4", "#6ee7b7"] },
  { id: "tokyo", name: "Tokyo Night", desc: "Texto azulado, como las primeras versiones.", swatch: ["#0d0f14", "#12151c", "#c0caf5", "#6ee7b7"] },
  { id: "nord", name: "Nord", desc: "Gris azulado claro y acento celeste.", swatch: ["#242933", "#2e3440", "#eceff4", "#88c0d0"] },
  { id: "catppuccin", name: "Catppuccin", desc: "Mocha: violeta sobre azul noche.", swatch: ["#11111b", "#1e1e2e", "#cdd6f4", "#cba6f7"] },
];

const KEY = "sentinel.theme";
const valid = (id: string | null) => (id && THEMES.some((t) => t.id === id) ? id : "ethereon");

export const theme = $state({ id: valid(localStorage.getItem(KEY)) });

/** Pone el tema en <html>. Se llama al arrancar (antes de montar la app) y al cambiarlo. */
export function applyTheme(id = theme.id) {
  document.documentElement.dataset.theme = id;
  const bg = getComputedStyle(document.documentElement).getPropertyValue("--bg").trim();
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", bg);
}

export function setTheme(id: string) {
  theme.id = valid(id);
  localStorage.setItem(KEY, theme.id);
  applyTheme(theme.id);
}
