// Mock de Red (/api/net/...): una LAN inventada con unos 35 equipos, un tailnet chico, las
// conexiones que pasan por el server (cambian solas) y el DNS de un AdGuard de mentira. Las
// formas siguen a internal/netmap (ver lib/types.ts). Nada de esto es de una red real: IPs de
// documentación (192.0.2.x, 100.64.0.x), MACs locales (02:00:00:...) y dominios de ejemplo.
import type {
  Field,
  NetClientCount,
  NetConn,
  NetConnSnapshot,
  NetDevice,
  NetDeviceDetail,
  NetDNSHour,
  NetDNSReport,
  NetDomainCount,
  NetEndpoint,
  NetFlow,
  NetKind,
  NetMap,
  NetMapEdge,
  NetMapNode,
  NetPort,
  NetPresenceHour,
  NetQuery,
  NetStatus,
} from "../types";

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;
const now = () => Date.now();

export const netSettingsSection = {
  id: "net",
  title: "Red",
  help: "Inventario de los equipos de la LAN y del tailnet, conexiones que pasan por el server y DNS por equipo. Sale de la tabla de vecinos del server (ip neigh), un escaneo liviano con nmap, los device_tracker del router en Home Assistant, los clientes y el registro de consultas de AdGuard Home, Tailscale y los hosts de Sentinel.",
  fields: [
    { key: "net.subnet", label: "Subred a escanear", type: "text", default: "", help: "Rango que recorre el escaneo de nmap, en formato CIDR (por ejemplo 192.0.2.0/24). Vacío: la subred de la interfaz principal del server (la que tiene la ruta por defecto). Rangos de más de 1024 direcciones no se escanean. Vale desde el próximo escaneo." },
    { key: "net.scan", label: "Escanear la red", type: "bool", default: true, help: "Si está activado, cada tanto el server corre `nmap -sn` sobre la subred: es un ping por ARP a cada dirección, sin tocar puertos, y encuentra equipos que no hablaron con el server. Apagado, el inventario sale solo de lo que el server ya ve (vecinos, Home Assistant, AdGuard, Tailscale). Hace falta nmap instalado." },
    { key: "net.scan_every", label: "Cada cuánto escanear", type: "duration", unit: "s", default: 900, min: 60, max: 86400, help: "Tiempo entre escaneos de la red con nmap. El escaneo de una /24 tarda unos segundos y casi no usa red. El escaneo de puertos de un equipo no es automático: se hace a pedido desde su detalle. Vale desde el próximo escaneo." },
    { key: "net.offline_after", label: "Offline después de", type: "duration", unit: "s", default: 600, min: 60, max: 86400, help: "Un equipo pasa a offline si en este tiempo no hubo ninguna señal de él: respuesta al ARP, el router (por Home Assistant) diciendo que está, una consulta DNS en AdGuard o el escaneo. Los celulares duermen la Wi-Fi: con un valor muy bajo aparecen y desaparecen todo el tiempo. Vale al instante." },
    { key: "net.adguard_url", label: "URL de AdGuard Home", type: "url", default: "", help: "Dirección del panel de AdGuard Home vista desde el server, por ejemplo http://127.0.0.1:3000. De ahí salen los nombres de los clientes y el registro de consultas: las últimas consultas, los dominios más pedidos y los bloqueados de cada equipo. Vacío: la sección Red funciona sin DNS. Vale al instante." },
    { key: "net.adguard_user", label: "Usuario de AdGuard", type: "text", default: "", help: "Usuario con el que se entra al panel de AdGuard Home. Sentinel solo lee (estado, clientes, estadísticas y registro de consultas); no cambia ninguna regla. Vale al instante." },
    { key: "net.adguard_password", label: "Clave de AdGuard", type: "secret", help: "Clave de ese usuario. Se guarda en secrets.json y no se vuelve a mostrar. Si es incorrecta, la sección Red lo avisa y sigue sin DNS." },
    { key: "net.dns_every", label: "Leer el registro de DNS cada", type: "duration", unit: "s", default: 60, min: 15, max: 3600, help: "Cada cuánto Sentinel le pide a AdGuard Home las consultas nuevas de su registro (solo desde la última leída, así que casi siempre es una página chica). De ahí salen las consultas por equipo, sus últimas consultas y si estuvo online por DNS. Más alto, menos pedidos a AdGuard y los datos de cada equipo llegan más tarde. Los totales de toda la red salen de las estadísticas de AdGuard. Vale desde la próxima lectura." },
    { key: "net.history_days", label: "Días de historia", type: "number", unit: "días", default: 30, min: 1, max: 365, help: "Cuántos días se guarda cuándo estuvo conectado cada equipo (de a 10 minutos) y cuántas consultas DNS hizo por hora. Bajarlo borra lo más viejo en la próxima limpieza (una vez por hora). Si la base se pasa del tope, se borra lo más viejo antes." },
    { key: "net.oui_url", label: "Fuente de fabricantes", type: "url", default: "https://standards-oui.ieee.org/oui/oui.csv", help: "De dónde se baja, una sola vez, la lista de fabricantes por prefijo de MAC (OUI) de la IEEE. Se guarda en la carpeta de datos (net/oui.csv) y se vuelve a bajar cada 90 días. Sin internet se usa la lista de nmap si está instalado; si no, el fabricante queda vacío. Vacío: no se baja nada." },
    { key: "net.reverse_dns", label: "Nombres de las IPs remotas", type: "bool", default: true, help: "Si está activado, a las IPs de internet de las conexiones vivas se les busca el nombre: primero lo que resolvió AdGuard (el dominio que pidió el equipo) y si no, DNS inverso (guardado una hora). Solo mientras alguien mira las conexiones." },
    { key: "net.log_presence", label: "Avisar en Logs", type: "bool", default: true, help: "Si está activado, la sección Logs recibe una línea cuando aparece un equipo que nunca se había visto y cuando un equipo conocido se desconecta. Los equipos con MAC privada (celulares) cambian de MAC cada tanto y aparecen como nuevos." },
  ] as Field[],
};

// ---------- inventario ----------

type Pattern = "always" | "day" | "evening" | "work" | "rare" | "gone" | "never";

