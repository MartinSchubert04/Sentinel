// Animaciones: cortas (<= 200 ms) y en 0 con "reducir movimiento" del sistema.
import { cubicOut } from "svelte/easing";
import { fade, fly, scale } from "svelte/transition";

const reduce = () => typeof matchMedia !== "undefined" && matchMedia("(prefers-reduced-motion: reduce)").matches;
const ms = (n: number) => (reduce() ? 0 : n);

/** Entrada de una vista: sube 4 px y aparece. */
export const rise = (node: Element) => fly(node, { y: 4, duration: ms(160), easing: cubicOut });
/** Cajón lateral. */
export const slideIn = (node: Element) => fly(node, { x: 24, duration: ms(180), easing: cubicOut });
export const slideOut = (node: Element) => fly(node, { x: 16, duration: ms(120), easing: cubicOut });
/** Diálogos y desplegables. */
export const pop = (node: Element) => scale(node, { start: 0.97, duration: ms(120), easing: cubicOut });
export const fadeQuick = (node: Element) => fade(node, { duration: ms(120) });
