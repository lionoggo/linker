import { useEffect, useMemo, useState } from "react";
import { api, LinkerError, type ChangeItem, type GroupConfigList, type ProfileGroup } from "../api";
import { changeText, errorText } from "../errors";
import { useT, type Key } from "../i18n";
import { mainGroup } from "../simple";
import { useApp } from "../state";
import { Checkbox, errorMessage, Modal, useToast } from "./ui";

// Policy groups are edited one at a time (#295): the form sends the
// whole group (POST /v1/groups/set); settings it has no field for
// (include_all, country, pick, tolerance, timeout) are kept as they were.

const types = ["select", "url-test", "fallback", "load-balance", "smart"] as const;
const typeLabel: Record<(typeof types)[number], Key> = {
  select: "group.select",
  "url-test": "group.url-test",
  fallback: "group.fallback",
  "load-balance": "group.load-balance",
  smart: "group.smart",
};
const tested = new Set(["url-test", "fallback", "load-balance", "smart"]);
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
  lines,
  groups,
  onClose,
  onDone,
}: {
  group?: ProfileGroup;
  config: GroupConfigList;
  lines: string[];
  groups: string[];
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useT();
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
  const [checked, setChecked] = useState(false);
  const [busy, setBusy] = useState(false);

  const trimmed = name.trim();
  const oldName = group && trimmed !== group.name ? group.name : undefined;
  const auto = tested.has(type);
  // The main group stays one to choose a line in; the daemon puts the
  // automatic group inside it (autoInMain).
  const { status } = useApp();
  const mainAuto = auto && !!group && group.type === "select" && mainGroup(status)?.name === group.name;
  const req = (): ProfileGroup => ({
    // Fields the form does not show stay as they were.
    ...(group ?? {}),
    name: trimmed,
    type,
    proxies: members.length ? members : undefined,
    use: use.length ? use : undefined,
    filter: use.length && filter.trim() ? filter.trim() : undefined,
    url: auto && url.trim() ? url.trim() : undefined,
    interval: auto && interval ? interval : undefined,
    strategy: type === "load-balance" && strategy ? strategy : undefined,
  });
  // A new group's name must not be taken; an edited one keeps its own.
  const taken = !!trimmed && trimmed !== group?.name && (config.groups.some((g) => g.name === trimmed) || groups.includes(trimmed) || lines.includes(trimmed));
  const empty = !members.length && !use.length && !group?.include_all && !group?.country;

  // Check the group as it would be saved (dry run), debounced.
  const key = JSON.stringify([req(), oldName]);
  useEffect(() => {
    setChecked(false);
    if (!trimmed || taken || empty) {
      setProblem("");
      setFollows([]);
      return;
    }
    const id = setTimeout(() => {
      api.setGroup(req(), { old_name: oldName, dry_run: true }).then(
        (ch) => {
          setProblem("");
          setChecked(true);
          const self = new Set([trimmed, oldName]);
          setFollows(oldName ? (ch.changes ?? []).filter((c) => !(c.kind === "group" && self.has(c.name)) && c.action !== "remove") : []);
        },
        (e) => {
          setFollows([]);
          setProblem(e instanceof LinkerError ? errorText(e.body, t).text : errorMessage(e, t));
        },
      );
    }, 300);
    return () => clearTimeout(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);

  const save = async () => {
    setBusy(true);
    try {
      const ch = await api.setGroup(req(), { old_name: oldName });
      toast.ok(changeText(ch, t));
      toast.warn(ch.warnings);
      onDone();
    } catch (e) {
      setProblem(e instanceof LinkerError ? errorText(e.body, t).text : errorMessage(e, t));
    } finally {
      setBusy(false);
    }
  };

  // Members to pick from: the group's own first (in its order, even ones
  // that are gone), then DIRECT, REJECT, other groups and lines.
  const choices = useMemo(() => {
    const self = group?.name;
    const all = [...members, "DIRECT", "REJECT", ...groups.filter((g) => g !== self && g !== trimmed), ...lines];
    return [...new Set(all)];
  }, [members, groups, lines, group?.name, trimmed]);
  const needle = q.trim().toLowerCase();
  const shown = needle ? choices.filter((m) => m.toLowerCase().includes(needle)) : choices;
  const toggle = (m: string) => setMembers((ms) => (ms.includes(m) ? ms.filter((x) => x !== m) : [...ms, m]));
  const toggleUse = (s: string) => setUse((us) => (us.includes(s) ? us.filter((x) => x !== s) : [...us, s]));

  const nameProblem = !trimmed ? "" : taken ? t("grp.taken", { name: trimmed }) : "";
  const canSave = !!trimmed && !taken && !empty && checked && !problem && !busy;

  return (
    <Modal
      title={group ? t("grp.editTitle", { name: group.name }) : t("grp.newTitle")}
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
            <input className="field flex-1" data-group-name value={name} maxLength={64} autoFocus onChange={(e) => setName(e.target.value)} />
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
              </ul>
            </div>
          )}
        </div>
        <label className="flex items-center gap-3">
          <span className="w-24 shrink-0">{t("grp.type")}</span>
          <select className="field w-56" aria-label={t("grp.type")} value={type} onChange={(e) => setType(e.target.value)}>
            {types.map((ty) => (
              <option key={ty} value={ty}>
                {t(typeLabel[ty])}
              </option>
            ))}
          </select>
        </label>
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
              <span className="shrink-0 text-[12px] text-muted">{t("grp.chosen", { n: members.length })}</span>
            </div>
            <ul className="max-h-56 overflow-y-auto py-1 text-[12px]" aria-label={t("grp.members")}>
              {shown.map((m) => (
                <li key={m}>
                  <label className="flex cursor-pointer items-center gap-2 px-3 py-1 hover:bg-fg/5">
                    <Checkbox checked={members.includes(m)} onChange={() => toggle(m)} />
                    <span className="min-w-0 truncate">{m}</span>
                    {groups.includes(m) && <span className="shrink-0 rounded bg-fg/5 px-1.5 py-px text-[10px] text-muted">{t("grp.isGroup")}</span>}
                    {!["DIRECT", "REJECT"].includes(m) && !groups.includes(m) && !lines.includes(m) && <span className="shrink-0 text-[10px] text-bad">{t("grp.gone")}</span>}
                  </label>
                </li>
              ))}
            </ul>
          </div>
        </div>
        {config.subscriptions.length > 0 && (
          <div className="flex items-start gap-3">
            <span className="mt-0.5 w-24 shrink-0">{t("grp.subs")}</span>
            <div className="min-w-0 flex-1 space-y-1.5">
              <div className="flex flex-wrap gap-x-4 gap-y-1">
                {config.subscriptions.map((s) => (
                  <label key={s} className="flex cursor-pointer items-center gap-1.5">
                    <Checkbox checked={use.includes(s)} onChange={() => toggleUse(s)} />
                    {s}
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
