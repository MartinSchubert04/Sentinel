<script lang="ts">
  // Un campo de Settings, dibujado según su Type. La ayuda del backend va como tooltip en
  // el (?) y también abajo del campo, cortada en dos renglones con "más" para verla entera
  // (el tooltip nunca es el único lugar). Las unidades van adentro del campo, en gris.
  import { CircleHelp, CircleAlert, RotateCcw, X } from "@lucide/svelte";
  import Select from "./Select.svelte";
  import Switch from "./Switch.svelte";
  import type { Field } from "../lib/types";
  import { tr } from "../lib/i18n";

  let {
    field,
    value = $bindable(),
    secretSet = false,
    secretValue = $bindable(),
    error,
    dirty = false,
    onreset,
    onclearsecret,
  }: {
    field: Field;
    value: unknown;
    secretSet?: boolean;
    secretValue?: string | undefined;
    error?: string;
    dirty?: boolean;
    onreset?: () => void;
    onclearsecret?: () => void;
  } = $props();

  const fid = $derived(`f-${field.key.replace(/[^\w-]/g, "-")}`);

  // ---------- bytes: número + unidad ----------
  const UNITS = [
    { value: 1024 ** 2, label: "MB" },
    { value: 1024 ** 3, label: "GB" },
  ];
  // La unidad sale del valor (1 GB, no 1024 MB) hasta que el usuario elige otra.
  let pickedUnit = $state<number | null>(null);
  const unit = $derived(pickedUnit ?? (typeof value === "number" && value >= 1024 ** 3 ? 1024 ** 3 : 1024 ** 2));

  // ---------- ayuda: dos renglones y "más" si no entra ----------
  let hintEl = $state<HTMLElement>();
  let longHint = $state(false);
  let openHint = $state(false);
  $effect(() => {
    if (!hintEl || openHint) return;
    longHint = hintEl.scrollHeight > hintEl.clientHeight + 1;
  });
  const bytesShown = $derived(typeof value === "number" ? +(value / unit).toFixed(2) : "");

  // ---------- list: chips ----------
  let draft = $state("");
  const list = $derived(Array.isArray(value) ? (value as string[]) : []);
  function addItem() {
    const v = draft.trim();
    if (!v) return;
    if (!list.includes(v)) value = [...list, v];
    draft = "";
  }
  function removeItem(i: number) {
    value = list.filter((_, k) => k !== i);
  }

  // ---------- duration: el backend guarda segundos; se muestra como 30s, 10m, 1h30m ----------
  function fmtDur(sec: number): string {
    if (!isFinite(sec) || sec <= 0) return "0s";
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = +(sec % 60).toFixed(3);
    return `${h ? `${h}h` : ""}${m ? `${m}m` : ""}${s ? `${s}s` : ""}`;
  }
  const textValue = $derived(field.type === "duration" && typeof value === "number" ? fmtDur(value) : ((value as string) ?? ""));

  const numberValue = $derived(typeof value === "number" ? value : value == null ? "" : Number(value));
  const def = $derived(
    field.default == null || field.default === ""
      ? ""
      : Array.isArray(field.default)
        ? (field.default as string[]).join(", ") || ""
        : field.type === "duration" && typeof field.default === "number"
          ? fmtDur(field.default)
          : field.type === "bytes" && typeof field.default === "number"
            ? `${+(field.default / (field.default >= 1024 ** 3 ? 1024 ** 3 : 1024 ** 2)).toFixed(2)} ${field.default >= 1024 ** 3 ? "GB" : "MB"}`
            : field.type === "bool"
              ? field.default
                ? tr("sí")
                : "no"
              : String(field.default),
  );
</script>

