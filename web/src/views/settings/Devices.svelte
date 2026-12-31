<script lang="ts">
  // Settings → Hosts → Placas: el alta genera el token y arma el sentinel_config.h para el
  // primer flasheo por USB. Necesita la dirección para las placas (hosts.device_listen).
  import { Plus, Trash2, Copy, Check, CircuitBoard } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import Empty from "../../components/Empty.svelte";
  import Drawer from "../../components/Drawer.svelte";
  import { get, post, del, errText } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { ask } from "../../lib/confirm.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { tick } from "../../lib/now.svelte";
  import { ago, dayYear, slugId } from "../../lib/format";
  import { href } from "../../lib/router.svelte";
  import type { Agent } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  const agents = resource(() => get<Agent[]>("/api/hosts/agents"), { every: 30_000 });
  const list = $derived((agents.data ?? []).filter((a) => a.kind === "device"));

  let open = $state(false);
  let form = $state({ id: "", name: "" });
  let touched = false;
  let error = $state("");
  let saving = $state(false);
  let created = $state<Agent | null>(null);
  let copied = $state(false);

  function start() {
    form = { id: "", name: "" };
    touched = false;
    error = "";
    created = null;
    open = true;
  }
  function close() {
    open = false;
    created = null;
  }

  async function create(e: SubmitEvent) {
    e.preventDefault();
    saving = true;
    error = "";
    try {
      created = await post<Agent>("/api/hosts/agents", { ...$state.snapshot(form), kind: "device" });
      agents.reload();
    } catch (err) {
      error = errText(err);
    } finally {
      saving = false;
    }
  }

  const config = $derived(
    created
      ? `#pragma once

#define SENTINEL_WIFI_SSID "${tr("tu-red")}"
#define SENTINEL_WIFI_PASSWORD "${tr("tu-clave")}"
#define SENTINEL_URL "${created.device_url}"
#define SENTINEL_TOKEN "${created.token}"

// ${tr("Para `pio run -t ota`")}
#define SENTINEL_UPLOAD_URL "${location.origin}"
#define SENTINEL_ID "${created.id}"
`
      : "",
  );

  async function copy() {
    try {
      await navigator.clipboard.writeText(config);
      copied = true;
      setTimeout(() => (copied = false), 2000);
    } catch {
      toast(tr("No se pudo copiar: seleccionalo y copialo a mano"), "crit");
    }
  }

  async function remove(a: Agent) {
    if (!(await ask({ title: tr("¿Borrar la placa \"{0}\"?", a.name), body: tr("Su token deja de valer y se borra su firmware guardado. Para volver a usarla hay que darla de alta y flashearla por USB."), confirm: tr("Borrar"), danger: true }))) return;
    try {
      await del(`/api/hosts/agents/${encodeURIComponent(a.id)}`);
      toast(tr("Placa borrada"));
      agents.reload();
    } catch (e) {
      toast(errText(e), "crit", 5000);
    }
  }
</script>

<section class="panel">
  <div class="panel-head">
    <div>
      <h2>{tr("Placas")}</h2>
      <p class="sub">{tr("ESP32 con la librería sentinel-esp: mandan su estado y sus logs, y se actualizan por WiFi desde su detalle en Hosts.")}</p>
    </div>
    <span class="grow"></span>
    <button class="btn sm" onclick={start}><Plus size={14} /> {tr("Agregar placa")}</button>
  </div>
  {#if agents.loading}
    <div class="panel-body"><span class="skeleton" style="height: 60px"></span></div>
  {:else if agents.error && !agents.data}
    <div class="panel-body"><Banner text={tr("No se pudo cargar la lista: {0}", agents.error)} retry={agents.reload} /></div>
  {:else if !list.length}
    <Empty icon={CircuitBoard} title={tr("No hay placas")} text={tr("Cargá primero la dirección para las placas, más arriba. Después agregá una para generar su token y su configuración.")} />
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>{tr("Nombre")}</th><th>Id</th><th>{tr("Último dato")}</th><th>{tr("Alta")}</th><th><span class="sr-only">{tr("Acciones")}</span></th></tr></thead>
        <tbody>
          {#each list as a (a.id)}
            <tr>
              <td>{#if a.last_seen}<a href={href("hosts", a.id)}>{a.name}</a>{:else}{a.name}{/if}</td>
              <td class="mono muted">{a.id}</td>
              <td>{a.last_seen ? ago(a.last_seen, tick.now) : tr("Nunca")}</td>
              <td>{dayYear(a.created)}</td>
              <td class="actions"><button class="icon-btn del" title={tr("Borrar")} aria-label={tr("Borrar {0}", a.name)} onclick={() => remove(a)}><Trash2 size={14} /></button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

{#if open}
  <Drawer title={created ? tr("{0}: configuración", created.name) : tr("Agregar placa")} onclose={close} width={560}>
    {#if !created}
      {#if error}<Banner text={error} />{/if}
      <form id="device-form" class="form" onsubmit={create}>
        <label class="field">
          <span class="label">{tr("Nombre")}</span>
          <input bind:value={form.name} oninput={() => !touched && (form.id = slugId(form.name))} placeholder={tr("Pantalla e-ink")} />
        </label>
        <label class="field">
          <span class="label">Id</span>
          <input bind:value={form.id} oninput={() => (touched = true)} class="mono" required placeholder="eink" />
          <span class="hint">{tr("Minúsculas, números, guiones y guiones bajos.")}</span>
        </label>
      </form>
    {:else}
      <Banner tone="warn" text={tr("Copiá esto ahora: el token no se vuelve a mostrar.")} />
      <div class="field">
        <span class="label">include/sentinel_config.h</span>
        <pre class="cmd">{config}</pre>
        <div>
          <button class="btn sm" onclick={copy}>{#if copied}<Check size={13} /> {tr("Copiado")}{:else}<Copy size={13} /> {tr("Copiar")}{/if}</button>
        </div>
        <span class="hint">{tr("Guardalo en el proyecto con tu red de 2,4 GHz, sumalo al .gitignore y flasheá la placa una vez por USB. Después alcanza con \"pio run -t ota\".")} <a href="https://github.com/MartinSchubert04/sentinel-esp" target="_blank" rel="noreferrer">sentinel-esp</a></span>
      </div>
    {/if}
    {#snippet footer()}
      <span style="flex: 1"></span>
      {#if created}
        <button class="btn primary" onclick={close}>{tr("Listo")}</button>
      {:else}
        <button class="btn" onclick={close}>{tr("Cancelar")}</button>
        <button class="btn primary" type="submit" form="device-form" disabled={saving || !form.id}>{saving ? tr("Creando…") : tr("Crear y ver el token")}</button>
      {/if}
    {/snippet}
  </Drawer>
{/if}

<style>
  .actions {
    width: 48px;
    text-align: right;
  }
  .del:hover {
    color: var(--crit);
  }
  .form {
    display: contents;
  }
  .cmd {
    margin: 0;
    padding: 10px 12px;
    background: var(--bg);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-sm);
    white-space: pre-wrap;
    word-break: break-all;
    line-height: 1.5;
    user-select: all;
  }
</style>
