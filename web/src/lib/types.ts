// Tipos del contrato HTTP (docs/PLAN.md): copian lo que devuelven los handlers de Go
// (internal/server, power, hosts, billing, apps y core/agentproto.go). Si el backend cambia
// una forma, se cambia acá y en lib/mock.

// ---------- core ----------

export interface Info {
  version: string;
  hostname: string;
  /** null si Tailscale no está o todavía no respondió. */
  tailnet: { suffix: string; host: string } | null;
  modules: string[];
  /** Idioma de la interfaz (setting core.language). */
  lang?: "es" | "en";
  /** Líneas de log descartadas por la ingesta (cola llena). */
  ingest_dropped?: number;
}

export type FieldType = "text" | "number" | "bool" | "select" | "secret" | "list" | "duration" | "bytes" | "url";

export interface Field {
  key: string;
  label: string;
  type: FieldType;
  help: string;
  default?: unknown;
  unit?: string;
  min?: number;
  max?: number;
  options?: { value: string; label: string }[];
  restart?: boolean;
}

export interface Section {
  id: string;
  title: string;
  help?: string;
  fields: Field[];
}

export interface SettingsDoc {
  sections: Section[];
  values: Record<string, unknown>;
  secrets: Record<string, boolean>;
}

export interface Storage {
  max_bytes: number;
  used_bytes: number;
  /** Tamaño del archivo (incluye páginas libres que todavía no volvieron al disco). */
  file_bytes?: number;
  modules: { name: string; share: number; bytes: number }[];
}

/** core.Event: lo que llega en cada mensaje del SSE. ts en milisegundos. */
export interface BusEvent<T = unknown> {
  topic: string;
  ts: number;
  data: T;
}

// ---------- power ----------

export type DeviceState = "ok" | "off" | "no_response" | "unconfigured";

/** GET /api/power/devices: por ahora todos son enchufes. */
export interface Device {
  id: string;
  name: string;
  kind: "plug" | "host";
  host_id?: string;
  state: DeviceState;
  w: number;
}

export type Range = "24h" | "7d" | "30d" | "12m";
/** 15m: un punto por minuto guardado, para arrancar el gráfico en vivo de Energía. */
export type PowerRange = "15m" | Range;

/** Un punto de /api/power/history: `t` (epoch en segundos) en 24h y 7d; `l` (AAAA-MM-DD o
 *  AAAA-MM) en 30d y 12m. Con `view=power` siempre `t` (30d cada 2 h, 12m por día) y
 *  `w_max`, la hora más alta del bucket. `cost` es null mientras no hay facturas (sin precio). */
export interface PowerPoint {
  t?: number;
  l?: string;
  w: number;
  w_max?: number;
  cpu_w: number | null;
  gpu_w: number | null;
  kwh: number;
  cost: number | null;
}

export interface PowerHistory {
  range: PowerRange;
  device: string;
  view?: "power";
  points: PowerPoint[];
}

export interface Amount {
  kwh: number;
  cost: number | null;
}

export interface DeviceAmount extends Amount {
  id: string;
  name: string;
}

export interface Period {
  total: Amount;
  devices: DeviceAmount[];
}

/** GET /api/power/summary */
export interface PowerSummary {
  today: Period;
  month: Period;
  /** El mes calendario entero al ritmo de los días medidos. */
  forecast: Amount;
  days_measured: number;
}

export interface LiveDevice {
  id: string;
  name: string;
  host_id?: string;
  w: number;
  cpu_w?: number;
  gpu_w?: number;
  state: DeviceState;
}

/** topic power.live */
export interface PowerLive {
  devices: LiveDevice[];
  total_w: number;
}

/** GET /api/power/plugs: la config del enchufe, si tiene la clave local (nunca la clave) y su
 *  última lectura. */
export interface Plug {
  id: string;
  name: string;
  device_id: string;
  ip: string;
  version: string;
  host_id?: string;
  has_key: boolean;
  state: DeviceState;
  w: number;
}

/** POST/PUT /api/power/plugs. `id` vacío al crear = sale del nombre. `local_key` vacía al
 *  editar = no cambiarla. */
export interface PlugInput {
  id?: string;
  name: string;
  device_id: string;
  ip: string;
  version: string;
  host_id?: string;
  local_key?: string;
}

// ---------- billing ----------

export interface FixedTramo {
  days: number;
  price_month: number;
}

export interface FixedCharge {
  amount: number;
  /** Días de un mes para el prorrateo (Edenor: 30,5). */
  divisor: number;
  tramos: FixedTramo[];
}

