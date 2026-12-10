// Scroll del contenido (main.content) al navegar, como en un sitio de varias páginas: al ir a
// otra ruta arranca arriba; al volver con Atrás o Adelante vuelve adonde estaba. Cada entrada
// del historial lleva una clave en history.state (sk) y acá se guarda su scroll.
// Tocar el link de la vista en la que ya se está (sidebar, breadcrumbs) también sube.
// Un link con data-keep-scroll (los filtros de área de Hogar) cambia la ruta sin mover el scroll.

const pos = new Map<string, number>();
let seq = 0;

function newKey(): string {
  const k = `${Date.now().toString(36)}-${++seq}`;
  history.replaceState({ ...(history.state ?? {}), sk: k }, "");
  return k;
}

/** La clave de la entrada actual (si alguien la pisó con replaceState, una nueva). */
function currentKey(): string {
  return (history.state?.sk as string | undefined) ?? newKey();
}

const path = (hash: string) => hash.split("?")[0];

export function scrollMemory(el: HTMLElement) {
  let key = currentKey();
  let lastPath = path(location.hash);
  let keepNext = false;
  let cancelRestore: (() => void) | null = null;

  const onScroll = () => pos.set(key, el.scrollTop);

  // La vista nueva se dibuja después (y puede cargar datos): se reintenta hasta que la página
  // tenga alto suficiente, como mucho 1,5 s, y se abandona si el usuario scrollea antes.
  function restore(top: number) {
    cancelRestore?.();
    const start = performance.now();
    let raf = 0;
    const stop = () => {
      cancelAnimationFrame(raf);
      for (const ev of ["wheel", "touchstart", "keydown", "pointerdown"]) el.removeEventListener(ev, stop);
      cancelRestore = null;
    };
    const step = () => {
      if (el.scrollHeight - el.clientHeight >= top || performance.now() - start > 1500) {
        el.scrollTop = top;
        pos.set(key, el.scrollTop);
        stop();
        return;
      }
      el.scrollTop = top;
      raf = requestAnimationFrame(step);
    };
    for (const ev of ["wheel", "touchstart", "keydown", "pointerdown"]) el.addEventListener(ev, stop, { passive: true });
    cancelRestore = stop;
    raf = requestAnimationFrame(step);
  }

  function onHash() {
    const p = path(location.hash);
    if (p === lastPath) return; // solo cambió la búsqueda (?q=...)
    lastPath = p;
    const k = history.state?.sk as string | undefined;
    if (k && pos.has(k)) {
      // Atrás o Adelante: a donde estaba.
      key = k;
      restore(pos.get(k)!);
      return;
    }
    key = k ?? newKey();
    cancelRestore?.();
    if (keepNext) keepNext = false;
    else el.scrollTop = 0;
    pos.set(key, el.scrollTop);
  }

  function onClick(e: MouseEvent) {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const a = (e.target as Element | null)?.closest?.("a[href^='#/']");
    if (!a) return;
    const same = path(a.getAttribute("href") ?? "") === path(location.hash);
    if (a.hasAttribute("data-keep-scroll")) {
      keepNext = !same;
      return;
    }
    // El link de la vista actual no cambia el hash (no hay hashchange): se sube a mano.
    if (same) {
      cancelRestore?.();
      el.scrollTo({ top: 0 });
    }
  }

  history.scrollRestoration = "manual";
  el.addEventListener("scroll", onScroll, { passive: true });
  window.addEventListener("hashchange", onHash);
  document.addEventListener("click", onClick);
  return {
    destroy() {
      cancelRestore?.();
      el.removeEventListener("scroll", onScroll);
      window.removeEventListener("hashchange", onHash);
      document.removeEventListener("click", onClick);
    },
  };
}
