<script lang="ts">
  // Un hallazgo: renglón denso que se expande (botón con aria-expanded) y muestra el detalle,
  // cómo arreglarlo con el comando para copiar, cuándo se vio y el accept con su motivo.
  import { ChevronRight, Copy, Check, Undo2, ArrowRight } from "@lucide/svelte";
  import StateBadge from "../../components/StateBadge.svelte";
  import { errText, post } from "../../lib/api";
  import { SEC_LABEL, SEC_TONE } from "../../lib/security.svelte";
  import { tick } from "../../lib/now.svelte";
  import { toast } from "../../lib/toast.svelte";
  import { ago } from "../../lib/format";
  import { linkLabel } from "./common";
  import type { SecurityFinding } from "../../lib/types";
  import { tr, locale } from "../../lib/i18n";

  let {
    f,
    open = false,
    ontoggle,
    onchanged,
  }: { f: SecurityFinding; open?: boolean; ontoggle: () => void; onchanged: (f: SecurityFinding) => void } = $props();

  const MAX = 300;
  let accepting = $state(false);
  let reason = $state("");
  let busy = $state(false);
  let reasonEl = $state<HTMLTextAreaElement>();

  const when = (ts: number) => `${new Date(ts).toLocaleString(locale, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hour12: false })} (${ago(ts, tick.now)})`;

  async function copy() {
    try {
      await navigator.clipboard.writeText(f.command ?? "");
      toast(tr("Copiado"));
    } catch {
      toast(tr("No se pudo copiar: el navegador no dio permiso"), "crit", 4000);
    }
  }

  function startAccept() {
    accepting = true;
    reason = "";
    queueMicrotask(() => reasonEl?.focus());
  }

  async function accept(e?: Event) {
    e?.preventDefault();
    const r = reason.trim();
    if (!r || busy) return;
    busy = true;
    try {
      const nf = await post<SecurityFinding>(`/api/security/findings/${encodeURIComponent(f.id)}/accept`, { reason: r });
      accepting = false;
      toast(tr("Accepted: no cuenta para el score"));
      onchanged(nf);
    } catch (err) {
      toast(errText(err), "crit", 5000);
    } finally {
      busy = false;
    }
  }

  async function unaccept() {
    busy = true;
    try {
      const nf = await post<SecurityFinding>(`/api/security/findings/${encodeURIComponent(f.id)}/unaccept`);
      toast(tr("Unaccept: vuelve a contar"));
      onchanged(nf);
    } catch (err) {
      toast(errText(err), "crit", 5000);
    } finally {
      busy = false;
    }
  }

  function onReasonKey(e: KeyboardEvent) {
    if (e.key === "Escape") {
      e.preventDefault();
      accepting = false;
    } else if (e.key === "Enter" && !e.shiftKey) accept(e);
  }

  const where = $derived([f.host, f.resource].filter(Boolean).join(" · "));
</script>

