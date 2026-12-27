import { changeText, connFailure } from "../errors";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ChevronRight, Layers, Pause, Play, Radio } from "lucide-react";
import { appTotals, drawnFrom, drawnRows, listRows, matchQuery, parseQuery, rowShift } from "../requests";
import { api, type Request } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { bytes, speed } from "../format";
import { Empty, PageHeader, PageLoad, Segmented, usePoll, useToast } from "../components/ui";
import { ActiveFilters, count, FilterChips, FilterPopover, FilterSection, FilterSummary, SearchToggle, useDebounced, useStored } from "../components/filters";
import { clock, fromHere, lineName, lineOf, RequestPanel, ruleLine, ruleText, StateMark, stateOf, Target } from "../components/RequestPanel";

const recent = () => api.requests({ limit: 1000 });
const STATES = ["all", "active", "closed", "failed"];
const STATE_LABEL = { active: "req.active", closed: "req.closed", failed: "req.failed" } as const;
// Row heights with their border: a table row, and the two-line row beside
// the details. They are fixed, so the list knows which rows are in view and
// draws only those: with requests coming in all 1000 move at every poll.
const ROW = 34;
const ROW_COMPACT = 49;
const HEADER = 28;
// From this window width the details sit beside the list; below it they
// float over its right side (Tailwind's lg).
const WIDE = "(min-width: 1024px)";
const COLUMNS = "grid grid-cols-[8px_64px_80px_minmax(0,1.6fr)_minmax(0,1fr)_72px] items-center gap-2 px-3 lg:grid-cols-[8px_64px_110px_minmax(0,1.6fr)_minmax(0,1fr)_72px]";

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
  // resumed; repeats next to each other fold into one row with ×N.
  const [paused, setPaused] = useState(false);
  const [fold, setFold] = useStored("linker.req.fold", "on", (v) => v === "on" || v === "off");
  // Connections lists each request; By app sums them per app with live
  // speeds, and a click opens that app's connections.
  const [view, setView] = useStored("linker.req.view", "list", (v) => v === "list" || v === "apps");
  const [appSort, setAppSort] = useStored("linker.req.appSort", "speed", (v) => v === "speed" || v === "total");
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
  const { matched, stateCounts, apps, lines, ruleCounts } = useMemo(() => {
    const facet = (skip: string, key: (r: Request) => string) => {
      const c = count(
        bySearch.filter((r) => keep(r, skip)),
        key,
      );
      return [...c.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
    };
    return {
      matched: bySearch.filter((r) => keep(r, "")),
      stateCounts: new Map(facet("state", stateOf)),
      apps: facet("app", (r) => r.app ?? ""),
      lines: facet("line", lineOf),
      ruleCounts: facet("rule", (r) => r.rule),
    };
  }, [bySearch, state, app, line, rule]); // eslint-disable-line react-hooks/exhaustive-deps
  const shown = useMemo(() => listRows(matched, fold === "on"), [matched, fold]);
  const { rows, at } = shown;
  // The filter matches the core's rule; it reads as the profile's line.
  const ruleLabels = useMemo(() => {
    const m = new Map<string, string>();
    for (const r of all) if (!m.has(r.rule) && ruleLine(r, rules)) m.set(r.rule, ruleLine(r, rules)!);
    return m;
  }, [all, rules]);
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
  // The row that shows the selected request: a newer repeat may have folded
  // it into its own row.
  const selRow = selId === undefined ? undefined : at.get(selId);
  const rowHeight = open ? ROW_COMPACT : ROW;
  const header = open ? 0 : HEADER;
  // What the handlers below go by: the list as it was last drawn.
  const geo = useRef({ rows, at, selRow, rowHeight, header });

  // from is the first row drawn and fit how many the list has room for.
  const [win, setWin] = useState({ from: 0, fit: 20 });
  const inView = useRef<string[]>([]); // the keys of the rows in view, top first
  const look = useCallback(() => {
    const el = list.current;
    if (!el) return;
    const g = geo.current;
    const top = Math.floor(el.scrollTop / g.rowHeight);
    const fit = Math.ceil(el.clientHeight / g.rowHeight) + 1;
    const from = drawnFrom(el.scrollTop, g.rowHeight);
    inView.current = g.rows.slice(top, top + fit).map((x) => x.key);
    setWin((w) => (w.from === from && w.fit === fit ? w : { from, fit }));
  }, []);
  // New requests come in above the ones being read (scrolled down, or with
  // the keyboard on a row): those stay where they are. The part drawn moves
  // along before the page is drawn, or the focused row would be taken out.
  const [drawn, setDrawn] = useState(shown);
  const moved = useRef(0);
  if (drawn !== shown) {
    const el = list.current;
    const focus = el?.querySelector<HTMLElement>("[data-row-key] :focus-visible")?.closest<HTMLElement>("[data-row-key]")?.dataset.rowKey;
    const by = el && (el.scrollTop > 0 || focus) ? rowShift(drawn.rows, rows, [focus, ...inView.current]) : 0;
    moved.current = by;
    if (by) setWin({ ...win, from: Math.max(0, win.from + by) });
    setDrawn(shown);
  }
  const [start, end] = drawnRows(win.from, win.fit, rows.length);

  // Opening and closing the details changes the rows' height: the row acted
  // on stays where it was on screen, so the list does not jump.
  const anchor = useRef<{ id: string; y: number }>();
  const hold = useCallback((id: string) => {
    const g = geo.current;
    const i = g.at.get(id);
    anchor.current = i === undefined || !list.current ? undefined : { id, y: g.header + i * g.rowHeight - list.current.scrollTop };
  }, []);
  // hidden is how far the selected row is above (negative) or below
  // (positive) what can be seen; 0 when it can be.
  const hidden = useCallback(() => {
    const g = geo.current;
    if (g.selRow === undefined || !list.current) return 0;
    const top = g.selRow * g.rowHeight - list.current.scrollTop;
    if (top < 0) return top;
    return Math.max(0, g.header + top + g.rowHeight - list.current.clientHeight);
  }, []);
  const seen = useRef(true);
  const reveal = useCallback(() => {
    const d = hidden();
    if (d && list.current) list.current.scrollTop += d;
    seen.current = true;
  }, [hidden]);
  // The effects below run in this order: the list as drawn, where the rows
  // being read went, the row acted on, the selected row, then what is in view.
  useLayoutEffect(() => {
    geo.current = { rows, at, selRow, rowHeight, header };
  });
  useLayoutEffect(() => {
    if (list.current && moved.current) list.current.scrollTop += moved.current * rowHeight;
    moved.current = 0;
  }, [shown]); // eslint-disable-line react-hooks/exhaustive-deps
  useLayoutEffect(() => {
    const a = anchor.current;
    const i = a && at.get(a.id);
    anchor.current = undefined;
    if (!a || i === undefined || !list.current) return;
    const y = Math.max(header, Math.min(a.y, list.current.clientHeight - rowHeight));
    list.current.scrollTop = header + i * rowHeight - y;
  }, [open]); // eslint-disable-line react-hooks/exhaustive-deps
  useLayoutEffect(reveal, [selId, wide]); // eslint-disable-line react-hooks/exhaustive-deps
  // New requests push rows down: a selected row that was in view stays so.
  // One the person scrolled away from is left alone.
  useLayoutEffect(() => {
    if (seen.current) reveal();
  }, [shown]); // eslint-disable-line react-hooks/exhaustive-deps
  const listed = !!data && view === "list" && rows.length > 0;
  useLayoutEffect(look, [look, shown, open, selId, wide, listed]);
  useEffect(() => {
    if (!listed || !list.current) return;
    const size = new ResizeObserver(look);
    size.observe(list.current);
    return () => size.disconnect();
  }, [look, listed]);
  // focusRow gives a row the keyboard's focus once it is drawn.
  const toFocus = useRef<string>();
  const focusRow = (id?: string) => (toFocus.current = id);
  useLayoutEffect(() => {
    if (toFocus.current === undefined) return;
    const i = at.get(toFocus.current);
    const row = i === undefined ? undefined : list.current?.querySelector<HTMLElement>(`[data-row-key="${CSS.escape(rows[i].key)}"] button`);
    row?.focus({ preventScroll: true });
    if (row || i === undefined || !list.current) toFocus.current = undefined;
  });

  const pick = useCallback(
    (id: string, selected: boolean, keyboard: boolean) => {
      hold(id);
      setSel(selected ? undefined : id);
      // Opened by keyboard: focus goes into the details.
      if (keyboard) setTimeout(() => panel.current?.focus(), 0);
    },
    [hold],
  );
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
      const next = rows[selRow === undefined ? 0 : Math.min(rows.length - 1, Math.max(0, selRow + (e.key === "ArrowDown" ? 1 : -1)))];
      if (!next || at.get(next.r.id) === selRow) return;
      setSel(next.r.id);
      if (!panel.current?.contains(document.activeElement)) focusRow(next.r.id);
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  });
  // By app has no rows to select: the details close.
  const show = (v: string) => {
    if (v !== "list") setSel(undefined);
    setView(v);
  };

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
      <PageHeader full title={t("req.title")} subtitle={t("req.subtitle")}>
        <Segmented
          compact
          value={view}
          onChange={show}
          options={[
            { value: "list", label: t("req.viewList") },
            { value: "apps", label: t("req.viewApps") },
          ]}
        />
        {view === "list" && (
          <button
            className={`btn-ghost whitespace-nowrap ${fold === "on" ? "text-accent-ink" : ""}`}
            aria-pressed={fold === "on"}
            title={t("req.foldHint")}
            onClick={() => setFold(fold === "on" ? "off" : "on")}
            data-testid="req-fold"
          >
            <Layers size={14} /> {t("req.fold")}
          </button>
        )}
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
        <FilterSummary active={state !== "all" || active.length > 0 || needle} onClear={clear} text={t("req.shown", { n: matched.length, total: all.length })} />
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
          ) : view === "apps" && matched.length > 0 ? (
            <AppList requests={matched} sort={appSort as "speed" | "total"} onSort={setAppSort} onPick={(a) => (setApp(a), show("list"))} />
          ) : rows.length === 0 ? (
            <Empty icon={<Radio size={28} />} title={all.length ? t("req.noMatch") : t("req.empty")}>
              {all.length ? t("req.noMatchHint") : running ? t("req.emptyOn") : t("req.emptyOff")}
            </Empty>
          ) : (
            <div
              ref={list}
              className="h-full overflow-y-auto overflow-x-hidden border-t border-line"
              style={{ overflowAnchor: "none" }}
              onScroll={() => ((seen.current = hidden() === 0), look())}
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
              <div role="list" style={{ height: rows.length * rowHeight, paddingTop: start * rowHeight }}>
                {rows.slice(start, end).map(({ r, key }, i) => (
                  <Row
                    key={key}
                    id={key}
                    r={r}
                    at={start + i + 1}
                    of={rows.length}
                    who={who(r)}
                    rule={ruleText(r, rules, t)}
                    selected={start + i === selRow}
                    compact={open}
                    covered={open && !wide}
                    onPick={pick}
                  />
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
interface RowProps {
  id: string; // ListRow.key
  r: Request;
  at: number; // its place among all of them, from 1
  of: number;
  who: string;
  rule: string;
  selected: boolean;
  compact: boolean;
  covered: boolean;
  onPick: (id: string, selected: boolean, keyboard: boolean) => void;
}

const Row = memo(
  function Row({ id, r, at, of, who, rule, selected, compact, covered, onPick }: RowProps) {
    const { t } = useT();
    const fail = connFailure(r, t);
    const line = lineName(lineOf(r), t);
    const quiet = selected ? "text-fg/75" : "text-muted";
    const time = <span className={`shrink-0 font-mono text-[11px] tabular-nums ${quiet}`}>{clock(r.start)}</span>;
    const traffic = bytes(r.upload + r.download);
    const live = r.active && ((r.up_bps ?? 0) > 0 || (r.down_bps ?? 0) > 0) ? <LiveSpeed up={r.up_bps ?? 0} down={r.down_bps ?? 0} /> : undefined;
    const target = (
      <>
        <Target r={r} className="text-[12px]" />
        {(r.count ?? 0) > 1 && (
          <span className="shrink-0 rounded bg-fg/[0.07] px-1 font-mono text-[10px] tabular-nums" title={t("req.repeats", { n: r.count ?? 0 })} data-testid="req-count">
            ×{r.count}
          </span>
        )}
      </>
    );
    return (
      <div role="listitem" aria-posinset={at} aria-setsize={of} aria-current={selected || undefined} data-request={r.id} data-row-key={id} className="border-b border-line/60">
        <button
          // detail is 0 for a click made by Enter or Space.
          onClick={(e) => onPick(r.id, selected, e.detail === 0)}
          className={`${compact ? "flex items-center gap-2 px-3" : COLUMNS} w-full text-left focus-visible:outline focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent ${selected ? "bg-accent/10 shadow-[inset_3px_0_0_rgb(var(--accent))]" : "hover:bg-fg/[0.02]"}`}
          // The details float 8px inside the list's edge; see RequestPanel.
          style={{ height: (compact ? ROW_COMPACT : ROW) - 1, paddingRight: covered ? "min(336px, calc(100% - 210px))" : undefined }}
          title={rule}
        >
          <StateMark r={r} />
          {compact ? (
            <span className="min-w-0 flex-1">
              <span className="flex items-center gap-2">
                <span className="flex min-w-0 flex-1 items-center gap-1.5">{target}</span>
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
                <span className={`max-w-full shrink-0 truncate ${fail ? "text-bad" : `font-mono tabular-nums ${quiet}`}`}>{fail ? fail.text : !live ? traffic : covered ? live : <>{traffic} · {live}</>}</span>
              </span>
            </span>
          ) : (
            <>
              {time}
              <span className="truncate text-[11px]" title={who}>{who}</span>
              <span className="flex min-w-0 items-center gap-1.5">{target}</span>
              {/* A failed row names the line and why, one under the other:
                  side by side both would be cut off in a narrow window. */}
              <span className="min-w-0 text-[11px] leading-[14px]" title={fail ? `${line} · ${fail.text}` : line}>
                <span className="block truncate">{line}</span>
                {fail && <span className="block truncate text-[10px] leading-[13px] text-bad">{fail.text}</span>}
              </span>
              <span className={`min-w-0 text-right font-mono text-[11px] leading-[14px] tabular-nums ${quiet}`}>
                <span className="block truncate">{traffic}</span>
                {live && <span className="block truncate text-[10px] leading-[13px]">{live}</span>}
              </span>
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
    a.id === b.id &&
    a.at === b.at &&
    a.of === b.of &&
    a.r.id === b.r.id &&
    a.r.count === b.r.count &&
    a.r.up_bps === b.r.up_bps &&
    a.r.down_bps === b.r.down_bps &&
    a.r.active === b.r.active &&
    a.r.upload === b.r.upload &&
    a.r.download === b.r.download &&
    a.r.error === b.r.error &&
    a.r.error_code === b.r.error_code &&
    a.r.dest_ip === b.r.dest_ip,
);

// LiveSpeed is an open connection's speed now, of the busier direction (the
// column has room for one); both are in its title.
function LiveSpeed({ up, down }: { up: number; down: number }) {
  const { t } = useT();
  return (
    <span className="whitespace-nowrap" title={`${t("req.speedNow")}: ↑${speed(up)} ↓${speed(down)}`} data-testid="req-speed">
      {down >= up ? `↓${speed(down)}` : `↑${speed(up)}`}
    </span>
  );
}

const APP_COLUMNS = "grid grid-cols-[minmax(0,1fr)_96px_72px_14px] items-center gap-3 px-3";

// AppList sums the requests the filters leave by app: open connections,
// live speed and bytes.
function AppList({ requests, sort, onSort, onPick }: { requests: Request[]; sort: "speed" | "total"; onSort: (v: "speed" | "total") => void; onPick: (app: string) => void }) {
  const { t } = useT();
  const apps = useMemo(() => appTotals(requests, sort), [requests, sort]);
  return (
    <div className="flex h-full flex-col gap-2" data-testid="req-apps">
      <div className="flex shrink-0 items-center justify-between gap-3 text-[12px] text-muted">
        <span>{t("req.appsNote")}</span>
        <Segmented
          compact
          value={sort}
          onChange={onSort}
          options={[
            { value: "speed", label: t("req.sortSpeed") },
            { value: "total", label: t("req.sortTotal") },
          ]}
        />
      </div>
      <div className="card min-h-0 overflow-y-auto overflow-x-hidden" role="list">
        {apps.map((a) => (
          <div key={a.app} role="listitem" className="border-b border-line/60 last:border-0">
            <button
              onClick={() => onPick(a.app)}
              title={t("req.appOpenList", { app: a.app || t("req.unknownApp") })}
              className={`${APP_COLUMNS} w-full py-2 text-left hover:bg-fg/[0.02] focus-visible:outline focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent`}
              data-req-app={a.app}
            >
              <span className="min-w-0">
                <span className="block truncate text-[12px] font-medium">{a.app || t("req.unknownApp")}</span>
                <span className="flex items-center gap-1.5 text-[11px] text-muted">
                  {a.active > 0 && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-good" />}
                  <span className="truncate">{t("req.appCounts", { open: a.active, n: a.requests })}</span>
                </span>
              </span>
              <span className="text-right font-mono text-[11px] tabular-nums" data-testid="req-app-speed">
                {a.upBps + a.downBps > 0 ? (
                  <>
                    <span className="block">↓{speed(a.downBps)}</span>
                    <span className="block text-muted">↑{speed(a.upBps)}</span>
                  </>
                ) : (
                  <span className="text-muted">—</span>
                )}
              </span>
              <span className="text-right font-mono text-[11px] tabular-nums text-muted">
                <span className="block">{bytes(a.up + a.down)}</span>
                <span className="block text-[10px]">{t("req.appTotal")}</span>
              </span>
              <ChevronRight size={14} className="text-muted" />
            </button>
          </div>
        ))}
      </div>
    </div>
  );
}
