// Hogar: íconos por dominio y device_class, nombres de los dominios y cómo se muestra el
// valor de una entidad de Home Assistant.
import {
  Activity,
  AirVent,
  AppWindow,
  BatteryFull,
  BatteryLow,
  BatteryMedium,
  Blinds,
  Calendar,
  Camera,
  Circle,
  CircleDot,
  Clock,
  Cloud,
  CloudSun,
  Cpu,
  DoorClosed,
  DoorOpen,
  Download,
  Droplet,
  Droplets,
  Fan,
  Flame,
  Footprints,
  Gauge,
  Hash,
  Lightbulb,
  LightbulbOff,
  List,
  Lock,
  LockOpen,
  MapPin,
  Plug,
  Power,
  RadioTower,
  Signal,
  SlidersHorizontal,
  Sun,
  Thermometer,
  Timer,
  ToggleLeft,
  ToggleRight,
  TriangleAlert,
  Tv,
  User,
  Volume2,
  Wifi,
  WifiOff,
  Wind,
  Workflow,
  Zap,
} from "@lucide/svelte";
import type { Component } from "svelte";
import type { HomeEntity } from "./types";
import { fixed, num } from "./format";
import { tr, locale } from "./i18n";

type Icon = Component<{ size?: number; strokeWidth?: number }>;

const BY_CLASS: Record<string, Icon> = {
  temperature: Thermometer,
  humidity: Droplets,
  moisture: Droplet,
  power: Zap,
  energy: Zap,
  current: Zap,
  voltage: Zap,
  apparent_power: Zap,
  power_factor: Gauge,
  illuminance: Sun,
  pressure: Gauge,
  atmospheric_pressure: Gauge,
  signal_strength: Signal,
  connectivity: Wifi,
  co2: Wind,
  carbon_dioxide: Wind,
  pm25: Wind,
  pm10: Wind,
  volatile_organic_compounds: Wind,
  smoke: Flame,
  gas: Flame,
  heat: Flame,
  motion: Footprints,
  occupancy: Footprints,
  presence: Footprints,
  door: DoorClosed,
  garage_door: DoorClosed,
  window: AppWindow,
  opening: DoorClosed,
  problem: TriangleAlert,
  safety: TriangleAlert,
  plug: Plug,
  outlet: Plug,
  power_outage: Power,
  running: Activity,
  timestamp: Clock,
  date: Calendar,
  duration: Timer,
  data_rate: Activity,
  data_size: Cpu,
  wind_speed: Wind,
  speed: Gauge,
  sound_pressure: Volume2,
  update: Download,
};

const BY_DOMAIN: Record<string, Icon> = {
  light: Lightbulb,
  switch: ToggleRight,
  input_boolean: ToggleRight,
  sensor: Gauge,
  binary_sensor: CircleDot,
  climate: AirVent,
  water_heater: Thermometer,
  fan: Fan,
  cover: Blinds,
  lock: Lock,
  media_player: Tv,
  camera: Camera,
  person: User,
  device_tracker: MapPin,
  sun: Sun,
  weather: CloudSun,
  update: Download,
  automation: Workflow,
  number: Hash,
  input_number: Hash,
  counter: Hash,
  select: List,
  input_select: List,
  input_text: SlidersHorizontal,
  input_datetime: Calendar,
  timer: Timer,
  siren: RadioTower,
  remote: RadioTower,
  vacuum: Circle,
  alarm_control_panel: Lock,
  calendar: Calendar,
  cloud: Cloud,
};

