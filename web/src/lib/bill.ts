// Ayudas para el formulario de facturas: una factura vacía y las sumas que el backend usa
// para validar (internal/billing/model.go), para avisar mientras se edita.
import type { Bill } from "./types";

export function blankBill(): Bill {
  return {
    provider: "",
    from: "",
    to: "",
    days: 0,
    kwh: 0,
    fixed: { amount: 0, divisor: 30.5, tramos: [] },
    variable: [
      { subsidized: true, kwh: 0, price_kwh: 0, days: 0 },
      { subsidized: false, kwh: 0, price_kwh: 0, days: 0 },
    ],
    variable_subsidized: 0,
    variable_unsubsidized: 0,
    bonuses: [],
    other_concepts: 0,
    electric_total: 0,
    taxes: [{ name: "IVA", pct: 21, amount: 0 }],
    taxes_total: 0,
    adjustments: [],
    adjustments_total: 0,
    previous_balance: 0,
    subtotal: 0,
    public_lighting: 0,
    subsidy_informed: 0,
    total: 0,
    due_dates: [],
  };
}

/** Días entre dos fechas AAAA-MM-DD, como los cuenta el backend (hasta − desde). */
export function daysBetween(a: string, z: string): number {
  if (!a || !z) return 0;
  const [y1, m1, d1] = a.split("-").map(Number);
  const [y2, m2, d2] = z.split("-").map(Number);
  return Math.round((Date.UTC(y2, m2 - 1, d2) - Date.UTC(y1, m1 - 1, d1)) / 86_400_000);
}

const n = (v: number | null | undefined) => (typeof v === "number" && isFinite(v) ? v : 0);
const sum = <T>(l: T[], f: (x: T) => number) => l.reduce((a, x) => a + n(f(x)), 0);

/** Tolerancia del redondeo de la factura (la misma que `near` en Go). */
export function near(a: number, b: number): boolean {
  return Math.abs(a - b) <= Math.max(0.05, 0.0005 * Math.max(Math.abs(a), Math.abs(b)));
}

export function billSums(b: Bill) {
  const fixedTramos = b.fixed.divisor > 0 ? sum(b.fixed.tramos, (t) => t.days * t.price_month) / b.fixed.divisor : 0;
  const varSub = sum(b.variable.filter((t) => t.subsidized), (t) => t.kwh * t.price_kwh);
  const varUns = sum(b.variable.filter((t) => !t.subsidized), (t) => t.kwh * t.price_kwh);
  const varKwh = sum(b.variable, (t) => t.kwh);
  const electric = n(b.fixed.amount) + n(b.variable_subsidized) + n(b.variable_unsubsidized) + sum(b.bonuses, (i) => i.amount) + n(b.other_concepts);
  const taxes = sum(b.taxes, (t) => t.amount);
  const adjustments = sum(b.adjustments, (i) => i.amount);
  const subtotal = n(b.subtotal) || n(b.electric_total) + n(b.taxes_total) + n(b.adjustments_total) + n(b.previous_balance);
  const total = subtotal + n(b.public_lighting);
  return { fixedTramos, varSub, varUns, varKwh, electric, taxes, adjustments, subtotal, total };
}
