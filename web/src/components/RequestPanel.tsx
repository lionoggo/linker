// The details panel of the Requests page: everything the record of one
// request holds, beside the list, or floating over its right side in a
// narrow window (no scrim, the list stays usable).
import { forwardRef, type ReactNode } from "react";
import { ArrowRight, Sparkles, X } from "lucide-react";
import { api, type Request, type RuleList } from "../api";
import { useT, type T } from "../i18n";
import { bytes } from "../format";
import { connFailure } from "../errors";
import { inspectRequestRule } from "../rule-navigation";
import { askAssistant } from "./Assistant";
import { ago, usePoll } from "./ui";

export const stateOf = (r: Request): "active" | "closed" | "failed" => (r.error ? "failed" : r.active ? "active" : "closed");
export const lineOf = (r: Request) => r.chain[r.chain.length - 1] ?? "";
export const lineName = (n: string, t: T) => (n === "DIRECT" ? t("req.viaDirect") : n === "REJECT" ? t("sites.r.reject") : n || "—");

// hostPort is the target's two parts, with an IPv6 address in brackets.
function hostPort(r: Request): [string, string] {
  const host = r.host || r.dest_ip || "—";
  if (!r.dest_port) return [host, ""];
  return [host.includes(":") ? `[${host}]` : host, `:${r.dest_port}`];
}

export const targetOf = (r: Request) => hostPort(r).join("");

// Target is host:port on one line: a long host is cut off, never the port.
export function Target({ r, className = "" }: { r: Request; className?: string }) {
  const [host, port] = hostPort(r);
  return (
    <span className={`flex min-w-0 ${className}`} title={host + port}>
      <span className="truncate">{host}</span>
      <span className="shrink-0">{port}</span>
    </span>
  );
}

export function clock(iso: string) {
  return new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
}

export function durationText(r: Request, t: T) {
  const end = r.end ? new Date(r.end).getTime() : Date.now();
  const ms = Math.max(0, end - new Date(r.start).getTime());
  const s = ms / 1000;
  if (ms < 1) return t("reqd.underMs");
  if (s < 1) return t("reqd.ms", { n: Math.round(ms) });
  if (s < 60) return t("reqd.sec", { sec: s.toFixed(s < 10 ? 1 : 0) });
  if (s < 3600) return t("reqd.minSec", { m: Math.floor(s / 60), s: Math.floor(s % 60) });
  return t("reqd.hourMin", { h: Math.floor(s / 3600), m: Math.floor((s % 3600) / 60) });
}

// ruleLine is the profile's line of the rule a request matched, only while
// the rules are still the ones the request was routed by.
export function ruleLine(r: Request, rules?: RuleList): string | undefined {
  if (!rules || !r.rule_revision || r.rule_revision !== rules.revision || r.rule_index === undefined) return undefined;
  return rules.rules[r.rule_index]?.line;
}

export const ruleText = (r: Request, rules: RuleList | undefined, t: T) => ruleLine(r, rules) ?? (r.rule === "final" ? t("reqd.final") : r.rule || "—");

// This computer's own connections come from loopback or, in enhanced mode,
// from the TUN interface's address (internal/compile TUNIPv4Address).
export const fromHere = (ip: string) => ip.startsWith("127.") || ip === "::1" || ip === "172.19.0.1" || ip === "fdfe:dcba:9876::1";

export function StateMark({ r }: { r: Request }) {
  const { t } = useT();
  const state = stateOf(r);
  const label = t(state === "failed" ? "req.failed" : state === "active" ? "req.active" : "req.closed");
  // A failure is a square, so it does not differ by colour alone.
  return (
    <span className="flex w-2 shrink-0 justify-center" title={label}>
      <span className={state === "failed" ? "h-2 w-2 rounded-[1px] bg-bad" : `h-1.5 w-1.5 rounded-full ${state === "active" ? "bg-good" : "bg-muted/60"}`} />
      <span className="sr-only">{label}</span>
    </span>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-1">
      <h3 className="label">{title}</h3>
      {children}
    </section>
  );
}

