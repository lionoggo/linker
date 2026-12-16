import { changeText } from "../errors";
import { useEffect, useMemo, useState } from "react";
import { AlertCircle, CheckCircle2, Loader2, Plus, X } from "lucide-react";
import { api, type Rule, type RuleCheckResult, type RuleTypeInfo, type RuleTypes } from "../api";
import { useT } from "../i18n";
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

function ValueInput({ cond, info, types, onChange }: { cond: Cond; info?: RuleTypeInfo; types: RuleTypes; onChange: (v: string) => void }) {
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
      aria-label={t("rules.value")}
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
}: {
  cond: Cond;
  types: RuleTypes;
  depth: number;
  onChange: (c: Cond) => void;
  onRemove?: () => void;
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
          <ValueInput cond={cond} info={info} types={types} onChange={(value) => onChange({ ...cond, value })} />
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
}

// RuleForm is the rule input of the Rules page: a form (conditions and
// where traffic goes) or the line as text, checked by the daemon as it is
// typed. onCheck hears the line and the verdict; onSubmit is Enter.
// adding: a new rule (shows hints for new rules).
export function RuleForm({
  rule,
  index,
  types,
  adding,
  onCheck,
  onSubmit,
}: {
  rule?: Rule;
  index?: number;
  types: RuleTypes;
  adding?: boolean;
  onCheck: (c: RuleCheck) => void;
  onSubmit: () => void;
}) {
  const { t } = useT();
  const toast = useToast();
  const isFinal = rule?.type === "MATCH";
  const unreadable = !!rule?.error;
  const [mode, setMode] = useState<Mode>(unreadable ? "text" : "form");
  const [draft, setDraft] = useState<Draft>(() =>
    rule && !unreadable ? draftOf(rule) : { ...blank("DOMAIN-SUFFIX"), policy: types.groups[0] ?? "DIRECT", noResolve: false },
  );
  const info = types.types.find((x) => x.type === draft.type);
  const formLine = useMemo(() => lineOf(draft, info), [draft, info]);
  const [text, setText] = useState(rule?.line ?? formLine);
  const line = mode === "text" ? text.trim() : formLine;
  const [check, setCheck] = useState<{ line: string; res: RuleCheckResult }>();

  // Check as the user types (debounced): syntax, policy, rule sets.
  useEffect(() => {
    if (!line) return;
    const id = setTimeout(() => {
      api.checkRule(line, index).then(
        (res) => setCheck({ line, res }),
        (e) => setCheck({ line, res: { ok: false, error: e instanceof Error ? e.message : String(e) } }),
      );
    }, 250);
    return () => clearTimeout(id);
  }, [line, index]);

  const switchMode = (m: Mode) => {
    if (m === mode) return;
    if (m === "text") setText(formLine);
    else if (check?.line === line && check.res.ok && check.res.rule) setDraft(draftOf(check.res.rule));
    else {
      toast.fail(new Error(t("rules.fixFirst")));
      return;
    }
    setMode(m);
  };

  const current = check?.line === line ? check.res : undefined;
  const ok = current?.ok;
  useEffect(() => onCheck({ line, ok }), [line, ok]); // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault();
        onSubmit();
      }}
    >
      {!isFinal && (
        <Segmented
          value={mode}
          onChange={switchMode}
          options={[
            { value: "form", label: t("rules.modeForm") },
            { value: "text", label: t("rules.modeText") },
          ]}
        />
      )}
      {mode === "text" ? (
        <label className="block">
          <span className="label">{t("rules.line")}</span>
          <textarea
            className="field mt-1.5 h-20 w-full resize-none py-2 font-mono text-[12px] leading-relaxed"
            value={text}
            onChange={(e) => setText(e.target.value)}
            spellCheck={false}
            autoCapitalize="off"
            autoFocus
          />
        </label>
      ) : (
        <>
          {!isFinal && (
            <div>
              <span className="label">{t("rules.when")}</span>
              <div className="mt-1.5">
                <CondEditor cond={draft} types={types} depth={0} onChange={(c) => setDraft({ ...draft, ...c })} />
              </div>
              {info?.no_resolve && (
                <label className="mt-2 flex items-center gap-2 text-[12.5px]">
                  <input type="checkbox" checked={draft.noResolve} onChange={(e) => setDraft({ ...draft, noResolve: e.target.checked })} />
                  <span>no-resolve</span>
                  <span className="text-muted">{t("rules.noResolveHint")}</span>
                </label>
              )}
            </div>
          )}
          <label className="block">
            <span className="label">{isFinal ? t("rules.finalGoes") : t("rules.goes")}</span>
            <div className="mt-1.5">
              <PolicySelect value={draft.policy} types={types} onChange={(policy) => setDraft({ ...draft, policy })} />
            </div>
          </label>
        </>
      )}
      <div className="rounded-lg bg-fg/[0.03] p-3">
        <div className="selectable break-all font-mono text-[11.5px]">{line || "—"}</div>
        <div className="mt-1.5 min-h-[18px] text-[12px]" aria-live="polite">
          {!current ? (
            <span className="inline-flex items-center gap-1 text-muted">
              <Loader2 size={12} className="animate-spin" /> {t("rules.checking")}
            </span>
          ) : current.ok ? (
            <span className="inline-flex items-center gap-1 text-good">
              <CheckCircle2 size={12} /> {t("rules.valid")}
            </span>
          ) : (
            <div className="text-bad">
              <span className="inline-flex items-center gap-1 font-medium">
                <AlertCircle size={12} /> {current.error}
              </span>
              {current.suggestion && <div className="mt-0.5 font-mono text-[11px] text-muted">{current.suggestion}</div>}
            </div>
          )}
        </div>
      </div>
      {adding && draft.type === "SRC-IP-CIDR" && mode === "form" && <div className="text-[12px] text-muted">{t("rules.deviceHint")}</div>}
    </form>
  );
}

