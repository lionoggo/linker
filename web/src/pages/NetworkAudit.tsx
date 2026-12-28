import { useEffect, useState } from "react";
import { AlertTriangle, CheckCircle2, ChevronRight, Copy, Info, RefreshCw } from "lucide-react";
import { api, type NetworkAuditReport, type NetworkSnapshot } from "../api";
import { chain, dateLocale, isZh, useT } from "../i18n";
import { PageHeader, useToast } from "../components/ui";

const findingKeys = {
  multiple_tunnels: "audit.f.multiple",
  multiple_tunnel_defaults: "audit.f.defaults",
  tailscale_dns_route: "audit.f.tailDNS",
  overlapping_prefix: "audit.f.overlap",
  incomplete: "audit.f.incomplete",
  helper_journal_unavailable: "audit.noJournal",
  candidate_interface_remains: "audit.f.residual",
  incomplete_session: "audit.f.incompleteSession",
  dns_recovery: "audit.f.recovery",
  tailscale_coexistence: "audit.f.tailscale",
} as const;
const statusKeys = { pending: "audit.s.pending", applied: "audit.s.applied", restored: "audit.s.restored", external_change: "audit.s.external", failed: "audit.s.failed" } as const;
const scopeKeys = { global: "audit.scope.global", supplemental: "audit.scope.supplemental", interface: "audit.scope.interface" } as const;

type Route = NetworkSnapshot["routes"][number];
const routeKey = (r: Route) => [r.family, r.destination, r.gateway, r.interface, r.flags].join("|");

