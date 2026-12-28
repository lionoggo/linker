import { changeText, errorText } from "../errors";
import { useEffect, useState } from "react";
import { AlertTriangle, Check, CheckCircle2, Eye, EyeOff, RotateCcw, Save, X, XCircle } from "lucide-react";
import { api, LinkerError } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { PageHeader, PageLoad, WarningGroups, errorMessage } from "../components/ui";

// Result is what the last Check or Save said. It stays above the editor
// until the next one (or until closed), with its warnings grouped by
// kind, so many warnings cannot push it out of sight as toasts did (#293).
interface Result {
  ok: boolean;
  dry: boolean;
  text: string;
  hint?: string;
  warnings: string[];
}

export default function Profile() {
  const { refresh } = useApp();
  const { t } = useT();
  const [result, setResult] = useState<Result>();
  const [yaml, setYAML] = useState("");
  const [orig, setOrig] = useState("");
  const [rev, setRev] = useState("");
  const [loadError, setLoadError] = useState<unknown>();
  // Secrets are shown only after a confirmation, and only while this page
  // is open: leaving or reloading hides them again.
  const [secrets, setSecrets] = useState(false);
  const [asking, setAsking] = useState(false);
  const load = async (withSecrets = secrets) => {
    try {
      const p = await api.profile(withSecrets);
      setYAML(p.yaml);
      setOrig(p.yaml);
      setRev(p.revision);
      setSecrets(withSecrets);
      setLoadError(undefined);
    } catch (e) {
      setLoadError(e);
    }
  };
  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const dirty = yaml !== orig;
  const save = async (dry: boolean) => {
    setResult(undefined);
    try {
      const ch = await api.putProfile(yaml, rev, dry);
      setResult({
        ok: true,
        dry,
        text: dry ? t("prof.valid") : changeText(ch, t) + (ch.reloaded ? ` · ${t("prof.reloaded")}` : ""),
        warnings: ch.warnings ?? [],
      });
      if (!dry) {
        await load();
        refresh();
      }
    } catch (e) {
      const h = e instanceof LinkerError ? errorText(e.body, t) : undefined;
      setResult({ ok: false, dry, text: h?.text ?? errorMessage(e, t), hint: h?.hint, warnings: [] });
    }
  };
  return (
    <>
      <PageHeader
        title={t("prof.title")}
        subtitle={rev ? t("prof.subtitle", { rev }) : "profile.yaml"}
      >
        <button
          className="btn-ghost"
          disabled={!rev || dirty}
          title={dirty ? t("prof.secretsDirty") : undefined}
          aria-pressed={secrets}
          onClick={() => (secrets ? load(false) : setAsking(true))}
        >
          {secrets ? <EyeOff size={13} /> : <Eye size={13} />} {secrets ? t("prof.hideSecrets") : t("prof.showSecrets")}
        </button>
        <button
          className="btn-ghost"
          disabled={!dirty}
          onClick={() => setYAML(orig)}
        >
          <RotateCcw size={13} /> {t("prof.revert")}
        </button>
        <button
          className="btn-ghost"
          disabled={!rev}
          onClick={() => save(true)}
        >
          <Check size={13} /> {t("prof.check")}
        </button>
        <button
          className="btn-primary"
          disabled={!dirty}
          onClick={() => save(false)}
        >
          <Save size={13} /> {t("prof.save")}
        </button>
      </PageHeader>
      <div className="flex flex-1 flex-col gap-3 px-10 pb-10">
        {asking && !secrets && (
          <div role="alertdialog" aria-label={t("prof.showSecrets")} className="rounded-lg border border-warn/40 bg-warn/10 p-3 text-[12px]">
            <div className="flex gap-2">
              <AlertTriangle size={15} className="mt-0.5 shrink-0 text-warn" />
              <p>{t("prof.secretsWarn")}</p>
            </div>
            <div className="mt-2.5 flex justify-end gap-2">
              <button className="btn-ghost h-7 px-3 text-[12px]" onClick={() => setAsking(false)}>
                {t("share.cancel")}
              </button>
              <button
                className="btn-primary h-7 px-3 text-[12px]"
                onClick={() => {
                  setAsking(false);
                  load(true);
                }}
              >
                {t("share.confirm")}
              </button>
            </div>
          </div>
        )}
        {rev && !secrets && <p className="text-[12px] text-muted">{t("prof.secretsHidden")}</p>}
        {result && <ResultBar result={result} onClose={() => setResult(undefined)} />}
        {!rev ? (
          <PageLoad shape="rows" error={loadError} onRetry={() => load()} />
        ) : (
          <textarea
            spellCheck={false}
            aria-label={t("prof.yamlLabel")}
            className="card min-h-0 flex-1 resize-none p-4 font-mono text-[12px] leading-relaxed outline-none focus:ring-2 focus:ring-accent/30"
            value={yaml}
            onChange={(e) => setYAML(e.target.value)}
          />
        )}
      </div>
    </>
  );
}

function ResultBar({ result, onClose }: { result: Result; onClose: () => void }) {
  const { t } = useT();
  const title = result.ok ? (result.dry ? t("prof.resultValid") : t("prof.resultSaved")) : result.dry ? t("prof.resultInvalid") : t("prof.resultFailed");
  return (
    <div
      role={result.ok ? "status" : "alert"}
      aria-label={title}
      data-result={result.ok ? "ok" : "error"}
      className={`rounded-lg border p-3 text-[12px] ${result.ok ? "border-good/40 bg-good/10" : "border-bad/40 bg-bad/10"}`}
    >
      <div className="flex items-start gap-2">
        {result.ok ? <CheckCircle2 size={15} className="mt-0.5 shrink-0 text-good" /> : <XCircle size={15} className="mt-0.5 shrink-0 text-bad" />}
        <div className="min-w-0 flex-1 space-y-1">
          <p className="break-words">
            <span className={`font-medium ${result.ok ? "" : "text-bad"}`}>{title}</span> · {result.text}
          </p>
          {result.hint && <p className="text-muted">{result.hint}</p>}
          {result.warnings.length > 0 && <WarningGroups warnings={result.warnings} />}
        </div>
        <button className="-me-1 shrink-0 rounded p-0.5 text-muted hover:bg-fg/10" aria-label={t("toast.close")} onClick={onClose}>
          <X size={13} />
        </button>
      </div>
    </div>
  );
}
