import { useMemo, useState, type ReactNode } from "react";
import { ChevronRight, Layers, Loader2, Pencil, Plus, ScanSearch, Square, Trash2, Zap } from "lucide-react";
import { api, type GroupState, type ProfileGroup } from "../../api";
import { useApp } from "../../state";
import { useT } from "../../i18n";
import { changeText } from "../../errors";
import { Empty, PageHeader, ReasonButton, usePoll, useToast } from "../../components/ui";
import { count, FilterChips, FilterSummary, SearchToggle, useDebounced, useStored } from "../../components/filters";
import { Flag } from "../../components/Flag";
import { MiddleCut } from "../../components/MiddleCut";
import { countryName, placeOf } from "../../region";
import { mainGroup } from "../../simple";
import { DeleteGroup, GroupEditor } from "../../components/GroupEditor";
import { UnlockNotes, useUnlock, type Unlock } from "../../components/Unlock";
import { linesOf, selectionsOf, type Step } from "./GroupModel";
import { groupLabel, MemberGrid, type GroupTree } from "./GroupMembers";

// Groups with more members than this get their own search and region filter.
const MANY = 12;

// GroupsTab: the policy groups ("line groups"). Groups of a country (a
// group with country: XX gathers every line that exits there, whatever
// its source) come first; a country with lines and no group yet offers
// to make one. Each group is a compact card that opens to its members.
export default function GroupsTab({ tabs }: { tabs: ReactNode }) {
  const { status, refresh, runTest, regions } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const { data: nodes, reload } = usePoll(api.nodes, 30000);
  // The groups as the profile writes them: what the editor changes.
  const { data: config, reload: reloadConfig } = usePoll(api.groupConfig, 10000);
  const [openS, setOpenS] = useStored("linker.lines.open", "[]");
  const open = useMemo(() => {
    try {
      return new Set(JSON.parse(openS) as string[]);
    } catch {
      return new Set<string>();
    }
  }, [openS]);
  // toggle opens or closes a card; was: the name it had before a rename.
  const toggle = (name: string, on = !open.has(name), was = name) => {
    const n = new Set(open);
    n.delete(was);
    if (on) n.add(name);
    else n.delete(name);
    setOpenS(JSON.stringify([...n]));
  };
  const [dialog, setDialog] = useState<{ edit?: ProfileGroup }>();
  const [deleting, setDeleting] = useState<string>();
  const groups = status?.groups ?? [];
  const main = mainGroup(status)?.name;
  const byCountry = groups.filter((g) => g.country);
  const others = groups.filter((g) => !g.country);
  // Countries with measured lines (a country group follows measured exits)
  // and no group yet.
  const missing = useMemo(() => {
    const have = new Set(byCountry.map((g) => g.country!.toUpperCase()));
    const c = count(
      (nodes?.nodes ?? []).filter((n) => regions[n.name]?.country),
      (n) => regions[n.name]!.country!.toUpperCase(),
    );
    return [...c.entries()].filter(([cc]) => !have.has(cc)).sort((a, b) => b[1] - a[1]);
  }, [nodes, regions, byCountry.map((g) => g.country).join()]); // eslint-disable-line react-hooks/exhaustive-deps

  const makeRegion = async (cc: string) => {
    let name = t("ln.regionGroupName", { name: countryName(cc, lang) });
    if (groups.some((g) => g.name === name)) name = `${name} (${cc})`;
    try {
      toast.ok(changeText(await api.setGroup({ name, type: "smart", country: cc }), t));
      toggle(name, true);
      reloadConfig();
      refresh();
    } catch (e) {
      toast.fail(e);
    }
  };
  // pick chooses the last step's member, and has the groups above it use
  // the way to it (selectionsOf).
  const pick = async (path: Step[]) => {
    const todo = selectionsOf(path);
    if (!todo.length) return;
    try {
      for (const { group, member } of todo) await api.select(group, member);
    } catch (e) {
      toast.fail(e);
    } finally {
      refresh();
    }
  };
  const testGroup = (g: GroupState) => {
    if (!status?.running) return toast.fail(t("pol.needStart"));
    runTest(g.members.filter((m) => m !== "DIRECT" && m !== "REJECT")).catch(toast.fail);
  };
  const nodeByName = new Map((nodes?.nodes ?? []).map((n) => [n.name, n]));
  const groupByName = new Map(groups.map((g) => [g.name, g]));
  const configByName = new Map((config?.groups ?? []).map((g) => [g.name, g]));

  // Service checks for a group's lines: the same checks, cache, pacing and
  // limit as the Nodes tab; results show as tags on the members. One check
  // runs at a time; checking is the group it was started for.
  const unlockOn = !!status?.features?.unlock;
  const unl = useUnlock(unlockOn, !!status?.running);
  const [checking, setChecking] = useState<string>();
  const tree: GroupTree = { groupByName, nodeByName, pick, unlock: unlockOn ? unl : undefined };

  const card = (g: GroupState) => {
    // Not in config: groups overrides add, and per-app groups ("App: …"),
    // which are not edited here. The main group stays: a line is chosen in it.
    const own = configByName.get(g.name);
    return (
      <MiniGroup
        key={g.name}
        g={g}
        open={open.has(g.name)}
        onToggle={() => toggle(g.name)}
        tree={tree}
        onTest={() => testGroup(g)}
        checks={
          unlockOn
            ? {
                u: unl,
                mine: unl.running && (!checking || checking === g.name),
                onCheck: (lines) => {
                  setChecking(g.name);
                  unl.start(lines);
                },
              }
            : undefined
        }
        onEdit={own && nodes ? () => setDialog({ edit: own }) : undefined}
        onRemove={g.name !== main && (own || g.name.startsWith("App: ")) ? () => setDeleting(g.name) : undefined}
      />
    );
  };

  return (
    <>
      <PageHeader full title={t("loc.title")} subtitle={t("ln.subtitle")}>
        <button className="btn-primary" disabled={!config || !nodes} onClick={() => setDialog({})} data-new-group>
          <Plus size={14} /> {t("ln.newGroup")}
        </button>
      </PageHeader>
      <div className="flex-1 space-y-4 overflow-y-auto overflow-x-hidden px-10 pb-10">
        {tabs}
        <p className="max-w-[62ch] text-[12px] leading-relaxed text-muted">{t("ln.groupsIntro")}</p>
        {unlockOn && <UnlockNotes u={unl} />}
        {groups.length === 0 && (
          <Empty icon={<Layers size={28} />} title={t("pol.empty")}>
            {t("pol.emptyBody")}
          </Empty>
        )}
        {(byCountry.length > 0 || missing.length > 0) && (
          <section className="space-y-2" data-groups-region>
            <h2 className="flex items-center gap-2 text-[13px] font-medium text-muted">
              {t("ln.byRegion")}
              <span className="text-[12px] font-normal tabular-nums">{byCountry.length}</span>
            </h2>
            <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(16rem,1fr))]">
              {byCountry.map(card)}
              {missing.map(([cc, n]) => (
                <button
                  key={cc}
                  onClick={() => makeRegion(cc)}
                  data-make-region={cc}
                  className="flex min-w-0 items-center gap-3 rounded-xl border border-dashed border-line p-3.5 text-left transition-colors hover:border-fg/25"
                >
                  <Flag code={cc} size={18} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-[13px] font-medium">{countryName(cc, lang)}</span>
                    <span className="block truncate text-[12px] text-muted">{t("ln.regionLines", { n })}</span>
                  </span>
                  <span className="flex shrink-0 items-center gap-1 text-[12px] text-accent2">
                    <Plus size={13} />
                    {t("ln.makeRegion")}
                  </span>
                </button>
              ))}
            </div>
          </section>
        )}
        {others.length > 0 && (
          <section className="space-y-2" data-groups-other>
            <h2 className="flex items-center gap-2 text-[13px] font-medium text-muted">
              {t("ln.otherGroups")}
              <span className="text-[12px] font-normal tabular-nums">{others.length}</span>
            </h2>
            <div className="grid gap-3 [grid-template-columns:repeat(auto-fill,minmax(16rem,1fr))]">{others.map(card)}</div>
          </section>
        )}
      </div>
      {dialog && config && (
        <GroupEditor
          group={dialog.edit}
          config={config}
          nodes={nodes?.nodes ?? []}
          onClose={() => setDialog(undefined)}
          onDone={(name) => {
            setDialog(undefined);
            toggle(name, true, dialog.edit?.name);
            reload();
            reloadConfig();
            refresh();
          }}
        />
      )}
      {deleting && (
        <DeleteGroup
          name={deleting}
          onClose={() => setDeleting(undefined)}
          onDone={() => {
            setDeleting(undefined);
            toggle(deleting, false);
            reloadConfig();
            refresh();
          }}
        />
      )}
    </>
  );
}

