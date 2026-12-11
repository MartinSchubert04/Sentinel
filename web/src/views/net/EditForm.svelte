<script lang="ts">
  // Corregir el nombre y el tipo de un equipo. Vacío = el automático. Lo usan el cajón de
  // edición (desde la tabla) y el detalle.
  import { CircleAlert } from "@lucide/svelte";
  import Select from "../../components/Select.svelte";
  import { put, ApiError, errText } from "../../lib/api";
  import { toast } from "../../lib/toast.svelte";
  import { KINDS, kindLabel, NAME_FROM } from "../../lib/net";
  import type { NetDevice } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let { device, onsaved, oncancel }: { device: NetDevice; onsaved: (d: NetDevice) => void; oncancel: () => void } = $props();

  // svelte-ignore state_referenced_locally
  let name = $state(device.override?.name ?? "");
  // svelte-ignore state_referenced_locally
  let kind = $state<string>(device.override?.kind ?? "");
  let saving = $state(false);
  let errors = $state<Record<string, string>>({});
  let error = $state("");

  const kindOptions = $derived([
    { value: "", label: tr("Automático: {0}", kindLabel(device.auto_kind)), hint: device.kind_why },
    ...KINDS.map((k) => ({ value: k as string, label: kindLabel(k) })),
  ]);
  const dirty = $derived(name.trim() !== (device.override?.name ?? "") || kind !== (device.override?.kind ?? ""));

  async function save(reset = false) {
    saving = true;
    errors = {};
    error = "";
    try {
      const d = await put<NetDevice>(`/api/net/device/${encodeURIComponent(device.id)}`, reset ? { name: "", kind: "" } : { name: name.trim(), kind });
      toast(reset ? tr("Volvió a lo automático") : tr("Guardado"));
      onsaved(d);
    } catch (e) {
      if (e instanceof ApiError && e.errors) errors = e.errors;
      error = errText(e);
    } finally {
      saving = false;
    }
  }
</script>

<form
  class="form"
  onsubmit={(e) => {
    e.preventDefault();
    save();
  }}
>
  <label class="field">
    <span class="label">{tr("Nombre")}</span>
    <input bind:value={name} placeholder={device.auto_name} maxlength="64" aria-invalid={!!errors.name} />
    <span class="hint">{tr("Vacío: {0}{1}.", device.auto_name ? `"${device.auto_name}"` : tr("el automático"), device.name_from && device.name_from !== "user" ? tr(" (sale de {0})", NAME_FROM[device.name_from] ?? device.name_from) : "")}</span>
    {#if errors.name}<span class="error"><CircleAlert size={13} />{errors.name}</span>{/if}
  </label>
  <div class="field">
    <span class="label">{tr("Tipo")}</span>
    <Select bind:value={kind} options={kindOptions} label={tr("Tipo de equipo")} />
    <span class="hint">{tr("Automático: {0}. {1}", kindLabel(device.auto_kind), device.kind_why ? tr("Por qué: {0}.", device.kind_why) : "")}</span>
    {#if errors.kind}<span class="error"><CircleAlert size={13} />{errors.kind}</span>{/if}
  </div>
  {#if error && !Object.keys(errors).length}<p class="err">{error}</p>{/if}
  <div class="actions">
    {#if device.override}
      <button type="button" class="btn sm ghost" disabled={saving} onclick={() => save(true)} title={tr("Borra el nombre y el tipo puestos a mano.")}>{tr("Volver a automático")}</button>
    {/if}
    <span class="grow"></span>
    <button type="button" class="btn sm" onclick={oncancel}>{tr("Cancelar")}</button>
    <button type="submit" class="btn sm primary" disabled={saving || !dirty}>{saving ? tr("Guardando…") : tr("Guardar")}</button>
  </div>
</form>

<style>
  .form {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .actions {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .grow {
    flex: 1;
  }
  .err {
    margin: 0;
    color: var(--crit);
    font-size: 12.5px;
  }
</style>
