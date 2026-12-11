<script lang="ts">
  // Settings → Hosts → Agentes: dar de alta un equipo genera su token, que se muestra
  // una sola vez junto con la dirección del server y una prueba con curl. La tabla muestra
  // también la versión de cada agente frente a la última, con el botón Update.
  import { Plus, Trash2, Copy, Check, CircleAlert, KeyRound, Server } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import Empty from "../../components/Empty.svelte";
  import Drawer from "../../components/Drawer.svelte";
  import { ApiError, get, post, del, errText } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { ask } from "../../lib/confirm.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { tick } from "../../lib/now.svelte";
  import { ago, dayYear } from "../../lib/format";
  import { app, has } from "../../lib/app.svelte";
  import { hostsLive, seedHosts, watchHosts } from "../../lib/live.svelte";
  import { vtag } from "../../lib/agentupdate";
  import AgentVersion from "../../components/AgentVersion.svelte";
  import type { Agent, HostSummary, Plug } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  const agents = resource(() => get<Agent[]>("/api/hosts/agents"), { every: 30_000 });
  // Versión y estado del update de cada agente: el resumen de /api/hosts, en vivo.
  const hosts = resource(() => get<HostSummary[]>("/api/hosts"), { every: 60_000 });
  $effect(() => {
    const list = hosts.data;
    if (!list) return;
    seedHosts(list);
    return watchHosts(list.filter((h) => h.kind === "agent").map((h) => h.id));
  });
  // Enchufes que esperan su equipo: asociados a un id que no es de ningún agente, o sin
  // equipo (su propio id se sugiere, como "pc_main" para el enchufe "PC main").
  const plugs = resource(() => (has("power") ? get<Plug[]>("/api/power/plugs").catch(() => [] as Plug[]) : Promise.resolve([] as Plug[])));
  const waiting = $derived.by(() => {
    const ids = new Set((agents.data ?? []).map((a) => a.id));
    const out: { id: string; plug: string }[] = [];
    for (const p of plugs.data ?? []) {
      const id = p.host_id || p.id;
      if (id !== "server" && !ids.has(id) && !out.some((x) => x.id === id)) out.push({ id, plug: p.name });
    }
    return out;
  });

  let open = $state(false);
  let form = $state({ id: "", name: "" });
  let errors = $state<Record<string, string>>({});
  let error = $state("");
  let saving = $state(false);
  let created = $state<Agent | null>(null);
  let copied = $state("");

  function start() {
    open = true;
    created = null;
    form = { id: "", name: "" };
    errors = {};
    error = "";
  }

  function close() {
    open = false;
    created = null;
  }

  // El id sale del nombre si no lo tocaron.
  let idTouched = false;
  function onName() {
    if (!idTouched)
      form.id = form.name
        .normalize("NFD")
        .replace(/[̀-ͯ]/g, "")
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, "-")
        .replace(/^-|-$/g, "")
        .slice(0, 32);
  }

  async function create() {
    saving = true;
    errors = {};
    error = "";
    try {
      created = await post<Agent>("/api/hosts/agents", $state.snapshot(form));
      agents.reload();
    } catch (e) {
      if (e instanceof ApiError && e.errors) errors = e.errors;
      error = errText(e);
    } finally {
      saving = false;
    }
  }

  /** Dirección del server para el agente: el nombre de Tailscale si hay, si no la de esta página. */
  const serverURL = $derived(app.info?.tailnet?.host ? `https://${app.info.tailnet.host}` : location.origin);
  const curl = $derived(
    created
      ? `curl -X POST ${serverURL}/api/hosts/push \\\n  -H "Authorization: Bearer ${created.token}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"hostname":"${created.id}","os":"linux","arch":"amd64","version":"prueba","metrics":{"cpu":5,"ram_used":1073741824,"ram_total":4294967296}}'`
      : "",
  );

  async function copy(text: string, what: string) {
    try {
      await navigator.clipboard.writeText(text);
      copied = what;
      setTimeout(() => copied === what && (copied = ""), 2000);
    } catch {
      toast(tr("No se pudo copiar: seleccionalo y copialo a mano"), "crit");
    }
  }

  async function remove(a: Agent) {
    if (!(await ask({ title: tr("¿Borrar el host \"{0}\"?", a.name), body: tr("Su token deja de valer y el agente ya no puede mandar datos. Su historia se borra con el tiempo."), confirm: tr("Borrar"), danger: true }))) return;
    try {
      await del(`/api/hosts/agents/${encodeURIComponent(a.id)}`);
      toast(tr("Host borrado"));
      agents.reload();
    } catch (e) {
      toast(errText(e), "crit", 5000);
    }
  }
</script>

