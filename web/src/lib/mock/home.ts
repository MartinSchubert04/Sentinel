// Mock de Hogar (/api/home/...): una casa inventada con cinco áreas, dispositivos genéricos,
// una integración de cámaras caída, baterías y un sensor fuera de rango. Las formas siguen a
// internal/home (ver lib/types.ts). Nada de esto es de una casa real.
import type { Field, HomeArea, HomeDevice, HomeEntity, HomeEntityDetail, HomeHistory, HomeStatus, HomeSummary, HomeChange, HomeRef } from "../types";

const MIN = 60_000;
const HOUR = 60 * MIN;
const now = () => Date.now();

export const homeSettingsSection = {
  id: "home",
  title: "Hogar",
  help: "Home Assistant leído por WebSocket, en vivo y solo para mirar: Sentinel no prende ni apaga nada. Alcanza con un usuario de HA sin permisos de administrador; si a ese usuario le falta permiso para algo, la sección Hogar lo avisa y sigue con el resto.",
  fields: [
    { key: "home.url", label: "URL de Home Assistant", type: "url", default: "http://127.0.0.1:8123", help: "Dirección de Home Assistant vista desde el equipo donde corre Sentinel. Si HA corre en Docker en el mismo server con la red del host, es http://127.0.0.1:8123. Sentinel abre ahí un WebSocket en /api/websocket. Al cambiarla se reconecta enseguida." },
    { key: "home.token", label: "Token de acceso", type: "secret", help: "Token de larga duración de un usuario de Home Assistant. Se crea en HA, en el perfil del usuario → Seguridad → Tokens de acceso de larga duración. Conviene un usuario propio para Sentinel y sin administrador: alcanza para leer estados, áreas, dispositivos e historia. Se guarda en secrets.json y no se vuelve a mostrar. Al cambiarlo se reconecta enseguida; borrarlo corta la conexión." },
    { key: "home.hide", label: "Ocultar", type: "list", default: ["button", "event", "scene", "script", "zone", "tts", "stt", "conversation", "wake_word", "notify", "tag", "todo", "image", "ai_task", "assist_satellite"], help: "Dominios (button, update...) o entidades (sensor.algo, con * como comodín: sensor.*_rssi) que no se muestran en Hogar ni cuentan en el resumen ni en \"Necesita atención\". Las entidades que HA ya tiene ocultas o deshabilitadas tampoco se muestran. Vale al instante." },
    { key: "home.track_classes", label: "Seguir por tipo", type: "list", default: ["temperature", "humidity", "power", "battery"], help: "Tipos de sensor (device_class de HA: temperature, humidity, power, battery, energy, illuminance...) cuyos valores Sentinel guarda por minuto y por hora en su propia base, sin pedírselos a HA. Solo cuentan los sensores con valor numérico. La historia de las demás entidades se le pide a HA cuando alguien la mira. Vale desde el próximo minuto." },
    { key: "home.track", label: "Seguir además", type: "list", default: [], help: "Entidades numéricas que también se siguen aunque su tipo no esté en \"Seguir por tipo\", por ejemplo sensor.heladera_temp o sensor.*_consumo (con * como comodín). Entre las dos listas se siguen 300 entidades como mucho. Vale desde el próximo minuto." },
    { key: "home.minute_days", label: "Días de detalle por minuto", type: "number", unit: "días", default: 7, min: 1, max: 90, help: "Cuántos días se guarda el valor minuto a minuto de las entidades seguidas; después quedan los promedios por hora, que se guardan hasta que el presupuesto de la base pida lugar. Bajarlo borra minutos viejos en la próxima limpieza (una vez por hora)." },
    { key: "home.battery_low", label: "Batería baja por debajo de", type: "number", unit: "%", default: 20, min: 1, max: 99, help: "Un sensor de batería (device_class battery, en %) por debajo de esto aparece en \"Necesita atención\" y cuenta como batería baja en el resumen. Los binary_sensor de batería cuentan cuando están en on. Vale al instante." },
    { key: "home.ranges", label: "Rangos normales", type: "list", default: ["temperature=0..40", "humidity=15..85"], help: "Un sensor fuera de su rango aparece en \"Necesita atención\". Cada renglón es <qué>=<mínimo>..<máximo>; <qué> es un device_class (temperature) o una entidad (sensor.heladera_temp, se puede usar *). Un lado puede quedar vacío: sensor.freezer_temp=..-12. La regla de una entidad gana sobre la de su tipo. Vale al instante." },
    { key: "home.stale_hours", label: "Sin actualizar después de", type: "number", unit: "h", default: 24, min: 1, max: 720, help: "Un sensor de temperatura o humedad que no cambió en este tiempo aparece como \"sin actualizar\": suele ser un sensor sin pila o fuera de alcance que HA no marca como no disponible. Se mira solo temperatura y humedad porque otros sensores pueden quedarse quietos días sin que nada ande mal." },
  ] as Field[],
};