interface Seed {
  name: string;
  kind: NetKind;
  ip: string;
  vendor?: string;
  why: string;
  pattern: Pattern;
  sources: NetDevice["sources"];
  link?: "wifi24" | "wifi5" | "wired";
  random?: boolean;
  hostname?: string;
  host_id?: string;
  ts?: { os: string; ip: string; exit?: boolean; option?: boolean };
  gateway?: boolean;
  self?: boolean;
  firstDays?: number;
  nameFrom?: string;
  ports?: NetPort[];
  /** MAC de otra interfaz del mismo equipo (la Wi-Fi del server). */
  wifiMac?: string;
}

const seeds: Seed[] = [
  { name: "Router", kind: "router", ip: "192.0.2.1", vendor: "TP-Link Systems", why: "Es la puerta de enlace de la red", pattern: "always", sources: ["neigh", "nmap", "adguard"], gateway: true, link: "wired", nameFrom: "ip", ports: [{ port: 53, proto: "tcp", service: "domain" }, { port: 80, proto: "tcp", service: "http" }, { port: 443, proto: "tcp", service: "https" }] },
  { name: "server", kind: "server", ip: "192.0.2.10", vendor: "Intel Corporate", why: "Es el server donde corre Sentinel", pattern: "always", sources: ["self", "sentinel", "tailscale", "ha"], self: true, host_id: "server", hostname: "server", link: "wired", ts: { os: "linux", ip: "100.64.0.1" }, nameFrom: "sentinel", wifiMac: "02:00:00:0a:0b:0c" },
  { name: "hub", kind: "raspberry", ip: "192.0.2.11", vendor: "Raspberry Pi Trading", why: "Fabricante Raspberry Pi", pattern: "always", sources: ["neigh", "nmap", "ha", "adguard", "tailscale", "sentinel"], host_id: "hub", hostname: "hub", link: "wired", ts: { os: "linux", ip: "100.64.0.2" }, nameFrom: "sentinel" },
  { name: "PC escritorio", kind: "pc", ip: "192.0.2.20", vendor: "Micro-Star International", why: "Host de Sentinel con Windows", pattern: "day", sources: ["neigh", "nmap", "ha", "adguard", "tailscale", "sentinel"], host_id: "main", hostname: "pc-escritorio", link: "wired", ts: { os: "windows", ip: "100.64.0.3" }, nameFrom: "sentinel", ports: [{ port: 135, proto: "tcp", service: "msrpc" }, { port: 445, proto: "tcp", service: "microsoft-ds" }, { port: 3389, proto: "tcp", service: "ms-wbt-server" }] },
  { name: "Notebook", kind: "laptop", ip: "192.0.2.21", vendor: "Intel Corporate", why: "El nombre dice notebook", pattern: "evening", sources: ["neigh", "nmap", "ha", "adguard", "tailscale"], hostname: "notebook", link: "wifi5", ts: { os: "windows", ip: "100.64.0.4" }, nameFrom: "ha" },
  { name: "Notebook trabajo", kind: "laptop", ip: "192.0.2.22", vendor: "AzureWave Technology", why: "Placa Wi-Fi de notebook (AzureWave)", pattern: "work", sources: ["neigh", "ha", "adguard"], link: "wifi5", nameFrom: "ha" },
  { name: "Celular 1", kind: "phone", ip: "192.0.2.30", why: "El nombre dice celular y la MAC es privada", pattern: "always", sources: ["neigh", "nmap", "ha", "adguard"], random: true, link: "wifi5", nameFrom: "ha" },
  { name: "Celular 2", kind: "phone", ip: "192.0.2.31", why: "El nombre dice celular y la MAC es privada", pattern: "evening", sources: ["neigh", "ha", "adguard"], random: true, link: "wifi5", nameFrom: "ha" },
  { name: "Celular 3", kind: "phone", ip: "192.0.2.32", why: "MAC privada y sin puertos abiertos", pattern: "rare", sources: ["ha", "adguard"], random: true, link: "wifi24", nameFrom: "adguard", firstDays: 0.4 },
  { name: "Celular visitas", kind: "phone", ip: "192.0.2.33", why: "MAC privada", pattern: "gone", sources: ["ha"], random: true, link: "wifi24", nameFrom: "ha", firstDays: 2 },
  { name: "Tablet", kind: "phone", ip: "192.0.2.34", vendor: "Samsung Electronics", why: "El nombre dice tablet", pattern: "evening", sources: ["neigh", "ha", "adguard"], link: "wifi5", nameFrom: "ha" },
  { name: "Tele living", kind: "tv", ip: "192.0.2.40", vendor: "LG Electronics", why: "El nombre dice tele", pattern: "evening", sources: ["neigh", "nmap", "ha", "adguard"], link: "wifi5", nameFrom: "ha", ports: [{ port: 3000, proto: "tcp", service: "ppp" }, { port: 3001, proto: "tcp", service: "nessus" }] },
  { name: "Tele dormitorio", kind: "tv", ip: "192.0.2.41", vendor: "Hisense", why: "Fabricante de teles (Hisense)", pattern: "rare", sources: ["ha", "adguard"], link: "wifi24", nameFrom: "ha" },
  { name: "Chromecast", kind: "tv", ip: "192.0.2.42", vendor: "Google", why: "Tiene el puerto de Cast (8009)", pattern: "always", sources: ["neigh", "nmap", "ha", "adguard"], link: "wifi5", nameFrom: "ha", ports: [{ port: 8008, proto: "tcp", service: "http" }, { port: 8009, proto: "tcp", service: "ajp13" }] },
  { name: "Consola", kind: "console", ip: "192.0.2.45", vendor: "Sony Interactive Entertainment", why: "Fabricante de consolas (Sony Interactive)", pattern: "evening", sources: ["neigh", "ha", "adguard"], link: "wired", nameFrom: "ha" },
  { name: "Enchufe heladera", kind: "iot", ip: "192.0.2.50", vendor: "Tuya Smart", why: "Fabricante de enchufes (Tuya)", pattern: "always", sources: ["neigh", "nmap", "ha"], link: "wifi24", nameFrom: "ha", ports: [{ port: 6668, proto: "tcp", service: "irc" }] },
  { name: "Enchufe escritorio", kind: "iot", ip: "192.0.2.51", vendor: "Tuya Smart", why: "Fabricante de enchufes (Tuya)", pattern: "always", sources: ["neigh", "nmap", "ha"], link: "wifi24", nameFrom: "ha" },
  { name: "Enchufe rack", kind: "iot", ip: "192.0.2.52", vendor: "Tuya Smart", why: "Fabricante de enchufes (Tuya)", pattern: "always", sources: ["neigh", "nmap", "ha"], link: "wifi24", nameFrom: "ha" },
  { name: "Enchufe lavarropas", kind: "iot", ip: "192.0.2.53", vendor: "Tuya Smart", why: "Fabricante de enchufes (Tuya)", pattern: "always", sources: ["neigh", "nmap", "ha"], link: "wifi24", nameFrom: "ha" },
  { name: "Enchufe tele", kind: "iot", ip: "192.0.2.54", vendor: "Tuya Smart", why: "Fabricante de enchufes (Tuya)", pattern: "always", sources: ["neigh", "nmap", "ha"], link: "wifi24", nameFrom: "ha" },
  { name: "Luz cocina", kind: "iot", ip: "192.0.2.55", vendor: "Shelly Group", why: "Fabricante de domótica (Shelly)", pattern: "always", sources: ["neigh", "nmap", "ha", "adguard"], link: "wifi24", nameFrom: "ha", ports: [{ port: 80, proto: "tcp", service: "http" }] },
  { name: "Sensor living", kind: "iot", ip: "192.0.2.56", vendor: "Espressif", why: "Placa Espressif (ESP32/ESP8266)", pattern: "always", sources: ["neigh", "nmap", "ha"], hostname: "sensor-living", link: "wifi24", nameFrom: "dns", ports: [{ port: 6053, proto: "tcp", service: "x11" }] },
  { name: "Sensor patio", kind: "iot", ip: "192.0.2.57", vendor: "Espressif", why: "Placa Espressif (ESP32/ESP8266)", pattern: "always", sources: ["neigh", "nmap", "ha"], hostname: "sensor-patio", link: "wifi24", nameFrom: "dns" },
  { name: "Parlante", kind: "iot", ip: "192.0.2.58", vendor: "Amazon Technologies", why: "El nombre dice parlante", pattern: "always", sources: ["neigh", "nmap", "ha", "adguard"], link: "wifi24", nameFrom: "ha" },
  { name: "Aire dormitorio", kind: "iot", ip: "192.0.2.59", vendor: "Espressif", why: "Placa Espressif (ESP32/ESP8266)", pattern: "always", sources: ["neigh", "ha"], link: "wifi24", nameFrom: "ha" },
  { name: "Cámara patio", kind: "camera", ip: "192.0.2.60", vendor: "Reolink Innovation", why: "Tiene RTSP (554)", pattern: "always", sources: ["neigh", "nmap", "ha"], link: "wired", nameFrom: "ha", ports: [{ port: 80, proto: "tcp", service: "http" }, { port: 554, proto: "tcp", service: "rtsp" }, { port: 8000, proto: "tcp", service: "http-alt" }] },
  { name: "Cámara entrada", kind: "camera", ip: "192.0.2.61", vendor: "Reolink Innovation", why: "Fabricante de cámaras (Reolink)", pattern: "always", sources: ["neigh", "nmap", "ha"], link: "wifi24", nameFrom: "ha" },
  { name: "Impresora", kind: "printer", ip: "192.0.2.70", vendor: "Seiko Epson", why: "Tiene el puerto de impresión (9100)", pattern: "rare", sources: ["neigh", "nmap", "ha"], link: "wifi24", nameFrom: "dns", hostname: "impresora", ports: [{ port: 80, proto: "tcp", service: "http" }, { port: 631, proto: "tcp", service: "ipp" }, { port: 9100, proto: "tcp", service: "jetdirect" }] },
  // Nombres largos con guión: tienen que verse en un renglón con "…", no partidos.
  { name: "decodificador-living", kind: "tv", ip: "192.0.2.43", vendor: "CommScope", why: 'El nombre dice "decodificador"', pattern: "evening", sources: ["neigh", "ha", "adguard"], link: "wired", nameFrom: "ha", hostname: "decodificador-living" },
  { name: "DESKTOP-7Q2ZK4M", kind: "pc", ip: "192.0.2.23", vendor: "Micro-Star International", why: 'El nombre dice "desktop"', pattern: "day", sources: ["neigh", "ha", "adguard"], link: "wired", nameFrom: "adguard", hostname: "DESKTOP-7Q2ZK4M" },
  { name: "LT-OFICINA-0042", kind: "laptop", ip: "192.0.2.24", vendor: "Intel Corporate", why: "Placa Wi-Fi de notebook (Intel)", pattern: "work", sources: ["ha", "adguard"], link: "wifi5", nameFrom: "ha", hostname: "LT-OFICINA-0042" },
  { name: "Samsung-Galaxy-Tab-S6", kind: "phone", ip: "192.0.2.35", vendor: "Samsung Electronics", why: 'El nombre dice "galaxy"', pattern: "evening", sources: ["neigh", "ha", "adguard"], link: "wifi5", nameFrom: "ha" },
  { name: "Galaxy-A35-de-visita", kind: "phone", ip: "192.0.2.36", why: 'El nombre dice "galaxy"', pattern: "rare", sources: ["ha", "adguard"], random: true, link: "wifi24", nameFrom: "ha" },
  { name: "device-of-unknown-7f3a", kind: "other", ip: "192.0.2.92", why: "Sin pistas", pattern: "never", sources: ["ha"], link: "wifi24", nameFrom: "ha", firstDays: 0.1 },
  { name: "Repetidor Wi-Fi", kind: "router", ip: "192.0.2.2", vendor: "TP-Link Systems", why: "El nombre dice repetidor", pattern: "always", sources: ["neigh", "nmap"], link: "wired", nameFrom: "dns", hostname: "repetidor" },
  { name: "Espressif 3a:91", kind: "iot", ip: "192.0.2.90", vendor: "Espressif", why: "Placa Espressif (ESP32/ESP8266)", pattern: "always", sources: ["neigh", "nmap"], link: "wifi24", nameFrom: "vendor", firstDays: 0.2 },
  { name: "192.0.2.91", kind: "other", ip: "192.0.2.91", why: "No hay datos para saber qué es", pattern: "rare", sources: ["nmap"], link: "wifi24", nameFrom: "ip", random: true },
  // Solo en el tailnet
  { name: "Celular (tailnet)", kind: "phone", ip: "100.64.0.5", why: "Tailscale dice iOS", pattern: "day", sources: ["tailscale"], ts: { os: "iOS", ip: "100.64.0.5" }, nameFrom: "tailscale" },
  { name: "VPS", kind: "server", ip: "100.64.0.9", why: "Tailscale dice Linux y se ofrece como exit node", pattern: "always", sources: ["tailscale"], ts: { os: "linux", ip: "100.64.0.9", option: true }, nameFrom: "tailscale" },
  { name: "Notebook viaje", kind: "laptop", ip: "100.64.0.7", why: "Tailscale dice macOS", pattern: "gone", sources: ["tailscale"], ts: { os: "macOS", ip: "100.64.0.7" }, nameFrom: "tailscale" },
];