export interface VariableTramo {
  subsidized: boolean;
  kwh: number;
  price_kwh: number;
  days: number;
}

export interface Item {
  code?: string;
  name: string;
  amount: number;
}

export interface Tax {
  name: string;
  pct: number;
  amount: number;
}

export interface Due {
  date: string;
  amount: number;
}

/** Bill: una factura como la guarda internal/billing. Fechas AAAA-MM-DD; bonificaciones y
 *  ajustes a favor, negativos. Sin titular, dirección ni número de cuenta. */
export interface Bill {
  id?: number;
  provider: string;
  category?: string;
  cycle?: string;
  issue_date?: string;
  from: string;
  to: string;
  days: number;
  kwh: number;
  meter_prev?: number;
  meter_curr?: number;
  fixed: FixedCharge;
  variable: VariableTramo[];
  variable_subsidized: number;
  variable_unsubsidized: number;
  bonuses: Item[];
  other_concepts: number;
  /** Conceptos eléctricos: la base de los impuestos. */
  electric_total: number;
  taxes: Tax[];
  taxes_total: number;
  adjustments: Item[];
  adjustments_total: number;
  previous_balance: number;
  subtotal: number;
  public_lighting: number;
  /** Subsidio del Estado informado en la factura (no suma al total). */
  subsidy_informed: number;
  total: number;
  due_dates: Due[];
  history?: { month: string; kwh_day: number; prev_year?: boolean }[];
  notes?: string;
  created_at?: number;
  updated_at?: number;
}

/** POST /api/billing/parse */
export interface ParseResult {
  provider: string;
  bill: Bill;
  warnings: string[];
  /** Por campo de Bill: 1 verificado, 0.8 leído, 0.5 no cierra, 0 no está. */
  confidence?: Record<string, number>;
}

/** Respuesta de alta, edición y GET de una factura. */
export interface BillResponse {
  bill: Bill;
  warnings: string[];
}

export interface PricePair {
  last: number;
  avg: number;
}

export interface BillPrices {
  bill_id: number;
  from: string;
  to: string;
  days: number;
  kwh_subsidized: PricePair;
  kwh_unsubsidized: PricePair;
  subsidized_kwh: number;
  subsidized_kwh_day: number;
  unsubsidized_kwh: number;
  cap_reached: boolean;
  kwh_day: number;
  fixed_month: number;
  fixed_divisor: number;
  fixed_day: number;
  tax_pct: number;
  public_lighting: number;
  bonus_ratio: number;
}

export interface SubsidyCap {
  known: boolean;
  /** Tope por día; si !known, lo mínimo que se sabe que es. */
  kwh_day: number;
  source: "setting" | "bill" | "no_subsidy" | "unknown";
  bill_id?: number;
}

export interface Marginal {
  kind: "subsidized" | "unsubsidized" | "";
  /** $/kWh sin impuestos */
  price: number;
  /** $/kWh con impuestos: el que usa Energía para el costo. */
  final: number;
  projected_kwh: number;
  cap_kwh: number | null;
  reason: string;
}

export interface PriceChange {
  field: string;
  label: string;
  prev: number;
  curr: number;
  pct: number;
}

/** GET /api/billing/tariff (404 si no hay facturas). */
export interface Tariff extends BillPrices {
  currency: string;
  taxes: { name: string; pct: number }[];
  subsidy_cap: SubsidyCap;
  marginal: Marginal;
  changes: PriceChange[];
  history: BillPrices[];
}

export interface ForecastLine {
  kwh: number;
  price: number;
  amount: number;
}

/** GET /api/billing/forecast (404 si no hay facturas). */
export interface Forecast {
  currency: string;
  based_on_bill: number;
  from: string;
  to: string;
  days: number;
  today: string;
  elapsed_days: number;
  kwh_day: { base: number; base_source: string; measured_now?: number; measured_prev?: number; estimate: number };
  kwh_to_date: number;
  kwh_projected: number;
  subsidy: {
    cap: SubsidyCap;
    cap_kwh: number | null;
    kwh_left: number | null;
    passed: boolean;
    will_pass: boolean;
    cap_date?: string;
  };
  lines: {
    fixed: number;
    variable_subsidized: ForecastLine;
    variable_unsubsidized: ForecastLine;
    bonuses: number;
    electric_total: number;
    taxes: Tax[];
    taxes_total: number;
    public_lighting: number;
    total: number;
  };
  extra_kwh: { below_cap: number; above_cap: number; now: number };
  marginal: Marginal;
  notes: string[];
}

// ---------- hosts ----------

