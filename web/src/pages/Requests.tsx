import { changeText, connFailure } from "../errors";
import { memo, useEffect, useMemo, useRef, useState } from "react";
import { ArrowRight, Radio, Split, X } from "lucide-react";
import { api, type Request } from "../api";
import { useApp } from "../state";
import { useT, type T } from "../i18n";
import { age, bytes, siteOf } from "../format";
import { Empty, PageHeader, PageLoad, usePoll, useToast } from "../components/ui";
import { ActiveFilters, count, FilterChips, FilterPopover, FilterSection, FilterSummary, SearchToggle, useDebounced, useStored } from "../components/filters";
import { RouteDialog } from "../components/RouteDialog";
import { RouteControl, useRouteChoices, type RouteSeg } from "./Apps";

// A stable pastel per app name, so the same app is easy to spot in the list.
function hue(s: string) {
  let h = 0;
  for (const c of s) h = (h * 31 + c.charCodeAt(0)) % 360;
  return h;
}

function AppBadge({ app, size = 20 }: { app?: string; size?: number }) {
  if (!app) return <span className="shrink-0 rounded bg-fg/[0.07]" style={{ width: size, height: size }} />;
  return (
    <span
      className="flex shrink-0 items-center justify-center rounded text-[10px] font-bold text-white"
      style={{ width: size, height: size, background: `hsl(${hue(app)} 22% 46%)` }}
    >
      {app[0].toUpperCase()}
    </span>
  );
}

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

const isIP = (h: string) => !h || /^[\d.]+$/.test(h) || h.includes(":");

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
  const [routeFirst, setRouteFirst] = useState(false);
  const [routing, setRouting] = useState<Request>();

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
  // Clicking a row shows its details; its "Route…" button opens them at
  // "From now on, send this site via…".
  const pick = useRef((id: string, route: boolean) => {
    setRouteFirst(route);
    setSel((cur) => (cur === id && !route ? undefined : id));
  }).current;

  // Esc closes the detail panel.
  useEffect(() => {
    if (!sel) return;
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setSel(undefined);
    document.addEventListener("keydown", esc);
    return () => document.removeEventListener("keydown", esc);
  }, [sel]);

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
            routeFirst={routeFirst}
            running={running}
            onClose={() => setSel(undefined)}
            onDisconnect={() => close(selected.id)}
            onMore={() => setRouting(selected)}
          />
        )}
      </div>
      {routing && <RouteDialog conn={routing} onClose={() => setRouting(undefined)} onDone={() => (setRouting(undefined), reload())} />}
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
          <AppBadge app={r.app} />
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
              <span className="truncate">{r.app || t("req.unknownApp")}</span>
              <span>·</span>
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
          {!isIP(r.host) && (
            <button
              className="btn-ghost h-7 px-2 text-[12px] opacity-0 focus:opacity-100 group-hover:opacity-100"
              onClick={() => onPick(r.id, true)}
              title={t("req.siteFrom", { site: siteOf(r.host) })}
            >
              <Split size={12} /> {t("req.routeSite")}
            </button>
          )}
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

