<script lang="ts">
  // Settings: las secciones que describe el backend (core.Section/Field), dibujadas en
  // forma genérica, más paneles propios: Enchufes, Agentes, Home Assistant, Theme y Datos. Cada sección se guarda
  // por separado; los errores del PUT aparecen debajo de cada campo.
  import { Save } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import Banner from "../components/Banner.svelte";
  import SettingField from "../components/SettingField.svelte";
  import PlugsPanel from "./settings/Plugs.svelte";
  import AgentsPanel from "./settings/Agents.svelte";
  import DevicesPanel from "./settings/Devices.svelte";
  import HomeAssistantPanel from "./settings/HomeAssistant.svelte";
  import StoragePanel from "./settings/Storage.svelte";
  import AppearancePanel from "./settings/Appearance.svelte";
  import { ApiError, get, put, errText } from "../lib/api";
  import { has } from "../lib/app.svelte";
  import { resource } from "../lib/resource.svelte";
  import { toast } from "../lib/toast.svelte";
  import { href } from "../lib/router.svelte";
  import { SETTINGS_TABS } from "../lib/nav";
  import type { Section, SettingsDoc } from "../lib/types";
  import { tr, syncLang } from "../lib/i18n";

  let { tab }: { tab?: string } = $props();

  const doc = resource(() => get<SettingsDoc>("/api/core/settings"));

  let draft = $state<Record<string, unknown>>({});
  let secretDraft = $state<Record<string, string>>({});
  let errors = $state<Record<string, string>>({});
  let saving = $state<Record<string, boolean>>({});
  let sectionError = $state<Record<string, string>>({});
  let restartNote = $state<Record<string, boolean>>({});
  let loadedAt = 0;

  // Al llegar los valores (o recargarlos), el borrador arranca igual a lo guardado.
  $effect(() => {
    if (doc.data && doc.at !== loadedAt) {
      loadedAt = doc.at;
      draft = structuredClone($state.snapshot(doc.data.values));
    }
  });

  const moduleOf = (s: Section) => s.id.split(".")[0];
  const sections = $derived(doc.data?.sections ?? []);
  const tabs = $derived(
    SETTINGS_TABS.filter((t) => t.id === "core" || t.id === "datos" || t.id === "apariencia" || (t.module ? has(t.module) : false) || sections.some((s) => moduleOf(s) === t.id)),
  );
  const current = $derived(tabs.some((t) => t.id === tab) ? tab! : "core");
  const shown = $derived(sections.filter((s) => moduleOf(s) === current));

  const same = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
  const isDirty = (key: string) => !!doc.data && !same(draft[key], doc.data.values[key]);
  const sectionDirty = (s: Section) => s.fields.some((f) => (f.type === "secret" ? !!secretDraft[f.key] : isDirty(f.key)));
  const tabDirty = (id: string) => sections.some((s) => moduleOf(s) === id && sectionDirty(s));

  function discard(s: Section) {
    for (const f of s.fields) {
      if (f.type === "secret") secretDraft[f.key] = "";
      else draft[f.key] = structuredClone($state.snapshot(doc.data!.values[f.key]));
      delete errors[f.key];
    }
    sectionError[s.id] = "";
  }

  async function save(s: Section) {
    if (!doc.data) return;
    saving[s.id] = true;
    sectionError[s.id] = "";
    for (const f of s.fields) delete errors[f.key];
    const body: Record<string, unknown> = {};
    for (const f of s.fields) if (f.type !== "secret" && isDirty(f.key)) body[f.key] = $state.snapshot(draft[f.key]);
    const needsRestart = s.fields.some((f) => f.restart && (f.key in body || !!secretDraft[f.key]));
    try {
      if (Object.keys(body).length) {
        // La respuesta trae los valores normalizados (por ejemplo "10m" → 600).
        const r = await put<SettingsDoc>("/api/core/settings", body);
        for (const k of Object.keys(body)) {
          doc.data.values[k] = r.values[k];
          draft[k] = structuredClone(r.values[k]);
        }
        // El idioma cambia todos los textos: recarga la página (lib/i18n).
        if ("core.language" in body) syncLang(r.values["core.language"] as string);
      }
      for (const f of s.fields) {
        if (f.type !== "secret" || !secretDraft[f.key]) continue;
        try {
          await put("/api/core/secret", { key: f.key, value: secretDraft[f.key] });
          doc.data.secrets[f.key] = true;
          secretDraft[f.key] = "";
        } catch (e) {
          errors[f.key] = errText(e);
        }
      }
      if (!s.fields.some((f) => errors[f.key])) {
        toast(tr("{0}: guardado", s.title));
        restartNote[s.id] = needsRestart;
      }
    } catch (e) {
      if (e instanceof ApiError && e.errors) {
        Object.assign(errors, e.errors);
        sectionError[s.id] = tr("Hay campos con errores. No se guardó nada de esta sección.");
      } else sectionError[s.id] = errText(e);
    } finally {
      saving[s.id] = false;
    }
  }

  async function clearSecret(key: string) {
    try {
      await put("/api/core/secret", { key, value: "" });
      doc.data!.secrets[key] = false;
      secretDraft[key] = "";
      toast(tr("Secreto borrado"));
    } catch (e) {
      errors[key] = errText(e);
    }
  }

  function tabKey(e: KeyboardEvent) {
    const i = tabs.findIndex((t) => t.id === current);
    let n = -1;
    if (e.key === "ArrowDown") n = (i + 1) % tabs.length;
    else if (e.key === "ArrowUp") n = (i - 1 + tabs.length) % tabs.length;
    if (n < 0) return;
    e.preventDefault();
    location.hash = href("settings", tabs[n].id);
    requestAnimationFrame(() => (document.querySelector(`[data-tab="${tabs[n].id}"]`) as HTMLElement | null)?.focus());
  }
