// Datos inventados para el mock, con las mismas formas que devuelve el backend (ver
// lib/types.ts). Nombres, IPs (192.0.2.x, 198.51.100.x), montos y tokens son de mentira:
// el repo es público.
import type {
  Agent,
  App,
  AppPort,
  Bill,
  BillPrices,
  Forecast,
  HostDetail,
  HostMetrics,
  HostSummary,
  Info,
  Marginal,
  Plug,
  PriceChange,
  SettingsDoc,
  Storage,
  SubsidyCap,
  Tariff, FirmwareList } from "../types";
import { homeSettingsSection } from "./home";
import { netSettingsSection } from "./net";
import { alertsSections, seedAlertSettings } from "./alerts";
import { securitySettingsSection } from "./security";

export const info: Info = {
  version: "0.0.0",
  hostname: "server",
  tailnet: { suffix: "example.ts.net", host: "server.example.ts.net" },
  modules: ["power", "hosts", "billing", "apps", "logs", "home", "net", "security", "alerts"],
  ingest_dropped: 0,
};

const GB = 1024 ** 3;
const MB = 1024 ** 2;

const r1 = (v: number) => Math.round(v * 10) / 10;
const r2 = (v: number) => Math.round(v * 100) / 100;
const r4 = (v: number) => Math.round(v * 10000) / 10000;

// ---------- equipos ----------

export const RAM_TOTAL: Record<string, number> = { server: 32 * GB, hub: 8 * GB, escritorio: 64 * GB, notebook: 16 * GB, nas: 16 * GB, eink: 320 * 1024 };

/** Última versión de los agentes en el mock (la del server). */
export const AGENT_LATEST = "1.2.1";

function host(id: string, name: string, os: string, arch: string, kind: HostSummary["kind"], online: boolean, cpu: number, ram: number, temp: number | null): HostSummary {
  const h: HostSummary = {
    id,
    name,
    hostname: id === "server" ? "server" : `${id}-pc`,
    os,
    arch,
    version: AGENT_LATEST,
    kind,
    last_seen: 0,
    interval: 10,
    metrics: undefined as unknown as HostMetrics,
    online,
    cpu,
    ram,
    temp,
    power_w: null,
  };
  h.metrics = metrics(h);
  return h;
}

/** Versión del agente: hub al día, escritorio atrasado (se actualiza desde la UI), nas
 * actualizándose, notebook sin el camino de auto-update (necesita un update manual). */
function agentState(h: HostSummary, version: string, selfUpdate: boolean | null, update: HostSummary["update"] = null): HostSummary {
  return { ...h, version, self_update: selfUpdate, latest: AGENT_LATEST, required: AGENT_LATEST, update };
}

export const hosts: HostSummary[] = [
  host("server", "Server", "linux", "amd64", "server", true, 14, 52, 47),
  agentState(host("hub", "Hub", "linux", "arm64", "agent", true, 6, 38, 51), AGENT_LATEST, true),
  agentState(host("escritorio", "Desktop", "windows", "amd64", "agent", true, 22, 61, 44), "1.1.4", true),
  agentState(host("nas", "NAS", "linux", "amd64", "agent", true, 3, 44, 39), "1.2.0", true, { version: AGENT_LATEST, state: "updating", requested: Math.round(Date.now() / 1000) - 40 }),
  agentState(host("notebook", "Notebook", "windows", "amd64", "agent", false, 0, 0, null), "1.1.0", false),
  {
    ...host("eink", "E-ink", "esp32", "esp32-c3", "device", true, 0, 46, 41),
    version: "v1.1.0",
    interval: 30,
    device: { library: "sentinel-esp/0.1.0", firmware: "ab12cd34ab12cd34", reset: "software", app_size: 1079152, app_max: 1310720, heap_min: 141 * 1024, heap_block: 110 * 1024, rssi: -58, info: [{ name: "Imágenes", value: "4 de 41" }] },
  },
];

export const firmware: FirmwareList = {
  items: [
    { id: "ab12cd34ab12cd34", version: "v1.1.0", source: "build", size: 1079552, created: Math.round(Date.now() / 1000 - 3600 * 5) },
    { id: "77aa00ff77aa00ff", version: "v1.0.0-3-g81dc046", source: "upload", size: 1071040, created: Math.round(Date.now() / 1000 - 86400 * 3) },
  ],
  repo: { url: "https://github.com/ejemplo/eink", branch: "", dir: "", env: "" },
  build: null,
  install: null,
};

// ---------- enchufes ----------

export const plugs: Plug[] = [
  { id: "rack", name: "Rack", device_id: "bf0000000000000000aa01", ip: "192.0.2.41", version: "3.4", host_id: "server", has_key: true, state: "ok", w: 46 },
  { id: "escritorio", name: "Desktop", device_id: "bf0000000000000000aa02", ip: "192.0.2.42", version: "3.4", host_id: "escritorio", has_key: true, state: "ok", w: 260 },
  { id: "heladera", name: "Heladera", device_id: "bf0000000000000000aa03", ip: "192.0.2.43", version: "3.5", has_key: true, state: "ok", w: 0 },
  { id: "lavarropas", name: "Lavarropas", device_id: "bf0000000000000000aa04", ip: "192.0.2.44", version: "3.5", has_key: true, state: "off", w: 0 },
  { id: "tele", name: "Tele", device_id: "bf0000000000000000aa05", ip: "192.0.2.45", version: "3.5", has_key: false, state: "no_response", w: 0 },
];

export const agents: Agent[] = [
  { id: "hub", name: "Hub", kind: "agent", created: Math.round(Date.now() / 1000 - 86400 * 40), last_seen: 0 },
  { id: "escritorio", name: "Desktop", kind: "agent", created: Math.round(Date.now() / 1000 - 86400 * 20), last_seen: 0 },
  { id: "notebook", name: "Notebook", kind: "agent", created: Math.round(Date.now() / 1000 - 86400 * 9), last_seen: Math.round(Date.now() / 1000 - 3600 * 27) },
  { id: "nas", name: "NAS", kind: "agent", created: Math.round(Date.now() / 1000 - 86400 * 60), last_seen: 0 },
  { id: "eink", name: "E-ink", kind: "device", created: Math.round(Date.now() / 1000 - 86400 * 3), last_seen: 0 },
];

// ---------- apps ----------

