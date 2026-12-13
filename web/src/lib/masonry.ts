// Grilla tipo masonry: tarjetas de alto muy distinto (un dispositivo con 1 entidad al lado de
// uno con 20) sin el hueco que deja una grilla común, donde cada fila mide lo que la más alta.
// El contenedor es una grilla de filas de ROW px sin gap vertical; cada hijo ocupa las filas
// que necesita su alto más el gap. El orden sigue de izquierda a derecha: cada tarjeta cae en
// la columna que se libera primero. Se recalcula si cambia el alto de un hijo (abrir el
// diagnóstico, otro ancho de ventana) o si entran y salen tarjetas (filtros).
// CSS del contenedor: display grid, grid-auto-rows: 2px, row-gap: 0, align-items: start.

const ROW = 2;

export function masonry(el: HTMLElement, gap = 10) {
  const fit = (c: Element) => {
    const h = c.getBoundingClientRect().height;
    (c as HTMLElement).style.gridRowEnd = `span ${Math.max(1, Math.ceil((h + gap) / ROW))}`;
  };
  const ro = new ResizeObserver((items) => items.forEach((i) => fit(i.target)));
  const watch = () => {
    for (const c of el.children) ro.observe(c);
  };
  // observe() sobre un hijo ya observado no hace nada; los que salen del DOM dejan de reportar.
  const mo = new MutationObserver(watch);
  mo.observe(el, { childList: true });
  watch();
  return {
    destroy() {
      ro.disconnect();
      mo.disconnect();
    },
  };
}