const hex2 = (n: number) => n.toString(16).padStart(2, "0");
const idOf = (s: Seed, i: number) => (s.ts && !s.sources.some((x) => x !== "tailscale") ? `ts-${hex2(i)}` : `m020000${hex2(0x10 + i)}${hex2((i * 37) & 255)}${hex2((i * 91) & 255)}`);
const macOf = (i: number, random?: boolean) => `${random ? "0a" : "02"}:00:00:${hex2(0x10 + i)}:${hex2((i * 37) & 255)}:${hex2((i * 91) & 255)}`;

/** ¿Estaba conectado en t? Según el patrón de cada equipo (determinista). */
function onlineAt(p: Pattern, t: number, i: number): boolean {
  const d = new Date(t);
  const h = d.getHours() + d.getMinutes() / 60;
  const wd = d.getDay();
  const jitter = (Math.sin(Math.floor(t / HOUR) * 12.9898 + i * 78.233) * 43758.5453) % 1;
  switch (p) {
    case "always":
      return Math.abs(jitter) > 0.03;
    case "day":
      return h >= 8 && h < 23;
    case "evening":
      return (h >= 18 && h < 24) || (wd % 6 === 0 && h >= 10);
    case "work":
      return wd >= 1 && wd <= 5 && h >= 9 && h < 18;
    case "rare":
      return Math.abs(jitter) > 0.8 && h >= 12;
    case "gone":
      return t < now() - 1.5 * DAY && t > now() - 2.2 * DAY && h >= 14;
    case "never":
      return false;
  }
}

