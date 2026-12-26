import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ClipboardPaste, Crosshair, Download, Layers, Link2, Loader2, Pencil, Plus, RefreshCw, Rss, Server, Share2, SlidersHorizontal, Trash2 } from "lucide-react";
import { api, type NodeInfo, type Subscription, type SubscriptionUsage } from "../../api";
import { useApp } from "../../state";
import { useT, type T } from "../../i18n";
import { changeText, delayFailure, reasonText } from "../../errors";
import { countryName, placeOf } from "../../region";
import { autoMember, exitPath, mainGroup } from "../../simple";
import { ago, Modal, PageHeader, Segmented, Switch, usePoll, useToast } from "../../components/ui";
import { ActiveFilters, count, currentBar, currentTint, CurrentTag, DelayCell, FilterChips, FilterPopover, FilterSection, FilterSummary, popoverClass, SearchToggle, useDebounced, usePopover, useStored } from "../../components/filters";
import { Flag } from "../../components/Flag";
import { AddSubscriptionDialog, ImportDialog } from "../../components/dialogs";
import { alertText, PlanBar, planText } from "../../components/SubPlan";
import { bytes } from "../../format";
import { SubscriptionEditor } from "../../components/SubscriptionEditor";
import { EditOverride, nodeMarks, OverrideMark, OverridesDialog, OverridesLink, SCOPE_ALL, subScope } from "../../components/Overrides";
import { ExportDialog, ShareDialog } from "../../components/NodeExport";
import { CheckButton, ServiceTags, UnlockNotes, useUnlock, works } from "../../components/Unlock";
import { MenuButton, MenuItem, menuSep } from "./Menu";

const ALL = "all";
const MANUAL = "profile";
const UNKNOWN = "?";

type Row = {
  name: string;
  nick?: string;
  code: string;
  place: string;
  label: string;
  measured: boolean;
  region: string;
  regionLabel: string;
  source: string; // "profile" or "subscription:<name>"
  sourceLabel: string;
  off: boolean; // its source is not in use
  outside: boolean; // not a choice of the main group
  text: string;
};

const updatedAgo = (t: T, iso?: string) => (iso ? ago(iso, t) : t("sub.never"));

const subName = (id: string) => id.replace(/^subscription:/, "");

