// Reloj compartido: "hace 2 min" y la hora de la statusline se recalculan cada segundo
// con un solo timer para toda la UI.
export const tick = $state({ now: Date.now() });
setInterval(() => (tick.now = Date.now()), 1000);