// GroupChecks are the tab's service checks as one card uses them: mine
// says whether the check under way can be stopped here.
type GroupChecks = { u: Unlock; mine: boolean; onCheck: (lines: string[]) => void };

// MiniGroup is one group: closed, its name, type and what it uses now;
// open (taking the whole row), every member with scores and the latest
// switch, as the former Policy groups page showed.
function MiniGroup({
  g,
  open,
  onToggle,
  tree,
  onTest,
  checks,
  onEdit,
  onRemove,
}: {
  g: GroupState;
  open: boolean;
  onToggle: () => void;
  tree: GroupTree;
  onTest: () => void;
  checks?: GroupChecks;
  onEdit?: () => void;
  onRemove?: () => void;
}) {
  const { status, regions } = useApp();
  const { t, lang } = useT();
  const nicks = status?.nicknames ?? {};
  // A load balancer has no one choice: each connection picks.
  const current = g.type !== "load-balance" ? g.selected : undefined;
  const exit = current && g.now && g.now !== current ? g.now : undefined;
  const shownNow = exit ?? current;
  const nowCode = shownNow && tree.nodeByName.has(shownNow) ? placeOf(shownNow, lang, regions[shownNow]?.country, regions[shownNow]?.city).code : undefined;
  return (
    <section className={`card min-w-0 ${open ? "col-span-full" : ""}`} data-group={g.name}>
      <button className="flex w-full min-w-0 items-center gap-3 p-3.5 text-left" aria-expanded={open} onClick={onToggle} data-fold>
        <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-fg/[0.06] text-muted">
          {g.country ? <Flag code={g.country.toUpperCase()} size={18} /> : <Layers size={15} />}
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex min-w-0 items-center gap-2">
            <span className="truncate text-[14px] font-semibold">{g.name}</span>
            <span className="shrink-0 rounded bg-fg/5 px-1.5 py-px text-[10px] text-muted">
              {t(groupLabel(g.type))}
              {g.type === "load-balance" && ` · ${t(g.strategy === "consistent-hashing" ? "group.consistent-hashing" : "group.round-robin")}`}
            </span>
          </span>
          <span className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[12px] text-muted" data-group-current>
            {nowCode && <Flag code={nowCode} size={12} />}
            <MiddleCut
              lazy
              text={shownNow ? t("pol.using", { name: exit ? `${nicks[current!] || current} → ${nicks[exit] || exit}` : nicks[shownNow] || shownNow }) : t("pol.members", { n: g.members.length })}
              className="min-w-0 flex-1"
            />
          </span>
        </span>
        <ChevronRight size={15} className={`shrink-0 text-muted transition-transform ${open ? "rotate-90" : ""}`} />
      </button>
      {open && (
        <div className="border-t border-line px-3.5 pb-3.5 pt-3">
          <GroupDetail g={g} tree={tree} checks={checks}>
            <button className="btn-ghost" onClick={onTest}>
              <Zap size={13} /> {t("pol.test")}
            </button>
            {onEdit && (
              <button className="btn-ghost" onClick={onEdit} aria-label={t("grp.editName", { name: g.name })}>
                <Pencil size={13} /> {t("ln.edit")}
              </button>
            )}
            {onRemove && (
              <button className="btn-ghost text-muted" onClick={onRemove} aria-label={t("grp.deleteName", { name: g.name })}>
                <Trash2 size={13} /> {t("ln.delete")}
              </button>
            )}
          </GroupDetail>
        </div>
      )}
    </section>
  );
}

