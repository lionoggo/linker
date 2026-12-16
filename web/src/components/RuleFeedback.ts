import { api, LinkerError, type RuleEditResult } from "../api";
import { changeText, errorText } from "../errors";
import { useT } from "../i18n";
import { useApp } from "../state";
import { useToast, type ToastAction } from "./ui";

export function useRuleFeedback(after: () => void) {
  const { t } = useT();
  const { refresh } = useApp();
  const toast = useToast();
  return (result: RuleEditResult) => {
    const args = { ...result.summary_args };
    for (const key of ["index", "pos", "to"]) if (args[key] !== undefined && /^\d+$/.test(args[key])) args[key] = String(Number(args[key]) + 1);
    const text = changeText({ ...result, summary_args: args }, t);
    let action: ToastAction | undefined;
    if (result.saved && result.backup_id) action = {
      label: t("ovr.undo"),
      run: async () => {
        try {
          const pv = await api.previewRestore({ backup_id: result.backup_id, expect_revision: result.revision, expect_base: result.undo_base });
          if (!pv.can_apply) throw new Error(pv.issues.join("; ") || t("ovr.undoFailed"));
          await api.restoreBackup(pv.preview_id);
          toast.ok(t("ruleedit.undone"));
        } catch (e) {
          toast.fail(e instanceof LinkerError && e.body.error === "conflict" ? new Error(t("ovr.undoChanged")) : e);
        } finally { refresh(); after(); }
      },
    };
    if (!result.changed) toast.info(t("ruleedit.unchanged"));
    else if (result.apply_error) {
      const error = errorText(result.apply_error, t);
      toast.info(t(result.saved ? "ruleedit.savedOnly" : "ruleedit.notSaved"), error.text, { action });
    } else if (!result.live) toast.info(t("ruleedit.savedOnly"), text, { action });
    else if (result.shadow) toast.info(t("ruleedit.savedCovered"), text, { action });
    else if (result.mode !== "rule") toast.info(t("ruleedit.savedMode"), text, { action });
    else toast.ok(t("ruleedit.savedLive"), { hint: text, action });
  };
}
