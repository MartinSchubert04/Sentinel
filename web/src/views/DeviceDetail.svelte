<script lang="ts">
  // Detalle de una placa (ESP32 con sentinel-esp). Va adentro de HostDetail, que trae los datos
  // en vivo y la historia. Lo propio es el firmware: subir un .bin, compilarlo desde GitHub e
  // instalar cualquiera de los guardados, también uno anterior.
  import { Upload, Hammer, Download, LoaderCircle, Pencil, CircleAlert } from "@lucide/svelte";
  import { untrack, type Snippet } from "svelte";
  import StatTile from "../components/StatTile.svelte";
  import Meter from "../components/Meter.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import Drawer from "../components/Drawer.svelte";
  import { get, post, put, errText } from "../lib/api";
  import { resource } from "../lib/resource.svelte";
  import { subscribe } from "../lib/stream.svelte";
  import { ask } from "../lib/confirm.svelte";
  import { toast } from "../lib/toast.svelte";
  import { tick } from "../lib/now.svelte";
  import { ago, bytes, bytesText, clock, duration, pct, temp } from "../lib/format";
  import { resetLabel, wifiLabel } from "../lib/status";
  import type { DeviceRepo, Firmware, FirmwareBuild, FirmwareInstall, FirmwareList, HostSummary } from "../lib/types";
  import { tr } from "../lib/i18n";

  let { host, history }: { host: HostSummary; history: Snippet } = $props();

  const base = $derived(`/api/hosts/${encodeURIComponent(host.id)}`);
  const m = $derived(host.metrics);
  const d = $derived(host.device ?? null);

  const fw = resource(() => get<FirmwareList>(`${base}/firmware`));
  let build = $state<FirmwareBuild | null>(null);
  let inst = $state<FirmwareInstall | null>(null);
  $effect(() => {
    if (fw.data) ({ build, install: inst } = fw.data);
  });
  $effect(() => subscribe<FirmwareInstall>(`hosts.install.${host.id}`, (i) => (inst = i)));
  $effect(() =>
    subscribe<FirmwareBuild>(`hosts.build.${host.id}`, (b) => {
      build = b;
      if (b.state === "done") fw.reload();
    }),
  );
  const building = $derived(build?.state === "building");

  // Los logs se abren solos cuando empieza algo (o si falló); después manda quien mira.
  let buildOpen = $state(false);
  let instOpen = $state(false);
  const buildStart = $derived(build?.started);
  const instStart = $derived(inst?.started);
  $effect(() => {
    if (buildStart) buildOpen = untrack(() => build?.state !== "done");
  });
  $effect(() => {
    if (instStart) instOpen = untrack(() => inst?.state !== "done");
  });

  // ---------- firmware ----------
  const upd = $derived(host.update ?? null);
  const installing = $derived(upd?.state === "updating" ? upd.firmware : "");
  // Un firmware que llegó por otro lado (`pio run -t ota`) mientras esto está abierto.
  $effect(() => {
    if (installing && fw.data && !fw.busy && !fw.data.items.some((f) => f.id === installing)) fw.reload();
  });
  let busy = $state("");
  let fileInput: HTMLInputElement;

  async function run(what: string, fn: () => Promise<unknown>) {
    busy = what;
    try {
      await fn();
    } catch (e) {
      toast(errText(e), "crit", 6000);
    } finally {
      busy = "";
    }
  }

  function upload() {
    const file = fileInput.files?.[0];
    fileInput.value = ""; // elegir de nuevo el mismo archivo vuelve a avisar
    if (!file) return;
    run("upload", async () => {
      await post<Firmware>(`${base}/firmware`, file);
      toast(tr("Firmware guardado: falta instalarlo"));
      fw.reload();
    });
  }

  async function install(f: Firmware) {
    if (!(await ask({ title: tr("¿Instalar {0} en {1}?", f.version, host.name), body: tr("La placa lo baja, se reinicia y lo prueba. Si en 5 minutos no logra hablar con Sentinel, vuelve sola al firmware anterior."), confirm: tr("Instalar") }))) return;
    run(f.id, () => post(`${base}/firmware/${f.id}/install`));
  }

  const compile = () => run("build", async () => (build = await post<FirmwareBuild>(`${base}/build`)));

  // ---------- repo ----------
  let editing = $state(false);
  let form = $state<DeviceRepo>({ url: "", branch: "", dir: "", env: "" });
  let formError = $state("");
  function editRepo() {
    form = { ...(fw.data?.repo ?? { url: "", branch: "", dir: "", env: "" }) };
    formError = "";
    editing = true;
  }
  async function saveRepo(e: SubmitEvent) {
    e.preventDefault();
    formError = "";
    busy = "repo";
    try {
      await put(`${base}/repo`, $state.snapshot(form));
      editing = false;
      fw.reload();
    } catch (err) {
      formError = errText(err);
    } finally {
      busy = "";
    }
  }

  // Un log sigue abajo de todo mientras llegan líneas, salvo que se haya subido a leer algo.
  function follow(el: HTMLElement, _log: unknown) {
    let stick = true;
    let last = 0;
    const down = () => requestAnimationFrame(() => stick && (el.scrollTop = el.scrollHeight));
    const scrolled = () => {
      if (el.scrollTop < last) stick = false;
      if (el.scrollHeight - el.scrollTop - el.clientHeight < 24) stick = true;
      last = el.scrollTop;
    };
    const box = el.closest("details");
    el.addEventListener("scroll", scrolled);
    box?.addEventListener("toggle", down);
    down();
    return {
      update: down,
      destroy() {
        el.removeEventListener("scroll", scrolled);
        box?.removeEventListener("toggle", down);
      },
    };
  }