const areas: HomeArea[] = [
  { id: "living", name: "Living", floor: "Planta baja", devices: 0, entities: 0 },
  { id: "cocina", name: "Cocina", floor: "Planta baja", devices: 0, entities: 0 },
  { id: "dormitorio", name: "Dormitorio", floor: "Planta alta", devices: 0, entities: 0 },
  { id: "lavadero", name: "Lavadero", floor: "Planta baja", devices: 0, entities: 0 },
  { id: "patio", name: "Patio", devices: 0, entities: 0 },
];

const devices: HomeDevice[] = [
  { id: "d_living_th", name: "Sensor living", manufacturer: "Espressif", model: "ESP32-C3", area_id: "living", integration: "esphome", entities: 0, unavailable: 0 },
  { id: "d_living_lamp", name: "Lámpara de pie", manufacturer: "Genérica", model: "Bulb E27", area_id: "living", integration: "zha", entities: 0, unavailable: 0 },
  { id: "d_tele", name: "Tele", manufacturer: "Genérica", model: "Smart TV", area_id: "living", integration: "cast", entities: 0, unavailable: 0 },
  { id: "d_heladera", name: "Heladera", manufacturer: "Genérica", model: "Sensor Zigbee", area_id: "cocina", integration: "zha", entities: 0, unavailable: 0 },
  { id: "d_cocina_luz", name: "Luz cocina", manufacturer: "Shelly", model: "Plus 1", area_id: "cocina", integration: "shelly", entities: 0, unavailable: 0 },
  { id: "d_dorm_th", name: "Sensor dormitorio", manufacturer: "Genérica", model: "TH Zigbee", area_id: "dormitorio", integration: "zha", entities: 0, unavailable: 0 },
  { id: "d_velador", name: "Velador", manufacturer: "Genérica", model: "Bulb E14", area_id: "dormitorio", integration: "zha", entities: 0, unavailable: 0 },
  { id: "d_lavarropas", name: "Enchufe lavarropas", manufacturer: "Shelly", model: "Plug S", area_id: "lavadero", integration: "shelly", entities: 0, unavailable: 0 },
  { id: "d_puerta", name: "Puerta patio", manufacturer: "Genérica", model: "Contacto Zigbee", area_id: "patio", integration: "zha", entities: 0, unavailable: 0 },
  { id: "d_cam_patio", name: "Cámara patio", manufacturer: "Genérica", model: "IPC", area_id: "patio", integration: "camaras_nvr", entities: 0, unavailable: 0 },
  { id: "d_cam_frente", name: "Cámara frente", manufacturer: "Genérica", model: "IPC", area_id: "patio", integration: "camaras_nvr", entities: 0, unavailable: 0 },
  { id: "d_router", name: "Router", manufacturer: "Genérica", model: "AX1800", integration: "router", entities: 0, unavailable: 0 },
  { id: "d_server", name: "Server", manufacturer: "Sentinel", model: "REST", integration: "rest", service: true, entities: 0, unavailable: 0 },
];

