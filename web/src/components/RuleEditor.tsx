import { useEffect, useMemo, useState } from "react";
import { AlertCircle, CheckCircle2, Loader2, Plus, X } from "lucide-react";
import { api, LinkerError, type Rule, type RuleCheckResult, type RuleEditPreview, type RuleSample, type RuleTypeInfo, type RuleTypes } from "../api";
import { useT, type Key } from "../i18n";
import { processRuleName } from "../format";
import { RulePreview } from "./RulePreview";
import { useRuleFeedback } from "./RuleFeedback";
import { Modal, Segmented, useToast } from "./ui";

// A condition of the editor: a plain rule part (TYPE,VALUE) or an AND, OR
// or NOT holding more conditions.
export interface Cond {
  type: string;
  value: string;
  children: Cond[];
}

export interface Draft extends Cond {
  policy: string;
  noResolve: boolean;
}

function condOf(r: Rule): Cond {
  return { type: r.type, value: r.conditions ? "" : (r.value ?? ""), children: (r.conditions ?? []).map(condOf) };
}

export function draftOf(r: Rule): Draft {
  return { ...condOf(r), policy: r.policy, noResolve: !!r.no_resolve };
}

const isLogical = (t: string) => t === "AND" || t === "OR" || t === "NOT";

function condText(c: Cond): string {
  if (isLogical(c.type)) return `${c.type},(${c.children.map((x) => `(${condText(x)})`).join(",")})`;
  return `${c.type},${c.value.trim()}`;
}

// lineOf writes a draft as a rule line, as the profile stores it.
export function lineOf(d: Draft, info?: RuleTypeInfo): string {
  if (d.type === "MATCH") return `MATCH,${d.policy}`;
  const nr = d.noResolve && info?.no_resolve ? ",no-resolve" : "";
  return `${condText(d)},${d.policy}${nr}`;
}

const blank = (type: string): Cond => ({ type, value: "", children: isLogical(type) ? [{ type: "DOMAIN-SUFFIX", value: "", children: [] }] : [] });

function ValueInput({ cond, info, types, onChange, label }: { cond: Cond; info?: RuleTypeInfo; types: RuleTypes; onChange: (v: string) => void; label?: string }) {
  const { t } = useT();
  if (info?.kind === "network") {
    return (
      <select className="field min-w-0 flex-1" value={cond.value} onChange={(e) => onChange(e.target.value)} aria-label={t("rules.value")}>
        <option value="">—</option>
        <option value="tcp">tcp</option>
        <option value="udp">udp</option>
      </select>
    );
  }
  if (info?.kind === "protocol") {
    return (
      <select className="field min-w-0 flex-1" value={cond.value.toUpperCase()} onChange={(e) => onChange(e.target.value)} aria-label={t("rules.value")}>
        <option value="">—</option>
        {["HTTP", "HTTPS", "TCP", "UDP", "QUIC"].map((p) => (
          <option key={p}>{p}</option>
        ))}
      </select>
    );
  }
  if (info?.kind === "ruleset") {
    return (
      <select className="field min-w-0 flex-1" value={cond.value} onChange={(e) => onChange(e.target.value)} aria-label={t("rules.value")}>
        <option value="">{types.rule_sets.length ? "—" : t("rules.noRuleSets")}</option>
        {types.rule_sets.map((n) => (
          <option key={n}>{n}</option>
        ))}
      </select>
    );
  }
  return (
    <input
      className="field min-w-0 flex-1 font-mono text-[12px]"
      value={cond.value}
      placeholder={info?.example ?? ""}
      onChange={(e) => onChange(e.target.value)}
      aria-label={label ?? t("rules.value")}
      spellCheck={false}
      autoCapitalize="off"
    />
  );
}

