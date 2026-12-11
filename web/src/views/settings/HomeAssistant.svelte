<script lang="ts">
  // Settings → Hosts → Usar en Home Assistant: arma el package de HA de un equipo
  // (GET /api/hosts/{id}/ha-package.yaml) con sensores REST que leen Sentinel. Con el mismo
  // prefijo que el host que tenía la integración Glances, los entity_id quedan iguales y los
  // paneles de HA siguen andando sin tocarlos.
  import { untrack } from "svelte";
  import { House, Copy, Check, RefreshCw } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import Drawer from "../../components/Drawer.svelte";
  import Switch from "../../components/Switch.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { has } from "../../lib/app.svelte";
  import type { HostSummary } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  const hosts = resource(() => get<HostSummary[]>("/api/hosts"));

  let host = $state<HostSummary | null>(null);
  let prefix = $state("");
  let url = $state(location.origin);
  let scan = $state(30);
  let tariff = $state(true);
  let yaml = $state("");
  let error = $state("");
  let loading = $state(false);
  let copied = $state(false);
  const scanOk = $derived(Number.isInteger(scan) && scan >= 10 && scan <= 3600);

  function open(h: HostSummary) {
    host = h;
    prefix = h.name;
    yaml = "";
    error = "";
    copied = false;
  }

  let seq = 0;
  async function load(h: HostSummary, p: string, u: string, s: number, t: boolean) {
    const my = ++seq;
    loading = true;
    error = "";
    const q = new URLSearchParams({ prefix: p.trim() || h.name, url: u.trim(), scan: String(s), tariff: t ? "1" : "0" });
    try {
      const res = await fetch(`/api/hosts/${encodeURIComponent(h.id)}/ha-package.yaml?${q}`);
      const text = await res.text();
      if (my !== seq) return;
      if (!res.ok) {
        let msg = `Error ${res.status}`;
        try {
          msg = JSON.parse(text).error ?? msg;
        } catch {
          /* no era JSON */
        }
        throw new Error(msg);
      }
      yaml = text;
    } catch (e) {
      if (my === seq) error = e instanceof TypeError ? tr("Sin respuesta del server") : (e as Error).message;
    } finally {
      if (my === seq) loading = false;
    }
  }

  // Se regenera al cambiar algo, con una pausa para no pedir en cada tecla (yaml no cuenta:
  // lo escribe load).
  $effect(() => {
    if (!host || !scanOk) return;
    const args = [host, prefix, url, scan, tariff] as const;
    const t = setTimeout(() => load(...args), untrack(() => yaml) ? 400 : 0);
    return () => clearTimeout(t);
  });

  const fileName = $derived(host ? `sentinel_${host.id}.yaml` : "");

  async function copy() {
    try {
      await navigator.clipboard.writeText(yaml);
      copied = true;
      setTimeout(() => (copied = false), 2000);
    } catch {
      toast(tr("No se pudo copiar: seleccionalo y copialo a mano"), "crit");
    }
  }
</script>

