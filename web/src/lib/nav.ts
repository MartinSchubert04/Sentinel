// Secciones de la sidebar y de la paleta (Ctrl+K). Cada una aparece si el server tiene su
// módulo (/api/core/info → modules).
import { LayoutDashboard, Zap, Server, LayoutGrid, House, Network, ScrollText, Bell, Settings, ReceiptText } from "@lucide/svelte";
import type { Component } from "svelte";

export interface NavItem {
  id: string;
  label: string;
  icon: Component<{ size?: number; strokeWidth?: number }>;
  /** Partes de la ruta (#/energia/facturas). */
  path: string[];
  module?: string;
  parent?: string;
}

export const NAV: NavItem[] = [
  { id: "resumen", label: "Resumen", icon: LayoutDashboard, path: [] },
  { id: "energia", label: "Energía", icon: Zap, path: ["energia"], module: "power" },
  { id: "facturas", label: "Facturas", icon: ReceiptText, path: ["energia", "facturas"], module: "billing", parent: "energia" },
  { id: "equipos", label: "Equipos", icon: Server, path: ["equipos"], module: "hosts" },
  { id: "hogar", label: "Hogar", icon: House, path: ["hogar"], module: "home" },
  { id: "apps", label: "Apps", icon: LayoutGrid, path: ["apps"], module: "apps" },
  { id: "red", label: "Red", icon: Network, path: ["red"], module: "netmap" },
  { id: "logs", label: "Logs", icon: ScrollText, path: ["logs"], module: "logs" },
  { id: "alertas", label: "Alertas", icon: Bell, path: ["alertas"], module: "alerts" },
];

export const SETTINGS: NavItem = { id: "settings", label: "Settings", icon: Settings, path: ["settings"] };

/** Pestañas de Settings: los módulos con secciones del backend más los paneles propios. */
export const SETTINGS_TABS: { id: string; label: string; module?: string }[] = [
  { id: "core", label: "General" },
  { id: "power", label: "Energía", module: "power" },
  { id: "billing", label: "Facturas", module: "billing" },
  { id: "hosts", label: "Equipos", module: "hosts" },
  { id: "home", label: "Hogar", module: "home" },
  { id: "apps", label: "Apps", module: "apps" },
  { id: "netmap", label: "Red", module: "netmap" },
  { id: "logs", label: "Logs", module: "logs" },
  { id: "alerts", label: "Alertas", module: "alerts" },
  { id: "apariencia", label: "Apariencia" },
  { id: "datos", label: "Datos" },
];
