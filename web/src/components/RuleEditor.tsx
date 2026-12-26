import { useEffect, useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { AlertCircle, CheckCircle2, Loader2, Plus, X } from "lucide-react";
import { api, LinkerError, type AppInfo, type Rule, type RuleCheckResult, type RuleEditPreview, type RuleSample, type RuleTypeInfo, type RuleTypes } from "../api";
import { useT, type Key, type T } from "../i18n";
import { processRuleName } from "../format";
import { useApp } from "../state";
import { RuleSamples, RuleShadowNote, RuleWarnings } from "./RulePreview";
import { useRuleFeedback } from "./RuleFeedback";
import { Checkbox, Modal, Segmented, useToast } from "./ui";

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

// hostOf takes the host out of a pasted address ("https://a.b/c" -> "a.b").
// A bare name stays as typed: the URL parser would turn "1.2.3" into an
// IPv4 address.
function hostOf(raw: string): string {
  const v = raw.trim();
  if (!v) return "";
  if (!/[/:]/.test(v)) return v.replace(/^\*\./, "");
  try { return new URL(v.includes("://") ? v : `https://${v}`).hostname.replace(/^\*\./, ""); }
  catch { return v.replace(/^\*\./, ""); }
}

// Rule types by what they look at, with plain names; the raw type follows
// each name so people who know the syntax still find theirs.
const typeGroups: { label: Key; types: string[] }[] = [
  { label: "ruleedit.tg.site", types: ["DOMAIN-SUFFIX", "DOMAIN", "DOMAIN-KEYWORD", "DOMAIN-REGEX", "GEOSITE", "RULE-SET"] },
  { label: "ruleedit.tg.ip", types: ["IP-CIDR", "GEOIP", "IP-ASN"] },
  { label: "ruleedit.tg.source", types: ["PROCESS-NAME", "PROCESS-PATH", "SRC-IP-CIDR", "IN-USER"] },
  { label: "ruleedit.tg.conn", types: ["DST-PORT", "SRC-PORT", "PROTOCOL", "NETWORK", "SUBNET"] },
  { label: "ruleedit.tg.logic", types: ["AND", "OR", "NOT"] },
];
const named = new Set(typeGroups.flatMap((g) => g.types));
const typeName = (t: T, type: string) => (named.has(type) ? t(`ruleedit.t.${type}` as Key) : type);

// What the Website and App tabs edit; Other offers everything else.
type Kind = "site" | "app" | "category" | "other";
const tabTypes = ["DOMAIN", "DOMAIN-SUFFIX", "PROCESS-NAME"];
const kindOf = (type: string): Kind => (type === "DOMAIN" || type === "DOMAIN-SUFFIX" ? "site" : type === "PROCESS-NAME" ? "app" : "other");

function TypeSelect({ value, types, omit = [], wide, onChange }: { value: string; types: RuleTypes; omit?: string[]; wide?: boolean; onChange: (v: string) => void }) {
  const { t } = useT();
  // SUB-RULE is written as text: a condition and a table, not a policy.
  const have = types.types.map((x) => x.type).filter((x) => x !== "MATCH" && x !== "SUB-RULE" && !omit.includes(x));
  const rest = have.filter((x) => !named.has(x));
  return (
    <select className={`field shrink-0 text-[12px] ${wide ? "w-[270px] max-w-[60%]" : "w-[190px] max-w-[55%]"}`} value={value} onChange={(e) => onChange(e.target.value)} aria-label={t("rules.type")}>
      {!have.includes(value) && <option value={value}>{value}</option>}
      {typeGroups.map((g) => {
        const listed = g.types.filter((x) => have.includes(x));
        return listed.length > 0 && <optgroup key={g.label} label={t(g.label)}>{listed.map((x) => <option key={x} value={x}>{typeName(t, x)} · {x}</option>)}</optgroup>;
      })}
      {rest.length > 0 && <optgroup label={t("ruleedit.tg.more")}>{rest.map((x) => <option key={x} value={x}>{x}</option>)}</optgroup>}
    </select>
  );
}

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
  omit,
  onChange,
  onRemove,
}: {
  cond: Cond;
  types: RuleTypes;
  depth: number;
  omit?: string[];
  onChange: (c: Cond) => void;
  onRemove?: () => void;
}) {
  const { t } = useT();
  const info = types.types.find((x) => x.type === cond.type);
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
        <TypeSelect value={cond.type} types={types} omit={depth === 0 ? omit : undefined} wide={depth === 0} onChange={setType} />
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
        <div className="ms-3 mt-2 space-y-2 border-s-2 border-accent/30 ps-3">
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

// PolicySelect picks a group or a single line; each group shows the line
// it uses now.
function PolicySelect({ value, types, onChange }: { value: string; types: RuleTypes; onChange: (v: string) => void }) {
  const { t } = useT();
  const { status } = useApp();
  const groups = types.groups;
  const nodes = types.policies.filter((p) => p !== "DIRECT" && p !== "REJECT" && !groups.includes(p));
  const known = groups.includes(value) || nodes.includes(value);
  const label = (g: string) => {
    const s = status?.groups?.find((x) => x.name === g);
    const now = s?.now || s?.selected;
    return now && now !== g ? t("ruleedit.groupNow", { group: g, now }) : g;
  };
  return (
    <select className="field h-9 w-full" value={value} onChange={(e) => onChange(e.target.value)} aria-label={t("rules.policy")}>
      {!known && <option value={value}>{value}</option>}
      {groups.length > 0 && (
        <optgroup label={t("rules.pol.groups")}>
          {groups.map((g) => (
            <option key={g} value={g}>{label(g)}</option>
          ))}
        </optgroup>
      )}
      {nodes.length > 0 && (
        <optgroup label={t("rules.pol.nodes")}>
          {nodes.map((n) => (
            <option key={n} value={n}>{n}</option>
          ))}
        </optgroup>
      )}
    </select>
  );
}

type Out = "proxy" | "direct" | "reject";
const outOf = (p: string): Out => (p === "DIRECT" ? "direct" : p === "REJECT" ? "reject" : "proxy");

// OutletPicker: proxy (then which group or line), direct or block.
function OutletPicker({ value, types, onChange }: { value: string; types: RuleTypes; onChange: (v: string) => void }) {
  const { t } = useT();
  const proxies = types.policies.filter((p) => p !== "DIRECT" && p !== "REJECT");
  const out = outOf(value);
  // Back to Proxy restores the group chosen before Direct or Block. With no
  // group, take the last policy: lines come after built-in routes (such as
  // the tailnet's), so that is a line whenever there is one.
  const [last, setLast] = useState(() => (out === "proxy" ? value : types.groups.find((g) => !g.startsWith("App: ")) ?? types.groups[0] ?? proxies[proxies.length - 1] ?? ""));
  useEffect(() => { if (out === "proxy") setLast(value); }, [out, value]);
  const options: { value: Out; label: string }[] = [
    ...(proxies.length || out === "proxy" ? [{ value: "proxy" as const, label: t("ruleedit.out.proxy") }] : []),
    { value: "direct", label: t("ruleedit.out.direct") },
    { value: "reject", label: t("ruleedit.out.reject") },
  ];
  return (
    <div className="space-y-2">
      <Segmented full value={out} options={options} label={t("ruleedit.goes")} onChange={(o) => onChange(o === "direct" ? "DIRECT" : o === "reject" ? "REJECT" : last)} />
      {out === "proxy" ? <PolicySelect value={value} types={types} onChange={onChange} /> : <p className="text-[12px] text-muted">{t(out === "direct" ? "ruleedit.out.directHint" : "ruleedit.out.rejectHint")}</p>}
    </div>
  );
}

const chip = (on: boolean) =>
  `h-7 rounded-full border px-3 text-[12px] transition-colors ${on ? "border-accent2/50 bg-accent2/10 font-medium text-accent2" : "border-line hover:bg-fg/[0.04]"}`;

type Mode = "form" | "text";

// RuleCheck is the line a RuleForm holds and whether the daemon has found
// it valid (undefined while it checks), with the parsed rule or the error.
export interface RuleCheck {
  line: string;
  ok?: boolean;
  category?: string;
  policy?: string;
  rule?: Rule;
  error?: string;
  suggestion?: string;
}

// RuleForm is the rule input of the Rules page: a form (what to match and
// where traffic goes) or the line as text, checked by the daemon as it is
// typed. onCheck hears the line and the verdict; onSubmit is Enter.
// adding: a new rule. simple: the Rules page's editor (offers service
// categories). panel: the editor shows the check in its preview panel and
// the form/text switch in modeSlot (its title bar).
export function RuleForm({ rule, index, types, adding, onCheck, onSubmit, simple = false, sample, panel = false, modeSlot }: {
  rule?: Rule; index?: number; types: RuleTypes; adding?: boolean;
  onCheck: (c: RuleCheck) => void; onSubmit: () => void; simple?: boolean; sample?: RuleSample;
  panel?: boolean; modeSlot?: HTMLElement | null;
}) {
  const { t } = useT();
  const toast = useToast();
  const isFinal = rule?.type === "MATCH";
  const textOnly = rule?.type === "SUB-RULE";
  const [mode, setMode] = useState<Mode>(rule?.error || textOnly ? "text" : "form");
  const [draft, setDraft] = useState<Draft>(() => rule && !rule.error && !textOnly ? draftOf(rule) : { ...blank("DOMAIN-SUFFIX"), policy: types.groups.find((g) => !g.startsWith("App: ")) ?? "DIRECT", noResolve: false });
  // The Service tab is open; category is the one picked there.
  const [picking, setPicking] = useState(false);
  const [category, setCategory] = useState("");
  const kind: Kind = picking ? "category" : kindOf(draft.type);
  const kinds: Kind[] = ["site", "app", ...(simple && adding && types.categories?.length ? ["category" as const] : []), "other"];
  const info = types.types.find((x) => x.type === draft.type);
  const formLine = useMemo(() => {
    if (picking) {
      const spec = types.categories?.find((c) => c.id === category)?.matches[0];
      if (!spec) return "";
      const body = spec.replace(/,no-resolve$/, "");
      return `${body},${draft.policy}${spec.endsWith(",no-resolve") ? ",no-resolve" : ""}`;
    }
    const value = { ...draft };
    if (kindOf(value.type) === "site") value.value = hostOf(value.value);
    return lineOf(value, info);
  }, [draft, info, picking, category, types.categories]);
  const [text, setText] = useState(rule?.line ?? formLine);
  const complete = mode === "text" ? !!text.trim() : picking ? !!category : isFinal || !!draft.value.trim() || isLogical(draft.type);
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
  const picked = mode === "form" && picking && category ? category : undefined;
  useEffect(() => onCheck({ line, ok: current?.ok, category: picked, policy: draft.policy, rule: current?.rule, error: current?.error, suggestion: current?.suggestion }), [line, current, picked, draft.policy]); // eslint-disable-line react-hooks/exhaustive-deps
  const [apps, setApps] = useState<AppInfo[]>();
  useEffect(() => {
    if (kind !== "app" || mode !== "form" || apps) return;
    let live = true;
    api.apps().then((r) => live && setApps(r.apps ?? []), () => live && setApps([]));
    return () => { live = false; };
  }, [kind, mode, apps]);
  const recent = useMemo(() => {
    const seen = new Set<string>();
    return [...(apps ?? [])].filter((a) => a.match).sort((a, b) => Date.parse(b.last_seen) - Date.parse(a.last_seen)).filter((a) => !seen.has(a.match) && seen.add(a.match)).slice(0, 6);
  }, [apps]);
  const switchMode = (next: Mode) => {
    if (next === mode) return;
    if (next === "text") { setText(formLine); setPicking(false); setCategory(""); }
    else if (current?.ok && current.rule && current.rule.type !== "SUB-RULE") setDraft(draftOf(current.rule));
    else { toast.fail(new Error(t("rules.fixFirst"))); return; }
    setMode(next);
  };
  const setKind = (next: Kind) => {
    if (next === kind) return;
    if (next === "category") { setPicking(true); return; }
    setPicking(false); setCategory("");
    if (next === kindOf(draft.type)) return;
    const type = next === "site" ? "DOMAIN-SUFFIX" : next === "app" ? "PROCESS-NAME" : "DOMAIN-KEYWORD";
    const value = next === "site" ? (sample?.host ?? "") : next === "app" && sample?.process ? processRuleName(sample.process) : "";
    setDraft({ ...draft, ...blank(type), value });
  };
  const condition = (c: Cond) => {
    if (c.type !== draft.type && !c.value) {
      if (c.type === "PROCESS-PATH" && sample?.process) c.value = sample.process;
      if (c.type === "DST-PORT" && sample?.port) c.value = String(sample.port);
    }
    setDraft({ ...draft, ...c });
  };
  const toggle = !isFinal && !textOnly && <Segmented compact value={mode} onChange={switchMode} options={[{ value: "form", label: t("rules.modeForm") }, { value: "text", label: t("rules.modeText") }]} />;
  const heading = "text-[13px] font-semibold";
  return <form className={panel ? "space-y-6" : "space-y-4"} onSubmit={(e) => { e.preventDefault(); onSubmit(); }}>
    {panel ? modeSlot && toggle && createPortal(toggle, modeSlot) : toggle}
    {mode === "text" ? <label className="block"><span className="label">{t("rules.line")}</span><textarea className="field mt-1.5 h-28 w-full resize-y py-2 font-mono text-[12px]" value={text} onChange={(e) => setText(e.target.value)} spellCheck={false} autoCapitalize="off" aria-label={t("rules.line")} autoFocus /></label> : <>
      {!isFinal && <section className="space-y-2.5">
        <div className="flex items-baseline justify-between gap-3"><span className={heading}>{t("ruleedit.matchBy")}</span><span className="truncate text-[12px] text-muted">{t(`ruleedit.kindHint.${kind}` as Key)}</span></div>
        <Segmented full value={kind} onChange={setKind} label={t("ruleedit.matchBy")} options={kinds.map((k) => ({ value: k, label: t(`ruleedit.kind.${k}` as Key) }))} />
        {kind === "site" && <div className="space-y-2">
          <input className="field h-9 w-full font-mono text-[13px]" value={draft.value} placeholder={t("ruleedit.sitePlaceholder")} onChange={(e) => setDraft({ ...draft, value: e.target.value })} aria-label={t("ruleedit.website")} spellCheck={false} autoCapitalize="off" autoFocus={adding} />
          <label className="flex items-center gap-2 text-[12px]"><Checkbox checked={draft.type === "DOMAIN-SUFFIX"} onChange={(e) => setDraft({ ...draft, type: e.target.checked ? "DOMAIN-SUFFIX" : "DOMAIN" })} /><span>{t("ruleedit.subdomains")}</span><span className="min-w-0 truncate text-muted">{t("ruleedit.subdomainsEg", { host: `api.${hostOf(draft.value) || "example.com"}` })}</span></label>
        </div>}
        {kind === "app" && <div className="space-y-2">
          <input className="field h-9 w-full text-[13px]" value={draft.value} placeholder={t("ruleedit.appPlaceholder")} onChange={(e) => setDraft({ ...draft, value: e.target.value })} aria-label={t("ruleedit.app")} spellCheck={false} autoCapitalize="off" autoFocus={adding} />
          {recent.length > 0 && <div className="flex flex-wrap items-center gap-1.5"><span className="text-[12px] text-muted">{t("ruleedit.recentApps")}</span>{recent.map((a) => <button type="button" key={a.match} className={chip(draft.value === a.match)} aria-pressed={draft.value === a.match} title={a.path} onClick={() => setDraft({ ...draft, value: a.match })}>{a.name || a.match}</button>)}</div>}
        </div>}
        {kind === "category" && <div className="space-y-2">
          <div className="flex flex-wrap gap-1.5" role="group" aria-label={t("ruleedit.kind.category")}>{types.categories?.map((c) => <button type="button" key={c.id} className={chip(category === c.id)} aria-pressed={category === c.id} onClick={() => setCategory(c.id)}>{t(`sites.cat.${c.id}` as Key)}</button>)}</div>
          <p className="text-[12px] text-muted">{t("ruleedit.categoryHint")}</p>
        </div>}
        {kind === "other" && <div>
          <CondEditor cond={draft} types={types} depth={0} omit={tabTypes} onChange={condition} />
          {info?.no_resolve && <label className="mt-2 flex items-center gap-2 text-[12px]"><Checkbox checked={draft.noResolve} onChange={(e) => setDraft({ ...draft, noResolve: e.target.checked })} /><span>no-resolve</span><span className="text-muted">{t("rules.noResolveHint")}</span></label>}
          {adding && draft.type === "SRC-IP-CIDR" && <p className="mt-2 text-[12px] text-muted">{t("rules.deviceHint")}</p>}
        </div>}
      </section>}
      <section className="space-y-2.5"><div className={heading}>{isFinal ? t("rules.finalGoes") : t("ruleedit.goes")}</div><OutletPicker value={draft.policy} types={types} onChange={(policy) => setDraft({ ...draft, policy })} /></section>
    </>}
    {!panel && <div className="rounded-lg bg-fg/[0.03] p-3">
      {mode === "form" && line && <div className="selectable break-all font-mono text-[11px]">{line}</div>}
      <CheckLine line={line} ok={current?.ok} error={current?.error} suggestion={current?.suggestion} />
    </div>}
  </form>;
}

// CheckLine says whether the daemon accepts the rule line.
function CheckLine({ line, ok, error, suggestion }: { line: string; ok?: boolean; error?: string; suggestion?: string }) {
  const { t } = useT();
  return <div className="mt-1.5 min-h-[18px] text-[12px]" aria-live="polite">
    {!line ? <span className="text-muted">{t("ruleedit.st.need")}</span> : ok === undefined ? <span className="inline-flex items-center gap-1 text-muted"><Loader2 size={12} className="animate-spin" />{t("rules.checking")}</span> : !ok ? <div className="text-bad"><span className="inline-flex items-start gap-1"><AlertCircle size={12} className="mt-[3px] shrink-0" />{error}</span>{suggestion && <div className="mt-1 text-[11px] text-muted">{suggestion}</div>}</div> : <span className="inline-flex items-center gap-1 text-good"><CheckCircle2 size={12} />{t("rules.valid")}</span>}
  </div>;
}

// say puts what a rule matches into words.
function say(t: T, r: Rule): string {
  switch (r.type) {
    case "DOMAIN-SUFFIX": return t("ruleedit.say.suffix", { v: r.value ?? "" });
    case "DOMAIN": return t("ruleedit.say.domain", { v: r.value ?? "" });
    case "PROCESS-NAME": return t("ruleedit.say.app", { v: r.value ?? "" });
    case "AND": case "OR": return t(`ruleedit.say.${r.type}` as Key, { n: r.conditions?.length ?? 0 });
    case "NOT": return t("ruleedit.say.NOT");
    case "MATCH": return t("ruleedit.say.final");
    default: return t("ruleedit.say.other", { type: typeName(t, r.type), v: r.value ?? "" });
  }
}

// The preview and apply share one draft operation and a server-side revision
// token. Editing fields invalidates the old token before another save.
export function RuleEditor({ rule, index, ordinal, inactive, types, sample, rules = [], ruleNumbers = {}, onClose, onSaved, onSource }: {
  rule?: Rule; index?: number; ordinal?: number; inactive?: boolean; types: RuleTypes; sample?: RuleSample; rules?: Rule[]; ruleNumbers?: Record<number, number>;
  onClose: () => void; onSaved: () => void; onSource?: (layer: string) => void;
}) {
  const { t } = useT();
  const toast = useToast();
  const { status } = useApp();
  const notify = useRuleFeedback(onSaved);
  const [check, setCheck] = useState<RuleCheck>({ line: "" });
  const [before, setBefore] = useState("");
  const [placing, setPlacing] = useState(false);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  const [nonce, setNonce] = useState(0);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ key: string; preview: RuleEditPreview }>();
  const [error, setError] = useState<string>();
  const adding = index === undefined;
  const isFinal = rule?.type === "MATCH";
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

  // Where a new rule goes: before the final rule unless another is picked.
  const choices = rules.map((r, index) => ({ r, index })).filter(({ r }) => r.type !== "MATCH" && !r.removed_by);
  const target = before ? choices.find(({ r }) => r.line === before) : undefined;
  const number = (i: number) => ruleNumbers[i] ?? i + 1;
  const place = (line: string) => { setBefore(line); setPlacing(false); };
  const at = preview && preview.index >= 0 ? `${t("ruleedit.at", { n: preview.ordinal || preview.index + 1 })} · ` : "";
  const where = target ? t("ruleedit.beforeRule", { n: number(target.index) }) : t("ruleedit.beforeFinal");

  // The rule in words: what it matches, then where that traffic goes.
  const policy = check.category ? check.policy : check.rule?.policy;
  const what = check.category ? t("ruleedit.say.category", { name: t(`sites.cat.${check.category}` as Key) }) : check.rule ? say(t, check.rule) : "";
  const via = !policy ? "" : policy === "DIRECT" ? t("ruleedit.say.direct") : policy === "REJECT" ? t("ruleedit.say.reject") : t("ruleedit.say.via", { p: policy });
  const group = policy ? status?.groups?.find((g) => g.name === policy) : undefined;
  const now = group ? group.now || group.selected : undefined;

  const [tone, state] = !check.line ? ["bg-soft", t("ruleedit.st.need")]
    : check.ok === undefined ? ["bg-soft", t("rules.checking")]
    : !check.ok ? ["bg-bad", t("ruleedit.st.fix")]
    : error ? ["bg-bad", t("ruleedit.st.failed")]
    : !preview ? ["bg-soft", t("ruleedit.previewing")]
    : preview.shadow ? ["bg-warn", t("ruleedit.st.covered")]
    : !preview.changed ? ["bg-soft", t("ruleedit.unchanged")]
    : !preview.can_apply ? ["bg-warn", t("ruleedit.st.blocked")]
    : ["bg-good", t("ruleedit.st.ready")];

  return <Modal wide="xl" flush title={adding ? t("rules.new") : inactive ? t("ruleedit.editInactive") : isFinal ? t("rules.editFinal") : t("rules.edit", { n: ordinal || index + 1 })} onClose={onClose} trailing={<span ref={setSlot} className="contents" />} footer={<>
    <div className="mr-auto flex min-w-0 items-center gap-2 self-center text-[12px] text-muted" data-rule-status><span className={`h-1.5 w-1.5 shrink-0 rounded-full ${tone}`} /><span className="truncate" title={state}>{state}</span></div>
    <button className="btn-ghost" onClick={onClose}>{t("route.cancel")}</button>
    <button className="btn-primary" disabled={busy || !preview?.can_apply || !preview.changed} onClick={save} data-rule-apply>{busy && <Loader2 size={13} className="animate-spin" />}{t("ruleedit.saveApply")}</button>
  </>}>
    <div className="grid min-h-[360px] min-[760px]:grid-cols-[minmax(0,1fr)_300px]" data-rule-editor>
      <div className="min-w-0 p-5">
        <RuleForm rule={rule} index={index} types={types} sample={sample} adding={adding} simple panel modeSlot={slot} onCheck={setCheck} onSubmit={save} />
      </div>
      <aside className="flex min-w-0 flex-col gap-4 border-t border-line bg-fg/[0.025] p-5 min-[760px]:border-l min-[760px]:border-t-0" aria-label={t("ruleedit.panel")}>
        <div className="text-[13px] font-semibold">{t("ruleedit.panel")}</div>
        {!check.line ? <p className="flex flex-1 items-center justify-center px-2 text-center text-[12px] leading-relaxed text-muted">{t("ruleedit.panelEmpty")}</p> : <>
          {preview?.shadow && <RuleShadowNote shadow={preview.shadow} onBefore={adding && !check.category ? place : undefined} onSource={onSource} />}
          {error && <div className="rounded-lg bg-bad/10 p-3 text-[12px] text-bad" role="alert">{error}</div>}
          {check.ok && what && <div className="space-y-0.5 rounded-[10px] border border-line bg-panel px-3.5 py-3 text-[13px] leading-relaxed" data-rule-summary>
            <div className="break-words">{what}</div>
            <div className="text-[12px] text-soft" aria-hidden>↓</div>
            <div className="break-words"><span className="font-medium text-accent2">{via}</span>{now && now !== policy && <span className="text-muted"> · {t("ruleedit.say.now", { now })}</span>}</div>
          </div>}
          <div className="space-y-1.5">
            <div className="text-[11px] text-muted">{t("ruleedit.raw")}</div>
            <div className="selectable break-all rounded-md bg-fg/[0.05] px-2.5 py-2 font-mono text-[11px]">{check.line}</div>
            <CheckLine line={check.line} ok={check.ok} error={check.error} suggestion={check.suggestion} />
          </div>
          {check.ok && !isFinal && <div className="space-y-1.5" data-rule-position>
            <div className="text-[11px] text-muted">{t("ruleedit.position")}</div>
            {check.category ? <div className="text-[12px]">{t("ruleedit.categoryPos")}{preview && <span className="text-muted"> · {t("ruleedit.categoryCount", { n: preview.changes?.length ?? 0 })}</span>}</div>
              : !adding ? <div className="text-[12px]">{t("ruleedit.keepAt", { n: ordinal || index + 1 })}</div>
              : <>
                <div className="flex flex-wrap items-center gap-x-2 text-[12px]"><span>{at}{where}</span><button type="button" className="text-[12px] text-accent2 hover:underline" aria-expanded={placing} onClick={() => setPlacing(!placing)}>{t("ruleedit.change")}</button></div>
                {placing && <select className="field w-full min-w-0 text-[12px]" value={before} onChange={(e) => place(e.target.value)} aria-label={t("ruleedit.insertion")} autoFocus><option value="">{t("ruleedit.beforeMatch")}</option>{choices.map(({ r, index }) => <option key={index} value={r.line} title={r.line}>#{number(index)} · {r.value || r.type}</option>)}</select>}
              </>}
          </div>}
          {check.ok && !preview && !error && <div className="flex items-center gap-2 text-[12px] text-muted"><Loader2 size={13} className="animate-spin" />{t("ruleedit.previewing")}</div>}
          {preview && <RuleSamples preview={preview} />}
          {preview && <RuleWarnings preview={preview} />}
        </>}
      </aside>
    </div>
  </Modal>;
}