function Pairs({ items }: { items: [string, ReactNode, boolean?][] }) {
  return (
    <dl className="grid grid-cols-[84px_minmax(0,1fr)] gap-x-2 gap-y-0.5 text-[12px]">
      {items
        .filter(([, v]) => !!v)
        .map(([k, v, mono]) => (
          <div key={k} className="contents">
            <dt className="text-muted">{k}</dt>
            <dd className={`selectable break-all ${mono ? "font-mono text-[11px]" : ""}`}>{v}</dd>
          </div>
        ))}
    </dl>
  );
}

interface Props {
  r: Request;
  rules?: RuleList;
  running: boolean;
  appLabel: string;
  device?: string; // the name of the LAN or tailnet device it came from
  floating: boolean; // over the list, when there is no room beside it
  onClose: () => void;
  onDisconnect: () => void;
}

export const RequestPanel = forwardRef<HTMLDivElement, Props>(function RequestPanel({ r, rules, running, appLabel, device, floating, onClose, onDisconnect }, ref) {
  const { t } = useT();
  // Offered only when the assistant can answer: on, with a key and a model.
  const canAsk = !!usePoll(api.assistant, 60000).data?.ready;
  const same = !!r.rule_revision && r.rule_revision === rules?.revision;
  const canEdit = same && r.rule_index !== undefined && !!rules?.rules[r.rule_index];
  const canSource = same && !!r.layer;
  // Why there is no rule to edit here; nothing until the rules have loaded.
  // Without the same revision nothing is known to have changed (a restarted
  // core also loses the reference), only that it may have.
  const note = !rules || canEdit || canSource ? undefined : !same ? "reqd.noteStale" : r.rule === "final" ? "reqd.noteDefault" : "reqd.noteNoLine";
  const ordinal = canEdit ? (rules?.effective?.findIndex((e) => !e.layer && e.index === r.rule_index) ?? r.rule_index!) + 1 : undefined;
  const fail = connFailure(r, t);
  const state = stateOf(r);
  const layer = !r.layer
    ? undefined
    : r.layer.startsWith("override:")
      ? t("layer.override", { name: r.layer.slice("override:".length) })
      : r.layer.startsWith("module:")
        ? t("layer.module", { name: r.layer.slice("module:".length) })
        : r.layer.startsWith("sub_rules:")
          ? t("layer.subRules", { name: r.layer.slice("sub_rules:".length) })
          : t("layer.temporary");
  const source = r.source_ip
    ? [fromHere(r.source_ip) ? t("reqd.self") : device, r.source_port ? `${r.source_ip.includes(":") ? `[${r.source_ip}]` : r.source_ip}:${r.source_port}` : r.source_ip].filter(Boolean).join(" · ")
    : r.source_name;
  const hops = [appLabel, ...r.chain.map((n) => lineName(n, t)), targetOf(r)];
  const stat = (label: string, value: string) => (
    <div className="min-w-0 rounded-lg border border-line px-2 py-1">
      <div className="truncate text-[10px] text-muted">{label}</div>
      <div className="truncate text-[13px] font-semibold tabular-nums" title={value}>
        {value}
      </div>
    </div>
  );
  const place = floating
    ? "absolute bottom-6 right-12 top-2 z-10 w-[min(316px,calc(100%_-_310px))] rounded-xl border border-line bg-panel shadow-2xl"
    : "card min-w-0 flex-1";
  return (
    <div
      ref={ref}
      role="region"
      aria-label={t("req.details")}
      tabIndex={-1}
      data-request-detail
      className={`${place} flex flex-col overflow-hidden outline-none focus-visible:ring-2 focus-visible:ring-accent/80`}
    >
      <header className="flex items-start gap-2 border-b border-line py-2 pl-3 pr-2">
        <div className="min-w-0 flex-1">
          <h2 className="selectable font-mono text-[13px] font-semibold">
            <Target r={r} />
          </h2>
          <div className="flex min-w-0 items-center gap-1.5 text-[12px]">
            <StateMark r={r} />
            <span className="truncate">
              {t(state === "failed" ? "req.failed" : state === "active" ? "req.active" : "req.closed")} · {fail ? fail.text : durationText(r, t)}
              <span className="text-muted"> · {appLabel}</span>
            </span>
          </div>
        </div>
        <button className="btn-icon shrink-0" onClick={onClose} aria-label={t("req.closeDetails")}>
          <X size={15} />
        </button>
      </header>
      {/* Its own tab stop: a keyboard scrolls it with the arrows. */}
      <div key={r.id} className="min-h-0 flex-1 space-y-2.5 overflow-y-auto p-3" tabIndex={0} data-panel-body>
        {fail && (
          <div role="alert" data-error-code={r.error_code} className="rounded-lg border border-l-4 border-bad px-2.5 py-1.5 text-[12px]">
            {fail.node ? `${fail.node} · ${fail.text}` : fail.text}
          </div>
        )}
        <div className="space-y-1.5">
          <div className="grid grid-cols-3 gap-1.5">
            {stat(t("ov.download"), bytes(r.download))}
            {stat(t("ov.upload"), bytes(r.upload))}
            {stat(t("reqd.duration"), durationText(r, t))}
          </div>
          <Pairs
            items={[
              [t("req.started"), `${clock(r.start)} · ${ago(r.start, t)}`],
              [t("req.ended"), r.end && clock(r.end)],
            ]}
          />
        </div>
        <Section title={t("req.route")}>
          <div className="flex flex-wrap items-center gap-1 text-[12px]">
            {hops.map((h, i) => (
              <span key={i} className="flex min-w-0 max-w-full items-center gap-1">
                {i > 0 && <ArrowRight size={12} className="shrink-0 text-muted" />}
                <span className={`min-w-0 break-all rounded-md border px-1.5 ${i === hops.length - 2 ? "border-accent font-semibold" : "border-line"}`}>{h}</span>
              </span>
            ))}
          </div>
        </Section>
        <Section title={ordinal ? `${t("reqd.matched")} · ${t("ruleedit.at", { n: ordinal })}` : t("reqd.matched")}>
          <div className="selectable break-all font-mono text-[11px]">{ruleText(r, rules, t)}</div>
          {layer && (
            <span className="inline-block max-w-full truncate rounded border border-line px-1 text-[10px] text-muted" title={layer} data-layer={r.layer}>
              {layer}
            </span>
          )}
          {note && <p className="text-[11px] text-muted" data-rule-note>{t(note)}</p>}
        </Section>
        <Section title={t("reqd.connection")}>
          <Pairs
            items={[
              [t("req.fApp"), r.app],
              [t("req.process"), r.process, true],
              [t("reqd.from"), source],
              [t("req.host"), r.host],
              [t("reqd.ip"), r.dest_ip, true],
              [t("reqd.port"), r.dest_port, true],
              [t("reqd.protocol"), r.network.toUpperCase()],
              [t("req.inbound"), r.inbound, true],
            ]}
          />
        </Section>
      </div>
      <footer className="flex flex-wrap justify-end gap-2 border-t border-line px-3 py-2">
        {canAsk && (
          <button
            className="btn-ghost whitespace-nowrap"
            onClick={() => askAssistant(t("asst.askRequest", { app: appLabel, host: r.host || r.dest_ip || "—", rule: ruleText(r, rules, t), route: r.chain.map((n) => lineName(n, t)).join(" → ") || "—" }))}
            data-request-ask
          >
            <Sparkles size={13} /> {t("asst.ask")}
          </button>
        )}
        {r.active && running && (
          <button className="btn-ghost whitespace-nowrap" onClick={onDisconnect}>
            {t("req.close")}
          </button>
        )}
        <button className="btn-primary whitespace-nowrap" onClick={() => inspectRequestRule(r, canEdit || canSource)} data-request-edit-rule>
          {t(canEdit ? "ruleedit.editMatched" : canSource ? "ruleedit.openSource" : "ruleedit.currentRules")}
        </button>
      </footer>
    </div>
  );
});
