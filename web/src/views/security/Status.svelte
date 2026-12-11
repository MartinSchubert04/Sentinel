<script lang="ts">
  // Encabezado de Seguridad: la nota y el score (con cómo se calcula), las cuentas por
  // severity, cuándo fue el último escaneo y el próximo, y los botones para escanear.
  import { RefreshCw, Radar, Bug } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { security, loadSecurity, scanSecurity } from "../../lib/security.svelte";
  import { tick } from "../../lib/now.svelte";
  import { ago, duration, num } from "../../lib/format";
  import { took, TRIGGER } from "./common";
  import { tr, locale } from "../../lib/i18n";

  const s = $derived(security.data);
  const tone = $derived(!s ? "off" : s.grade === "A" || s.grade === "B" ? "ok" : s.grade === "C" ? "warn" : "crit");

  let asked = $state({ scan: false, lan: false, cve: false });
  async function run(kind: "scan" | "lan" | "cve") {
    asked[kind] = true;
    try {
      await scanSecurity(kind === "lan" ? { lan_ports: true } : kind === "cve" ? { cves: true } : {});
    } finally {
      asked[kind] = false;
    }
  }

  const lastLine = $derived.by(() => {
    if (!s?.last_scan) return tr("Todavía no hubo ningún escaneo");
    return tr("Último escaneo {0} (tardó {1})", ago(s.last_scan.ended, tick.now), took(s.last_scan.took_ms));
  });
  const nextLine = $derived.by(() => {
    if (!s || s.running || s.next_at == null) return "";
    const left = (s.next_at - tick.now) / 1000;
    return left > 60 ? tr("próximo en {0}", duration(left)) : tr("próximo en un rato");
  });
  const lastTitle = $derived(
    s?.last_scan
      ? tr("Empezó {0} ({1}). Se escanea cada {2}; se cambia en Settings → Seguridad.", new Date(s.last_scan.started).toLocaleString(locale), TRIGGER[s.last_scan.trigger] ?? s.last_scan.trigger, duration(s.every))
      : "",
  );

  const lanTitle = $derived.by(() => {
    if (!s) return "";
    if (!s.lan_scan.available) return s.lan_scan.error || tr("No está nmap en el server: instalalo para escanear los puertos de la LAN.");
    const last = s.lan_scan.ended ? tr(" Último: {0}.", ago(s.lan_scan.ended, tick.now)) : "";
    return tr("Corre nmap -F contra cada device de la red, de a uno. Tarda unos minutos.{0}", last);
  });
  const cveTitle = $derived.by(() => {
    if (!s) return "";
    if (!s.cve.tool) return tr("Instalá trivy o grype en el server");
    const last = s.cve.last_at ? tr(" Último: {0}.", ago(s.cve.last_at, tick.now)) : "";
    return tr("Busca vulnerabilidades conocidas en las imágenes de Docker con {0}.{1}", s.cve.tool, last);
  });
</script>