export interface GPUMetrics {
  name: string;
  util: number;
  temp_c: number;
  mem_used: number;
  mem_total: number;
  power_w: number;
  fan_pct?: number;
}

export interface HostMetrics {
  cpu: number;
  load1: number;
  ram_used: number;
  ram_total: number;
  swap_used: number;
  swap_total: number;
  temp_c?: number;
  net_rx: number;
  net_tx: number;
  disk_used: number;
  disk_total: number;
  uptime: number;
  cpu_w?: number;
  gpu?: GPUMetrics;
  containers: number;
  fan_rpm?: number;
}

/** GET /api/hosts y topic hosts.live.<id>. last_seen en epoch segundos. */
export interface HostSummary {
  id: string;
  name: string;
  hostname: string;
  os: string;
  arch: string;
  version: string;
  kind: "server" | "agent" | "device";
  last_seen: number;
  /** Segundos entre pushes. */
  interval: number;
  metrics: HostMetrics;
  online: boolean;
  cpu: number; // %
  ram: number; // %
  temp: number | null;
  /** Lo que mide su enchufe, si tiene uno asociado. */
  power_w: number | null;
  /** El agente se puede actualizar desde la UI. null: agente anterior al auto-update o sin noticias desde que arrancó el server. */
  self_update?: boolean | null;
  /** La versión que instala el Update (X.Y.Z, la última); solo en los agentes. */
  latest?: string;
  /** La versión de agente que pide el server (X.Y.Z): desde esa está al día; solo en los agentes. */
  required?: string;
  /** Último pedido de actualización del agente, si hubo. */
  update?: AgentUpdate | null;
  /** Lo propio de una placa (kind "device"); falta hasta que manda algo. */
  device?: DeviceInfo;
}

/** Una placa ESP32 con sentinel-esp. */
export interface DeviceInfo {
  library: string;
  /** Id del firmware que corre (Firmware.id). */
  firmware: string;
  /** Motivo del último reinicio, como lo manda la placa. */
  reset: string;
  app_size: number;
  app_max: number;
  heap_min: number;
  heap_block: number;
  rssi: number;
  info: { name: string; value: string }[];
}

export interface Firmware {
  id: string;
  version: string;
  source: "upload" | "build";
  size: number;
  created: number;
}

export interface DeviceRepo {
  url: string;
  branch: string;
  dir: string;
  env: string;
}

export interface FirmwareBuild {
  state: "building" | "done" | "failed";
  started: number;
  finished?: number;
  error?: string;
  firmware?: string;
  log: string[];
}

/** El paso a paso de la última instalación (topic hosts.install.<id>). ts en milisegundos. */
export interface FirmwareInstall {
  state: "updating" | "done" | "failed";
  firmware: string;
  version: string;
  started: number;
  finished?: number;
  error?: string;
  /** device: la línea la escribió la placa; las demás, el server. */
  log: { ts: number; level: string; msg: string; device?: boolean }[];
}

/** GET /api/hosts/{id}/firmware. */
export interface FirmwareList {
  items: Firmware[];
  repo: DeviceRepo | null;
  build: FirmwareBuild | null;
  install: FirmwareInstall | null;
}

/** Pedido de actualización de un agente (POST /api/hosts/{id}/agent-update). */
export interface AgentUpdate {
  version: string;
  /** Id del firmware pedido (solo placas). */
  firmware?: string;
  state: "updating" | "done" | "failed";
  error?: string;
  requested: number;
  finished?: number;
}

export interface Disk {
  mount: string;
  dev: string;
  fs: string;
  used: number;
  total: number;
  read: number;
  write: number;
}

export interface Sensor {
  name: string;
  kind: "temp" | "fan" | "power" | "voltage" | string;
  value: number;
  unit: string;
}

export interface Proc {
  pid: number;
  name: string;
  cpu: number;
  rss: number;
  container?: string;
}

export interface Container {
  id: string;
  name: string;
  image: string;
  state: string;
  health: string;
  cpu: number;
  mem: number;
  net_rx: number;
  net_tx: number;
  uptime: number;
}

export interface Iface {
  name: string;
  up: boolean;
  rx: number;
  tx: number;
  ips?: string[];
}

/** topic hosts.detail.<id>: solo llega mientras alguien está suscripto. */
export interface HostDetail {
  cpu_name: string;
  cores: number[];
  ram?: Record<string, number>;
  disks: Disk[];
  sensors: Sensor[];
  procs: Proc[];
  containers: Container[];
  ifaces: Iface[];
}

