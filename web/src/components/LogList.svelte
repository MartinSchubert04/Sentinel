<script lang="ts">
  // Lista virtual de líneas de log: dibuja solo lo que se ve (miles de líneas sin trabarse).
  // La más nueva va abajo, como en una terminal. Renglones de alto fijo; una línea expandida
  // (clic) mide lo que ocupa su detalle. Si se está abajo de todo, la lista sigue a las líneas
  // nuevas; al sumar líneas viejas arriba ("Cargar más") la vista no salta.
  import { tick, untrack, type Snippet } from "svelte";
  import { SvelteSet } from "svelte/reactivity";
  import { LEVEL_COLOR, filterToken } from "../lib/logs";
  import { clock, day, num } from "../lib/format";
  import type { LogLine } from "../lib/types";
  import { tr, locale } from "../lib/i18n";

  let {
    lines,
    atBottom = $bindable(true),
    showDate = false,
    head,
    onfilter,
  }: {
    /** De la más vieja a la más nueva. */
    lines: LogLine[];
    /** Si la vista está abajo de todo (para pausar el vivo al subir). */
    atBottom?: boolean;
    showDate?: boolean;
    /** Lo que va arriba de la primera línea (Cargar más). */
    head?: Snippet;
    onfilter: (key: string, value: string) => void;
  } = $props();

  const ROW = 26;
  const HEAD = 44;
  let el: HTMLDivElement;
  let viewH = $state(400);
  let scrollTop = $state(0);
  const open = new SvelteSet<number>();
  const detailH = $state<Record<number, number>>({});

  const headH = $derived(head ? HEAD : 0);
  // offsets[i] = dónde empieza la línea i (después del encabezado).
  const offsets = $derived.by(() => {
    const o = new Float64Array(lines.length + 1);
    for (let i = 0; i < lines.length; i++) o[i + 1] = o[i] + ROW + (open.has(lines[i].id) ? (detailH[lines[i].id] ?? 120) : 0);
    return o;
  });
  const total = $derived(headH + offsets[lines.length]);

  function find(y: number): number {
    let lo = 0;
    let hi = lines.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (offsets[mid + 1] <= y) lo = mid + 1;
      else hi = mid;
    }
    return lo;
  }
  const start = $derived(Math.max(0, find(scrollTop - headH) - 8));
  const end = $derived(Math.min(lines.length, find(scrollTop - headH + viewH) + 8));
  const slice = $derived(lines.slice(start, end));

  function onScroll() {
    scrollTop = el.scrollTop;
    atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < ROW;
  }

  export function toBottom() {
    tick().then(() => {
      if (!el) return;
      el.scrollTop = el.scrollHeight;
      onScroll();
    });
  }

  // Líneas nuevas: si estaba abajo, sigue abajo. Líneas viejas arriba: se compensa el scroll.
  let prevFirst: number | null = null;
  let prevLen = 0;
  $effect.pre(() => {
    const first = lines[0]?.id ?? null;
    const len = lines.length;
    untrack(() => {
      const wasBottom = atBottom;
      if (first !== prevFirst && prevFirst != null && el && !wasBottom) {
        const k = lines.findIndex((l) => l.id === prevFirst);
        if (k > 0) {
          const add = offsets[k];
          tick().then(() => {
            el.scrollTop += add;
            onScroll();
          });
        }
      }
      if (len !== prevLen && wasBottom) toBottom();
      prevFirst = first;
      prevLen = len;
    });
  });

  function toggle(id: number) {
    if (open.has(id)) open.delete(id);
    else open.add(id);
  }

  const fullDate = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "medium", hour12: false });
  const when = (ts: number) => `${fullDate.format(ts)},${String(ts % 1000).padStart(3, "0")}`;
  const short = (ts: number) => (showDate ? `${day(ts)} ${clock(ts)}` : clock(ts));
  /** Las entradas multilínea (stack traces, JSON con sangría de un container): en el renglón va
   *  el primero y cuántos más hay; al expandir, todo. */
  const firstLine = (m: string) => {
    const i = m.indexOf("\n");
    return i < 0 ? m : m.slice(0, i);
  };
  const extraLines = (m: string) => {
    let n = 0;
    for (let i = m.indexOf("\n"); i >= 0; i = m.indexOf("\n", i + 1)) n++;
    return n;
  };
</script>

