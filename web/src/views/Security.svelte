<script lang="ts">
  // Seguridad: chequeos de solo lectura sobre el server, los agentes, Docker, la red,
  // Tailscale, Home Assistant y Sentinel. Arriba la nota y los botones para escanear; abajo
  // los hallazgos (qué arreglar y cómo) o los checks (todo lo que se miró).
  import PageHeader from "../components/PageHeader.svelte";
  import Seg from "../components/Seg.svelte";
  import Status from "./security/Status.svelte";
  import Findings from "./security/Findings.svelte";
  import Checks from "./security/Checks.svelte";
  import { security } from "../lib/security.svelte";
  import { subscribe } from "../lib/stream.svelte";
  import { href } from "../lib/router.svelte";
  import type { SecurityFindingsEvent } from "../lib/types";
  import { tr } from "../lib/i18n";

  let { tab }: { tab?: string } = $props();
  const view = $derived(tab === "checks" ? "checks" : "hallazgos");

  // security.findings llega al final de cada escaneo. El primero es la repetición del último
  // (el server lo manda al conectarse): ese no recarga.
  let events = $state(0);
  $effect(() => {
    let first = true;
    return subscribe<SecurityFindingsEvent>("security.findings", () => {
      if (!first) events++;
      first = false;
    });
  });

  /** Cambia cuando hay algo nuevo que mostrar: terminó un escaneo, cambió una cuenta o hubo un accept. */
  const reloadKey = $derived.by(() => {
    const s = security.data;
    if (!s) return `e${events}`;
    return [events, s.last_scan?.ended ?? 0, s.lan_scan.ended ?? 0, s.cve.last_at ?? 0, s.counts.crit, s.counts.warn, s.counts.info, s.accepted].join("|");
  });

  // #/seguridad?f=<id> abre ese hallazgo.
  const focus = new URLSearchParams(location.hash.split("?")[1] ?? "").get("f") ?? "";
</script>

<PageHeader title={tr("Seguridad")} sub={tr("Qué está expuesto o desactualizado en la casa y cómo arreglarlo. Solo mira: no cambia nada.")}>
  <Seg
    label={tr("Vista")}
    value={view}
    options={[
      { value: "hallazgos", label: tr("Hallazgos") },
      { value: "checks", label: "Checks" },
    ]}
    onchange={(v) => (location.hash = v === "checks" ? href("seguridad", "checks") : href("seguridad"))}
  />
</PageHeader>

<Status />

{#if view === "checks"}
  <Checks {reloadKey} />
{:else}
  <Findings {reloadKey} {focus} />
{/if}
