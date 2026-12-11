<script lang="ts">
  // Settings → Hogar: el estado de la conexión con Home Assistant (versión, usuario y
  // permisos que faltan), arriba de los campos.
  import Banner from "../../components/Banner.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { get } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { subscribe } from "../../lib/stream.svelte";
  import { tick } from "../../lib/now.svelte";
  import { ago, num } from "../../lib/format";
  import type { HomeStatus } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  const status = resource(() => get<HomeStatus>("/api/home/status"), { every: 5_000 });
  $effect(() => subscribe<HomeStatus>("home.status", (s) => status.set(s)));
  const s = $derived(status.data);

  const LABEL: Record<string, string> = {
    connected: tr("Conectado"),
    connecting: tr("Conectando…"),
    unconfigured: tr("Sin configurar"),
    error: tr("Sin conexión"),
    auth_invalid: tr("Token rechazado"),
  };
  const tone = $derived(!s ? "info" : s.state === "connected" ? "ok" : s.state === "connecting" ? "info" : s.state === "unconfigured" ? "warn" : "crit");
</script>

<section class="panel">
  <div class="panel-head">
    <h2>{tr("Conexión con Home Assistant")}</h2>
    <span class="grow"></span>
    {#if s}<StateBadge {tone} label={LABEL[s.state] ?? s.state} />{/if}
  </div>
  <div class="panel-body">
    {#if status.loading}
      <span class="skeleton" style="height: 60px"></span>
    {:else if status.error && !s}
      <Banner text={tr("No se pudo leer el estado: {0}", status.error)} retry={status.reload} />
    {:else if s}
      {#if s.state === "unconfigured"}
        <p class="muted small">{tr("Falta el token. Crealo en HA con el usuario de Sentinel (perfil → Seguridad → Tokens de acceso de larga duración), pegalo abajo en \"Token de acceso\" y guardá: se conecta enseguida.")}</p>
      {:else}
        {#if s.error}<div class="gap"><Banner tone={s.state === "connecting" ? "info" : "crit"} text={s.error} /></div>{/if}
        <dl class="kv">
          <dt>{tr("Dirección")}</dt>
          <dd class="mono">{s.url}</dd>
          <dt>{tr("Estado")}</dt>
          <dd>{LABEL[s.state] ?? s.state}{#if s.since}<span class="meta gapl">{ago(s.since, tick.now)}</span>{/if}</dd>
          {#if s.ha_version}<dt>{tr("Versión de HA")}</dt><dd class="mono">{s.ha_version}</dd>{/if}
          {#if s.user}
            <dt>{tr("Usuario")}</dt>
            <dd>{s.user.name}<span class="meta gapl">{s.user.is_admin ? tr("administrador") : tr("sin administrador")}</span></dd>
          {/if}
          {#if s.state === "connected"}
            <dt>{tr("Entidades")}</dt>
            <dd class="num">{num(s.entities)} <span class="meta">{tr("· {0} con historia propia", num(s.tracked))}</span></dd>
            <dt>{tr("Estados")}</dt>
            <dd>{s.mode === "subscribe_entities" ? tr("Solo los cambios (subscribe_entities)") : tr("Eventos state_changed (HA sin subscribe_entities)")}</dd>
          {/if}
        </dl>
        {#if s.missing.length}
          <div class="missing">
            <h3>{tr("Permisos que faltan")}</h3>
            <p class="muted small">{tr("Sentinel sigue con lo demás y oculta lo que depende de esto. No hace falta hacer administrador al usuario.")}</p>
            <ul>
              {#each s.missing as x (x.command)}
                <li>
                  <StateBadge tone="warn" label={x.reason === "unauthorized" ? tr("Sin permiso") : x.reason === "unknown_command" ? tr("No existe en esta versión") : tr("Falló")} />
                  <span>{x.what || x.command}</span>
                  <span class="meta mono">{x.command}</span>
                </li>
              {/each}
            </ul>
          </div>
        {:else if s.state === "connected"}
          <p class="ok"><StateBadge tone="ok" label={tr("El usuario puede leer todo lo que usa Sentinel.")} /></p>
        {/if}
      {/if}
    {/if}
  </div>
</section>

<style>
  .small {
    font-size: 12.5px;
  }
  .gap {
    margin-bottom: 12px;
  }
  .kv {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 6px 16px;
    margin: 0;
    font-size: 13px;
  }
  .kv dt {
    color: var(--text-2);
  }
  .kv dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .gapl {
    margin-left: 6px;
  }
  .missing {
    margin-top: 14px;
    padding-top: 12px;
    border-top: 1px solid var(--line);
  }
  .missing h3 {
    font-size: 13px;
    font-weight: 600;
  }
  .missing ul {
    list-style: none;
    margin: 8px 0 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 13px;
  }
  .missing li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 10px;
  }
  .ok {
    margin-top: 12px;
  }
</style>