// GroupDetail is a group's members (a group with many gets its own search
// and region filter, remembered per group), latest switch and actions
// (children). A service check covers the members shown, which is the whole
// group unless it is filtered.
function GroupDetail({ g, tree, checks, children }: { g: GroupState; tree: GroupTree; checks?: GroupChecks; children: ReactNode }) {
  const { status, regions } = useApp();
  const { t, lang } = useT();
  const nicks = status?.nicknames ?? {};
  const many = g.members.length > MANY;
  const [q, setQ] = useStored(`linker.pol.q.${g.name}`, "");
  const qd = useDebounced(q).trim().toLowerCase();
  const [region, setRegion] = useStored(`linker.pol.region.${g.name}`, "all");
  // Worked out only when the members or regions change: the status, new
  // every two seconds, would otherwise match thousands of names each time.
  const memberKey = g.members.join("\n");
  const groupKey = [...tree.groupByName.keys()].join("\n");
  const places = useMemo(
    () =>
      new Map(
        many ? g.members.filter((m) => m !== "DIRECT" && m !== "REJECT" && !tree.groupByName.has(m)).map((m) => [m, placeOf(m, lang, regions[m]?.country, regions[m]?.city)]) : [],
      ),
    [memberKey, groupKey, regions, lang, many], // eslint-disable-line react-hooks/exhaustive-deps
  );
  const placeOfMember = (m: string) => places.get(m);
  const searched = many && qd ? g.members.filter((m) => `${m} ${nicks[m] ?? ""} ${placeOfMember(m)?.place ?? ""}`.toLowerCase().includes(qd)) : g.members;
  const regionCounts = count(searched, (m) => placeOfMember(m)?.code || "?");
  const regionOptions = [...regionCounts.entries()]
    .sort((a, b) => (a[0] === "?" ? 1 : 0) - (b[0] === "?" ? 1 : 0) || b[1] - a[1])
    .map(([k, n]) => ({
      key: k,
      label:
        k === "?" ? (
          t("pol.otherMembers")
        ) : (
          <>
            <Flag code={k} size={14} />
            {countryName(k, lang)}
          </>
        ),
      count: n,
    }));
  const regionOn = region !== "all" && regionCounts.has(region) ? region : "all";
  const shown = many && regionOn !== "all" ? searched.filter((m) => (placeOfMember(m)?.code || "?") === regionOn) : searched;
  const lines = checks ? linesOf(shown, tree.groupByName, (m) => tree.nodeByName.has(m)) : [];
  // Why a fallback group is not on its first member.
  const fallbackWhy = () => {
    const ahead = g.members.slice(0, Math.max(0, g.members.indexOf(g.selected)));
    const reason = (r?: string) => {
      if (!r) return t("pol.backupUnknown");
      const check = /^health check failed: (.*)$/s.exec(r);
      if (check) return t("pol.downCheck", { err: check[1] });
      const fails = /^(\d+) connection failures in a row: (.*)$/s.exec(r);
      if (fails) return t("pol.downFailures", { n: fails[1], err: fails[2] });
      return r;
    };
    return [t("pol.backupUsing", { name: g.selected }), ...ahead.map((m) => t("pol.backupWhy", { name: m, reason: reason(g.unhealthy?.[m]) }))].join("\n");
  };
  // Why a smart group last moved: the core's reason is English, so it is
  // worded again from its parts.
  const switchWhy = () => {
    const sw = g.last_switch;
    if (!sw) return "";
    if (/ was fastest in a speed test/.test(sw.reason)) return t("pol.switchSpeedTest", { to: sw.to });
    if (!sw.from) return /first to connect/.test(sw.reason) ? t("pol.firstConnect") : t("pol.firstHealth");
    if (/is not tested yet/.test(sw.reason)) return t("pol.switchTested", { from: sw.from, to: sw.to });
    if (!sw.failover) return t("pol.switchBetter", { from: sw.from, to: sw.to });
    const fails = /is down \((\d+) connection failures in a row\)/.exec(sw.reason);
    if (fails) return t("pol.switchDownFailures", { from: sw.from, n: fails[1] });
    if (/is down \(health check failed\)/.test(sw.reason)) return t("pol.switchDownCheck", { from: sw.from });
    return t("pol.switchDown", { from: sw.from });
  };
  return (
    <>
      {/* Above the members: a group with thousands of them has no near end. */}
      <div className="mb-3 flex flex-wrap items-center gap-2">
        {children}
        {checks &&
          (checks.mine ? (
            <button className="btn-ghost" onClick={checks.u.stop} disabled={checks.u.stopping} data-unlock-stop>
              {checks.u.stopping ? <Loader2 size={13} className="animate-spin" /> : <Square size={11} />} {t("unl.stop")}
            </button>
          ) : (
            <ReasonButton
              className="btn-ghost"
              off={status?.running || lines.length === 0 ? undefined : t("unl.off")}
              // One check at a time; without lines there is nothing to check.
              disabled={checks.u.running || lines.length === 0}
              title={t("pol.checkHint", { n: lines.length })}
              onClick={() => checks.onCheck(lines)}
              data-unlock-check
            >
              <ScanSearch size={13} /> {t("unl.check")}
            </ReasonButton>
          ))}
      </div>
      <div className="mb-2 flex flex-wrap items-center gap-2 text-[12px] text-muted">
        <span>{t("pol.members", { n: g.members.length })}</span>
        {g.type === "fallback" && g.selected && g.members.length > 0 && g.selected !== g.members[0] && (
          <span className="group/backup relative" tabIndex={0} aria-label={`${t("pol.onBackup")}: ${fallbackWhy()}`}>
            <span className="cursor-help rounded bg-warn/15 px-1.5 py-px text-[10px] font-medium text-warn">{t("pol.onBackup")}</span>
            <span
              role="tooltip"
              className="pointer-events-none absolute left-0 top-full z-20 mt-1.5 hidden w-72 whitespace-pre-line rounded-lg border border-line bg-panel px-3 py-2 text-[12px] leading-relaxed text-fg shadow-lg group-hover/backup:block group-focus/backup:block"
            >
              {fallbackWhy()}
            </span>
          </span>
        )}
      </div>
      {g.last_switch && (
        <p className="mb-2 truncate text-[12px] text-muted" title={g.last_switch.reason} data-group-switch>
          {t(g.last_switch.from ? "pol.lastSwitch" : "pol.firstPick", {
            time: new Date(g.last_switch.at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }),
            from: g.last_switch.from,
            to: g.last_switch.to,
          })}
          {" · "}
          {switchWhy()}
        </p>
      )}
      {!!g.site_moves && (
        <p className="mb-2 truncate text-[12px] text-muted" data-site-moves>
          {t("pol.siteMoves", { n: g.site_moves })}
        </p>
      )}
      {many && (
        <div className="mb-3 space-y-2">
          <div className="flex items-center gap-2">
            {regionOptions.length > 1 ? <FilterChips fit max={5} label={t("loc.filterRegion")} value={regionOn} onChange={setRegion} options={regionOptions} /> : <div className="flex-1" />}
            <SearchToggle value={q} onChange={setQ} placeholder={t("pol.searchGroup", { group: g.name })} />
          </div>
          <FilterSummary active={qd !== "" || regionOn !== "all"} onClear={() => (setQ(""), setRegion("all"))} text={t("pol.shown", { n: shown.length, total: g.members.length })} />
        </div>
      )}
      <MemberGrid g={g} shown={shown} path={[]} tree={tree} listKey={`${qd}\n${regionOn}`} />
    </>
  );
}
