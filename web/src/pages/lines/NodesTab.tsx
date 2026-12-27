import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ClipboardPaste, Crosshair, Download, Layers, Link2, Loader2, Pencil, Plus, QrCode, RefreshCw, Rss, Server, Share2, SlidersHorizontal, Sparkles, Trash2 } from "lucide-react";
import { api, type Change, type Subscription, type SubscriptionUsage } from "../../api";
import { useApp } from "../../state";
import { useT, type T } from "../../i18n";
import { changeText, delayFailure, reasonText } from "../../errors";
import { countryName, placeOf } from "../../region";
import { autoMember, exitPath, lostMainGroup, mainGroup } from "../../simple";
import { ago, delayStale, Modal, PageHeader, ReasonButton, Segmented, Switch, usePoll, useToast } from "../../components/ui";
import { subsChanged } from "../../subs";
import { ActiveFilters, count, currentBar, currentTint, CurrentTag, DelayCell, DismissButton, FilterChips, FilterPopover, FilterSection, FilterSummary, popoverClass, SearchToggle, useDebounced, useDismissed, usePopover, useStored } from "../../components/filters";
import { Flag } from "../../components/Flag";
import { MiddleCut } from "../../components/MiddleCut";
import { AddSubscriptionDialog, ImportDialog } from "../../components/dialogs";
import { alertText, PlanBar, planText } from "../../components/SubPlan";
import { bytes } from "../../format";
import { SubscriptionEditor } from "../../components/SubscriptionEditor";
import { EditOverride, nodeMarks, OverrideMark, OverridesDialog, OverridesLink, SCOPE_ALL, subScope, useUndoToast } from "../../components/Overrides";
import { ExportDialog, ShareDialog } from "../../components/NodeExport";
import { CheckButton, ServiceTags, UnlockNotes, useUnlock, works } from "../../components/Unlock";
import { SubscriptionQR } from "../../components/SubscriptionQR";
import { copyText } from "../../clipboard";
import { MenuButton, MenuItem, menuSep } from "./Menu";
import { duplicateCopies, hiddenCopies, MANUAL, offersAuto, offReturns } from "./nodes";
import { DedupeLines, DeleteLines, DeleteSubscription } from "./RemoveDialogs";
import { ViaDialog } from "./ViaDialog";

