import { useEffect, useMemo, useState } from "react";
import { api, LinkerError, type ChangeItem, type GroupConfigList, type NodeInfo, type ProfileGroup } from "../api";
import { changeText, errorText } from "../errors";
import { useT, type Key } from "../i18n";
import { mainGroup } from "../simple";
import { countryName, placeOf } from "../region";
import { useApp } from "../state";
import { GROUP_TYPES, groupRequest, leadsTo, pickItems, tailnetRefused, type GroupType } from "../pages/lines/GroupModel";
import { MoreButton, usePaged } from "../pages/lines/GroupMore";
import { useDebounced } from "./filters";
import { Flag } from "./Flag";
import { Checkbox, errorMessage, Modal, useToast } from "./ui";

// Policy groups are edited one at a time (#295): the form sends the
// whole group (POST /v1/groups/set); settings it has no field for
// (include_all, country, pick, tolerance, timeout) are kept as they were.

const typeLabel: Record<GroupType, Key> = {
  select: "group.select",
  "url-test": "group.url-test",
  fallback: "group.fallback",
  "load-balance": "group.load-balance",
  smart: "group.smart",
};
const intervals = ["", "1m", "3m", "5m", "10m", "30m"];

// followText says, for a rename's dry run, one thing that follows the new
// name ("group Proxy", "rule DOMAIN,x,New", "chain of solo").
function followText(c: ChangeItem, t: ReturnType<typeof useT>["t"]): string {
  switch (c.kind) {
    case "group":
      return t("grp.kind.group", { name: c.name });
    case "rule":
      return t("grp.kind.rule", { name: c.name });
    case "via":
      return t("grp.kind.via", { name: c.name });
    default:
      return `${c.kind} ${c.name}`;
  }
}