function Detail({
  r,
  routeFirst,
  running,
  onClose,
  onDisconnect,
  onMore,
}: {
  r: Request;
  routeFirst: boolean;
  running: boolean;
  onClose: () => void;
  onDisconnect: () => void;
  onMore: () => void;
}) {
  const { t } = useT();
  const toast = useToast();
  const { countries, lines } = useRouteChoices();
  const site = siteOf(r.host);
  const { data: sites, reload } = usePoll(api.sites, 8000);
  const route = sites?.sites.find((s) => s.domain === site)?.route ?? "off";
  const [busy, setBusy] = useState(false);
  const change = async (via: string) => {
    if (via === route || busy) return;
    setBusy(true);
    try {
      toast.ok(changeText(await api.routeSite({ domain: site, via }), t));
      reload();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const seg = (value: string, label: string): RouteSeg => ({ value, label });
  // Opened from a row's "Route…": go straight to the choice.
  const routeRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!routeFirst || !routeRef.current) return;
    routeRef.current.scrollIntoView({ block: "nearest" });
    routeRef.current.querySelector<HTMLElement>("button:not([disabled]), select")?.focus();
  }, [routeFirst, r.id]);
  const fail = connFailure(r, t);
  const field = (label: string, value: React.ReactNode) => (
    <div className="flex gap-3 py-1.5 text-[12px]">
      <div className="w-20 shrink-0 text-muted">{label}</div>
      <div className="selectable min-w-0 flex-1 break-words">{value}</div>
    </div>
  );
  return (
    <aside
      aria-label={t("req.details")}
      className="card w-[360px] shrink-0 overflow-y-auto p-4 max-[1000px]:absolute max-[1000px]:bottom-10 max-[1000px]:right-10 max-[1000px]:top-0 max-[1000px]:z-10 max-[1000px]:shadow-xl"
    >
      <div className="flex items-start gap-2.5">
        <AppBadge app={r.app} size={28} />
        <div className="min-w-0 flex-1">
          <div className="selectable break-all text-[14px] font-semibold">{r.host || r.dest_ip}</div>
          <div className="truncate text-[12px] text-muted" title={r.process}>
            {r.app || t("req.unknownApp")}
          </div>
        </div>
        <button className="btn-icon" aria-label={t("req.closeDetails")} title={t("req.closeDetails")} onClick={onClose}>
          <X size={14} />
        </button>
      </div>

      <div className="mt-3 flex flex-wrap items-center gap-1">
        {r.chain.map((n, i) => (
          <span key={i} className="flex items-center gap-1">
            {i > 0 && <ArrowRight size={10} className="text-muted" />}
            <span
              className={`rounded px-1.5 py-px text-[12px] ${i === r.chain.length - 1 ? (n === "DIRECT" ? "bg-fg/[0.07]" : "bg-accent/15 font-medium text-accent-ink") : "text-muted"}`}
            >
              {n}
            </span>
          </span>
        ))}
      </div>

      {!isIP(r.host) && (
        <div className="mt-4 rounded-lg" ref={routeRef} data-route-site>
          <div className="text-[13px] font-medium">{t("req.siteFrom", { site })}</div>
          <div className="mb-2 mt-0.5 text-[11px] text-muted">{t("req.siteHint")}</div>
          <RouteControl
            route={route}
            countries={countries}
            lines={lines}
            onChange={change}
            before={[seg("off", t("sites.r.off")), seg("proxy", t("apps.follow")), { ...seg("auto", t("apps.fastest")), disabled: countries.length === 0 }]}
            after={[seg("direct", t("apps.direct"))]}
            extras={[{ value: "reject", label: t("sites.r.rejectLong") }]}
            wrap
          />
        </div>
      )}
      <div className="mt-3 divide-y divide-line/60 border-y border-line/60">
        {field(
          t("req.rule"),
          <span className="inline-flex flex-wrap items-center gap-1.5">
            <span className="font-mono">{r.rule}</span>
            <LayerTag layer={r.layer} t={t} />
          </span>,
        )}
        {field(t("req.state"), r.active ? t("req.openFor", { d: duration(r) }) : t("req.closedAfter", { d: duration(r) }))}
        {field(t("req.started"), clock(r.start))}
        {r.end && field(t("req.ended"), clock(r.end))}
        {field(
          t("req.traffic"),
          <span className="font-mono tabular-nums">
            ↑ {bytes(r.upload)} · ↓ {bytes(r.download)}
          </span>,
        )}
        {field(
          t("req.target"),
          <span className="font-mono">
            {[r.dest_ip, r.dest_port].filter(Boolean).join(":") || "—"} · {r.network}
          </span>,
        )}
        {r.inbound && field(t("req.inbound"), <span className="font-mono">{r.inbound}</span>)}
        {r.process && field(t("req.process"), <span className="font-mono text-[11px]">{r.process}</span>)}
        {fail &&
          field(
            t("req.error"),
            <span className="text-bad" title={fail.raw} data-error-code={r.error_code}>
              {fail.node ? `${fail.node} · ${fail.text}` : fail.text}
            </span>,
          )}
      </div>

      <div className="mt-4 flex flex-wrap gap-2">
        <button className="btn-ghost" onClick={onMore}>
          <Split size={13} />
          {t("route.title")}
        </button>
        {r.active && running && (
          <button className="btn-ghost" onClick={onDisconnect}>
            <X size={13} />
            {t("req.close")}
          </button>
        )}
      </div>
    </aside>
  );
}