const names: Record<string, string> = {
  esphome: "ESPHome",
  zha: "Zigbee Home Automation",
  shelly: "Shelly",
  cast: "Google Cast",
  camaras_nvr: "Cámaras NVR",
  router: "Router",
  rest: "RESTful",
  sun: "Sol",
  met: "Pronóstico",
  mqtt: "MQTT",
  hue: "Hue",
};

type Seed = Partial<HomeEntity> & { id: string; name: string; state: string };
const ago = (m: number) => now() - m * MIN;

function ent(s: Seed): HomeEntity {
  const domain = s.id.split(".")[0];
  const n = Number(s.state);
  return {
    domain,
    last_changed: ago(Math.round(5 + Math.random() * 200)),
    last_updated: ago(Math.round(1 + Math.random() * 4)),
    ...(s.state !== "" && isFinite(n) && !["light", "switch", "binary_sensor"].includes(domain) ? { num: n } : {}),
    ...s,
  };
}

const ents: HomeEntity[] = [
  ent({ id: "sensor.living_temperatura", name: "Sensor living Temperatura", state: "22.4", unit: "°C", device_class: "temperature", state_class: "measurement", area_id: "living", device_id: "d_living_th", integration: "esphome", tracked: true }),
  ent({ id: "sensor.living_humedad", name: "Sensor living Humedad", state: "54", unit: "%", device_class: "humidity", state_class: "measurement", area_id: "living", device_id: "d_living_th", integration: "esphome", tracked: true }),
  ent({ id: "sensor.living_co2", name: "Sensor living CO2", state: "612", unit: "ppm", device_class: "carbon_dioxide", state_class: "measurement", area_id: "living", device_id: "d_living_th", integration: "esphome" }),
  ent({ id: "sensor.living_wifi", name: "Sensor living Señal Wi-Fi", state: "-61", unit: "dBm", device_class: "signal_strength", state_class: "measurement", category: "diagnostic", area_id: "living", device_id: "d_living_th", integration: "esphome" }),
  ent({ id: "sensor.living_uptime", name: "Sensor living Encendido hace", state: "3d 4h", category: "diagnostic", area_id: "living", device_id: "d_living_th", integration: "esphome" }),
  ent({ id: "light.lampara_de_pie", name: "Lámpara de pie", state: "on", area_id: "living", device_id: "d_living_lamp", integration: "zha" }),
  ent({ id: "media_player.tele", name: "Tele", state: "playing", area_id: "living", device_id: "d_tele", integration: "cast" }),
  ent({ id: "binary_sensor.living_movimiento", name: "Movimiento living", state: "off", device_class: "motion", area_id: "living", integration: "zha" }),
  ent({ id: "sensor.heladera_temp", name: "Heladera Temperatura", state: "9.2", unit: "°C", device_class: "temperature", state_class: "measurement", area_id: "cocina", device_id: "d_heladera", integration: "zha", tracked: true }),
  ent({ id: "sensor.heladera_bateria", name: "Heladera Batería", state: "12", unit: "%", device_class: "battery", state_class: "measurement", area_id: "cocina", device_id: "d_heladera", integration: "zha", category: "diagnostic", tracked: true }),
  ent({ id: "light.cocina", name: "Luz cocina", state: "off", area_id: "cocina", device_id: "d_cocina_luz", integration: "shelly" }),
  ent({ id: "sensor.cocina_luz_potencia", name: "Luz cocina Potencia", state: "0", unit: "W", device_class: "power", state_class: "measurement", area_id: "cocina", device_id: "d_cocina_luz", integration: "shelly", tracked: true }),
  ent({ id: "sensor.dormitorio_temperatura", name: "Sensor dormitorio Temperatura", state: "19.8", unit: "°C", device_class: "temperature", state_class: "measurement", area_id: "dormitorio", device_id: "d_dorm_th", integration: "zha", tracked: true, last_updated: ago(60 * 30), last_changed: ago(60 * 30) }),
  ent({ id: "sensor.dormitorio_humedad", name: "Sensor dormitorio Humedad", state: "61", unit: "%", device_class: "humidity", state_class: "measurement", area_id: "dormitorio", device_id: "d_dorm_th", integration: "zha", tracked: true }),
  ent({ id: "sensor.dormitorio_bateria", name: "Sensor dormitorio Batería", state: "8", unit: "%", device_class: "battery", state_class: "measurement", area_id: "dormitorio", device_id: "d_dorm_th", integration: "zha", category: "diagnostic", tracked: true }),
  ent({ id: "light.velador", name: "Velador", state: "off", area_id: "dormitorio", device_id: "d_velador", integration: "zha" }),
  ent({ id: "switch.lavarropas", name: "Enchufe lavarropas", state: "on", area_id: "lavadero", device_id: "d_lavarropas", integration: "shelly" }),
  ent({ id: "sensor.lavarropas_potencia", name: "Enchufe lavarropas Potencia", state: "2.1", unit: "W", device_class: "power", state_class: "measurement", area_id: "lavadero", device_id: "d_lavarropas", integration: "shelly", tracked: true }),
  ent({ id: "sensor.lavarropas_energia", name: "Enchufe lavarropas Energía", state: "41.37", unit: "kWh", device_class: "energy", state_class: "total_increasing", area_id: "lavadero", device_id: "d_lavarropas", integration: "shelly" }),
  ent({ id: "binary_sensor.puerta_patio", name: "Puerta patio", state: "off", device_class: "door", area_id: "patio", device_id: "d_puerta", integration: "zha" }),
  ent({ id: "sensor.puerta_patio_bateria", name: "Puerta patio Batería", state: "77", unit: "%", device_class: "battery", state_class: "measurement", area_id: "patio", device_id: "d_puerta", integration: "zha", category: "diagnostic", tracked: true }),
  ent({ id: "camera.patio", name: "Cámara patio", state: "unavailable", area_id: "patio", device_id: "d_cam_patio", integration: "camaras_nvr", last_changed: ago(60 * 24 * 19) }),
  ent({ id: "binary_sensor.patio_persona", name: "Cámara patio Persona", state: "unavailable", device_class: "occupancy", area_id: "patio", device_id: "d_cam_patio", integration: "camaras_nvr", last_changed: ago(60 * 24 * 19) }),
  ent({ id: "sensor.patio_fps", name: "Cámara patio FPS", state: "unavailable", unit: "fps", area_id: "patio", device_id: "d_cam_patio", integration: "camaras_nvr", category: "diagnostic", last_changed: ago(60 * 24 * 19) }),
  ent({ id: "camera.frente", name: "Cámara frente", state: "unavailable", area_id: "patio", device_id: "d_cam_frente", integration: "camaras_nvr", last_changed: ago(60 * 24 * 19) }),
  ent({ id: "binary_sensor.frente_persona", name: "Cámara frente Persona", state: "unavailable", device_class: "occupancy", area_id: "patio", device_id: "d_cam_frente", integration: "camaras_nvr", last_changed: ago(60 * 24 * 19) }),
  ent({ id: "sensor.router_bajada", name: "Router Bajada", state: "3.42", unit: "MB/s", device_class: "data_rate", state_class: "measurement", device_id: "d_router", integration: "router" }),
  ent({ id: "sensor.router_clientes", name: "Router Clientes", state: "23", state_class: "measurement", device_id: "d_router", integration: "router" }),
  ent({ id: "binary_sensor.router_wan", name: "Router WAN", state: "on", device_class: "connectivity", device_id: "d_router", integration: "router" }),
  ent({ id: "sensor.router_firmware", name: "Router Firmware", state: "unknown", device_id: "d_router", integration: "router", category: "diagnostic" }),
  ent({ id: "sensor.server_potencia", name: "Server Potencia", state: "48.3", unit: "W", device_class: "power", state_class: "measurement", device_id: "d_server", integration: "rest", tracked: true }),
  ent({ id: "sensor.server_cpu", name: "Server CPU", state: "7.2", unit: "%", state_class: "measurement", device_id: "d_server", integration: "rest" }),
  ent({ id: "sun.sun", name: "Sol", state: "above_horizon", integration: "sun" }),
  ent({ id: "weather.casa", name: "Pronóstico casa", state: "partlycloudy", integration: "met" }),
  ent({ id: "person.persona_1", name: "Persona 1", state: "home", integration: "person" }),
  ent({ id: "automation.luces_al_atardecer", name: "Luces al atardecer", state: "on", integration: "automation" }),
];