const overrides: Record<string, { name?: string; kind?: NetKind }> = {};
const portScans: Record<string, { ports: NetPort[]; at: number }> = {};

function lastSeenOf(s: Seed, i: number): number {
  const t = now();
  if (s.pattern === "never") return 0;
  if (onlineAt(s.pattern, t, i)) return t - Math.round(5_000 + ((i * 7919) % 50_000));
  for (let k = 1; k < 24 * 8; k++) {
    const x = t - k * HOUR;
    if (onlineAt(s.pattern, x, i)) return x + 40 * MIN;
  }
  return t - 9 * DAY;
}

function device(s: Seed, i: number): NetDevice {
  const id = idOf(s, i);
  const o = overrides[id];
  const t = now();
  const online = s.self || onlineAt(s.pattern, t, i);
  const tsOnly = !!s.ts && !s.sources.some((x) => x !== "tailscale");
  const ha = s.sources.includes("ha") && !s.self
    ? {
        entity_id: `device_tracker.${s.name.toLowerCase().normalize("NFD").replace(/\p{Diacritic}/gu, "").replace(/[^a-z0-9]+/g, "_")}`,
        name: s.name,
        state: online ? "home" : "not_home",
        source_type: "router",
        attrs:
          s.link === "wired"
            ? { connection: "wired" }
            : { connection: s.link === "wifi5" ? "host_5G" : "host_2G", band: s.link === "wifi5" ? "5G" : "2G", signal: -40 - ((i * 7) % 35), up_speed: online ? (i * 913) % 40_000 : 0, down_speed: online ? (i * 4111) % 400_000 : 0 },
        changed: t - ((i * 3_600_000) % (2 * DAY)),
      }
    : undefined;
  const scan = portScans[id];
  return {
    id,
    name: o?.name || s.name,
    auto_name: s.name,
    name_from: o?.name ? "user" : (s.nameFrom ?? "ha"),
    kind: o?.kind || s.kind,
    auto_kind: s.kind,
    kind_why: s.why,
    mac: tsOnly ? undefined : macOf(i, s.random),
    macs: tsOnly ? [] : [macOf(i, s.random), ...(s.wifiMac ? [s.wifiMac] : [])],
    random_mac: s.random || undefined,
    ip: s.ip,
    ips: s.ts && !tsOnly ? [s.ip, s.ts.ip] : [s.ip],
    vendor: s.vendor,
    hostname: s.hostname,
    net: tsOnly ? "tailscale" : "lan",
    online,
    first_seen: t - (s.firstDays ?? 60 + ((i * 13) % 200)) * DAY,
    last_seen: s.self ? t : lastSeenOf(s, i),
    sources: s.sources,
    gateway: s.gateway,
    self: s.self,
    host_id: s.host_id,
    tailscale: s.ts
      ? {
          id: `n${hex2(i)}CNTRL`,
          host_name: s.hostname ?? s.name.toLowerCase().replace(/[^a-z0-9]+/g, "-"),
          dns_name: `${s.hostname ?? s.name.toLowerCase().replace(/[^a-z0-9]+/g, "-")}.example.ts.net`,
          os: s.ts.os,
          ips: [s.ts.ip],
          online: s.pattern === "gone" ? false : onlineAt(s.pattern, t, i) || !!s.self,
          exit_node_option: s.ts.option,
          rx_bytes: (i * 7_919_993) % 900_000_000,
          tx_bytes: (i * 3_141_597) % 300_000_000,
          relay: "gru",
          direct: i % 3 !== 0,
          last_seen: lastSeenOf(s, i),
          self: s.self,
        }
      : undefined,
    ha,
    ports: scan ? scan.ports : [],
    ports_at: scan?.at,
    override: o && (o.name || o.kind) ? { ...o } : undefined,
    dns: s.sources.includes("adguard") ? { queries: 200 + ((i * 977) % 4000), blocked: (i * 131) % 600 } : undefined,
  };
}