/** GET /api/hosts/{id}: el resumen y el último detalle que llegó (puede ser viejo). */
export interface HostFull {
  host: HostSummary;
  detail: HostDetail | null;
  /** epoch segundos; 0 si nunca llegó. */
  detail_ts: number;
  /** Setting hosts.temp_warn: desde cuántos °C una temperatura es alta. */
  temp_warn?: number;
}

export type HostRange = "1h" | "24h" | "7d" | "30d" | "12m";

/** Un punto de /api/hosts/{id}/history: promedios por bucket; null = no se midió. */
export interface HostPoint {
  t: number; // epoch segundos
  cpu: number | null;
  load1: number | null;
  ram_used: number | null;
  ram_total: number | null;
  swap_used: number | null;
  temp: number | null;
  net_rx: number | null;
  net_tx: number | null;
  disk_used: number | null;
  disk_total: number | null;
  /** Potencia del enchufe del equipo; null sin enchufe asociado. */
  w?: number | null;
  cpu_w: number | null;
  gpu_w: number | null;
  gpu_util: number | null;
  gpu_temp: number | null;
  containers: number | null;
  fan_rpm: number | null;
}

export interface HostHistory {
  range: HostRange;
  points: HostPoint[];
}

/** GET /api/hosts/agents. last_seen 0 = nunca mandó datos. `token` solo en el alta. */
export interface Agent {
  id: string;
  name: string;
  kind: "agent" | "device";
  created: number;
  last_seen: number;
  token?: string;
  /** A dónde manda sus datos la placa; solo en el alta. */
  device_url?: string;
}

// ---------- apps ----------

export type AppState = "running" | "stopped" | "restarting" | "unhealthy";

export interface AppPort {
  port: number;
  proto: "tcp" | "udp";
  /** all: todas las interfaces; local: 127.0.0.1; ip: una dirección puntual. */
  scope: "all" | "local" | "ip";
  target?: number;
  web: boolean;
  tls?: boolean;
  url?: string;
  container?: string;
}

export interface AppPart {
  name: string;
  service?: string;
  image: string;
  state: string;
  health?: string;
  main?: boolean;
  since: number;
  cpu: number | null;
  ram: number | null;
}

export interface AppOverride {
  name?: string;
  desc?: string;
  /** Slug de dashboard-icons o URL de una imagen. */
  icon?: string;
  url?: string;
  hidden?: boolean;
}

/** GET /api/apps (con ?all=1 vienen también las ocultas, paradas y servicios sin web). */
export interface App {
  id: string;
  name: string;
  desc: string;
  /** /api/apps/icon/<id>?v=..., o null (la UI dibuja la inicial). */
  icon: string | null;
  /** Link por el tailnet; "" = solo se puede abrir desde el server (o no es web). */
  url: string;
  kind: "docker" | "service" | "process";
  /** false: servicio sin web (MQTT, DNS...). */
  web: boolean;
  state: AppState;
  since: number;
  uptime: number;
  cpu: number | null;
  ram: number | null;
  ports: AppPort[];
  title?: string;
  container?: string;
  image?: string;
  project?: string;
  unit?: string;
  pid?: number;
  parts?: AppPart[];
  hidden: boolean;
  override?: AppOverride;
  /** Lo que detectó Sentinel antes del override. */
  auto: { name: string; desc: string; url: string };
}

/** topic apps.stats (solo mientras alguien lo mira). */
export interface AppStats {
  id: string;
  cpu: number | null;
  ram: number | null;
  uptime: number;
}

// ---------- hogar (Home Assistant) ----------

export type HomeConnState = "unconfigured" | "connecting" | "connected" | "error" | "auth_invalid";

/** Algo que HA no dejó hacer al usuario del token (o que esa versión no tiene). */
export interface HomeMissing {
  command: string;
  /** Qué se pierde, en castellano. */
  what: string;
  reason: "unauthorized" | "unknown_command" | "error";
  error?: string;
  admin?: boolean;
}

/** GET /api/home/status y topic home.status. */
export interface HomeStatus {
  configured: boolean;
  state: HomeConnState;
  error?: string;
  url: string;
  ha_version?: string;
  location?: string;
  user?: { name: string; is_admin: boolean; is_owner: boolean };
  /** ms: desde cuándo está en este estado. */
  since?: number;
  retry_at?: number;
  last_data?: number;
  mode?: "subscribe_entities" | "state_changed";
  missing: HomeMissing[];
  caps: { areas: boolean; devices: boolean; registry: boolean; integrations: boolean; history: boolean };
  entities: number;
  tracked: number;
}