<div class="field setting" class:dirty>
  <div class="label">
    {#if field.type === "bool"}
      <span>{field.label}</span>
    {:else}
      <label for={fid}>{field.label}</label>
    {/if}
    <button type="button" class="help" title={field.help} aria-label={tr("Ayuda: {0}", field.help)}><CircleHelp size={13} /></button>
    {#if field.restart}<span class="chip warn" title={tr("El cambio se aplica al reiniciar Sentinel o el módulo.")}>{tr("Requiere reinicio")}</span>{/if}
    {#if dirty && onreset}
      <button class="icon-btn undo" title={tr("Volver al valor guardado")} onclick={onreset}><RotateCcw size={12} /></button>
    {/if}
  </div>

  {#if field.type === "bool"}
    <Switch id={fid} checked={!!value} onchange={(v) => (value = v)} label={field.label}>{value ? tr("Sí") : "No"}</Switch>
  {:else if field.type === "select"}
    <Select id={fid} value={value as string} options={(field.options ?? []).map((o) => ({ value: o.value, label: o.label }))} onchange={(v) => (value = v)} label={field.label} />
  {:else if field.type === "number"}
    <div class="suffixed">
      <input
        id={fid}
        type="number"
        step="any"
        min={field.min}
        max={field.max}
        value={numberValue}
        oninput={(e) => {
          const s = (e.currentTarget as HTMLInputElement).value;
          value = s === "" ? null : Number(s);
        }}
        style={field.unit ? `padding-right: ${field.unit.length * 7.5 + 22}px` : undefined}
        aria-invalid={!!error}
        aria-describedby="{fid}-hint"
      />
      {#if field.unit}<span class="suf" aria-hidden="true">{field.unit}</span>{/if}
    </div>
  {:else if field.type === "bytes"}
    <div class="with-unit">
      <input
        id={fid}
        type="number"
        step="any"
        min="0"
        value={bytesShown}
        oninput={(e) => {
          const s = (e.currentTarget as HTMLInputElement).value;
          value = s === "" ? null : Math.round(Number(s) * unit);
        }}
        aria-invalid={!!error}
        aria-describedby="{fid}-hint"
      />
      <div class="unit-sel">
        <Select
          value={unit}
          options={UNITS}
          compact
          label={tr("Unidad")}
          onchange={(u) => {
            pickedUnit = u;
          }}
        />
      </div>
    </div>
  {:else if field.type === "secret"}
    <div class="with-unit">
      <input
        id={fid}
        type="password"
        autocomplete="new-password"
        bind:value={secretValue}
        placeholder={secretSet ? tr("Guardado. Escribí para reemplazar.") : tr("Sin cargar")}
        aria-invalid={!!error}
        aria-describedby="{fid}-hint"
      />
      {#if secretSet && onclearsecret}
        <button class="btn sm danger" onclick={onclearsecret}>{tr("Borrar")}</button>
      {/if}
    </div>
  {:else if field.type === "list"}
    <div class="chips-input" class:invalid={!!error}>
      {#each list as item, i (item)}
        <span class="chip item mono">{item}<button title={tr("Quitar {0}", item)} onclick={() => removeItem(i)}><X size={11} /></button></span>
      {/each}
      <input
        id={fid}
        bind:value={draft}
        placeholder={list.length ? tr("Agregar…") : tr("Escribí y apretá Enter")}
        onkeydown={(e) => {
          if (e.key === "Enter" || e.key === ",") {
            e.preventDefault();
            addItem();
          } else if (e.key === "Backspace" && !draft && list.length) removeItem(list.length - 1);
        }}
        onblur={addItem}
        aria-describedby="{fid}-hint"
      />
    </div>
  {:else}
    <input
      id={fid}
      type={field.type === "url" ? "url" : "text"}
      class:mono={field.type === "duration" || field.type === "url"}
      value={textValue}
      oninput={(e) => (value = (e.currentTarget as HTMLInputElement).value)}
      placeholder={field.type === "duration" ? tr("Por ejemplo 10s, 5m, 1h") : field.type === "url" ? "https://…" : ""}
      aria-invalid={!!error}
      aria-describedby="{fid}-hint"
    />
  {/if}

  {#if error}
    <span class="error" role="alert"><CircleAlert size={13} />{error}</span>
  {/if}
  <div class="hint-row">
    <span class="hint" class:clamp={!openHint} id="{fid}-hint" bind:this={hintEl}>{field.help}{#if def}{" "}<span class="def">{tr("Por defecto:")} <span class="mono">{def}{field.unit && field.type !== "duration" && field.type !== "bytes" ? ` ${field.unit}` : ""}</span>.</span>{/if}</span>
    {#if longHint || openHint}
      <button type="button" class="more" onclick={() => (openHint = !openHint)} aria-expanded={openHint} aria-controls="{fid}-hint">{openHint ? tr("menos") : tr("más")}</button>
    {/if}
  </div>
</div>

<style>
  .setting .label {
    min-height: 20px;
    white-space: nowrap;
  }
  .setting .label > label,
  .setting .label > span:first-child {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .help {
    display: inline-grid;
    color: var(--text-3);
    cursor: help;
    border-radius: 50%;
  }
  .help:hover,
  .help:focus-visible {
    color: var(--text-2);
  }
  .undo {
    width: 20px;
    height: 20px;
    margin-left: auto;
  }
  .dirty .label > label,
  .dirty .label > span:first-child {
    color: var(--text);
  }
  .dirty .label > label::after,
  .dirty .label > span:first-child::after {
    content: "";
    display: inline-block;
    width: 6px;
    height: 6px;
    margin-left: 6px;
    border-radius: 50%;
    background: var(--accent);
    vertical-align: 1px;
  }
  .with-unit {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .with-unit input {
    flex: 1;
    min-width: 0;
  }
  .unit-sel {
    flex: none;
  }
  .hint {
    line-height: 1.45;
  }
  .hint.clamp {
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .hint-row {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 1px;
  }
  .more {
    font-size: 12px;
    color: var(--text-2);
    text-decoration: underline;
    text-decoration-color: var(--line-strong);
    text-underline-offset: 2px;
  }
  .more:hover {
    color: var(--text);
  }
  .suffixed {
    position: relative;
  }
  .suf {
    position: absolute;
    right: 11px;
    top: 50%;
    translate: 0 -50%;
    color: var(--text-3);
    font-size: 12.5px;
    pointer-events: none;
    white-space: nowrap;
  }
  .def {
    color: var(--text-2);
  }
  .chips-input {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 5px;
    min-height: 30px;
    padding: 4px 6px;
    background: var(--surface-3);
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
  }
  .chips-input:hover {
    border-color: var(--line-strong);
  }
  .chips-input:focus-within {
    border-color: var(--accent-line);
    box-shadow: 0 0 0 2px var(--ring);
  }
  .chips-input.invalid {
    border-color: var(--crit);
  }
  .chips-input input {
    flex: 1;
    min-width: 120px;
    height: 22px;
    border: 0;
    background: none;
    box-shadow: none;
    padding: 0 4px;
  }
  .item {
    color: var(--text);
    padding-right: 3px;
  }
  .item button {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 50%;
    color: var(--text-2);
  }
  .item button:hover {
    background: var(--hover);
    color: var(--crit);
  }
</style>