/** Ícono de una entidad según su estado, su device_class y su dominio. */
export function entityIcon(e: Pick<HomeEntity, "domain" | "device_class" | "state" | "num">): Icon {
  const dc = e.device_class ?? "";
  if (e.domain === "light") return e.state === "on" ? Lightbulb : LightbulbOff;
  if (e.domain === "switch" || e.domain === "input_boolean") return e.state === "on" ? ToggleRight : ToggleLeft;
  if (e.domain === "lock") return e.state === "unlocked" || e.state === "open" ? LockOpen : Lock;
  if (dc === "battery") {
    if (e.domain === "binary_sensor") return e.state === "on" ? BatteryLow : BatteryFull;
    if (e.num != null) return e.num < 20 ? BatteryLow : e.num < 60 ? BatteryMedium : BatteryFull;
    return BatteryMedium;
  }
  if (dc === "connectivity" && e.state === "off") return WifiOff;
  if ((dc === "door" || dc === "garage_door" || dc === "opening") && e.state === "on") return DoorOpen;
  return BY_CLASS[dc] ?? BY_DOMAIN[e.domain] ?? Circle;
}

const DOMAIN_LABEL: Record<string, string> = {
  light: tr("Luces"),
  switch: tr("Interruptores"),
  sensor: tr("Sensores"),
  binary_sensor: tr("Sensores binarios"),
  climate: tr("Clima"),
  fan: tr("Ventiladores"),
  cover: tr("Persianas y portones"),
  lock: tr("Cerraduras"),
  media_player: tr("Reproductores"),
  camera: tr("Cámaras"),
  person: tr("Personas"),
  device_tracker: tr("Ubicación de dispositivos"),
  sun: tr("Sol"),
  weather: tr("Pronóstico"),
  update: tr("Actualizaciones"),
  automation: tr("Automatizaciones"),
  number: tr("Números"),
  select: tr("Opciones"),
  input_boolean: tr("Ayudantes sí/no"),
  input_number: tr("Ayudantes numéricos"),
  input_select: tr("Ayudantes de opciones"),
  input_text: tr("Ayudantes de texto"),
  input_datetime: tr("Ayudantes de fecha"),
  counter: tr("Contadores"),
  timer: tr("Temporizadores"),
  siren: tr("Sirenas"),
  vacuum: tr("Aspiradoras"),
  water_heater: tr("Termotanques"),
  alarm_control_panel: tr("Alarmas"),
  remote: tr("Controles remotos"),
  calendar: tr("Calendarios"),
};

export const domainLabel = (d: string) => DOMAIN_LABEL[d] ?? d;

/** Estados de HA en castellano (los que no están se muestran tal cual). */
const STATE_LABEL: Record<string, string> = {
  on: tr("Prendido"),
  off: tr("Apagado"),
  unavailable: tr("No disponible"),
  unknown: tr("Sin dato"),
  home: tr("En casa"),
  not_home: tr("Afuera"),
  open: tr("Abierto"),
  closed: tr("Cerrado"),
  opening: tr("Abriendo"),
  closing: tr("Cerrando"),
  locked: tr("Cerrada"),
  unlocked: tr("Abierta"),
  playing: tr("Reproduciendo"),
  paused: tr("En pausa"),
  idle: tr("Sin uso"),
  standby: tr("En espera"),
  heat: tr("Calefacción"),
  cool: tr("Frío"),
  heat_cool: tr("Automático"),
  auto: tr("Automático"),
  dry: tr("Seco"),
  fan_only: tr("Solo ventilador"),
  above_horizon: tr("De día"),
  below_horizon: tr("De noche"),
  cleaning: tr("Limpiando"),
  docked: tr("En la base"),
  returning: tr("Volviendo"),
  armed_home: tr("Armada (en casa)"),
  armed_away: tr("Armada (afuera)"),
  armed_night: tr("Armada (noche)"),
  disarmed: tr("Desarmada"),
  triggered: tr("Disparada"),
  // pronóstico (weather)
  "clear-night": tr("Despejado"),
  cloudy: tr("Nublado"),
  exceptional: tr("Excepcional"),
  fog: tr("Niebla"),
  hail: tr("Granizo"),
  lightning: tr("Tormenta eléctrica"),
  "lightning-rainy": tr("Tormenta"),
  partlycloudy: tr("Parcialmente nublado"),
  pouring: tr("Lluvia fuerte"),
  rainy: tr("Lluvia"),
  snowy: tr("Nieve"),
  "snowy-rainy": tr("Aguanieve"),
  sunny: tr("Soleado"),
  windy: tr("Viento"),
  "windy-variant": tr("Viento y nubes"),
};