// CondEditor edits one condition; AND, OR and NOT nest more of them.
function CondEditor({
  cond,
  types,
  depth,
  onChange,
  onRemove,
  label,
}: {
  cond: Cond;
  types: RuleTypes;
  depth: number;
  onChange: (c: Cond) => void;
  onRemove?: () => void;
  label?: string;
}) {
  const { t } = useT();
  const info = types.types.find((x) => x.type === cond.type);
  const choices = types.types.filter((x) => x.type !== "MATCH");
  const setType = (type: string) => {
    if (isLogical(type) === isLogical(cond.type)) {
      const keep = type === "NOT" ? cond.children.slice(0, 1) : cond.children;
      onChange({ ...cond, type, children: isLogical(type) ? keep : [] });
    } else onChange({ ...blank(type), value: isLogical(type) ? "" : cond.value });
  };
  const max = info?.max_conditions ?? 0;
  return (
    <div className={depth > 0 ? "rounded-lg border border-line/80 bg-fg/[0.015] p-2" : ""}>
      <div className="flex items-center gap-2">
        <select className="field w-[150px] shrink-0 font-mono text-[12px]" value={cond.type} onChange={(e) => setType(e.target.value)} aria-label={t("rules.type")}>
          {choices.map((x) => (
            <option key={x.type}>{x.type}</option>
          ))}
        </select>
        {isLogical(cond.type) ? (
          <span className="flex-1 text-[12px] text-muted">{t(`rules.logic.${cond.type}` as "rules.logic.AND")}</span>
        ) : (
          <ValueInput cond={cond} info={info} types={types} label={label} onChange={(value) => onChange({ ...cond, value })} />
        )}
        {onRemove && (
          <button type="button" className="btn-icon shrink-0" onClick={onRemove} aria-label={t("rules.removeCond")} title={t("rules.removeCond")}>
            <X size={13} />
          </button>
        )}
      </div>
      {isLogical(cond.type) && (
        <div className="ml-3 mt-2 space-y-2 border-l-2 border-accent/30 pl-3">
          {cond.children.map((c, i) => (
            <CondEditor
              key={i}
              cond={c}
              types={types}
              depth={depth + 1}
              onChange={(n) => onChange({ ...cond, children: cond.children.map((x, j) => (j === i ? n : x)) })}
              onRemove={cond.children.length > 1 ? () => onChange({ ...cond, children: cond.children.filter((_, j) => j !== i) }) : undefined}
            />
          ))}
          {(max === 0 || cond.children.length < max) && (
            <button
              type="button"
              className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[12px] text-accent2 hover:bg-fg/5"
              onClick={() => onChange({ ...cond, children: [...cond.children, blank("DOMAIN-SUFFIX")] })}
            >
              <Plus size={12} /> {t("rules.addCond")}
            </button>
          )}
        </div>
      )}
    </div>
  );
}

function PolicySelect({ value, types, onChange }: { value: string; types: RuleTypes; onChange: (v: string) => void }) {
  const { t } = useT();
  const nodes = types.policies.filter((p) => p !== "DIRECT" && p !== "REJECT" && !types.groups.includes(p));
  const known = types.policies.includes(value);
  return (
    <select className="field w-full" value={value} onChange={(e) => onChange(e.target.value)} aria-label={t("rules.policy")}>
      {!known && <option value={value}>{value}</option>}
      <optgroup label={t("rules.pol.builtin")}>
        <option value="DIRECT">DIRECT</option>
        <option value="REJECT">REJECT</option>
      </optgroup>
      {types.groups.length > 0 && (
        <optgroup label={t("rules.pol.groups")}>
          {types.groups.map((g) => (
            <option key={g}>{g}</option>
          ))}
        </optgroup>
      )}
      {nodes.length > 0 && (
        <optgroup label={t("rules.pol.nodes")}>
          {nodes.map((n) => (
            <option key={n}>{n}</option>
          ))}
        </optgroup>
      )}
    </select>
  );
}

type Mode = "form" | "text";

// RuleCheck is the line a RuleForm holds and whether the daemon has found
// it valid (undefined while it checks).
export interface RuleCheck {
  line: string;
  ok?: boolean;
  category?: string;
  policy?: string;
}

