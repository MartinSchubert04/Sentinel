// Tooltips propios en toda la interfaz. Cada `title` pasa a `data-tip` apenas aparece (así
// el del navegador no sale) y se muestra uno propio si el mouse se queda quieto o si el
// elemento recibe el foco con el teclado. Los componentes siguen usando `title={...}`.

const DELAY = 450;

let tip: HTMLDivElement | null = null;
let timer = 0;
let current: HTMLElement | null = null;

function adopt(el: Element) {
  const t = el.getAttribute("title");
  if (t === null || !(el instanceof HTMLElement || el instanceof SVGElement)) return;
  el.removeAttribute("title");
  (el as HTMLElement).dataset.tip = t;
  // Un botón con solo un ícono conserva su nombre accesible.
  if (t && !el.hasAttribute("aria-label") && !el.textContent?.trim()) el.setAttribute("aria-label", t);
}

function sweep(root: ParentNode) {
  if (root instanceof Element) adopt(root);
  root.querySelectorAll("[title]").forEach(adopt);
}

function hide() {
  clearTimeout(timer);
  tip?.remove();
  tip = null;
}

function show(el: HTMLElement) {
  const text = el.dataset.tip;
  if (!text || !el.isConnected) return;
  hide();
  tip = document.createElement("div");
  tip.className = "hover-tip";
  tip.setAttribute("role", "tooltip");
  tip.textContent = text;
  document.body.appendChild(tip);
  const r = el.getBoundingClientRect();
  const w = tip.offsetWidth;
  const h = tip.offsetHeight;
  const left = Math.min(Math.max(6, r.left + r.width / 2 - w / 2), innerWidth - w - 6);
  const top = r.bottom + 6 + h > innerHeight - 6 ? r.top - 6 - h : r.bottom + 6;
  tip.style.left = `${left}px`;
  tip.style.top = `${Math.max(6, top)}px`;
}

export function installTooltips() {
  sweep(document.body);
  new MutationObserver((list) => {
    for (const m of list) {
      if (m.type === "attributes") adopt(m.target as Element);
      else m.addedNodes.forEach((n) => n instanceof Element && sweep(n));
    }
  }).observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ["title"] });

  document.addEventListener(
    "pointerover",
    (e) => {
      const el = (e.target as Element | null)?.closest?.("[data-tip]") as HTMLElement | null;
      if (el === current) return;
      hide();
      current = el;
      if (el?.dataset.tip) timer = window.setTimeout(() => show(el), DELAY);
    },
    true,
  );
  document.addEventListener(
    "pointerout",
    (e) => {
      if (current && !(e.relatedTarget instanceof Node && current.contains(e.relatedTarget))) {
        hide();
        current = null;
      }
    },
    true,
  );
  // Con el teclado: el tooltip sale al enfocar (solo con foco visible, no con clic).
  document.addEventListener("focusin", (e) => {
    const el = e.target as HTMLElement;
    if (!el.matches?.(":focus-visible")) return;
    const t = el.closest?.("[data-tip]") as HTMLElement | null;
    if (t) {
      current = t;
      show(t);
    }
  });
  document.addEventListener("focusout", hide);
  for (const ev of ["pointerdown", "wheel"]) document.addEventListener(ev, hide, true);
  document.addEventListener("keydown", (e) => e.key === "Escape" && hide(), true);
  window.addEventListener("blur", hide);
}