// NodesTab: the sources of lines (subscriptions and the lines added by
// hand) as a list, then their lines by place. A source row filters the
// lines (only what is shown); its switch says whether its lines are used
// for choosing a line and Automatic (what Linker really does).
export default function NodesTab({ tabs }: { tabs: ReactNode }) {
  const { status, refresh, delays, runTest, testing, regions } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const group = mainGroup(status);
  const auto = autoMember(status);
  const nicks = status?.nicknames ?? {};

  const nodesPoll = usePoll(api.nodes, 30000);
  const subsPoll = usePoll(api.subscriptions, 10000);
  const ovr = usePoll(api.overrides, 30000);
  const nodes = nodesPoll.data?.nodes;
  const subs = subsPoll.data;
  const reloadAll = () => (nodesPoll.reload(), subsPoll.reload(), refresh());

  const [dialog, setDialog] = useState<"import" | "sub" | "export">();
  const [subURL, setSubURL] = useState("");
  const [editing, setEditing] = useState<Subscription>();
  const [scope, setScope] = useState<string>();
  const [override, setOverride] = useState<string>();
  const [sharing, setSharing] = useState<string>();
  const [viaFor, setViaFor] = useState<string>();
  const [renaming, setRenaming] = useState<string>();
  const [updating, setUpdating] = useState<string>();
  // The source being turned on or off and the state asked for. Turning
  // one restarts the core, which can take seconds (enhanced mode): the
  // switch shows the new state with a spinner meanwhile, and every source
  // switch waits, so presses don't queue reloads behind each other.
  // After the answer it stays until the next status, which shows the change.
  const [switching, setSwitching] = useState<{ id: string; on: boolean; done?: boolean }>();
  useEffect(() => setSwitching((x) => (x?.done ? undefined : x)), [status]);
  // If the status refresh after the answer fails, `status` never changes:
  // release the switch after a while so the source toggles are not stuck.
  useEffect(() => {
    if (!switching?.done) return;
    const id = setTimeout(() => setSwitching((x) => (x?.done ? undefined : x)), 6000);
    return () => clearTimeout(id);
  }, [switching]);

  // Sources, in the daemon's order (lines added by hand first). Whether
  // each is in use: enabled, or for an older Linker, lines_from.
  // A subscription the daemon could not list (its profile does not
  // resolve now) still gets its card, so it can be edited or removed.
  const sources = useMemo(() => {
    const out = (status?.sources ?? []).map((s) => ({ ...s, on: s.enabled ?? (!status?.lines_from || status.lines_from === s.id) }));
    for (const sb of subsPoll.data ?? []) {
      const id = subScope(sb.name);
      if (!out.some((x) => x.id === id)) out.push({ id, name: sb.name, lines: sb.nodes, enabled: true, on: true });
    }
    return out;
  }, [status?.sources, status?.lines_from, subsPoll.data]);
  const onIds = new Set(sources.filter((s) => s.on).map((s) => s.id));
  const sourceLabel = (id: string) => (id === MANUAL ? t("loc.manual") : subName(id));

  // The lines: the main group's lines, and those of sources turned off
  // (left out of the main group, still shown so they can come back).
  const groupNames = useMemo(() => new Set((status?.groups ?? []).map((g) => g.name)), [status?.groups]);
  const inMain = useMemo(() => new Set((group?.members ?? []).filter((m) => !groupNames.has(m))), [group?.members, groupNames]);
  const all = useMemo<Row[]>(
    () =>
      (nodes ?? [])
        .map((n) => {
          const p = placeOf(n.name, lang, regions[n.name]?.country, regions[n.name]?.city);
          const src = n.source.startsWith("subscription:") ? n.source : MANUAL;
          const nick = nicks[n.name];
          return {
            name: n.name,
            nick,
            ...p,
            region: p.code || UNKNOWN,
            regionLabel: p.code ? countryName(p.code, lang) : p.place,
            source: src,
            sourceLabel: sourceLabel(src),
            off: !onIds.has(src) && onIds.size > 0,
            // Neither in the main group nor of a source turned off: used by
            // other groups only (shown so it can be shared, chained or fixed).
            outside: !inMain.has(n.name) && !(!onIds.has(src) && onIds.size > 0),
            text: `${n.name} ${nick ?? ""} ${p.place} ${p.label} ${regions[n.name]?.ip ?? ""}`.toLowerCase(),
          };
        }),
    // nicks and the sets are new objects each poll; their content is what matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [nodes, inMain, lang, regions, JSON.stringify(nicks), JSON.stringify([...onIds]), t],
  );
  const nodeMap = useMemo(() => new Map((nodes ?? []).map((n) => [n.name, n])), [nodes]);

  // What is shown: the source being browsed, region, search, "works with".
  const [browseS, browse] = useStored("linker.loc.source", ALL);
  const browsing = browseS !== ALL && sources.some((s) => s.id === browseS) ? browseS : ALL;
  const [region, pickRegion] = useStored("linker.loc.region", ALL);
  const [q, setQ] = useStored("linker.loc.q", "");
  const qd = useDebounced(q);
  const [sortS, setSort] = useStored("linker.loc.sort", "default", (v) => ["default", "speed"].includes(v));
  const sort = sortS as "default" | "speed";
  const unlockOn = !!status?.features?.unlock;
  const unl = useUnlock(unlockOn, !!status?.running);
  const unlockResults = unlockOn ? unl.data?.results : undefined;
  const targets = useMemo(() => (unlockOn ? (unl.data?.targets ?? []) : []), [unlockOn, unl.data?.targets]);
  const [worksWith, pickWorks] = useStored("linker.loc.works", ALL);
  const clear = () => (browse(ALL), pickRegion(ALL), pickWorks(ALL), setQ(""));

  const needle = qd.trim().toLowerCase();
  const base = useMemo(() => all.filter((r) => (browsing === ALL || r.source === browsing) && (!needle || r.text.includes(needle))), [all, browsing, needle]);
  const worksOptions = useMemo(
    () => targets.filter((tg) => Object.values(unlockResults ?? {}).some((m) => m[tg.id])).map((tg) => [tg.id, tg.name] as [string, string]),
    [targets, unlockResults],
  );
  const worksOn = worksWith !== ALL && worksOptions.some(([k]) => k === worksWith) ? worksWith : ALL;
  const worksOk = (r: Row, svc = worksOn) => svc === ALL || works(unlockResults?.[r.name]?.[svc]);
  const regionCounts = useMemo(() => count(base.filter((r) => worksOk(r)), (r) => r.region), [base, worksOn, unlockResults]); // eslint-disable-line react-hooks/exhaustive-deps
  const regionOptions = useMemo(
    () =>
      [...new Map(all.map((r) => [r.region, r.regionLabel])).entries()].sort(
        (a, b) => (a[0] === UNKNOWN ? 1 : 0) - (b[0] === UNKNOWN ? 1 : 0) || (regionCounts.get(b[0]) ?? 0) - (regionCounts.get(a[0]) ?? 0) || a[1].localeCompare(b[1]),
      ),
    [all, regionCounts],
  );
  const regionOn = region !== ALL && regionOptions.some(([k]) => k === region) ? region : ALL;
  const worksCounts = useMemo(() => {
    const left = base.filter((r) => regionOn === ALL || r.region === regionOn);
    return new Map(worksOptions.map(([k]) => [k, left.filter((r) => worksOk(r, k)).length]));
  }, [base, regionOn, worksOptions, unlockResults]); // eslint-disable-line react-hooks/exhaustive-deps
  const rows = useMemo(() => {
    const out = base.filter((r) => (regionOn === ALL || r.region === regionOn) && worksOk(r));
    if (sort === "speed") {
      const speedOf = (name: string) => {
        const d = delays[name];
        return d?.error ? 1e9 : (d?.ms ?? 1e8);
      };
      out.sort((a, b) => speedOf(a.name) - speedOf(b.name));
    }
    return out;
  }, [base, regionOn, sort, delays, worksOn, unlockResults]); // eslint-disable-line react-hooks/exhaustive-deps
  // Lines by region; the ones that failed their last test fold away.
  const sections = useMemo(() => {
    const m = new Map<string, { label: string; code: string; rows: Row[] }>();
    for (const r of rows) {
      const s = m.get(r.region) ?? { label: r.regionLabel, code: r.code, rows: [] };
      s.rows.push(r);
      m.set(r.region, s);
    }
    return [...m.entries()].sort((a, b) => (a[0] === UNKNOWN ? 1 : 0) - (b[0] === UNKNOWN ? 1 : 0) || b[1].rows.length - a[1].rows.length);
  }, [rows]);
  // What the main group uses: the line picked, or the one Automatic or a
  // nested group goes out from.
  // Groups in the main group other than Automatic (a region group, say, in
  // a Clash configuration): choices of their own, above the lines.
  const subGroups = (group?.members ?? []).filter((m) => m !== auto && groupNames.has(m));
  const { exit } = exitPath(status);
  const selected = group?.selected;
  const current = exit && exit !== "DIRECT" && exit !== "REJECT" ? exit : undefined;
  const tagFor = (name: string) => (name !== current ? undefined : selected === name ? t("loc.current") : selected === auto ? t("loc.autoUsing") : t("loc.exitNow"));

  const choose = async (r: Row) => {
    if (!group || group.selected === r.name) return;
    if (r.off) return toast.fail(t("ln.offPick", { name: r.sourceLabel }));
    if (r.outside) return toast.fail(t("ln.outsidePick"));
    try {
      await api.select(group.name, r.name);
      refresh();
      toast.ok(t("loc.switched", { place: `${r.place} · ${r.nick || r.label}` }));
    } catch (e) {
      toast.fail(e);
    }
  };
  const setOn = async (id: string, on: boolean) => {
    if (switching) return;
    setSwitching({ id, on });
    try {
      toast.ok(changeText(await api.sourceOn(id, on), t));
      setSwitching({ id, on, done: true });
      refresh();
    } catch (e) {
      toast.fail(e);
      setSwitching(undefined);
    }
  };
  const update = async (name?: string) => {
    setUpdating(name ?? "*");
    try {
      const res = await api.updateSubscriptions(name ? [name] : undefined);
      for (const r of res)
        r.error ? toast.fail(`${r.name}: ${reasonText(r.error_code, r.error_args, r.error, t)?.text ?? r.error}`) : toast.ok(t("sub.nodesResult", { name: r.name, n: r.nodes }));
    } catch (e) {
      toast.fail(e);
    } finally {
      setUpdating(undefined);
      reloadAll();
    }
  };
  const removeSub = async (name: string) => {
    try {
      toast.ok(changeText(await api.removeSubscription(name), t));
      if (browsing === subScope(name)) browse(ALL);
      reloadAll();
    } catch (e) {
      toast.fail(e);
    }
  };
  const removeLine = async (name: string) => {
    try {
      toast.ok(changeText(await api.removeNodes([name]), t));
      reloadAll();
    } catch (e) {
      toast.fail(e);
    }
  };

  // Show the current line: clear what hides it, unfold, scroll, flash.
  const listRef = useRef<HTMLDivElement>(null);
  const [flash, setFlash] = useState<string>();
  const locate = (first = false) => {
    if (!current) return;
    const r = all.find((x) => x.name === current);
    if (!r) return;
    if (!rows.some((x) => x.name === current)) {
      if (first) return;
      clear();
    }
    if (!first) setFlash(current);
    setTimeout(() => listRef.current?.querySelector(`[data-line="${CSS.escape(current)}"]`)?.scrollIntoView({ block: "center", behavior: first ? "auto" : "smooth" }), 60);
    if (!first) setTimeout(() => setFlash(undefined), 1800);
  };
  const shownOnce = useRef(false);
  const [follow, setFollow] = useState<string>();
  useEffect(() => {
    if (shownOnce.current || !current || !all.some((r) => r.name === current)) return;
    shownOnce.current = true;
    locate(true);
    setFollow(current);
  }); // eslint-disable-line react-hooks/exhaustive-deps
  // What loads after (plans, regions, test results, service tags) can
  // change the height above the line: keep it in view for a moment, until
  // the person scrolls, clicks or types.
  useEffect(() => {
    const box = listRef.current;
    if (!follow || !box) return;
    const stop = () => setFollow(undefined);
    const keep = new ResizeObserver(() => box.querySelector(`[data-line="${CSS.escape(follow)}"]`)?.scrollIntoView({ block: "center" }));
    for (const el of box.children) keep.observe(el);
    const events = ["wheel", "touchstart", "keydown", "mousedown"] as const;
    for (const ev of events) box.addEventListener(ev, stop, { passive: true });
    const done = setTimeout(stop, 3000);
    return () => {
      clearTimeout(done);
      keep.disconnect();
      for (const ev of events) box.removeEventListener(ev, stop);
    };
  }, [follow]);

  const overrides = ovr.data?.overrides ?? [];
  const inScope = (s: string) => overrides.filter((o) => o.scope === s);
  const orphans = [...new Set(overrides.map((o) => o.scope))].filter((s) => s !== SCOPE_ALL && !subs?.some((x) => subScope(x.name) === s));
  const scopeTitle = (s: string) => (s === SCOPE_ALL ? t("ovr.allTitle") : t("ovr.subTitle", { name: subName(s) }));

  // Service tags get a column on every row once any line has results.
  const unlockShown = !!unlockResults && Object.keys(unlockResults).length > 0;
  const testNames = rows.filter((r) => !r.off).map((r) => r.name);
  const inUse = (r: Row) => !r.off && !r.outside;
  const filtered = rows.length !== all.length;
  const cur = current ? all.find((r) => r.name === current) : undefined;
  const onLines = all.filter(inUse).length;
  // Turning off the last source in use that has lines would empty the
  // main group (the daemon refuses it too).
  const lastOn = sources.filter((s) => s.on && s.lines > 0).length <= 1;

  const lineRow = (r: Row) => {
    const n = nodeMap.get(r.name);
    const d = delays[r.name];
    const fail = delayFailure(d, t);
    const tag = tagFor(r.name);
    const via = n?.via;
    const sub = [r.place, browsing === ALL ? r.sourceLabel : "", via ? t("ln.viaShort", { name: nicks[via] || via }) : ""].filter(Boolean).join(" · ");
    const marks = nodeMarks(n, t);
    return (
      <div
        key={r.name}
        data-line={r.name}
        role="button"
        tabIndex={0}
        aria-pressed={selected === r.name}
        aria-current={tag ? "true" : undefined}
        title={r.off ? t("ln.offPick", { name: r.sourceLabel }) : r.outside ? t("ln.outsidePick") : r.nick ? r.label : r.name}
        onClick={() => choose(r)}
        onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), choose(r))}
        className={`group relative grid min-h-[36px] cursor-pointer items-center gap-x-2 px-3 py-1.5 text-left first:rounded-t-[10px] last:rounded-b-[10px] focus-visible:-outline-offset-2 ${
          unlockShown ? "grid-cols-[minmax(0,1.2fr)_minmax(0,0.8fr)_minmax(0,1.5fr)_5rem_1.5rem]" : "grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_5rem_1.5rem]"
        } ${r.off || r.outside ? "[&>*:not(:last-child)]:opacity-50" : ""} ${flash === r.name ? "bg-accent/20" : tag ? currentTint : "hover:bg-fg/[0.03]"}`}
      >
        {tag && currentBar}
        <span className="flex min-w-0 items-center gap-2">
          <Flag code={r.code} size={16} />
          {/* A long name takes as many lines as it needs: never cut off. */}
          <span className="min-w-0 break-words text-[13px] font-medium leading-snug">{r.nick || r.label}</span>
          {tag && <CurrentTag>{tag}</CurrentTag>}
          {marks.map((m) => (
            <OverrideMark key={m.text} text={m.text} title={m.title} onOpen={() => setOverride(m.name)} />
          ))}
          {n?.missing_credentials && (
            <button
              className="shrink-0 rounded bg-bad/15 px-1.5 text-[10px] font-medium text-bad hover:bg-bad/25"
              title={t("loc.missingCredsHint")}
              data-missing-credentials={r.name}
              onClick={(e) => (e.stopPropagation(), setDialog("import"))}
            >
              {t("loc.missingCreds")}
            </button>
          )}
        </span>
        <span className={`min-w-0 break-words text-[11px] ${tag ? "text-fg/75" : "text-muted"}`} title={fail?.cause ? `${sub} · ${fail.cause}` : sub}>
          {sub}
        </span>
        {unlockShown && (
          <span className="block min-w-0">
            <ServiceTags results={unlockResults?.[r.name]} targets={targets} />
          </span>
        )}
        <span className="flex justify-end">{testing.has(r.name) ? <Loader2 size={13} className="shrink-0 animate-spin text-muted" /> : <DelayCell d={d} inline className="[&>span]:hidden" />}</span>
        <span className="flex justify-end">
          <MenuButton label={t("ln.lineMenu", { name: r.nick || r.label })} className="btn-icon h-6 w-6" size={13}>
            {(close) => (
              <>
                <MenuItem icon={<Link2 size={13} />} onClick={() => (close(), setViaFor(r.name))}>
                  {via ? t("ln.viaShort", { name: nicks[via] || via }) : t("ln.via")}
                </MenuItem>
                <MenuItem icon={<Pencil size={13} />} onClick={() => (close(), setRenaming(r.name))}>
                  {t("loc.nickname")}
                </MenuItem>
                <MenuItem icon={<Share2 size={13} />} onClick={() => (close(), setSharing(r.name))}>
                  {t("share.action", { name: r.nick || r.label })}
                </MenuItem>
                {n?.source === MANUAL && !n.added_by && (
                  <>
                    {menuSep}
                    <MenuItem danger icon={<Trash2 size={13} />} onClick={() => (close(), removeLine(r.name))}>
                      {t("ln.remove")}
                    </MenuItem>
                  </>
                )}
              </>
            )}
          </MenuButton>
        </span>
      </div>
    );
  };

  const sourceCard = (s: (typeof sources)[number]) => {
    const isSub = s.id !== MANUAL;
    const sb = isSub ? subs?.find((x) => subScope(x.name) === s.id) : undefined;
    const name = isSub ? subName(s.id) : t("loc.manual");
    const custom = !!sb && !!(sb.filter || sb.exclude || sb.rename?.length || sb.flag || inScope(s.id).length);
    const sel = browsing === s.id;
    const count = sb?.last_error && !sb.updated_at ? t("sub.neverOk") : t("ln.count", { n: s.lines });
    const more = !isSub ? t("ln.manualNote") : sb?.updated_at ? t(sb.last_error ? "ln.cached" : "ln.updated", { ago: updatedAgo(t, sb.updated_at) }) : "";
    const whole = [
      !isSub ? t("ln.manualBody", { n: s.lines }) : sb?.last_error ? (sb.updated_at ? t("sub.usingCache", { n: s.lines, ago: updatedAgo(t, sb.updated_at) }) : t("sub.neverOk")) : t("sub.line", { nodes: s.lines, ago: updatedAgo(t, sb?.updated_at) }),
      sb?.last_error ? (reasonText(sb.last_error_code, sb.last_error_args, sb.last_error, t)?.text ?? sb.last_error) : "",
    ].filter(Boolean).join(" · ");
    return (
      <div
        key={s.id}
        role="button"
        tabIndex={0}
        aria-pressed={sel}
        data-source={s.id}
        onClick={() => browse(sel ? ALL : s.id)}
        onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), browse(sel ? ALL : s.id))}
        className={`relative flex min-h-[40px] cursor-pointer items-center gap-2 px-3 py-1.5 text-left focus-visible:-outline-offset-2 ${sel ? currentTint : "hover:bg-fg/[0.03]"}`}
      >
        {sel && currentBar}
        <span className={`flex shrink-0 text-muted ${s.on ? "" : "opacity-60"}`}>{isSub ? <Rss size={14} /> : <Server size={14} />}</span>
        <span className={`min-w-[3rem] max-w-[11rem] truncate text-[13px] font-medium ${s.on ? "" : "opacity-60"}`} title={name}>
          {name}
        </span>
        <span className="shrink-0 rounded bg-fg/[0.06] px-1.5 py-px text-[10px] text-muted">{isSub ? t("ln.tagSub") : t("ln.tagManual")}</span>
        {custom && <span className="shrink-0 rounded bg-accent/10 px-1.5 py-px text-[10px] text-accent-ink">{t("ln.customized")}</span>}
        {sb?.last_error && <span className="shrink-0 rounded bg-bad/15 px-1.5 py-px text-[10px] text-bad">{t("ln.updateFailed")}</span>}
        <span className="min-w-0 flex-1 truncate text-[12px] text-muted" title={whole} data-source-meta>
          <span className={sb?.last_error && !sb.updated_at ? "text-bad" : ""}>{count}</span>
          {more && <span className="hidden min-[980px]:inline"> · {more}</span>}
        </span>
        {sb?.usage && (sb.usage.total > 0 || sb.usage.expire) && <SourcePlan name={name} usage={sb.usage} />}
        {isSub && inScope(s.id).length > 0 && (
          // How many overrides, how many off, warnings; opens them.
          <span className="shrink-0" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
            <OverridesLink items={inScope(s.id)} label={t("ovr.link")} onOpen={() => setScope(s.id)} />
          </span>
        )}
        <span className="flex shrink-0 items-center gap-1.5" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
          <span className="flex items-center gap-1 text-[11px] text-muted">
            {switching?.id === s.id ? (
              <>
                <Loader2 size={12} className="shrink-0 animate-spin" /> {t("ln.applying")}
              </>
            ) : (
              <span className="hidden min-[980px]:inline">{s.on ? t("ln.inUse") : t("ln.notInUse")}</span>
            )}
          </span>
          <span className="flex" title={s.on && lastOn ? t("ln.lastSource") : s.on ? t("ln.useSourceHint") : t("ln.notInUse")}>
            {/* The last source in use stays on: the switch looks as usual
                and says why when pressed, rather than greying out. */}
            <Switch
              on={switching?.id === s.id ? switching.on : s.on}
              disabled={!!switching}
              label={t("ln.useSource", { name })}
              onChange={(v) => (!v && lastOn && s.lines > 0 ? toast.fail(t("ln.lastSource")) : setOn(s.id, v))}
            />
          </span>
          <MenuButton label={t("ln.srcMenu", { name })}>
            {(close) =>
              isSub && sb ? (
                <>
                  <MenuItem icon={<RefreshCw size={13} />} disabled={!!updating} onClick={() => (close(), update(sb.name))}>
                    {t("ln.update")}
                  </MenuItem>
                  <MenuItem icon={<SlidersHorizontal size={13} />} onClick={() => (close(), setEditing(sb))}>
                    {t("ln.editSub")}
                  </MenuItem>
                  {ovr.data && (
                    <MenuItem icon={<Layers size={13} />} onClick={() => (close(), setScope(s.id))}>
                      {t("ln.overrides")}
                    </MenuItem>
                  )}
                  {menuSep}
                  <MenuItem danger icon={<Trash2 size={13} />} onClick={() => (close(), removeSub(sb.name))}>
                    {t("ln.removeSource")}
                  </MenuItem>
                </>
              ) : (
                <>
                  <MenuItem icon={<ClipboardPaste size={13} />} onClick={() => (close(), setDialog("import"))}>
                    {t("ln.addLines")}
                  </MenuItem>
                  <MenuItem icon={<Download size={13} />} onClick={() => (close(), setDialog("export"))}>
                    {t("ln.export")}
                  </MenuItem>
                </>
              )
            }
          </MenuButton>
        </span>
      </div>
    );
  };

  return (
    <>
      <PageHeader full title={t("loc.title")} subtitle={t("ln.subtitle")}>
        <button className="btn-ghost" disabled={!status?.running || testNames.length === 0} onClick={() => runTest(testNames).catch(toast.fail)}>
          <RefreshCw size={13} /> {filtered ? t("loc.testN", { n: testNames.length }) : t("loc.test")}
        </button>
        {unlockOn && <CheckButton u={unl} lines={testNames} disabled={!status?.running} />}
        <MenuButton label={t("ln.more")} className="btn-ghost h-8 w-8 justify-center px-0">
          {(close) => (
            <>
              {!!subs?.length && (
                <MenuItem icon={<RefreshCw size={13} />} disabled={!!updating} onClick={() => (close(), update())}>
                  {t("ln.updateAll")}
                </MenuItem>
              )}
              <MenuItem icon={<Download size={13} />} disabled={!nodes?.length} onClick={() => (close(), setDialog("export"))}>
                {t("ln.export")}
              </MenuItem>
            </>
          )}
        </MenuButton>
      </PageHeader>
      <div ref={listRef} className="flex-1 space-y-4 overflow-y-auto overflow-x-hidden px-10 pb-10">
        {tabs}
        <div className="card divide-y divide-line/60" data-sources>
          <div
            role="button"
            tabIndex={0}
            aria-pressed={browsing === ALL}
            data-source="all"
            onClick={() => browse(ALL)}
            onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), browse(ALL))}
            className={`relative flex min-h-[40px] cursor-pointer items-center gap-2 rounded-t-[10px] px-3 py-1.5 focus-visible:-outline-offset-2 ${browsing === ALL ? currentTint : "hover:bg-fg/[0.03]"}`}
          >
            {browsing === ALL && currentBar}
            <Layers size={14} className="shrink-0 text-muted" />
            <span className="shrink-0 text-[13px] font-medium">{t("ln.allSources")}</span>
            <span className="min-w-0 truncate text-[12px] text-muted">{t("ln.allSourcesBody", { n: all.length, on: onLines })}</span>
          </div>
          {sources.map(sourceCard)}
          <AddSource onSub={() => setDialog("sub")} onManual={() => setDialog("import")} />
        </div>
        {ovr.data && !!subs?.length && (
          <div className="px-1" data-overrides-scope={SCOPE_ALL}>
            <OverridesLink items={inScope(SCOPE_ALL)} label={t("ovr.allTitle")} onOpen={() => setScope(SCOPE_ALL)} />
          </div>
        )}
        {orphans.map((s) => (
          <div key={s} className="card flex items-center gap-3 p-3 text-[13px]" data-overrides-scope={s}>
            <div className="min-w-0 flex-1">
              <div className="truncate font-medium">{scopeTitle(s)}</div>
              <div className="text-[12px] text-warn">{t("ovr.orphan")}</div>
            </div>
            <OverridesLink items={inScope(s)} label={t("ovr.link")} onOpen={() => setScope(s)} />
          </div>
        ))}
        {sources
          .filter((s) => !s.on)
          .map((s) => (
            <div key={s.id} className="card flex items-center gap-3 border-l-[3px] border-l-warn p-3.5 text-[13px]" role="status" data-source-off={s.id}>
              <p className="min-w-0 flex-1">{t("ln.offNote", { name: sourceLabel(s.id), n: s.lines })}</p>
              <button className="btn-ghost shrink-0" disabled={!!switching} onClick={() => setOn(s.id, true)}>
                {t("ln.turnOn")}
              </button>
            </div>
          ))}
        {unlockOn && <UnlockNotes u={unl} />}
        {selected === "DIRECT" && all.length > 0 && (
          <div className="card flex items-center gap-3 border-l-[3px] border-l-accent p-4 text-[13px]" role="status">
            <div className="min-w-0 flex-1">
              <div className="font-medium">{t("loc.directNow")}</div>
              <div className="mt-0.5 text-[12px] text-muted">{t("ln.directNowHint")}</div>
            </div>
          </div>
        )}
        {subGroups.length > 0 && (
          <div className="grid gap-2.5 [grid-template-columns:repeat(auto-fill,minmax(14.5rem,1fr))]" data-group-choices>
            {subGroups.map((name) => {
              const g = status?.groups?.find((x) => x.name === name);
              const using = g?.now || g?.selected;
              const on = selected === name;
              return (
                <button
                  key={name}
                  data-group-choice={name}
                  onClick={() => group && api.select(group.name, name).then(refresh, toast.fail)}
                  className={`card flex min-w-0 items-center gap-3 px-3.5 py-3 text-left transition-all ${on ? "bg-accent/[0.08] shadow-[0_0_0_1.5px_rgb(var(--accent))]" : "hover:shadow-[0_0_0_1px_rgb(var(--accent2)/0.4)]"}`}
                >
                  <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-fg/[0.06] text-muted">
                    <Layers size={14} />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-[13px] font-medium">{name}</span>
                    <span className="block truncate text-[11px] text-muted">{using ? t("pol.using", { name: nicks[using] || using }) : t("pol.group")}</span>
                  </span>
                  {on && <CurrentTag>{t("loc.current")}</CurrentTag>}
                </button>
              );
            })}
          </div>
        )}
        {all.length > 0 && (
          <div className="space-y-2" data-filters>
            <div className="flex items-center gap-2">
              {regionOptions.length > 1 ? (
                <FilterChips
                  fit
                  max={5}
                  label={t("loc.filterRegion")}
                  value={regionOn}
                  onChange={pickRegion}
                  options={regionOptions
                    .filter(([k]) => (regionCounts.get(k) ?? 0) > 0 || k === regionOn)
                    .map(([k, label]) => ({
                      key: k,
                      label: (
                        <>
                          {k !== UNKNOWN && <Flag code={k} size={14} />}
                          {label}
                        </>
                      ),
                      title: label,
                      count: regionCounts.get(k) ?? 0,
                    }))}
                />
              ) : (
                <div className="flex-1" />
              )}
              <SearchToggle hotkey value={q} onChange={setQ} placeholder={t("loc.search")} />
              <FilterPopover count={worksOn !== ALL ? 1 : 0}>
                {worksOptions.some(([k]) => (worksCounts.get(k) ?? 0) > 0 || k === worksOn) && (
                  <FilterSection label={t("unl.worksWith")}>
                    <FilterChips
                      compact
                      max={12}
                      label={t("unl.worksWith")}
                      value={worksOn}
                      onChange={pickWorks}
                      options={worksOptions.filter(([k]) => (worksCounts.get(k) ?? 0) > 0 || k === worksOn).map(([k, label]) => ({ key: k, label, count: worksCounts.get(k) ?? 0 }))}
                    />
                  </FilterSection>
                )}
                <FilterSection label={t("loc.sort")}>
                  <Segmented
                    value={sort}
                    options={[
                      { value: "default" as const, label: t("loc.sortDefault") },
                      { value: "speed" as const, label: t("loc.sortSpeed") },
                    ]}
                    onChange={(v) => setSort(v)}
                  />
                </FilterSection>
              </FilterPopover>
              {cur && (
                <button
                  className="btn-ghost h-8 w-8 shrink-0 justify-center px-0"
                  onClick={() => locate()}
                  title={t("loc.locateCurrent", { name: `${cur.place} · ${cur.nick || cur.label}` })}
                  aria-label={t("loc.locateCurrent", { name: `${cur.place} · ${cur.nick || cur.label}` })}
                  data-locate
                >
                  <Crosshair size={14} />
                </button>
              )}
            </div>
            <ActiveFilters
              items={worksOn !== ALL ? [{ key: "works", label: t("unl.worksWithName", { name: worksOptions.find(([k]) => k === worksOn)?.[1] ?? worksOn }), clear: () => pickWorks(ALL) }] : []}
            />
            <FilterSummary active={filtered} onClear={clear} text={t("loc.shown", { n: rows.length, total: all.length })} />
          </div>
        )}
        {all.length > 0 && rows.length === 0 && (
          <div className="card flex flex-col items-center gap-2 p-8 text-center text-[13px]">
            <p className="text-muted">{t("loc.noMatch")}</p>
            <button className="btn-ghost" onClick={clear}>
              {t("loc.clear")}
            </button>
          </div>
        )}
        {sections.map(([key, s]) => (
          <section key={key} data-region={key}>
            {regionOn === ALL && (
              <h2 className="mb-2 flex items-center gap-2 text-[13px] font-medium text-muted">
                {s.code && <Flag code={s.code} size={14} />}
                {s.label}
                <span className="text-[12px] font-normal tabular-nums">{s.rows.length}</span>
              </h2>
            )}
            <div className="card divide-y divide-line/60" data-cards>
              {s.rows.map(lineRow)}
            </div>
          </section>
        ))}
        {nodes && all.length === 0 && subGroups.length === 0 && (
          <div className="card flex flex-col items-center gap-3 p-10 text-center">
            <p className="text-muted">{t("home.welcomeBody")}</p>
            <div className="flex gap-2">
              <button className="btn-primary" onClick={() => setDialog("import")}>
                <ClipboardPaste size={13} /> {t("home.pasteLink")}
              </button>
              <button className="btn-ghost" onClick={() => setDialog("sub")}>
                <Rss size={13} /> {t("home.addSub")}
              </button>
            </div>
          </div>
        )}
      </div>
      {dialog === "import" && <ImportDialog onClose={() => setDialog(undefined)} onDone={() => (setDialog(undefined), reloadAll())} onSubscribe={(u) => (setSubURL(u), setDialog("sub"))} />}
      {dialog === "sub" && (
        <AddSubscriptionDialog initialURL={subURL} onClose={() => (setDialog(undefined), setSubURL(""))} onDone={() => (setDialog(undefined), setSubURL(""), reloadAll())} />
      )}
      {dialog === "export" && <ExportDialog onClose={() => setDialog(undefined)} />}
      {editing && <SubscriptionEditor sub={editing} onClose={() => setEditing(undefined)} onDone={() => (setEditing(undefined), reloadAll())} />}
      {scope && ovr.data && (
        <OverridesDialog
          scope={scope}
          title={scopeTitle(scope)}
          all={overrides}
          patchFields={ovr.data.patch_fields}
          subs={subs?.map((s) => s.name) ?? []}
          onClose={() => setScope(undefined)}
          onChanged={() => (ovr.reload(), reloadAll())}
        />
      )}
      {override && <EditOverride name={override} onClose={() => setOverride(undefined)} onSaved={() => (nodesPoll.reload(), refresh())} />}
      {sharing && <ShareDialog name={sharing} onClose={() => setSharing(undefined)} />}
      {viaFor && <ViaDialog name={viaFor} nodes={nodes ?? []} onClose={() => setViaFor(undefined)} onDone={() => (setViaFor(undefined), reloadAll())} />}
      {renaming && <RenameDialog name={renaming} onClose={() => setRenaming(undefined)} />}
    </>
  );
}

