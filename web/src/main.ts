import "./styles/fonts.css";
import "./styles/themes.css";
import "./styles/base.css";
import { mount } from "svelte";
import App from "./App.svelte";
import { applyTheme, setTheme } from "./lib/theme.svelte";
import { setAccent } from "./lib/accent.svelte";
import { lang } from "./lib/i18n";

applyTheme();
document.documentElement.lang = lang;

async function start() {
  // Mock del backend: solo en desarrollo con VITE_MOCK=1 o --mode mock. En el build de
  // producción esta rama se elimina (las dos condiciones son constantes).
  if (import.meta.env.VITE_MOCK === "1" || import.meta.env.MODE === "mock") {
    const m = await import("./lib/mock");
    m.install();
    // Para las capturas: ?theme=nord&accent=mint elige tema y acento sin pasar por Settings
    // (?lang=en, el idioma: lo lee lib/i18n);
    // ?palette abre la paleta (Ctrl+K).
    const q = new URLSearchParams(location.search);
    if (q.get("theme")) setTheme(q.get("theme")!);
    if (q.get("accent")) setAccent(q.get("accent")!);
    if (q.has("palette")) setTimeout(async () => ((await import("./lib/app.svelte")).app.paletteOpen = true), 800);
  }
  mount(App, { target: document.getElementById("app")! });
}

start();
