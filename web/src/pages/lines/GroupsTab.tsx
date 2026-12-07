import { useMemo, useState, type ReactNode } from "react";
import { ChevronRight, Layers, Loader2, Pencil, Plus, Trash2, Zap } from "lucide-react";
import { api, type GroupState, type NodeInfo } from "../../api";
import { useApp } from "../../state";
import { useT } from "../../i18n";
import { changeText } from "../../errors";
import { Empty, Modal, PageHeader, usePoll, useToast } from "../../components/ui";
import { count, CurrentTag, currentBar, currentTint, DelayCell, FilterChips, FilterSummary, SearchToggle, useDebounced, useStored } from "../../components/filters";
import { Flag } from "../../components/Flag";
import { countryName, placeOf } from "../../region";
import { mainGroup } from "../../simple";

// Groups with more members than this get their own search and region filter.
const MANY = 12;

const groupLabel = (type: string) =>
  type === "url-test" ? "group.url-test" : type === "fallback" ? "group.fallback" : type === "load-balance" ? "group.load-balance" : type === "smart" ? "group.smart" : "group.select";

// Groups a person can edit here: members listed by hand, a type this
// dialog offers, and not one of Linker's per-app groups.
// The main group (the default line's) is not: it must stay the first
// select group.
const editable = (g: GroupState, main?: string) =>
  !!g.picked && !!g.proxies && g.name !== main && (g.type === "select" || g.type === "smart") && !g.name.startsWith("App: ");

// GroupsTab: the policy groups ("line groups"). Groups of a country (a
// group with country: XX gathers every line that exits there, whatever
// its source) come first; a country with lines and no group yet offers
// to make one. Each group is a compact card that opens to its members.
export default function GroupsTab({ tabs }: { tabs: ReactNode }) {
  const { status, refresh, runTest, regions } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const { data: nodes, reload } = usePoll(api.nodes, 30000);
  const [openS, setOpenS] = useStored("linker.lines.open", "[]");
  const open = useMemo(() => {
    try {
      return new Set(JSON.parse(openS) as string[]);
    } catch {
      return new Set<string>();
    }
  }, [openS]);
  const toggle = (name: string, on = !open.has(name)) => {
    const n = new Set(open);
    if (on) n.add(name);
    else n.delete(name);
    setOpenS(JSON.stringify([...n]));
  };
  const [dialog, setDialog] = useState<{ edit?: GroupState }>();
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
      refresh();
    } catch (e) {
      toast.fail(e);
    }
  };
  const select = async (g: GroupState, m: string) => {
    if (g.type !== "select" || g.selected === m) return;
    try {
      await api.select(g.name, m);
      refresh();
    } catch (e) {
      toast.fail(e);
    }
  };
  const testGroup = (g: GroupState) => {
    if (!status?.running) return toast.fail(t("pol.needStart"));
    runTest(g.members.filter((m) => m !== "DIRECT" && m !== "REJECT")).catch(toast.fail);
  };
  const remove = async (g: GroupState) => {
    try {
      toast.ok(changeText(await api.removeGroup(g.name), t));
      toggle(g.name, false);
      refresh();
    } catch (e) {
      toast.fail(e);
    }
  };
  const nodeByName = new Map((nodes?.nodes ?? []).map((n) => [n.name, n]));

  const card = (g: GroupState) => (
    <MiniGroup
      key={g.name}
      g={g}
      open={open.has(g.name)}
      onToggle={() => toggle(g.name)}
      nodeByName={nodeByName}
      onSelect={(m) => select(g, m)}
      onTest={() => testGroup(g)}
      onEdit={editable(g, main) ? () => setDialog({ edit: g }) : undefined}
      onRemove={g.name !== main ? () => remove(g) : undefined}
    />
  );

  return (
    <>
      <PageHeader title={t("loc.title")} subtitle={t("ln.subtitle")}>
        <button className="btn-primary" onClick={() => setDialog({})} data-new-group>
          <Plus size={14} /> {t("ln.newGroup")}
        </button>
      </PageHeader>
      <div className="flex-1 space-y-4 overflow-y-auto overflow-x-hidden px-10 pb-10">
        {tabs}
        <p className="max-w-[62ch] text-[12.5px] leading-relaxed text-muted">{t("ln.groupsIntro")}</p>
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
                    <span className="block truncate text-[13.5px] font-medium">{countryName(cc, lang)}</span>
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
      {dialog && (
        <GroupDialog
          edit={dialog.edit}
          nodes={nodes?.nodes ?? []}
          onClose={() => setDialog(undefined)}
          onDone={(name) => {
            setDialog(undefined);
            toggle(name, true);
            reload();
            refresh();
          }}
        />
      )}
    </>
  );
}

