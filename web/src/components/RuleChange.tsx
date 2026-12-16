import { useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { api, LinkerError, type Rule, type RuleEditPreview, type RuleEditRequest } from "../api";
import { useT } from "../i18n";
import { Modal, useToast } from "./ui";
import { RulePreview } from "./RulePreview";
import { useRuleFeedback } from "./RuleFeedback";

// Moving and removing are explicit draft operations, not side effects of edits.
export function RuleChange({ edit, rules = [], onClose, onSaved }: { edit: RuleEditRequest; rules?: Rule[]; onClose: () => void; onSaved: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const notify = useRuleFeedback(onSaved);
  const [preview, setPreview] = useState<RuleEditPreview>();
  const [error, setError] = useState<string>();
  const [nonce, setNonce] = useState(0);
  const [busy, setBusy] = useState(false);
  const crossed = edit.kind === "move" && edit.from !== undefined && edit.to !== undefined ? rules.filter((_, index) => index !== edit.from && index >= Math.min(edit.from!, edit.to!) && index <= Math.max(edit.from!, edit.to!)) : [];
  useEffect(() => {
    let canceled = false;
    setPreview(undefined); setError(undefined);
    api.previewRuleEdit(edit).then((p) => !canceled && setPreview(p), (e) => !canceled && setError(e instanceof Error ? e.message : String(e)));
    return () => { canceled = true; };
  }, [edit, nonce]);
  const save = async () => {
    if (busy || !preview?.can_apply || !preview.changed) return;
    setBusy(true);
    try {
      const result = await api.applyRuleEdit(preview.preview_id);
      notify(result);
      if (result.saved || !result.changed) { onSaved(); onClose(); }
      else setNonce((n) => n + 1);
    } catch (e) {
      if (e instanceof LinkerError && e.body.error === "conflict") { toast.info(t("ruleedit.stale")); onClose(); onSaved(); }
      else toast.fail(e);
    } finally { setBusy(false); }
  };
  return <Modal side title={t(edit.kind === "move" ? "ruleedit.move" : "ruleedit.remove")} onClose={onClose} footer={<>
    <button className="btn-ghost" onClick={onClose}>{t("route.cancel")}</button>
    <button className="btn-primary" disabled={busy || !preview?.can_apply || !preview.changed} onClick={save} data-rule-apply>{busy && <Loader2 size={13} className="animate-spin" />}{t("ruleedit.saveApply")}</button>
  </>}><div className="space-y-4"><RulePreview preview={preview} error={error} showRule />{crossed.length > 0 && <details className="rounded-lg border border-line p-3 text-[12px]" open={crossed.length <= 3} data-rule-crossed><summary className="cursor-pointer font-medium">{t("ruleedit.crossed", { n: crossed.length })}</summary><div className="mt-2 space-y-1.5">{crossed.map((r, index) => <div key={index} className="break-all font-mono text-[11px] text-muted">{r.line}</div>)}</div></details>}<p className="text-[11px] text-muted">{t("ruleedit.checkpoint")}</p></div></Modal>;
}