// GroupEditor creates a group (group undefined) or edits one: name, type,
// members from lines, groups and subscriptions, and the test settings of
// automatic groups. Each change is checked by a dry run as you type, so
// Save is only on for a group the profile accepts.
export function GroupEditor({
  group,
  config,
  nodes,
  onClose,
  onDone,
}: {
  group?: ProfileGroup;
  config: GroupConfigList;
  nodes: NodeInfo[];
  onClose: () => void;
  onDone: (name: string) => void;
}) {
  const { t, lang } = useT();
  const { status, regions } = useApp();
  const toast = useToast();
  const [name, setName] = useState(group?.name ?? "");
  const [type, setType] = useState(group?.type ?? "select");
  const [members, setMembers] = useState<string[]>(group?.proxies ?? []);
  const [use, setUse] = useState<string[]>(group?.use ?? []);
  const [filter, setFilter] = useState(group?.filter ?? "");
  const [url, setURL] = useState(group?.url ?? "");
  const [interval, setInterval] = useState(group?.interval ?? "");
  const [strategy, setStrategy] = useState(group?.strategy ?? "");
  const [q, setQ] = useState("");
  const [problem, setProblem] = useState("");
  const [follows, setFollows] = useState<ChangeItem[]>([]);
  const [followsMore, setFollowsMore] = useState(0);
  const [checked, setChecked] = useState(false);
  const [busy, setBusy] = useState(false);
  const [onlyTicked, setOnlyTicked] = useState(false);
  // The built-in tailnet's policy name, "" without one; undefined until known.
  const [tailnet, setTailnet] = useState<string>();
  useEffect(() => {
    let live = true;
    api.tailscale().then(
      (s) => live && setTailnet(s.configured ? (s.policy ?? "") : ""),
      () => live && setTailnet(""),
    );
    return () => void (live = false);
  }, []);

  const nicks = status?.nicknames ?? {};
  const states = useMemo(() => new Map((status?.groups ?? []).map((g) => [g.name, g])), [status?.groups]);
  const names = useMemo(() => new Set([...states.keys(), ...config.groups.map((g) => g.name), ...nodes.map((n) => n.name), "DIRECT", "REJECT"]), [states, config, nodes]);
  const trimmed = name.trim();
  const oldName = group && trimmed !== group.name ? group.name : undefined;
  const auto = type !== "select";
  // The main group stays one to choose a line in; the daemon puts the
  // automatic group inside it (autoInMain).
  const mainAuto = auto && !!group && group.type === "select" && mainGroup(status)?.name === group.name;
  const req = groupRequest({ name, type, members, use, filter, url, interval, strategy }, group);
  // A new group's name must not be taken; an edited one keeps its own.
  const taken = !!trimmed && trimmed !== group?.name && (names.has(trimmed) || trimmed === tailnet);
  const empty = !members.length && !use.length && !group?.include_all && !group?.country;
  const noTailnet = tailnetRefused(req, tailnet ?? "");

  // Check the group as it would be saved (dry run), debounced.
  const key = JSON.stringify([req, oldName, taken, noTailnet]);
  useEffect(() => {
    setChecked(false);
    if (!trimmed || taken || empty || noTailnet) {
      setProblem("");
      setFollows([]);
      return;
    }
    let live = true; // an answer about an earlier version is not used
    const id = setTimeout(() => {
      api.setGroup(req, { old_name: oldName, dry_run: true }).then(
        (ch) => {
          if (!live) return;
          setProblem("");
          setChecked(true);
          const self = new Set([trimmed, oldName]);
          setFollows(oldName ? (ch.changes ?? []).filter((c) => !(c.kind === "group" && self.has(c.name)) && c.action !== "remove") : []);
          setFollowsMore(oldName ? (ch.changes_more ?? 0) : 0);
        },
        (e) => {
          if (!live) return;
          setFollows([]);
          setProblem(e instanceof LinkerError ? errorText(e.body, t).text : errorMessage(e, t));
        },
      );
    }, 300);
    return () => {
      live = false;
      clearTimeout(id);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);

  const save = async () => {
    setBusy(true);
    try {
      const ch = await api.setGroup(req, { old_name: oldName });
      toast.ok(changeText(ch, t));
      toast.warn(ch.warnings);
      onDone(trimmed);
    } catch (e) {
      setProblem(e instanceof LinkerError ? errorText(e.body, t).text : errorMessage(e, t));
    } finally {
      setBusy(false);
    }
  };

  // What can be ticked. Groups that contain this one are left out (a
  // loop), unless ticked already.
  const ticked = useMemo(() => new Set(members), [members]);
  const needle = useDebounced(q).trim().toLowerCase();
  const labelOf = (m: string) => (m === "DIRECT" ? t("ruleedit.out.direct") : m === "REJECT" ? t("ruleedit.out.reject") : nicks[m] || m);
  const items = useMemo(() => {
    const was = new Set(group?.proxies ?? []);
    const self = group?.name;
    return pickItems({
      members,
      groups: [...states.keys()].filter((g) => g !== self && (!self || was.has(g) || !leadsTo(states, g, self))),
      tailnet: tailnet ?? "",
      nodes,
      match: needle ? (m) => `${m} ${labelOf(m)}`.toLowerCase().includes(needle) : undefined,
      onlyTicked,
    });
    // nicks is a new object on each status; its content is what matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [members, states, tailnet, nodes, needle, onlyTicked, group, t, JSON.stringify(nicks)]);
  const paged = usePaged(items.length, `${needle}\n${onlyTicked}`);
  // Sources that are turned off: their lines still work here, except in
  // the main group and the automatic groups in it.
  const off = new Set((status?.sources ?? []).filter((s) => s.enabled === false).map((s) => s.id));
  const offTag = (
    <span className="ml-1.5 rounded bg-fg/5 px-1.5 py-px text-[10px] font-normal text-muted" title={t("ln.useSourceHint")} data-source-off>
      {t("ln.notInUse")}
    </span>
  );
  const subs = [...new Set([...config.subscriptions, ...use])];
  const toggle = (m: string) => setMembers((ms) => (ms.includes(m) ? ms.filter((x) => x !== m) : [...ms, m]));
  const toggleUse = (s: string) => setUse((us) => (us.includes(s) ? us.filter((x) => x !== s) : [...us, s]));

  const nameProblem = !trimmed ? "" : taken ? t("grp.taken", { name: trimmed }) : "";
  const canSave = !!trimmed && !taken && !empty && !noTailnet && checked && !problem && !busy;

  return (
    <Modal
      title={group ? t("ln.editTitle", { name: group.name }) : t("ln.newTitle")}
      onClose={onClose}
      wide
      footer={
        <>
          <button className="btn-ghost" onClick={onClose}>
            {t("share.cancel")}
          </button>
          <button className="btn-primary" disabled={!canSave} onClick={save}>
            {t("grp.save")}
          </button>
        </>
      }
    >
      <div className="space-y-3 text-[13px]">
        <div>
          <label className="flex items-center gap-3">
            <span className="w-24 shrink-0">{t("grp.name")}</span>
            <input className="field flex-1" data-group-name value={name} placeholder={t("ln.groupNamePh")} maxLength={64} autoFocus onChange={(e) => setName(e.target.value)} />
          </label>
          {nameProblem && <p className="ms-[6.75rem] mt-1 text-[12px] text-bad">{nameProblem}</p>}
          {follows.length > 0 && (
            <div className="ms-[6.75rem] mt-1 text-[12px] text-muted" data-group-follows>
              {t("grp.follow")}
              <ul className="mt-0.5 list-disc ps-4">
                {follows.map((c, i) => (
                  <li key={i} className="break-words">
                    {followText(c, t)}
                  </li>
                ))}
                {followsMore > 0 && <li>{t("asst.card.more", { n: followsMore })}</li>}
              </ul>
            </div>
          )}
        </div>
        <label className="flex items-center gap-3">
          <span className="w-24 shrink-0">{t("grp.type")}</span>
          <select className="field w-56" aria-label={t("grp.type")} value={type} onChange={(e) => setType(e.target.value)}>
            {GROUP_TYPES.map((ty) => (
              <option key={ty} value={ty}>
                {t(typeLabel[ty])}
              </option>
            ))}
          </select>
        </label>
        {type in typeLabel && <p className="ms-[6.75rem] text-[12px] text-muted">{t(`grp.hint.${type as GroupType}`)}</p>}
        {mainAuto && (
          <p className="ms-[6.75rem] text-[12px] text-muted" data-main-auto>
            {t("grp.mainAuto", { name: group.name })}
          </p>
        )}
        {type === "load-balance" && (
          <label className="flex items-center gap-3">
            <span className="w-24 shrink-0">{t("grp.strategy")}</span>
            <select className="field w-56" aria-label={t("grp.strategy")} value={strategy} onChange={(e) => setStrategy(e.target.value)}>
              <option value="">{t("group.round-robin")}</option>
              <option value="consistent-hashing">{t("group.consistent-hashing")}</option>
            </select>
          </label>
        )}
        {auto && (
          <>
            <label className="flex items-center gap-3">
              <span className="w-24 shrink-0">{t("grp.url")}</span>
              <input className="field flex-1 font-mono text-[12px]" aria-label={t("grp.url")} placeholder={t("grp.urlHint")} value={url} onChange={(e) => setURL(e.target.value)} />
            </label>
            <label className="flex items-center gap-3">
              <span className="w-24 shrink-0">{t("grp.interval")}</span>
              <select className="field w-56" aria-label={t("grp.interval")} value={interval} onChange={(e) => setInterval(e.target.value)}>
                {(intervals.includes(interval) ? intervals : [...intervals, interval]).map((iv) => (
                  <option key={iv} value={iv}>
                    {iv || t("grp.intervalDefault")}
                  </option>
                ))}
              </select>
            </label>
          </>
        )}
        <div className="flex items-start gap-3">
          <span className="mt-1.5 w-24 shrink-0">{t("grp.members")}</span>
          <div className="min-w-0 flex-1 rounded-lg border border-line">
            <div className="flex items-center gap-2 border-b border-line px-2 py-1.5">
              <input className="field h-7 min-w-0 flex-1 text-[12px]" aria-label={t("grp.search")} placeholder={t("grp.search")} value={q} onChange={(e) => setQ(e.target.value)} />
              <button
                type="button"
                className={`h-7 shrink-0 rounded-md px-2 text-[12px] ${onlyTicked ? "bg-accent/[0.12] font-medium text-fg" : "text-muted hover:text-fg"}`}
                aria-pressed={onlyTicked}
                title={t("grp.chosenOnly")}
                disabled={!onlyTicked && members.length === 0}
                onClick={() => setOnlyTicked((v) => !v)}
                data-group-ticked
              >
                {t("grp.chosen", { n: members.length })}
              </button>
            </div>
            <ul className="max-h-56 overflow-y-auto py-1 text-[12px]" aria-label={t("grp.members")}>
              {items.slice(0, paged.n).map((it) => {
                if ("head" in it) {
                  const src = it.head === "source" ? it.source : "";
                  return (
                    <li key={`# ${it.head} ${src}`} className="px-3 pb-1 pt-2 text-[11.5px] font-medium text-muted">
                      {it.head === "gone" ? t("grp.gone") : it.head === "policies" ? t("ln.groupsAndDirect") : src === "profile" ? t("loc.manual") : src.replace(/^subscription:/, "")}
                      {off.has(src) && offTag}
                    </li>
                  );
                }
                const { m, kind } = it;
                const code = kind === "line" ? placeOf(m, lang, regions[m]?.country, regions[m]?.city).code : "";
                return (
                  <li key={m}>
                    <label className="flex cursor-pointer items-center gap-2 px-3 py-1 hover:bg-fg/5" title={m} data-pick={m}>
                      <Checkbox checked={ticked.has(m)} onChange={() => toggle(m)} />
                      {code && <Flag code={code} size={13} />}
                      <span className="min-w-0 truncate">{labelOf(m)}</span>
                      {kind === "group" && <span className="shrink-0 rounded bg-fg/5 px-1.5 py-px text-[10px] text-muted">{t("grp.isGroup")}</span>}
                      {kind === "tailnet" && <span className="shrink-0 rounded bg-fg/5 px-1.5 py-px text-[10px] text-muted">Tailscale</span>}
                      {kind === "gone" && tailnet !== undefined && <span className="shrink-0 text-[10px] text-bad">{t("grp.gone")}</span>}
                      <span className="ml-auto shrink-0 text-[11.5px] text-muted">
                        {/* A fallback group tries its members in the order they were ticked. */}
                        {type === "fallback" && ticked.has(m) ? members.indexOf(m) + 1 : code && countryName(code, lang)}
                      </span>
                    </label>
                  </li>
                );
              })}
              {paged.left > 0 && (
                <li>
                  <MoreButton left={paged.left} more={paged.more} />
                </li>
              )}
            </ul>
          </div>
        </div>
        {subs.length > 0 && (
          <div className="flex items-start gap-3">
            <span className="mt-0.5 w-24 shrink-0">{t("grp.subs")}</span>
            <div className="min-w-0 flex-1 space-y-1.5">
              <div className="flex flex-wrap gap-x-4 gap-y-1">
                {subs.map((s) => (
                  <label key={s} className="flex cursor-pointer items-center gap-1.5">
                    <Checkbox checked={use.includes(s)} onChange={() => toggleUse(s)} />
                    {s}
                    {!config.subscriptions.includes(s) && <span className="text-[10px] text-bad">{t("grp.gone")}</span>}
                    {off.has(`subscription:${s}`) && offTag}
                  </label>
                ))}
              </div>
              <p className="text-[12px] text-muted">{t("grp.subsHint")}</p>
              {use.length > 0 && (
                <input className="field w-full font-mono text-[12px]" aria-label={t("grp.filter")} placeholder={t("grp.filterHint")} value={filter} onChange={(e) => setFilter(e.target.value)} />
              )}
            </div>
          </div>
        )}
        {(group?.include_all || group?.country) && (
          <p className="text-[12px] text-muted">{group.include_all ? t("grp.alsoAll") : t("grp.alsoCountry", { country: group.country ?? "" })}</p>
        )}
        {empty && <p className="text-[12px] text-muted">{t("grp.noMembers")}</p>}
        {noTailnet && (
          <p className="text-[12px] text-bad" role="alert" data-group-tailnet>
            {t("grp.tailnetOnly", { name: tailnet ?? "" })}
          </p>
        )}
        {problem && (
          <p className="break-words text-[12px] text-bad" role="alert">
            {problem}
          </p>
        )}
      </div>
    </Modal>
  );
}

// DeleteGroup asks before a group is deleted. A dry run first: while
// rules, other groups, chains or network policies use the group it is not
// deleted, and the dialog names what uses it instead.
export function DeleteGroup({ name, onClose, onDone }: { name: string; onClose: () => void; onDone: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const [state, setState] = useState<{ ok: true } | { refs: string[]; text: string }>();
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api.removeGroup(name, true).then(
      () => setState({ ok: true }),
      (e) => setState({ refs: e instanceof LinkerError ? (e.body.details ?? []) : [], text: e instanceof LinkerError ? errorText(e.body, t).text : errorMessage(e, t) }),
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [name]);
  const remove = async () => {
    setBusy(true);
    try {
      toast.ok(changeText(await api.removeGroup(name), t));
      onDone();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const inUse = state && !("ok" in state);
  return (
    <Modal
      title={inUse ? t("grp.inUseTitle", { name }) : t("grp.deleteTitle", { name })}
      onClose={onClose}
      footer={
        inUse ? (
          <button className="btn-ghost" onClick={onClose}>
            {t("common.close")}
          </button>
        ) : (
          <>
            <button className="btn-ghost" onClick={onClose}>
              {t("share.cancel")}
            </button>
            <button className="btn bg-bad text-white hover:bg-bad/90" disabled={!state || busy} onClick={remove}>
              {t("grp.delete")}
            </button>
          </>
        )
      }
    >
      <div className="text-[13px]" data-group-delete={inUse ? "in-use" : state ? "ok" : "checking"}>
        {!state && <p className="text-muted">{t("page.loading")}</p>}
        {state && "ok" in state && <p>{t("grp.deleteBody")}</p>}
        {state && "refs" in state && (
          <>
            <p>{state.refs.length ? t("grp.inUseBody") : state.text}</p>
            {state.refs.length > 0 && (
              <ul className="mt-2 max-h-64 list-disc space-y-0.5 overflow-y-auto ps-5 text-[12px]">
                {state.refs.map((r) => (
                  <li key={r} className="break-words font-mono">
                    {r}
                  </li>
                ))}
              </ul>
            )}
          </>
        )}
      </div>
    </Modal>
  );
}