/** Una entidad de HA (GET /api/home/entities; con attributes en /entity/{id} y home.entity.<id>). */
export interface HomeEntity {
  id: string;
  name: string;
  domain: string;
  state: string;
  num?: number;
  unit?: string;
  device_class?: string;
  state_class?: string;
  /** config | diagnostic */
  category?: string;
  area_id?: string;
  device_id?: string;
  integration?: string;
  /** epoch en ms */
  last_changed: number;
  last_updated: number;
  tracked?: boolean;
  hidden?: boolean;
  attributes?: Record<string, unknown>;
}

export interface HomeArea {
  id: string;
  name: string;
  floor?: string;
  devices: number;
  entities: number;
}

export interface HomeDevice {
  id: string;
  name: string;
  manufacturer?: string;
  model?: string;
  area_id?: string;
  integration?: string;
  service?: boolean;
  entities: number;
  unavailable: number;
}

/** topic home.states: lo que cambió (cada 300 ms como mucho). */
export interface HomeStatesDelta {
  changed: HomeEntity[];
  removed: string[];
}

export interface HomePoint {
  /** ms */
  t: number;
  v: number;
  lo: number;
  hi: number;
}

export interface HomeHistory {
  range: "24h" | "7d";
  source: "sentinel" | "ha" | "";
  /** segundos por punto */
  step: number;
  numeric: boolean;
  points: HomePoint[];
  /** tramos de estado: cada uno vale desde t hasta el siguiente */
  states: { t: number; s: string }[];
  error?: string;
}

/** GET /api/home/entity/{id}?range=24h|7d */
export interface HomeEntityDetail {
  entity: HomeEntity;
  device: HomeDevice | null;
  area: HomeArea | null;
  history: HomeHistory | null;
}

export interface HomeRef {
  id: string;
  name: string;
  state: string;
  num?: number;
  unit?: string;
  area_id?: string;
  device?: string;
  last_changed: number;
  last_updated: number;
  /** el rango que no cumple ("temperature=0..40") */
  rule?: string;
}

export interface HomeChange {
  id: string;
  name: string;
  state: string;
  from?: string;
  ts: number;
}

/** GET /api/home/summary */
export interface HomeSummary {
  status: HomeStatus;
  entities: number;
  hidden: number;
  devices: number;
  areas: number;
  lights: number;
  lights_on: HomeRef[];
  low_battery: HomeRef[];
  out_of_range: HomeRef[];
  stale: HomeRef[];
  problems: HomeRef[];
  unavailable: { domain: string; name: string; unavailable: number; unknown: number; total: number; entities: HomeRef[]; since: number }[];
  unavailable_count: number;
  integrations_failed: { domain: string; name: string; title: string; state: string; reason?: string }[];
  last_event: HomeChange | null;
  recent: HomeChange[];
  battery_low: number;
  stale_hours: number;
  /** dominio de integración → nombre ("esphome" → "ESPHome") */
  integrations: Record<string, string>;
}

// ---------- logs (internal/logs) ----------

export type LogLevel = "debug" | "info" | "notice" | "warn" | "error" | "crit";

export interface LogLine {
  /** ts<<10 + contador: ordenar por id es ordenar por hora; sirve de cursor (before). */
  id: number;
  /** ms */
  ts: number;
  host: string;
  /** journald, docker, sentinel... */
  source: string;
  unit: string;
  level: LogLevel;
  msg: string;
  fields?: Record<string, string>;
  /** Solo si se repitió (dedupe): cuántas veces y la hora de la última. */
  repeat?: number;
  last_ts?: number;
}

export interface LogSearch {
  /** De la más nueva a la más vieja. */
  lines: LogLine[];
  /** Cursor para la página siguiente (before); null si no hay más. */
  next: number | null;
  /** Sin texto sale de los conteos por día, hora y minuto; con texto, del índice. */
  total: number;
  /** El total es una estimación (texto junto con filtros de equipo, fuente o unidad). */
  approx?: boolean;
  took_ms: number;
  from: number;
  to: number;
  /** Topic del tail para esta búsqueda (logs.tail.<filtro>.). */
  tail: string;
}

export interface LogHistogram {
  from: number;
  to: number;
  /** ms */
  step: number;
  levels: LogLevel[];
  /** n: cantidad por nivel en el orden de levels; null antes de la línea más vieja guardada. */
  points: { t: number; n: number[] | null }[];
  approx?: boolean;
  took_ms: number;
}

export interface LogFacet {
  value: string;
  n: number;
}

