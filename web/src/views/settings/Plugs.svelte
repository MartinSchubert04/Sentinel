<script lang="ts">
  // Settings → Energía → Enchufes: alta, edición y baja de los enchufes Tuya. La clave
  // local es un secreto: se manda al guardar y después solo se sabe si está.
  import { Plus, PencilLine, Trash2, CircleAlert, Plug as PlugIcon } from "@lucide/svelte";
  import Banner from "../../components/Banner.svelte";
  import Empty from "../../components/Empty.svelte";
  import Drawer from "../../components/Drawer.svelte";
  import Select from "../../components/Select.svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { ApiError, get, post, put, del, errText } from "../../lib/api";
  import { resource } from "../../lib/resource.svelte";
  import { ask } from "../../lib/confirm.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { deviceStatus } from "../../lib/status";
  import { join, watts } from "../../lib/format";
  import type { Agent, HostSummary, Plug, PlugInput } from "../../lib/types";

  const plugs = resource(() => get<Plug[]>("/api/power/plugs"));
  const hosts = resource(() => get<HostSummary[]>("/api/hosts").catch(() => [] as HostSummary[]));
  // Los agentes dados de alta que todavía no mandaron datos no están en /api/hosts.
  const agents = resource(() => get<Agent[]>("/api/hosts/agents").catch(() => [] as Agent[]));

  let editing = $state<Plug | null>(null);
  let creating = $state(false);
  let form = $state<PlugInput>({ name: "", device_id: "", ip: "", version: "3.5", host_id: "", local_key: "" });
  let errors = $state<Record<string, string>>({});
  let error = $state("");
  let saving = $state(false);

  const VERSIONS = ["3.4", "3.5"].map((v) => ({ value: v, label: v }));
  // Equipos conocidos (los que mandaron datos y los agentes dados de alta). Si el enchufe no
  // tiene equipo, se ofrece también su propio id ("PC main" → pc_main): el equipo que se dé
  // de alta con ese id en Settings → Equipos toma la potencia del enchufe apenas mande datos.
  const hostOpts = $derived.by(() => {
    const opts = [{ value: "", label: "Ninguno", hint: "El enchufe no alimenta un equipo medido" }];
    const seen = new Set<string>([""]);
    const add = (value: string, label: string, hint?: string) => {
      if (seen.has(value)) return;
      seen.add(value);
      opts.push({ value, label, hint: hint ?? value });
    };
    for (const h of hosts.data ?? []) add(h.id, h.name);
    for (const a of agents.data ?? []) add(a.id, a.name, a.last_seen ? a.id : `${a.id} · todavía no mandó datos`);
    if (form.host_id) add(form.host_id, form.host_id, "Equipo que todavía no mandó datos");
    const own = editing?.id;
    if (own && !seen.has(own)) add(own, own, "Todavía no existe: dalo de alta con este id en Settings → Equipos");
    return opts;
  });

  function open(p: Plug | null) {
    editing = p;
    creating = !p;
    form = p ? { name: p.name, device_id: p.device_id, ip: p.ip, version: p.version, host_id: p.host_id ?? "", local_key: "" } : { name: "", device_id: "", ip: "", version: "3.5", host_id: "", local_key: "" };
    errors = {};
    error = "";
  }
  const close = () => ((editing = null), (creating = false));

  async function save() {
    saving = true;
    errors = {};
    error = "";
    const body = $state.snapshot(form) as PlugInput;
    if (!body.local_key) delete body.local_key;
    try {
      if (creating) await post("/api/power/plugs", body);
      else await put(`/api/power/plugs/${encodeURIComponent(editing!.id)}`, body);
      toast(creating ? "Enchufe agregado" : "Cambios guardados");
      close();
      plugs.reload();
    } catch (e) {
      if (e instanceof ApiError && e.errors) errors = e.errors;
      error = errText(e);
    } finally {
      saving = false;
    }
  }

  async function remove(p: Plug) {
    if (!(await ask({ title: `¿Borrar el enchufe "${p.name}"?`, body: "Se deja de medir. Lo ya medido queda en la historia.", confirm: "Borrar", danger: true }))) return;
    try {
      await del(`/api/power/plugs/${encodeURIComponent(p.id)}`);
      toast("Enchufe borrado");
      plugs.reload();
    } catch (e) {
      toast(errText(e), "crit", 5000);
    }
  }
</script>

