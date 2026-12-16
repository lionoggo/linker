import { changeText, connFailure } from "../errors";
import { memo, useMemo, useRef, useState } from "react";
import { ArrowRight, Radio, X } from "lucide-react";
import { api, type Request } from "../api";
import { useApp } from "../state";
import { useT, type T } from "../i18n";
import { age, bytes } from "../format";
import { Empty, Modal, PageHeader, PageLoad, usePoll, useToast } from "../components/ui";
import { ActiveFilters, count, FilterChips, FilterPopover, FilterSection, FilterSummary, SearchToggle, useDebounced, useStored } from "../components/filters";
import { inspectRequestRule } from "../rule-navigation";

// layerText names where the matched rule comes from (an override, a
// module, a temporary rule); nothing for your own rules.
function layerText(layer: string | undefined, t: T): string | undefined {
  if (!layer) return undefined;
  if (layer.startsWith("override:")) return t("layer.override", { name: layer.slice("override:".length) });
  if (layer.startsWith("module:")) return t("layer.module", { name: layer.slice("module:".length) });
  return t("layer.temporary");
}

function LayerTag({ layer, t }: { layer?: string; t: T }) {
  const text = layerText(layer, t);
  if (!text) return null;
  return (
    <span className="inline-flex min-w-0 max-w-[12rem] shrink-0 items-center rounded border border-line px-1 py-px text-[10px] font-medium leading-none text-muted" title={text} data-layer={layer}>
      <span className="truncate">{text}</span>
    </span>
  );
}

function clock(iso: string) {
  return new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
}