// RuleForm is the rule input of the Rules page: a form (conditions and
// where traffic goes) or the line as text, checked by the daemon as it is
// typed. onCheck hears the line and the verdict; onSubmit is Enter.
// adding: a new rule (shows hints for new rules).
export function RuleForm({ rule, index, types, adding, onCheck, onSubmit, simple = false, sample }: {
  rule?: Rule; index?: number; types: RuleTypes; adding?: boolean;
  onCheck: (c: RuleCheck) => void; onSubmit: () => void; simple?: boolean; sample?: RuleSample;
}) {
  const { t } = useT();
  const toast = useToast();
  const isFinal = rule?.type === "MATCH";
  const [mode, setMode] = useState<Mode>(rule?.error ? "text" : "form");
  const [draft, setDraft] = useState<Draft>(() => rule && !rule.error ? draftOf(rule) : { ...blank("DOMAIN-SUFFIX"), policy: types.groups.find((g) => !g.startsWith("App: ")) ?? "DIRECT", noResolve: false });
  const [category, setCategory] = useState("");
  const info = types.types.find((x) => x.type === draft.type);
  const website = !category && ["DOMAIN", "DOMAIN-SUFFIX"].includes(draft.type);
  const formLine = useMemo(() => {
    if (category) {
      const spec = types.categories?.find((c) => c.id === category)?.matches[0];
      if (!spec) return "";
      const body = spec.replace(/,no-resolve$/, "");
      return `${body},${draft.policy}${spec.endsWith(",no-resolve") ? ",no-resolve" : ""}`;
    }
    const value = { ...draft };
    if (simple && website) {
      const raw = value.value.trim();
      try { value.value = new URL(raw.includes("://") ? raw : `https://${raw}`).hostname; }
      catch { value.value = raw.replace(/^\*\./, ""); }
    }
    return lineOf(value, info);
  }, [draft, info, category, types.categories, simple, website]);
  const [text, setText] = useState(rule?.line ?? formLine);
  const complete = mode === "text" ? !!text.trim() : !!category || isFinal || !!draft.value.trim() || isLogical(draft.type);
  const line = complete ? (mode === "text" ? text.trim() : formLine) : "";
  const [check, setCheck] = useState<{ line: string; res: RuleCheckResult }>();
  useEffect(() => {
    if (!line) return;
    let canceled = false;
    const timer = setTimeout(() => api.checkRule(line, index).then(
      (res) => !canceled && setCheck({ line, res }),
      (e) => !canceled && setCheck({ line, res: { ok: false, error: e instanceof Error ? e.message : String(e) } }),
    ), 250);
    return () => { canceled = true; clearTimeout(timer); };
  }, [line, index]);
  const current = check?.line === line ? check.res : undefined;
  useEffect(() => onCheck({ line, ok: current?.ok, category: category || undefined, policy: draft.policy }), [line, current?.ok, category, draft.policy]); // eslint-disable-line react-hooks/exhaustive-deps
  const switchMode = (next: Mode) => {
    if (next === mode) return;
    if (next === "text") { setText(formLine); setCategory(""); }
    else if (current?.ok && current.rule) setDraft(draftOf(current.rule));
    else { toast.fail(new Error(t("rules.fixFirst"))); return; }
    setMode(next);
  };
  const condition = (c: Cond) => {
    if (c.type !== draft.type && !c.value) {
      if (c.type === "PROCESS-NAME" && sample?.process) c.value = processRuleName(sample.process);
      if (c.type === "PROCESS-PATH" && sample?.process) c.value = sample.process;
      if (c.type === "DST-PORT" && sample?.port) c.value = String(sample.port);
    }
    setCategory(""); setDraft({ ...draft, ...c });
  };
  return <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); onSubmit(); }}>
    {!isFinal && <Segmented value={mode} onChange={switchMode} options={[{ value: "form", label: t("rules.modeForm") }, { value: "text", label: t("rules.modeText") }]} />}
    {mode === "text" ? <label className="block"><span className="label">{t("rules.line")}</span><textarea className="field mt-1.5 h-28 w-full resize-y py-2 font-mono text-[12px]" value={text} onChange={(e) => setText(e.target.value)} spellCheck={false} autoCapitalize="off" aria-label={t("rules.line")} autoFocus /></label> : <>
      {simple && adding && !!types.categories?.length && <details className="text-[12px] text-muted"><summary className="cursor-pointer">{t("ruleedit.category")}</summary><select className="field mt-2 w-full" value={category} onChange={(e) => setCategory(e.target.value)} aria-label={t("ruleedit.category")}><option value="">{t("ruleedit.noPreset")}</option>{types.categories.map((c) => <option key={c.id} value={c.id}>{t(`sites.cat.${c.id}` as Key)}</option>)}</select></details>}
      {!category && !isFinal && <div><span className="label">{t("rules.when")}</span><div className="mt-1.5"><CondEditor cond={draft} types={types} depth={0} label={simple && website ? t("ruleedit.website") : undefined} onChange={condition} /></div>{info?.no_resolve && <label className="mt-2 flex items-center gap-2 text-[12px]"><input type="checkbox" checked={draft.noResolve} onChange={(e) => setDraft({ ...draft, noResolve: e.target.checked })} /><span>no-resolve</span><span className="text-muted">{t("rules.noResolveHint")}</span></label>}</div>}
      <label className="block"><span className="label">{isFinal ? t("rules.finalGoes") : t("ruleedit.outbound")}</span><div className="mt-1.5"><PolicySelect value={draft.policy} types={types} onChange={(policy) => setDraft({ ...draft, policy })} /></div></label>
    </>}
    <div className="rounded-lg bg-fg/[0.03] p-3">
      {mode === "form" && <div className="selectable break-all font-mono text-[11.5px]">{line || "—"}</div>}
      <div className="mt-1.5 min-h-[18px] text-[12px]" aria-live="polite">
        {!line ? <span className="text-muted">{t("ruleedit.checkingSyntax")}</span> : !current ? <span className="inline-flex items-center gap-1 text-muted"><Loader2 size={12} className="animate-spin" />{t("rules.checking")}</span> : !current.ok ? <div className="text-bad"><span className="inline-flex items-center gap-1"><AlertCircle size={12} />{current.error}</span>{current.suggestion && <div className="mt-1 text-[11px] text-muted">{current.suggestion}</div>}</div> : <span className="inline-flex items-center gap-1 text-good"><CheckCircle2 size={12} />{t("rules.valid")}</span>}
      </div>
    </div>
    {adding && draft.type === "SRC-IP-CIDR" && mode === "form" && <div className="text-[12px] text-muted">{t("rules.deviceHint")}</div>}
  </form>;
}