<section class="panel status">
  {#if !security.ready}
    <div class="panel-body"><span class="skeleton" style="height: 74px"></span></div>
  {:else if !s}
    <div class="panel-body"><Banner text={tr("No se pudo cargar el estado de Seguridad: {0}", security.error)} retry={loadSecurity} /></div>
  {:else}
    <div class="top">
      <div class="score" title={s.how}>
        <span class="grade {tone}" aria-label={tr("Nota {0}", s.grade)}>{s.grade}</span>
        <div class="sc">
          <span class="label">Score</span>
          <span class="num val">{s.score}<span class="unit">/100</span></span>
        </div>
      </div>

      <ul class="counts" aria-label={tr("Cuentas")}>
        <li title={tr("Hallazgos critical abiertos")}><StateBadge tone={s.counts.crit ? "crit" : "off"} label="{num(s.counts.crit)} Critical" /></li>
        <li title={tr("Hallazgos warn abiertos")}><StateBadge tone={s.counts.warn ? "warn" : "off"} label="{num(s.counts.warn)} Warn" /></li>
        <li title={tr("Hallazgos info abiertos")}><StateBadge tone={s.counts.info ? "info" : "off"} label="{num(s.counts.info)} Info" /></li>
        <li title={tr("Checks en ok, de {0}", num(s.checks))}><StateBadge tone="ok" label="{num(s.counts.ok)} Ok" /><span class="meta">/{num(s.checks)} checks</span></li>
        <li><span class="chip" title={tr("Hallazgos con accept: se ven pero no cuentan para el score")}>{num(s.accepted)} Accepted</span></li>
      </ul>

      <span class="grow"></span>

      <div class="actions">
        <!-- El tooltip va en un span: un botón deshabilitado no recibe el mouse. -->
        <span class="tipwrap" title={lanTitle}><button class="btn" disabled={!s.lan_scan.available || s.lan_scan.running || asked.lan} onclick={() => run("lan")}>
          <Radar size={14} />
          {#if s.lan_scan.running}Port scan <span class="num">{s.lan_scan.done}/{s.lan_scan.total}</span>{:else}{tr("Port scan de la LAN")}{/if}
        </button></span>
        <span class="tipwrap" title={cveTitle}><button class="btn" disabled={!s.cve.tool || s.cve.running || asked.cve} onclick={() => run("cve")}>
          <Bug size={14} />
          {s.cve.running ? tr("Buscando CVEs…") : tr("Buscar CVEs")}
        </button></span>
        <button class="btn primary" disabled={s.running || asked.scan} onclick={() => run("scan")}>
          <span class="spin" class:on={s.running}><RefreshCw size={14} /></span>
          {s.running ? tr("Escaneando…") : tr("Escanear ahora")}
        </button>
      </div>
    </div>

    <div class="foot">
      <p class="how" title={s.how}>{s.how}</p>
      <p class="when">
        <span title={lastTitle}>{s.running ? tr("Escaneando…") : lastLine}</span>{#if nextLine}<span class="meta"> · {nextLine}</span>{/if}
        {#if s.agents_pending > 0}<span class="meta"> {tr("· Esperando el informe de {0} {1}", s.agents_pending, s.agents_pending === 1 ? tr("agente") : tr("agentes"))}</span>{/if}
      </p>
      {#if s.lan_scan.running}
        <div class="lan" role="progressbar" aria-label={tr("Escaneo de puertos de la LAN")} aria-valuemin={0} aria-valuemax={s.lan_scan.total} aria-valuenow={s.lan_scan.done}>
          <span style="width: {s.lan_scan.total ? (100 * s.lan_scan.done) / s.lan_scan.total : 0}%"></span>
        </div>
      {/if}
      {#if s.lan_scan.error && s.lan_scan.available}<p class="err">{tr("El port scan de la LAN falló: {0}", s.lan_scan.error)}</p>{/if}
      {#if !s.lan_scan.available}<p class="meta">{s.lan_scan.error || tr("No está nmap en el server: no se pueden escanear los puertos de la LAN.")}</p>{/if}
      {#if !s.cve.tool}<p class="meta">{tr("Para buscar CVEs en las imágenes, instalá trivy o grype en el server.")}</p>{/if}
      {#if s.cve.error}<p class="err">{tr("La búsqueda de CVEs falló: {0}", s.cve.error)}</p>{/if}
    </div>
  {/if}
</section>

<style>
  .status {
    margin-bottom: 12px;
  }
  .top {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px 20px;
    padding: 12px 12px 8px;
  }
  .score {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .grade {
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    font-size: 22px;
    font-weight: 700;
    border-radius: var(--radius);
    border: 1px solid;
  }
  .grade.ok {
    color: var(--ok);
    border-color: color-mix(in srgb, var(--ok) 45%, transparent);
    background: color-mix(in srgb, var(--ok) 7%, transparent);
  }
  .grade.warn {
    color: var(--warn);
    border-color: color-mix(in srgb, var(--warn) 45%, transparent);
    background: color-mix(in srgb, var(--warn) 7%, transparent);
  }
  .grade.crit {
    color: var(--crit);
    border-color: color-mix(in srgb, var(--crit) 45%, transparent);
    background: color-mix(in srgb, var(--crit) 7%, transparent);
  }
  .sc {
    display: flex;
    flex-direction: column;
    line-height: 1.2;
  }
  .label {
    font-size: 10.5px;
    font-weight: 600;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    color: var(--text-3);
    text-decoration: underline dotted;
    text-underline-offset: 3px;
  }
  .val {
    font-size: 21px;
    font-weight: 600;
  }
  .val .unit {
    font-size: 13px;
  }
  .counts {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 16px;
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .counts li {
    display: inline-flex;
    align-items: center;
    gap: 2px;
  }
  .grow {
    flex: 1;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .tipwrap {
    display: inline-flex;
  }
  .spin {
    display: grid;
  }
  .spin.on {
    animation: spin 1s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .foot {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 0 12px 10px;
  }
  .how {
    font-size: 12px;
    color: var(--text-3);
  }
  .when {
    font-size: 12px;
    color: var(--text-2);
  }
  .when .meta,
  .foot > .meta {
    font-size: 12px;
  }
  .err {
    font-size: 12px;
    color: var(--crit);
  }
  .lan {
    height: 3px;
    margin-top: 4px;
    background: var(--surface-3);
    border-radius: var(--radius-sm);
    overflow: hidden;
  }
  .lan span {
    display: block;
    height: 100%;
    background: var(--accent);
    transition: width 0.3s ease;
  }
</style>