const attrsOf = (e: HomeEntity): Record<string, unknown> => ({
  friendly_name: e.name,
  ...(e.unit ? { unit_of_measurement: e.unit } : {}),
  ...(e.device_class ? { device_class: e.device_class } : {}),
  ...(e.state_class ? { state_class: e.state_class } : {}),
  ...(e.domain === "light" ? { brightness: 180, color_mode: "brightness", supported_color_modes: ["brightness"] } : {}),
  ...(e.state === "unavailable" ? { restored: true, supported_features: 0 } : {}),
});

const recent: HomeChange[] = [
  { id: "binary_sensor.puerta_patio", name: "Puerta patio", state: "off", from: "on", ts: ago(12) },
  { id: "light.lampara_de_pie", name: "Lámpara de pie", state: "on", from: "off", ts: ago(34) },
  { id: "media_player.tele", name: "Tele", state: "playing", from: "idle", ts: ago(51) },
];

let tickN = 0;
/** Mueve los sensores un poco y a veces prende o apaga algo; devuelve lo que cambió. */
export function homeTick(): HomeEntity[] {
  tickN++;
  const changed: HomeEntity[] = [];
  const set = (id: string, state: string) => {
    const e = ents.find((x) => x.id === id)!;
    const t = now();
    if (e.state !== state) e.last_changed = t;
    e.last_updated = t;
    const prev = e.state;
    e.state = state;
    const n = Number(state);
    if (e.num != null) e.num = n;
    if (prev !== state && !["sensor"].includes(e.domain)) {
      recent.unshift({ id, name: e.name, state, from: prev, ts: t });
      recent.length = Math.min(recent.length, 10);
    }
    changed.push({ ...e });
  };
  const jit = (id: string, d: number, dec = 1) => {
    const e = ents.find((x) => x.id === id)!;
    set(id, ((e.num ?? 0) + (Math.random() - 0.5) * d).toFixed(dec));
  };
  jit("sensor.living_temperatura", 0.2);
  jit("sensor.living_co2", 20, 0);
  jit("sensor.server_potencia", 4);
  jit("sensor.router_bajada", 1.2, 2);
  if (tickN % 3 === 0) jit("sensor.living_humedad", 1, 0);
  if (tickN % 6 === 0) set("binary_sensor.living_movimiento", Math.random() < 0.5 ? "on" : "off");
  if (tickN % 9 === 0) set("binary_sensor.puerta_patio", ents.find((x) => x.id === "binary_sensor.puerta_patio")!.state === "on" ? "off" : "on");
  return changed;
}

