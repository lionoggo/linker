import { useRef, useState, type ReactNode } from "react";
import { Activity, ArrowDown, ArrowUp, ChevronDown, Loader2, Power } from "lucide-react";
import { api, proxyFailure, type Diagnosis } from "../../api";
import { goTo, useApp } from "../../state";
import { useT } from "../../i18n";
import { speed } from "../../format";
import { currentNode } from "../../simple";
import { ago, useToast } from "../../components/ui";
import { reasonText } from "../../errors";
import { Spark } from "../../components/Spark";
import { dismissBypass } from "../bypass";
import { spentPlan, localCause } from "../health";
import { useNodes, useSubscriptions } from "../kit";
import { lastMode } from "../lastMode";
import { Popover } from "../Popover";
import { diagnosisStore, useDiagnosis, useDiagnosisWatch, useHealth } from "../useHealth";
import type { CardProps, HomeCardDef } from "../types";

// Status: whether it works, and when it does not, why and the one thing to
// do about it; the live speed below. The numbers of the network check are
// a click on the headline away.
function Connection({ editing }: CardProps) {
  const { status, refresh, traffic } = useApp();
  const { t } = useT();
  const toast = useToast();
  const health = useHealth();
  const { result: diag, busy: checking } = useDiagnosis();
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState(false);
  const nodes = useNodes();
  const subs = useSubscriptions();
  const title = useRef<HTMLButtonElement>(null);
  useDiagnosisWatch(!!status?.running && !editing);
  if (!status) return null;
  const k = health.kind;
  // A busy port with a free one next to it: one click moves Linker there.
  const issue = status.start_issue;
  const movable = issue?.setting === "listen" || issue?.setting === "socks_listen" || issue?.setting === "http_listen";
  const freeListen = k === "off" && issue?.reason === "port_in_use" && movable ? issue.free_listen : undefined;
  const startError = k === "off" && status.last_error ? reasonText(status.last_error_code, status.last_error_args, status.last_error, t) ?? { text: status.last_error, raw: status.last_error, hint: undefined } : undefined;

  const act = async (f: () => Promise<unknown>) => {
    setBusy(true);
    try {
      await f();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };
  const turnOn = () =>
    act(async () => {
      const ch = await api.start(true);
      if (status.mode === "direct") await api.setMode(lastMode());
      const proxied = !ch.warnings?.some((w) => w.startsWith("system proxy"));
      toast.ok(proxied ? t("home.onToast") : t("ov.startedNoProxy", { addr: status.listen }));
      const why = proxyFailure(ch);
      if (why) toast.fail(why);
    });
  const useFreePort = () =>
    act(async () => {
      if (!freeListen || !issue) return;
      await api.patchSettings({ [issue.setting]: freeListen });
      const why = proxyFailure(await api.start(true));
      toast.ok(t("home.movedPort", { addr: freeListen }));
      if (why) toast.fail(why);
    });
  const resume = () =>
    act(async () => {
      await api.setMode(lastMode());
      toast.ok(t("home.resumedToast"));
    });
  const retest = () => void diagnosisStore.run().catch(toast.fail);

  const cause = (): string | undefined => {
    switch (k) {
      case "down": {
        // A spent plan is a known fact worth saying first; whether it is
        // why the line does not answer is not known.
        const spent = spentPlan(currentNode(status), nodes?.nodes, subs);
        return t(spent ? `home.cause.plan.${spent}` : "home.cause.down");
      }
      case "bypass":
        return t(status.system_proxy?.enabled ? "home.cause.bypassOther" : "home.cause.bypass");
      case "offline":
        return t("home.cause.offline");
      case "slow":
        return t("home.cause.slow");
      case "unsteady":
        return t("home.cause.unsteady");
      case "local": {
        const p = diag!.local;
        return t(`home.cause.local.${localCause(p)}`, { lost: p.lost, n: p.samples });
      }
    }
  };
  const button = (kind: "btn-primary" | "btn-ghost", label: ReactNode, f: () => void, disabled = busy) => (
    <button className={kind} onClick={f} disabled={disabled}>
      {label}
    </button>
  );
  const spin = busy && <Loader2 size={13} className="animate-spin" />;
  const action =
    k === "off" ? (
      <>
        {button("btn-primary", <>{spin || <Power size={13} />} {t("home.turnOn")}</>, turnOn)}
        {freeListen && button("btn-ghost", t("home.useFreePort", { port: freeListen.split(":").pop() ?? freeListen }), useFreePort)}
      </>
    ) : k === "paused" ? (
      button("btn-primary", <>{spin} {t("home.resume")}</>, resume)
    ) : k === "bypass" ? (
      <>
        {button("btn-primary", <>{spin} {t("home.openProxy")}</>, () => act(() => api.systemProxy(true)))}
        <button className="text-[12px] text-muted hover:text-fg hover:underline" onClick={dismissBypass}>
          {t("home.dontRemind")}
        </button>
      </>
    ) : k === "down" ? (
      button("btn-primary", t("home.switchLine"), () => goTo("locations"))
    ) : k === "slow" || k === "unsteady" ? (
      button("btn-ghost", t("home.switchLine"), () => goTo("locations"))
    ) : k === "local" || k === "offline" ? (
      button("btn-ghost", <>{checking && <Loader2 size={13} className="animate-spin" />} {t("net.again")}</>, retest, checking)
    ) : null;

  // No speeds where there is nothing to measure: zeros would read as a fault.
  const speeds = !!status.running && k !== "down" && k !== "offline" && !!traffic;
  const details = !!status.running && k !== "paused" && diag && diag.verdict !== "off" ? diag : undefined;
  const why = cause();

  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0">
          <div className="relative">
            <h2 className={`flex items-center gap-3 text-[24px] font-semibold leading-tight tracking-tight ${k === "bypass" ? "text-warn" : ""}`}>
              <span className={`h-3 w-3 shrink-0 rounded-full ${health.dot}`} aria-hidden />
              <button ref={title} className="flex items-center gap-1 text-left disabled:cursor-default" disabled={!details} aria-expanded={details ? open : undefined} aria-haspopup={details ? "dialog" : undefined} onClick={() => setOpen(!open)}>
                <span data-headline>{health.title}</span>
                {details && <ChevronDown size={14} className={`shrink-0 text-muted ${open ? "rotate-180" : ""}`} aria-hidden />}
              </button>
            </h2>
            {open && details && !editing && (
              <Popover label={t("net.title")} trigger={title} onClose={() => setOpen(false)} className="left-0 w-[260px]">
                <Numbers d={details} checking={checking} onRetest={retest} />
              </Popover>
            )}
          </div>
          {why && <p className="mt-0.5 pl-6 text-[12px] text-muted">{why}</p>}
          {startError && (
            <p className="mt-0.5 pl-6 text-[12px] text-bad" title={startError.raw}>
              {startError.text}
              {startError.hint && !freeListen && <span className="ml-1 text-muted">{startError.hint}</span>}
            </p>
          )}
          {k === "off" && issue?.reason === "port_in_use" && !!issue.holder_pid && (
            <p className="mt-0.5 pl-6 text-[12px] text-muted" data-port-holder>
              {issue.holder_linker ? t("home.portHolderLinker", { pid: issue.holder_pid }) : t("home.portHolder", { name: issue.holder_name || "?", pid: issue.holder_pid })}
            </p>
          )}
        </div>
        {speeds && action && <div className="flex shrink-0 flex-wrap items-center gap-3">{action}</div>}
      </div>
      {speeds ? (
        <>
          <div className="mt-2.5 flex flex-wrap items-baseline gap-x-4">
            {[
              { icon: <ArrowDown size={12} />, label: t("ov.download"), v: traffic.down_bps },
              { icon: <ArrowUp size={12} />, label: t("ov.upload"), v: traffic.up_bps },
            ].map((x) => (
              <div key={x.label} className="flex items-baseline gap-1.5">
                <span className="flex items-center gap-1 text-[11px] text-muted">
                  {x.icon}
                  {x.label}
                </span>
                <span className="font-mono text-[18px] font-semibold tabular-nums">{speed(x.v)}</span>
              </div>
            ))}
          </div>
          {/* The curve takes what height the row leaves. */}
          <div className="mt-2 flex min-h-[40px] flex-1 flex-col [&>svg]:!h-full [&>svg]:min-h-[40px] [&>svg]:flex-1">
            <Spark history={traffic.history ?? []} height={40} id="home-spark" />
          </div>
        </>
      ) : (
        action && <div className="mt-3 flex flex-wrap items-center gap-3 pl-6">{action}</div>
      )}
    </>
  );
}