</script>

<PageHeader title="Settings" sub={tr("Todo lo que se puede configurar. Pasá el mouse por el (?) de cada campo para ver qué hace.")} />

<div class="layout">
  <div class="tabs" role="tablist" aria-orientation="vertical" aria-label={tr("Secciones de Settings")} tabindex="-1" onkeydown={tabKey}>
    {#each tabs as t (t.id)}
      <a
        class="tab"
        role="tab"
        data-tab={t.id}
        href={href("settings", t.id)}
        aria-selected={t.id === current}
        tabindex={t.id === current ? 0 : -1}
      >
        <span>{t.label}</span>
        {#if tabDirty(t.id)}<span class="dot" title={tr("Hay cambios sin guardar")}></span>{/if}
      </a>
    {/each}
  </div>

  <div class="body" role="tabpanel">
    {#if doc.loading}
      <div class="panel"><div class="panel-body"><span class="skeleton" style="height: 220px"></span></div></div>
    {:else if doc.error && !doc.data}
      <Banner text={tr("No se pudieron cargar los settings: {0}", doc.error)} retry={doc.reload} />
    {:else}
      {#if current === "home" && has("home")}{#await import("./settings/HomeStatus.svelte") then { default: HomeStatusPanel }}<HomeStatusPanel />{/await}{/if}
      {#if current === "alerts" && has("alerts")}{#await import("./settings/AlertChannels.svelte") then { default: AlertChannelsPanel }}<AlertChannelsPanel dirty={tabDirty("alerts")} />{/await}{/if}
      {#each shown as s (s.id)}
        {@const dirty = sectionDirty(s)}
        <section class="panel">
          <div class="panel-head">
            <div>
              <h2>{s.title}</h2>
              {#if s.help}<p class="sub">{s.help}</p>{/if}
            </div>
          </div>
          <div class="panel-body">
            {#if sectionError[s.id]}<div class="gap"><Banner text={sectionError[s.id]} /></div>{/if}
            {#if restartNote[s.id]}<div class="gap"><Banner tone="info" text={tr("Guardado. Algunos cambios se aplican recién al reiniciar Sentinel.")} /></div>{/if}
            <div class="form-grid fields">
              {#each s.fields as f (f.key)}
                <SettingField
                  field={f}
                  bind:value={draft[f.key]}
                  bind:secretValue={secretDraft[f.key]}
                  secretSet={!!doc.data?.secrets[f.key]}
                  error={errors[f.key]}
                  dirty={f.type === "secret" ? !!secretDraft[f.key] : isDirty(f.key)}
                  onreset={() => {
                    if (f.type === "secret") secretDraft[f.key] = "";
                    else draft[f.key] = structuredClone($state.snapshot(doc.data!.values[f.key]));
                    delete errors[f.key];
                  }}
                  onclearsecret={() => clearSecret(f.key)}
                />
              {/each}
            </div>
          </div>
          <div class="actions" class:on={dirty}>
            <span class="meta">{dirty ? tr("Hay cambios sin guardar.") : tr("Sin cambios.")}</span>
            <button class="btn sm" onclick={() => discard(s)} disabled={!dirty || saving[s.id]}>{tr("Descartar")}</button>
            <button class="btn sm primary" onclick={() => save(s)} disabled={!dirty || saving[s.id]}><Save size={13} /> {saving[s.id] ? tr("Guardando…") : tr("Guardar")}</button>
          </div>
        </section>
      {/each}

      {#if current === "power" && has("power")}<PlugsPanel />{/if}
      {#if current === "hosts" && has("hosts")}<AgentsPanel /><DevicesPanel /><HomeAssistantPanel />{/if}
      {#if current === "datos"}<StoragePanel />{/if}
      {#if current === "apariencia"}<AppearancePanel />{/if}

      {#if !shown.length && !["power", "hosts", "datos", "apariencia"].includes(current)}
        <div class="panel"><p class="panel-body muted">{tr("Este módulo no tiene nada para configurar.")}</p></div>
      {/if}
    {/if}
  </div>
</div>

<style>
  .layout {
    display: grid;
    grid-template-columns: 170px minmax(0, 1fr);
    gap: 14px;
    align-items: start;
  }
  @media (max-width: 760px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }
    .tabs {
      flex-direction: row !important;
      overflow-x: auto;
      position: static !important;
    }
  }
  /* Pestañas como un árbol chico, con el mismo activo que la sidebar. */
  .tabs {
    position: sticky;
    top: 0;
    display: flex;
    flex-direction: column;
    padding: 4px 0;
    border: 1px solid var(--line);
    border-radius: var(--radius);
    background: var(--sidebar);
  }
  .tab {
    position: relative;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    height: 26px;
    padding: 0 10px 0 12px;
    color: var(--text-2);
    text-decoration: none;
    white-space: nowrap;
  }
  .tab:hover {
    background: var(--hover);
    color: var(--text);
    text-decoration: none;
  }
  .tab[aria-selected="true"] {
    background: var(--sel);
    color: var(--text);
    font-weight: 600;
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--accent);
  }
  .body {
    display: flex;
    flex-direction: column;
    gap: 14px;
    min-width: 0;
  }
  .panel-head .sub {
    margin-top: 2px;
  }
  .fields {
    grid-template-columns: repeat(auto-fill, minmax(280px, 1fr));
    gap: 14px 20px;
  }
  .gap {
    margin-bottom: 12px;
  }
  .actions {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
    padding: 6px 12px;
    border-top: 1px solid var(--line);
  }
  .actions .meta {
    margin-right: auto;
  }
  .actions.on .meta {
    color: var(--text-2);
  }
</style>