<section class="panel">
  <div class="panel-head">
    <div>
      <h2>{tr("Usar en Home Assistant")}</h2>
      <p class="sub">{tr("Sensores REST de Home Assistant que leen los datos de un host desde Sentinel. Reemplazan a la integración Glances: con el mismo prefijo, los entity_id quedan iguales.")}</p>
    </div>
  </div>
  {#if hosts.loading}
    <div class="panel-body"><span class="skeleton" style="height: 60px"></span></div>
  {:else if hosts.error && !hosts.data}
    <div class="panel-body"><Banner text={tr("No se pudo cargar la lista: {0}", hosts.error)} retry={hosts.reload} /></div>
  {:else if !hosts.data?.length}
    <p class="panel-body muted">{tr("Todavía no hay hosts.")}</p>
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Host</th><th>Id</th><th><span class="sr-only">{tr("Acciones")}</span></th></tr></thead>
        <tbody>
          {#each hosts.data as h (h.id)}
            <tr>
              <td>{h.name}</td>
              <td class="mono muted">{h.id}</td>
              <td class="actions"><button class="btn sm" onclick={() => open(h)}><House size={13} /> {tr("Usar en Home Assistant")}</button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

{#if host}
  <Drawer title={tr("{0} en Home Assistant", host.name)} onclose={() => (host = null)} width={720}>
    <ol class="steps">
      <li>{tr("Copiá el YAML de abajo a")} <span class="mono">config/packages/{fileName}</span> {tr("en Home Assistant. Si no usás packages, agregá a")} <span class="mono">configuration.yaml</span>: <span class="mono">homeassistant: packages: !include_dir_named packages</span>.</li>
      <li>{tr("Si este host estaba en la integración Glances, quitala (Ajustes → Dispositivos y servicios → Glances → Eliminar). Así los entity_id quedan libres y los sensores nuevos los toman.")}</li>
      <li>{tr("Reiniciá Home Assistant. Al lado de cada nombre del YAML está el entity_id que va a tener el sensor.")}</li>
    </ol>

    <label class="field">
      <span class="label">{tr("Prefijo de los nombres")}</span>
      <input bind:value={prefix} placeholder={host.name} />
      <span class="hint">{tr("Va adelante de cada nombre y de él sale el entity_id. Para conservar los de Glances, poné el host que tenía configurado (por ejemplo")} <span class="mono">192.0.2.10</span> o <span class="mono">host.docker.internal</span>).</span>
    </label>
    <label class="field">
      <span class="label">{tr("Dirección de Sentinel para Home Assistant")}</span>
      <input bind:value={url} class="mono" placeholder="http://192.0.2.10:8787" />
      <span class="hint">{tr("Cómo llega Home Assistant a Sentinel. Si HA corre en Docker en el mismo server, suele ser")} <span class="mono">http://host.docker.internal:8787</span>{tr(". Esa dirección tiene que estar en Settings → General → Nombres permitidos.")}</span>
    </label>
    <label class="field">
      <span class="label">{tr("Cada cuánto lee HA")}</span>
      <input type="number" min="10" max="3600" bind:value={scan} aria-invalid={!scanOk} />
      <span class="hint">{tr("Segundos entre lecturas (")}<span class="mono">scan_interval</span>{tr("). Cada lectura le pide a Sentinel el detalle del host por un rato (Settings → Hosts → Detalle para Home Assistant): conviene que ese tiempo sea el doble de este.")}</span>
    </label>
    {#if has("billing")}
      <div class="field">
        <Switch bind:checked={tariff}>{tr("Sumar los sensores de la tarifa")}</Switch>
        <span class="hint">{tr("Precio final del próximo kWh, impuestos de la factura y factura proyectada, de Energía → Facturas. Van una sola vez: si armás el package de otro host, apagalo ahí.")}</span>
      </div>
    {/if}

    <div class="field">
      <div class="yaml-head">
        <span class="label">Package</span>
        {#if loading}<span class="muted small"><RefreshCw size={12} class="spin" /> {tr("Generando…")}</span>{/if}
      </div>
      {#if error}
        <Banner text={error} retry={() => host && load(host, prefix, url, scan, tariff)} />
      {:else if !yaml}
        <span class="skeleton" style="height: 240px"></span>
        <span class="hint">{tr("Si el host no mandó todavía el detalle (discos, interfaces, sensores), se espera hasta 15 s.")}</span>
      {:else}
        <pre class="yaml">{yaml}</pre>
      {/if}
    </div>

    {#snippet footer()}
      <span style="flex: 1"></span>
      <button class="btn" onclick={() => (host = null)}>{tr("Cerrar")}</button>
      <button class="btn primary" onclick={copy} disabled={!yaml || loading}>
        {#if copied}<Check size={13} /> {tr("Copiado")}{:else}<Copy size={13} /> {tr("Copiar YAML")}{/if}
      </button>
    {/snippet}
  </Drawer>
{/if}

<style>
  .actions {
    text-align: right;
  }
  .steps {
    margin: 0 0 16px;
    padding-left: 20px;
    display: grid;
    gap: 6px;
    line-height: 1.5;
  }
  .yaml-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  .small {
    font-size: 12px;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .yaml {
    margin: 0;
    padding: 10px 12px;
    max-height: 420px;
    overflow: auto;
    background: var(--bg);
    border: 1px solid var(--line-strong);
    border-radius: var(--radius-sm);
    font-family: var(--mono);
    font-size: 12px;
    line-height: 1.5;
    white-space: pre;
    user-select: all;
  }
  :global(.spin) {
    animation: spin 1s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
