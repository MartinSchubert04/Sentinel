// Mock de /api/alerts/ y del topic alerts.active. Las reglas y los settings salen de una
// copia de lo que devuelve el server (alerts-fixture.json, sin nada personal); las alertas
// son inventadas.
import fixture from "./alerts-fixture.json";
import type { Alert, AlertChannel, AlertRule, AlertRules, AlertRuleView, AlertsActive, Section, SettingsDoc, Severity } from "../types";

export const alertsSections = fixture.sections as Section[];

const MIN = 60_000;
const now = Date.now();
let seq = 100;

const mk = (o: Partial<Alert> & Pick<Alert, "rule" | "severity" | "title">): Alert => ({
  id: ++seq,
  key: `${o.rule}|${o.subject ?? "x"}`,
  rule_name: "",
  subject: "x",
  text: "",
  limit: "",
  value: null,
  link: "#/alertas",
  started: now - 30 * MIN,
  notified: true,
  state: "firing",
  ...o,
});

const open: Alert[] = [
  mk({ rule: "host_offline", rule_name: "Host offline", subject: "notebook", severity: "crit", title: "Host Notebook offline", text: "sin datos hace 3 h", limit: "más de 5 min", link: "#/hosts/notebook", started: now - 3 * 60 * MIN }),
  mk({ rule: "host_disk", rule_name: "Disco casi lleno", subject: "hub", severity: "warn", title: "Disco casi lleno en Hub", text: "91 %", limit: "90 %", value: 91, link: "#/hosts/hub", started: now - 42 * MIN }),
  mk({ rule: "app_stopped", rule_name: "App o container parado", subject: "vaultwarden", severity: "warn", title: "Vaultwarden parada", text: "stopped", limit: "más de 2 min", link: "#/apps", started: now - 12 * MIN, acked_at: now - 5 * MIN }),
  mk({ rule: "ha_battery", rule_name: "Batería baja", subject: "sensor.puerta_bateria", severity: "info", title: "Batería baja: Sensor puerta", text: "12 %", limit: "menos de 20 %", value: 12, link: "#/hogar", started: now - 26 * 60 * MIN }),
  mk({ rule: "ha_integrations", rule_name: "Integración de HA caída", subject: "tuya_local", severity: "warn", title: "Integración Tuya Local (Enchufe del lavadero y del patio) caída", text: "reintentando arrancar", limit: "más de 10 min", link: "#/hogar", started: now - 95 * MIN }),
  mk({ rule: "subsidy_cap", rule_name: "Vas a pasar el tope del subsidio", subject: "2026-11-20", severity: "info", title: "Vas a pasar el tope del subsidio el 23/12", text: "proyección 412 kWh", limit: "tope 350 kWh", link: "#/energia/facturas", started: now - 4 * 24 * 60 * MIN }),
];
const silences: Record<string, { until: number; resolve: boolean }> = {};

const titles = ["CPU alta en Escritorio", "Enchufe Lavarropas offline", "Home Assistant offline", "Errores de nginx", "Temp alta en Escritorio", "Cámara patio no disponible", "RAM alta en Server"];
const rulesOf = ["host_cpu", "plug_no_response", "ha_offline", "logs_1", "host_temp", "ha_unavailable", "host_ram"];
const sevs: Severity[] = ["warn", "warn", "crit", "warn", "warn", "warn", "warn"];
const history: Alert[] = Array.from({ length: 64 }, (_, i) => {
  const k = i % titles.length;
  const started = now - (i + 1) * 9 * 60 * MIN;
  return mk({ rule: rulesOf[k], rule_name: titles[k].split(" en ")[0], severity: sevs[k], title: titles[k], text: ["97 %", "no contesta", "error de conexión", "23 líneas en 5 min", "CPU 88 °C", "no disponible", "93 %"][k], started, ended: started + (5 + ((i * 7) % 50)) * MIN, state: "resolved" });
});

// Alertas guardadas antes del glosario (v1.1.0), con los textos viejos: la vista las muestra
// con los términos de ahora.
history.push(
  mk({ rule: "app_stopped", rule_name: "App o contenedor parado", subject: "web", severity: "warn", title: "Web parada", text: "detenida", started: now - 30 * 24 * 60 * MIN, ended: now - 30 * 24 * 60 * MIN + 20 * MIN, state: "resolved" }),
  mk({ rule: "app_stopped", rule_name: "App o contenedor parado", subject: "api", severity: "warn", title: "Contenedor api de Stack parado", text: "reiniciándose", started: now - 31 * 24 * 60 * MIN, ended: now - 31 * 24 * 60 * MIN + 6 * MIN, state: "resolved" }),
  mk({ rule: "host_offline", rule_name: "Equipo desconectado", subject: "nas", severity: "crit", title: "Equipo NAS desconectado", text: "sin datos hace 12 min", link: "#/equipos/nas", started: now - 32 * 24 * 60 * MIN, ended: now - 32 * 24 * 60 * MIN + 40 * MIN, state: "resolved" }),
);