const devices = () => seeds.map(device);
const findDevice = (id: string) => {
  const i = seeds.findIndex((s, k) => idOf(s, k) === id);
  return i < 0 ? null : { seed: seeds[i], i, dev: device(seeds[i], i) };
};
const byIP = () => {
  const m = new Map<string, NetDevice>();
  for (const d of devices()) for (const ip of d.ips) m.set(ip, d);
  return m;
};

// ---------- estado ----------

let scanRunning = false;
let lastScan = now() - 7 * MIN;

function status(): NetStatus {
  const ds = devices();
  const lan = ds.filter((d) => d.net === "lan");
  const every = Number(900);
  return {
    subnet: "192.0.2.0/24",
    subnet_auto: true,
    iface: "eno1",
    gateway: "192.0.2.1",
    root: true,
    devices: ds.length,
    online: ds.filter((d) => d.online).length,
    sources: [
      { id: "neigh", label: "Vecinos del server (ip neigh)", ok: true, count: lan.filter((d) => d.sources.includes("neigh")).length, last_at: now() - 12_000 },
      { id: "nmap", label: "Escaneo con nmap", ok: true, count: lan.filter((d) => d.sources.includes("nmap")).length, last_at: lastScan },
      { id: "ha", label: "Home Assistant (router)", ok: true, count: ds.filter((d) => d.ha).length, detail: "device_tracker del router", last_at: now() - 40_000 },
      { id: "adguard", label: "AdGuard Home", ok: true, count: ds.filter((d) => d.dns).length, last_at: now() - 25_000 },
      { id: "tailscale", label: "Tailscale", ok: true, count: ds.filter((d) => d.tailscale).length, last_at: now() - 20_000 },
      { id: "sentinel", label: "Hosts de Sentinel", ok: true, count: ds.filter((d) => d.host_id).length, last_at: now() - 5_000 },
      { id: "conntrack", label: "Conexiones (nf_conntrack)", ok: true, count: 0, detail: "se lee solo mientras alguien mira las conexiones" },
    ],
    scan: { available: true, enabled: true, every, running: scanRunning, last_at: lastScan, last_found: 27, last_took_ms: 4_310, next_at: lastScan + every * 1000 },
    oui: { state: "ready", source: "ieee", entries: 38_214 },
    adguard: { configured: true, state: "ok", url: "http://127.0.0.1:3000", version: "v0.107.0", last_at: now() - 25_000 },
  };
}

// ---------- mapa ----------

// Más de 20 containers, varios de un mismo proyecto de compose (nombres con el prefijo del
// proyecto repetido): en el mapa van agrupados por proyecto. immich no trae el label de servicio
// (se saca del nombre).
const compose: Record<string, string[]> = {
  mediastack: ["jellyfin", "sonarr", "radarr", "prowlarr", "qbittorrent"],
  paperless: ["webserver", "broker", "db", "gotenberg", "tika"],
  immich: ["server", "machine-learning", "redis", "database"],
  monitoring: ["prometheus", "grafana"],
  homeassistant: ["homeassistant"],
};
const loose = ["adguardhome", "mosquitto", "frigate", "zigbee2mqtt", "nginx-proxy", "uptime-kuma"];
const containers: { name: string; project?: string; service?: string }[] = [
  ...loose.map((name) => ({ name })),
  ...Object.entries(compose).flatMap(([project, svcs]) => svcs.map((svc) => ({ name: `${project}-${svc}-1`, project, service: project === "immich" ? undefined : svc }))),
];

function netMap(): NetMap {
  const nodes: NetMapNode[] = [
    { id: "internet", kind: "internet", name: "Internet", online: true, group: "internet" },
    { id: "tailnet", kind: "tailnet", name: "Tailscale", online: true, group: "tailnet" },
  ];
  const edges: NetMapEdge[] = [];
  const ds = devices();
  const router = ds.find((d) => d.gateway)!;
  for (const d of ds) {
    const group = d.net === "tailscale" ? "tailnet" : d.self ? "server" : "lan";
    const kind = d.gateway ? "router" : d.self ? "server" : d.kind;
    nodes.push({ id: `d:${d.id}`, kind, name: d.name, device_id: d.id, online: d.online, ip: d.ip, group });
    if (d.gateway) edges.push({ from: "internet", to: `d:${d.id}`, kind: "uplink" });
    else if (d.net === "lan") {
      const a = d.ha?.attrs as { connection?: string } | undefined;
      const wifi = a?.connection?.startsWith("host_");
      edges.push({ from: `d:${router.id}`, to: `d:${d.id}`, kind: !a ? "lan" : wifi ? "wifi" : "wired", label: !a ? undefined : wifi ? (a.connection === "host_5G" ? "5 GHz" : "2,4 GHz") : "cable" });
    }
    if (d.tailscale) edges.push({ from: "tailnet", to: `d:${d.id}`, kind: "tailnet" });
  }
  const srv = ds.find((d) => d.self)!;
  containers.forEach((c, k) => {
    nodes.push({ id: `c:${c.name}`, kind: "container", name: c.name, online: true, ip: `172.18.0.${k + 2}`, group: "server", project: c.project, service: c.service });
    edges.push({ from: `d:${srv.id}`, to: `c:${c.name}`, kind: "container" });
  });
  return { nodes, edges };
}

// ---------- conexiones ----------

const remotes: { ip: string; name?: string; from?: "adguard" | "dns" }[] = [
  { ip: "198.51.100.10", name: "api.example.com", from: "adguard" },
  { ip: "198.51.100.20", name: "cdn.example.org", from: "adguard" },
  { ip: "198.51.100.33", name: "video.example.net", from: "adguard" },
  { ip: "198.51.100.40", name: "updates.example.com", from: "adguard" },
  { ip: "203.0.113.5", name: "derp.example.net", from: "dns" },
  { ip: "203.0.113.17", name: "mqtt.ejemplo.com.ar", from: "adguard" },
  { ip: "203.0.113.80", name: "time.example.org", from: "dns" },
  { ip: "203.0.113.99" },
];