export const homeEntity = (id: string) => {
  const e = ents.find((x) => x.id === id);
  return e ? { ...e, attributes: attrsOf(e) } : null;
};

function status(): HomeStatus {
  return {
    configured: true,
    state: "connected",
    url: "http://127.0.0.1:8123",
    ha_version: "2026.11.2",
    location: "Casa",
    user: { name: "sentinel", is_admin: false, is_owner: false },
    since: now() - 3 * HOUR,
    last_data: now(),
    mode: "subscribe_entities",
    missing: [],
    caps: { areas: true, devices: true, registry: true, integrations: true, history: true },
    entities: ents.length,
    tracked: ents.filter((e) => e.tracked).length,
  };
}

function devicesWithCounts(): HomeDevice[] {
  return devices.map((d) => {
    const es = ents.filter((e) => e.device_id === d.id);
    return { ...d, entities: es.length, unavailable: es.filter((e) => e.state === "unavailable").length };
  });
}

function areasWithCounts(): HomeArea[] {
  return areas.map((a) => {
    const es = ents.filter((e) => e.area_id === a.id);
    return { ...a, entities: es.length, devices: new Set(es.map((e) => e.device_id).filter(Boolean)).size };
  });
}

const ref = (e: HomeEntity, rule?: string): HomeRef => ({
  id: e.id,
  name: e.name,
  state: e.state,
  ...(e.num != null ? { num: e.num } : {}),
  ...(e.unit ? { unit: e.unit } : {}),
  area_id: e.area_id,
  device: devices.find((d) => d.id === e.device_id)?.name,
  last_changed: e.last_changed,
  last_updated: e.last_updated,
  ...(rule ? { rule } : {}),
});