export interface LogFacets {
  hosts: LogFacet[];
  sources: LogFacet[];
  units: LogFacet[];
  levels: LogFacet[];
  total: number;
  /** Con texto, contadas sobre las últimas 200.000 que coinciden. */
  approx?: boolean;
  /** Descartadas desde que arrancó el server. */
  dropped: { rate: Record<string, number>; queue: number };
  took_ms: number;
}

/** Evento de logs.tail.<filtro>. */
export interface LogTailEvent {
  /** De la más vieja a la más nueva. */
  lines: LogLine[];
  repeats?: { id: number; repeat: number; last_ts: number }[];
  skipped?: number;
}

// ---------- alertas ----------

export type Severity = "info" | "warn" | "crit";
export type AlertState = "firing" | "silenced" | "acknowledged" | "resolved";

/** Una alerta abierta o del historial (internal/alerts.Alert). Tiempos en ms. */
export interface Alert {
  id: number;
  key: string;
  rule: string;
  rule_name: string;
  subject: string;
  severity: Severity;
  title: string;
  /** El valor ahora (o el último, si se resolvió). */
  text: string;
  /** El umbral. */
  limit: string;
  value: number | null;
  /** Ruta de la UI (#/hosts/hub). */
  link: string;
  started: number;
  ended?: number;
  acked_at?: number;
  notified: boolean;
  silenced_until?: number;
  silenced_resolve?: boolean;
  state: AlertState;
}

/** Topic alerts.active y GET /api/alerts/active. `counts` y `top` cuentan solo las que
 *  disparan sin silenciar ni reconocer. */
export interface AlertsActive {
  alerts: Alert[];
  counts: Record<Severity, number>;
  total: number;
  top: Severity | "";
}

export interface AlertHistory {
  items: Alert[];
  next: number | null;
}

export interface AlertKind {
  kind: string;
  title: string;
  help: string;
  source: "hosts" | "power" | "apps" | "home" | "billing" | "security" | "logs";
  unit?: string;
  threshold: boolean;
  min?: number;
  max?: number;
  /** Qué se puede excluir ("" o ausente = nada). */
  exclude?: string;
  hysteresis?: string;
}

export interface AlertRule {
  id: string;
  kind: string;
  name?: string;
  enabled: boolean;
  severity: Severity;
  threshold: number;
  /** Segundos que tiene que durar antes de disparar. */
  for: number;
  /** Logs: ventana en segundos. */
  window?: number;
  query?: string;
  exclude: string[];
}

export interface AlertRuleView extends AlertRule {
  title: string;
  meta: AlertKind;
  active: number;
}

/** GET /api/alerts/rules (y la respuesta del PUT). */
export interface AlertRules {
  rules: AlertRuleView[];
  /** Valores por defecto de una regla de logs nueva. */
  logs_rule: AlertRule;
  temp_warn: number;
}

export interface AlertChannel {
  id: "ha" | "ntfy" | "webhook" | "waha" | "telegram";
  label: string;
  enabled: boolean;
  /** Qué falta configurar. */
  missing?: string;
  min_severity: Severity;
  quiet?: string;
  quiet_crit: boolean;
  last: { ts: number; ok: boolean; error?: string; test?: boolean } | null;
}

export interface AlertChannels {
  channels: AlertChannel[];
  base_url: string;
  /** Servicios notify.* que ofrece HA (null sin conexión). */
  ha_services: string[] | null;
}

// ---------- red (internal/netmap) ----------
// Tiempos en epoch milisegundos (salvo que diga otra cosa).

export type NetKind = "router" | "server" | "raspberry" | "pc" | "laptop" | "phone" | "tv" | "console" | "iot" | "camera" | "printer" | "other";
export type NetSource = "neigh" | "nmap" | "ha" | "adguard" | "tailscale" | "sentinel" | "self" | "conntrack";

/** Lo que dice `tailscale status --json` de un equipo del tailnet. */
export interface NetTSPeer {
  id: string;
  host_name: string;
  dns_name?: string;
  os?: string;
  ips: string[];
  online: boolean;
  exit_node?: boolean;
  exit_node_option?: boolean;
  rx_bytes: number;
  tx_bytes: number;
  relay?: string;
  direct?: boolean;
  last_seen?: number;
  self?: boolean;
}

/** device_tracker de Home Assistant (integración del router). */
export interface NetHAInfo {
  entity_id: string;
  name: string;
  state: string;
  source_type?: string;
  /** connection, band, signal, up_speed, down_speed... según la integración. */
  attrs?: Record<string, unknown>;
  changed?: number;
}

export interface NetPort {
  port: number;
  proto: string;
  service?: string;
}

export interface NetDNSCount {
  queries: number;
  blocked: number;
}