// AddSource is the last row of the source list: a subscription link, or
// lines pasted by hand.
function AddSource({ onSub, onManual }: { onSub: () => void; onManual: () => void }) {
  const { t } = useT();
  const p = usePopover("start");
  return (
    <div className="relative" ref={p.wrapRef} onBlur={p.onBlur} onPointerDown={p.onPointerDown}>
      <button
        ref={p.buttonRef}
        type="button"
        aria-haspopup="menu"
        aria-expanded={p.open}
        onClick={p.toggle}
        data-add-source
        className="flex min-h-[36px] w-full items-center gap-2 rounded-b-[10px] px-3 text-[12px] text-muted hover:bg-fg/[0.03] hover:text-fg focus-visible:-outline-offset-2"
      >
        <Plus size={14} /> {t("ln.addSource")}
      </button>
      {p.open && (
        <div ref={p.panelRef} role="menu" onKeyDown={p.onKeyDown} className={`${popoverClass} w-[14rem] space-y-0.5 p-1.5`} style={p.pos}>
          <MenuItem icon={<Rss size={13} />} onClick={() => (p.close(false), onSub())}>
            {t("ln.addSub")}
          </MenuItem>
          <MenuItem icon={<Server size={13} />} onClick={() => (p.close(false), onManual())}>
            {t("ln.addManual")}
          </MenuItem>
        </div>
      )}
    </div>
  );
}

