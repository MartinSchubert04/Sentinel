<script lang="ts" generics="T">
  // Desplegable propio (el <select> nativo no se puede estilar bien). Teclado: flechas,
  // Inicio/Fin, Enter, Esc y escribir para saltar. Con más de 7 opciones aparece un buscador.
  import { Check, ChevronDown, Search } from "@lucide/svelte";
  import { tick } from "svelte";
  import { pop } from "../lib/motion";
  import { tr } from "../lib/i18n";

  interface Option<V> {
    value: V;
    label: string;
    hint?: string;
  }

  let {
    value = $bindable(),
    options,
    placeholder = tr("Elegir…"),
    disabled = false,
    onchange,
    id,
    label,
    compact = false,
    action = false,
  }: {
    value: T;
    options: Option<T>[];
    placeholder?: string;
    disabled?: boolean;
    onchange?: (v: T) => void;
    id?: string;
    /** Nombre accesible si no hay <label for>. */
    label?: string;
    compact?: boolean;
    /** Menú de acciones ("Mute…"): se ve como un botón secundario (.btn.sm), con el
     *  placeholder en el color del texto, no apagado como un campo vacío. */
    action?: boolean;
  } = $props();

  let open = $state(false);
  let active = $state(0);
  let query = $state("");
  let trigger: HTMLButtonElement;
  let list = $state<HTMLDivElement>();
  let pos = $state({ left: 0, top: 0, width: 0, up: false });
  let typed = "";
  let typedAt = 0;

  const searchable = $derived(options.length > 7);
  const selected = $derived(options.find((o) => o.value === value));
  const shown = $derived(
    query ? options.filter((o) => (o.label + " " + (o.hint ?? "")).toLowerCase().includes(query.toLowerCase())) : options,
  );

  async function show() {
    if (disabled) return;
    const r = trigger.getBoundingClientRect();
    const height = Math.min(300, options.length * 34 + (searchable ? 44 : 0) + 10);
    const up = r.bottom + height + 8 > window.innerHeight && r.top > height + 8;
    pos = { left: r.left, top: up ? r.top - 4 : r.bottom + 4, width: r.width, up };
    query = "";
    active = Math.max(0, options.findIndex((o) => o.value === value));
    open = true;
    await tick();
    // Si la lista no entra a la derecha (el trigger está pegado al borde, como "Mute…" en la
    // última columna), se alinea por el borde derecho del trigger en vez de salirse de la ventana.
    const w = list?.offsetWidth ?? 0;
    if (w && r.left + w > window.innerWidth - 8) pos.left = Math.max(8, Math.min(r.right, window.innerWidth - 8) - w);
    scrollActive();
    (list?.querySelector("input") as HTMLInputElement | null)?.focus();
  }

  function close(refocus = true) {
    open = false;
    if (refocus) trigger?.focus();
  }

  function choose(o: Option<T>) {
    value = o.value;
    onchange?.(o.value);
    close();
  }

  function scrollActive() {
    list?.querySelector(`[data-i="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }

  function move(d: number) {
    if (!shown.length) return;
    active = (active + d + shown.length) % shown.length;
    scrollActive();
  }

  function onKey(e: KeyboardEvent) {
    if (!open) {
      if (["ArrowDown", "ArrowUp", "Enter", " "].includes(e.key)) {
        e.preventDefault();
        show();
      }
      return;
    }
    if (e.key === "ArrowDown") move(1);
    else if (e.key === "ArrowUp") move(-1);
    else if (e.key === "Home") (active = 0), scrollActive();
    else if (e.key === "End") (active = shown.length - 1), scrollActive();
    else if (e.key === "Enter") shown[active] && choose(shown[active]);
    else if (e.key === "Escape" || e.key === "Tab") close(e.key === "Escape");
    else if (!searchable && e.key.length === 1) {
      const now = Date.now();
      typed = now - typedAt < 700 ? typed + e.key.toLowerCase() : e.key.toLowerCase();
      typedAt = now;
      const i = shown.findIndex((o) => o.label.toLowerCase().startsWith(typed));
      if (i >= 0) (active = i), scrollActive();
      return;
    } else return;
    e.preventDefault();
    e.stopPropagation();
  }

  // La lista se cuelga de <body> para que no la recorte un panel con overflow.
  function portal(node: HTMLElement) {
    document.body.appendChild(node);
    return { destroy: () => node.remove() };
  }

  function outside(e: PointerEvent) {
    const t = e.target as Node;
    if (open && !trigger.contains(t) && !list?.contains(t)) close(false);
  }
</script>

<svelte:window onpointerdown={outside} onresize={() => open && close(false)} />

<button
  bind:this={trigger}
  {id}
  type="button"
  class="select-trigger"
  class:compact
  class:action
  class:open
  class:placeholder={!selected}
  {disabled}
  aria-haspopup="listbox"
  aria-expanded={open}
  aria-label={label}
  onclick={() => (open ? close() : show())}
  onkeydown={onKey}
>
  <span class="ellipsis label">{selected?.label ?? placeholder}</span>
  <span class="chev"><ChevronDown size={14} /></span>
</button>

{#if open}
  <div
    bind:this={list}
    use:portal
    class="select-pop"
    class:up={pos.up}
    role="listbox"
    tabindex="-1"
    style="left: {pos.left}px; top: {pos.top}px; min-width: {pos.width}px"
    transition:pop
    onkeydown={onKey}
  >
    {#if searchable}
      <div class="search">
        <Search size={13} />
        <input placeholder={tr("Buscar…")} bind:value={query} oninput={() => (active = 0)} aria-label={tr("Buscar opción")} />
      </div>
    {/if}
    <div class="opts">
      {#each shown as o, i (o.value)}
        <div
          class="opt"
          class:active={i === active}
          role="option"
          tabindex="-1"
          aria-selected={o.value === value}
          data-i={i}
          onpointermove={() => (active = i)}
          onclick={() => choose(o)}
          onkeydown={() => {}}
        >
          <span class="check">{#if o.value === value}<Check size={13} />{/if}</span>
          <span class="txt">
            <span class="ellipsis">{o.label}</span>
            {#if o.hint}<span class="hint ellipsis">{o.hint}</span>{/if}
          </span>
        </div>
      {:else}
        <div class="none">{tr("No hay coincidencias.")}</div>
      {/each}
    </div>
  </div>
{/if}

<style>
  .select-trigger {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    height: 30px;
    padding: 0 9px 0 11px;
    text-align: left;
    background: var(--surface-3);
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
    transition:
      border-color 0.12s,
      box-shadow 0.12s;
  }
  .select-trigger.compact {
    width: auto;
    height: 28px;
    font-size: 12.5px;
  }
  .select-trigger:hover {
    border-color: var(--line-strong);
  }
  .select-trigger.action {
    width: auto;
    height: 24px;
    gap: 4px;
    padding: 0 6px 0 8px;
    font-size: 11.5px;
    font-weight: 550;
    color: var(--text);
  }
  .select-trigger.action:hover {
    background: var(--sel);
  }
  .action.placeholder .label {
    color: var(--text);
  }
  .select-trigger.open,
  .select-trigger:focus-visible {
    outline: none;
    border-color: var(--accent-line);
    box-shadow: 0 0 0 2px var(--ring);
  }
  .label {
    flex: 1;
    min-width: 0;
  }
  .placeholder .label {
    color: var(--text-3);
  }
  .chev {
    display: grid;
    color: var(--text-2);
    transition: transform 0.15s;
  }
  .open .chev {
    transform: rotate(180deg);
  }
  .select-trigger:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .select-pop {
    position: fixed;
    z-index: 90;
    max-width: 420px;
    max-height: 300px;
    display: flex;
    flex-direction: column;
    background: var(--surface-2);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius);
    box-shadow: var(--pop-shadow);
    overflow: hidden;
    transform-origin: top center;
  }
  .select-pop.up {
    transform: translateY(-100%);
    transform-origin: bottom center;
  }
  .search {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 0 10px;
    color: var(--text-3);
    border-bottom: 1px solid var(--line);
  }
  .search input {
    border: 0;
    background: none;
    box-shadow: none;
    padding: 0;
  }
  .opts {
    overflow: auto;
    padding: 4px;
  }
  .opt {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 10px 6px 4px;
    border-radius: var(--radius-sm);
    cursor: pointer;
    color: var(--text-2);
  }
  .opt.active {
    background: var(--sel);
    color: var(--text);
  }
  .opt[aria-selected="true"] {
    color: var(--text);
  }
  .check {
    width: 16px;
    display: grid;
    place-items: center;
    color: var(--accent);
    flex: none;
  }
  .txt {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .hint {
    font-size: 11.5px;
    color: var(--text-2);
  }
  .none {
    padding: 10px;
    color: var(--text-2);
  }
</style>
