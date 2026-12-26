import { changeText } from "../errors";
import { useEffect, useState } from "react";
import { ArrowDown, ArrowRight, ArrowUp, ClipboardPaste, Globe2, Loader2, Power, Rss, Search, Zap } from "lucide-react";
import { api, proxyFailure, type Change, type Explanation, type Traffic } from "../api";
import { goTo, useApp } from "../state";
import { chain, useT } from "../i18n";
import { Spark } from "../components/Spark";
import { speed, bytes } from "../format";
import { Latency, PageHeader, Segmented, Switch, useToast } from "../components/ui";
import { AddSubscriptionDialog, ImportDialog } from "../components/dialogs";

export default function Overview() {
  const { status, refresh, delays, runTest, testing, traffic } = useApp();
  const toast = useToast();
  const { t } = useT();
  const [busy, setBusy] = useState(false);
  const [dialog, setDialog] = useState<"import" | "sub">();
  // On a server's service there is no system proxy: other devices use Linker.
  const [server, setServer] = useState(false);
  useEffect(() => {
    api.appInfo().then((v) => setServer(!!v?.server));
  }, []);
  const [subURL, setSubURL] = useState("");
  if (!status) return null;
  const sp = status.system_proxy;
  // The daemon reports no system proxy where it cannot set one (Linux):
  // say how to use Linker there instead of offering a switch that fails.
  const spUnsupported = status.running && !sp;
  const groups = status.groups ?? [];
  const noNodes = status.nodes === 0;

  const act = async (fn: () => Promise<Change>) => {
    setBusy(true);
    try {
      const ch = await fn();
      toast.ok(changeText(ch, t));
      ch.warnings?.forEach((w) => toast.fail(w));
      const why = proxyFailure(ch);
      if (why) toast.fail(why);
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };
  const modes = (["rule", "global", "direct"] as const).map((m) => ({ value: m, label: t(`ov.mode.${m}`) }));

  return (
    <>
      <PageHeader title={t("nav.diagnostics")} subtitle={status.running ? t("ov.listening", { addr: status.listen }) : t("ov.stopped")} />
      <div className="flex-1 overflow-y-auto px-10 pb-10">
        <div className="grid gap-4 lg:grid-cols-[1.4fr_1fr]">
          {/* Power, mode, speed */}
          <section className="card relative overflow-hidden p-5">
            <div
              className={`pointer-events-none absolute -end-16 -top-16 h-56 w-56 rounded-full blur-3xl transition-colors duration-700 ${
                status.running ? "bg-accent/15" : "bg-fg/5"
              }`}
            />
            <div className="relative flex items-center gap-5">
              <button
                aria-label={status.running ? t("ov.stop") : t("ov.start")}
                title={status.running ? t("ov.stop") : t("ov.start")}
                disabled={busy}
                onClick={() =>
                  act(async () => {
                    if (status.running) {
                      const ch = await api.stop();
                      return { ...ch, summary: t("ov.stopped.toast"), summary_code: undefined };
                    }
                    const ch = await api.start(true);
                    const proxied = !ch.warnings?.some((w) => w.startsWith("system proxy"));
                    // The message already explains a missing system proxy.
                    const warnings = ch.warnings?.filter((w) => !w.startsWith("system proxy"));
                    return { ...ch, warnings, summary: proxied ? t("ov.started") : t("ov.startedNoProxy", { addr: status.listen }), summary_code: undefined };
                  })
                }
                className={`flex h-16 w-16 shrink-0 items-center justify-center rounded-full transition-all duration-300 active:scale-95 ${
                  status.running
                    ? "bg-gradient-to-br from-accent2 to-accent text-bg shadow-[0_10px_28px_-8px_rgb(var(--accent)/0.65)]"
                    : "bg-fg/[0.07] text-muted hover:bg-fg/10 hover:text-fg"
                }`}
              >
                {busy ? <Loader2 className="animate-spin" size={26} /> : <Power size={26} strokeWidth={2.4} />}
              </button>
              <div className="min-w-0 flex-1">
                <div className="text-[20px] font-semibold tracking-tight">{status.running ? t("ov.on") : t("ov.off")}</div>
                <div className="mt-0.5 text-muted">
                  {status.running ? t("ov.summary", { nodes: status.nodes, groups: groups.length }) : t("ov.startHint")}
                </div>
                {status.last_error && <div className="mt-1 text-[12px] text-bad">{status.last_error}</div>}
              </div>
            </div>
            {status.running && traffic && <Speed traffic={traffic} />}
            <div className="relative mt-5 flex flex-wrap items-center justify-between gap-3 border-t border-line pt-4">
              <div className="flex items-center gap-3">
                <span className="label">{t("ov.mode")}</span>
                <Segmented value={status.mode} options={modes} onChange={(m) => act(() => api.setMode(m))} />
                <span className="hidden text-[12px] text-muted xl:inline">{t(`ov.mode.${status.mode}.hint`)}</span>
              </div>
              {server ? (
                <button className="max-w-[300px] text-end text-[12px] leading-snug text-muted hover:text-fg" onClick={() => goTo("devices")} data-server-proxy>
                  {t("ov.server")}
                </button>
              ) : (
                <label className="-mx-2 flex items-center gap-2.5 rounded-lg px-2 py-1" title={spUnsupported ? undefined : t("ov.sysproxy.hint")} data-anchor="sysproxy">
                  <span className="text-[13px]">{t("ov.sysproxy")}</span>
                  {spUnsupported && <span className="max-w-[260px] text-[11.5px] leading-snug text-muted">{t("ov.sysproxyNA", { addr: status.listen })}</span>}
                  <Switch label={t("ov.sysproxy")} on={!!sp?.enabled && status.running} disabled={spUnsupported} onChange={(v) => act(() => api.systemProxy(v))} />
                </label>
              )}
            </div>
          </section>

          <RouteTester />
        </div>

        {noNodes ? (
          <GetStarted onImport={() => setDialog("import")} onSub={() => setDialog("sub")} />
        ) : (
          <>
            <div className="mb-2 mt-6 flex items-center justify-between">
              <h2 className="label">{t("ov.groups")}</h2>
              {status.running && groups.length > 0 && (
                <button className="btn-ghost" onClick={() => runTest(groups.map((g) => g.name)).catch(toast.fail)}>
                  <Zap size={13} /> {t("ov.testAll")}
                </button>
              )}
            </div>
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
              {groups.map((g) => {
                const d = delays[g.name];
                return (
                  <button
                    key={g.name}
                    onClick={() => goTo("policies")}
                    className="card flex items-center gap-3 p-3.5 text-start transition-shadow hover:shadow-[0_0_0_1px_rgb(var(--accent)/0.5)]"
                  >
                    <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-accent/10 text-accent-ink">
                      <Globe2 size={17} />
                    </div>
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span dir="auto" className="truncate font-medium">{g.name}</span>
                        <span className="rounded bg-fg/5 px-1.5 py-px text-[10px] text-muted">{t(
                          g.type === "url-test"
                            ? "group.url-test"
                            : g.type === "fallback"
                              ? "group.fallback"
                              : g.type === "load-balance"
                                ? "group.load-balance"
                                : g.type === "smart"
                                  ? "group.smart"
                                  : "group.select",
                        )}</span>
                      </div>
                      <div className="mt-0.5 flex items-center gap-1 truncate text-[12px] text-muted">
                        <ArrowRight size={11} className="shrink-0" />
                        <span className="truncate">{g.now && g.now !== g.selected ? chain([g.selected, g.now]) : g.selected}</span>
                      </div>
                    </div>
                    {testing.has(g.name) ? <Loader2 size={13} className="animate-spin text-muted" /> : <Latency ms={d?.ms} error={d?.error} code={d?.error_code} />}
                  </button>
                );
              })}
            </div>
          </>
        )}
      </div>
      {dialog === "import" && <ImportDialog onClose={() => setDialog(undefined)} onDone={() => (setDialog(undefined), refresh())} onSubscribe={(u) => (setSubURL(u), setDialog("sub"))} />}
      {dialog === "sub" && <AddSubscriptionDialog initialURL={subURL} onClose={() => (setDialog(undefined), setSubURL(""))} onDone={() => (setDialog(undefined), setSubURL(""), refresh())} />}
    </>
  );
}

function Speed({ traffic }: { traffic: Traffic }) {
  const { t } = useT();
  return (
    <div className="relative mt-5 grid grid-cols-[auto_auto_1fr] items-end gap-6">
      <Stat icon={<ArrowUp size={13} />} tone="text-accent2" label={t("ov.upload")} value={speed(traffic.up_bps)} sub={bytes(traffic.up_total)} />
      <Stat icon={<ArrowDown size={13} />} tone="text-accent" label={t("ov.download")} value={speed(traffic.down_bps)} sub={bytes(traffic.down_total)} />
      <div className="min-w-0">
        <Spark history={traffic.history} />
        <div className="mt-1 text-end text-[11px] text-muted">
          {traffic.connections} {t("ov.connections")}
        </div>
      </div>
    </div>
  );
}

function Stat({ icon, tone, label, value, sub }: { icon: React.ReactNode; tone: string; label: string; value: string; sub: string }) {
  return (
    <div>
      <div className={`flex items-center gap-1 text-[11px] font-medium ${tone}`}>
        {icon}
        {label}
      </div>
      <div className="mt-0.5 font-mono text-[18px] font-semibold tabular-nums tracking-tight">{value}</div>
      <div className="font-mono text-[11px] tabular-nums text-muted">{sub}</div>
    </div>
  );
}

function GetStarted({ onImport, onSub }: { onImport: () => void; onSub: () => void }) {
  const { t } = useT();
  const steps = [
    { n: 1, title: t("start.step1"), body: t("start.step1.body"), action: <button className="btn-primary" onClick={onImport}><ClipboardPaste size={13} /> {t("start.paste")}</button> },
    { n: 2, title: t("start.step2"), body: t("start.step2.body"), action: <button className="btn-ghost" onClick={onSub}><Rss size={13} /> {t("start.sub")}</button> },
    { n: 3, title: t("start.step3"), body: t("start.step3.body") },
  ];
  return (
    <section className="card mt-6 p-5">
      <h2 className="text-[15px] font-semibold">{t("start.title")}</h2>
      <p className="mt-1 text-muted">{t("start.body")}</p>
      <ol className="mt-4 grid gap-3 md:grid-cols-3">
        {steps.map((s) => (
          <li key={s.n} className="flex flex-col rounded-lg border border-line p-4">
            <div className="flex h-6 w-6 items-center justify-center rounded-full bg-accent/10 text-[12px] font-semibold text-accent-ink">{s.n}</div>
            <div className="mt-2 font-medium">{s.title}</div>
            <div className="mt-1 flex-1 text-[12px] text-muted">{s.body}</div>
            {s.action && <div className="mt-3">{s.action}</div>}
          </li>
        ))}
      </ol>
    </section>
  );
}

function RouteTester() {
  const toast = useToast();
  const { t } = useT();
  const [host, setHost] = useState("");
  const [proc, setProc] = useState("");
  const [ex, setEx] = useState<Explanation>();
  const run = async () => {
    if (!host.trim()) return;
    try {
      setEx(await api.explain(host.trim(), proc.trim()));
    } catch (e) {
      toast.fail(e);
    }
  };
  const [before, after] = t("ov.whereHint").split("{cmd}");
  return (
    <section className="card flex flex-col p-5">
      <div className="flex items-center gap-2">
        <Search size={15} className="text-muted" />
        <h2 className="text-[14px] font-semibold">{t("ov.where")}</h2>
      </div>
      <p className="mt-1 text-[12px] text-muted">
        {before}
        <code className="font-mono">linker route explain</code>
        {after}
      </p>
      <form
        className="mt-3 flex gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          run();
        }}
      >
        <input className="field min-w-0 flex-1" placeholder="api.openai.com" value={host} onChange={(e) => setHost(e.target.value)} aria-label="Host" />
        <input className="field w-28" placeholder={t("ov.app")} value={proc} onChange={(e) => setProc(e.target.value)} aria-label={t("ov.app")} />
        <button className="btn-primary" type="submit">
          {t("ov.check")}
        </button>
      </form>
      {ex && (
        <div className="mt-3 rounded-lg bg-fg/[0.03] p-3">
          <div className="flex flex-wrap items-center gap-1.5 text-[13px]">
            {(ex.chain ?? [ex.policy]).map((c, i) => (
              <span key={i} className="flex items-center gap-1.5">
                {i > 0 && <ArrowRight size={12} className="text-muted" />}
                <span className={`rounded-md px-2 py-0.5 font-medium ${i === (ex.chain?.length ?? 1) - 1 ? "bg-accent text-bg" : "bg-fg/[0.06]"}`}>{c}</span>
              </span>
            ))}
          </div>
          <div className="mt-2 font-mono text-[11px] text-muted">{ex.rule ? t("ov.matched", { rule: ex.rule }) : t("ov.modeOnly", { mode: ex.mode })}</div>
          {ex.uncertain && ex.uncertain.length > 0 && <div className="mt-1 text-[11px] text-warn">{t("ov.uncertain", { n: ex.uncertain.length })}</div>}
        </div>
      )}
    </section>
  );
}
