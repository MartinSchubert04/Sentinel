// Lee los colores del tema (variables CSS) para dibujar en canvas (uPlot).
export function cssVar(name: string): string {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

/** Series categóricas en orden fijo: el color sigue a la entidad, nunca al rango. */
export const SERIES = ["--s1", "--s2", "--s3", "--s4", "--s5", "--s6", "--s7"];
export const seriesVar = (i: number) => (i < SERIES.length ? `var(${SERIES[i]})` : "var(--s-other)");
export const seriesColor = (i: number) => cssVar(i < SERIES.length ? SERIES[i] : "--s-other");

export function alpha(hex: string, a: number): string {
  const h = hex.replace("#", "");
  const n = parseInt(h.length === 3 ? h.replace(/./g, "$&$&") : h, 16);
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${a})`;
}