function view(a: Alert): Alert {
  const s = silences[a.key];
  if (s && (s.resolve || s.until > Date.now())) return { ...a, state: "silenced", silenced_until: s.resolve ? undefined : s.until, silenced_resolve: s.resolve || undefined };
  return { ...a, state: a.acked_at ? "acknowledged" : "firing" };
}

const rank: Record<Severity, number> = { info: 0, warn: 1, crit: 2 };

export function alertsActive(): AlertsActive {
  const list = open.map(view).sort((a, b) => rank[b.severity] - rank[a.severity] || b.started - a.started);
  const counts = { info: 0, warn: 0, crit: 0 } as Record<Severity, number>;
  let top: Severity | "" = "";
  for (const a of list)
    if (a.state === "firing") {
      counts[a.severity]++;
      if (!top || rank[a.severity] > rank[top]) top = a.severity;
    }
  return { alerts: list, counts, total: list.length, top };
}

let rules: AlertRuleView[] = structuredClone((fixture.rules as unknown as AlertRules).rules);
rules.push({ ...(fixture.rules as unknown as AlertRules).logs_rule, id: "logs_1", name: "Errores de nginx", query: "level:>=error unit:nginx", threshold: 10, title: "Errores de nginx", meta: rules.find((r) => r.kind === "logs")?.meta ?? ((fixture.rules as unknown as AlertRules).rules[0].meta), active: 0 } as AlertRuleView);
const logsMeta = { kind: "logs", title: "Patrón en logs", help: "Cuenta las líneas nuevas que encuentra una búsqueda de Logs (misma sintaxis, por ejemplo level:>=error unit:nginx) y dispara si en la ventana hay más que el umbral. No cuenta las líneas de las alertas mismas.", source: "logs", unit: "líneas", threshold: true, min: 0, max: 1000000, hysteresis: "Se resuelve cuando la cantidad en la ventana vuelve a estar en el umbral o debajo." } as const;
rules[rules.length - 1].meta = { ...logsMeta };

function rulesDoc(): AlertRules {
  const n: Record<string, number> = {};
  for (const a of open) n[a.rule] = (n[a.rule] ?? 0) + 1;
  return { rules: rules.map((r) => ({ ...r, active: n[r.id] ?? 0 })), logs_rule: (fixture.rules as unknown as AlertRules).logs_rule, temp_warn: 80 };
}

const lastSend: Record<string, AlertChannel["last"]> = { ntfy: { ts: now - 40 * MIN, ok: true } };

function channels(st: SettingsDoc): AlertChannel[] {
  const v = (k: string) => st.values[k];
  const s = (k: string) => String(v(k) ?? "").trim();
  const sec = (k: string) => !!st.secrets[k];
  const defs: [AlertChannel["id"], string, string][] = [
    ["ha", "Home Assistant", ((v("alerts.ha.services") as string[]) ?? []).length ? "" : "falta al menos un servicio de notify"],
    ["ntfy", "ntfy", s("alerts.ntfy.url") ? "" : "falta la URL del topic"],
    ["webhook", "Webhook", s("alerts.webhook.url") ? "" : "falta la URL"],
    ["waha", "WhatsApp (WAHA)", !s("alerts.waha.url") ? "falta la URL de WAHA" : !s("alerts.waha.chat_id") ? "falta el chat" : ""],
    ["telegram", "Telegram", !sec("alerts.telegram.bot_token") ? "falta el token del bot" : !s("alerts.telegram.chat_id") ? "falta el chat id" : ""],
  ];
  return defs.map(([id, label, missing]) => {
    const from = Number(v(`alerts.${id}.quiet_from`) ?? 0);
    const to = Number(v(`alerts.${id}.quiet_to`) ?? 0);
    return {
      id,
      label,
      enabled: !!v(`alerts.${id}.enabled`),
      ...(missing ? { missing } : {}),
      min_severity: (v(`alerts.${id}.min_severity`) ?? "warn") as Severity,
      ...(from !== to ? { quiet: `${from}–${to} h` } : {}),
      quiet_crit: v(`alerts.${id}.quiet_crit`) !== false,
      last: lastSend[id] ?? null,
    };
  });
}