// SourcePlan is a subscription's plan on its row: the bar and the amount;
// a click says it in full.
function SourcePlan({ name, usage }: { name: string; usage: SubscriptionUsage }) {
  const { t } = useT();
  const p = usePopover();
  const bad = usage.alert === "expired" || usage.alert === "exhausted";
  const tone = bad ? "text-bad" : usage.alert ? "text-warn" : "text-muted";
  const amount = usage.total > 0 && !bad ? t("home.left", { n: bytes(usage.remaining) }) : "";
  const days = !bad && usage.days_left !== undefined && usage.days_left > 0 ? t("home.endsIn", { n: usage.days_left }) : "";
  const short = [alertText(usage, t), amount].filter(Boolean).join(" · ") || days;
  const full = [alertText(usage, t), planText(usage, t)].filter(Boolean).join(" · ");
  return (
    <span className="shrink-0" ref={p.wrapRef} onBlur={p.onBlur} onPointerDown={p.onPointerDown} onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
      <button ref={p.buttonRef} type="button" className={`flex items-center gap-1.5 rounded text-[11px] ${tone}`} aria-haspopup="dialog" aria-expanded={p.open} title={full} onClick={p.toggle} data-source-plan>
        {usage.total > 0 && (
          <span className="h-1.5 w-12 overflow-hidden rounded-full bg-fg/[0.08]">
            <span className={`block h-full rounded-full ${bad ? "bg-bad" : usage.alert ? "bg-warn" : "bg-accent"}`} style={{ width: `${Math.min(100, Math.max((usage.used / usage.total) * 100, 1))}%` }} />
          </span>
        )}
        <span className="whitespace-nowrap tabular-nums">{short}</span>
        {days && days !== short && <span className="hidden whitespace-nowrap tabular-nums min-[980px]:inline">· {days}</span>}
      </button>
      {p.open && (
        <div ref={p.panelRef} role="dialog" aria-label={name} onKeyDown={p.onKeyDown} className={`${popoverClass} w-[18rem] cursor-default text-[12px]`} style={p.pos}>
          <button type="button" className="sr-only" onClick={() => p.close(true)}>
            {t("unl.closeList")}
          </button>
          <PlanBar usage={usage} compact />
        </div>
      )}
    </span>
  );
}