// MiniGroup is one group: closed, its name, type and what it uses now;
// open (taking the whole row), every member with scores and the latest
// switch, as the former Policy groups page showed.
function MiniGroup({
  g,
  open,
  onToggle,
  nodeByName,
  onSelect,
  onTest,
  onEdit,
  onRemove,
}: {
  g: GroupState;
  open: boolean;
  onToggle: () => void;
  nodeByName: Map<string, NodeInfo>;
  onSelect: (m: string) => void;
  onTest: () => void;
  onEdit?: () => void;
  onRemove?: () => void;
}) {
  const { status, regions } = useApp();
  const { t, lang } = useT();
  const nicks = status?.nicknames ?? {};
  const [confirm, setConfirm] = useState(false);
  // A load balancer has no one choice: each connection picks.
  const current = g.type !== "load-balance" ? g.selected : undefined;
  const exit = current && g.now && g.now !== current ? g.now : undefined;
  const shownNow = exit ?? current;
  const nowCode = shownNow && nodeByName.has(shownNow) ? placeOf(shownNow, lang, regions[shownNow]?.country, regions[shownNow]?.city).code : undefined;
  return (
    <section className={`card min-w-0 ${open ? "col-span-full" : ""}`} data-group={g.name}>
      <button className="flex w-full min-w-0 items-center gap-3 p-3.5 text-left" aria-expanded={open} onClick={onToggle}>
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
            <span className="truncate">
              {shownNow ? t("pol.using", { name: exit ? `${nicks[current!] || current} → ${nicks[exit] || exit}` : nicks[shownNow] || shownNow }) : t("pol.members", { n: g.members.length })}
            </span>
          </span>
        </span>
        <ChevronRight size={15} className={`shrink-0 text-muted transition-transform ${open ? "rotate-90" : ""}`} />
      </button>
      {open && (
        <div className="border-t border-line px-3.5 pb-3.5 pt-3">
          <GroupDetail g={g} nodeByName={nodeByName} onSelect={onSelect} />
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <button className="btn-ghost" onClick={onTest}>
              <Zap size={13} /> {t("pol.test")}
            </button>
            {onEdit && (
              <button className="btn-ghost" onClick={onEdit}>
                <Pencil size={13} /> {t("ln.edit")}
              </button>
            )}
            {onRemove &&
              (confirm ? (
                <>
                  <button className="btn-ghost border-bad text-bad" onClick={() => (setConfirm(false), onRemove())}>
                    <Trash2 size={13} /> {t("ln.deleteConfirm", { name: g.name })}
                  </button>
                  <button className="btn-ghost" onClick={() => setConfirm(false)}>
                    {t("share.cancel")}
                  </button>
                </>
              ) : (
                <button className="btn-ghost text-muted" onClick={() => setConfirm(true)}>
                  <Trash2 size={13} /> {t("ln.delete")}
                </button>
              ))}
          </div>
        </div>
      )}
    </section>
  );
}

