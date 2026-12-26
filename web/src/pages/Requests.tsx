import { changeText, connFailure } from "../errors";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Pause, Play, Radio } from "lucide-react";
import { matchQuery, parseQuery } from "../requests";
import { api, type Request } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { bytes } from "../format";
import { Empty, PageHeader, PageLoad, usePoll, useToast } from "../components/ui";
import { ActiveFilters, count, FilterChips, FilterPopover, FilterSection, FilterSummary, SearchToggle, useDebounced, useStored } from "../components/filters";
import { clock, fromHere, lineName, lineOf, RequestPanel, ruleLine, ruleText, StateMark, stateOf, Target } from "../components/RequestPanel";

const recent = () => api.requests({ limit: 1000 });
const STATES = ["all", "active", "closed", "failed"];
const STATE_LABEL = { active: "req.active", closed: "req.closed", failed: "req.failed" } as const;
// Rows are drawn in blocks; blocks off screen are not laid out
// (content-visibility), so a thousand requests scroll smoothly.
const BLOCK = 50;
// Row heights with their border: a table row, and the two-line row beside
// the details.
const ROW = 34;
const ROW_COMPACT = 49;
const HEADER = 28;
// From this window width the details sit beside the list; below it they
// float over its right side (Tailwind's lg).
const WIDE = "(min-width: 1024px)";
const COLUMNS = "grid grid-cols-[8px_64px_80px_minmax(0,1.6fr)_minmax(0,1fr)_64px] items-center gap-2 px-3 lg:grid-cols-[8px_64px_110px_minmax(0,1.6fr)_minmax(0,1fr)_64px]";

function useWide() {
  const [wide, setWide] = useState(() => window.matchMedia(WIDE).matches);
  useEffect(() => {
    const m = window.matchMedia(WIDE);
    const change = () => setWide(m.matches);
    change();
    m.addEventListener("change", change);
    return () => m.removeEventListener("change", change);
  }, []);
  return wide;
}

