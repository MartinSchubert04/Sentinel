// Estado general: /api/core/info (versión, host, módulos) y qué secciones hay.
import { get, errText } from "./api";
import type { Info } from "./types";
import { syncLang } from "./i18n";

export const app = $state({
  info: null as Info | null,
  error: "",
  sidebarCollapsed: localStorage.getItem("sentinel.sidebar") === "1",
  paletteOpen: false,
  /** Versión del server distinta de la que cargó esta página ("" si es la misma). */
  newVersion: "",
});

export async function loadInfo() {
  try {
    app.info = await get<Info>("/api/core/info");
    app.error = "";
    syncLang(app.info.lang);
  } catch (e) {
    app.error = errText(e);
  }
}

/** Vuelve a pedir /api/core/info y compara la versión con la de esta página. Se llama cuando el
 *  stream vuelve después de un corte (el server se reinicia al instalar una versión nueva), así
 *  no hace falta preguntar cada tanto. No recarga sola: se perdería lo que se está haciendo. */
export async function checkVersion() {
  if (!app.info) return loadInfo();
  try {
    const i = await get<Info>("/api/core/info");
    app.newVersion = i.version && i.version !== app.info.version ? i.version : "";
  } catch {
    /* sin respuesta: se vuelve a probar en el próximo corte */
  }
}

export const has = (m: string) => !!app.info?.modules.includes(m);

export function toggleSidebar() {
  app.sidebarCollapsed = !app.sidebarCollapsed;
  localStorage.setItem("sentinel.sidebar", app.sidebarCollapsed ? "1" : "0");
}
