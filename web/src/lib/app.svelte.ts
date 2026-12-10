// Estado general: /api/core/info (versión, host, módulos) y qué secciones hay.
import { get, errText } from "./api";
import type { Info } from "./types";

export const app = $state({
  info: null as Info | null,
  error: "",
  sidebarCollapsed: localStorage.getItem("sentinel.sidebar") === "1",
  paletteOpen: false,
});

export async function loadInfo() {
  try {
    app.info = await get<Info>("/api/core/info");
    app.error = "";
  } catch (e) {
    app.error = errText(e);
  }
}

export const has = (m: string) => !!app.info?.modules.includes(m);

export function toggleSidebar() {
  app.sidebarCollapsed = !app.sidebarCollapsed;
  localStorage.setItem("sentinel.sidebar", app.sidebarCollapsed ? "1" : "0");
}