export default function Requests() {
  const { status } = useApp();
  const { t } = useT();
  const toast = useToast();
  const running = !!status?.running;
  // The history outlives the core, so it is shown even when Linker is off.
  // Paused, the list stays as it is (no new rows, nothing moves) until
  // resumed.
  const [paused, setPaused] = useState(false);
  const { data, error, reload } = usePoll(recent, 1500, paused);
  // Search and filters, remembered on this device. State is always shown;
  // app, line and rule are in the Filters popover.
  const [q, setQ] = useStored("linker.req.q", "");
  const qd = useDebounced(q);
  const [state, setState] = useStored("linker.req.state", "all", (v) => STATES.includes(v));
  const [app, setApp] = useStored("linker.req.app", "all");
  const [line, setLine] = useStored("linker.req.line", "all");
  const [rule, setRule] = useStored("linker.req.rule", "all");
  const [sel, setSel] = useState<string>();
  const { data: rules } = usePoll(api.rules, 5000);
  // Names for the LAN and tailnet devices requests come from.
  const { data: clients } = usePoll(api.devices, 10000);
  const devices = useMemo(() => {
    const names = new Map<string, string>();
    for (const d of clients?.devices ?? []) for (const ip of [d.ip, ...(d.tailnet?.addresses ?? [])]) if (d.name) names.set(ip, d.name);
    return names;
  }, [clients]);
  const deviceOf = (r: Request) => (r.source_ip && !fromHere(r.source_ip) ? devices.get(r.source_ip) ?? r.source_name : undefined);
  // Who asked: the program, or for another device its name or address.
  const who = (r: Request) => r.app || deviceOf(r) || (r.source_ip && !fromHere(r.source_ip) ? r.source_ip : t("req.unknownApp"));

  const all = useMemo(() => data?.requests ?? [], [data]);
  // Every word must match; -word must not; "a phrase" is one word.
  const terms = useMemo(() => parseQuery(qd), [qd]);
  const needle = terms.length > 0;
  const bySearch = useMemo(() => (needle ? all.filter((r) => matchQuery(terms, r, ruleLine(r, rules))) : all), [all, terms, needle, rules]);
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
  const ruleCounts = facet("rule", (r) => r.rule);
  const rows = useMemo(() => bySearch.filter((r) => keep(r, "")), [bySearch, state, app, line, rule]); // eslint-disable-line react-hooks/exhaustive-deps
  // The filter matches the core's rule; it reads as the profile's line.
  const ruleLabels = new Map<string, string>();
  for (const r of all) if (!ruleLabels.has(r.rule) && ruleLine(r, rules)) ruleLabels.set(r.rule, ruleLine(r, rules)!);
  const ruleLabel = (k: string) => ruleLabels.get(k) ?? (k === "final" ? t("reqd.final") : k || "—");
  const active = [
    app !== "all" && { key: "app", label: app || t("req.unknownApp"), clear: () => setApp("all") },
    line !== "all" && { key: "line", label: lineName(line, t), clear: () => setLine("all") },
    rule !== "all" && { key: "rule", label: ruleLabel(rule), clear: () => setRule("all") },
  ].filter(Boolean) as { key: string; label: string; clear: () => void }[];
  const clear = () => (setQ(""), setState("all"), setApp("all"), setLine("all"), setRule("all"));
  const selected = all.find((r) => r.id === sel);
  const list = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const wide = useWide();
  const selId = selected?.id;
  const open = !!selId;
  const rowOf = useCallback((id?: string) => (id ? list.current?.querySelector<HTMLElement>(`[data-request="${CSS.escape(id)}"]`) : undefined), []);
  const focusRow = useCallback((id?: string) => rowOf(id)?.querySelector("button")?.focus({ preventScroll: true }), [rowOf]);
  // offset is how far a row is below the top of the list's visible part.
  const offset = useCallback((row: HTMLElement) => row.getBoundingClientRect().top - list.current!.getBoundingClientRect().top, []);
  // Opening and closing the details changes the rows' height: the row acted
  // on stays where it was on screen, so the list does not jump.
  const anchor = useRef<{ id: string; y: number }>();
  const hold = useRef((id: string) => {
    const row = rowOf(id);
    anchor.current = row ? { id, y: offset(row) } : undefined;
  }).current;
  // hidden is how far the selected row is above (negative) or below
  // (positive) what can be seen; 0 when it can be.
  const hidden = useCallback(() => {
    const row = rowOf(selId);
    if (!row) return 0;
    const top = offset(row) - (open ? 0 : HEADER);
    if (top < 0) return top;
    return Math.max(0, offset(row) + row.offsetHeight - list.current!.clientHeight);
  }, [rowOf, offset, selId, open]);
  const seen = useRef(true);
  const reveal = useCallback(() => {
    const d = hidden();
    if (d && list.current) list.current.scrollTop += d;
    seen.current = true;
  }, [hidden]);
  useLayoutEffect(() => {
    const at = anchor.current;
    const row = rowOf(at?.id);
    anchor.current = undefined;
    if (!at || !row) return;
    const y = Math.max(open ? 0 : HEADER, Math.min(at.y, list.current!.clientHeight - row.offsetHeight));
    list.current!.scrollTop += offset(row) - y;
  }, [open]); // eslint-disable-line react-hooks/exhaustive-deps
  useLayoutEffect(reveal, [selId, wide]); // eslint-disable-line react-hooks/exhaustive-deps
  // New requests push rows down: a selected row that was in view stays so.
  // One the person scrolled away from is left alone.
  useLayoutEffect(() => {
    if (seen.current) reveal();
  }, [rows]); // eslint-disable-line react-hooks/exhaustive-deps

  const pick = useRef((id: string, keyboard: boolean) => {
    hold(id);
    setSel((cur) => (cur === id ? undefined : id));
    // Opened by keyboard: focus goes into the details.
    if (keyboard) setTimeout(() => panel.current?.focus(), 0);
  }).current;
  const dismiss = () => {
    if (selId) hold(selId);
    setSel(undefined);
    focusRow(selId);
  };
  useEffect(() => {
    if (!selId) return;
    const key = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      const el = e.target as HTMLElement;
      // Dialogs, popovers and fields keep their own keys.
      if (document.querySelector("[role=dialog][aria-modal=true]") || el.closest?.("[role=dialog], input, textarea, select")) return;
      if (e.key === "Escape") {
        e.preventDefault();
        dismiss();
        return;
      }
      if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
      if (el.closest?.("[data-panel-body]")) return; // scrolls the details
      e.preventDefault();
      const i = rows.findIndex((r) => r.id === selId);
      const next = rows[i < 0 ? 0 : Math.min(rows.length - 1, Math.max(0, i + (e.key === "ArrowDown" ? 1 : -1)))];
      if (!next) return;
      setSel(next.id);
      if (!panel.current?.contains(document.activeElement)) focusRow(next.id);
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  });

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
        <button className="btn-ghost whitespace-nowrap" aria-pressed={paused} onClick={() => setPaused(!paused)} data-testid="req-pause">
          {paused ? <Play size={14} /> : <Pause size={14} />} {paused ? t("req.resume") : t("req.pause")}
        </button>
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
              <FilterChips compact label={t("req.fLine")} value={line} onChange={setLine} options={lines.map(([k, n]) => ({ key: k, label: lineName(k, t), count: n }))} />
            </FilterSection>
            <FilterSection label={t("req.fRule")}>
              <FilterChips
                compact
                label={t("req.fRule")}
                value={rule}
                onChange={setRule}
                max={6}
                options={ruleCounts.map(([k, n]) => ({ key: k, label: <span className="truncate font-mono text-[11px]">{ruleLabel(k)}</span>, title: ruleLabel(k), count: n }))}
              />
            </FilterSection>
          </FilterPopover>
        </div>
        <ActiveFilters items={active} />
        <FilterSummary active={state !== "all" || active.length > 0 || needle} onClear={clear} text={t("req.shown", { n: rows.length, total: all.length })} />
        {paused && (
          <div className="text-[12px] text-muted" role="status" data-testid="req-paused">
            {t("req.pausedNote")}
          </div>
        )}
      </div>
      <div className="relative flex min-h-0 flex-1 gap-3 px-10 pb-4">
        <div className={open && wide ? "w-[clamp(340px,40%,420px)] min-w-0 shrink-0" : "min-w-0 flex-1"}>
          {!data ? (
            <PageLoad error={error} onRetry={reload} />
          ) : rows.length === 0 ? (
            <Empty icon={<Radio size={28} />} title={all.length ? t("req.noMatch") : t("req.empty")}>
              {all.length ? t("req.noMatchHint") : running ? t("req.emptyOn") : t("req.emptyOff")}
            </Empty>
          ) : (
            <div
              ref={list}
              className="card h-full overflow-y-auto overflow-x-hidden"
              style={{ overflowAnchor: "none" }}
              onScroll={() => (seen.current = hidden() === 0)}
              data-request-list
            >
              {!open && (
                <div aria-hidden="true" className={`${COLUMNS} sticky top-0 z-[1] border-b border-line bg-panel text-[11px] text-muted`} style={{ height: HEADER }}>
                  <span />
                  <span>{t("reqd.time")}</span>
                  <span className="truncate">{t("req.fApp")}</span>
                  <span className="truncate">{t("reqd.target")}</span>
                  <span className="truncate">{t("req.fLine")}</span>
                  <span className="truncate text-right">{t("req.traffic")}</span>
                </div>
              )}
              <div role="list">
                {Array.from({ length: Math.ceil(rows.length / BLOCK) }, (_, i) => (
                  <div key={i} style={{ contentVisibility: "auto", containIntrinsicSize: `${Math.min(BLOCK, rows.length - i * BLOCK) * (open ? ROW_COMPACT : ROW)}px` }}>
                    {rows.slice(i * BLOCK, (i + 1) * BLOCK).map((r) => (
                      <Row key={r.id} r={r} who={who(r)} rule={ruleText(r, rules, t)} selected={r.id === sel} compact={open} covered={open && !wide} onPick={pick} />
                    ))}
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
        {selected && (
          <RequestPanel
            ref={panel}
            r={selected}
            rules={rules}
            running={running}
            appLabel={who(selected)}
            device={deviceOf(selected)}
            floating={!wide}
            onClose={dismiss}
            onDisconnect={() => close(selected.id)}
          />
        )}
      </div>
    </>
  );
}

// Row is redrawn only when what it shows changed: the list is polled every
// 1.5 seconds. It is a table row, or beside the details two lines; covered
// keeps those left of the details floating over the list.
const Row = memo(
  function Row({ r, who, rule, selected, compact, covered, onPick }: { r: Request; who: string; rule: string; selected: boolean; compact: boolean; covered: boolean; onPick: (id: string, keyboard: boolean) => void }) {
    const { t } = useT();
    const fail = connFailure(r, t);
    const line = lineName(lineOf(r), t);
    const quiet = selected ? "text-fg/75" : "text-muted";
    const time = <span className={`shrink-0 font-mono text-[11px] tabular-nums ${quiet}`}>{clock(r.start)}</span>;
    const traffic = bytes(r.upload + r.download);
    return (
      <div role="listitem" aria-current={selected || undefined} data-request={r.id} className="border-b border-line/60">
        <button
          // detail is 0 for a click made by Enter or Space.
          onClick={(e) => onPick(r.id, e.detail === 0)}
          className={`${compact ? "flex items-center gap-2 px-3" : COLUMNS} w-full text-left focus-visible:outline focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent ${selected ? "bg-accent/10 shadow-[inset_3px_0_0_rgb(var(--accent))]" : "hover:bg-fg/[0.02]"}`}
          // The details float 8px inside the list's edge; see RequestPanel.
          style={{ height: (compact ? ROW_COMPACT : ROW) - 1, paddingRight: covered ? "min(336px, calc(100% - 210px))" : undefined }}
          title={rule}
        >
          <StateMark r={r} />
          {compact ? (
            <span className="min-w-0 flex-1">
              <span className="flex items-center gap-2">
                <Target r={r} className="flex-1 text-[12px]" />
                {time}
              </span>
              {/* The app takes at most two fifths and the line the rest; why it
                  failed stays, and in the narrow strip the app leaves it room. */}
              <span className="flex items-center gap-2 text-[11px]" title={`${who} → ${line}${fail ? ` · ${fail.text}` : ""}`}>
                <span className={`flex min-w-0 flex-1 ${quiet}`}>
                  {!(covered && fail) && (
                    <>
                      <span className="max-w-[40%] shrink-0 truncate">{who}</span>
                      <span className="shrink-0 px-1">→</span>
                    </>
                  )}
                  <span className="min-w-0 truncate">{line}</span>
                </span>
                <span className={`max-w-full shrink-0 truncate ${fail ? "font-semibold" : `font-mono tabular-nums ${quiet}`}`}>{fail ? fail.text : traffic}</span>
              </span>
            </span>
          ) : (
            <>
              {time}
              <span className="truncate text-[11px]" title={who}>{who}</span>
              <Target r={r} className="text-[12px]" />
              {/* A failed row names the line and why, one under the other:
                  side by side both would be cut off in a narrow window. */}
              <span className="min-w-0 text-[11px] leading-[14px]" title={fail ? `${line} · ${fail.text}` : line}>
                <span className="block truncate">{line}</span>
                {fail && <span className="block truncate text-[10px] font-semibold leading-[13px]">{fail.text}</span>}
              </span>
              <span className={`truncate text-right font-mono text-[11px] tabular-nums ${quiet}`}>{traffic}</span>
            </>
          )}
        </button>
      </div>
    );
  },
  (a, b) =>
    a.selected === b.selected &&
    a.compact === b.compact &&
    a.covered === b.covered &&
    a.onPick === b.onPick &&
    a.who === b.who &&
    a.rule === b.rule &&
    a.r.id === b.r.id &&
    a.r.active === b.r.active &&
    a.r.upload === b.r.upload &&
    a.r.download === b.r.download &&
    a.r.error === b.r.error &&
    a.r.error_code === b.r.error_code &&
    a.r.dest_ip === b.r.dest_ip,
);
