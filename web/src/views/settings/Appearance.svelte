<script lang="ts">
  // Settings → Apariencia: el tema de la interfaz. Se guarda en este navegador, no en el server.
  import { Palette, Check } from "@lucide/svelte";
  import { THEMES, theme, setTheme } from "../../lib/theme.svelte";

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
      <h2>Tema</h2>
      <p class="sub">Colores de la interfaz. Se guarda en este navegador: cada equipo puede tener el suyo.</p>
    </div>
  </div>
  <div class="panel-body">
    <div class="themes" role="radiogroup" aria-label="Tema" tabindex="-1" onkeydown={key}>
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

<style>
  .themes {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(190px, 1fr));
    gap: 12px;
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
    border-color: var(--accent);
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 22%, transparent);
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