<li class="row" class:open class:dim={f.state !== "open"} id="finding-{f.id}">
  <button class="line" type="button" aria-expanded={open} aria-controls="fd-{f.id}" onclick={ontoggle}>
    <span class="chev" aria-hidden="true"><ChevronRight size={13} /></span>
    <span class="sev"><StateBadge tone={SEC_TONE[f.severity]} label={SEC_LABEL[f.severity]} /></span>
    <span class="title">{f.title}</span>
    <span class="where" title={where}>{where}</span>
    <span class="state">
      {#if f.state === "accepted"}<span class="chip" title={f.accepted_reason}><Check size={12} /> Accepted</span>
      {:else if f.state === "resolved"}<span class="chip ok">Resolved</span>{/if}
    </span>
    <span class="seen meta" title={tr("Última vez visto")}>{f.state === "resolved" && f.resolved_at ? `resolved ${ago(f.resolved_at, tick.now)}` : tr("visto {0}", ago(f.last_seen, tick.now))}</span>
  </button>

  {#if open}
    <div class="body" id="fd-{f.id}">
      <p class="detail prose">{f.detail}</p>

      <div class="fix">
        <h4 class="section-label">{tr("Cómo arreglarlo")}</h4>
        <p class="prose">{f.fix}</p>
        {#if f.command}
          <div class="cmd">
            <pre>{f.command}</pre>
            <button class="btn sm" type="button" onclick={copy} title={tr("Copiar el comando")}><Copy size={13} /> {tr("Copiar")}</button>
          </div>
        {/if}
      </div>

      <dl class="kv">
        <dt>{tr("Primera vez")}</dt>
        <dd class="num">{when(f.first_seen)}</dd>
        <dt>{tr("Última vez")}</dt>
        <dd class="num">{when(f.last_seen)}</dd>
        {#if f.state === "resolved" && f.resolved_at}
          <dt>Resolved</dt>
          <dd class="num">{when(f.resolved_at)}</dd>
        {/if}
        <dt>Check</dt>
        <dd><code>{f.check}</code></dd>
      </dl>

      <div class="acts">
        {#if f.link}<a class="btn sm" href={f.link}>{linkLabel(f.link)} <ArrowRight size={13} /></a>{/if}
        <span class="grow"></span>
        {#if f.state === "accepted"}
          <p class="reason prose"><span class="muted">Accepted {f.accepted_at ? ago(f.accepted_at, tick.now) : ""}:</span> {f.accepted_reason}</p>
          <button class="btn sm" type="button" disabled={busy} onclick={unaccept} title={tr("Que vuelva a contar para el score y a avisar")}><Undo2 size={13} /> Unaccept</button>
        {:else if f.state === "open" && !accepting}
          <button class="btn sm" type="button" onclick={startAccept} title={tr("Lo sé y lo dejo así: deja de contar para el score")}>Accept…</button>
        {/if}
      </div>

      {#if accepting}
        <form class="accept field" onsubmit={accept}>
          <label class="label" for="ar-{f.id}">{tr("Motivo del accept")} <span class="meta">{tr("(obligatorio)")}</span></label>
          <textarea
            id="ar-{f.id}"
            bind:this={reasonEl}
            bind:value={reason}
            maxlength={MAX}
            rows="2"
            placeholder="Por qué lo dejás así (por ejemplo: solo se entra por Tailscale)"
            onkeydown={onReasonKey}
          ></textarea>
          <div class="accept-foot">
            <span class="meta num">{[...reason].length}/{MAX}</span>
            <span class="grow"></span>
            <button class="btn sm" type="button" onclick={() => (accepting = false)}>{tr("Cancelar")}</button>
            <button class="btn sm primary" type="submit" disabled={!reason.trim() || busy}>{tr("Guardar")}</button>
          </div>
        </form>
      {/if}
    </div>
  {/if}
</li>

<style>
  .row {
    border-top: 1px solid color-mix(in srgb, var(--line) 60%, transparent);
  }
  .row:first-child {
    border-top: 0;
  }
  .line {
    display: grid;
    grid-template-columns: 14px 72px minmax(0, 1fr) minmax(0, min(340px, 24%)) 84px 150px;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-height: 28px;
    padding: 2px 12px;
    text-align: left;
  }
  .line:hover,
  .open .line {
    background: var(--sel);
  }
  .open .line {
    box-shadow: inset 2px 0 0 var(--accent);
  }
  .chev {
    display: grid;
    color: var(--text-3);
    transition: transform 0.16s ease;
  }
  .open .chev {
    transform: rotate(90deg);
  }
  /* Título y dónde: en pantallas angostas pasan a un segundo renglón en vez de cortarse. */
  .title,
  .where {
    white-space: normal;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow-wrap: anywhere;
    line-height: 1.35;
  }
  .title {
    font-weight: 600;
    color: var(--text);
  }
  .where {
    color: var(--text-3);
    font-size: 12px;
  }
  .seen {
    text-align: right;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .state {
    display: flex;
    justify-content: flex-end;
  }
  .dim .title,
  .dim .sev {
    opacity: 0.72;
  }
  .chip :global(svg) {
    vertical-align: -2px;
  }
  .body {
    display: grid;
    gap: 10px;
    padding: 8px 12px 12px 36px;
    background: color-mix(in srgb, var(--surface-3) 30%, transparent);
  }
  .detail {
    color: var(--text);
    max-width: 90ch;
  }
  .fix {
    display: grid;
    gap: 4px;
    max-width: 110ch;
  }
  .fix h4 {
    font-size: 10.5px;
  }
  .fix p {
    color: var(--text-2);
  }
  .cmd {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    margin-top: 2px;
    padding: 6px 6px 6px 10px;
    background: var(--bg);
    border: 1px solid var(--line);
    border-radius: var(--radius-sm);
  }
  .cmd pre {
    flex: 1;
    min-width: 0;
    margin: 0;
    padding-top: 2px;
    overflow-x: auto;
    white-space: pre;
    color: var(--text);
  }
  .kv {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 2px 14px;
    margin: 0;
    font-size: 12px;
  }
  .kv dt {
    color: var(--text-3);
  }
  .kv dd {
    margin: 0;
    color: var(--text-2);
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .grow {
    flex: 1;
  }
  .reason {
    font-size: 12.5px;
    max-width: 70ch;
  }
  .accept {
    max-width: 640px;
  }
  textarea {
    resize: vertical;
    min-height: 52px;
    width: 100%;
  }
  .accept-foot {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  @media (max-width: 760px) {
    .line {
      grid-template-columns: 14px 72px minmax(0, 1fr) auto;
    }
    .where,
    .seen {
      display: none;
    }
    .body {
      padding-left: 12px;
    }
  }
</style>