</script>

<div class="tiles" class:stale={!host.online}>
  <StatTile label="WiFi" help={tr("Potencia de la señal que recibe la placa. Desde -67 dBm para arriba anda bien; por debajo de -80 se corta.")} value={d && host.online ? { v: String(d.rssi), u: "dBm" } : null} sub={d ? wifiLabel(d.rssi) : undefined} />
  <StatTile label="RAM" help={tr("Lo libre más bajo es desde que arrancó: si baja con los días, el programa pierde memoria.")} value={m && host.online ? bytes(m.ram_used) : null} sub={d ? tr("de {0} · libre mín. {1}", bytesText(m.ram_total), bytesText(d.heap_min)) : undefined}>
    {#if d}<div class="tile-meter"><Meter value={m.ram_used} max={m.ram_total} label={tr("RAM usada")} height={4} /></div>{/if}
  </StatTile>
  <StatTile label={tr("Programa")} help={tr("Cuánto ocupa el programa de lo que entra por WiFi. La memoria guarda dos programas, el que corre y el nuevo, así que cada uno tiene la mitad.")} value={d?.app_max ? pct((d.app_size / d.app_max) * 100) : null} sub={d?.app_max ? tr("{0} de {1}", bytesText(d.app_size, 2), bytesText(d.app_max, 2)) : undefined}>
    {#if d?.app_max}<div class="tile-meter"><Meter value={d.app_size} max={d.app_max} label={tr("Espacio del programa")} height={4} /></div>{/if}
  </StatTile>
  <StatTile label="Temp" help={tr("Temperatura del chip, no del ambiente. El ESP32 clásico no la mide.")} value={m?.temp_c != null && host.online ? temp(m.temp_c) : null} />
  <StatTile label="Uptime" value={m && host.online ? { v: duration(m.uptime), u: "" } : null} sub={d ? resetLabel(d.reset) : undefined} />
</div>

{#if !host.online}
  <div class="gap"><Banner tone="warn" text={host.last_seen ? tr("La placa no manda datos {0}. Lo que ves es lo último que llegó.", ago(host.last_seen, tick.now)) : tr("La placa todavía no mandó datos. El primer firmware con sentinel-esp se carga por USB.")} /></div>
{/if}

<section class="panel gap">
  <div class="panel-head wrap">
    <h2>Firmware</h2>
    {#if host.version}<span class="sub">{tr("corre {0}", host.version)}</span>{/if}
    <span class="grow"></span>
    <input bind:this={fileInput} type="file" accept=".bin" hidden onchange={upload} />
    <button class="btn sm" onclick={() => fileInput.click()} disabled={!!busy}><Upload size={13} /> {busy === "upload" ? tr("Subiendo…") : tr("Subir .bin")}</button>
    {#if fw.data?.repo}
      <button class="btn sm" onclick={compile} disabled={!!busy || building}><Hammer size={13} /> {building ? tr("Compilando…") : tr("Compilar")}</button>
    {/if}
  </div>
  {#if upd?.state === "failed"}
    <div class="notice"><Banner text={tr("No se instaló {0}: {1}", upd.version, upd.error ?? tr("sin motivo"))} /></div>
  {/if}
  {#if fw.loading}
    <div class="panel-body"><span class="skeleton" style="height: 80px"></span></div>
  {:else if fw.error && !fw.data}
    <div class="panel-body"><Banner text={tr("No se pudo cargar el firmware: {0}", fw.error)} retry={fw.reload} /></div>
  {:else if !fw.data?.items.length}
    <Empty title={tr("No hay firmware guardado")} text={tr("Mandalo desde tu PC con \"pio run -t ota\", subí un firmware.bin o compilalo desde su repo de GitHub.")} />
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>{tr("Versión")}</th><th>Id</th><th>{tr("Origen")}</th><th>{tr("Guardado")}</th><th class="r">{tr("Tamaño")}</th><th class="act"><span class="sr-only">{tr("Acciones")}</span></th></tr></thead>
        <tbody>
          {#each fw.data.items as f (f.id)}
            <tr>
              <td>{f.version}</td>
              <td class="mono muted">{f.id.slice(0, 8)}</td>
              <td>{f.source === "build" ? tr("Compilado acá") : tr("Subido")}</td>
              <td>{ago(f.created, tick.now)}</td>
              <td class="r">{bytesText(f.size, 2)}</td>
              <td class="act">
                {#if f.id === d?.firmware}
                  <span class="chip ok">{tr("Instalado")}</span>
                {:else if f.id === installing}
                  <span class="chip info" role="status"><span class="spin"><LoaderCircle size={12} /></span> {tr("Instalando…")}</span>
                {:else}
                  <button class="btn sm" onclick={() => install(f)} disabled={!!busy || !!installing || !host.online} title={host.online ? undefined : tr("La placa está offline")}><Download size={13} /> {tr("Instalar")}</button>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
  {#if fw.data}
    <div class="repo">
      {#if fw.data.repo}
        {@const r = fw.data.repo}
        <span class="ellipsis muted">{tr("Se compila desde")} <a href={r.url} target="_blank" rel="noreferrer">{r.url.replace("https://github.com/", "")}</a>{r.branch ? ` · ${r.branch}` : ""}{r.dir ? ` · ${r.dir}` : ""}{r.env ? ` · env ${r.env}` : ""}</span>
        <button class="btn sm ghost" onclick={editRepo}><Pencil size={13} /> {tr("Cambiar")}</button>
      {:else}
        <span class="muted">{tr("Para compilar acá hace falta el repo de GitHub de la placa.")}</span>
        <button class="btn sm ghost" onclick={editRepo}><Pencil size={13} /> {tr("Cargar repo")}</button>
      {/if}
    </div>
  {/if}
  {#if inst}
    <div class="build">
      <details bind:open={instOpen}>
        <summary>{inst.state === "updating" ? tr("Instalando {0}", inst.version) : inst.state === "failed" ? tr("No se instaló {0}, {1}", inst.version, ago(inst.finished, tick.now)) : tr("Se instaló {0}, {1}", inst.version, ago(inst.finished, tick.now))}</summary>
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <pre use:follow={inst.log} tabindex="0" aria-label={tr("Log de la instalación")}>{#each inst.log as l, i (i)}<span class="line {l.level}"><span class="muted">{clock(l.ts)}</span> {#if l.device}<span class="from">{tr("placa")}</span> {/if}{l.msg}</span>{/each}</pre>
      </details>
    </div>
  {/if}
  {#if build}
    <div class="build">
      {#if build.state === "failed"}<Banner text={tr("Falló la compilación: {0}", build.error ?? "")} />{/if}
      <details bind:open={buildOpen}>
        <summary>{building ? tr("Compilando…") : tr("Última compilación, {0}", ago(build.finished ?? build.started, tick.now))}</summary>
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <pre use:follow={build.log} tabindex="0" aria-label={tr("Log de la compilación")}>{build.log.join("\n") || tr("Preparando el contenedor…")}</pre>
      </details>
    </div>
  {/if}
</section>

{#if d?.info.length}
  <section class="panel gap">
    <div class="panel-head"><h2>{tr("Datos del programa")}</h2></div>
    <dl class="fields">
      {#each d.info as f (f.name)}<div><dt>{f.name}</dt><dd>{f.value}</dd></div>{/each}
    </dl>
  </section>
{/if}

{@render history()}

{#if editing}
  <Drawer title={tr("Repo de {0}", host.name)} onclose={() => (editing = false)}>
    <form id="repo-form" class="form" onsubmit={saveRepo}>
      <label class="field">
        <span class="label">{tr("Repo de GitHub")}</span>
        <input bind:value={form.url} class="mono" type="url" required placeholder="https://github.com/usuario/repo" aria-invalid={!!formError} />
        <span class="hint">{tr("Tiene que ser público. La red y el token no van en el repo: ya están guardados en la placa.")}</span>
      </label>
      <label class="field">
        <span class="label">{tr("Rama")}</span>
        <input bind:value={form.branch} class="mono" />
        <span class="hint">{tr("Vacía, la principal.")}</span>
      </label>
      <label class="field">
        <span class="label">{tr("Carpeta")}</span>
        <input bind:value={form.dir} class="mono" />
        <span class="hint">{tr("Donde está platformio.ini. Vacía, la raíz del repo.")}</span>
      </label>
      <label class="field">
        <span class="label">{tr("Entorno de PlatformIO")}</span>
        <input bind:value={form.env} class="mono" />
        <span class="hint">{tr("El nombre de [env:…]. Vacío, el que compila por defecto.")}</span>
      </label>
      {#if formError}<p class="ferr" role="alert"><CircleAlert size={13} />{formError}</p>{/if}
    </form>
    {#snippet footer()}
      <span style="flex: 1"></span>
      <button class="btn" onclick={() => (editing = false)}>{tr("Cancelar")}</button>
      <button class="btn primary" type="submit" form="repo-form" disabled={busy === "repo"}>{busy === "repo" ? tr("Guardando…") : tr("Guardar")}</button>
    {/snippet}
  </Drawer>
{/if}

<style>
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(170px, 1fr));
    gap: 12px;
    margin-bottom: 12px;
  }
  .tile-meter {
    margin-top: 6px;
  }
  .gap {
    margin-bottom: 12px;
  }
  .wrap {
    flex-wrap: wrap;
  }
  .notice {
    padding: 10px 12px 0;
  }
  .r {
    text-align: right;
  }
  .act {
    width: 130px;
    text-align: right;
  }
  /* Alto fijo: la fila no cambia cuando el botón pasa a ser una etiqueta. */
  td.act {
    height: 32px;
    padding-block: 0;
  }
  .spin {
    display: inline-flex;
    animation: spin 1s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  .repo {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 6px 8px 6px 12px;
    border-top: 1px solid var(--line);
    font-size: 12px;
  }
  .build {
    display: grid;
    gap: 10px;
    padding: 10px 12px;
    border-top: 1px solid var(--line);
  }
  summary {
    color: var(--text-2);
    font-size: 12px;
    cursor: pointer;
  }
  pre {
    max-height: 280px;
    margin: 8px 0 0;
    padding: 8px 10px;
    overflow: auto;
    overscroll-behavior: contain;
    background: var(--bg);
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
    font-size: 11.5px;
    line-height: 1.5;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .line {
    display: block;
  }
  .line.error {
    color: var(--crit);
  }
  .line.warn {
    color: var(--warn);
  }
  .from {
    color: var(--info);
  }
  .fields {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
    gap: 10px 20px;
    margin: 0;
    padding: 12px;
  }
  dt {
    color: var(--text-2);
    font-size: 12px;
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .form {
    display: contents;
  }
  .ferr {
    display: flex;
    align-items: center;
    gap: 5px;
    color: var(--crit);
    font-size: 12px;
  }
</style>
