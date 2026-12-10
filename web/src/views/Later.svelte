<script lang="ts">
  import { Hourglass } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import Empty from "../components/Empty.svelte";
  let { label }: { label: string } = $props();
</script>

<PageHeader title={label} />
<div class="panel">
  <Empty icon={Hourglass} title="Todavía no está" text="El server tiene este módulo, pero esta versión de la interfaz todavía no tiene su vista." />
</div>