// The preview and apply share one draft operation and a server-side revision
// token. Editing fields invalidates the old token before another save.
export function RuleEditor({ rule, index, ordinal, inactive, types, sample, rules = [], ruleNumbers = {}, onClose, onSaved, onSource }: {
  rule?: Rule; index?: number; ordinal?: number; inactive?: boolean; types: RuleTypes; sample?: RuleSample; rules?: Rule[]; ruleNumbers?: Record<number, number>;
  onClose: () => void; onSaved: () => void; onSource?: (layer: string) => void;
}) {
  const { t } = useT();
  const toast = useToast();
  const notify = useRuleFeedback(onSaved);
  const [check, setCheck] = useState<RuleCheck>({ line: "" });
  const [before, setBefore] = useState("");
  const [nonce, setNonce] = useState(0);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ key: string; preview: RuleEditPreview }>();
  const [error, setError] = useState<string>();
  const edit = useMemo(() => check.ok ? check.category
    ? { kind: "category" as const, category: check.category, policy: check.policy, sample }
    : { kind: index === undefined ? "add" as const : "update" as const, rule: check.line, index, ...(index === undefined && before ? { before_rule: before } : {}), sample }
    : undefined, [check, index, before, sample]);
  const key = JSON.stringify(edit);
  const preview = result && result.key === key ? result.preview : undefined;
  useEffect(() => {
    setResult(undefined); setError(undefined);
    if (!edit) return;
    let canceled = false;
    const timer = setTimeout(() => api.previewRuleEdit(edit).then(
      (preview) => !canceled && setResult({ key, preview }),
      (e) => !canceled && setError(e instanceof Error ? e.message : String(e)),
    ), 300);
    return () => { canceled = true; clearTimeout(timer); };
  }, [key, nonce]); // eslint-disable-line react-hooks/exhaustive-deps
  const save = async () => {
    if (!preview?.can_apply || !preview.changed || busy) return;
    setBusy(true);
    try {
      const applied = await api.applyRuleEdit(preview.preview_id);
      notify(applied);
      if (applied.saved || !applied.changed) { onSaved(); onClose(); }
      else setNonce((n) => n + 1);
    } catch (e) {
      if (e instanceof LinkerError && e.body.error === "conflict") {
        // Indexes belong to the reviewed configuration. A fresh preview must
        // start from a fresh selection, not rebind this draft to another rule.
        toast.info(t("ruleedit.stale")); onClose(); onSaved();
      }
      else toast.fail(e);
    } finally { setBusy(false); }
  };
  return <Modal wide title={index === undefined ? t("rules.new") : inactive ? t("ruleedit.editInactive") : rule?.type === "MATCH" ? t("rules.editFinal") : t("rules.edit", { n: ordinal || index + 1 })} onClose={onClose} footer={<>
    {index === undefined && !check.category && <select className="field mr-auto max-w-[250px] min-w-0 text-[12px]" value={before} onChange={(e) => setBefore(e.target.value)} aria-label={t("ruleedit.insertion")}><option value="">{t("ruleedit.beforeMatch")}</option>{rules.map((r, index) => ({ r, index })).filter(({ r }) => r.type !== "MATCH" && !r.removed_by).map(({ r, index }) => <option key={index} value={r.line} title={r.line}>#{ruleNumbers[index] ?? index + 1} · {r.value || r.type}</option>)}</select>}
    <button className="btn-ghost" onClick={onClose}>{t("route.cancel")}</button>
    <button className="btn-primary" disabled={busy || !preview?.can_apply || !preview.changed} onClick={save} data-rule-apply>{busy && <Loader2 size={13} className="animate-spin" />}{t("ruleedit.saveApply")}</button>
  </>}>
    <div className="space-y-5" data-rule-editor>
      <RuleForm rule={rule} index={index} types={types} sample={sample} adding={index === undefined} simple onCheck={setCheck} onSubmit={save} />

      {edit && <RulePreview preview={preview} error={error} onBefore={index === undefined && !check.category ? setBefore : undefined} onSource={onSource} />}
      <p className="text-[11px] text-muted">{t("ruleedit.checkpoint")}</p>
    </div>
  </Modal>;
}