/** GET /api/net/devices y topic net.devices. */
export interface NetDevice {
  id: string;
  name: string;
  auto_name: string;
  name_from: "user" | "sentinel" | "ha" | "adguard" | "tailscale" | "dns" | "vendor" | "ip" | string;
  kind: NetKind;
  auto_kind: NetKind;
  kind_why: string;
  mac?: string;
  /** Todas sus MACs: la principal primero y las de otras interfaces (la Wi-Fi del server). */
  macs: string[];
  random_mac?: boolean;
  ip?: string;
  ips: string[];
  vendor?: string;
  hostname?: string;
  net: "lan" | "tailscale";
  online: boolean;
  first_seen: number;
  /** 0 = ninguna fuente lo vio desde que Sentinel mira la red. */
  last_seen: number;
  sources: NetSource[];
  gateway?: boolean;
  self?: boolean;
  host_id?: string;
  tailscale?: NetTSPeer;
  ha?: NetHAInfo;
  ports: NetPort[];
  ports_at?: number;
  override?: { name?: string; kind?: NetKind };
  dns?: NetDNSCount;
}

export interface NetSourceInfo {
  id: NetSource;
  label: string;
  ok: boolean;
  count: number;
  detail?: string;
  last_at?: number;
}

export interface NetScanInfo {
  available: boolean;
  enabled: boolean;
  /** segundos */
  every: number;
  running: boolean;
  last_at?: number;
  last_found: number;
  last_took_ms?: number;
  next_at?: number;
  error?: string;
}

export interface NetOUIInfo {
  state: "ready" | "downloading" | "missing" | "error";
  source: "ieee" | "nmap" | "";
  entries: number;
  error?: string;
}

export interface NetAdGuardInfo {
  configured: boolean;
  state: "unconfigured" | "ok" | "auth_invalid" | "error";
  error?: string;
  url: string;
  version?: string;
  last_at?: number;
}

/** GET /api/net/status y topic net.status. */
export interface NetStatus {
  subnet: string;
  subnet_auto: boolean;
  iface?: string;
  gateway?: string;
  root: boolean;
  devices: number;
  online: number;
  sources: NetSourceInfo[];
  scan: NetScanInfo;
  oui: NetOUIInfo;
  adguard: NetAdGuardInfo;
}

/** online: fracción (0..1) de la hora en que estuvo conectado. Las horas sin registro no vienen. */
export interface NetPresenceHour {
  t: number;
  online: number;
}

export interface NetDNSHour {
  t: number;
  queries: number;
  blocked: number;
}

export interface NetQuery {
  t: number;
  domain: string;
  type: string;
  client: string;
  device_id?: string;
  blocked: boolean;
  reason: string;
  answer?: string;
  ms: number;
  cached?: boolean;
}

export interface NetDomainCount {
  domain: string;
  n: number;
}

export interface NetClientCount {
  ip: string;
  name?: string;
  device_id?: string;
  n: number;
}

export type NetEndpointKind = "device" | "server" | "container" | "process" | "internet" | "other";

export interface NetEndpoint {
  ip: string;
  port?: number;
  kind: NetEndpointKind;
  device_id?: string;
  name?: string;
  name_from?: "adguard" | "dns";
}

export interface NetConn {
  proto: string;
  state?: string;
  src: NetEndpoint;
  dst: NetEndpoint;
  bytes_out: number;
  bytes_in: number;
  pkts_out: number;
  pkts_in: number;
  /** bytes/s desde la lectura anterior; null = primera lectura o sin cuentas. */
  rate: number | null;
  nat?: boolean;
  assured?: boolean;
  unreplied?: boolean;
}

export interface NetFlow {
  src: NetEndpoint;
  dst: NetEndpoint;
  conns: number;
  bytes: number;
  rate: number | null;
}

/** GET /api/net/connections y topic net.conns. */
export interface NetConnSnapshot {
  ts: number;
  available: boolean;
  error?: string;
  /** El kernel cuenta bytes y paquetes (nf_conntrack_acct). */
  acct: boolean;
  total: number;
  max?: number;
  conns: NetConn[];
  flows: NetFlow[];
  by_proto: Record<string, number>;
}

/** GET /api/net/device/{id} */
export interface NetDeviceDetail {
  device: NetDevice;
  presence: NetPresenceHour[];
  dns_hours: NetDNSHour[];
  queries: NetQuery[];
  top_domains: NetDomainCount[];
  top_blocked: NetDomainCount[];
  dns_error?: string;
  /** Desde cuándo cubren dns_hours, si es menos de 24 h. */
  dns_from?: number;
  conns: NetConn[];
}

