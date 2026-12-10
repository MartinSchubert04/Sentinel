// Navegación por hash (#/energia/facturas, #/equipos/hub): cada vista y cada equipo tiene
// su link, y el server no necesita saber de rutas (sirve siempre index.html).

function parse(): string[] {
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