function summary(): HomeSummary {
  const groups = new Map<string, HomeEntity[]>();
  for (const e of ents) {
    if (e.state !== "unavailable" && !(e.state === "unknown" && !e.category)) continue;
    const k = e.integration ?? "";
    if (!groups.has(k)) groups.set(k, []);
    groups.get(k)!.push(e);
  }
  const lights = ents.filter((e) => e.domain === "light");
  const integrations: Record<string, string> = {};
  for (const e of ents) if (e.integration) integrations[e.integration] = names[e.integration] ?? e.integration;
  return {
    status: status(),
    entities: ents.length,
    hidden: 14,
    devices: devices.length,
    areas: areas.length,
    lights: lights.length,
    lights_on: lights.filter((e) => e.state === "on").map((e) => ref(e)),
    low_battery: ents.filter((e) => e.device_class === "battery" && (e.num ?? 100) < 20).map((e) => ref(e)),
    out_of_range: ents.filter((e) => e.id === "sensor.heladera_temp").map((e) => ref(e, "sensor.heladera_temp=0..8")),
    stale: ents.filter((e) => e.id === "sensor.dormitorio_temperatura").map((e) => ref(e)),
    problems: [],
    unavailable: [...groups.entries()].map(([k, es]) => ({
      domain: k,
      name: names[k] ?? k,
      unavailable: es.filter((e) => e.state === "unavailable").length,
      unknown: es.filter((e) => e.state === "unknown").length,
      total: ents.filter((e) => e.integration === k).length,
      entities: es.map((e) => ref(e)),
      since: Math.min(...es.map((e) => e.last_changed)),
    })),
    unavailable_count: ents.filter((e) => e.state === "unavailable").length,
    // Una integración con varias config entries caídas y además sus entidades sin dato: en
    // "Necesita atención" tiene que salir un solo renglón.
    integrations_failed: [
      { domain: "camaras_nvr", name: "Cámaras NVR", title: "NVR", state: "setup_retry", reason: "No se pudo conectar con 192.0.2.40" },
      { domain: "camaras_nvr", name: "Cámaras NVR", title: "Cámara patio", state: "setup_retry", reason: "No se pudo conectar con 192.0.2.41" },
      { domain: "camaras_nvr", name: "Cámaras NVR", title: "Cámara frente", state: "setup_retry", reason: "No se pudo conectar con 192.0.2.42" },
    ],
    last_event: recent[0] ?? null,
    recent: recent.slice(0, 10),
    battery_low: 20,
    stale_hours: 24,
    integrations,
  };
}

