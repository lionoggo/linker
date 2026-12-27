import { RefreshCw, Stethoscope } from "lucide-react";
import type { Probe } from "../../api";
import { useApp } from "../../state";
import { useT } from "../../i18n";
import { currentNode } from "../../simple";
import { goneProbe, lineDown } from "../health";
import { CardHeader } from "../kit";
import { diagnosisStore, useDiagnosis, useDiagnosisWatch } from "../useHealth";
import type { CardProps, HomeCardDef } from "../types";

// NetCheck tells whether slowness comes from this computer's own connection
// (measured without the line: Wi-Fi or cable, router and broadband
// together) or from the node, so people know what to change.
// The check itself is shared with the status card (useHealth.ts).
function NetCheck({ editing }: CardProps) {
  const { status, delays } = useApp();
  const { t } = useT();
  const node = currentNode(status);
  // The network's own DNS server (DHCP) not answering: direct lookups go to
  // public servers meanwhile, said here so it can be traced.
  const dnsDown = status?.running && status.direct_dns?.failing ? status.direct_dns : undefined;
  const { result: d, busy } = useDiagnosis();
  const run = () => void diagnosisStore.run().catch(() => {});
  // Not while the page is being arranged: the card shows the last check.
  useDiagnosisWatch(!!status?.running && !editing);

  // The current line answering nothing at all is not "unstable": say it is
  // down, whether the check found it or the home page's speed test did.
  const gone = !!status?.running && status.mode !== "direct" && lineDown(node, node ? delays[node] : undefined, d);
  const verdict = d && gone && d.verdict !== "offline" ? "lineDown" : d?.verdict;
  const good = verdict === "ok" || verdict === "off";
  const tone = !d ? "text-muted" : good ? "text-good" : verdict === "line" ? "text-warn" : "text-bad";
  const dot = !d ? "bg-fg/20" : good ? "bg-good" : verdict === "line" ? "bg-warn" : "bg-bad";
  const stat = (label: string, p?: Probe, down?: boolean) => {
    if (!p && !down) return null;
    const silent = down || goneProbe(p);
    return (
      <div className="min-w-0" title={t(`net.vb.${verdict ?? "ok"}` as "net.vb.ok")}>
        <div className="flex items-baseline justify-between gap-2">
          <span className="truncate">{label}</span>
          <span className={`shrink-0 tabular-nums ${silent || p?.bad ? "text-bad" : "text-fg"}`}>
            {silent ? t("net.noReply") : p?.avg_ms !== undefined ? t("net.ms", { ms: p.avg_ms }) : t("net.notMeasured")}
          </span>
        </div>
        {p && p.samples > 0 && !silent && p.avg_ms !== undefined && <div className="truncate text-[11px]">{t("net.detail", { j: p.jitter_ms ?? 0, lost: p.lost, n: p.samples })}</div>}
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
      <div className="mt-2.5 flex items-center gap-2 text-[13px] font-semibold">
        <span className={`h-2 w-2 shrink-0 rounded-full ${dot}`} />
        <span className={`truncate ${tone}`}>{d ? t(`net.v.${verdict}` as "net.v.ok") : busy ? t("net.checking") : t("net.short")}</span>
      </div>
      {d ? (
        <div className="mt-1.5 space-y-0.5 text-[11px] text-muted">
          {stat(t("net.localShort"), d.local)}
          {stat(t("net.line"), d.line, verdict === "lineDown")}
        </div>
      ) : (
        <p className="mt-1.5 text-[11px] leading-snug text-muted">{t("net.body")}</p>
      )}
      {dnsDown && (
        <div className="mt-1.5 text-[11px] text-muted" title={t("net.dnsDownHint", { fallback: dnsDown.fallbacks[0] })} data-dns-down>
          <div className="flex items-baseline justify-between gap-2">
            <span className="truncate">{t("net.dns")}</span>
            <span className="shrink-0 text-warn">{t("net.noReply")}</span>
          </div>
          <div className="truncate text-[10px]">{t("net.dnsDown", { servers: dnsDown.fallbacks.join(", ") })}</div>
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