// GroupDetail is a group's members (a group with many gets its own search
// and region filter, remembered per group), scores and latest switch.
function GroupDetail({ g, nodeByName, onSelect }: { g: GroupState; nodeByName: Map<string, NodeInfo>; onSelect: (m: string) => void }) {
  const { status, delays, testing, regions } = useApp();
  const { t, lang } = useT();
  const nicks = status?.nicknames ?? {};
  const many = g.members.length > MANY;
  const [q, setQ] = useStored(`linker.pol.q.${g.name}`, "");
  const qd = useDebounced(q).trim().toLowerCase();
  const [region, setRegion] = useStored(`linker.pol.region.${g.name}`, "all");
  const isGroup = (m: string) => status?.groups?.some((x) => x.name === m);
  const placeOfMember = (m: string) => (m === "DIRECT" || m === "REJECT" || isGroup(m) ? undefined : placeOf(m, lang, regions[m]?.country, regions[m]?.city));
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
  const current = g.type !== "load-balance" ? g.selected : undefined;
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
    if (!sw.from) return /first to connect/.test(sw.reason) ? t("pol.firstConnect") : t("pol.firstHealth");
    if (/is not tested yet/.test(sw.reason)) return t("pol.switchTested", { from: sw.from, to: sw.to });
    if (!sw.failover) return t("pol.switchBetter", { from: sw.from, to: sw.to });
    const fails = /is down \((\d+) connection failures in a row\)/.exec(sw.reason);
    if (fails) return t("pol.switchDownFailures", { from: sw.from, n: fails[1] });
    if (/is down \(health check failed\)/.test(sw.reason)) return t("pol.switchDownCheck", { from: sw.from });
    return t("pol.switchDown", { from: sw.from });
  };
  const scoreDetail = (m: string) => {
    const sc = g.scores?.[m];
    if (!sc || sc.samples === 0) return t("pol.scoreDetailNone");
    const lines: string[] = [];
    if (sc.down && sc.down_reason === "failures") lines.push(t("pol.detailDownFailures", { n: sc.failures ?? 0 }));
    else if (sc.down && sc.down_reason === "check") lines.push(t("pol.detailDownCheck"));
    lines.push(t("pol.detailScore", { score: sc.score }));
    lines.push(sc.few ? t("pol.detailFew") : t("pol.detailRate", { rate: Math.round(sc.success_rate * 100) }));
    lines.push(sc.latency_ms ? t("pol.detailMs", { ms: sc.latency_ms }) : t("pol.detailNoMs"));
    lines.push(t("pol.detailResults", { n: sc.samples }));
    return lines.join("\n");
  };
  const scoreBadge = (m: string) => {
    const sc = g.scores?.[m];
    if (!sc || sc.samples === 0) return t("pol.scoreUntested");
    if (sc.down && sc.down_reason === "failures") return t("pol.scoreDownFailures", { n: sc.failures ?? 0 });
    if (sc.down && sc.down_reason === "check") return t("pol.scoreDownCheck");
    if (sc.down) return t("pol.scoreDown");
    if (sc.few) return t("pol.scoreFew");
    return t("pol.score", { n: sc.score });
  };
  return (
    <>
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
      <div className="grid gap-2 [grid-template-columns:repeat(auto-fill,minmax(13rem,1fr))]">
        {shown.map((m) => {
          const n = nodeByName.get(m);
          const on = m === current;
          const sc = g.scores?.[m];
          const p = placeOfMember(m);
          return (
            <button
              key={m}
              data-member={m}
              aria-current={on || undefined}
              onClick={() => onSelect(m)}
              disabled={g.type !== "select"}
              title={g.scores ? scoreDetail(m) : m}
              className={`relative flex min-w-0 items-center gap-2.5 overflow-hidden rounded-lg border px-3 py-2 text-left transition-colors disabled:cursor-default ${
                on ? `border-accent shadow-[0_0_0_0.5px_rgb(var(--accent))] ${currentTint}` : "border-line hover:border-fg/20 hover:bg-fg/[0.02]"
              }`}
            >
              {on && currentBar}
              {p?.code && <Flag code={p.code} size={14} />}
              <div className="min-w-0 flex-1">
                <div className="flex min-w-0 items-center gap-1.5">
                  <span className="truncate text-[13px] font-medium">{nicks[m] || m}</span>
                  {g.scores && (
                    <span
                      className={`ml-auto shrink-0 rounded px-1.5 py-px text-[10px] font-medium tabular-nums ${
                        sc?.down ? "bg-bad/15 text-bad" : !sc || sc.samples === 0 || sc.few ? "bg-fg/5 text-muted" : "bg-accent/10 text-accent-ink"
                      }`}
                      data-score
                    >
                      {scoreBadge(m)}
                    </span>
                  )}
                </div>
                <div className="flex min-w-0 items-center gap-1.5 text-[11px] text-muted">
                  {on && <CurrentTag>{t("loc.current")}</CurrentTag>}
                  <span className="truncate">
                    {n
                      ? `${n.type}${n.transport ? ` · ${n.transport.type}` : ""}${n.tls?.reality ? " · reality" : ""}`
                      : m === "DIRECT" || m === "REJECT"
                        ? t("pol.builtin")
                        : t("pol.group")}
                  </span>
                </div>
              </div>
              {testing.has(m) ? <Loader2 size={12} className="animate-spin text-muted" /> : <DelayCell d={delays[m]} className="text-[11px]" />}
            </button>
          );
        })}
      </div>
    </>
  );
}

