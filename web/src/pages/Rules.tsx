import { useEffect, useMemo, useRef, useState } from "react";
import { AlertCircle, ChevronDown, ChevronUp, FlaskConical, GripVertical, Layers, Loader2, Pencil, Plus, Trash2, X, ArrowRight, Search } from "lucide-react";
import { api, type EffectiveRule, type Explanation, type Rule, type RuleEditRequest, type RuleSample, type RuleSource, type RuleTypes } from "../api";
import { useApp } from "../state";
import { useT, type T } from "../i18n";
import { Checkbox, PageHeader, PageLoad, usePoll, useToast } from "../components/ui";
import { GoneBadge } from "../components/GoneLine";
import { RuleEditor } from "../components/RuleEditor";
import { RuleChange } from "../components/RuleChange";
import { RuleLists } from "../components/RuleLists";
import { EditOverride } from "../components/Overrides";
import { takeRuleNavigation, type RuleNavigation } from "../rule-navigation";

// RuleTest asks the daemon which rule a website, IP, app or port would hit.
function RuleTest({ onResult, numberOf, revision }: { onResult: (ex?: Explanation) => void; numberOf: (ex: Explanation) => number | undefined; revision: string }) {
  const { t } = useT();
  const [host, setHost] = useState("");
  const [app, setApp] = useState("");
  const [port, setPort] = useState("");
  const [busy, setBusy] = useState(false);
  const [ex, setEx] = useState<Explanation>();
  const [err, setErr] = useState<string>();
  const generation = useRef(0);
  useEffect(() => {
    generation.current++;
    setEx(undefined); setErr(undefined); setBusy(false); onResult(undefined);
  }, [revision]); // eslint-disable-line react-hooks/exhaustive-deps
  const run = async () => {
    const h = host.trim().replace(/^[a-z]+:\/\//i, "").split(/[/?#]/)[0];
    if (!h) return;
    const id = ++generation.current;
    setBusy(true);
    try {
      const r = await api.explain(h, app.trim(), Number(port) || undefined);
      if (id !== generation.current) return;
      setEx(r);
      setErr(undefined);
      onResult(r);
    } catch (e) {
      if (id !== generation.current) return;
      setEx(undefined);
      setErr(e instanceof Error ? e.message : String(e));
      onResult(undefined);
    } finally {
      if (id === generation.current) setBusy(false);
    }
  };
  const clear = () => {
    generation.current++;
    setBusy(false);
    setEx(undefined);
    setErr(undefined);
    onResult(undefined);
  };
  return (
    <div className="rounded-[11px] bg-fg/[0.035] p-3" data-rule-test>
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          run();
        }}
      >
        <FlaskConical size={15} className="shrink-0 text-muted" aria-hidden />
        <input className="field min-w-[150px] flex-[2]" placeholder={t("rules.test.host")} value={host} onChange={(e) => setHost(e.target.value)} aria-label={t("rules.test.host")} spellCheck={false} autoCapitalize="off" />
        <input className="field min-w-[100px] flex-1" placeholder={t("rules.test.app")} value={app} onChange={(e) => setApp(e.target.value)} aria-label={t("rules.test.app")} spellCheck={false} />
        <input className="field w-[76px]" placeholder={t("rules.test.port")} inputMode="numeric" value={port} onChange={(e) => setPort(e.target.value.replace(/\D/g, "").slice(0, 5))} aria-label={t("rules.test.port")} />
        <button className="btn-ghost" type="submit" disabled={busy || !host.trim()}>
          {busy ? <Loader2 size={13} className="animate-spin" /> : null} {t("rules.test.run")}
        </button>
      </form>
      {(ex || err) && (
        <div className="mt-2.5 flex items-start gap-2 rounded-lg border border-line bg-panel px-3 py-2 text-[12px]" data-rule-test-result>
          <div className="min-w-0 flex-1">
            {err ? (
              <span className="text-bad">{err}</span>
            ) : ex ? (
              <>
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-muted">
                    {ex.rule_index !== undefined
                      ? t("rules.test.hit", { n: numberOf(ex) ?? ex.rule_index + 1 })
                      : ex.layer?.startsWith("module:")
                        ? t("rules.test.module", { name: ex.layer.slice("module:".length) })
                        : ex.layer?.startsWith("override:")
                          ? t("ovr.mark.testHit", { name: ex.layer.slice("override:".length) })
                          : ex.layer
                            ? t("rules.test.temporary")
                            : t("rules.test.mode", { mode: ex.mode })}
                  </span>
                  {ex.rule && <span className="selectable break-all font-mono text-[11px]">{ex.rule}</span>}
                </div>
                {ex.sub_rule && <div className="mt-1 text-[11px] text-muted">{t("rules.test.subRule", { name: ex.sub_rule, n: ex.sub_index ?? 0 })}</div>}
                <div className="mt-1 flex flex-wrap items-center gap-1">
                  {(ex.chain ?? [ex.policy]).map((c, i) => (
                    <span key={i} className="inline-flex items-center gap-1">
                      {i > 0 && <ArrowRight size={11} className="text-muted" />}
                      <span className={`rounded px-1.5 py-px ${i === (ex.chain?.length ?? 1) - 1 ? "bg-accent font-medium text-bg" : "bg-fg/[0.07]"}`}>{c}</span>
                    </span>
                  ))}
                </div>
                {ex.uncertain && ex.uncertain.length > 0 && (
                  <div className="mt-1.5 text-[11px] text-muted">
                    {t("rules.test.uncertain")} {ex.uncertain.map((u) => `#${u.index} ${u.rule}`).join(" · ")}
                  </div>
                )}
              </>
            ) : null}
          </div>
          <button className="btn-icon -me-1 -mt-0.5 h-6 w-6" onClick={clear} aria-label={t("rules.test.clear")}>
            <X size={12} />
          </button>
        </div>
      )}
    </div>
  );
}