// NetworkAudit is a read-only look at who else steers this computer's
// traffic (other VPNs, Tailscale) and what enhanced mode changed. It runs
// when the page opens: it changes nothing.
export default function NetworkAudit() {
  const { t, lang } = useT();
  const toast = useToast();
  const [report, setReport] = useState<NetworkAuditReport>();
  const [targets, setTargets] = useState("");
  const [busy, setBusy] = useState<"scan" | "copy">();
  const [failed, setFailed] = useState(false);
  const list = () => targets.split(/[\s,]+/).filter(Boolean);
  const scan = async () => {
    if (busy) return;
    setBusy("scan");
    try {
      setReport(await api.networkAudit(list(), false));
      setFailed(false);
    } catch (e) {
      setFailed(true);
      toast.fail(e);
    } finally {
      setBusy(undefined);
    }
  };
  // The shared report is fetched again with addresses and names removed.
  const copy = async () => {
    setBusy("copy");
    try {
      const r = await api.networkAudit(list(), true);
      if (!r.redacted) throw new Error(t("audit.copyFailed"));
      const text = JSON.stringify(r, null, 2);
      try {
        await navigator.clipboard.writeText(text);
      } catch {
        // Match the app's selection-copy fallback for restricted WebViews.
        const area = document.createElement("textarea");
        area.value = text;
        area.style.position = "fixed";
        area.style.opacity = "0";
        document.body.appendChild(area);
        try {
          area.select();
          if (!document.execCommand("copy")) throw new Error(t("audit.copyFailed"));
        } finally { area.remove(); }
      }
      toast.ok(t("audit.copied"));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(undefined);
    }
  };
  useEffect(() => {
    scan();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const findings = report?.findings ?? [];
  const warnings = findings.filter((f) => f.severity === "warning");
  const incomplete = failed || !!report?.snapshot.errors?.length;
  const dns = report?.changes?.dns;
  const session = report?.changes?.session;
  const before = new Set((session?.before?.routes ?? []).map(routeKey));
  const active = new Set((session?.active?.routes ?? []).map(routeKey));
  const added = (session?.active?.routes ?? []).filter((r) => !before.has(routeKey(r)));
  const removed = (session?.before?.routes ?? []).filter((r) => !active.has(routeKey(r)));
  const routes = report?.snapshot.routes?.filter((r) => r.interface.startsWith("utun") || r.destination === "default") ?? [];
  const tunnels = (report?.snapshot.interfaces ?? []).filter((i) => i.name.startsWith("utun"));
  const software = report?.known_software?.length ? report.known_software.join(isZh(lang) ? "、" : ", ") : t("audit.unknown");

  return (
    <>
      <PageHeader title={t("audit.title")} subtitle={t("audit.subtitle")}>
        <button className="btn-ghost" disabled={!!busy || !report?.supported} onClick={copy}>
          <Copy size={14} />
          {t("audit.copyReport")}
        </button>
        <button className="btn-ghost" disabled={!!busy} onClick={scan}>
          <RefreshCw size={14} className={busy === "scan" ? "animate-spin" : ""} />
          {t(busy === "scan" ? "audit.scanning" : "audit.rescan")}
        </button>
      </PageHeader>
      <div className="flex-1 space-y-6 overflow-y-auto px-10 pb-10">
        {!report && <div role={failed ? "alert" : undefined} className="card p-6 text-muted">{t(failed ? "audit.failed" : "audit.scanning")}</div>}
        {report && !report.supported && <div className="card p-6 text-muted">{t("audit.unsupported")}</div>}
        {report?.supported && (
          <>
            <section className="card flex items-center gap-4 p-6">
              <div className={`flex h-12 w-12 shrink-0 items-center justify-center rounded-full ${warnings.length || incomplete ? "bg-warn/15 text-warn" : "bg-good/15 text-good"}`}>
                {warnings.length || incomplete ? <AlertTriangle size={22} /> : <CheckCircle2 size={22} />}
              </div>
              <div className="min-w-0">
                <div className="text-[18px] font-semibold">{incomplete ? t("audit.incomplete") : warnings.length ? t("audit.issues", { n: warnings.length }) : t("audit.ok")}</div>
                <div className="mt-1 text-[13px] text-muted">
                  {t("audit.seen", { list: software, time: new Date(report.snapshot.at).toLocaleTimeString(dateLocale(lang)) })}
                </div>
                <div className="mt-0.5 text-[12px] text-muted">{t("audit.boundary")}</div>
              </div>
            </section>

            {findings.length > 0 && (
              <section>
                <div className="label mb-2 px-1">{t("audit.findings")}</div>
                <div className="card">
                  {findings.map((f, i) => (
                    <div key={`${f.id}-${i}`} className="flex gap-3 border-b border-line/60 px-5 py-3.5 last:border-0">
                      {f.severity === "warning" ? <AlertTriangle size={15} className="mt-0.5 shrink-0 text-warn" /> : <Info size={15} className="mt-0.5 shrink-0 text-muted" />}
                      <div className="min-w-0">
                        <div className={f.severity === "warning" ? "font-medium" : ""}>{f.id in findingKeys ? t(findingKeys[f.id as keyof typeof findingKeys]) : f.summary}</div>
                        {!!f.evidence?.length && <div className="selectable mt-1 break-all font-mono text-[12px] text-muted">{f.evidence.join(" · ")}</div>}
                      </div>
                    </div>
                  ))}
                </div>
              </section>
            )}

            <section>
              <div className="label mb-2 px-1">{t("audit.details")}</div>
              <div className="grid gap-4 lg:grid-cols-2">
                <Card title={t("audit.interfaces")} hint={t("audit.attribution")}>
                  {tunnels.map((i) => (
                    <Line key={i.name} left={<span className="font-mono">{i.name}</span>} right={i.owner === "unknown" ? t("audit.unknown") : `${i.owner} · ${t(i.confidence === "inferred" ? "audit.inferred" : "audit.unknown")}`} sub={i.addresses?.join(" · ")} />
                  ))}
                  {tunnels.length === 0 && <div className="py-2 text-muted">{t("audit.noTunnels")}</div>}
                </Card>

                <Card title={t("audit.dns")} hint={`${t("audit.port53")}: ${report.port53?.join(" · ") || t("audit.notVisible")}`}>
                  {(report.snapshot.resolvers ?? []).map((r, i) => (
                    <Line
                      key={i}
                      left={r.domain || t("audit.allDomains")}
                      right={`${r.scope in scopeKeys ? t(scopeKeys[r.scope as keyof typeof scopeKeys]) : r.scope}${r.interface ? " · " + r.interface : ""}`}
                      sub={r.servers?.join(", ") || "—"}
                    />
                  ))}
                  <More label={t("audit.serviceDNS")}>
                    {report.services?.map((s) => (
                      <Line key={s.service} left={s.service} right={s.automatic ? "DHCP" : s.servers.join(", ")} />
                    ))}
                  </More>
                </Card>

                <Card title={t("audit.lookups")} hint={`${t("audit.bypass")}: ${t(report.tailscale_bypass ? "audit.s.on" : "audit.s.off")}`}>
                  {report.lookups?.map((q) => (
                    <Line key={q.target} left={<span className="font-mono">{q.target}</span>} right={<span className="font-mono">{q.interface || q.error}</span>} />
                  ))}
                  <form
                    className="mt-3 flex gap-2"
                    onSubmit={(e) => {
                      e.preventDefault();
                      scan();
                    }}
                  >
                    <input aria-label={t("audit.targets")} className="field min-w-0 flex-1" value={targets} onChange={(e) => setTargets(e.target.value)} placeholder={t("audit.targets")} />
                    <button className="btn-ghost" disabled={!!busy}>
                      {t("audit.lookup")}
                    </button>
                  </form>
                  <More label={`${t("audit.routes")} (${routes.length})`}>
                    {routes.map((r, i) => (
                      <Line key={i} left={<span className="font-mono">{`${r.family ?? ""} ${r.destination}`}</span>} right={<span className="font-mono">{r.interface}</span>} />
                    ))}
                  </More>
                </Card>

                <Card title={t("audit.changes")} hint={t("audit.changeBoundary")}>
                  {!dns && !session && <div className="py-2 text-muted">{t("audit.noJournal")}</div>}
                  {session && (
                    <div className="pb-2 text-[12px] text-muted">
                      {new Date(session.started_at).toLocaleString(dateLocale(lang))} → {session.stopped_at ? new Date(session.stopped_at).toLocaleString(dateLocale(lang)) : t("audit.active")}
                    </div>
                  )}
                  {dns &&
                    Object.entries(dns.services ?? {}).map(([name, e]) => (
                      <Line
                        key={name}
                        left={name}
                        right={<span className={e.status === "failed" ? "text-bad" : ""}>{e.status in statusKeys ? t(statusKeys[e.status as keyof typeof statusKeys]) : e.status}</span>}
                        sub={`${chain([e.before?.join(", ") || "DHCP", e.installed?.join(", ") || "—"])}${e.error ? " · " + e.error : ""}`}
                      />
                    ))}
                  {session?.active && (
                    <More label={`${t("audit.routeChanges")} (+${added.length} / −${removed.length})`}>
                      {added.map((r, i) => (
                        <Line key={`a${i}`} left={<span className="font-mono">+ {r.destination}</span>} right={<span className="font-mono">{r.interface}</span>} />
                      ))}
                      {removed.map((r, i) => (
                        <Line key={`r${i}`} left={<span className="font-mono">− {r.destination}</span>} right={<span className="font-mono">{r.interface}</span>} />
                      ))}
                    </More>
                  )}
                </Card>
              </div>
            </section>

            <More label={t("audit.limits")}>
              <div className="space-y-1 px-1 pb-1 text-[12px] text-muted">
                <p>{t("audit.noCertificate")}</p>
                {(report.limitations ?? []).map((l, i) => (
                  <p key={i}>{l}</p>
                ))}
                {report.snapshot.errors?.map((e, i) => (
                  <p key={`e${i}`} className="text-warn">
                    {e}
                  </p>
                ))}
              </div>
            </More>
          </>
        )}
      </div>
    </>
  );
}

function Card({ title, hint, children }: { title: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="card p-5">
      <div className="font-medium">{title}</div>
      {hint && <div className="mt-0.5 break-all text-[12px] text-muted">{hint}</div>}
      <div className="mt-3">{children}</div>
    </div>
  );
}

function Line({ left, right, sub }: { left: React.ReactNode; right?: React.ReactNode; sub?: string }) {
  return (
    <div className="border-t border-line/60 py-2.5 text-[13px]">
      <div className="flex items-baseline justify-between gap-3">
        <span className="min-w-0 break-all">{left}</span>
        <span className="min-w-0 break-all text-end text-muted">{right}</span>
      </div>
      {sub && <div className="selectable mt-0.5 break-all font-mono text-[12px] text-muted">{sub}</div>}
    </div>
  );
}

function More({ label, children }: { label: string; children: React.ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="mt-2">
      <button type="button" className="flex items-center gap-1 text-[12px] text-muted hover:text-fg" onClick={() => setOpen(!open)}>
        <ChevronRight size={12} className={`transition-transform ${open ? "rotate-90" : ""}`} />
        {label}
      </button>
      {open && <div className="mt-1">{children}</div>}
    </div>
  );
}
