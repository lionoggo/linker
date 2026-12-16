import { useEffect, useState } from "react";
import { Timer, X } from "lucide-react";
import { api, type TempRule } from "../api";
import { changeText, whenText } from "../errors";
import { useT, type T } from "../i18n";
import { usePoll, useToast } from "./ui";

// leftText is how long until iso: minutes, hours and minutes, or days and
// hours.
export function leftText(iso: string, t: T): string {
  const m = Math.max(0, Math.round((new Date(iso).getTime() - Date.now()) / 60e3));
  if (m < 60) return t("temp.minutes", { n: m });
  const h = Math.floor(m / 60);
  return h < 48 ? t("temp.hours", { h, m: m % 60 }) : t("temp.days", { d: Math.floor(h / 24), h: h % 24 });
}

// TemporaryRules lists the temporary rules in force, with when each ends
// and a countdown, and lets people extend or end one. Nothing shows when
// there are none.
export function TemporaryRules({ onChanged, showEmpty = false }: { onChanged?: () => void; showEmpty?: boolean }) {
  const { t } = useT();
  const toast = useToast();
  const { data, reload } = usePoll(api.temporary, 15000);
  const [, tick] = useState(0);
  const [busy, setBusy] = useState<string>();
  useEffect(() => {
    const id = setInterval(() => tick((n) => n + 1), 30e3);
    return () => clearInterval(id);
  }, []);
  const rules = data?.rules ?? [];
  if (rules.length === 0) return showEmpty && data ? <div className="card p-5 text-[12px] text-muted">{t("ruleedit.noTemporary")}</div> : null;
  const act = async (r: TempRule, f: () => ReturnType<typeof api.removeTemp>) => {
    setBusy(r.id);
    try {
      toast.ok(changeText(await f(), t));
      reload();
      onChanged?.();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(undefined);
    }
  };
  return (
    <section className="card mb-4 overflow-hidden" aria-label={t("temp.title")}>
      <div className="border-b border-line px-5 py-2.5">
        <div className="label flex items-center gap-1.5">
          <Timer size={13} /> {t("temp.title")}
        </div>
        <div className="mt-0.5 text-[12px] text-muted">{t("temp.hint")}</div>
      </div>
      {rules.map((r) => {
        const what = changeText({ summary: r.text, summary_code: r.code, summary_args: r.args }, t);
        return (
          <div key={r.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-line/60 px-5 py-3 last:border-0">
            <div className="min-w-[12rem] flex-1">
              <div className="font-medium">{what}</div>
              <div className="mt-0.5 text-[12px] text-muted" title={r.rules.join("\n")}>
                {t("temp.ends", { when: whenText(r.expires) })} · {t("temp.left", { left: leftText(r.expires, t) })}
                {!r.switches_live && <span> · {t("temp.restart")}</span>}
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-2">
              <button
                className="btn-ghost h-8 px-3 text-[12px]"
                aria-label={t("temp.extendAria", { what })}
                disabled={busy === r.id}
                onClick={() => act(r, () => api.extendTemp(r.id, { until: new Date(new Date(r.expires).getTime() + 3600e3).toISOString() }))}
              >
                {t("temp.extend")}
              </button>
              <button className="btn-ghost h-8 px-3 text-[12px]" aria-label={t("temp.removeAria", { what })} disabled={busy === r.id} onClick={() => act(r, () => api.removeTemp(r.id))}>
                <X size={13} /> {t("temp.remove")}
              </button>
            </div>
          </div>
        );
      })}
    </section>
  );
}
