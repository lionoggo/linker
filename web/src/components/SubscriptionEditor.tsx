import { changeText } from "../errors";
import { useEffect, useState } from "react";
import { ArrowRight, Plus, X } from "lucide-react";
import { api, type RenameRule, type Subscription, type SubscriptionPreview, type SubscriptionSet, type ChangeItem } from "../api";
import { useT } from "../i18n";
import { Modal, Switch, useToast } from "./ui";

// Ready-made renames for the commonest clutter in provider names.
const presets: { key: "prefix" | "rate"; rule: RenameRule }[] = [
  { key: "prefix", rule: { pattern: "^\\s*[【\\[][^】\\]]*[】\\]]\\s*", replace: "" } },
  { key: "rate", rule: { pattern: "\\s*[|｜-]?\\s*(倍率|[xX×])\\s*[:：]?\\s*[\\d.]+\\s*[xX×]?\\s*$", replace: "" } },
];

const intervals = ["", "6h0m0s", "12h0m0s", "24h0m0s", "48h0m0s"];

const kindName: Record<string, "subEdit.kind.group" | "subEdit.kind.override" | "subEdit.kind.setting" | "subEdit.kind.rule"> = {
  group: "subEdit.kind.group",
  override: "subEdit.kind.override",
  setting: "subEdit.kind.setting",
  rule: "subEdit.kind.rule",
};

// SubscriptionEditor edits one subscription: update interval, which nodes
// to keep, renames and flags, with a live preview of the result.
// onDone gets the subscription's name when its User-Agent changed, so the
// caller downloads it again with the new one.
// Why the last update went automatically, by update_via_note.
const viaFell: Record<string, "subEdit.viaFell.linker" | "subEdit.viaFell.none" | "subEdit.viaFell.pac" | "subEdit.viaFell.unreadable"> = {
  linker: "subEdit.viaFell.linker",
  none: "subEdit.viaFell.none",
  pac: "subEdit.viaFell.pac",
  unreadable: "subEdit.viaFell.unreadable",
};

