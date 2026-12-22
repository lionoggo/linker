import { AlertTriangle, CheckCircle2, Loader2 } from "lucide-react";
import type { RuleEditPreview, RuleShadow } from "../api";
import { useT } from "../i18n";

// RuleShadowNote warns that an earlier rule (or a removing override) keeps
// the edited rule from matching; onBefore moves the new rule above it.
export function RuleShadowNote({ shadow, onBefore, onSource }: { shadow: RuleShadow; onBefore?: (line: string) => void; onSource?: (layer: string) => void }) {
  const { t } = useT();
  return <div className="space-y-2.5 rounded-lg border border-warn/40 bg-warn/10 p-3.5 text-[12px]" data-rule-shadow>
    <div className="flex items-center gap-2 font-medium text-warn"><AlertTriangle size={15} />{t(shadow.kind === "removed" ? "ruleedit.removed" : "ruleedit.covered")}</div>
    <div className="break-all text-fg/80">{shadow.index !== undefined ? t("ruleedit.coveredAt", { n: shadow.ordinal || shadow.index + 1 }) : t("ruleedit.coveredSource", { source: shadow.layer ?? "" })}</div>
    {shadow.rule && <div className="selectable break-all font-mono text-[11px] text-muted">{shadow.rule}</div>}
    {onBefore && shadow.position !== undefined && shadow.rule && <button className="btn-ghost w-full border border-warn/40" onClick={() => onBefore(shadow.rule)} data-rule-resolve>{t("ruleedit.beforeCovering")}</button>}
    {shadow.layer && onSource && <button className="btn-ghost" onClick={() => onSource(shadow.layer!)}>{t("ruleedit.openSource")}</button>}
  </div>;
}

// RuleSamples lists example requests whose route the edit changes, folded.
export function RuleSamples({ preview }: { preview: RuleEditPreview }) {
  const { t } = useT();
  if (!preview.impacts.length) return null;
  const changed = preview.impacts.filter((r) => r.before.rule !== r.after.rule || r.before.policy !== r.after.policy || r.before.layer !== r.after.layer || r.before.node !== r.after.node || r.before.chain?.join("|") !== r.after.chain?.join("|"));
  const uncertain = preview.impacts.filter((r) => !r.certain).length;
  return <details className="rounded-lg border border-line p-3" data-rule-samples>
    <summary className="cursor-pointer text-[12px] font-medium">{t("ruleedit.sampleChanges", { changed: changed.length, total: preview.impacts.length })}{uncertain > 0 && <span className="ml-2 text-muted">{t("ruleedit.sampleUncertain", { n: uncertain })}</span>}</summary>
    <div className="mt-3 overflow-hidden rounded-lg border border-line">
      <div className="grid grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_minmax(0,1fr)] gap-2 border-b border-line px-3 py-2 text-[10px] text-muted"><span>{t("ruleedit.target")}</span><span>{t("ruleedit.before")}</span><span>{t("ruleedit.after")}</span></div>
      {[...changed, ...preview.impacts.filter((r) => !changed.includes(r))].map((r, i) => <div key={i} className="grid grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_minmax(0,1fr)] gap-2 border-b border-line/60 px-3 py-2.5 text-[11px] last:border-0">
        <div className="min-w-0"><div className="break-all font-mono">{r.host}</div>{!r.certain && <div className="mt-1 text-muted">{t("ruleedit.uncertain")}</div>}</div>
        <span className="break-words text-muted">{r.before.chain?.join(" → ") || r.before.policy}</span>
        <span className="break-words text-accent-ink">{r.after.chain?.join(" → ") || r.after.policy}</span>
      </div>)}
    </div>
    <p className="mt-2 text-[11px] leading-relaxed text-muted">{t("ruleedit.samplesHint")}</p>
  </details>;
}

export function RuleWarnings({ preview }: { preview: RuleEditPreview }) {
  const { t } = useT();
  if (!preview.warnings?.length) return null;
  return <details className="text-[11px] text-muted"><summary className="cursor-pointer">{t("ruleedit.warnings")}</summary>{preview.warnings.map((w, i) => <p key={i} className="mt-1 break-words">{w}</p>)}</details>;
}

// RulePreview is the whole preview of a rule change, as moves and removals
// show it.
export function RulePreview({ preview, error, onBefore, onSource, showRule = false }: {
  preview?: RuleEditPreview;
  error?: string;
  onBefore?: (line: string) => void;
  onSource?: (layer: string) => void;
  showRule?: boolean;
}) {
  const { t } = useT();
  if (error) return <div className="rounded-lg bg-bad/10 p-3 text-[12px] text-bad" role="alert">{error}</div>;
  if (!preview) return <div className="flex items-center gap-2 text-[12px] text-muted" aria-live="polite"><Loader2 size={13} className="animate-spin" />{t("ruleedit.previewing")}</div>;
  return <div className="space-y-4" data-rule-preview>
    <div className="rounded-lg bg-fg/[0.035] p-3.5 text-[12px]">
      <div className="mb-2 font-medium">{t("ruleedit.preview")}</div>
      {showRule && preview.rule && <div className="mb-2 selectable break-all font-mono text-[11px]">{preview.rule.line}</div>}
      {preview.index >= 0 && <div className="flex flex-wrap justify-between gap-2"><span className="text-muted">{t("ruleedit.position")}</span><span>{t(preview.ordinal ? "ruleedit.at" : "ruleedit.configuredPosition", { n: preview.ordinal || preview.index + 1 })} · {t(preview.kind === "update" ? "ruleedit.inPlace" : preview.kind === "move" ? "ruleedit.explicitMove" : "ruleedit.newCondition")}</span></div>}
      {!preview.changed && <div className="mt-2 text-muted">{t("ruleedit.unchanged")}</div>}
      {preview.kind === "category" && <div className="text-muted">{t("ruleedit.categoryCount", { n: preview.changes?.length ?? 0 })}</div>}
    </div>
    {preview.shadow ? <RuleShadowNote shadow={preview.shadow} onBefore={onBefore} onSource={onSource} /> : preview.kind === "update" ? <div className="flex items-center gap-2 rounded-lg bg-good/10 p-3 text-[12px] text-good"><CheckCircle2 size={15} />{t("ruleedit.inPlaceHint")}</div> : null}
    <RuleSamples preview={preview} />
    <RuleWarnings preview={preview} />
  </div>;
}