function Numbers({ d, checking, onRetest }: { d: Diagnosis; checking: boolean; onRetest: () => void }) {
  const { t } = useT();
  const rows = [
    [t("net.localShort"), d.local],
    [t("net.line"), d.line],
  ] as const;
  return (
    <>
      <table className="w-full whitespace-nowrap tabular-nums">
        <thead>
          <tr className="text-muted">
            <th />
            <th className="pl-3 text-right font-normal">{t("home.latency")}</th>
            <th className="pl-3 text-right font-normal">{t("home.jitter")}</th>
            <th className="pl-3 text-right font-normal">{t("home.loss")}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map(
            ([name, p]) =>
              p && (
                <tr key={name}>
                  <th scope="row" className="text-left font-normal">{name}</th>
                  <td className="pl-3 text-right">{p.avg_ms !== undefined ? `${p.avg_ms} ms` : "—"}</td>
                  <td className="pl-3 text-right">{p.jitter_ms !== undefined ? `±${p.jitter_ms}` : "—"}</td>
                  <td className="pl-3 text-right">{p.lost}/{p.samples}</td>
                </tr>
              ),
          )}
        </tbody>
      </table>
      <div className="mt-2 flex items-center justify-between gap-2 text-[11px] text-muted">
        <span>{t("home.checked", { ago: ago(d.checked_at, t) })}</span>
        <button className="flex items-center gap-1 text-accent2 hover:underline disabled:opacity-50" onClick={onRetest} disabled={checking}>
          {checking && <Loader2 size={11} className="animate-spin" />}
          {t("net.again")}
        </button>
      </div>
    </>
  );
}

export const connectionCard: HomeCardDef = {
  id: "connection",
  title: "homecard.connection",
  summary: "homecard.connection.summary",
  icon: Activity,
  sizes: ["full", "twoThirds", "third"],
  frameClass: "px-3.5 py-3",
  Component: Connection,
};