// GroupDialog makes a line group from lines picked by hand, across
// sources, or edits one made that way.
function GroupDialog({ edit, nodes, onClose, onDone }: { edit?: GroupState; nodes: NodeInfo[]; onClose: () => void; onDone: (name: string) => void }) {
  const { status, regions } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const nicks = status?.nicknames ?? {};
  const [name, setName] = useState(edit?.name ?? "");
  const [type, setType] = useState(edit?.type === "smart" ? "smart" : "select");
  // As the profile lists them: not what overrides or the sources in use
  // made of them.
  const [picked, setPicked] = useState<string[]>(edit?.proxies ?? []);
  const [q, setQ] = useState("");
  const [busy, setBusy] = useState(false);
  const needle = q.trim().toLowerCase();
  const otherGroups = (status?.groups ?? []).map((g) => g.name).filter((g) => g !== edit?.name);
  // Lines by source, then groups and DIRECT.
  const bySource = useMemo(() => {
    const m = new Map<string, NodeInfo[]>();
    for (const n of nodes) {
      if (needle && !`${n.name} ${nicks[n.name] ?? ""}`.toLowerCase().includes(needle)) continue;
      const list = m.get(n.source) ?? [];
      list.push(n);
      m.set(n.source, list);
    }
    return [...m.entries()];
  }, [nodes, needle]); // eslint-disable-line react-hooks/exhaustive-deps
  const flip = (m: string) => setPicked((p) => (p.includes(m) ? p.filter((x) => x !== m) : [...p, m]));
  const save = async () => {
    const n = name.trim();
    if (!n || picked.length === 0) return;
    // Setting a group replaces the one with that name: a new one must not
    // take a name in use.
    if (!edit && ((status?.groups ?? []).some((g) => g.name === n) || nodes.some((x) => x.name === n))) return toast.fail(t("ln.nameTaken", { name: n }));
    setBusy(true);
    try {
      toast.ok(changeText(await api.setGroup({ name: n, type, proxies: picked }), t));
      onDone(n);
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const row = (m: string, label: ReactNode, hint?: string) => (
    <label key={m} className="flex cursor-pointer items-center gap-2.5 rounded-md px-2 py-1.5 text-[13px] hover:bg-fg/[0.04]">
      <input type="checkbox" checked={picked.includes(m)} onChange={() => flip(m)} />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {hint && <span className="shrink-0 text-[11.5px] text-muted">{hint}</span>}
    </label>
  );
  return (
    <Modal
      wide
      title={edit ? t("ln.editTitle", { name: edit.name }) : t("ln.newTitle")}
      onClose={onClose}
      footer={
        <>
          <button className="btn-ghost" onClick={onClose}>
            {t("share.cancel")}
          </button>
          <button className="btn-primary" disabled={busy || !name.trim() || picked.length === 0} onClick={save}>
            {edit ? t("ln.saveN", { n: picked.length }) : t("ln.createN", { n: picked.length })}
          </button>
        </>
      }
    >
      <div className="space-y-3">
        <label className="block">
          <span className="mb-1 block text-[12.5px] text-muted">{t("ln.groupName")}</span>
          <input
            className="field h-9 w-full px-2.5 text-[14px]"
            value={name}
            disabled={!!edit}
            onChange={(e) => setName(e.target.value)}
            placeholder={t("ln.groupNamePh")}
            autoFocus={!edit}
          />
        </label>
        <div>
          <span className="mb-1 block text-[12.5px] text-muted">{t("ln.groupType")}</span>
          <div className="flex flex-wrap gap-4 text-[13px]">
            {(
              [
                ["select", t("ln.typeSelect")],
                ["smart", t("ln.typeSmart")],
              ] as const
            ).map(([v, label]) => (
              <label key={v} className="flex cursor-pointer items-center gap-1.5">
                <input type="radio" name="group-type" checked={type === v} onChange={() => setType(v)} />
                {label}
              </label>
            ))}
          </div>
        </div>
        <div>
          <span className="mb-1 block text-[12.5px] text-muted">{t("ln.members")}</span>
          <input className="field mb-2 h-8 w-full px-2.5 text-[13px]" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("ln.viaSearch")} aria-label={t("ln.viaSearch")} />
          <div className="max-h-[42vh] overflow-y-auto rounded-lg border border-line p-1">
            {bySource.map(([src, list]) => (
              <div key={src}>
                <div className="px-2 pb-1 pt-2 text-[11.5px] font-medium text-muted">{src === "profile" ? t("loc.manual") : src.replace(/^subscription:/, "")}</div>
                {list.map((n) => {
                  const p = placeOf(n.name, lang, regions[n.name]?.country, regions[n.name]?.city);
                  return row(
                    n.name,
                    <span className="flex min-w-0 items-center gap-1.5">
                      {p.code && <Flag code={p.code} size={13} />}
                      <span className="truncate">{nicks[n.name] || n.name}</span>
                    </span>,
                    p.code ? countryName(p.code, lang) : undefined,
                  );
                })}
              </div>
            ))}
            {!needle && (
              <div>
                <div className="px-2 pb-1 pt-2 text-[11.5px] font-medium text-muted">{t("ln.groupsAndDirect")}</div>
                {row("DIRECT", t("pol.viaDirect"))}
                {otherGroups.map((g) => row(g, g, t("pol.group")))}
              </div>
            )}
          </div>
          <p className="mt-2 text-[12px] text-muted">{t("ln.groupHint")}</p>
        </div>
      </div>
    </Modal>
  );
}
