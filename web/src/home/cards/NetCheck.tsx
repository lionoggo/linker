import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Stethoscope } from "lucide-react";
import { api, type Diagnosis, type Probe } from "../../api";
import { useApp } from "../../state";
import { useT } from "../../i18n";
import { qualityOf } from "../../region";
import { currentNode } from "../../simple";
import { CardHeader } from "../kit";
import type { CardProps, HomeCardDef } from "../types";

// The last check survives leaving the page.
let lastCheck: Diagnosis | undefined;

// NetCheck tells whether slowness comes from this computer's own network
// (Wi-Fi, mobile data) or from the node, so people know what to change.
function NetCheck({ editing }: CardProps) {
  const { status, delays } = useApp();
  const { t } = useT();
  const on = !!status?.running;
  const node = currentNode(status);
  const d0 = node ? delays[node] : undefined;
  const lineDown = on && status?.mode !== "direct" && node !== "DIRECT" && qualityOf(d0?.ms, d0?.error) === "down";
  // The network's own DNS server (DHCP) not answering: direct lookups go to
  // public servers meanwhile, said here so it can be traced.
  const dnsDown = on && status?.direct_dns?.failing ? status.direct_dns : undefined;
  const [d, setD] = useState<Diagnosis | undefined>(lastCheck);
  const [busy, setBusy] = useState(false);
  const run = useCallback(async () => {
    setBusy(true);
    try {
      lastCheck = await api.diagnose();
      setD(lastCheck);
    } catch {
      /* the next run will try again */
    } finally {
      setBusy(false);
    }
  }, []);
  // Not while the page is being arranged: the card shows the last check.
  useEffect(() => {
    if (!on || editing) return;
    const stale = !lastCheck || Date.now() - Date.parse(lastCheck.checked_at) > 60_000;
    if (stale) run();
    const id = setInterval(() => document.visibilityState !== "hidden" && run(), 90_000);
    return () => clearInterval(id);
  }, [on, editing, run]);

  // The current line answering nothing at all is not "unstable": say it is
  // down, whether the check found it or the home page's speed test did.
  const lineGone = !!d?.line && d.line.samples > 0 && d.line.lost >= d.line.samples;
  const verdict = d && (lineDown || lineGone) && d.verdict !== "offline" ? "lineDown" : d?.verdict;
  const good = verdict === "ok" || verdict === "off";
  const tone = !d ? "text-muted" : good ? "text-good" : verdict === "line" ? "text-warn" : "text-bad";
  const dot = !d ? "bg-fg/20" : good ? "bg-good" : verdict === "line" ? "bg-warn" : "bg-bad";
  const stat = (label: string, p?: Probe, down?: boolean) => {
    if (!p && !down) return null;
    const gone = down || (!!p && p.samples > 0 && p.lost >= p.samples);
    return (
      <div className="min-w-0" title={t(`net.vb.${verdict ?? "ok"}` as "net.vb.ok")}>
        <div className="flex items-baseline justify-between gap-2">
          <span className="truncate">{label}</span>
          <span className={`shrink-0 tabular-nums ${gone || p?.bad ? "text-bad" : "text-fg"}`}>
            {gone ? t("net.noReply") : p?.avg_ms !== undefined ? t("net.ms", { ms: p.avg_ms }) : t("net.notMeasured")}
          </span>
        </div>
        {p && p.samples > 0 && !gone && p.avg_ms !== undefined && <div className="truncate text-[10.5px]">{t("net.detail", { j: p.jitter_ms ?? 0, lost: p.lost, n: p.samples })}</div>}
      </div>
    );
  };
  return (
    <>
      <CardHeader
        icon={<Stethoscope size={13} />}
        action={
          <>
            <RefreshCw size={11} className={busy ? "animate-spin" : ""} /> {t("net.again")}
          </>
        }
        onAction={run}
        disabled={busy}
      >
        {t("net.title")}
      </CardHeader>
      <div className="mt-2.5 flex items-center gap-2 text-[14px] font-semibold">
        <span className={`h-2 w-2 shrink-0 rounded-full ${dot}`} />
        <span className={`truncate ${tone}`}>{d ? t(`net.v.${verdict}` as "net.v.ok") : busy ? t("net.checking") : t("net.short")}</span>
      </div>
      {d ? (
        <div className="mt-1.5 space-y-0.5 text-[11.5px] text-muted">
          {stat(t("net.localShort"), d.local)}
          {stat(t("net.line"), d.line, verdict === "lineDown")}
        </div>
      ) : (
        <p className="mt-1.5 text-[11.5px] leading-snug text-muted">{t("net.body")}</p>
      )}
      {dnsDown && (
        <div className="mt-1.5 text-[11.5px] text-muted" title={t("net.dnsDownHint", { fallback: dnsDown.fallbacks[0] })} data-dns-down>
          <div className="flex items-baseline justify-between gap-2">
            <span className="truncate">{t("net.dns")}</span>
            <span className="shrink-0 text-warn">{t("net.noReply")}</span>
          </div>
          <div className="truncate text-[10.5px]">{t("net.dnsDown", { servers: dnsDown.fallbacks.join(", ") })}</div>
        </div>
      )}
    </>
  );
}

export const netCheckCard: HomeCardDef = {
  id: "netcheck",
  title: "homecard.netcheck",
  summary: "homecard.netcheck.summary",
  icon: Stethoscope,
  sizes: ["third", "twoThirds", "full"],
  Component: NetCheck,
};