/** Palabras para binary_sensor según su tipo (on/off). */
const BINARY: Record<string, [string, string]> = {
  door: [tr("Abierta"), tr("Cerrada")],
  garage_door: [tr("Abierto"), tr("Cerrado")],
  window: [tr("Abierta"), tr("Cerrada")],
  opening: [tr("Abierto"), tr("Cerrado")],
  motion: [tr("Movimiento"), tr("Sin movimiento")],
  occupancy: [tr("Ocupado"), tr("Libre")],
  presence: [tr("Presente"), tr("Ausente")],
  moisture: [tr("Mojado"), tr("Seco")],
  smoke: [tr("Humo"), tr("Sin humo")],
  gas: ["Gas", tr("Sin gas")],
  problem: [tr("Problema"), tr("Bien")],
  safety: [tr("Inseguro"), tr("Seguro")],
  battery: [tr("Batería baja"), tr("Batería bien")],
  connectivity: [tr("Conectado"), tr("Desconectado")],
  plug: [tr("Enchufado"), tr("Desenchufado")],
  power: [tr("Con energía"), tr("Sin energía")],
  running: [tr("Andando"), tr("Parado")],
  update: [tr("Hay actualización"), tr("Al día")],
  lock: [tr("Abierta"), tr("Cerrada")],
};

export function stateLabel(e: Pick<HomeEntity, "domain" | "device_class" | "state">): string {
  if (e.domain === "binary_sensor" && (e.state === "on" || e.state === "off")) {
    const w = BINARY[e.device_class ?? ""];
    if (w) return e.state === "on" ? w[0] : w[1];
  }
  if (e.domain === "update" && (e.state === "on" || e.state === "off")) return e.state === "on" ? tr("Hay actualización") : tr("Al día");
  return STATE_LABEL[e.state] ?? e.state;
}

export const noData = (s: string) => s === "unavailable" || s === "unknown";

/** Valor para mostrar: número con el formato del idioma y unidad aparte, o el estado en palabras. */
const ISO_TS = /^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}/;
const tsShort = new Intl.DateTimeFormat(locale, { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const tsShortY = new Intl.DateTimeFormat(locale, { day: "2-digit", month: "2-digit", year: "2-digit", hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

export function entityValue(e: Pick<HomeEntity, "domain" | "device_class" | "state" | "num" | "unit">): { v: string; u: string } {
  if (e.num != null && !noData(e.state)) {
    const a = Math.abs(e.num);
    const v = Number.isInteger(e.num) ? num(e.num) : a >= 100 ? num(e.num) : a >= 10 ? fixed(e.num, 1) : num(e.num, 2);
    return { v, u: e.unit ?? "" };
  }
  // Fechas: las de device_class timestamp y los estados que son una fecha ISO sin device_class.
  // Cortas, para la columna del valor: "11/12 00:47", con el año solo si no es este.
  if ((e.device_class === "timestamp" || ISO_TS.test(e.state)) && !noData(e.state)) {
    const t = Date.parse(e.state);
    if (!isNaN(t)) {
      const f = new Date(t).getFullYear() === new Date().getFullYear() ? tsShort : tsShortY;
      return { v: f.format(t).replace(",", ""), u: "" };
    }
  }
  return { v: stateLabel(e), u: "" };
}

/** Saca el nombre del dispositivo del principio del nombre de la entidad ("Sensor living Temperatura" → "Temperatura"). */
export function shortName(name: string, device?: string): string {
  if (!device) return name;
  const n = name.trim();
  if (n.toLowerCase().startsWith(device.toLowerCase())) {
    const rest = n.slice(device.length).replace(/^[\s:·-]+/, "");
    if (rest) return rest.charAt(0).toUpperCase() + rest.slice(1);
  }
  return n;
}

/** Estados que se pintan en el acento en la franja de historia (prendido, abierto, en casa...). */
export const activeState = (s: string) => ["on", "open", "unlocked", "home", "playing", "heat", "cool", "heat_cool", "auto", "cleaning", "triggered"].includes(s);
