import { useEffect, useState } from "react";
import { AlertCircle, Database, Loader2, RefreshCw, Trash2 } from "lucide-react";
import { api, type RuleSetInfo } from "../api";
import { dateLocale, useT } from "../i18n";
import { bytes } from "../format";
import { Modal, usePoll, useToast } from "./ui";
import { goTo, useApp } from "../state";

// host is a source's host name: the UI shows nothing more of it (the API
// gives scheme://host/… only; a path can hold a token).
function host(source: string): string {
  try {
    return new URL(source).host;
  } catch {
    return source;
  }
}

// RuleSets lists the rule sets and GeoIP / GeoSite data Linker downloads,
// with when each was updated, and updates them now.
export function RuleSets({ onChanged, onRemoveList }: { onChanged?: () => void; onRemoveList?: (name: string) => void }) {
  const { t, lang } = useT();
  const toast = useToast();
  const { data, reload } = usePoll(api.ruleSets, 30000);
  const [busy, setBusy] = useState<string>(); // a name, or "*" for all
  const [confirm, setConfirm] = useState<{ names?: string[]; reason: string }>();
  const sets = data?.rule_sets ?? [];
  // Rule data the running core still waits for (Status.rule_data): Linker
  // fetches it in the background; the list follows as it arrives.
  const { status: st, refresh } = useApp();
  const rd = st?.rule_data;
  // The status polls more often than the list, but a set the list already
  // has a copy of (just updated here) is not shown as missing meanwhile.
  const pending = (rd?.pending ?? []).filter((n) => sets.find((x) => x.name === n)?.loaded !== "local");
  const pendingKey = rd ? `${rd.pending.join(",")}|${rd.error ?? ""}|${rd.downloading ? 1 : 0}` : "";
  useEffect(() => {
    reload();
  }, [pendingKey]); // eslint-disable-line react-hooks/exhaustive-deps
  const when = (iso: string) => new Date(iso).toLocaleString(dateLocale(lang), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });

  const run = async (names?: string[]) => {
    setBusy(names?.[0] ?? "*");
    try {
      const r = await api.updateRuleSets(names);
      const failed = r.results.filter((x) => x.error);
      const changed = r.results.filter((x) => x.changed).length;
      if (failed.length > 0) toast.fail(t("rs.someFailed", { n: failed.length }));
      else if (r.reload === "reloaded") toast.ok(t("rs.reloaded"));
      else toast.ok(changed > 0 ? t("rs.done", { n: changed }) : t("rs.unchanged"));
      reload();
      refresh();
      onChanged?.();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(undefined);
    }
  };
  // A set's first copy (it matched nothing before) needs one restart of
  // the core: the dry run says so, and the person decides.
  const update = async (names?: string[]) => {
    setBusy(names?.[0] ?? "*");
    try {
      const dry = await api.updateRuleSets(names, true);
      if (dry.reload === "would_reload") {
        setConfirm({ names, reason: (dry.reload_for ?? []).join(", ") });
        setBusy(undefined);
        return;
      }
    } catch (e) {
      toast.fail(e);
      setBusy(undefined);
      return;
    }
    await run(names);
  };

  const status = (s: RuleSetInfo) => {
    if (s.error) return <div className="mt-0.5 flex items-start gap-1 text-[12px] text-bad"><AlertCircle size={12} className="mt-[3px] shrink-0" /><span className="break-all">{t(s.updated_at ? "rs.failed" : "rs.failedFirst", { error: s.error })}</span></div>;
    if (s.loaded === "core") return <div className="mt-0.5 text-[12px] text-muted">{t("rs.loaded.core")}</div>;
    if (s.loaded === "waiting") return <div className="mt-0.5 text-[12px] text-warn">{t("rs.loaded.waiting")}</div>;
    return null;
  };

  return (
    <section className="card mt-4 overflow-hidden" aria-label={t("rs.title")}>
      <div className="flex items-center gap-3 border-b border-line px-5 py-2.5">
        <div className="min-w-0 flex-1">
          <div className="label flex items-center gap-1.5">
            <Database size={13} /> {t("rs.title")}
          </div>
          <div className="mt-0.5 text-[12px] text-muted">{t("rs.hint")}</div>
          {/* Only while Overview has the update to offer. */}
          {data?.helper_outdated && st?.helper_stale && (
            <button className="mt-1 text-start text-[12px] text-warn hover:underline" onClick={() => goTo("home")} data-testid="rs-helper-outdated">
              {t("rs.helperNoInPlace")}
            </button>
          )}
        </div>
        {sets.length > 0 && (
          <button className="btn-ghost h-8 shrink-0 px-3 text-[12px]" disabled={!!busy} onClick={() => update()}>
            {busy === "*" ? <Loader2 size={13} className="animate-spin" /> : <RefreshCw size={13} />} {t("rs.updateAll")}
          </button>
        )}
      </div>
      {rd && pending.length > 0 && (
        <div data-testid="rule-data" className={`flex items-start gap-2 border-b border-line px-5 py-2.5 text-[12px] ${rd.error && !rd.downloading ? "text-bad" : "text-warn"}`}>
          {rd.downloading ? <Loader2 size={13} className="mt-[2px] shrink-0 animate-spin" /> : <AlertCircle size={13} className="mt-[2px] shrink-0" />}
          <span className="min-w-0 flex-1 break-words">
            {rd.downloading
              ? t("rs.data.downloading", { names: pending.join(", ") })
              : rd.error
                ? t("rs.data.failed", { names: pending.join(", "), error: rd.error })
                : t("rs.data.waiting", { names: pending.join(", ") })}
          </span>
          {!rd.downloading && (
            <button className="btn-ghost h-7 shrink-0 px-2.5 text-[12px]" disabled={!!busy} onClick={() => run(pending)}>
              {busy === pending[0] ? <Loader2 size={12} className="animate-spin" /> : <RefreshCw size={12} />} {t("rs.data.retry")}
            </button>
          )}
        </div>
      )}
      {data && sets.length === 0 && <div className="px-5 py-3 text-[12px] text-muted">{t("rs.none")}</div>}
      {sets.map((s) => (
        <div key={s.name} className="flex items-start gap-4 border-b border-line/60 px-5 py-3 last:border-0">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="break-all font-medium">{s.name}</span>
              <span className="rounded bg-fg/[0.07] px-1.5 py-px text-[11px] text-muted">{t(`rs.kind.${s.kind}`)}</span>
            </div>
            <div className="mt-0.5 text-[12px] text-muted">
              {s.updated_at ? t("rs.updated", { when: when(s.updated_at) }) : t("rs.never")}
              {s.bytes ? ` · ${bytes(s.bytes)}` : ""}
              {s.rules ? ` · ${t("rs.rules", { n: s.rules })}` : ""}
              {" · "}
              <span className="select-text">{host(s.source)}</span>
            </div>
            {status(s)}
          </div>
          <button className="btn-icon shrink-0" aria-label={t("rs.update", { name: s.name })} title={t("rs.update", { name: s.name })} disabled={!!busy} onClick={() => update([s.name])}>
            {busy === s.name ? <Loader2 size={14} className="animate-spin" /> : <RefreshCw size={14} />}
          </button>
          {s.kind === "list" && onRemoveList && <button className="btn-icon shrink-0" disabled={!!busy} onClick={() => onRemoveList(s.name)} aria-label={t("ruleedit.unsubscribeName", { name: s.name })} title={t("ruleedit.unsubscribeName", { name: s.name })}><Trash2 size={14} /></button>}
        </div>
      ))}
      {confirm && (
        <Modal
          title={t("rs.confirm.title")}
          onClose={() => setConfirm(undefined)}
          footer={
            <>
              <button className="btn-ghost" onClick={() => setConfirm(undefined)}>{t("backup.cancel")}</button>
              <button
                className="btn-primary"
                onClick={() => {
                  const names = confirm.names;
                  setConfirm(undefined);
                  run(names);
                }}
              >
                {t("rs.confirm.go")}
              </button>
            </>
          }
        >
          <p className="text-[13px]">{t("rs.confirm.body", { names: confirm.reason })}</p>
        </Modal>
      )}
    </section>
  );
}
