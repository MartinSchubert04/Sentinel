<script lang="ts">
  // Red: los equipos de la LAN y del tailnet (unión de vecinos del server, nmap, Home Assistant,
  // AdGuard, Tailscale y los equipos de Sentinel), el mapa, las conexiones que pasan por el
  // server y el DNS de cada equipo. Pestañas en la URL: #/red/<pestaña>/<id de equipo>.
  // La lista llega una vez y después se reemplaza con net.devices; las conexiones solo se
  // piden (y el server solo lee conntrack) con esa pestaña abierta.
  import { Network, Radar, Settings as SettingsIcon } from "@lucide/svelte";
  import PageHeader from "../components/PageHeader.svelte";
  import StatTile from "../components/StatTile.svelte";
  import Banner from "../components/Banner.svelte";
  import Empty from "../components/Empty.svelte";
  import Seg from "../components/Seg.svelte";
  import NetMapView from "./net/NetMap.svelte";
  import DeviceTable from "./net/DeviceTable.svelte";
  import Connections from "./net/Connections.svelte";
  import Dns from "./net/Dns.svelte";
  import DeviceDrawer from "./net/DeviceDrawer.svelte";
  import EditDevice from "./net/EditDevice.svelte";
  import Sources from "./net/Sources.svelte";
  import { get, post, errText } from "../lib/api";
  import { resource } from "../lib/resource.svelte";
  import { subscribe } from "../lib/stream.svelte";
  import { tick } from "../lib/now.svelte";
  import { route, href, go } from "../lib/router.svelte";
  import { toast } from "../lib/toast.svelte";
  import { hourMin, num } from "../lib/format";
  import type { NetConnSnapshot, NetDNSReport, NetDevice, NetStatus } from "../lib/types";
  import { tr } from "../lib/i18n";

  type Tab = "mapa" | "dispositivos" | "conexiones" | "dns";
  const TABS: { value: Tab; label: string }[] = [
    { value: "mapa", label: tr("Mapa") },
    { value: "dispositivos", label: "Devices" },
    { value: "conexiones", label: tr("Conexiones") },
    { value: "dns", label: "DNS" },
  ];

  const tab = $derived<Tab>((TABS.find((t) => t.value === route.parts[1])?.value ?? "mapa") as Tab);
  const openId = $derived(route.parts[2] ?? "");

  const status = resource(() => get<NetStatus>("/api/net/status"), { every: 30_000 });
  const list = resource(() => get<NetDevice[]>("/api/net/devices"), { every: 120_000 });
  $effect(() => subscribe<NetStatus>("net.status", (s) => status.set(s)));
  $effect(() => subscribe<NetDevice[]>("net.devices", (d) => list.set(d)));

  // Para el tile de conexiones: una lectura cada tanto (con la pestaña abierta llega en vivo).
  let conns = $state<NetConnSnapshot | null>(null);
  $effect(() => {
    if (tab === "conexiones") return subscribe<NetConnSnapshot>("net.conns", (s) => (conns = s));
    let stop = false;
    const load = () => get<NetConnSnapshot>("/api/net/connections").then((s) => !stop && (conns = s), () => {});
    load();
    const t = setInterval(() => !document.hidden && load(), 60_000);
    return () => {
      stop = true;
      clearInterval(t);
    };
  });

  const devs = $derived(list.data ?? []);
  const devMap = $derived(new Map(devs.map((d) => [d.id, d])));
  const st = $derived(status.data);
  const online = $derived(devs.filter((d) => d.online).length);
  const fresh = $derived(devs.filter((d) => tick.now - d.first_seen < 86_400_000));
  // DNS de toda la red: lo mismo que la pestaña DNS (estadísticas de AdGuard, cacheadas un
  // minuto en el server), no la suma de lo que Sentinel leyó por equipo.
  const dns = resource(() => get<NetDNSReport>("/api/net/dns"), { every: 60_000 });
  const dnsRep = $derived(dns.data);
  const hasDNS = $derived(!!dnsRep && dnsRep.adguard.configured && (dnsRep.queries > 0 || dnsRep.hours.length > 0));
  const haOK = $derived(!!st?.sources.find((s) => s.id === "ha")?.ok);

  let editing = $state<NetDevice | null>(null);
  const opened = $derived(openId ? devMap.get(openId) : undefined);

  function openDevice(id: string) {
    go("red", tab, id);
  }
  function closeDevice() {
    go("red", tab);
  }

  function saved(d: NetDevice) {
    if (list.data) list.set(list.data.map((x) => (x.id === d.id ? d : x)));
    editing = null;
  }

  let scanning = $state(false);
  async function scanNow() {
    scanning = true;
    try {
      status.set(await post<NetStatus>("/api/net/scan"));
      toast(tr("Escaneo de la red en marcha: los equipos nuevos aparecen en unos segundos."), "info");
    } catch (e) {
      toast(tr("No se pudo escanear: {0}", errText(e)), "crit");
    } finally {
      scanning = false;
    }
  }
