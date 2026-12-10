// Avisos cortos abajo a la derecha ("Guardado", "Copiado"). Los errores de un panel no van
// acá: van como banner dentro del panel.
export interface Toast {
  id: number;
  text: string;
  kind: "ok" | "crit" | "info";
}

export const toasts = $state<Toast[]>([]);
let seq = 0;

export function toast(text: string, kind: Toast["kind"] = "ok", ms = 3000) {
  const id = ++seq;
  toasts.push({ id, text, kind });
  setTimeout(() => {
    const i = toasts.findIndex((t) => t.id === id);
    if (i >= 0) toasts.splice(i, 1);
  }, ms);
}