<section class="panel">
  <div class="panel-head">
    <div>
      <h2>{tr("Agentes")}</h2>
      <p class="sub">{tr("Hosts que mandan sus datos al server (el hub, las PCs). El server se mide solo y no aparece acá. Update baja la última versión del agente en ese host y lo reinicia.")}</p>
    </div>
    <span class="grow"></span>
    <button class="btn sm" onclick={start}><Plus size={14} /> {tr("Agregar host")}</button>
  </div>
  {#if agents.loading}
    <div class="panel-body"><span class="skeleton" style="height: 100px"></span></div>
  {:else if agents.error && !agents.data}
    <div class="panel-body"><Banner text={tr("No se pudo cargar la lista: {0}", agents.error)} retry={agents.reload} /></div>
  {:else if !agents.data?.length}
    <Empty icon={Server} title={tr("No hay agentes")} text={tr("Agregá un host para generar su token y el comando para instalarle el agente.")} />
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>{tr("Nombre")}</th><th>Id</th><th>{tr("Versión")}</th><th title={tr("La versión de agente que pide este server: la última que cambió algo del agente. Desde esa, el agente está al día.")}>{tr("Requerida")}</th><th>Update</th><th>{tr("Último dato")}</th><th>{tr("Alta")}</th><th><span class="sr-only">{tr("Acciones")}</span></th></tr></thead>
        <tbody>
          {#each agents.data as a (a.id)}
            <tr>
              <td>{a.name}</td>
              <td class="mono muted">{a.id}</td>
              {#if hostsLive[a.id]?.host.version}
                {@const h = hostsLive[a.id].host}
                <td class="mono">{vtag(h.version)}</td>
                <td class="mono muted">{vtag(h.required || h.latest || "")}</td>
                <td><AgentVersion host={h} compact /></td>
              {:else}
                <td class="muted" colspan="3">{tr("Todavía no mandó datos")}</td>
              {/if}
              <td>{a.last_seen ? ago(a.last_seen, tick.now) : tr("Nunca")}</td>
              <td>{dayYear(a.created)}</td>
              <td class="actions"><button class="icon-btn del" title={tr("Borrar")} onclick={() => remove(a)}><Trash2 size={14} /></button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

{#if open}
  <Drawer title={created ? tr("{0}: datos para el agente", created.name) : tr("Agregar host")} onclose={close} width={560}>
    {#if !created}
      {#if error}<Banner text={error} />{/if}
      <label class="field">
        <span class="label">{tr("Nombre")}</span>
        <input bind:value={form.name} oninput={onName} placeholder={tr("PC del escritorio")} />
      </label>
      <label class="field">
        <span class="label">Id</span>
        <input bind:value={form.id} oninput={() => (idTouched = true)} class="mono" placeholder={tr("escritorio")} aria-invalid={!!errors.id} />
        <span class="hint">{tr("Minúsculas, números, guiones y guiones bajos. Aparece en los links (#/hosts/")}<span class="mono">{form.id || "id"}</span>).</span>
        {#if waiting.length}
          <span class="hint">
            {tr("Para que la potencia de un enchufe aparezca en este host, usá su id:")}
            {#each waiting as w, i (w.id)}{i ? ", " : " "}<button class="linkish mono" onclick={() => ((form.id = w.id), (idTouched = true))} title={tr("Enchufe {0}", w.plug)}>{w.id}</button>{/each}.
          </span>
        {/if}
        {#if errors.id}<span class="error"><CircleAlert size={13} />{errors.id}</span>{/if}
      </label>
    {:else}
      <Banner tone="warn" text={tr("Copiá el token ahora: no se vuelve a mostrar. Si lo perdés, borrá el host y dalo de alta de nuevo.")} />
      <div class="field">
        <span class="label"><KeyRound size={13} /> Token</span>
        <div class="copyrow">
          <code class="secret">{created.token}</code>
          <button class="btn sm" onclick={() => copy(created!.token ?? "", "token")}>
            {#if copied === "token"}<Check size={13} /> {tr("Copiado")}{:else}<Copy size={13} /> {tr("Copiar")}{/if}
          </button>
        </div>
      </div>
      <div class="field">
        <span class="label">Server</span>
        <code class="secret">{serverURL}</code>
        <span class="hint">{tr("El agente manda sus datos a")} <span class="mono">POST /api/hosts/push</span> {tr("con el token en el header")} <span class="mono">Authorization: Bearer</span>.</span>
      </div>
      <div class="field">
        <span class="label">{tr("Prueba con curl")}</span>
        <pre class="cmd">{curl}</pre>
        <div>
          <button class="btn sm" onclick={() => copy(curl, "cmd")}>
            {#if copied === "cmd"}<Check size={13} /> {tr("Copiado")}{:else}<Copy size={13} /> {tr("Copiar comando")}{/if}
          </button>
        </div>
        <span class="hint">{tr("Manda un dato de prueba: el host aparece en Hosts y pasa a offline solo si no manda más. Para instalar el agente (")}<span class="mono">sentinel agent</span>{tr(") como servicio, ver")} <span class="mono">deploy/README.md</span>.</span>
      </div>
    {/if}
    {#snippet footer()}
      <span style="flex: 1"></span>
      {#if created}
        <button class="btn primary" onclick={close}>{tr("Listo")}</button>
      {:else}
        <button class="btn" onclick={close}>{tr("Cancelar")}</button>
        <button class="btn primary" onclick={create} disabled={saving || !form.id}>{saving ? tr("Creando…") : tr("Crear y ver el token")}</button>
      {/if}
    {/snippet}
  </Drawer>
{/if}

<style>
  .linkish {
    color: var(--accent);
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .actions {
    width: 48px;
    text-align: right;
  }
  .del:hover {
    color: var(--crit);
  }
  .copyrow {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .secret {
    flex: 1;
    min-width: 0;
    padding: 6px 8px;
    overflow-x: auto;
    white-space: nowrap;
    user-select: all;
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
