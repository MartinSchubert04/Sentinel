<script lang="ts">
  // Settings → Theme: el tema y el color de acento. Se guardan en este navegador, no en
  // el server.
  import { Palette, Check, Pipette } from "@lucide/svelte";
  import { THEMES, theme, setTheme } from "../../lib/theme.svelte";
  import { ACCENTS, accent, accentHex, setAccent } from "../../lib/accent.svelte";
  import { tr } from "../../lib/i18n";

  // El blanco del tema actual, para pintar la muestra de "Blanco" y el valor inicial del
  // selector libre.
  let white = $state("#e4e4e4");
  $effect(() => {
    theme.id;
    white = getComputedStyle(document.documentElement).getPropertyValue("--accent-white").trim() || "#e4e4e4";
  });
  const custom = $derived(/^#/.test(accent.value));
  const current = $derived(accentHex(accent.value) ?? white);

  function accentKey(e: KeyboardEvent) {
    const i = ACCENTS.findIndex((a) => a.id === accent.value);
    let n = -1;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") n = (i + 1) % ACCENTS.length;
    else if (e.key === "ArrowLeft" || e.key === "ArrowUp") n = (i - 1 + ACCENTS.length) % ACCENTS.length;
    if (n < 0) return;
    e.preventDefault();
    setAccent(ACCENTS[n].id);
    (e.currentTarget as HTMLElement).querySelector<HTMLElement>(`[data-accent-id="${ACCENTS[n].id}"]`)?.focus();
  }

  function key(e: KeyboardEvent) {
    const i = THEMES.findIndex((t) => t.id === theme.id);
    let n = -1;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") n = (i + 1) % THEMES.length;
    else if (e.key === "ArrowLeft" || e.key === "ArrowUp") n = (i - 1 + THEMES.length) % THEMES.length;
    if (n < 0) return;
    e.preventDefault();
    setTheme(THEMES[n].id);
    (e.currentTarget as HTMLElement).querySelector<HTMLElement>(`[data-theme-id="${THEMES[n].id}"]`)?.focus();
  }
</script>

<section class="panel">
  <div class="panel-head">
    <Palette size={15} />
    <div>
      <h2>Theme</h2>
      <p class="sub">{tr("Colores de la interfaz. Se guarda en este navegador: cada equipo puede tener el suyo.")}</p>
    </div>
  </div>
  <div class="panel-body">
    <div class="themes" role="radiogroup" aria-label="Theme" tabindex="-1" onkeydown={key}>
      {#each THEMES as t (t.id)}
        {@const on = t.id === theme.id}
        <button
          class="theme"
          class:on
          role="radio"
          aria-checked={on}
          tabindex={on ? 0 : -1}
          data-theme-id={t.id}
          onclick={() => setTheme(t.id)}
        >
          <span class="preview" style="background: {t.swatch[0]}" aria-hidden="true">
            <span class="side" style="background: {t.swatch[1]}"></span>
            <span class="card" style="background: {t.swatch[1]}">
              <span class="ln" style="background: {t.swatch[2]}"></span>
              <span class="ln short" style="background: {t.swatch[2]}; opacity: 0.45"></span>
              <span class="dot" style="background: {t.swatch[3]}"></span>
            </span>
          </span>
          <span class="txt">
            <span class="name">{t.name}{#if on}<Check size={13} />{/if}</span>
            <span class="meta">{t.desc}</span>
          </span>
        </button>
      {/each}
    </div>
  </div>
</section>

<section class="panel">
  <div class="panel-head">
    <Pipette size={15} />
    <div>
      <h2>{tr("Acento")}</h2>
      <p class="sub">{tr("El color de lo activo, el foco y el botón principal. Blanco es el de cada tema; los estados (online, error) no cambian.")}</p>
    </div>
  </div>
  <div class="panel-body accents">
    <div class="swatches" role="radiogroup" aria-label={tr("Color de acento")} tabindex="-1" onkeydown={accentKey}>
      {#each ACCENTS as a (a.id)}
        {@const on = a.id === accent.value}
        <button
          class="sw"
          class:on
          role="radio"
          aria-checked={on}
          tabindex={on || (custom && a.id === "white") ? 0 : -1}
          data-accent-id={a.id}
          title={a.name}
          onclick={() => setAccent(a.id)}
        >
          <span class="chipc" style="background: {a.hex ?? white}">{#if on}<Check size={12} strokeWidth={3} />{/if}</span>
          <span class="nm">{a.name}</span>
        </button>
      {/each}
      <label class="sw free" class:on={custom} title={tr("Elegir cualquier color")}>
        <input type="color" value={current} oninput={(e) => setAccent((e.currentTarget as HTMLInputElement).value)} aria-label={tr("Color libre")} />
        <span class="nm">{tr("Otro")}{#if custom}&nbsp;<span class="meta">{accent.value}</span>{/if}</span>
      </label>
    </div>
    <div class="preview-row" aria-hidden="true">
      <span class="btn primary sm">{tr("Guardar")}</span>
      <span class="chip accent">{tr("activo")}</span>
      <span class="cur">{tr("▍ fila con cursor")}</span>
    </div>
  </div>
</section>

<style>
  section + section {
    margin-top: 14px;
  }
  .accents {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .swatches {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .sw {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: 30px;
    padding: 0 10px 0 5px;
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
    background: var(--surface-3);
    color: var(--text-2);
    cursor: pointer;
    transition: border-color 0.12s, color 0.12s;
  }
  .sw:hover {
    border-color: var(--line-strong);
    color: var(--text);
  }
  .sw.on {
    border-color: var(--accent-line);
    color: var(--text);
  }
  .chipc {
    display: grid;
    place-items: center;
    width: 18px;
    height: 18px;
    border-radius: var(--radius-sm);
    color: var(--accent-ink);
    box-shadow: inset 0 0 0 1px rgba(0, 0, 0, 0.25);
  }
  .free input {
    width: 20px;
    height: 20px;
    padding: 0;
    border: 0;
    background: none;
  }
  .free input::-webkit-color-swatch-wrapper {
    padding: 0;
  }
  .free input::-webkit-color-swatch {
    border: 0;
    border-radius: var(--radius-sm);
  }
  .preview-row {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .cur {
    padding: 2px 10px 2px 0;
    background: var(--sel);
    color: var(--text);
  }
  .cur::first-letter {
    color: var(--accent);
  }
  .themes {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
    gap: 10px;
  }
  .theme {
    display: flex;
    flex-direction: column;
    gap: 9px;
    padding: 8px;
    text-align: left;
    border: 1px solid var(--line);
    border-radius: var(--radius);
    background: var(--surface-3);
    transition:
      border-color 0.15s,
      transform 0.18s cubic-bezier(0.2, 0.8, 0.2, 1),
      box-shadow 0.15s;
  }
  .theme:hover {
    border-color: var(--line-strong);
    transform: translateY(-1px);
  }
  .theme.on {
    border-color: var(--accent-line);
    box-shadow: 0 0 0 2px var(--ring);
  }
  .preview {
    position: relative;
    display: block;
    height: 70px;
    border-radius: var(--radius-sm);
    overflow: hidden;
    border: 1px solid rgba(255, 255, 255, 0.06);
  }
  .side {
    position: absolute;
    left: 0;
    top: 0;
    bottom: 0;
    width: 26%;
    filter: brightness(0.8);
  }
  .card {
    position: absolute;
    left: 34%;
    right: 8%;
    top: 14px;
    bottom: 14px;
    border-radius: 5px;
    padding: 8px;
    display: flex;
    flex-direction: column;
    gap: 5px;
  }
  .ln {
    display: block;
    height: 4px;
    width: 70%;
    border-radius: 2px;
  }
  .ln.short {
    width: 45%;
  }
  .dot {
    position: absolute;
    right: 8px;
    bottom: 8px;
    width: 10px;
    height: 10px;
    border-radius: 50%;
  }
  .txt {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 0 2px 2px;
  }
  .name {
    display: flex;
    align-items: center;
    gap: 6px;
    font-weight: 600;
    color: var(--text);
  }
  .name :global(svg) {
    color: var(--accent);
  }
</style>