// RuleEditor adds a rule (index undefined) or edits the rule at index. The
// daemon checks every change as it is typed; saving needs a valid rule.
export function RuleEditor({
  rule,
  index,
  types,
  onClose,
  onSaved,
}: {
  rule?: Rule;
  index?: number;
  types: RuleTypes;
  onClose: () => void;
  onSaved: (summary: string) => void;
}) {
  const { t } = useT();
  const toast = useToast();
  const isFinal = rule?.type === "MATCH";
  const [check, setCheck] = useState<RuleCheck>({ line: "" });
  const [busy, setBusy] = useState(false);
  const [where, setWhere] = useState<"top" | "bottom">("top");

  const save = async () => {
    if (!check.ok) return;
    setBusy(true);
    try {
      const ch = index === undefined ? await api.addRule(check.line, where === "top" ? 0 : -1) : await api.updateRule(index, check.line);
      onSaved(changeText(ch, t));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };

  const title = index === undefined ? t("rules.new") : isFinal ? t("rules.editFinal") : t("rules.edit", { n: index });
  return (
    <Modal
      wide
      title={title}
      onClose={onClose}
      footer={
        <>
          {index === undefined && (
            <select className="field mr-auto" value={where} onChange={(e) => setWhere(e.target.value as "top" | "bottom")} aria-label={t("rules.where")}>
              <option value="top">{t("rules.whereTop")}</option>
              <option value="bottom">{t("rules.whereBottom")}</option>
            </select>
          )}
          <button className="btn-ghost" onClick={onClose}>
            {t("route.cancel")}
          </button>
          <button className="btn-primary" disabled={busy || !check.ok} onClick={save}>
            {busy && <Loader2 size={13} className="animate-spin" />} {index === undefined ? t("rules.addBtn") : t("rules.save")}
          </button>
        </>
      }
    >
      <RuleForm rule={rule} index={index} types={types} adding={index === undefined} onCheck={setCheck} onSubmit={save} />
    </Modal>
  );
}
