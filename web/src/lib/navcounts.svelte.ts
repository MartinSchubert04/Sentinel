// Cuentas chicas a la derecha de cada sección en el árbol de la sidebar (como los
// diagnósticos de NvimTree): "3/4" equipos en línea, apps con problemas. Equipos y Apps las
// pide la sidebar; cualquier vista puede poner la suya con setNavCount (por ejemplo Alertas
// con las que están activas) o sacarla con clearNavCount.

export interface NavCount {
  text: string;
  /** Color de la cuenta: sin tono es gris; warn y crit, en el color del estado. */
  tone?: "warn" | "crit" | "ok";
  /** Tooltip. */
  title?: string;
}

export const navCounts = $state<Record<string, NavCount>>({});

export function setNavCount(id: string, c: NavCount) {
  navCounts[id] = c;
}

export function clearNavCount(id: string) {
  delete navCounts[id];
}