/** GET /api/net/dns?device= */
export interface NetDNSReport {
  adguard: NetAdGuardInfo;
  /** Lo que cubren los top ("24 horas", "7 días", "últimas consultas"). */
  period?: string;
  /** En las últimas 24 h (o desde from). */
  queries: number;
  blocked: number;
  /** Comienzo de lo que cubren queries, blocked y hours, si es menos de 24 h. */
  from?: number;
  /** adguard: sus estadísticas; sentinel: lo leído del registro. */
  hours_from?: "adguard" | "sentinel";
  top_domains: NetDomainCount[];
  top_blocked: NetDomainCount[];
  top_clients: NetClientCount[];
  hours: NetDNSHour[];
  recent: NetQuery[];
  error?: string;
}

export interface NetMapNode {
  id: string;
  kind: "internet" | "tailnet" | "router" | "server" | "container" | NetKind;
  name: string;
  device_id?: string;
  online: boolean;
  ip?: string;
  group: "internet" | "lan" | "server" | "tailnet";
  /** Containers: proyecto y servicio de compose. */
  project?: string;
  service?: string;
}

export interface NetMapEdge {
  from: string;
  to: string;
  kind: "uplink" | "lan" | "wifi" | "wired" | "container" | "tailnet";
  label?: string;
}

/** GET /api/net/map */
export interface NetMap {
  nodes: NetMapNode[];
  edges: NetMapEdge[];
}

// ---------- seguridad (internal/security) ----------

export type SecSeverity = "ok" | "info" | "warn" | "crit";
export type SecCategory = "server" | "docker" | "net" | "tailscale" | "home" | "sentinel" | "agents";
export type SecState = "open" | "resolved" | "accepted";

/** Un hallazgo de un chequeo (GET /api/security/findings). */
export interface SecurityFinding {
  /** Estable: hash de check|host|resource. */
  id: string;
  /** Id del chequeo ("ssh", "docker_sock", "ts_funnel"). */
  check: string;
  category: SecCategory;
  /** Id del host ("server", "hub") o del recurso (equipo de la red, "tailnet", "home-assistant", "sentinel"). */
  host: string;
  /** "tcp/22", nombre del container, "" si es del host entero. */
  resource: string;
  /** En la práctica info | warn | crit (ok vive en Checks). */
  severity: SecSeverity;
  title: string;
  detail: string;
  fix: string;
  /** Comando copiable (puede tener varias líneas). */
  command?: string;
  /** Ruta de la UI relacionada ("#/hosts/hub", "#/red"). */
  link?: string;
  first_seen: number;
  last_seen: number;
  state: SecState;
  resolved_at?: number;
  accepted_at?: number;
  accepted_reason?: string;
}

/** Lo que se miró, con su resultado (GET /api/security/checks). */
export interface SecurityCheck {
  id: string;
  category: SecCategory;
  host: string;
  /** "SSH (sshd)" */
  title: string;
  /** De dónde sale el dato. */
  source: string;
  /** skip = no aplica o no se pudo mirar sin cambiar nada. */
  result: SecSeverity | "skip" | "error";
  note?: string;
  /** Hallazgos abiertos de ese check en ese host. */
  open: number;
  /** ms, 0 si nunca. */
  ran_at: number;
}

/** GET /api/security/summary y el topic security.summary. */
export interface SecuritySummary {
  /** 0..100: 100 − 25×crit − 8×warn − min(info, 10), solo hallazgos open. */
  score: number;
  grade: "A" | "B" | "C" | "D" | "F";
  /** Cómo se calcula, en castellano. */
  how: string;
  /** ok = checks en ok; info/warn/crit = hallazgos open (sin los accepted). */
  counts: { ok: number; info: number; warn: number; crit: number };
  accepted: number;
  checks: number;
  last_scan: { started: number; ended: number; took_ms: number; trigger: "start" | "timer" | "manual" } | null;
  next_at: number | null;
  running: boolean;
  /** Segundos entre escaneos. */
  every: number;
  lan_scan: { available: boolean; running: boolean; done: number; total: number; started?: number; ended?: number; error?: string };
  cve: { tool: "trivy" | "grype" | ""; running: boolean; last_at?: number; error?: string };
  /** Agentes a los que se les pidió el informe y todavía no lo mandaron. */
  agents_pending: number;
}

/** Topic security.findings: los abiertos después de cada escaneo (lo usan las alertas). */
export interface SecurityFindingsEvent {
  scan_at: number;
  open: Pick<SecurityFinding, "id" | "check" | "category" | "host" | "severity" | "title" | "link">[];
}
