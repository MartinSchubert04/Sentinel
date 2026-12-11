<script lang="ts">
  import { tr } from "../lib/i18n";
  import { Hourglass } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import Empty from "../components/Empty.svelte";
  let { label }: { label: string } = $props();
</script>

<PageHeader title={label} />
<div class="panel">
  <Empty icon={Hourglass} title={tr("Todavía no está")} text={tr("El server tiene este módulo, pero esta versión de la interfaz todavía no tiene su vista.")} />
</div>