interface Entry extends EffectiveRule { ordinal: number }

const typeTones: Record<string, string> = {
  "PROCESS-NAME": "bg-accent2", "PROCESS-PATH": "bg-accent2", "IN-USER": "bg-accent2", "IN-NAME": "bg-accent2", "IN-PORT": "bg-accent2", "IN-TYPE": "bg-accent2",
  GEOIP: "bg-good", GEOSITE: "bg-good", "RULE-SET": "bg-good", "IP-CIDR": "bg-warn", "SRC-IP-CIDR": "bg-warn",
  AND: "bg-fg/60", OR: "bg-fg/60", NOT: "bg-fg/60", MATCH: "bg-fg/40",
};

// policyOf is where a rule sends traffic; a SUB-RULE hands it to a table.
function policyOf(r: EffectiveRule, t: T): string {
  if (r.type === "SUB-RULE" && r.sub) return t("sub2.enters", { name: r.sub });
  const policy = r.display_policy || r.policy;
  return policy === "DIRECT" ? t("apps.direct") : policy === "REJECT" ? t("sites.r.reject") : policy;
}

function SourceTag({ source, t }: { source?: RuleSource; t: T }) {
  if (!source || source === "manual" || source === "final") return null;
  return <span className="shrink-0 rounded border border-line px-1 py-px text-[10px] text-muted" title={t(`rules.srcHint.${source}`)}>{t(`rules.src.${source}`)}</span>;
}