const ALL = "all";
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
  own: boolean; // added by hand, so it can be deleted here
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
  const reloadAll = () => (nodesPoll.reload(), subsPoll.reload(), refresh(), subsChanged());

  const [dialog, setDialog] = useState<"import" | "sub" | "export">();
  const [subURL, setSubURL] = useState("");
  const [editing, setEditing] = useState<Subscription>();
  const [scope, setScope] = useState<string>();
  const [override, setOverride] = useState<string>();
  const [sharing, setSharing] = useState<string>();
  const [viaFor, setViaFor] = useState<string>();
  const [renaming, setRenaming] = useState<string>();
  const [updating, setUpdating] = useState<string>();
  const [qr, setQR] = useState<string>();
  const [removing, setRemoving] = useState<Subscription>();
  const [deleting, setDeleting] = useState<string[]>();
  const [deduping, setDeduping] = useState(false);
  const undoLines = useUndoToast(reloadAll);
  const undoSub = useUndoToast(reloadAll, { hint: t("subdel.undoHint"), failed: t("subdel.undoFailed") });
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
  // What the main group uses: the line picked, or the one Automatic or a
  // nested group goes out from.
  const { exit } = exitPath(status);
  const selected = group?.selected;
  const current = exit && exit !== "DIRECT" && exit !== "REJECT" ? exit : undefined;
  // Lines added by hand that a subscription also serves: listed once,
  // under the subscription. Not while either source is turned off.
  const onKey = JSON.stringify([...onIds]);
  const copies = useMemo(() => duplicateCopies(nodes ?? [], (src) => onIds.size === 0 || onIds.has(src)), [nodes, onKey]); // eslint-disable-line react-hooks/exhaustive-deps
  const hidden = useMemo(() => hiddenCopies(copies, inMain, [selected, current]), [copies, inMain, selected, current]);
  const all = useMemo<Row[]>(
    () =>
      (nodes ?? [])
        .filter((n) => !hidden.has(n.name))
        .map((n) => {
          const p = placeOf(n.name, lang, regions[n.name]?.country, regions[n.name]?.city);
          const folded = !!n.same_as && hidden.has(n.same_as);
          const src = folded ? subScope(n.same_as_subscription!) : n.source.startsWith("subscription:") ? n.source : MANUAL;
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
            own: n.source === MANUAL && !n.added_by && !folded,
            text: `${n.name} ${nick ?? ""} ${p.place} ${p.label} ${regions[n.name]?.ip ?? ""}`.toLowerCase(),
          };
        }),
    // nicks and the sets are new objects each poll; their content is what matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [nodes, hidden, inMain, lang, regions, JSON.stringify(nicks), onKey, t],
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
  // Groups in the main group other than Automatic (a region group, say, in
  // a Clash configuration): choices of their own, above the lines.
  const subGroups = (group?.members ?? []).filter((m) => m !== auto && groupNames.has(m));
  const tagFor = (name: string) => (name !== current ? undefined : selected === name ? t("loc.current") : selected === auto ? t("loc.autoUsing") : t("loc.exitNow"));

  // The latest status, for what runs after a click (Undo, a toast's button).
  const latest = useRef(status);
  latest.current = status;
  const placeName = (x: string) => {
    if (x === "DIRECT") return t("pol.viaDirect");
    if (x === autoMember(latest.current)) return t("home.auto");
    if (latest.current?.groups?.some((g) => g.name === x)) return x;
    const p = placeOf(x, lang, regions[x]?.country, regions[x]?.city);
    return `${p.place} · ${latest.current?.nicknames?.[x] || p.label}`;
  };
  const pick = async (m: string) => {
    const g = mainGroup(latest.current);
    if (!g || g.selected === m) return;
    const { name, selected: before, members: had } = g;
    // Undo goes back to the choice before, unless the group has moved on
    // since (here, in the menu bar, by another client): then that stands.
    const undo = async () => {
      try {
        const now = (await api.status()).groups?.find((x) => x.name === name)?.selected;
        if (now !== m) return toast.info(t("loc.undoStale"));
        await api.select(name, before);
        toast.ok(t("loc.undone", { place: placeName(before) }), { about: "line" });
      } catch (e) {
        toast.fail(e);
      } finally {
        refresh();
      }
    };
    try {
      await api.select(name, m);
      refresh();
      toast.ok(t("loc.switched", { place: placeName(m) }), {
        about: "line",
        action: before && had.includes(before) ? { label: t("ovr.undo"), run: undo } : undefined,
      });
    } catch (e) {
      toast.fail(e);
    }
  };
  const choose = (r: Row) => {
    if (!group || group.selected === r.name) return;
    if (r.off) return toast.fail(t("ln.offPick", { name: r.sourceLabel }));
    if (r.outside) return toast.fail(t("ln.outsidePick"));
    void pick(r.name);
  };
  // A main group without an automatic member can get one. So does a
  // profile whose main group was made automatic itself, which left no line
  // to choose here: the same request brings the choices back.
  const lost = lostMainGroup(status);
  const offerAuto = offersAuto(group, status?.groups ?? []);
  const [autoClosed, closeAuto] = useDismissed("linker.loc.autoClosed", offerAuto && group ? [group.name] : []);
  const [addingAuto, setAddingAuto] = useState(false);
  const addAuto = async () => {
    setAddingAuto(true);
    try {
      const ch = await api.addAutoGroup(t("loc.autoName"));
      refresh();
      const name = ch.summary_args?.name;
      toast.ok(changeText(ch, t), lost || !name ? undefined : { hint: t("ln.autoAddedHint"), about: "line", action: { label: t("ln.autoUse"), run: () => void pick(name) } });
    } catch (e) {
      toast.fail(e);
    } finally {
      setAddingAuto(false);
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
  // Every removal asked first (RemoveDialogs); this says what it did,
  // with Undo.
  const removedSub = (name: string, ch: Change) => {
    setRemoving(undefined);
    if (browsing === subScope(name)) browse(ALL);
    reloadAll();
    void undoSub(ch);
  };
  const removedLines = (ch: Change) => {
    setDeleting(undefined);
    setDeduping(false);
    reloadAll();
    void undoLines(ch);
  };
  // The address holds an access token: it is read on the click, straight
  // onto the clipboard. copyText takes the request itself, as WebKit
  // refuses a clipboard write after an await.
  const copyLink = async (name: string) => {
    try {
      if (!(await copyText(api.subscriptionURL(name)))) throw new Error(t("sub.copyFailed"));
      toast.ok(t("sub.linkCopied"));
    } catch (e) {
      toast.fail(e);
    }
  };

  // Show the current line: clear what hides it, unfold, scroll, flash.
  const listRef = useRef<HTMLDivElement>(null);
  // The filter row stays at the top while the lines scroll under it;
  // stuck draws the line that sets it apart from them.
  const barRef = useRef<HTMLDivElement>(null);
  const [stuck, setStuck] = useState(false);
  const onListScroll = () => {
    const list = listRef.current;
    const bar = barRef.current;
    setStuck(!!list && !!bar && list.scrollTop > 0 && bar.getBoundingClientRect().top <= list.getBoundingClientRect().top + 1);
  };
  // Filtering or reordering from the pinned row shows the new list from its
  // start, not from the middle.
  const listed = [regionOn, browsing, worksOn, needle, sort].join("\n");
  const listedBefore = useRef(listed);
  useLayoutEffect(() => {
    if (listedBefore.current === listed) return;
    listedBefore.current = listed;
    const list = listRef.current;
    const above = barRef.current?.previousElementSibling;
    if (!stuck || !list || !above) return;
    // 12px: the row's own margin, so it stops right at the top.
    list.scrollTop += above.getBoundingClientRect().bottom - list.getBoundingClientRect().top + 12;
  }, [listed]); // eslint-disable-line react-hooks/exhaustive-deps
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
  // Hand-added lines that failed their last test. Those of a source turned
  // off are not in use, so not counted; copies have their own notice.
  const copyNames = new Set(copies.map((n) => n.name));
  const failedIn = (list: Row[]) =>
    list.filter((r) => r.own && inUse(r) && !copyNames.has(r.name) && !testing.has(r.name) && delays[r.name]?.error && !delayStale(delays[r.name]?.at)).map((r) => r.name);
  const failed = failedIn(rows);
  // Both notices can be closed, until there is a line they did not name.
  const [copiesClosed, closeCopies] = useDismissed("linker.loc.dupesClosed", copies.map((n) => n.name));
  const [failedClosed, closeFailed] = useDismissed("linker.loc.failedClosed", failed, () => failedIn(all));
  const labelOf = (name: string) => nicks[name] || name;
  // Why nothing can be tested: Linker is off, or so is these lines' source.
  const coreOff = !!status && !status.running;
  const testOff = rows.length === 0 ? undefined : testNames.length === 0 ? t("ln.testOffSource") : coreOff ? t("loc.testOff") : undefined;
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
                {r.own && (
                  <>
                    {menuSep}
                    <MenuItem danger icon={<Trash2 size={13} />} onClick={() => (close(), setDeleting([r.name]))}>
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
                  <MenuItem icon={<Link2 size={13} />} onClick={() => (close(), void copyLink(sb.name))}>
                    {t("ln.copyLink")}
                  </MenuItem>
                  <MenuItem icon={<QrCode size={13} />} onClick={() => (close(), setQR(sb.name))}>
                    {t("sub.qrShow")}
                  </MenuItem>
                  {ovr.data && (
                    <MenuItem icon={<Layers size={13} />} onClick={() => (close(), setScope(s.id))}>
                      {t("ln.overrides")}
                    </MenuItem>
                  )}
                  {menuSep}
                  <MenuItem danger icon={<Trash2 size={13} />} onClick={() => (close(), setRemoving(sb))}>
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
        <ReasonButton className="btn-ghost" off={testOff} disabled={!status || rows.length === 0} onClick={() => runTest(testNames).catch(toast.fail)} data-test-lines>
          <RefreshCw size={13} /> {filtered ? t("loc.testN", { n: testNames.length }) : t("loc.test")}
        </ReasonButton>
        {unlockOn && <CheckButton u={unl} lines={testNames} disabled={!status} off={coreOff} />}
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
      <div ref={listRef} onScroll={onListScroll} className="flex-1 scroll-pt-14 space-y-4 overflow-y-auto overflow-x-hidden px-10 pb-10">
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
        {lost && (
          <div className="card flex items-center gap-3 border-l-[3px] border-l-warn p-4 text-[13px]" role="status" data-lines-lost>
            <div className="min-w-0 flex-1">
              <div className="font-medium">{t("loc.lostTitle")}</div>
              <div className="mt-0.5 text-[12px] text-muted">{t("loc.lostBody")}</div>
            </div>
            <button className="btn-primary shrink-0" disabled={addingAuto} onClick={addAuto}>
              {t("loc.lostAction")}
            </button>
          </div>
        )}
        {offerAuto && !autoClosed && (
          <div className="card flex items-center gap-3 p-3.5 text-[13px]" data-auto-add>
            <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-fg/[0.06] text-muted">
              <Sparkles size={14} />
            </span>
            <div className="min-w-0 flex-1">
              <div className="font-medium">{t("home.auto")}</div>
              <div className="mt-0.5 text-[12px] text-muted">{t("loc.autoBody")}</div>
            </div>
            <button className="btn-ghost shrink-0" aria-label={t("loc.autoAddLabel")} disabled={addingAuto} onClick={addAuto}>
              {t("loc.autoAdd")}
            </button>
            <DismissButton onClick={closeAuto} className="-ml-1.5 -mr-1.5" />
          </div>
        )}
        {!copiesClosed && (
          <div className="card flex items-center gap-3 border-l-[3px] border-l-accent p-3.5 text-[13px]" role="status" data-dup-lines={copies.length}>
            <div className="min-w-0 flex-1">
              <div className="font-medium">{t("loc.dup.title", { n: copies.length })}</div>
              <div className="mt-0.5 text-[12px] text-muted">{t("loc.dup.hint")}</div>
            </div>
            <button className="btn-ghost shrink-0" onClick={() => setDeduping(true)} data-dedupe>
              {t("loc.dup.action")}
            </button>
            <DismissButton onClick={closeCopies} className="-ml-1.5 -mr-1.5" />
          </div>
        )}
        {unlockOn && <UnlockNotes u={unl} />}
        {!failedClosed && (
          <div className="flex items-center gap-2 px-1 text-[12px] text-muted" role="status" data-failed-lines={failed.length}>
            <span>{t("loc.del.failed", { n: failed.length })}</span>
            <button className="shrink-0 font-medium text-accent hover:underline" onClick={() => setDeleting(failed)}>
              {t("loc.del.failedAction")}
            </button>
            {/* As tall as the text beside it, so the line keeps its height. */}
            <DismissButton onClick={closeFailed} className="-my-1 -ml-1 !h-6 !w-6" />
          </div>
        )}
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
                  onClick={() => void pick(name)}
                  className={`card flex min-w-0 items-center gap-3 px-3.5 py-3 text-left transition-all ${on ? "bg-accent/[0.08] shadow-[0_0_0_1.5px_rgb(var(--accent))]" : "hover:shadow-[0_0_0_1px_rgb(var(--accent2)/0.4)]"}`}
                >
                  <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-fg/[0.06] text-muted">
                    <Layers size={14} />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-[13px] font-medium">{name}</span>
                    <MiddleCut lazy text={using ? t("pol.using", { name: nicks[using] || using }) : t("pol.group")} className="block text-[11px] text-muted" />
                  </span>
                  {on && <CurrentTag>{t("loc.current")}</CurrentTag>}
                </button>
              );
            })}
          </div>
        )}
        {all.length > 0 && (
          // As wide as the list, so nothing shows beside it, and 8px taller
          // above and below; the margins give those back.
          <div ref={barRef} className={`sticky top-0 z-20 -mx-10 !-mb-2 !mt-3 border-b bg-bg px-10 py-2 ${stuck ? "border-line" : "border-transparent"}`} data-filters data-stuck={stuck || undefined}>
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
          </div>
        )}
        {all.length > 0 && (filtered || worksOn !== ALL) && (
          <div className="space-y-2">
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
        {nodes && all.length === 0 && subGroups.length === 0 && !lost && (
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
      {editing && <SubscriptionEditor sub={editing} onClose={() => setEditing(undefined)} onDone={(again) => (setEditing(undefined), again ? update(again) : reloadAll())} />}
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
      {qr && <SubscriptionQR name={qr} onClose={() => setQR(undefined)} />}
      {removing && <DeleteSubscription sub={removing} offBack={offReturns(sources, subScope(removing.name))} onClose={() => setRemoving(undefined)} onDone={(ch) => removedSub(removing.name, ch)} />}
      {deleting && (
        <DeleteLines
          names={deleting}
          label={labelOf}
          all={[...inMain].every((m) => m === "DIRECT" || m === "REJECT" || deleting.includes(m))}
          offBack={offReturns(sources, MANUAL, deleting.length)}
          onClose={() => setDeleting(undefined)}
          onDone={removedLines}
        />
      )}
      {deduping && <DedupeLines lines={copies} onClose={() => setDeduping(false)} onDone={removedLines} />}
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
      <MiddleCut text={name} className="mt-2 block text-[12px] text-muted" />
    </Modal>
  );
}
