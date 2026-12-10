// Navegación por hash (#/energia/facturas, #/hosts/hub): cada vista y cada host tiene
// su link, y el server no necesita saber de rutas (sirve siempre index.html).

/** Rutas que cambiaron de nombre: los links viejos (favoritos, alertas guardadas con
 *  #/equipos/hub) se reescriben a la nueva sin sumar un paso al historial. */
const MOVED: Record<string, string> = { equipos: "hosts" };

function redirect() {
  const m = location.hash.match(/^#\/?([^/?]+)(.*)$/);
  const to = m && MOVED[m[1]];
  if (to) history.replaceState(history.state, "", `#/${to}${m![2]}`);
}

function parse(): string[] {
  if (typeof window !== "undefined") redirect();
  const h = decodeURIComponent(location.hash.replace(/^#\/?/, ""));
  return h.split("?")[0].split("/").filter(Boolean);
}

export const route = $state({ parts: parse() });

if (typeof window !== "undefined") {
  window.addEventListener("hashchange", () => {
    route.parts = parse();
  });
}

export const href = (...parts: string[]) => "#/" + parts.filter(Boolean).map(encodeURIComponent).join("/");

export function go(...parts: string[]) {
  location.hash = href(...parts);
}