export default function Rules() {
  const { refresh } = useApp();
  const toast = useToast();
  const { t } = useT();
  const { data, error, reload } = usePoll(api.rules, 10000);
  const [types, setTypes] = useState<RuleTypes>();
  const [editing, setEditing] = useState<{ rule?: Rule; index?: number; sample?: RuleSample }>();
  const [change, setChange] = useState<RuleEditRequest>();
  const [sources, setSources] = useState<{ source?: string }>();
  const [override, setOverride] = useState<string>();
  const [query, setQuery] = useState("");
  const [showRemoved, setShowRemoved] = useState(true);
  const [drag, setDrag] = useState<number>();
  const [over, setOver] = useState<number>();
  const [hit, setHit] = useState<Explanation>();
  const [testVersion, setTestVersion] = useState(0);
  const [navigation, setNavigation] = useState<RuleNavigation>();
  const refs = useRef<Record<string, HTMLTableRowElement | null>>({});
  const raw = data?.rules ?? [];
  const entries = useMemo(() => {
    const all: EffectiveRule[] = data?.effective ? [...data.effective] : raw.map((r, index) => ({ ...r, index }));
    if (showRemoved || query.trim()) for (const [index, r] of raw.entries()) {
      if (!r.removed_by || all.some((e) => e.index === index)) continue;
      const at = all.findIndex((e) => e.index !== undefined && e.index > index);
      all.splice(at < 0 ? all.length : at, 0, { ...r, index });
    }
    let ordinal = 0;
    return all.map((e): Entry => ({ ...e, ordinal: e.removed_by ? 0 : ++ordinal }));
  }, [data, showRemoved, query]); // eslint-disable-line react-hooks/exhaustive-deps
  const matches = (r: Rule) => {
    const q = query.trim().toLowerCase();
    return !q || [r.value, r.line, r.policy].some((v) => v?.toLowerCase().includes(q)) || (r.type === "DOMAIN-SUFFIX" && q.endsWith("." + r.value?.toLowerCase()));
  };
  const visible = entries.filter(matches);
  const source = (layer: string) => {
    if (layer.startsWith("override:")) setOverride(layer.slice(9));
    else setSources({ source: layer });
  };
  const open = async (value: { rule?: Rule; index?: number; sample?: RuleSample }) => {
    try { setTypes(await api.ruleTypes()); setEditing(value); }
    catch (e) { toast.fail(e); }
  };
  const done = () => { setHit(undefined); setTestVersion((v) => v + 1); reload(); refresh(); };
  useEffect(() => { setHit(undefined); }, [data?.preview_base, data?.revision]);
  useEffect(() => {
    const read = () => { const next = takeRuleNavigation(); if (next) setNavigation(next); };
    read(); window.addEventListener("linker-rule-navigation", read);
    return () => window.removeEventListener("linker-rule-navigation", read);
  }, []);
  useEffect(() => {
    if (!navigation || !data) return;
    setNavigation(undefined);
    if (navigation.revision === data.revision && navigation.layer) { source(navigation.layer); return; }
    if (navigation.revision === data.revision && navigation.index !== undefined && raw[navigation.index]) {
      open({ rule: raw[navigation.index], index: navigation.index, sample: navigation.sample }); return;
    }
    setQuery(navigation.sample.host);
    toast.info(t("ruleedit.changedRecord"));
  }, [navigation, data]); // eslint-disable-line react-hooks/exhaustive-deps
  const hitKey = (e: Entry) => e.layer ? `${e.layer}:${e.line}` : `own:${e.index}`;
  const isHit = (e: Entry) => !!hit && e.line === hit.rule && (e.layer ? e.layer === hit.layer : !hit.layer && e.index === hit.rule_index);
  useEffect(() => {
    const row = entries.find(isHit);
    if (row) refs.current[hitKey(row)]?.scrollIntoView({ block: "nearest", behavior: "smooth" });
  }, [hit]); // eslint-disable-line react-hooks/exhaustive-deps
  const devices = (() => { let n = 0; while (n < raw.length && raw[n].source === "device") n++; return n; })();
  const range = (index: number): [number, number] => index < devices ? [0, devices - 1] : [devices, raw.length - 2];
  const move = (from: number, to: number) => { const [lo, hi] = range(from); if (from !== to && to >= lo && to <= hi) setChange({ kind: "move", from, to }); };
  const ruleNumbers = Object.fromEntries(entries.filter((r) => !r.layer && r.index !== undefined && r.ordinal > 0).map((r) => [r.index!, r.ordinal]));
  return <>
    <PageHeader full title={t("rules.title")} subtitle={t("rules.subtitle")}>
      <button className="btn-ghost" onClick={() => setSources({})} data-manage-rulelists><Layers size={14} />{t("ruleedit.manage")}</button>
      <button className="btn-primary" onClick={() => open({})}><Plus size={14} />{t("rules.new")}</button>
    </PageHeader>
    <div className="shrink-0 px-10 pb-3"><RuleTest onResult={setHit} revision={`${data?.preview_base ?? data?.revision ?? ""}:${testVersion}`} numberOf={(ex) => entries.find((r) => ex.layer ? r.layer === ex.layer && r.line === ex.rule : !r.layer && r.index === ex.rule_index)?.ordinal} /></div>
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-10 pb-6">
      <div className="mb-3 flex shrink-0 flex-wrap items-center gap-3"><label className="relative min-w-[180px] flex-1"><Search size={14} className="absolute left-3 top-3 text-muted" /><input className="field w-full pl-9" value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t("ruleedit.search")} aria-label={t("ruleedit.search")} /></label>{raw.some((r) => r.removed_by) && <label className="flex items-center gap-2 text-[11px] text-muted"><Checkbox checked={showRemoved} onChange={(e) => setShowRemoved(e.target.checked)} aria-label={t("ruleedit.showRemoved")} />{t("ruleedit.showRemoved")}</label>}</div>
      {!data ? <PageLoad shape="rows" error={error} onRetry={reload} /> : <div className="card shrink-0 overflow-hidden">
        <table className="w-full table-fixed text-[13px]" data-rules-table><colgroup><col className="w-[60px]" /><col className="w-[125px]" /><col /><col className="w-[100px] lg:w-[130px]" /><col className="w-[74px] lg:w-[130px]" /></colgroup>
          <thead><tr className="border-b border-line text-left"><th className="label px-3 py-2">#</th><th className="label px-2 py-2">{t("rules.type")}</th><th className="label px-2 py-2">{t("ruleedit.match")}</th><th className="label px-2 py-2">{t("ruleedit.outbound")}</th><th /></tr></thead>
          <tbody>{visible.length === 0 && <tr><td colSpan={5} className="px-4 py-10 text-center text-[12px] text-muted">{t("ruleedit.noRules")}</td></tr>}{visible.map((r, n) => {
            const own = r.index !== undefined && r.index >= 0 && !r.layer;
            const fixed = r.type === "MATCH";
            const [lo, hi] = range(r.index ?? -1);
            const gone = r.gone ?? (own ? raw[r.index!]?.gone : undefined);
            const editSource = () => r.layer ? source(r.layer) : r.index !== undefined && open({ rule: raw[r.index], index: r.index });
            const layerLabel = r.layer?.startsWith("override:") ? t("layer.override", { name: r.layer.slice(9) }) : r.layer?.startsWith("module:") ? t("layer.module", { name: r.layer.slice(7) }) : r.layer ? t("layer.temporary") : "";
            return <tr key={`${hitKey(r)}:${n}`} ref={(el) => { refs.current[hitKey(r)] = el; }} data-rule-index={r.index} data-rule-hit={isHit(r) ? "" : undefined} data-layer={r.layer} data-override-rule={r.layer?.startsWith("override:") ? r.layer.slice(9) : undefined} data-removed-by={r.removed_by}
              draggable={own && !fixed} onDragStart={() => setDrag(r.index)} onDragEnd={() => { setDrag(undefined); setOver(undefined); }}
              onDragOver={(e) => { if (drag !== undefined && own && !fixed && r.index !== undefined) { const [dlo, dhi] = range(drag); if (r.index >= dlo && r.index <= dhi) { e.preventDefault(); setOver(r.index); } } }} onDrop={(e) => { e.preventDefault(); if (drag !== undefined && r.index !== undefined && own && !fixed) move(drag, r.index); setDrag(undefined); setOver(undefined); }}
              onDoubleClick={editSource} className={`group border-b border-line/60 last:border-0 ${isHit(r) ? "bg-accent/10" : "hover:bg-fg/[0.025]"} ${over === r.index && drag !== undefined ? "shadow-[inset_0_2px_0_rgb(var(--accent))]" : ""}`}>
              <td className="px-3 py-1.5 font-mono text-[11px] text-muted"><span className="flex items-center gap-2">{own && !fixed ? <GripVertical size={12} className="cursor-grab text-muted/50" /> : r.layer ? <Layers size={12} /> : <span className="w-3" />}{r.ordinal || "—"}</span></td>
              <td className="px-2 py-1.5"><span className={`inline-flex items-center gap-1.5 rounded bg-fg/[0.04] px-1.5 py-0.5 font-mono text-[10px] ${r.removed_by ? "text-muted" : "text-fg/75"}`} title={r.type}><span className={`h-1.5 w-1.5 rounded-full ${typeTones[r.type] ?? "bg-accent"}`} />{r.type}</span></td>
              <td className="px-2 py-1.5"><div className="flex min-w-0 items-center gap-2"><span className={`selectable min-w-0 truncate font-mono text-[12px] ${r.removed_by ? "text-muted line-through" : ""}`} title={r.error || r.line}>{r.type === "MATCH" ? t("rules.everythingElse") : r.value || r.line}</span>{r.no_resolve && <span className="shrink-0 text-[10px] text-muted" title={t("rules.noResolveHint")}>no-resolve</span>}{own && <SourceTag source={raw[r.index!]?.source} t={t} />}<GoneBadge gone={gone} />{r.layer && <button className="max-w-[40%] shrink-0 truncate text-[10px] text-accent2" title={r.layer} onClick={editSource}>{layerLabel}</button>}{r.removed_by && <button className="max-w-[50%] shrink-0 truncate text-[10px] text-accent2" onClick={() => setOverride(r.removed_by)}>{t("ovr.mark.removed", { name: r.removed_by })}</button>}</div>{r.error && <div className="mt-1 flex items-center gap-1 text-[11px] text-bad"><AlertCircle size={12} />{r.error}</div>}</td>
              <td className="truncate px-2 py-1.5 text-[12px] font-medium" title={gone ? gone.line : r.type === "SUB-RULE" ? policyOf(r, t) : r.policy}>{gone ? gone.line : policyOf(r, t)}</td>
              <td className="px-2 py-1.5 text-right"><button className="btn-icon" onClick={editSource} aria-label={own ? r.removed_by ? t("ruleedit.editInactive") : `${t("rules.editBtn")} ${r.ordinal}` : t("ruleedit.source")} data-override-edit={r.layer?.startsWith("override:") ? "" : undefined}><Pencil size={12} /></button>{own && !fixed && <><button className="btn-icon hidden lg:inline-flex" disabled={r.index! <= lo} onClick={() => move(r.index!, r.index! - 1)} aria-label={t("rules.up")}><ChevronUp size={12} /></button><button className="btn-icon hidden lg:inline-flex" disabled={r.index! >= hi} onClick={() => move(r.index!, r.index! + 1)} aria-label={t("rules.down")}><ChevronDown size={12} /></button><button className="btn-icon" onClick={() => setChange({ kind: "remove", index: r.index })} aria-label={`${t("rules.remove")} ${r.line}`}><Trash2 size={12} /></button></>}</td>
            </tr>;
          })}</tbody>
        </table>
        <p className="border-t border-line px-4 py-3 text-[11px] text-muted">{t("ruleedit.orderHint")}</p>
      </div>}

    </div>
    {editing && types && <RuleEditor rule={editing.rule} index={editing.index} inactive={!!editing.rule?.removed_by} ordinal={entries.find((r) => !r.layer && r.index === editing.index)?.ordinal} sample={editing.sample} rules={raw} ruleNumbers={ruleNumbers} types={types} onClose={() => setEditing(undefined)} onSaved={done} onSource={source} />}
    {change && <RuleChange edit={change} rules={raw} onClose={() => setChange(undefined)} onSaved={done} />}
    {sources && <RuleLists source={sources.source} onClose={() => setSources(undefined)} onChanged={done} />}
    {override && <EditOverride name={override} onClose={() => setOverride(undefined)} onSaved={done} />}
  </>;
}
