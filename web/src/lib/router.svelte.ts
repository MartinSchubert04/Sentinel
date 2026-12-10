// Navegación por hash (#/energia/facturas, #/hosts/hub): cada vista y cada host tiene
// su link, y el server no necesita saber de rutas (sirve siempre index.html).

/** Rutas que cambiaron de nombre y alias obvios (en inglés, o una sección que cuelga de otra):
 *  los links viejos (favoritos, alertas guardadas con #/equipos/hub) y los escritos a mano se
 *  reescriben a la ruta real sin sumar un paso al historial. La clave es la primera parte. */
const MOVED: Record<string, string> = {
  equipos: "hosts",
  host: "hosts",
  facturas: "energia/facturas",
  bills: "energia/facturas",
  billing: "energia/facturas",
  energy: "energia",
  power: "energia",
  home: "hogar",
  casa: "hogar",
  net: "red",
  network: "red",
  alerts: "alertas",
  resumen: "",
  overview: "",
  inicio: "",
};

/** Pestañas de Settings por su nombre en castellano o en inglés (#/settings/energia →
 *  #/settings/power). Las ids reales están en SETTINGS_TABS (lib/nav.ts). */
const SETTINGS_MOVED: Record<string, string> = {
  general: "core",
  energia: "power",
  facturas: "billing",
  bills: "billing",
  equipos: "hosts",
  agentes: "hosts",
  agents: "hosts",
  hogar: "home",
  red: "net",
  alertas: "alerts",
  canales: "alerts",
  theme: "apariencia",
  tema: "apariencia",
  appearance: "apariencia",
  data: "datos",
  storage: "datos",
};

/** La ruta real de un hash ("#/facturas?x" → "#/energia/facturas?x"), o null si ya lo es. */
export function canonical(hash: string): string | null {
  const m = hash.match(/^#\/?([^/?]*)([^?]*)(.*)$/);
  if (!m) return null;
  let [, first, rest, query] = m;
  let changed = false;
  if (first in MOVED) {
    first = MOVED[first];
    changed = true;
  }
  if (first === "settings") {
    const sm = rest.match(/^\/([^/]+)(.*)$/);
    if (sm && sm[1] in SETTINGS_MOVED) {
      rest = `/${SETTINGS_MOVED[sm[1]]}${sm[2]}`;
      changed = true;
    }
  }
  if (!changed) return null;
  const path = [first, rest.replace(/^\//, "")].filter(Boolean).join("/");
  return `#/${path}${query}`;
}

function redirect() {
  const to = canonical(location.hash);
  if (to != null) history.replaceState(history.state, "", to);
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