interface ConnSeed {
  proto: string;
  src: NetEndpoint;
  dst: NetEndpoint;
  base: number; // bytes/s típico
  state?: string;
  nat?: boolean;
  total: number;
}

let connSeeds: ConnSeed[] = [];
let prevSnap = 0;

function devEP(ip: string, port?: number): NetEndpoint {
  const d = byIP().get(ip);
  return d ? { ip, port, kind: d.self ? "server" : "device", device_id: d.id, name: d.name } : { ip, port, kind: "other" };
}

function buildConnSeeds() {
  const ds = devices();
  const out: ConnSeed[] = [];
  const add = (c: Omit<ConnSeed, "total">) => out.push({ ...c, total: Math.round(c.base * (30 + Math.random() * 600)) });
  // Equipos de la LAN → servicios del server (DNS a AdGuard, HA, MQTT)
  for (const d of ds.filter((x) => x.net === "lan" && x.online && !x.self)) {
    add({ proto: "udp", src: devEP(d.ip!, 40_000 + ((d.ip!.length * 977) % 20_000)), dst: { ip: "192.0.2.10", port: 53, kind: "container", name: "adguardhome" }, base: 40, nat: true });
    if (d.kind === "iot" && d.vendor === "Espressif") add({ proto: "tcp", src: devEP(d.ip!, 51_000), dst: { ip: "192.0.2.10", port: 6053, kind: "container", name: "homeassistant" }, base: 120, state: "ESTABLISHED", nat: true });
    if (d.kind === "iot" && d.vendor === "Shelly Group") add({ proto: "tcp", src: devEP(d.ip!, 52_100), dst: { ip: "192.0.2.10", port: 1883, kind: "container", name: "mosquitto" }, base: 60, state: "ESTABLISHED", nat: true });
    if (d.kind === "phone" || d.kind === "laptop") add({ proto: "tcp", src: devEP(d.ip!, 53_200), dst: { ip: "192.0.2.10", port: 8123, kind: "container", name: "homeassistant" }, base: 900, state: "ESTABLISHED", nat: true });
  }
  // Cámaras → frigate (RTSP, mucho tráfico)
  for (const d of ds.filter((x) => x.kind === "camera")) add({ proto: "tcp", src: { ip: "198.51.100.5", port: 41_000, kind: "container", name: "frigate" }, dst: devEP(d.ip!, 554), base: 480_000, state: "ESTABLISHED", nat: true });
  // Contenedores y procesos del server → internet
  const ep = (k: number, port: number): NetEndpoint => ({ ip: remotes[k].ip, port, kind: "internet", name: remotes[k].name, name_from: remotes[k].from });
  add({ proto: "tcp", src: { ip: "198.51.100.3", port: 45_120, kind: "container", name: "homeassistant" }, dst: ep(0, 443), base: 2_400, state: "ESTABLISHED", nat: true });
  add({ proto: "tcp", src: { ip: "198.51.100.3", port: 45_150, kind: "container", name: "homeassistant" }, dst: ep(5, 8883), base: 300, state: "ESTABLISHED", nat: true });
  add({ proto: "tcp", src: { ip: "198.51.100.2", port: 38_400, kind: "container", name: "adguardhome" }, dst: ep(1, 443), base: 6_000, state: "ESTABLISHED", nat: true });
  add({ proto: "udp", src: { ip: "192.0.2.10", port: 41_641, kind: "process", name: "tailscaled" }, dst: ep(4, 41_641), base: 18_000 });
  add({ proto: "tcp", src: { ip: "192.0.2.10", port: 50_002, kind: "process", name: "tailscaled" }, dst: ep(4, 443), base: 200, state: "ESTABLISHED" });
  add({ proto: "udp", src: { ip: "192.0.2.10", port: 123, kind: "process", name: "chronyd" }, dst: ep(6, 123), base: 4 });
  add({ proto: "tcp", src: { ip: "192.0.2.10", port: 50_600, kind: "process", name: "apt" }, dst: ep(3, 443), base: 0, state: "TIME_WAIT" });
  // Equipos del tailnet por el server (exit node / subred)
  add({ proto: "tcp", src: devEP("100.64.0.5", 61_000), dst: ep(2, 443), base: 220_000, state: "ESTABLISHED", nat: true });
  add({ proto: "tcp", src: devEP("100.64.0.3", 61_200), dst: { ip: "192.0.2.10", port: 8080, kind: "process", name: "sentinel" }, base: 3_000, state: "ESTABLISHED" });
  add({ proto: "tcp", src: { ip: "192.0.2.11", port: 59_000, kind: "device", device_id: devEP("192.0.2.11").device_id, name: "hub" }, dst: { ip: "192.0.2.10", port: 8080, kind: "process", name: "sentinel" }, base: 900, state: "ESTABLISHED" });
  add({ proto: "tcp", src: devEP("192.0.2.20", 49_800), dst: { ip: "192.0.2.10", port: 22, kind: "process", name: "sshd" }, base: 150, state: "ESTABLISHED" });
  add({ proto: "icmp", src: { ip: "198.51.100.3", kind: "container", name: "homeassistant" }, dst: devEP("192.0.2.1"), base: 1 });
  add({ proto: "udp", src: devEP("192.0.2.91", 5353), dst: { ip: "198.51.100.200", port: 5353, kind: "other" }, base: 0, nat: false });
  connSeeds = out;
}

