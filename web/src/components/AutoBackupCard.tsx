import { useEffect, useState } from "react";
import { CalendarClock, Loader2, Save } from "lucide-react";
import { api, type AutoBackup, type AutoBackupPatch } from "../api";
import { dateLocale, useT, type Key } from "../i18n";
import { Switch, usePoll, useToast } from "./ui";

const INTERVALS = ["6h", "12h", "24h", "7d"] as const;

// AutoBackupCard is the backup schedule: on or off, how often, how many
// are kept, only when changed; what it last did and when it runs next.
export function AutoBackupCard({ onSaved }: { onSaved: () => void }) {
  const { t, lang } = useT();
  const toast = useToast();
  const { data, error, reload } = usePoll(api.autoBackup, 15000);
  const [busy, setBusy] = useState(false);
  // view is the answer to the last change, shown until the next poll
  // brings fresh data (last/next run and failures keep updating).
  const [view, setView] = useState<AutoBackup>();
  useEffect(() => setView(undefined), [data]);
  const a = view ?? data;
  if (error || !a || !a.supported) return null;
  const when = (iso?: string) =>
    iso ? new Date(iso).toLocaleString(dateLocale(lang), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }) : "—";

  const set = async (p: AutoBackupPatch) => {
    setBusy(true);
    try {
      setView(await api.setAutoBackup(p));
      reload();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const run = async () => {
    setBusy(true);
    try {
      await api.runAutoBackup();
      toast.ok(t("autobackup.saved"));
      setView(undefined);
      reload();
      onSaved();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="card space-y-4 p-5" data-autobackup>
      <div className="flex items-start gap-3">
        <CalendarClock size={19} className="mt-0.5 shrink-0 text-muted" />
        <div className="min-w-0 flex-1">
          <h2 className="font-semibold">{t("autobackup.title")}</h2>
          <p className="mt-1 text-[12px] leading-relaxed text-muted">{t("autobackup.hint")}</p>
        </div>
        <Switch label={t("autobackup.title")} on={a.enabled} disabled={busy} onChange={(v) => set({ enabled: v })} />
      </div>
      <div className="grid gap-3 text-[12.5px] sm:grid-cols-2">
        <label className="flex items-center justify-between gap-3">
          <span className="text-muted">{t("autobackup.interval")}</span>
          <select className="field h-8 w-40 py-0" value={a.interval} disabled={busy} onChange={(e) => set({ interval: e.target.value })} data-autobackup-interval>
            {INTERVALS.map((i) => (
              <option key={i} value={i}>
                {t(`autobackup.every.${i}` as Key)}
              </option>
            ))}
          </select>
        </label>
        <label className="flex items-center justify-between gap-3">
          <span className="text-muted">{t("autobackup.keep")}</span>
          <select className="field h-8 w-40 py-0" value={a.keep} disabled={busy} onChange={(e) => set({ keep: Number(e.target.value) })} data-autobackup-keep>
            {[...new Set([3, 7, 14, 30, 60, 100, a.keep])]
              .sort((x, y) => x - y)
              .map((n) => (
                <option key={n} value={n}>
                  {t("autobackup.keepN", { n })}
                </option>
              ))}
          </select>
        </label>
      </div>
      <label className="flex cursor-pointer items-start gap-2.5 text-[12px]">
        <input type="checkbox" className="mt-0.5" checked={a.only_when_changed} disabled={busy} onChange={(e) => set({ only_when_changed: e.target.checked })} />
        <span>
          <span className="font-medium">{t("autobackup.onlyChanged")}</span>
          <span className="block text-muted">{t("autobackup.onlyChangedHint")}</span>
        </span>
      </label>
      <div className="flex flex-wrap items-center justify-between gap-3 border-t border-line pt-3 text-[12px] text-muted">
        <span>
          {t("autobackup.last", { when: when(a.last_run) })}
          {a.enabled && a.next_run ? ` · ${t("autobackup.next", { when: when(a.next_run) })}` : ""}
          {` · ${t("autobackup.count", { n: a.backups })}`}
        </span>
        <button className="btn-ghost" disabled={busy} onClick={run} data-autobackup-run>
          {busy ? <Loader2 size={13} className="animate-spin" /> : <Save size={13} />}
          {t("autobackup.runNow")}
        </button>
      </div>
      {a.last_error && (
        <p className="rounded-lg bg-bad/10 px-3 py-2 text-[12px] text-bad" role="alert">
          {t("autobackup.failed", { n: a.failures ?? 1 })} {a.last_error}
        </p>
      )}
    </section>
  );
}
