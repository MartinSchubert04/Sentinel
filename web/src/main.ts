import "./styles/fonts.css";
import "./styles/themes.css";
import "./styles/base.css";
import { mount } from "svelte";
import App from "./App.svelte";
import { applyTheme } from "./lib/theme.svelte";

applyTheme();

async function start() {
  // Mock del backend: solo en desarrollo con VITE_MOCK=1 o --mode mock. En el build de
  // producción esta rama se elimina (las dos condiciones son constantes).
  if (import.meta.env.VITE_MOCK === "1" || import.meta.env.MODE === "mock") {
    const m = await import("./lib/mock");
    m.install();
  }
  mount(App, { target: document.getElementById("app")! });
}

start();