function icon(bg: string, glyph: string): string {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><rect width="40" height="40" rx="9" fill="${bg}"/><text x="20" y="26.5" font-family="Segoe UI,Arial" font-size="17" font-weight="700" text-anchor="middle" fill="#fff">${glyph}</text></svg>`;
  return "data:image/svg+xml;utf8," + encodeURIComponent(svg);
}

const ts = (s: string) => `https://${s}.example.ts.net`;
const port = (p: number, web = true, scope: AppPort["scope"] = "all", proto: AppPort["proto"] = "tcp"): AppPort => ({ port: p, proto, scope, web, ...(web && scope !== "local" ? { url: `http://server:${p}` } : {}) });

interface AppSeed {
  id: string;
  name: string;
  desc: string;
  icon: string | null;
  url: string;
  kind: App["kind"];
  web?: boolean;
  state?: App["state"];
  ports: AppPort[];
  container?: string;
  image?: string;
  project?: string;
  unit?: string;
  hidden?: boolean;
  days?: number;
  cpu?: number;
  ramMB?: number;
}

function app(a: AppSeed): App {
  const now = Math.round(Date.now() / 1000);
  const state = a.state ?? "running";
  const since = state === "stopped" ? now - 86400 * 2 : now - Math.round(86400 * (a.days ?? 6));
  return {
    id: a.id,
    name: a.name,
    desc: a.desc,
    icon: a.icon,
    url: a.url,
    kind: a.kind,
    web: a.web ?? true,
    state,
    since,
    uptime: state === "stopped" ? 0 : now - since,
    cpu: state === "stopped" ? null : (a.cpu ?? 0.4),
    ram: state === "stopped" ? null : Math.round((a.ramMB ?? 120) * MB),
    ports: a.ports,
    container: a.container,
    image: a.image,
    project: a.project,
    unit: a.unit,
    hidden: !!a.hidden,
    auto: { name: a.name, desc: a.desc, url: a.url },
    ...(a.hidden ? { override: { hidden: true } } : {}),
  };
}

export const apps: App[] = [
  app({ id: "homeassistant", name: "Home Assistant", desc: "Domótica de la casa", icon: icon("#18bcf2", "HA"), url: ts("ha"), kind: "docker", ports: [port(8123)], container: "homeassistant", image: "ghcr.io/home-assistant/home-assistant:stable", cpu: 2.1, ramMB: 620 }),
  app({ id: "adguard", name: "AdGuard Home", desc: "DNS y bloqueo de publicidad", icon: icon("#2b8a3e", "AG"), url: ts("dns"), kind: "docker", ports: [port(53, false, "all", "udp"), port(3000)], container: "adguard", image: "adguard/adguardhome", ramMB: 90 }),
  app({ id: "jellyfin", name: "Jellyfin", desc: "Películas y series", icon: icon("#7b3fe4", "J"), url: ts("tv"), kind: "docker", ports: [port(8096)], container: "jellyfin", image: "jellyfin/jellyfin", cpu: 1.2, ramMB: 480 }),
  app({ id: "immich", name: "Immich", desc: "Fotos de la familia", icon: icon("#4250af", "I"), url: ts("fotos"), kind: "docker", state: "unhealthy", ports: [port(2283)], container: "immich_server", image: "ghcr.io/immich-app/immich-server", project: "immich", cpu: 3.4, ramMB: 900 }),
  app({ id: "vaultwarden", name: "Vaultwarden", desc: "Contraseñas", icon: icon("#175ddc", "V"), url: ts("vault"), kind: "docker", ports: [port(8081)], container: "vaultwarden", image: "vaultwarden/server", ramMB: 40 }),
  app({ id: "syncthing", name: "Syncthing", desc: "Sincroniza carpetas entre la PC, la notebook y el server", icon: null, url: "http://server:8384", kind: "service", ports: [port(8384), port(22000, false)], unit: "syncthing@usuario.service", ramMB: 70 }),
  app({ id: "qbittorrent", name: "qBittorrent", desc: "Descargas", icon: icon("#2f67ba", "qB"), url: ts("descargas"), kind: "docker", state: "stopped", ports: [port(8080)], container: "qbittorrent", image: "linuxserver/qbittorrent" }),
  app({ id: "paperless", name: "Paperless-ngx", desc: "Documentos escaneados", icon: icon("#17541f", "P"), url: ts("papeles"), kind: "docker", ports: [port(8000)], container: "paperless", image: "ghcr.io/paperless-ngx/paperless-ngx", project: "paperless", ramMB: 310 }),
  app({ id: "n8n", name: "n8n", desc: "Automatizaciones", icon: icon("#ea4b71", "n8n"), url: ts("n8n"), kind: "docker", state: "restarting", ports: [port(5678)], container: "n8n", image: "n8nio/n8n", days: 0.01 }),
  app({ id: "mosquitto", name: "Mosquitto", desc: "Broker MQTT", icon: null, url: "", kind: "docker", web: false, ports: [port(1883, false)], container: "mosquitto", image: "eclipse-mosquitto", ramMB: 8 }),
  app({ id: "zigbee2mqtt", name: "Zigbee2MQTT", desc: "Sensores Zigbee", icon: icon("#ffc135", "Z"), url: ts("zigbee"), kind: "docker", ports: [port(8099)], container: "zigbee2mqtt", image: "koenkk/zigbee2mqtt", ramMB: 110 }),
  app({ id: "ollama", name: "Ollama", desc: "Modelos de lenguaje locales para probar", icon: null, url: "", kind: "service", ports: [port(11434, true, "local")], unit: "ollama.service", ramMB: 1400 }),
  app({ id: "samba", name: "Samba", desc: "Carpetas compartidas", icon: null, url: "", kind: "service", web: false, ports: [port(445, false)], unit: "smbd.service", ramMB: 30 }),
  app({ id: "kuma", name: "Uptime Kuma", desc: "Chequeos externos", icon: icon("#5cdd8b", "K"), url: ts("kuma"), kind: "docker", ports: [port(3001)], container: "uptime-kuma", image: "louislam/uptime-kuma", hidden: true }),
];

// ---------- facturas ----------

const pad = (n: number) => String(n).padStart(2, "0");
export const isoLocal = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
export const parseISO = (s: string) => {
  const [y, m, d] = s.split("-").map(Number);
  return new Date(y, m - 1, d);
};
export const addDays = (s: string, n: number) => {
  const d = parseISO(s);
  d.setDate(d.getDate() + n);
  return isoLocal(d);
};
export const daysBetween = (a: string, b: string) => Math.round((Date.UTC(...ymd(b)) - Date.UTC(...ymd(a))) / 86_400_000);
function ymd(s: string): [number, number, number] {
  const [y, m, d] = s.split("-").map(Number);
  return [y, m - 1, d];
}

const CAP_DAY = 250 / 30; // tope de kWh con subsidio por día (inventado)
const DIVISOR = 30.5;

/** Una factura coherente: los tramos, subtotales, impuestos y el total cierran. */
function makeBill(id: number, from: string, to: string, kwh: number, f: number): Bill {
  const days = daysBetween(from, to);
  const p1 = r2(52.1 * f);
  const p2 = r2(118.6 * f);
  const priceMonth = r2(3480 * f);
  const subK = Math.min(kwh, Math.round(CAP_DAY * days));
  const unsK = r2(kwh - subK);
  const fixed = r2((days * priceMonth) / DIVISOR);
  const vs = r2(subK * p1);
  const vu = r2(unsK * p2);
  const bonus = r2(-(fixed + vs + vu) * 0.04);
  const electric = r2(fixed + vs + vu + bonus);
  const iva = r2(electric * 0.21);
  const prov = r2(electric * 0.06);
  const taxesTotal = r2(iva + prov);
  const subtotal = r2(electric + taxesTotal);
  const lighting = r2(1850 * f);
  const total = r2(subtotal + lighting);
  return {
    id,
    provider: "edenor",
    category: "T1-R2",
    cycle: "mensual",
    issue_date: addDays(to, 3),
    from,
    to,
    days,
    kwh,
    meter_prev: 10000 + id * 400,
    meter_curr: 10000 + id * 400 + kwh,
    fixed: { amount: fixed, divisor: DIVISOR, tramos: [{ days, price_month: priceMonth }] },
    variable: [
      { subsidized: true, kwh: subK, price_kwh: p1, days },
      ...(unsK > 0 ? [{ subsidized: false, kwh: unsK, price_kwh: p2, days }] : []),
    ],
    variable_subsidized: vs,
    variable_unsubsidized: vu,
    bonuses: [{ code: "512", name: "Bonificación tarifa social provincial", amount: bonus }],
    other_concepts: 0,
    electric_total: electric,
    taxes: [
      { name: "IVA", pct: 21, amount: iva },
      { name: "Impuesto provincial", pct: 6, amount: prov },
    ],
    taxes_total: taxesTotal,
    adjustments: [],
    adjustments_total: 0,
    previous_balance: 0,
    subtotal,
    public_lighting: lighting,
    subsidy_informed: r2(subK * (p2 - p1)),
    total,
    due_dates: [
      { date: addDays(to, 12), amount: total },
      { date: addDays(to, 20), amount: r2(total * 1.03) },
    ],
    created_at: parseISO(addDays(to, 4)).getTime(),
    updated_at: parseISO(addDays(to, 4)).getTime(),
  };
}

/** Primer día del mes (offset meses desde el actual), AAAA-MM-DD. */
const monthFirst = (offset: number) => {
  const d = new Date();
  return isoLocal(new Date(d.getFullYear(), d.getMonth() + offset, 1));
};

let billSeq = 4;
export const nextBillId = () => ++billSeq;

export const bills: Bill[] = [
  makeBill(4, monthFirst(-1), addDays(monthFirst(0), -1), 368, 1),
  makeBill(3, monthFirst(-2), addDays(monthFirst(-1), -1), 241, 0.96),
  makeBill(2, monthFirst(-3), addDays(monthFirst(-2), -1), 402, 0.93),
  makeBill(1, monthFirst(-4), addDays(monthFirst(-3), -1), 297, 0.9),
];

/** Lo que devolvería /api/billing/parse con un PDF de la factura en curso. */
export function parsedBill(): Bill {
  const b = makeBill(0, monthFirst(0), addDays(monthFirst(1), -1), 344, 1.04);
  delete b.id;
  delete b.created_at;
  delete b.updated_at;
  b.due_dates = b.due_dates.slice(0, 1);
  b.taxes_total = r2(b.taxes_total + 1.5); // no cierra: para ver la advertencia
  return b;
}

// Coherencia, igual que Bill.Validate en Go (resumida).
const near = (a: number, b: number) => Math.abs(a - b) <= Math.max(0.05, 0.0005 * Math.max(Math.abs(a), Math.abs(b)));
export function validateBill(b: Bill): string[] {
  const w: string[] = [];
  const sum = (l: { amount: number }[]) => l.reduce((a, x) => a + x.amount, 0);
  if (b.from && b.to && b.days > 0 && daysBetween(b.from, b.to) !== b.days) w.push(`el período ${b.from} a ${b.to} tiene ${daysBetween(b.from, b.to)} días y la factura dice ${b.days}`);
  const vs = b.variable.filter((t) => t.subsidized).reduce((a, t) => a + t.kwh * t.price_kwh, 0);
  const vu = b.variable.filter((t) => !t.subsidized).reduce((a, t) => a + t.kwh * t.price_kwh, 0);
  if (!near(vs, b.variable_subsidized)) w.push(`los tramos con subsidio suman ${vs.toFixed(2)} y el cargo variable con subsidio es ${b.variable_subsidized.toFixed(2)}`);
  if (!near(vu, b.variable_unsubsidized)) w.push(`los tramos sin subsidio suman ${vu.toFixed(2)} y el cargo variable sin subsidio es ${b.variable_unsubsidized.toFixed(2)}`);
  const elec = b.fixed.amount + b.variable_subsidized + b.variable_unsubsidized + sum(b.bonuses) + b.other_concepts;
  if (!near(elec, b.electric_total)) w.push(`cargo fijo, variable y bonificaciones suman ${elec.toFixed(2)} y los conceptos eléctricos son ${b.electric_total.toFixed(2)}`);
  if (!near(sum(b.taxes), b.taxes_total)) w.push(`los impuestos suman ${sum(b.taxes).toFixed(2)} y el total de impuestos es ${b.taxes_total.toFixed(2)}`);
  const sub = b.subtotal || b.electric_total + b.taxes_total + b.adjustments_total + b.previous_balance;
  if (!near(sub + b.public_lighting, b.total)) w.push(`subtotal más alumbrado da ${(sub + b.public_lighting).toFixed(2)} y el total es ${b.total.toFixed(2)}`);
  if (b.due_dates.length && !near(b.due_dates[0].amount, b.total)) w.push(`el primer vencimiento es de ${b.due_dates[0].amount.toFixed(2)} y el total es ${b.total.toFixed(2)}`);
  return w;
}

function pricesOf(b: Bill): BillPrices {
  const sub = b.variable.filter((t) => t.subsidized);
  const uns = b.variable.filter((t) => !t.subsidized);
  const subK = sub.reduce((a, t) => a + t.kwh, 0);
  const unsK = uns.reduce((a, t) => a + t.kwh, 0);
  const lastP = (l: typeof sub) => l[l.length - 1]?.price_kwh ?? 0;
  const avgP = (l: typeof sub, k: number) => (k ? r4(l.reduce((a, t) => a + t.kwh * t.price_kwh, 0) / k) : 0);
  const fixedMonth = b.fixed.tramos[b.fixed.tramos.length - 1]?.price_month ?? 0;
  const charges = b.fixed.amount + b.variable_subsidized + b.variable_unsubsidized;
  return {
    bill_id: b.id ?? 0,
    from: b.from,
    to: b.to,
    days: b.days,
    kwh_subsidized: { last: lastP(sub), avg: avgP(sub, subK) },
    kwh_unsubsidized: { last: lastP(uns), avg: avgP(uns, unsK) },
    subsidized_kwh: subK,
    subsidized_kwh_day: r4(subK / b.days),
    unsubsidized_kwh: unsK,
    cap_reached: unsK > 0,
    kwh_day: r4(b.kwh / b.days),
    fixed_month: fixedMonth,
    fixed_divisor: b.fixed.divisor,
    fixed_day: r4(fixedMonth / b.fixed.divisor),
    tax_pct: b.taxes.reduce((a, t) => a + t.pct, 0),
    public_lighting: b.public_lighting,
    bonus_ratio: charges ? r4(b.bonuses.reduce((a, x) => a + x.amount, 0) / charges) : 0,
  };
}

function capOf(list: Bill[], capMonth: number): SubsidyCap {
  if (capMonth > 0) return { known: true, kwh_day: r4(capMonth / 30), source: "setting" };
  let lower = 0;
  for (const b of list) {
    const p = pricesOf(b);
    if (p.cap_reached) return { known: true, kwh_day: p.subsidized_kwh_day, source: "bill", bill_id: b.id };
    lower = Math.max(lower, p.subsidized_kwh_day);
  }
  return { known: false, kwh_day: r4(lower), source: "unknown" };
}

function marginalOf(p: BillPrices, c: SubsidyCap, days: number, projected: number): Marginal {
  const m: Marginal = { kind: "subsidized", price: p.kwh_subsidized.last, final: 0, projected_kwh: r2(projected), cap_kwh: null, reason: "" };
  if (!c.known) {
    m.reason = "ninguna factura pasó el tope de subsidio: se toma el precio con subsidio";
  } else {
    m.cap_kwh = r2(c.kwh_day * days);
    if (projected > m.cap_kwh) {
      m.kind = "unsubsidized";
      m.price = p.kwh_unsubsidized.last || p.kwh_subsidized.last;
      m.reason = "el consumo estimado del período pasa el tope de subsidio";
    } else m.reason = "el consumo estimado del período entra en el tope de subsidio";
  }
  m.final = r4(m.price * (1 + p.tax_pct / 100));
  return m;
}

const capMonth = () => Number(settings.values["billing.subsidy_cap_kwh_month"] ?? 0);

/** kWh por día que miden los enchufes en el período en curso: lo pasa index.ts. */
export function forecast(measuredNowPerDay: number): Forecast {
  const last = bills[0];
  const days = last.days;
  let from = addDays(last.to, 1);
  let end = addDays(from, days);
  const today = isoLocal(new Date());
  const notes: string[] = [];
  while (today >= end) {
    notes.push(`falta cargar la factura del período ${from} a ${end}`);
    from = addDays(end, 1);
    end = addDays(from, days);
  }
  const elapsed = Math.max(0, Math.min(days, (Date.now() - parseISO(from).getTime()) / 86_400_000));
  const base = last.kwh / last.days;
  const prevMeasured = r4(measuredNowPerDay * 0.92);
  const est = elapsed < 0.25 ? base : Math.max(base + measuredNowPerDay - prevMeasured, measuredNowPerDay);
  if (elapsed < 0.25) notes.push("el período recién empieza: todavía no se ajusta con los enchufes");
  const toDate = est * elapsed;
  const projected = est * days;
  const p = pricesOf(last);
  const c = capOf(bills, capMonth());
  const capKwh = c.known ? r2(c.kwh_day * days) : null;
  const subK = capKwh != null ? Math.min(projected, capKwh) : projected;
  const unsK = capKwh != null ? Math.max(projected - capKwh, 0) : 0;
  const fixedL = r2((p.fixed_month * days) / p.fixed_divisor);
  const unsPrice = p.kwh_unsubsidized.last || p.kwh_unsubsidized.avg;
  const vs = { kwh: r2(subK), price: p.kwh_subsidized.last, amount: r2(subK * p.kwh_subsidized.last) };
  const vu = { kwh: r2(unsK), price: unsPrice, amount: r2(unsK * unsPrice) };
  const charges = fixedL + vs.amount + vu.amount;
  const bonuses = r2(charges * p.bonus_ratio);
  const electric = r2(charges + bonuses);
  const taxes = last.taxes.map((t) => ({ name: t.name, pct: t.pct, amount: r2((electric * t.pct) / 100) }));
  const taxesTotal = r2(taxes.reduce((a, t) => a + t.amount, 0));
  const lighting = Boolean(settings.values["billing.forecast_lighting"] ?? true) ? last.public_lighting : 0;
  notes.push("no incluye ajustes, correcciones ni saldo anterior: son de cada factura");
  if (capKwh == null) notes.push("no se sabe el tope de subsidio (ninguna factura lo pasó): se proyecta todo con subsidio");
  const k = 1 + p.tax_pct / 100;
  const marginal = marginalOf(p, c, days, projected);
  const willPass = capKwh != null && projected > capKwh;
  return {
    currency: String(settings.values["billing.currency"] ?? "ARS"),
    based_on_bill: last.id ?? 0,
    from,
    to: end,
    days,
    today,
    elapsed_days: r2(elapsed),
    kwh_day: { base: r4(base), base_source: "last", measured_now: r4(measuredNowPerDay), measured_prev: prevMeasured, estimate: r4(est) },
    kwh_to_date: r2(toDate),
    kwh_projected: r2(projected),
    subsidy: {
      cap: c,
      cap_kwh: capKwh,
      kwh_left: capKwh != null ? r2(Math.max(capKwh - toDate, 0)) : null,
      passed: capKwh != null && toDate > capKwh,
      will_pass: willPass,
      ...(willPass && est > 0 ? { cap_date: isoLocal(new Date(parseISO(from).getTime() + (capKwh! / est) * 86_400_000)) } : {}),
    },
    lines: {
      fixed: fixedL,
      variable_subsidized: vs,
      variable_unsubsidized: vu,
      bonuses,
      electric_total: electric,
      taxes,
      taxes_total: taxesTotal,
      public_lighting: lighting,
      total: r2(electric + taxesTotal + lighting),
    },
    extra_kwh: { below_cap: r4(p.kwh_subsidized.last * k), above_cap: r4(unsPrice * k), now: marginal.final },
    marginal,
    notes,
  };
}

export function tariff(measuredNowPerDay: number): Tariff {
  const history = bills.map(pricesOf);
  const cur = history[0];
  const changes: PriceChange[] = [];
  if (history.length > 1) {
    const prev = history[1];
    const add = (field: string, label: string, a: number, b: number) => {
      if (!a || !b || Math.abs(b - a) / a < 0.001) return;
      changes.push({ field, label, prev: a, curr: b, pct: r2(((b - a) / a) * 100) });
    };
    add("kwh_subsidized", "kWh con subsidio", prev.kwh_subsidized.last, cur.kwh_subsidized.last);
    add("kwh_unsubsidized", "kWh sin subsidio", prev.kwh_unsubsidized.last, cur.kwh_unsubsidized.last);
    add("fixed_month", "Cargo fijo mensual", prev.fixed_month, cur.fixed_month);
    add("public_lighting", "Alumbrado público", prev.public_lighting, cur.public_lighting);
  }
  return {
    ...cur,
    currency: String(settings.values["billing.currency"] ?? "ARS"),
    taxes: bills[0].taxes.map((t) => ({ name: t.name, pct: t.pct })),
    subsidy_cap: capOf(bills, capMonth()),
    marginal: forecast(measuredNowPerDay).marginal,
    changes,
    history,
  };
}

/** Precio final del kWh para el costo de Energía (el marginal de la tarifa). */
export function priceKWh(): number | null {
  if (!bills.length) return null;
  const p = pricesOf(bills[0]);
  const c = capOf(bills, capMonth());
  return marginalOf(p, c, bills[0].days, bills[0].kwh).final;
}

// ---------- settings (copiados de los Settings() de cada módulo) ----------

const DEFAULT_EXCLUDE = [
  "sshd", "sshd-session", "sshd-auth", "tailscaled", "docker-proxy", "dockerd", "containerd",
  "containerd-shim", "systemd", "systemd-resolved", "systemd-resolve", "systemd-networkd",
  "chronyd", "rpcbind", "rpc.statd", "avahi-daemon", "exim4", "master", "cups-browsed",
  "dhclient", "networkmanager", "sentinel",
];

export const settings: SettingsDoc = {
  sections: [
    {
      id: "core",
      title: "General",
      help: "Acceso a Sentinel, tamaño de la base, nivel del log e idioma.",
      fields: [
        {
          key: "core.allowed_hosts",
          label: "Nombres permitidos",
          type: "list",
          help: "Nombres o IPs por los que se puede entrar a Sentinel, además de localhost, las IPs donde escucha y los nombres de Tailscale de este equipo (esos se leen solos de `tailscale status`). Un pedido con otro nombre en el header Host recibe 403: así una página ajena no puede leer la API con DNS rebinding. Agregá acá, por ejemplo, host.docker.internal para Home Assistant. El cambio vale al instante.",
          default: [],
        },
        {
          key: "core.db_max_bytes",
          label: "Tamaño máximo de la base",
          type: "bytes",
          help: "Tope de la base de datos. Cada 10 minutos se revisa: si se pasa, se borra lo más viejo de los módulos que más se pasaron de su parte y se devuelve el espacio al disco. Si lo bajás, en la próxima revisión se borran datos viejos hasta entrar.",
          default: GB,
          min: 64 * MB,
          unit: "B",
        },
        {
          key: "core.log_level",
          label: "Log level",
          type: "select",
          help: 'Desde qué nivel se anotan los mensajes de Sentinel (en journald y en la sección Logs). En "debug" se anota mucho más; sirve para buscar un problema. Vale al instante.',
          default: "info",
          options: [
            { value: "debug", label: "Debug" },
            { value: "info", label: "Info" },
            { value: "warn", label: "Warn" },
            { value: "error", label: "Error" },
          ],
        },
        {
          key: "core.language",
          label: "Idioma",
          type: "select",
          help: "Idioma de la interfaz y de las notificaciones de alertas. Al guardarlo, la página se recarga en el idioma nuevo (y las demás pestañas abiertas, la próxima vez que se conecten). Lo que ya quedó guardado (alertas y hallazgos viejos) se traduce al mostrarlo.",
          default: "es",
          options: [
            { value: "es", label: "Español" },
            { value: "en", label: "English" },
          ],
        },
      ],
    },
    {
      id: "power",
      title: "Energía",
      help: "Enchufes Tuya con medidor, leídos por la red local. Los enchufes se agregan en Energía → Enchufes.",
      fields: [
        {
          key: "power.interval",
          label: "Intervalo de lectura",
          type: "duration",
          unit: "s",
          help: "Cada cuánto se le pide la potencia a cada enchufe. Más corto mide mejor los picos pero hace más tráfico en la red; la energía se integra igual con cualquier intervalo. El cambio vale al instante.",
          default: 5,
          min: 1,
          max: 60,
        },
        {
          key: "power.minute_days",
          label: "Días de detalle por minuto",
          type: "number",
          unit: "días",
          help: "Cuántos días se guarda la potencia minuto a minuto; después quedan los totales por hora, que se guardan siempre. Bajarlo borra minutos viejos en la próxima limpieza (una vez por hora).",
          default: 30,
          min: 1,
          max: 365,
        },
        {
          key: "power.off_below_w",
          label: "Apagado por debajo de",
          type: "number",
          unit: "W",
          help: "Si el enchufe mide menos que esto, el equipo se cuenta como apagado y no se registra consumo (un cargador o una fuente en reposo consumen algo aunque el equipo esté apagado). Vale desde la próxima lectura.",
          default: 1,
          min: 0,
          max: 100,
        },
        {
          key: "power.scan",
          label: "Buscar enchufes que cambiaron de IP",
          type: "bool",
          help: "Si un enchufe no responde en su IP, se lo busca en la misma red (de .1 a .254, como mucho cada 2 minutos) y, si aparece, se guarda la IP nueva. La clave local hace de prueba: solo el enchufe correcto responde. Reservar la IP en el router evita la búsqueda.",
          default: true,
        },
      ],
    },
    {
      id: "hosts",
      title: "Hosts",
      help: "El server se mide a sí mismo; los demás hosts mandan sus datos con `sentinel agent`.",
      fields: [
        {
          key: "hosts.interval",
          label: "Intervalo de los agentes",
          type: "duration",
          unit: "s",
          help: "Cada cuánto manda sus datos cada host (el server también). Se lo dice el server al agente en cada respuesta, así que el cambio vale desde el próximo envío. Más corto es más al día pero más trabajo para los hosts; un host pasa a offline después de 3 intervalos sin noticias.",
          default: 10,
          min: 2,
          max: 300,
        },
        {
          key: "hosts.temp_warn",
          label: "Temp alta",
          type: "number",
          unit: "°C",
          help: 'Desde cuántos grados una temperatura se marca como alta en el detalle de un host: la línea de referencia del gráfico de temperatura y la marca "Alta" en Sensores. Vale para CPU, GPU y los demás sensores de temperatura que informa cada host. Solo cambia cómo se muestra (no avisa ni guarda nada); se ve al abrir de nuevo el host.',
          default: 80,
          min: 40,
          max: 120,
        },
        {
          key: "hosts.minute_days",
          label: "Días de detalle por minuto",
          type: "number",
          unit: "días",
          help: "Cuántos días se guardan las métricas por minuto de cada host; después quedan solo los promedios por hora, que se guardan siempre. Bajarlo borra minutos viejos en la próxima limpieza (una vez por hora).",
          default: 7,
          min: 1,
          max: 90,
        },
        {
          key: "hosts.logs",
          label: "Pedir logs a los agentes",
          type: "bool",
          help: "Si está activo, cada host (el server también) lee sus logs de journald y de los containers de Docker y los manda junto con las métricas para la sección Logs. Apagado, los agentes dejan de leerlos desde el próximo envío y no se guarda nada nuevo. Qué se guarda y por cuánto tiempo se elige en Settings → Logs. En Windows todavía no se leen.",
          default: true,
        },
        {
          key: "hosts.agent_latest_github",
          label: "Última versión desde GitHub",
          type: "bool",
          help: "Qué versión instala el botón Update de un agente atrasado. Un agente está atrasado si es más viejo que la última versión que cambió algo del agente (la que pide este server); las versiones que solo tocan la web no cuentan. Apagado, el Update instala la versión de este server (se publican juntos). Prendido, se consulta además el último release de GitHub, como mucho cada 6 h, y vale el más nuevo de los dos; si no hay red o GitHub no responde, queda la del server. El cambio vale desde la próxima consulta (en menos de un minuto).",
          default: false,
        },
      ],
    },
    {
      id: "billing",
      title: "Factura de luz",
      help: "Cómo se leen las facturas y cómo se calcula la próxima. Los precios salen siempre de la última factura cargada.",
      fields: [
        {
          key: "billing.provider",
          label: "Distribuidora",
          type: "select",
          default: "edenor",
          options: [{ value: "edenor", label: "Edenor" }],
          help: "Qué distribuidora te factura. Define cómo se lee el PDF al subir una factura. Si cambiás, las facturas ya cargadas no se tocan; solo cambia cómo se leen las próximas.",
        },
        {
          key: "billing.currency",
          label: "Moneda",
          type: "text",
          default: "ARS",
          help: "Moneda de los montos de la factura. Es solo la etiqueta que se muestra junto a los precios y la proyección; cambiarla no convierte nada.",
        },
        {
          key: "billing.forecast_lighting",
          label: "Sumar alumbrado a la proyección",
          type: "bool",
          default: true,
          help: "Si está prendido, la próxima factura estimada incluye la tasa municipal de alumbrado público con el mismo monto de la última factura. Apagalo si tu municipio no la cobra o si la pagás aparte.",
        },
        {
          key: "billing.base_mode",
          label: "Consumo base",
          type: "select",
          default: "last",
          options: [
            { value: "last", label: "Última factura" },
            { value: "avg", label: "Promedio de varias facturas" },
          ],
          help: "De dónde sale el consumo diario de la casa para la proyección: los kWh por día de la última factura, o el promedio de las últimas facturas (ver el campo de abajo). El promedio suaviza meses raros pero tarda en reflejar un cambio de hábito.",
        },
        {
          key: "billing.base_bills",
          label: "Facturas a promediar",
          type: "number",
          default: 3,
          min: 1,
          max: 12,
          help: 'Cuántas facturas, de la más nueva para atrás, se promedian cuando el consumo base es "Promedio". Con "Última factura" no se usa.',
        },
        {
          key: "billing.bonus_mode",
          label: "Bonificaciones en la proyección",
          type: "select",
          default: "ratio",
          options: [
            { value: "ratio", label: "Proporcional al consumo" },
            { value: "amount", label: "Mismo monto por día" },
            { value: "none", label: "No sumarlas" },
          ],
          help: "Cómo se estiman las bonificaciones de los conceptos eléctricos (por ejemplo tarifa social provincial). Proporcional: el mismo % sobre cargo fijo más variable que en la última factura. Mismo monto: lo de la última factura, prorrateado por días. No sumarlas: la proyección sale sin descuento.",
        },
        {
          key: "billing.subsidy_cap_kwh_month",
          label: "Tope de subsidio",
          type: "number",
          default: 0,
          unit: "kWh/mes",
          min: 0,
          help: "Cuántos kWh por mes (de 30 días) se cobran con subsidio. En 0 se deduce de la última factura que lo pasó (los kWh con subsidio de esa factura). Cargalo a mano si ninguna factura lo pasó todavía o si cambió la norma; decide desde cuándo el kWh se cobra sin subsidio.",
        },
        {
          key: "billing.use_measured",
          label: "Ajustar con los enchufes",
          type: "bool",
          default: true,
          help: "Si está prendido, la proyección suma al consumo base la diferencia por día entre lo que miden los enchufes en el período en curso y lo que midieron durante el último período facturado. Apagalo si los enchufes estuvieron desconectados o se movieron de equipo y el ajuste no tiene sentido.",
        },
      ],
    },
    {
      id: "apps",
      title: "Apps",
      help: "Lista de las apps que corren en el server: contenedores de Docker, programas que escuchan en un puerto y lo que publica tailscale serve, con su link para abrirlas.",
      fields: [
        {
          key: "apps.refresh",
          label: "Cada cuánto revisar",
          type: "number",
          unit: "s",
          default: 30,
          min: 5,
          max: 3600,
          help: "Cada cuántos segundos Sentinel vuelve a mirar los contenedores de Docker, los programas que escuchan en algún puerto y la config de tailscale serve. Más bajo: la lista se entera antes de que una app se cae o aparece, a cambio de un poco más de trabajo del server. El cambio vale desde la próxima vuelta.",
        },
        {
          key: "apps.probe_every",
          label: "Cada cuánto probar si es web",
          type: "number",
          unit: "s",
          default: 300,
          min: 30,
          max: 86400,
          help: 'Para saber si un puerto es una página web, Sentinel le pide "/" (espera hasta 1,5 s) y de ahí saca el título y el ícono. Ese resultado se guarda este tiempo antes de volver a probar. Un puerto nuevo o una app que se reinicia con otro puerto se prueba enseguida.',
        },
        {
          key: "apps.show_services",
          label: "Mostrar servicios sin web",
          type: "bool",
          default: true,
          help: 'Si está activado, la lista incluye los programas que escuchan en un puerto pero no responden como página web (MQTT, DNS, iperf, Wyoming...), sin link. Si se desactiva, no aparecen en la lista principal; se siguen viendo en "todas las apps".',
        },
        {
          key: "apps.show_stopped",
          label: "Mostrar apps paradas",
          type: "bool",
          default: true,
          help: 'Si está activado, los contenedores parados (por ejemplo los que se apagaron a mano o se cayeron) aparecen en la lista como "parada". Si se desactiva, solo se listan las que corren.',
        },
        {
          key: "apps.link_mode",
          label: "Host para los links",
          type: "select",
          default: "auto",
          options: [
            { value: "auto", label: "Automático (nombre corto de Tailscale)" },
            { value: "manual", label: "Manual" },
          ],
          help: 'De dónde sale el nombre del server en los links del tipo http://<host>:<puerto>. Automático: el nombre corto del server en Tailscale (server, sin .example.ts.net), que se lee de `tailscale status`; para abrirlos, el equipo tiene que usar el DNS de Tailscale (MagicDNS). Manual: el que se escribe en "Host manual". Los links https de tailscale serve siempre usan el nombre completo, porque el certificado es para ese nombre; los puertos TCP que reenvía usan siempre el corto.',
        },
        {
          key: "apps.link_host",
          label: "Host manual",
          type: "text",
          default: "",
          help: 'Nombre o IP que se usa en los links cuando "Host para los links" está en Manual, por ejemplo server.example.ts.net o 192.0.2.10. Vacío: las apps que no publica tailscale serve quedan sin link.',
        },
        {
          key: "apps.icons_online",
          label: "Bajar logos de internet",
          type: "bool",
          default: true,
          help: "Si está activado, el server baja una sola vez el logo de cada app conocida desde dashboard-icons y lo guarda en la carpeta de datos (apps/icons), así la UI lo muestra aunque el navegador no tenga internet. Si se desactiva, se usan solo los íconos que ya se bajaron y el favicon de cada app; las demás muestran la inicial.",
        },
        {
          key: "apps.icon_base",
          label: "Origen de los logos",
          type: "url",
          default: "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons",
          help: "Dirección base de dashboard-icons. A cada logo se le pide <base>/svg/<slug>.svg y, si no está, <base>/png/<slug>.png. Cambiarlo solo hace falta si se usa una copia propia; los logos ya bajados no se vuelven a pedir.",
        },
        {
          key: "apps.exclude",
          label: "Programas que no son apps",
          type: "list",
          default: DEFAULT_EXCLUDE,
          help: "Nombres de procesos o de unidades de systemd que escuchan en un puerto pero no se listan (el SSH, Tailscale, el proxy de Docker...). Se compara con el nombre del proceso, el del ejecutable y el de la unidad. Al agregar o sacar uno, la lista se actualiza en la próxima vuelta.",
        },
        {
          key: "apps.docker_socket",
          label: "Socket de Docker",
          type: "text",
          default: "/var/run/docker.sock",
          help: "Por dónde Sentinel le pregunta a Docker qué contenedores hay (solo lee: no arranca ni para nada). Sentinel corre como root, así que tiene acceso. Si Docker no está, la lista muestra solo los programas nativos.",
        },
      ],
    },
  ],
  values: {},
  secrets: {},
};

settings.sections.push(homeSettingsSection);
settings.sections.push(netSettingsSection);
// Igual que logs.Settings() en Go.
settings.sections.push({
  id: "logs",
  title: "Logs",
  help: 'Qué se guarda de los logs de los hosts y por cuánto tiempo. Los agentes los mandan si está activo "Pedir logs a los agentes" (Settings → Hosts).',
  fields: [
    {
      key: "logs.days",
      label: "Días que se guardan",
      type: "number",
      unit: "días",
      help: "Las líneas más viejas que esto se borran en la limpieza de cada hora. Aparte, los logs pueden usar hasta el 60 % del tamaño máximo de la base (Settings → Datos): si lo pasan, se borra lo más viejo aunque no haya cumplido estos días. Bajarlo borra en la próxima limpieza.",
      default: 30,
      min: 1,
      max: 365,
    },
    {
      key: "logs.min_level",
      label: "Min level",
      type: "select",
      options: [
        { value: "debug", label: "debug: todo" },
        { value: "info", label: "info" },
        { value: "notice", label: "notice" },
        { value: "warn", label: "warn: warn y errores" },
        { value: "error", label: "error: solo errores" },
        { value: "crit", label: "critical: solo critical" },
      ],
      help: "Las líneas de un level más bajo se descartan al llegar, sin guardarse. El level sale de la prioridad de journald, del nivel que pone Sentinel o, en los contenedores de Docker, de palabras como ERROR o WARN al principio del mensaje. Vale para las líneas que llegan desde ahora.",
      default: "info",
    },
    {
      key: "logs.ignore",
      label: "Ignorar units y containers",
      type: "list",
      help: "Units de systemd o containers de Docker cuyas líneas se descartan al llegar, de todos los hosts. Acepta * como comodín (cron*, *.timer). Viene con sentinel.service porque los mensajes de Sentinel ya entran directo (fuente sentinel) y si no se verían dos veces. Vale para las líneas que llegan desde ahora.",
      default: ["sentinel.service"],
    },
    {
      key: "logs.dedupe",
      label: "Ventana de líneas repetidas",
      type: "duration",
      unit: "s",
      help: "La misma línea (mismo host, unit y mensaje, sin contar números, fechas, IPs ni ids) repetida dentro de este tiempo desde la primera se guarda una sola vez, con la cantidad de repeticiones (×N) y la hora de la última. 0 guarda todas. Más larga ahorra espacio pero junta más.",
      default: 60,
      min: 0,
      max: 3600,
    },
    {
      key: "logs.rate",
      label: "Tope por host",
      type: "number",
      unit: "líneas/s",
      help: "Cuántas líneas por segundo se aceptan de cada host, en promedio (se permite juntar hasta 10 segundos, porque los agentes mandan de a tandas). Lo que pasa del tope se descarta y se cuenta en la sección Logs. Evita que un servicio que escribe sin parar llene la base. 0 = sin tope.",
      default: 200,
      min: 0,
      max: 100000,
    },
  ],
});

settings.sections.push(securitySettingsSection);
settings.sections.push(...alertsSections);

// Los valores arrancan en el default de cada campo (como el backend), con algunos cambiados.
for (const s of settings.sections) for (const f of s.fields) if (f.type !== "secret" && f.default !== undefined) settings.values[f.key] = structuredClone(f.default);
settings.values["core.allowed_hosts"] = ["host.docker.internal"];
seedAlertSettings(settings);

export const storage = (): Storage => ({
  max_bytes: Number(settings.values["core.db_max_bytes"] ?? GB),
  used_bytes: 0,
  file_bytes: 0,
  modules: [
    { name: "apps", share: 0.05, bytes: 0.4 * MB },
    { name: "billing", share: 0.05, bytes: 3.2 * MB },
    { name: "core", share: 0.05, bytes: 1.1 * MB },
    { name: "home", share: 0.05, bytes: 18 * MB },
    { name: "hosts", share: 0.05, bytes: 41 * MB },
    { name: "logs", share: 0.6, bytes: 312 * MB },
    { name: "net", share: 0.03, bytes: 6.4 * MB },
    { name: "power", share: 0.05, bytes: 182 * MB },
  ],
});

// ---------- equipos: métricas y detalle ----------

// Declaradas como función (no const) porque `hosts`, más arriba, las usa al cargar el módulo.
function jit(v: number, d: number) {
  return v + (Math.random() - 0.5) * 2 * d;
}
function clamp(v: number, lo: number, hi: number) {
  return Math.max(lo, Math.min(hi, v));
}

export function metrics(h: HostSummary): HostMetrics {
  const total = RAM_TOTAL[h.id];
  const m: HostMetrics = {
    cpu: h.cpu,
    load1: r2(h.cpu / 20),
    ram_used: Math.round((total * h.ram) / 100),
    ram_total: total,
    swap_used: h.id === "server" ? Math.round(0.4 * GB) : 0,
    swap_total: h.id === "server" ? 4 * GB : 2 * GB,
    net_rx: Math.round(jit(h.id === "server" ? 2.4 * MB : 120e3, 60e3)),
    net_tx: Math.round(jit(h.id === "server" ? 1.1 * MB : 40e3, 20e3)),
    disk_used: h.id === "server" ? 61e9 : h.os === "windows" ? 412e9 : 18e9,
    disk_total: h.id === "server" ? 250e9 : h.os === "windows" ? 1e12 : 64e9,
    uptime: 86400 * (h.id === "server" ? 23 : 4) + 3600 * 5,
    containers: h.id === "server" ? 13 : h.id === "hub" ? 3 : 0,
  };
  if (h.temp != null) m.temp_c = h.temp;
  if (h.id !== "hub" && h.kind !== "device") m.cpu_w = r1(clamp(jit(h.id === "server" ? 14 : 48, 6), 3, 200));
  if (h.id === "escritorio") {
    m.gpu = { name: "GPU de ejemplo 8 GB", util: r1(clamp(jit(35, 25), 0, 100)), temp_c: r1(jit(56, 4)), mem_used: Math.round(3.1 * GB), mem_total: 8 * GB, power_w: r1(clamp(jit(90, 50), 12, 220)), fan_pct: 38 };
    m.fan_rpm = Math.round(jit(980, 40));
  }
  return m;
}

const PROC_NAMES = ["sentinel", "dockerd", "containerd", "python3", "node", "jellyfin", "postgres", "redis-server", "mosquitto", "nginx", "tailscaled", "systemd-journald", "sshd", "cron", "smbd", "immich", "ffmpeg", "home-assistant", "adguardhome", "syncthing", "zigbee2mqtt", "paperless-worker", "celery", "uvicorn", "gunicorn", "chrome", "code", "explorer", "svchost", "MsMpEng", "dwm", "steam", "obs64", "Discord", "Spotify", "WindowsTerminal", "pwsh", "ollama", "qbittorrent-nox", "vaultwarden"];
const CONTAINERS = ["homeassistant", "adguard", "jellyfin", "immich_server", "immich_ml", "immich_postgres", "immich_redis", "vaultwarden", "paperless", "n8n", "mosquitto", "zigbee2mqtt", "qbittorrent", "uptime-kuma"];

export function detail(h: HostSummary): HostDetail {
  const ncores = h.id === "server" ? 12 : h.id === "hub" ? 4 : 16;
  const isWin = h.os === "windows";
  const total = RAM_TOTAL[h.id];
  const used = (total * h.ram) / 100;
  const procs = PROC_NAMES.filter((_, i) => (isWin ? i % 3 !== 1 : i < 26))
    .map((name, i) => ({
      pid: 300 + i * 37,
      name,
      cpu: r1(Math.max(0, jit(20 / (i + 1), 3 / (i + 1)))),
      rss: Math.round(Math.max(8 * MB, jit((900 * MB) / (i + 1), 60 * MB))),
      ...(!isWin && i % 4 === 1 ? { container: CONTAINERS[i % CONTAINERS.length] } : {}),
    }))
    .sort((a, b) => b.cpu - a.cpu);
  return {
    cpu_name: h.id === "hub" ? "Cortex-A76" : h.id === "server" ? "Intel(R) Core(TM) i5-10400F CPU @ 2.90GHz" : "AMD Ryzen 9 5950X 16-Core Processor",
    cores: Array.from({ length: ncores }, (_, i) => r1(clamp(jit(h.cpu + (i % 3) * 6, 12), 0, 100))),
    ram: isWin
      ? {
          procesos: Math.round(used * 0.62),
          kernel: Math.round(used * 0.34),
          modificada: Math.round(used * 0.04),
          cache: Math.round((total - used) * 0.4),
          "proc:chrome.exe": Math.round(used * 0.2),
          "proc:Code.exe": Math.round(used * 0.09),
          commit: Math.round(used * 1.3),
          commit_limit: total + 8 * GB,
        }
      : { so: Math.round(used * 0.18), contenedores: Math.round(used * 0.62), otros: Math.round(used * 0.2), cache: Math.round((total - used) * 0.6) },
    disks: isWin
      ? [{ mount: "C:", dev: "disco0", fs: "NTFS", used: 412e9, total: 1e12, read: Math.round(jit(2e6, 1e6)), write: Math.round(jit(1e6, 6e5)) }]
      : [
          { mount: "/", dev: "nvme0n1p2", fs: "ext4", used: h.id === "server" ? 61e9 : 18e9, total: h.id === "server" ? 250e9 : 64e9, read: Math.round(jit(800e3, 400e3)), write: Math.round(jit(1.2e6, 5e5)) },
          ...(h.id === "server" ? [{ mount: "/mnt/data", dev: "md0", fs: "ext4", used: 3.1e12, total: 8e12, read: Math.round(jit(14e6, 8e6)), write: Math.round(jit(3e6, 2e6)) }] : []),
        ],
    sensors: [
      ...(h.temp != null ? [{ name: "CPU (paquete)", kind: "temp", value: r1(jit(h.temp, 1.5)), unit: "°C" }] : []),
      { name: "NVMe", kind: "temp", value: r1(jit(41, 1)), unit: "°C" },
      ...(h.id !== "hub" ? [{ name: "Ventilador CPU", kind: "fan", value: Math.round(jit(980, 40)), unit: "RPM" }] : []),
      ...(h.id === "escritorio" ? [{ name: "GPU", kind: "temp", value: r1(jit(56, 2)), unit: "°C" }] : []),
      { name: "Entrada 12 V", kind: "voltage", value: r2(jit(12.05, 0.02)), unit: "V" },
    ],
    procs,
    containers:
      h.id === "server"
        ? CONTAINERS.map((name, i) => ({
            id: (i * 7919).toString(16).padStart(12, "0"),
            name,
            image: name.replace("_", "-"),
            state: name === "qbittorrent" ? "exited" : name === "n8n" ? "restarting" : "running",
            health: name === "immich_server" ? "unhealthy" : i % 3 === 0 ? "healthy" : "",
            cpu: name === "qbittorrent" ? 0 : r1(Math.max(0, jit(8 / (i + 1), 1))),
            mem: name === "qbittorrent" ? 0 : Math.round(jit((600 * MB) / (i + 1), 20 * MB)),
            net_rx: Math.round(jit(40e3, 30e3)),
            net_tx: Math.round(jit(20e3, 15e3)),
            uptime: name === "qbittorrent" ? 0 : 86400 * (i + 1),
          }))
        : [],
    ifaces: isWin
      ? [{ name: "Ethernet", up: true, rx: Math.round(jit(300e3, 100e3)), tx: Math.round(jit(60e3, 20e3)), ips: ["192.0.2.20"] }]
      : [
          { name: "eth0", up: true, rx: Math.round(jit(2.2e6, 4e5)), tx: Math.round(jit(1e6, 2e5)), ips: [h.id === "server" ? "192.0.2.10" : "192.0.2.11"] },
          { name: "tailscale0", up: true, rx: Math.round(jit(200e3, 60e3)), tx: Math.round(jit(400e3, 80e3)), ips: ["198.51.100.10"] },
          ...(h.id === "server"
            ? [
                { name: "docker0", up: true, rx: Math.round(jit(80e3, 30e3)), tx: Math.round(jit(80e3, 30e3)), ips: ["198.51.100.1"] },
                { name: "wlan0", up: false, rx: 0, tx: 0 },
              ]
            : []),
        ],
  };
}