</script>

<PageHeader title={tr("Red")} sub={st ? tr("Equipos de {0}{1} y del tailnet, conexiones del server y DNS por equipo.", st.subnet || tr("la LAN"), st.iface ? ` (${st.iface})` : "") : tr("Equipos de la LAN y del tailnet, conexiones del server y DNS por equipo.")}>
  {#if st?.scan.available}
    <button class="btn sm" onclick={scanNow} disabled={scanning || st.scan.running} title={tr("Corre ahora el escaneo liviano de la subred (nmap -sn: un ping por ARP a cada dirección, sin puertos).")}>
      <Radar size={13} />
      {st.scan.running || scanning ? tr("Escaneando…") : tr("Escanear la red")}
    </button>
  {/if}
  <Seg value={tab} options={TABS} label={tr("Pestañas de Red")} onchange={(v) => go("red", v)} />
</PageHeader>

{#if status.error && !st}
  <Banner text={tr("No se pudo leer el estado de Red: {0}", status.error)} retry={status.reload} />
{/if}

<div class="tiles">
  <StatTile
    label="Online"
    help={tr("Equipos con alguna señal en los últimos minutos (ARP, router, DNS, escaneo o Tailscale). El tiempo se cambia en Settings → Red → Offline después de.")}
    value={list.data ? { v: num(online), u: tr("de {0}", num(devs.length)) } : null}
    loading={list.loading}
    sub={list.data ? tr("{0} en la LAN · {1} solo en el tailnet", num(devs.filter((d) => d.net === "lan").length), num(devs.filter((d) => d.net === "tailscale").length)) : undefined}
  />
  <StatTile
    label={tr("Nuevos en 24 h")}
    help={tr("Equipos que Sentinel vio por primera vez en las últimas 24 horas. Los celulares con MAC privada pueden aparecer como nuevos cuando cambian de MAC.")}
    value={list.data ? { v: num(fresh.length), u: "" } : null}
    loading={list.loading}
    sub={fresh.length ? fresh.slice(0, 2).map((d) => d.name).join(", ") + (fresh.length > 2 ? tr(" y {0} más", fresh.length - 2) : "") : list.data ? tr("Ninguno") : undefined}
  />
  <StatTile
    label={tr("Conexiones vivas")}
    help={tr("Entradas de la tabla de conexiones del kernel del server (nf_conntrack): lo que entra, sale o pasa por el server. El tráfico entre otros equipos de la LAN no pasa por acá.")}
    value={conns?.available ? { v: num(conns.total), u: "" } : null}
    loading={!conns}
    sub={conns ? (conns.available ? Object.entries(conns.by_proto).sort((a, b) => b[1] - a[1]).slice(0, 3).map(([p, n]) => `${num(n)} ${p}`).join(" · ") : tr("No se pueden leer")) : undefined}
  />
  <StatTile
    label={tr("Consultas DNS en 24 h")}
    help={tr("Consultas de toda la red en las últimas 24 horas según las estadísticas de AdGuard Home, y cuántas bloqueó. Son los mismos números que la pestaña DNS. Si cubren menos de 24 horas, dice desde cuándo.")}
    value={hasDNS && dnsRep ? { v: num(dnsRep.queries), u: "" } : null}
    loading={dns.loading}
    sub={hasDNS && dnsRep ? tr("{0} bloqueadas ({1} %){2}", num(dnsRep.blocked), num(dnsRep.queries ? (dnsRep.blocked / dnsRep.queries) * 100 : 0, 1), dnsRep.from ? tr(" · desde las {0}", hourMin(dnsRep.from)) : "") : st && !st.adguard.configured ? tr("Sin AdGuard") : undefined}
  />
</div>

{#if st}<Sources status={st} />{/if}

{#if st && !haOK && tab !== "dns"}
  <p class="note meta">
    {tr("Sin los device_tracker del router en Home Assistant no se ven los equipos que no hablan con el server ni si están por cable o Wi-Fi.")}
    <a href={href("settings", "home")}>{tr("Conectá Home Assistant en Settings → Hogar")}</a>.
  </p>
{/if}

<div class="tab-body">
  {#if list.error && !list.data && tab !== "dns" && tab !== "conexiones"}
    <Banner text={tr("No se pudo cargar la lista de equipos: {0}", list.error)} retry={list.reload} />
  {:else if tab === "mapa"}
    {#if list.data && !devs.length}
      <div class="panel"><Empty icon={Network} title={tr("Todavía no hay equipos")} text={tr("Aparecen cuando el server ve a sus vecinos, termina el primer escaneo o llegan los datos de Home Assistant y Tailscale.")} /></div>
    {:else}
      <NetMapView devices={devMap} onopen={openDevice} />
    {/if}
  {:else if tab === "dispositivos"}
    <DeviceTable devices={devs} loading={list.loading} onopen={openDevice} onedit={(d) => (editing = d)} />
  {:else if tab === "conexiones"}
    <Connections devices={devMap} onopen={openDevice} />
  {:else if tab === "dns"}
    {#if st && !st.adguard.configured}
      <div class="panel">
        <Empty icon={SettingsIcon} title={tr("Falta conectar AdGuard Home")} text={tr("El DNS por equipo sale del registro de consultas de AdGuard Home: qué dominios pide cada equipo, cuáles se bloquean y a qué hora hay actividad.")}>
          <ol class="steps">
            <li>{tr("Fijate en qué dirección responde el panel de AdGuard Home desde el server (por ejemplo http://127.0.0.1:3000).")}</li>
            <li>{tr("Cargá esa URL, el usuario y la clave del panel en Settings → Red. Sentinel solo lee: no cambia reglas.")}</li>
            <li>{tr("Para que el DNS de cada equipo aparezca, los equipos tienen que usar AdGuard como DNS (lo reparte el router por DHCP).")}</li>
          </ol>
        </Empty>
        <div class="cta"><a class="btn sm primary" href={href("settings", "net")}><SettingsIcon size={13} /> {tr("Cargar AdGuard en Settings → Red")}</a></div>
      </div>
    {:else}
      <Dns devices={devMap} adguard={st?.adguard} onopen={openDevice} />
    {/if}
  {/if}
</div>

{#if openId}
  <DeviceDrawer id={openId} base={opened} devices={devMap} onclose={closeDevice} onsaved={(d) => saved(d)} onopen={openDevice} />
{/if}
{#if editing}
  <EditDevice device={editing} onclose={() => (editing = null)} onsaved={saved} />
{/if}


<style>
  .tiles {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: 12px;
    margin-bottom: 12px;
  }
  .note {
    margin: 0 0 12px;
    font-size: 12.5px;
  }
  .tab-body {
    min-width: 0;
  }
  .steps {
    text-align: left;
    max-width: 62ch;
    margin: 4px 0 0;
    padding-left: 20px;
    font-size: 13px;
    color: var(--text-2);
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .cta {
    display: flex;
    justify-content: center;
    padding: 0 16px 24px;
  }
  .cta .btn {
    text-decoration: none;
  }
</style>