export function SubscriptionEditor({ sub, onClose, onDone }: { sub: Subscription; onClose: () => void; onDone: (refetch?: string) => void }) {
  const { t } = useT();
  const toast = useToast();
  const [name, setName] = useState(sub.name);
  const [follows, setFollows] = useState<ChangeItem[]>([]);
  const [nameProblem, setNameProblem] = useState("");
  const [interval, setInterval] = useState(sub.interval ?? "");
  const [filter, setFilter] = useState(sub.filter ?? "");
  const [exclude, setExclude] = useState(sub.exclude ?? "");
  const [rename, setRename] = useState<RenameRule[]>(sub.rename ?? []);
  const [flag, setFlag] = useState(!!sub.flag);
  const [ua, setUA] = useState(sub.user_agent ?? "");
  const [via, setVia] = useState(sub.update_via ?? "");
  const [preview, setPreview] = useState<SubscriptionPreview>();
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);

  const newName = name.trim() !== sub.name ? name.trim() : undefined;
  const req = (): SubscriptionSet => ({ name: sub.name, interval: interval || "0", filter, exclude, rename: rename.filter((r) => r.pattern), flag, user_agent: ua.trim(), update_via: via, new_name: newName });

  // A new name: ask the daemon (dry run) what follows it, before saving.
  useEffect(() => {
    if (newName === undefined) {
      setFollows([]);
      setNameProblem("");
      return;
    }
    const id = setTimeout(() => {
      api.setSubscription({ name: sub.name, new_name: newName, dry_run: true }).then(
        (ch) => (setFollows((ch.changes ?? []).filter((c) => c.kind !== "subscription")), setNameProblem("")),
        (e) => (setFollows([]), setNameProblem(e instanceof Error ? e.message : String(e))),
      );
    }, 300);
    return () => clearTimeout(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [newName]);

  // Preview as the person types (debounced).
  useEffect(() => {
    const id = setTimeout(() => {
      api.previewSubscription(req()).then(
        (p) => (setPreview(p), setProblem("")),
        (e) => setProblem(e instanceof Error ? e.message : String(e)),
      );
    }, 300);
    return () => clearTimeout(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [filter, exclude, rename, flag]);

  const save = async () => {
    setBusy(true);
    try {
      const ch = await api.setSubscription(req());
      toast.ok(changeText(ch, t));
      toast.warn(ch.warnings);
      // A new User-Agent or way to update: download it again that way.
      onDone(!ch.dry_run && (ua.trim() !== (sub.user_agent ?? "") || via !== (sub.update_via ?? "")) ? (newName ?? sub.name) : undefined);
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };

  const setRule = (i: number, r: Partial<RenameRule>) => setRename((rs) => rs.map((x, j) => (j === i ? { ...x, ...r } : x)));
  const every = (iv: string) => (iv ? t("sub.every", { interval: iv.replace(/0m0s$/, "").replace(/0s$/, "") }) : t("subEdit.manual"));
  const options = intervals.includes(interval) ? intervals : [...intervals, interval];

  return (
    <Modal
      title={t("subEdit.title", { name: sub.name })}
      onClose={onClose}
      footer={
        <>
          <button className="btn-ghost" onClick={onClose}>
            {t("route.cancel")}
          </button>
          <button className="btn-primary" disabled={busy || !!problem || !!nameProblem || !name.trim()} onClick={save}>
            {t("subEdit.save")}
          </button>
        </>
      }
    >
      <div className="space-y-4 text-[13px]">
        <div>
          <label className="flex items-center gap-3">
            <span className="w-24 shrink-0">{t("subEdit.name")}</span>
            <input className="field flex-1" data-sub-name value={name} maxLength={64} onChange={(e) => setName(e.target.value)} />
          </label>
          {nameProblem && <div className="ms-[108px] mt-1 text-[12px] text-bad">{nameProblem}</div>}
          {newName && !nameProblem && follows.length > 0 && (
            <div className="ms-[108px] mt-1.5 text-[12px] text-muted" data-sub-follows>
              {t("subEdit.nameFollows")}
              <ul className="mt-1 space-y-0.5">
                {follows.map((c, i) => (
                  <li key={i} className="flex gap-2">
                    <span className="w-20 shrink-0">{kindName[c.kind] ? t(kindName[c.kind]) : c.kind}</span>
                    <span className="selectable min-w-0 truncate font-mono text-[11.5px] text-fg">{c.name}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
        <label className="flex items-center gap-3">
          <span className="w-24 shrink-0">{t("subEdit.interval")}</span>
          <select className="field w-56" value={interval} onChange={(e) => setInterval(e.target.value)}>
            {options.map((iv) => (
              <option key={iv} value={iv}>
                {every(iv)}
              </option>
            ))}
          </select>
          {sub.suggested_interval && <span className="text-[12px] text-muted">{t("subEdit.suggested", { interval: every(sub.suggested_interval) })}</span>}
        </label>
        <div>
          <label className="flex items-center gap-3">
            <span className="w-24 shrink-0">{t("subEdit.ua")}</span>
            <input className="field min-w-0 flex-1 font-mono" data-sub-ua placeholder={t("subEdit.uaHint")} value={ua} maxLength={256} spellCheck={false} onChange={(e) => setUA(e.target.value)} />
          </label>
          <div className="ms-[108px] mt-1 text-[12px] text-muted">{t("subEdit.uaNote")}</div>
        </div>
        <div>
          <label className="flex items-center gap-3">
            <span className="w-24 shrink-0">{t("subEdit.via")}</span>
            <select className="field w-56" data-sub-via value={via} onChange={(e) => setVia(e.target.value)}>
              <option value="">{t("subEdit.viaAuto")}</option>
              <option value="system_proxy">{t("subEdit.viaSystem")}</option>
            </select>
          </label>
          <div className="ms-[108px] mt-1 text-[12px] text-muted">{t("subEdit.viaNote")}</div>
          {via === "system_proxy" && sub.update_via === "system_proxy" && viaFell[sub.update_via_note ?? ""] && (
            <div className="ms-[108px] mt-1 text-[12px] text-warn" role="status" data-sub-via-note>
              {t(viaFell[sub.update_via_note ?? ""])}
            </div>
          )}
        </div>
        <label className="flex items-center gap-3">
          <span className="w-24 shrink-0">{t("subEdit.filter")}</span>
          <input className="field flex-1 font-mono" placeholder={t("subEdit.filterHint")} value={filter} onChange={(e) => setFilter(e.target.value)} />
        </label>
        <label className="flex items-center gap-3">
          <span className="w-24 shrink-0">{t("subEdit.exclude")}</span>
          <input className="field flex-1 font-mono" placeholder={t("subEdit.excludeHint")} value={exclude} onChange={(e) => setExclude(e.target.value)} />
        </label>
        <div className="flex items-start gap-3">
          <span className="mt-1.5 w-24 shrink-0">{t("subEdit.rename")}</span>
          <div className="min-w-0 flex-1 space-y-2">
            {rename.map((r, i) => (
              <div key={i} className="flex items-center gap-2">
                <input className="field min-w-0 flex-1 font-mono" aria-label={t("subEdit.pattern")} placeholder={t("subEdit.pattern")} value={r.pattern} onChange={(e) => setRule(i, { pattern: e.target.value })} />
                <ArrowRight size={12} className="shrink-0 text-muted" />
                <input className="field w-28 font-mono" aria-label={t("subEdit.replace")} placeholder={t("subEdit.replace")} value={r.replace} onChange={(e) => setRule(i, { replace: e.target.value })} />
                <button className="btn-icon shrink-0" aria-label={t("subEdit.removeRule")} onClick={() => setRename((rs) => rs.filter((_, j) => j !== i))}>
                  <X size={13} />
                </button>
              </div>
            ))}
            <div className="flex flex-wrap gap-2">
              <button className="btn-ghost" onClick={() => setRename((rs) => [...rs, { pattern: "", replace: "" }])}>
                <Plus size={13} /> {t("subEdit.addRule")}
              </button>
              {presets
                .filter((p) => !rename.some((r) => r.pattern === p.rule.pattern))
                .map((p) => (
                  <button key={p.key} className="btn-ghost" onClick={() => setRename((rs) => [...rs, p.rule])}>
                    {t(`subEdit.preset.${p.key}`)}
                  </button>
                ))}
            </div>
          </div>
        </div>
        <div className="flex items-center gap-3">
          <span className="w-24 shrink-0">{t("subEdit.flag")}</span>
          <Switch label={t("subEdit.flag")} on={flag} onChange={setFlag} />
          <span className="text-[12px] text-muted">{t("subEdit.flagHint")}</span>
        </div>

        <div className="rounded-lg border border-line">
          <div className="flex items-center justify-between border-b border-line px-3 py-2 text-[12px]">
            <span className="font-medium">{t("subEdit.preview")}</span>
            {preview && !problem && <span className="text-muted">{t("subEdit.counts", { kept: preview.kept, total: preview.total, renamed: preview.renamed })}</span>}
          </div>
          {problem ? (
            <div className="px-3 py-3 text-[12px] text-bad">{problem}</div>
          ) : preview && preview.total === 0 ? (
            <div className="px-3 py-3 text-[12px] text-muted">{t("subEdit.noCache")}</div>
          ) : (
            <ul className="max-h-56 overflow-y-auto py-1 text-[12px]">
              {preview?.nodes.map((n, i) => (
                <li key={i} className={`flex items-center gap-2 px-3 py-1 ${n.kept ? "" : "text-muted line-through decoration-muted/60"}`}>
                  <span dir="auto" className="truncate">{n.name}</span>
                  {n.name !== n.original && <span className="truncate text-muted no-underline">← {n.original}</span>}
                </li>
              ))}
            </ul>
          )}
          {(preview?.follow?.length ?? 0) > 0 && !problem && (
            <div className="border-t border-line px-3 py-2 text-[12px] text-muted">
              {t("subEdit.follow")}
              {preview!.follow!.map((f) => (
                <div key={f.name} className="truncate">
                  {f.name} → {f.new_name} — {f.where.join(", ")}
                </div>
              ))}
            </div>
          )}
          {(preview?.lost?.length ?? 0) > 0 && !problem && (
            <div className="border-t border-line px-3 py-2 text-[12px] text-bad">
              {t("subEdit.lost")}
              {preview!.lost!.map((l) => (
                <div key={l.name} className="truncate">
                  {l.name} — {l.where.join(", ")}
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </Modal>
  );
}
