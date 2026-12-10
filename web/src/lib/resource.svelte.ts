// Carga de datos de una vista: estado de carga, error y recarga. Lo reactivo que lea el
// fetcher antes de su primer await (por ejemplo el rango elegido) dispara una recarga al
// cambiar. Mientras recarga se siguen viendo los datos anteriores: el skeleton es solo
// para la primera carga. Con `every`, se refresca solo cada tantos ms.
import { untrack } from "svelte";
import { errText } from "./api";

export interface Resource<T> {
  readonly data: T | null;
  readonly error: string;
  /** Primera carga (sin datos todavía). */
  readonly loading: boolean;
  /** Recargando con datos viejos en pantalla. */
  readonly busy: boolean;
  /** Cuándo llegó el último dato bueno (ms). */
  readonly at: number;
  reload: () => void;
  set: (v: T) => void;
}

export function resource<T>(fetcher: () => Promise<T>, opts: { every?: number } = {}): Resource<T> {
  const s = $state({ data: null as T | null, error: "", busy: false, at: 0, first: true });
  let seq = 0;
  let current: () => Promise<T> = fetcher;

  async function run(p: Promise<T>) {
    const my = ++seq;
    s.busy = true;
    try {
      const d = await p;
      if (my !== seq) return;
      s.data = d;
      s.error = "";
      s.at = Date.now();
    } catch (e) {
      if (my !== seq) return;
      s.error = errText(e);
    } finally {
      if (my === seq) {
        s.busy = false;
        s.first = false;
      }
    }
  }

  $effect(() => {
    // Lo que se lea acá de forma sincrónica queda como dependencia.
    const p = fetcher();
    untrack(() => run(p));
  });

  if (opts.every) {
    const every = opts.every;
    $effect(() => {
      const t = setInterval(() => !document.hidden && run(current()), every);
      // Una pestaña en segundo plano no refresca: al volver, si el dato quedó viejo, se pide ya.
      const vis = () => !document.hidden && Date.now() - s.at > every && run(current());
      document.addEventListener("visibilitychange", vis);
      return () => {
        clearInterval(t);
        document.removeEventListener("visibilitychange", vis);
      };
    });
  }
  current = fetcher;

  return {
    get data() {
      return s.data;
    },
    get error() {
      return s.error;
    },
    get loading() {
      return s.first && s.data == null;
    },
    get busy() {
      return s.busy;
    },
    get at() {
      return s.at;
    },
    reload: () => run(fetcher()),
    set: (v: T) => {
      s.data = v;
    },
  };
}