function snapshot(): NetConnSnapshot {
  if (!connSeeds.length) buildConnSeeds();
  const t = now();
  const first = prevSnap === 0;
  const dt = first ? 0 : Math.max(1, (t - prevSnap) / 1000);
  prevSnap = t;
  const conns: NetConn[] = connSeeds.map((c, k) => {
    const r = c.base * (0.4 + Math.abs(Math.sin(t / 7_000 + k)) * 1.4);
    const inc = Math.round(r * dt);
    c.total += inc;
    const out = Math.round(c.total * (c.base > 100_000 ? 0.04 : 0.35));
    return {
      proto: c.proto,
      state: c.state,
      src: c.src,
      dst: c.dst,
      bytes_out: out,
      bytes_in: c.total - out,
      pkts_out: Math.round(out / 600) + 1,
      pkts_in: Math.round((c.total - out) / 900) + 1,
      rate: first ? null : inc / dt,
      nat: c.nat,
      assured: c.state === "ESTABLISHED" || undefined,
      unreplied: c.dst.kind === "other" || undefined,
    };
  });
  conns.sort((a, b) => (b.rate ?? 0) - (a.rate ?? 0) || b.bytes_in + b.bytes_out - (a.bytes_in + a.bytes_out));
  const groups = new Map<string, NetFlow>();
  for (const c of conns) {
    const sk = c.src.device_id ?? `${c.src.kind}:${c.src.name ?? c.src.ip}`;
    const dk = c.dst.device_id ?? `${c.dst.kind}:${c.dst.name ?? c.dst.ip}`;
    const k = `${sk}>${dk}`;
    const g = groups.get(k) ?? { src: { ...c.src, port: undefined }, dst: { ...c.dst }, conns: 0, bytes: 0, rate: null };
    g.conns++;
    g.bytes += c.bytes_in + c.bytes_out;
    if (c.rate != null) g.rate = (g.rate ?? 0) + c.rate;
    groups.set(k, g);
  }
  const flows = [...groups.values()].sort((a, b) => (b.rate ?? 0) - (a.rate ?? 0) || b.bytes - a.bytes).slice(0, 40);
  const by: Record<string, number> = {};
  for (const c of conns) by[c.proto] = (by[c.proto] ?? 0) + 1;
  // la tabla real tiene más entradas (TIME_WAIT, DNS de un segundo...): se agregan al total
  return { ts: t, available: true, acct: true, total: conns.length + 312, max: 262_144, conns, flows, by_proto: { ...by, udp: (by.udp ?? 0) + 280, tcp: (by.tcp ?? 0) + 32 } };
}

// ---------- DNS ----------

const domains = [
  "api.example.com", "cdn.example.org", "video.example.net", "updates.example.com", "time.example.org", "mqtt.ejemplo.com.ar",
  "fotos.example.com", "correo.example.net", "noticias.ejemplo.com.ar", "musica.example.org", "juegos.example.net", "clima.ejemplo.com.ar",
  "connectivity.example.com", "push.example.net", "telemetry.example.org", "static.example.com",
];
const blockedDomains = ["ads.example.com", "tracker.example.net", "metrics.example.org", "pixel.example.com", "banner.ejemplo.com.ar", "analytics.example.net"];

// Sentinel empezó a leer el registro de AdGuard hace un rato: lo de cada equipo cubre menos de
// 24 h (y lo dice), lo de toda la red sale de las estadísticas de AdGuard (24 h completas).
const DNS_SINCE = Date.now() - 5 * HOUR - 23 * MIN;

function dnsHours(seedN: number, scale: number, since = 0): NetDNSHour[] {
  const out: NetDNSHour[] = [];
  const end = Math.floor(now() / HOUR) * HOUR;
  for (let t = end - 23 * HOUR; t <= end; t += HOUR) {
    if (t + HOUR <= since) continue;
    const h = new Date(t).getHours();
    const act = h >= 8 ? (h >= 19 ? 1.4 : 1) : 0.25;
    const q = Math.round(scale * act * (0.7 + Math.abs(Math.sin(t / HOUR + seedN)) * 0.6));
    out.push({ t, queries: q, blocked: Math.round(q * (0.08 + 0.06 * Math.abs(Math.cos(t / HOUR + seedN)))) });
  }
  return out;
}

function topOf(list: string[], seedN: number, scale: number): NetDomainCount[] {
  return list
    .map((d, k) => ({ domain: d, n: Math.round(scale / (1 + k * 0.7) + ((k * 977 + seedN * 31) % 40)) }))
    .sort((a, b) => b.n - a.n);
}

function recentQueries(n: number, only?: NetDevice): NetQuery[] {
  const ds = only ? [only] : devices().filter((d) => d.dns && d.online);
  const out: NetQuery[] = [];
  let t = now() - 2_000;
  for (let k = 0; k < n; k++) {
    const d = ds[(k * 7) % ds.length];
    const blocked = k % 9 === 4;
    const dom = blocked ? blockedDomains[k % blockedDomains.length] : domains[(k * 5) % domains.length];
    const r = remotes.find((x) => x.name === dom);
    out.push({
      t,
      domain: dom,
      type: k % 5 === 3 ? "AAAA" : k % 11 === 7 ? "HTTPS" : "A",
      client: d?.ip ?? "192.0.2.99",
      device_id: d?.id,
      blocked,
      reason: blocked ? "FilteredBlackList" : k % 13 === 6 ? "Rewrite" : "NotFilteredNotFound",
      answer: blocked ? undefined : (r?.ip ?? `198.51.100.${(k * 13) % 250}`),
      ms: blocked ? 0.2 : Math.round((1 + ((k * 37) % 60)) * 10) / 10,
      cached: k % 3 === 0 || undefined,
    });
    t -= 900 + ((k * 4_177) % 12_000);
  }
  return out;
}