<div class="list" style="--ts-w: {showDate ? 116 : 64}px" bind:this={el} bind:clientHeight={viewH} onscroll={onScroll} role="log" aria-label={tr("Líneas de log")} aria-live="off">
  <div style="height: {total}px; position: relative">
    {#if head}<div class="head" style="height: {HEAD}px">{@render head()}</div>{/if}
    <div style="position: absolute; left: 0; right: 0; top: {headH + offsets[start]}px">
      {#each slice as l (l.id)}
        {@const isOpen = open.has(l.id)}
        <div class="line" class:open={isOpen}>
          <button class="row" style="height: {ROW}px" aria-expanded={isOpen} onclick={() => toggle(l.id)}>
            <span class="ts" title={when(l.ts)}>{short(l.ts)}</span>
            <span class="host ellipsis">{l.host}</span>
            <span class="unit ellipsis" title={l.unit}>{l.unit || "—"}</span>
            <span class="lv"><span class="dot" style="background: var({LEVEL_COLOR[l.level]})"></span>{l.level}</span>
            <span class="msg">{firstLine(l.msg)}</span>
            {#if extraLines(l.msg)}{@const n = extraLines(l.msg)}<span class="more num" title={tr("{0} renglones: clic para ver todo", n + 1)}>+{num(n)} {n === 1 ? tr("renglón") : tr("renglones")}</span>{/if}
            {#if l.repeat}<span class="rep num" title={tr("Se repitió {0} veces; la última a las {1}", num(l.repeat), clock(l.last_ts ?? l.ts))}>×{num(l.repeat)}</span>{/if}
          </button>
          {#if isOpen}
            <div class="detail" bind:offsetHeight={detailH[l.id]}>
              <pre class="full">{l.msg}</pre>
              <dl class="kv">
                <dt>{tr("Fecha")}</dt>
                <dd class="mono">{when(l.ts)}</dd>
                <dt>Host</dt>
                <dd class="mono">{l.host}</dd>
                <dt>Source</dt>
                <dd class="mono">{l.source}</dd>
                {#if l.unit}<dt>Unit</dt><dd class="mono">{l.unit}</dd>{/if}
                <dt>Level</dt>
                <dd class="mono">{l.level}</dd>
                {#if l.repeat}
                  <dt>{tr("Repeticiones")}</dt>
                  <dd>{tr("{0} veces; la última a las", num(l.repeat))} <span class="mono">{clock(l.last_ts ?? l.ts)}</span></dd>
                {/if}
                {#each Object.entries(l.fields ?? {}) as [k, v] (k)}
                  <dt class="mono">{k}</dt>
                  <dd class="mono">{v}</dd>
                {/each}
              </dl>
              <div class="acts">
                <button class="btn sm" onclick={() => onfilter("host", l.host)}>{tr("Filtrar")} <span class="mono">{filterToken("host", l.host)}</span></button>
                {#if l.unit}<button class="btn sm" onclick={() => onfilter("unit", l.unit)}>{tr("Filtrar")} <span class="mono">{filterToken("unit", l.unit)}</span></button>{/if}
              </div>
            </div>
          {/if}
        </div>
      {/each}
    </div>
  </div>
</div>

<style>
  .list {
    height: 100%;
    overflow: auto;
    overflow-anchor: none;
    font-size: 12.5px;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: center;
    border-bottom: 1px solid var(--line);
  }
  .line.open {
    background: var(--surface-2);
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .row {
    display: grid;
    grid-template-columns: var(--ts-w, 64px) 64px 184px 64px minmax(0, 1fr) auto auto;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 0 12px;
    text-align: left;
    background: none;
    border: 0;
    /* Renglones de buffer: sin línea visible (transparente para no cambiar el alto), la
       del mouse o con foco resaltada como la CursorLine. */
    border-bottom: 1px solid transparent;
    color: var(--text);
    cursor: pointer;
  }
  .row:hover {
    background: var(--sel);
  }
  .row:focus-visible {
    outline: none;
    background: var(--sel);
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .ts,
  .host,
  .unit,
  .msg {
    font-family: var(--mono);
    white-space: nowrap;
  }
  .ts {
    color: var(--text-2);
    font-variant-numeric: tabular-nums;
  }
  .host,
  .unit {
    color: var(--text-2);
  }
  .msg {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .lv {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--text-2);
    font-size: 12px;
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex: none;
  }
  .more {
    color: var(--text-3);
    font-family: var(--mono);
    font-size: 11px;
    white-space: nowrap;
  }
  .rep {
    padding: 0 6px;
    border-radius: var(--radius-sm);
    background: var(--surface-3);
    border: 1px solid var(--line-strong);
    color: var(--text-2);
    font-family: var(--mono);
    font-size: 11px;
    line-height: 17px;
  }
  .detail {
    padding: 10px 12px 12px;
    border-bottom: 1px solid var(--line);
  }
  .full {
    margin: 0 0 10px;
    padding: 8px 10px;
    background: var(--bg);
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
    font-family: var(--mono);
    font-size: 12.5px;
    white-space: pre-wrap;
    word-break: break-word;
    max-height: 420px;
    overflow: auto;
  }
  .kv {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 3px 14px;
    margin: 0 0 10px;
    font-size: 12px;
  }
  .kv dt {
    color: var(--text-2);
  }
  .kv dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  @media (max-width: 760px) {
    .row {
      grid-template-columns: var(--ts-w, 64px) 52px minmax(0, 1fr) auto auto;
    }
    .host,
    .unit {
      display: none;
    }
  }
</style>
