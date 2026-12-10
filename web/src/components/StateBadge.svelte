<script lang="ts" module>
  export type Tone = "ok" | "warn" | "crit" | "info" | "off";
</script>

<script lang="ts">
  // Estado: siempre color + ícono + palabra.
  import { CircleCheck, TriangleAlert, OctagonX, Info, CircleMinus } from "@lucide/svelte";

  let { tone, label, title }: { tone: Tone; label: string; title?: string } = $props();
  const Icon = $derived({ ok: CircleCheck, warn: TriangleAlert, crit: OctagonX, info: Info, off: CircleMinus }[tone]);
</script>

<span class="badge {tone}" {title}>
  <Icon size={13} strokeWidth={2.2} />
  <span>{label}</span>
</span>

<style>
  .badge {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 12px;
    font-weight: 550;
    white-space: nowrap;
    color: var(--text-2);
  }
  .badge :global(svg) {
    flex: none;
  }
  .ok :global(svg) {
    color: var(--ok);
  }
  .warn :global(svg) {
    color: var(--warn);
  }
  .crit :global(svg) {
    color: var(--crit);
  }
  .info :global(svg) {
    color: var(--info);
  }
  .off :global(svg) {
    color: var(--off);
  }
  .warn,
  .crit {
    color: var(--text);
  }
</style>