// ViaDialog sets a line's proxy chain: the node or group it connects
// through. Choices that would lead back to it are left out (the daemon
// refuses loops too).
function ViaDialog({ name, nodes, onClose, onDone }: { name: string; nodes: NodeInfo[]; onClose: () => void; onDone: () => void }) {
  const { status } = useApp();
  const { t } = useT();
  const toast = useToast();
  const [q, setQ] = useState("");
  const via = status?.via ?? {};
  const nicks = status?.nicknames ?? {};
  const groups = status?.groups ?? [];
  const next = new Map<string, string[]>(groups.map((g) => [g.name, g.members]));
  const leadsTo = (from: string) => {
    const seen = new Set<string>();
    const stack = [from];
    while (stack.length) {
      const x = stack.pop()!;
      if (x === name) return true;
      if (seen.has(x)) continue;
      seen.add(x);
      stack.push(...(next.get(x) ?? []));
      if (via[x]) stack.push(via[x]);
    }
    return false;
  };
  const cur = via[name] ?? "";
  const needle = q.trim().toLowerCase();
  const choices = [...nodes.map((n) => n.name), ...groups.map((g) => g.name)].filter(
    (v) => v !== name && !leadsTo(v) && (!needle || `${v} ${nicks[v] ?? ""}`.toLowerCase().includes(needle)),
  );
  const set = async (v: string) => {
    try {
      await api.setVia(name, v);
      toast.ok(v ? t("pol.viaSet", { name: nicks[name] || name, via: nicks[v] || v }) : t("pol.viaCleared", { name: nicks[name] || name }));
      onDone();
    } catch (e) {
      toast.fail(e);
    }
  };
  const item = (v: string, label: string) => (
    <button
      key={v || "direct"}
      role="radio"
      aria-checked={cur === v}
      onClick={() => set(v)}
      className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[13px] hover:bg-fg/[0.05] ${cur === v ? "font-medium" : ""}`}
    >
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {cur === v && <span className="text-[11px] text-accent">{t("loc.current")}</span>}
    </button>
  );
  return (
    <Modal title={t("ln.viaTitle", { name: nicks[name] || name })} onClose={onClose}>
      <p className="mb-3 text-[12px] text-muted">{t("pol.viaHint")}</p>
      <input className="field mb-2 h-8 w-full px-2.5 text-[13px]" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("ln.viaSearch")} aria-label={t("ln.viaSearch")} />
      <div className="max-h-[50vh] space-y-0.5 overflow-y-auto" role="radiogroup" aria-label={t("pol.via")}>
        {!needle && item("", t("pol.viaDirect"))}
        {choices.map((v) => item(v, groups.some((g) => g.name === v) ? `${v} · ${t("pol.group")}` : nicks[v] || v))}
      </div>
    </Modal>
  );
}

// RenameDialog gives a line a display name (empty: its own name again).
function RenameDialog({ name, onClose }: { name: string; onClose: () => void }) {
  const { status, refresh } = useApp();
  const { t } = useT();
  const toast = useToast();
  const [draft, setDraft] = useState(status?.nicknames?.[name] ?? "");
  const save = async () => {
    const v = draft.trim();
    try {
      await api.setNickname(name, v === name ? "" : v);
      refresh();
      onClose();
    } catch (e) {
      toast.fail(e);
    }
  };
  return (
    <Modal
      title={t("loc.nickname")}
      onClose={onClose}
      footer={
        <>
          <button className="btn-ghost" onClick={onClose}>
            {t("share.cancel")}
          </button>
          <button className="btn-primary" onClick={save}>
            {t("ln.save")}
          </button>
        </>
      }
    >
      <input
        autoFocus
        className="field h-9 w-full px-2.5 text-[14px]"
        value={draft}
        maxLength={40}
        placeholder={name}
        aria-label={t("loc.nickname")}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => e.key === "Enter" && save()}
      />
      <p className="mt-2 truncate text-[12px] text-muted" title={name}>
        {name}
      </p>
    </Modal>
  );
}
