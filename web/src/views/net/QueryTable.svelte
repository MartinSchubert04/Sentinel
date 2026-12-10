<script lang="ts">
  // Últimas consultas DNS del registro de AdGuard.
  import StateBadge from "../../components/StateBadge.svelte";
  import { clock, num } from "../../lib/format";
  import type { NetDevice, NetQuery } from "../../lib/types";

  let { queries, devices, showClient = true, onopen }: { queries: NetQuery[]; devices: Map<string, NetDevice>; showClient?: boolean; onopen?: (id: string) => void } = $props();

  const REASON: Record<string, string> = {
    FilteredBlackList: "Bloqueada por una lista",
    FilteredSafeBrowsing: "Bloqueada por navegación segura",
    FilteredParental: "Bloqueada por control parental",
    FilteredBlockedService: "Bloqueada por servicio",
    FilteredInvalid: "Consulta inválida",
    FilteredSafeSearch: "Búsqueda segura",
    NotFilteredWhiteList: "Permitida por una regla",
    Rewrite: "Reescrita",
    RewriteEtcHosts: "Reescrita (hosts)",
    RewriteRule: "Reescrita por una regla",
  };
</script>

<div class="table-wrap">
  <table class="data">
    <thead>
      <tr>
        <th>Hora</th>
        {#if showClient}<th>Equipo</th>{/if}
        <th>Dominio</th>
        <th>Tipo</th>
        <th>Resultado</th>
        <th class="r">Demora</th>
      </tr>
    </thead>
    <tbody>
      {#each queries as q, i (i)}
        {@const d = q.device_id ? devices.get(q.device_id) : undefined}
        <tr>
          <td class="num meta">{clock(q.t)}</td>
          {#if showClient}
            <td class="ellipsis cl">
              {#if d && onopen}<button class="link" onclick={() => onopen(d.id)}>{d.name}</button>{:else}<span class="mono">{q.client}</span>{/if}
            </td>
          {/if}
          <td class="mono dom ellipsis" title={q.answer ? `Respuesta: ${q.answer}` : undefined}>{q.domain}</td>
          <td class="mono meta">{q.type}</td>
          <td>
            {#if q.blocked}<StateBadge tone="crit" label={REASON[q.reason] ?? "Bloqueada"} />{:else}<span class="meta">{REASON[q.reason] ?? (q.cached ? "Respondida (caché)" : "Respondida")}</span>{/if}
          </td>
          <td class="r num meta">{q.cached ? "caché" : `${num(q.ms, q.ms < 10 ? 1 : 0)} ms`}</td>
        </tr>
      {/each}
    </tbody>
  </table>
</div>

<style>
  .mono {
    font-family: var(--mono);
    font-size: 12.5px;
  }
  .dom {
    max-width: 320px;
  }
  .cl {
    max-width: 180px;
  }
  .link {
    background: none;
    border: 0;
    padding: 0;
    font: inherit;
    color: var(--text);
    cursor: pointer;
  }
  .link:hover {
    text-decoration: underline;
  }
</style>