function dnsReport(device?: string): NetDNSReport {
  const st = status();
  if (device) {
    const f = findDevice(device);
    if (!f) return { adguard: st.adguard, queries: 0, blocked: 0, top_domains: [], top_blocked: [], top_clients: [], hours: [], recent: [], error: "No existe ese equipo." };
    const hours = dnsHours(f.i, 30 + (f.i % 5) * 20, DNS_SINCE);
    const q = hours.reduce((a, h) => a + h.queries, 0);
    const b = hours.reduce((a, h) => a + h.blocked, 0);
    return { adguard: st.adguard, period: "últimas consultas", queries: q, blocked: b, from: DNS_SINCE, hours_from: "sentinel", top_domains: topOf(domains, f.i, q / 6).slice(0, 10), top_blocked: topOf(blockedDomains, f.i, b / 3).slice(0, 10), top_clients: [], hours, recent: recentQueries(60, f.dev) };
  }
  const hours = dnsHours(1, 900);
  const q = hours.reduce((a, h) => a + h.queries, 0);
  const b = hours.reduce((a, h) => a + h.blocked, 0);
  const clients: NetClientCount[] = devices()
    .filter((d) => d.dns)
    .map((d) => ({ ip: d.ip!, name: d.name, device_id: d.id, n: d.dns!.queries }));
  // un contenedor que pregunta directo (no es un equipo de la LAN)
  clients.push({ ip: "198.51.100.3", n: 820 });
  clients.sort((a, c) => c.n - a.n);
  return { adguard: st.adguard, period: "7 días", queries: q, blocked: b, hours_from: "adguard", top_domains: topOf(domains, 1, q / 8).slice(0, 10), top_blocked: topOf(blockedDomains, 1, b / 3).slice(0, 10), top_clients: clients.slice(0, 10), hours, recent: recentQueries(100) };
}

// ---------- detalle ----------

function presence(s: Seed, i: number): NetPresenceHour[] {
  const out: NetPresenceHour[] = [];
  const end = Math.floor(now() / HOUR) * HOUR;
  const first = now() - (s.firstDays ?? 60) * DAY;
  for (let t = end - (7 * 24 - 1) * HOUR; t <= end; t += HOUR) {
    if (t < first) continue;
    let on = 0;
    for (let k = 0; k < 6; k++) if (onlineAt(s.pattern, t + k * 10 * MIN, i) || s.self) on++;
    if (on) out.push({ t, online: on / 6 });
  }
  return out;
}

function detail(id: string): NetDeviceDetail | null {
  const f = findDevice(id);
  if (!f) return null;
  const { seed, i, dev } = f;
  const snap = snapshot();
  const conns = snap.conns.filter((c) => c.src.device_id === id || c.dst.device_id === id || (dev.self && (c.src.kind !== "device" || c.dst.kind !== "device")));
  if (!dev.dns) return { device: dev, presence: presence(seed, i), dns_hours: [], queries: [], top_domains: [], top_blocked: [], dns_error: dev.net === "lan" ? "AdGuard no tiene consultas de este equipo: puede que use otro DNS." : undefined, conns: conns.slice(0, 50) };
  const r = dnsReport(id);
  return { device: dev, presence: presence(seed, i), dns_hours: r.hours, dns_from: r.from, queries: r.recent.slice(0, 40), top_domains: r.top_domains, top_blocked: r.top_blocked, conns: conns.slice(0, 50) };
}

// ---------- rutas ----------

const kindsOK = new Set(["router", "server", "raspberry", "pc", "laptop", "phone", "tv", "console", "iot", "camera", "printer", "other"]);

export async function netHandle(method: string, p: string, q: URLSearchParams, body: unknown): Promise<{ status: number; body: unknown } | null> {
  if (!p.startsWith("/api/net/")) return null;
  if (p === "/api/net/status") return { status: 200, body: status() };
  if (p === "/api/net/devices") return { status: 200, body: devices() };
  if (p === "/api/net/map") return { status: 200, body: netMap() };
  if (p === "/api/net/connections") return { status: 200, body: snapshot() };
  if (p === "/api/net/dns") return { status: 200, body: dnsReport(q.get("device") || undefined) };
  if (p === "/api/net/scan" && method === "POST") {
    scanRunning = true;
    setTimeout(() => {
      scanRunning = false;
      lastScan = now();
      onChange?.();
    }, 4_000);
    return { status: 200, body: status() };
  }
  const scan = p.match(/^\/api\/net\/device\/([^/]+)\/scan$/);
  if (scan && method === "POST") {
    const f = findDevice(decodeURIComponent(scan[1]));
    if (!f) return { status: 404, body: { error: "No existe ese equipo." } };
    if (!f.dev.online) return { status: 409, body: { error: "El equipo está desconectado: no se puede escanear." } };
    await new Promise((r) => setTimeout(r, 2_500));
    portScans[f.dev.id] = { ports: f.seed.ports ?? [], at: now() };
    onChange?.();
    return { status: 200, body: device(f.seed, f.i) };
  }
  const m = p.match(/^\/api\/net\/device\/([^/]+)$/);
  if (m) {
    const id = decodeURIComponent(m[1]);
    if (method === "PUT") {
      const f = findDevice(id);
      if (!f) return { status: 404, body: { error: "No existe ese equipo." } };
      const b = (body ?? {}) as { name?: string; kind?: string };
      const errors: Record<string, string> = {};
      const name = (b.name ?? "").trim();
      const kind = (b.kind ?? "").trim();
      if (name.length > 64) errors.name = "El nombre puede tener hasta 64 letras.";
      if (kind && !kindsOK.has(kind)) errors.kind = "Tipo desconocido.";
      if (Object.keys(errors).length) return { status: 400, body: { error: "Hay campos con errores", errors } };
      if (name || kind) overrides[id] = { name: name || undefined, kind: (kind || undefined) as NetKind | undefined };
      else delete overrides[id];
      onChange?.();
      return { status: 200, body: device(f.seed, f.i) };
    }
    const d = detail(id);
    return d ? { status: 200, body: d } : { status: 404, body: { error: "No existe ese equipo." } };
  }
  return { status: 404, body: { error: "no existe" } };
}

let onChange: (() => void) | null = null;

/** Como internal/netmap: net.devices cuando cambia algo y net.conns cada 3 s solo si alguien mira. */
export function netLoop(publish: (topic: string, data: unknown) => void, watching: (topic: string) => boolean) {
  let sig = "";
  const pushDevices = () => {
    const ds = devices();
    const s = ds.map((d) => `${d.id}${d.online}${d.name}${d.kind}${d.ports_at ?? ""}`).join();
    if (s !== sig) {
      sig = s;
      if (watching("net.devices")) publish("net.devices", ds);
    }
    if (watching("net.status")) publish("net.status", status());
  };
  onChange = () => {
    sig = "";
    pushDevices();
  };
  setInterval(pushDevices, 10_000);
  setInterval(() => {
    if (watching("net.conns")) publish("net.conns", snapshot());
    else prevSnap = 0;
  }, 3_000);
}
