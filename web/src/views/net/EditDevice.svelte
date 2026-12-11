<script lang="ts">
  // Cajón para corregir nombre y tipo desde la tabla de equipos.
  import Drawer from "../../components/Drawer.svelte";
  import EditForm from "./EditForm.svelte";
  import type { NetDevice } from "../../lib/types";
  import { tr } from "../../lib/i18n";

  let { device, onclose, onsaved }: { device: NetDevice; onclose: () => void; onsaved: (d: NetDevice) => void } = $props();
</script>

<Drawer title={tr("Editar {0}", device.name)} {onclose} width={440}>
  <p class="meta ctx">{device.ip ?? ""}{device.mac ? ` · ${device.mac}` : ""}{device.vendor ? ` · ${device.vendor}` : ""}</p>
  <EditForm {device} {onsaved} oncancel={onclose} />
</Drawer>

<style>
  .ctx {
    margin: 0;
    font-family: var(--mono);
    font-size: 12px;
  }
</style>
