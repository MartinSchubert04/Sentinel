<script lang="ts">
  import { tr } from "../lib/i18n";
  import { MapPinOff } from "@lucide/svelte";
  import Empty from "../components/Empty.svelte";
  import { href } from "../lib/router.svelte";
</script>

<div class="panel">
  <Empty icon={MapPinOff} title={tr("Esta página no existe")} text={tr("El link puede estar viejo o mal copiado.")} action={tr("Ir al resumen")} href={href()} />
</div>