function history(e: HomeEntity, range: "24h" | "7d"): HomeHistory {
  const span = range === "24h" ? 24 * HOUR : 7 * 24 * HOUR;
  const step = range === "24h" ? 300 : 3600;
  const end = now();
  const start = end - span;
  if (e.state === "unavailable") return { range, source: "ha", step, numeric: e.num != null, points: [], states: [{ t: start, s: "unavailable" }] };
  if (e.num != null) {
    const base = e.num;
    const amp = e.device_class === "temperature" ? 2.5 : e.device_class === "humidity" ? 6 : e.device_class === "battery" ? 0.6 : Math.max(Math.abs(base) * 0.3, 1);
    const points = [];
    for (let t = Math.ceil(start / (step * 1000)) * step * 1000; t < end; t += step * 1000) {
      const h = new Date(t).getHours() + new Date(t).getMinutes() / 60;
      // hueco de 40 minutos hace 9 horas: así se ve que los huecos no se inventan
      if (range === "24h" && t > end - 9 * HOUR && t < end - 9 * HOUR + 40 * MIN) continue;
      const v = base + amp * Math.sin(((h - 9) / 24) * 2 * Math.PI) + (Math.random() - 0.5) * amp * 0.2;
      points.push({ t, v: Math.round(v * 100) / 100, lo: Math.round((v - amp * 0.08) * 100) / 100, hi: Math.round((v + amp * 0.08) * 100) / 100 });
    }
    return { range, source: e.tracked ? "sentinel" : "ha", step, numeric: true, points, states: [] };
  }
  const states: { t: number; s: string }[] = [];
  let t = start;
  let on = false;
  while (t < end) {
    states.push({ t, s: on ? (e.domain === "media_player" ? "playing" : "on") : e.domain === "media_player" ? "off" : "off" });
    t += (on ? 0.6 + Math.random() * 1.5 : 1 + Math.random() * 4) * HOUR * (range === "7d" ? 2 : 1);
    on = !on;
  }
  return { range, source: "ha", step, numeric: false, points: [], states };
}

/** Atiende /api/home/...; null si la ruta no es de Hogar. */
export function homeHandle(p: string, q: URLSearchParams): { status: number; body: unknown } | null {
  if (!p.startsWith("/api/home/")) return null;
  if (p === "/api/home/status") return { status: 200, body: status() };
  if (p === "/api/home/areas") return { status: 200, body: areasWithCounts() };
  if (p === "/api/home/devices") return { status: 200, body: devicesWithCounts() };
  if (p === "/api/home/summary") return { status: 200, body: summary() };
  if (p === "/api/home/entities") {
    const area = q.get("area") ?? "";
    const domain = q.get("domain") ?? "";
    const text = (q.get("q") ?? "").toLowerCase();
    return {
      status: 200,
      body: ents.filter((e) => (!area || (area === "-" ? !e.area_id : e.area_id === area)) && (!domain || e.domain === domain) && (!text || `${e.id} ${e.name}`.toLowerCase().includes(text))),
    };
  }
  const m = p.match(/^\/api\/home\/entity\/([^/]+)$/);
  if (m) {
    const id = decodeURIComponent(m[1]);
    const e = ents.find((x) => x.id === id);
    if (!e) return { status: 404, body: { error: "Home Assistant no tiene ninguna entidad con ese id." } };
    const range = (q.get("range") ?? "24h") as "24h" | "7d";
    if (range !== "24h" && range !== "7d") return { status: 400, body: { error: "Rango inválido (24h o 7d)." } };
    const dev = devicesWithCounts().find((d) => d.id === e.device_id) ?? null;
    const area = areasWithCounts().find((a) => a.id === e.area_id) ?? null;
    const body: HomeEntityDetail = { entity: { ...e, attributes: attrsOf(e) }, device: dev, area, history: history(e, range) };
    return { status: 200, body };
  }
  return { status: 404, body: { error: "no existe" } };
}
