// Confirmaciones con un modal propio (en vez del confirm() del navegador).
import { tr } from "./i18n";
export interface Ask {
  title: string;
  body?: string;
  confirm?: string;
  danger?: boolean;
}

export const confirmState = $state({
  open: false,
  title: "",
  body: "",
  confirm: tr("Aceptar"),
  danger: false,
  resolve: null as ((ok: boolean) => void) | null,
});

export function ask(o: Ask): Promise<boolean> {
  return new Promise((resolve) => {
    Object.assign(confirmState, {
      title: o.title,
      body: o.body ?? "",
      confirm: o.confirm ?? tr("Aceptar"),
      danger: o.danger ?? false,
      open: true,
      resolve: (ok: boolean) => {
        confirmState.open = false;
        resolve(ok);
      },
    });
  });
}
