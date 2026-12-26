import { changeText } from "../errors";
import { useEffect, useState } from "react";
import { Info, Plus, Trash2 } from "lucide-react";
import { api, type Change, type SubRuleTable } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { errorMessage, usePoll, useToast } from "./ui";

const lines = (text: string) =>
  text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

// endsWithMatch: the table decides everything; without it, what it does not
// match falls back to the main rules.
const endsWithMatch = (rules: string[]) => /^(MATCH|FINAL),/i.test(rules[rules.length - 1] ?? "");

// SubRules edits the sub-rule tables listeners and SUB-RULE rules use: one
// table at a time, one rule per line, checked before it is saved.
export function SubRules({ onChanged }: { onChanged?: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const { refresh } = useApp();
  const { data, reload } = usePoll(api.subRules, 15000);
  const tables = data ?? [];
  const [sel, setSel] = useState<string>(); // a table name, or "" for a new one
  const [name, setName] = useState("");
  const [text, setText] = useState("");
  const [dirty, setDirty] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<string>();

  const current = tables.find((x) => x.name === sel);
  // Follow the list until something is typed.
  useEffect(() => {
    if (dirty) return;
    if (sel === undefined && tables.length) setSel(tables[0].name);
    if (current) setText(current.rules.join("\n"));
  }, [data, sel]); // eslint-disable-line react-hooks/exhaustive-deps

  const pick = (x?: SubRuleTable) => {
    setSel(x ? x.name : "");
    setName("");
    setText(x ? x.rules.join("\n") : "");
    setDirty(false);
    setProblem(undefined);
  };

  const run = async (f: () => Promise<Change>, after?: () => void) => {
    setBusy(true);
    try {
      toast.ok(changeText(await f(), t));
      setDirty(false);
      setProblem(undefined);
      after?.();
      reload();
      refresh();
      onChanged?.();
    } catch (e) {
      setProblem(errorMessage(e, t));
    } finally {
      setBusy(false);
    }
  };

  const target = sel === "" ? name.trim() : sel ?? "";
  const rules = lines(text);
  const save = async () => {
    // Check first: the daemon says which line is wrong before anything is saved.
    setBusy(true);
    try {
      await api.setSubRules(target, rules, true);
    } catch (e) {
      setProblem(errorMessage(e, t));
      setBusy(false);
      return;
    }
    setBusy(false);
    await run(() => api.setSubRules(target, rules), () => setSel(target));
  };

  const used = current ? [...(current.listeners ?? []).map((l) => t("sub2.usedListener", { name: l })), ...(current.sub_rules ? [t("sub2.usedSubRule", { n: current.sub_rules })] : [])] : [];
  return (
    <section className="card overflow-hidden" data-sub-rules>
      <div className="label flex items-center gap-2 border-b border-line px-5 py-2.5">
        <span className="flex-1">{t("sub2.title")}</span>
      </div>
      <p className="border-b border-line/60 px-5 py-2.5 text-[12px] text-muted">{t("sub2.hint")}</p>
      <div className="flex flex-wrap items-center gap-1.5 border-b border-line/60 px-5 py-2.5" role="tablist" aria-label={t("sub2.title")}>
        {tables.map((x) => (
          <button
            key={x.name}
            role="tab"
            aria-selected={sel === x.name}
            className={`rounded-md px-2.5 py-1 text-[12px] ${sel === x.name ? "bg-accent/15 font-medium text-accent-ink" : "text-muted hover:bg-fg/5"}`}
            onClick={() => pick(x)}
            data-sub-rules-tab={x.name}
          >
            {x.name}
          </button>
        ))}
        <button role="tab" aria-selected={sel === ""} className={`inline-flex items-center gap-1 rounded-md px-2.5 py-1 text-[12px] ${sel === "" ? "bg-accent/15 font-medium text-accent-ink" : "text-muted hover:bg-fg/5"}`} onClick={() => pick()} data-sub-rules-new>
          <Plus size={12} />
          {t("sub2.new")}
        </button>
      </div>
      {sel === undefined ? (
        <div className="px-5 py-3 text-[12px] text-muted">{t("sub2.none")}</div>
      ) : (
        <div className="space-y-2.5 px-5 py-3.5">
          {sel === "" ? (
            <div className="flex flex-wrap items-center gap-3">
              <label className="text-[13px]" htmlFor="sub2-name">
                {t("sub2.name")}
              </label>
              <input id="sub2-name" className="field w-48" value={name} placeholder="work" onChange={(e) => setName(e.target.value)} autoFocus />
            </div>
          ) : (
            <div className="text-[12px] text-muted">{used.length ? t("sub2.used", { what: used.join(t("np.and")) }) : t("sub2.unused")}</div>
          )}
          <textarea
            className="field block h-40 w-full resize-y py-2 font-mono text-[12px] leading-5"
            spellCheck={false}
            aria-label={t("sub2.rules", { name: target || t("sub2.new") })}
            placeholder={"DOMAIN-SUFFIX,corp.example.com,DIRECT\nGEOIP,cn,DIRECT\nMATCH,Proxy"}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setDirty(true);
              setProblem(undefined);
            }}
            data-sub-rules-text
          />
          {!endsWithMatch(rules) && (
            <div className="flex items-start gap-1.5 text-[12px] text-muted" data-sub-rules-fallback>
              <Info size={13} className="mt-px shrink-0" />
              {t("sub2.fallsBack")}
            </div>
          )}
          {problem && (
            <div className="text-[12px] text-bad" role="alert" data-sub-rules-problem>
              {problem}
            </div>
          )}
          <div className="flex items-center justify-end gap-2">
            {current && (
              <button className="btn-ghost me-auto text-bad" disabled={busy} onClick={() => run(() => api.removeSubRules(current.name), () => pick(tables.find((x) => x.name !== current.name)))}>
                <Trash2 size={13} />
                {t("sub2.remove")}
              </button>
            )}
            {dirty && current && (
              <button className="btn-ghost" disabled={busy} onClick={() => pick(current)}>
                {t("route.cancel")}
              </button>
            )}
            <button className="btn-primary" disabled={busy || target === "" || (!dirty && sel !== "")} onClick={save} data-sub-rules-save>
              {t("sub2.save")}
            </button>
          </div>
        </div>
      )}
    </section>
  );
}
