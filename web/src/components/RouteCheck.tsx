import { useEffect, useState } from "react";
import { CircleAlert, CircleCheck, CircleX, Loader2, Route } from "lucide-react";
import { api, type RouteCheck as Result, type RouteCheckResult } from "../api";
import { chain, dateLocale, isZh, useT } from "../i18n";
import { useToast } from "./ui";

const order = ["china", "russia", "iran", "global", "ai"] as const;

/** Sites › "Where sites go now": visits a few sites through Linker as it
 * runs and shows the rule and line each really used. Only when asked.
 * direct (the kinds of sites that go directly) decides which countries'
 * sites it visits. */
export function RouteCheckCard({ running, direct }: { running: boolean; direct: string }) {
  const { t, lang } = useT();
  const toast = useToast();
  const [data, setData] = useState<Result>();
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api.routeCheck().then(setData, () => {});
  }, [direct]);
  const check = async () => {
    setBusy(true);
    try {
      setData(await api.checkRoutes());
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const results = data?.results ?? [];
  const names = (data?.sites ?? []).filter((s) => s.usual).map((s) => s.name);
  const sites = names.join(isZh(lang) ? "、" : ", ");
  return (
    <div className="card" data-route-check>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3.5">
        <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[28%] bg-fg/[0.06] text-fg/70">
          <Route size={17} />
        </span>
        <div className="min-w-[10rem] flex-1">
          <div className="text-[13.5px] font-medium">{t("rcheck.title")}</div>
          <div className="text-[12px] leading-relaxed text-muted">{running ? t("rcheck.hint", { sites }) : t("rcheck.off")}</div>
        </div>
        <button className="btn-ghost shrink-0" disabled={busy || !running} onClick={check}>
          {busy && <Loader2 size={14} className="animate-spin" />}
          {busy ? t("rcheck.checking") : results.length ? t("rcheck.again") : t("rcheck.check")}
        </button>
      </div>
      {results.length > 0 && (
        <div className="divide-y divide-line/70 border-t border-line/70">
          {order.map((cat) => {
            const rows = results.filter((r) => r.category === cat);
            if (!rows.length) return null;
            return (
              <div key={cat} className="px-5 py-2.5">
                <div className="pb-1 text-[11.5px] font-medium uppercase tracking-wide text-muted">{t(`rcheck.cat.${cat}`)}</div>
                {rows.map((r) => (
                  <Row key={r.id} r={r} mode={data?.mode} />
                ))}
              </div>
            );
          })}
          <p className="px-5 py-2.5 text-[12px] leading-relaxed text-muted">
            {data?.checked_at && t("rcheck.checkedAt", { when: new Date(data.checked_at).toLocaleTimeString(dateLocale(lang)) }) + " "}
            {t("rcheck.limit")}
          </p>
        </div>
      )}
    </div>
  );
}

function Row({ r, mode }: { r: RouteCheckResult; mode?: string }) {
  const { t } = useT();
  const predicted = !r.chain?.length && !!r.predicted;
  const path = r.chain?.length ? chain(r.chain) : predicted ? r.predicted! : "";
  const rule = r.chain?.length ? r.rule : r.predicted_rule;
  const why = r.reached
    ? ""
    : r.fail_text || t(`rcheck.fail.${r.fail ?? "connect"}` as "rcheck.fail.connect");
  return (
    <div className="py-1.5" data-site={r.id}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[13px]">
        {r.reached ? (
          <CircleCheck size={15} className="shrink-0 text-good" />
        ) : (
          <CircleX size={15} className="shrink-0 text-bad" />
        )}
        <span className="w-24 shrink-0 font-medium">{r.name}</span>
        {r.reached ? (
          <span className="tabular-nums text-fg/80">
            {t("rcheck.ms", { ms: r.latency_ms ?? 0 })}
            {r.status !== undefined && r.status !== 200 && <span className="ms-2 text-muted">HTTP {r.status}</span>}
          </span>
        ) : (
          <span className="text-bad">{why}</span>
        )}
        <span className="min-w-0 flex-1 truncate text-[12.5px] text-muted" title={rule}>
          {path && (predicted ? t(r.predicted_unsure ? "rcheck.predictedUnsure" : "rcheck.predicted", { path }) : path)}
          {path && " · "}
          {rule || t("rcheck.noRule", { mode: mode ?? "" })}
        </span>
      </div>
      {r.hint && (
        <div className="ms-[27px] mt-0.5 flex items-start gap-1.5 text-[12px] leading-relaxed text-warn" data-hint={r.hint}>
          <CircleAlert size={13} className="mt-[3px] shrink-0" />
          <span>{r.hint === "differs" ? t("rcheck.hint.differs", { line: r.predicted ?? "" }) : t(`rcheck.hint.${r.hint}`)}</span>
        </div>
      )}
    </div>
  );
}