{#snippet err(k: string)}
  {#if errors[k]}<span class="error"><CircleAlert size={13} />{errors[k]}</span>{/if}
{/snippet}

<section class="panel">
  <div class="panel-head">
    <div>
      <h2>Enchufes</h2>
      <p class="sub">Enchufes Tuya que se leen por la red local. Hace falta su id, IP y clave local.</p>
    </div>
    <span class="grow"></span>
    <button class="btn sm" onclick={() => open(null)}><Plus size={14} /> Agregar enchufe</button>
  </div>
  {#if plugs.loading}
    <div class="panel-body"><span class="skeleton" style="height: 100px"></span></div>
  {:else if plugs.error && !plugs.data}
    <div class="panel-body"><Banner text="No se pudo cargar la lista: {plugs.error}" retry={plugs.reload} /></div>
  {:else if !plugs.data?.length}
    <Empty icon={PlugIcon} title="No hay enchufes" text="Agregá el primero con los datos que da la app de Tuya (o tinytuya wizard): id del dispositivo, IP y clave local." />
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Nombre</th><th>Estado</th><th class="r">Ahora</th><th>IP</th><th>Id</th><th>Versión</th><th>Equipo</th><th>Clave local</th><th><span class="sr-only">Acciones</span></th></tr></thead>
        <tbody>
          {#each plugs.data as p (p.id)}
            {@const st = deviceStatus(p.state)}
            <tr>
              <td>{p.name}</td>
              <td><StateBadge tone={st.tone} label={st.label} /></td>
              <td class="r num">{p.state === "ok" ? join(watts(p.w)) : "—"}</td>
              <td class="mono">{p.ip}</td>
              <td class="mono muted ellipsis id">{p.device_id}</td>
              <td class="mono">{p.version}</td>
              <td>{hosts.data?.find((h) => h.id === p.host_id)?.name ?? agents.data?.find((a) => a.id === p.host_id)?.name ?? p.host_id ?? "—"}</td>
              <td>{#if p.has_key}<StateBadge tone="ok" label="Guardada" />{:else}<StateBadge tone="warn" label="Falta" />{/if}</td>
              <td class="actions">
                <button class="icon-btn" title="Editar" onclick={() => open(p)}><PencilLine size={14} /></button>
                <button class="icon-btn del" title="Borrar" onclick={() => remove(p)}><Trash2 size={14} /></button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

{#if editing || creating}
  <Drawer title={creating ? "Agregar enchufe" : `Editar ${editing?.name}`} onclose={close}>
    {#if error}<Banner text={error} />{/if}
    <label class="field">
      <span class="label">Nombre</span>
      <input bind:value={form.name} placeholder="Escritorio" aria-invalid={!!errors.name} />
      {@render err("name")}
    </label>
    <div class="row">
      <label class="field">
        <span class="label">IP</span>
        <input bind:value={form.ip} class="mono" placeholder="192.0.2.40" aria-invalid={!!errors.ip} />
        <span class="hint">Conviene reservarla en el router. Si cambia, Sentinel la busca en la red (Settings → Energía).</span>
        {@render err("ip")}
      </label>
      <div class="field">
        <span class="label" title="Versión del protocolo Tuya del enchufe (3.4 o 3.5). Si no sabés, probá 3.5; si no responde, 3.4.">Versión</span>
        <Select bind:value={form.version} options={VERSIONS} label="Versión del protocolo" />
        {@render err("version")}
      </div>
    </div>
    <label class="field">
      <span class="label">Id del dispositivo</span>
      <input bind:value={form.device_id} class="mono" aria-invalid={!!errors.device_id} />
      {@render err("device_id")}
    </label>
    <label class="field">
      <span class="label">Clave local</span>
      <input
        type="password"
        autocomplete="new-password"
        bind:value={form.local_key}
        class="mono"
        placeholder={editing?.has_key ? "Guardada. Escribí para reemplazar." : "16 caracteres"}
        aria-invalid={!!errors.local_key}
      />
      <span class="hint">Se guarda en el server y no se vuelve a mostrar.</span>
      {@render err("local_key")}
    </label>
    <div class="field">
      <span class="label" title="Si el enchufe alimenta un equipo con agente, el consumo del enchufe se muestra en ese equipo (ahora y en su historia) y se desglosa en CPU, GPU y resto con lo que informa el equipo. Se puede elegir un equipo que todavía no mandó datos: toma la potencia apenas empiece.">Equipo que alimenta</span>
      <Select value={form.host_id ?? ""} options={hostOpts} onchange={(v) => (form.host_id = v)} label="Equipo que alimenta" />
      {@render err("host_id")}
    </div>
    {#snippet footer()}
      <span style="flex: 1"></span>
      <button class="btn" onclick={close}>Cancelar</button>
      <button class="btn primary" onclick={save} disabled={saving}>{saving ? "Guardando…" : "Guardar"}</button>
    {/snippet}
  </Drawer>
{/if}

<style>
  .row {
    display: grid;
    grid-template-columns: 1fr 120px;
    gap: 12px;
  }
  .id {
    max-width: 200px;
  }
  .actions {
    width: 72px;
    text-align: right;
  }
  .del:hover {
    color: var(--crit);
  }
</style>