/** Valores de ejemplo de los canales (sin nada real). */
export function seedAlertSettings(st: SettingsDoc) {
  Object.assign(st.values, {
    "alerts.ntfy.enabled": true,
    "alerts.ntfy.url": "https://ntfy.sh/sentinel-ejemplo",
    "alerts.ha.enabled": true,
    "alerts.ha.services": ["mobile_app_telefono"],
    "alerts.ha.quiet_from": 0,
    "alerts.ha.quiet_to": 8,
    "alerts.base_url": "https://server.example.ts.net",
  });
}

type Res = { status: number; body: unknown };

/** Responde /api/alerts/...; null si no es de alertas. */
export function alertsHandle(method: string, p: string, q: URLSearchParams, body: unknown, st: SettingsDoc, changed: () => void): Res | null {
  if (!p.startsWith("/api/alerts/")) return null;
  if (p === "/api/alerts/active") return { status: 200, body: alertsActive() };
  if (p === "/api/alerts/history") {
    const all = [...open.map(view), ...history].sort((a, b) => b.id - a.id);
    const sev = q.get("severity") as Severity | null;
    const state = q.get("state");
    const rule = q.get("rule");
    const text = (q.get("q") ?? "").toLowerCase();
    const before = Number(q.get("before") ?? 0);
    const limit = Math.min(Number(q.get("limit") ?? 100), 500);
    const f = all.filter(
      (a) =>
        (!sev || rank[a.severity] >= rank[sev]) &&
        (!state || (state === "open" ? !a.ended : !!a.ended)) &&
        (!rule || a.rule === rule) &&
        (!text || (a.title + a.subject + a.text).toLowerCase().includes(text)) &&
        (!before || a.id < before),
    );
    const items = f.slice(0, limit);
    return { status: 200, body: { items, next: items.length === limit ? items[items.length - 1].id : null } };
  }
  if (p === "/api/alerts/rules" && method === "GET") return { status: 200, body: rulesDoc() };
  if (p === "/api/alerts/rules" && method === "PUT") {
    const list = body as AlertRule[];
    const errors: Record<string, string> = {};
    let n = Math.max(0, ...rules.filter((r) => r.id.startsWith("logs_")).map((r) => Number(r.id.slice(5)) || 0)) + 1;
    const out: AlertRuleView[] = [];
    for (const r of list) {
      const prev = rules.find((x) => x.id === r.id);
      const id = r.kind === "logs" && !r.id ? `logs_${n++}` : r.id;
      const meta = prev?.meta ?? { ...logsMeta };
      if (meta.threshold && (r.threshold < (meta.min ?? 0) || r.threshold > (meta.max ?? Infinity))) errors[`${id}.threshold`] = `tiene que estar entre ${meta.min} y ${meta.max}`;
      out.push({ ...r, id, title: r.kind === "logs" ? r.name || "Patrón en logs" : (prev?.title ?? r.id), meta, active: 0 });
    }
    if (Object.keys(errors).length) return { status: 400, body: { error: "Hay reglas con errores. No se guardó nada.", errors } };
    rules = out;
    return { status: 200, body: rulesDoc() };
  }
  let m = p.match(/^\/api\/alerts\/(\d+)\/(silence|ack)$/);
  if (m && method === "POST") {
    const a = open.find((x) => x.id === Number(m![1]));
    if (!a) return { status: 404, body: { error: "no hay una alerta abierta con ese id" } };
    const b = (body ?? {}) as { minutes?: number; until_resolved?: boolean; ack?: boolean };
    if (m[2] === "silence") {
      if (!b.minutes && !b.until_resolved) delete silences[a.key];
      else silences[a.key] = { until: Date.now() + (b.minutes ?? 0) * MIN, resolve: !!b.until_resolved };
    } else a.acked_at = b.ack === false ? undefined : Date.now();
    changed();
    return { status: 200, body: view(a) };
  }
  if (p === "/api/alerts/channels") return { status: 200, body: { channels: channels(st), base_url: String(st.values["alerts.base_url"] || "https://server.example.ts.net"), ha_services: ["mobile_app_telefono", "mobile_app_tablet", "persistent_notification"] } };
  m = p.match(/^\/api\/alerts\/test$/);
  if (m && method === "POST") {
    const id = (body as { channel?: string })?.channel ?? "";
    const c = channels(st).find((x) => x.id === id);
    if (!c) return { status: 400, body: { error: "canal desconocido" } };
    if (c.missing) return { status: 502, body: { error: c.missing } };
    lastSend[id] = { ts: Date.now(), ok: true, test: true };
    return { status: 200, body: { ok: true } };
  }
  return { status: 404, body: { error: `El mock no conoce ${method} ${p}` } };
}