function duration(r: Request) {
  const end = r.end ? new Date(r.end).getTime() : Date.now();
  const s = Math.max(0, (end - new Date(r.start).getTime()) / 1000);
  if (s < 1) return `${Math.round(s * 1000)} ms`;
  if (s < 60) return `${s.toFixed(s < 10 ? 1 : 0)} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${Math.floor(s % 60)} s`;
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

const STATES = ["all", "active", "closed", "failed"];
const STATE_LABEL = { active: "req.active", closed: "req.closed", failed: "req.failed" } as const;
const stateOf = (r: Request): "active" | "closed" | "failed" => (r.error ? "failed" : r.active ? "active" : "closed");
const lineOf = (r: Request) => r.chain[r.chain.length - 1] ?? "";
// Rows are drawn in blocks; blocks off screen are not laid out
// (content-visibility), so a thousand requests scroll smoothly.
const BLOCK = 50;

export default function Requests() {
  const { status } = useApp();
  const { t } = useT();
  const toast = useToast();
  const running = !!status?.running;
  // The history outlives the core, so it is shown even when Linker is off.
  const { data, error, reload } = usePoll(() => api.requests({ limit: 1000 }), 1500);
  // Search and filters, remembered on this device. State is always shown;
  // app, line and rule are in the Filters popover.
  const [q, setQ] = useStored("linker.req.q", "");
  const qd = useDebounced(q);
  const [state, setState] = useStored("linker.req.state", "all", (v) => STATES.includes(v));
  const [app, setApp] = useStored("linker.req.app", "all");
  const [line, setLine] = useStored("linker.req.line", "all");
  const [rule, setRule] = useStored("linker.req.rule", "all");
  const [sel, setSel] = useState<string>();

  const all = useMemo(() => data?.requests ?? [], [data]);
  const needle = qd.trim().toLowerCase();
  const bySearch = useMemo(
    () => (needle ? all.filter((r) => [r.host, r.dest_ip, r.app, r.rule, ...r.chain].some((v) => v?.toLowerCase().includes(needle))) : all),
    [all, needle],
  );
  const keep = (r: Request, skip: string) =>
    (skip === "state" || state === "all" || stateOf(r) === state) &&
    (skip === "app" || app === "all" || (r.app ?? "") === app) &&
    (skip === "line" || line === "all" || lineOf(r) === line) &&
    (skip === "rule" || rule === "all" || r.rule === rule);
  // Each filter counts what the others leave; choices are listed by count.
  const facet = (skip: string, key: (r: Request) => string) => {
    const c = count(
      bySearch.filter((r) => keep(r, skip)),
      key,
    );
    return [...c.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  };
  const stateCounts = new Map(facet("state", stateOf));
  const apps = facet("app", (r) => r.app ?? "");
  const lines = facet("line", lineOf);
  const rules = facet("rule", (r) => r.rule);
  const rows = useMemo(() => bySearch.filter((r) => keep(r, "")), [bySearch, state, app, line, rule]); // eslint-disable-line react-hooks/exhaustive-deps
  const lineName = (n: string) => (n === "DIRECT" ? t("req.viaDirect") : n === "REJECT" ? t("sites.r.reject") : n || "—");
  const active = [
    app !== "all" && { key: "app", label: app || t("req.unknownApp"), clear: () => setApp("all") },
    line !== "all" && { key: "line", label: lineName(line), clear: () => setLine("all") },
    rule !== "all" && { key: "rule", label: rule, clear: () => setRule("all") },
  ].filter(Boolean) as { key: string; label: string; clear: () => void }[];
  const clear = () => (setQ(""), setState("all"), setApp("all"), setLine("all"), setRule("all"));
  const selected = all.find((r) => r.id === sel);
  // The row and Details button open the same request information.
  const pick = useRef((id: string, route: boolean) => {
    setSel((cur) => (cur === id && !route ? undefined : id));
  }).current;

  const close = async (id?: string) => {
    try {
      toast.ok(changeText(await api.closeConnection(id), t));
      reload();
    } catch (e) {
      toast.fail(e);
    }
  };
  const anyActive = all.some((r) => r.active);

  return (
    <>
      <PageHeader title={t("req.title")} subtitle={t("req.subtitle")}>
        <button className="btn-ghost whitespace-nowrap" disabled={!running || !anyActive} onClick={() => close()}>
          {t("req.closeAll")}
        </button>
      </PageHeader>
      <div className="shrink-0 space-y-2 px-10 pb-4" data-filters>
        <div className="flex items-center gap-2">
          <FilterChips
            fit
            max={3}
            label={t("req.fState")}
            value={state}
            onChange={setState}
            options={STATES.slice(1).map((k) => ({ key: k, label: t(STATE_LABEL[k as keyof typeof STATE_LABEL]), count: stateCounts.get(k) ?? 0 }))}
          />
          <SearchToggle hotkey value={q} onChange={setQ} placeholder={t("req.filter")} />
          <FilterPopover count={active.length}>
            <FilterSection label={t("req.fApp")}>
              <FilterChips compact label={t("req.fApp")} value={app} onChange={setApp} options={apps.map(([k, n]) => ({ key: k, label: k || t("req.unknownApp"), count: n }))} />
            </FilterSection>
            <FilterSection label={t("req.fLine")}>
              <FilterChips compact label={t("req.fLine")} value={line} onChange={setLine} options={lines.map(([k, n]) => ({ key: k, label: lineName(k), count: n }))} />
            </FilterSection>
            <FilterSection label={t("req.fRule")}>
              <FilterChips
                compact
                label={t("req.fRule")}
                value={rule}
                onChange={setRule}
                max={6}
                options={rules.map(([k, n]) => ({ key: k, label: <span className="truncate font-mono text-[11.5px]">{k || "—"}</span>, title: k, count: n }))}
              />
            </FilterSection>
          </FilterPopover>
        </div>
        <ActiveFilters items={active} />
        <FilterSummary active={state !== "all" || active.length > 0 || needle !== ""} onClear={clear} text={t("req.shown", { n: rows.length, total: all.length })} />
      </div>
      <div className="relative flex min-h-0 flex-1 gap-4 px-10 pb-10">
        <div className="min-w-0 flex-1 overflow-y-auto overflow-x-hidden">
          {!data ? (
            <PageLoad error={error} onRetry={reload} />
          ) : rows.length === 0 ? (
            <Empty icon={<Radio size={28} />} title={all.length ? t("req.noMatch") : t("req.empty")}>
              {all.length ? t("req.noMatchHint") : running ? t("req.emptyOn") : t("req.emptyOff")}
            </Empty>
          ) : (
            <div className="card overflow-hidden" role="list">
              {Array.from({ length: Math.ceil(rows.length / BLOCK) }, (_, b) => (
                <div key={b} style={{ contentVisibility: "auto", containIntrinsicSize: `auto ${Math.min(BLOCK, rows.length - b * BLOCK) * 49}px` }}>
                  {rows.slice(b * BLOCK, (b + 1) * BLOCK).map((r) => (
                    <Row key={r.id} r={r} selected={r.id === sel} onPick={pick} />
                  ))}
                </div>
              ))}
            </div>
          )}
        </div>
        {selected && (
          <Detail
            r={selected}
            running={running}
            onClose={() => setSel(undefined)}
            onDisconnect={() => close(selected.id)}
          />
        )}
      </div>
    </>
  );
}

// Row is redrawn only when its request changed (bytes, state) or the
// selection did: the list is polled every 1.5 seconds.
const Row = memo(
  function Row({ r, selected, onPick }: { r: Request; selected: boolean; onPick: (id: string, route: boolean) => void }) {
    const { t } = useT();
    const last = lineOf(r);
    return (
      <div
        role="listitem"
        aria-current={selected || undefined}
        data-request={r.id}
        className={`group flex w-full items-center border-b border-line/60 last:border-0 ${selected ? "bg-accent/[0.08]" : "hover:bg-fg/[0.02]"}`}
      >
        <button onClick={() => onPick(r.id, false)} className="flex min-w-0 flex-1 items-center gap-3 py-2 pl-4 text-left">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <span className="truncate text-[13px] font-medium">{r.host || r.dest_ip}</span>
              {r.active && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-good" title={t("req.active")} />}
              {r.error && (
                <span className="shrink-0 rounded bg-bad/15 px-1 text-[10.5px] text-bad" title={connFailure(r, t)?.text}>
                  {t("req.failed")}
                </span>
              )}
            </div>
            <div className="flex min-w-0 items-center gap-1.5 text-[11px] text-muted">
              <span
                className={`shrink-0 rounded px-1 ${last === "DIRECT" ? "bg-fg/[0.07]" : last === "REJECT" ? "bg-bad/15 text-bad" : "bg-accent/15 text-accent-ink"}`}
              >
                {last || "—"}
              </span>
              <LayerTag layer={r.layer} t={t} />
              <span className="truncate font-mono">{r.rule}</span>
            </div>
          </div>
          <div className="shrink-0 pr-2 text-right font-mono text-[11px] tabular-nums text-muted">
            <div>{bytes(r.upload + r.download)}</div>
            <div>{r.active ? age(r.start) : clock(r.start)}</div>
          </div>
        </button>
        <div className="w-24 shrink-0 pr-3 text-right">
            <button
              className="btn-ghost h-7 px-2 text-[12px] opacity-0 focus:opacity-100 group-hover:opacity-100"
              onClick={() => onPick(r.id, true)}
              title={t("req.details")}
              data-request-details
            >
              {t("req.detailsBtn")}
            </button>
        </div>
      </div>
    );
  },
  (a, b) =>
    a.selected === b.selected &&
    a.onPick === b.onPick &&
    a.r.id === b.r.id &&
    a.r.active === b.r.active &&
    a.r.upload === b.r.upload &&
    a.r.download === b.r.download &&
    a.r.error === b.r.error &&
    a.r.error_code === b.r.error_code &&
    a.r.layer === b.r.layer &&
    // Times shown move on while it is open.
    !a.r.active,
);

function Detail({ r, running, onClose, onDisconnect }: {
  r: Request; running: boolean; onClose: () => void; onDisconnect: () => void;
}) {
  const { t } = useT();
  const { data } = usePoll(api.rules, 5000);
  const same = !!r.rule_revision && r.rule_revision === data?.revision;
  const canEdit = same && r.rule_index !== undefined && !!data?.rules[r.rule_index];
  const canSource = same && !!r.layer;
  const current = canEdit ? data?.rules[r.rule_index!] : undefined;
  const ordinal = canEdit ? (data?.effective?.findIndex((e) => !e.layer && e.index === r.rule_index) ?? r.rule_index!) + 1 : undefined;
  const fail = connFailure(r, t);
  const field = (label: string, value: React.ReactNode) => <div className="flex items-start gap-3 py-1.5 text-[12px]"><span className="w-20 shrink-0 text-muted">{label}</span><span className="min-w-0 flex-1 break-all">{value}</span></div>;
  return <Modal side title={t("req.details")} onClose={onClose} footer={<>
    {r.active && running && <button className="btn-ghost" onClick={onDisconnect}><X size={13} />{t("req.close")}</button>}
    <button className="btn-primary" onClick={() => inspectRequestRule(r, canEdit || canSource)} data-request-edit-rule>{t(canEdit ? "ruleedit.editMatched" : canSource ? "ruleedit.openSource" : "ruleedit.currentRules")}</button>
  </>}>
    <div className="space-y-5" data-request-detail>
      <div><div className="break-all font-mono text-[20px] font-medium">{r.host || r.dest_ip}</div><div className="mt-2 text-[11px] text-muted">{r.active ? t("req.openFor", { d: duration(r) }) : t("req.closedAfter", { d: duration(r) })} · {r.network} · {r.dest_port || "—"}</div></div>
      <div><div className="label">{t("req.route")}</div><div className="mt-2 flex flex-wrap items-center gap-1.5">{r.chain.map((n, i) => <span key={i} className="inline-flex items-center gap-1.5">{i > 0 && <ArrowRight size={12} className="text-muted" />}<span className={i === r.chain.length - 1 ? "font-medium text-accent2" : "text-[12px] text-muted"}>{n}</span></span>)}</div></div>
      <div className="rounded-lg border border-line bg-accent/[0.07] p-3.5"><div className="text-[13px] font-medium">{t("ruleedit.why")}</div>{current && ordinal && <div className="mt-2 text-[12px] text-accent2">{t("ruleedit.at", { n: ordinal })}</div>}<div className="mt-2 selectable break-all font-mono text-[11px]">{current?.line || r.rule || "—"}</div><div className="mt-2"><LayerTag layer={r.layer} t={t} /></div>{!canEdit && !canSource && <p className="mt-2 text-[11px] leading-relaxed text-muted">{t(same ? "ruleedit.noMatchReference" : "ruleedit.changedRecord")}</p>}</div>
      <details className="rounded-lg border border-line p-3"><summary className="cursor-pointer text-[12px] font-medium">{t("ruleedit.connectionInfo")}</summary><div className="mt-2">{r.app && field(t("req.fApp"), r.app)}{r.process && field(t("req.process"), <span className="font-mono text-[11px]">{r.process}</span>)}{field(t("req.target"), [r.dest_ip, r.dest_port].filter(Boolean).join(":"))}{field(t("req.traffic"), `↑ ${bytes(r.upload)} · ↓ ${bytes(r.download)}`)}{field(t("req.started"), clock(r.start))}{r.end && field(t("req.ended"), clock(r.end))}{r.inbound && field(t("req.inbound"), r.inbound)}</div></details>
      {fail && <div data-error-code={r.error_code} className="rounded-lg bg-bad/10 p-3 text-[12px] text-bad">{fail.node ? `${fail.node} · ${fail.text}` : fail.text}</div>}
    </div>
  </Modal>;
}
