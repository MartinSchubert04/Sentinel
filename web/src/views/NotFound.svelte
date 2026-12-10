<script lang="ts">
  import { MapPinOff } from "@lucide/svelte";
  import Empty from "../components/Empty.svelte";
  import { href } from "../lib/router.svelte";
</script>

<div class="panel">
  <Empty icon={MapPinOff} title="Esta página no existe" text="El link puede estar viejo o mal copiado." action="Ir al resumen" href={href()} />
</div>
