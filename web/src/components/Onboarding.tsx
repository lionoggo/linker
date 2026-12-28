import { useEffect, useRef, useState } from "react";
import { Check, CheckCircle2, ClipboardPaste, Globe2, Loader2, MonitorSmartphone, Repeat, Rss, ShieldCheck, Sparkles, XCircle } from "lucide-react";
import { api, proxyFailure, type Delay, type MigrationCandidate, type SiteResult } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { mainGroup } from "../simple";
import { delayFailure } from "../errors";
import { useToast } from "./ui";
import { AddSubscriptionDialog, ImportDialog, lineName } from "./dialogs";
import { MigrationDialog } from "./MigrationDialog";
import { needsManualHelper } from "./Enhanced";
import { guideStartedCore, markGuideStartedCore, setGuideState, type GuideState } from "../onboarding";

type Step = 1 | 2 | 3;

// Onboarding walks a new person from nothing to online in three steps:
// add lines (migrate from another app first when one is found), check the
// line Linker chose, then turn Linker on. It can be skipped at any time.
export function Onboarding({ onExit }: { onExit: (state: GuideState) => void }) {
  const { status, refresh } = useApp();
  const { t } = useT();
  const toast = useToast();
  const [step, setStep] = useState<Step>(status && status.nodes > 0 ? 2 : 1);
  const [dialog, setDialog] = useState<"import" | "sub" | "migration">();
  const [subURL, setSubURL] = useState("");
  const [found, setFound] = useState<MigrationCandidate[]>([]);
  const [busy, setBusy] = useState(false);
  const [delays, setDelays] = useState<Record<string, Delay>>();
  const [onWith, setOnWith] = useState<"proxy" | "tun">();
  const [checks, setChecks] = useState<SiteResult[]>();
  // Leaving the guide stops a Linker the guide started only for speed
  // tests, if nobody turned it on afterwards.
  const turnedOn = useRef(false);
  const leave = useRef(() => {});
  leave.current = () => {
    if (guideStartedCore() && !turnedOn.current) api.stop().catch(() => undefined);
    markGuideStartedCore(false);
  };
  useEffect(() => {
    // Remember the guide is running, so it stays up once lines arrive.
    setGuideState("active");
    return () => leave.current();
  }, []);

  useEffect(() => {
    api.detectProfiles().then(
      ({ profiles }) => setFound(profiles.filter((p) => p.available)),
      () => setFound([]),
    );
  }, []);
  useEffect(() => {
    if (step === 1 && status && status.nodes > 0) setStep(2);
  }, [step, status]);

  if (!status) return null;
  const group = mainGroup(status);
  const lines = (group?.members ?? []).filter((m) => m !== "DIRECT" && m !== "REJECT");
  const chosen = group?.selected;
  const spUnsupported = status.running && !status.system_proxy;
  const tunBlocked = !status.helper || needsManualHelper(status);
  // "You're online" only once the check has reached at least one site.
  const unreachable = !!checks && checks.length > 0 && checks.every((c) => !c.ok);

  const exit = (state: GuideState) => {
    leave.current();
    onExit(state);
  };
  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    try {
      await fn();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };
  const test = () =>
    run(async () => {
      if (!status.running) {
        await api.start(false);
        markGuideStartedCore(true);
      }
      const r = await api.test({ group: group?.name });
      setDelays(Object.fromEntries(r.results.map((d) => [d.name, d])));
    });
  const turnOn = (how: "proxy" | "tun") =>
    run(async () => {
      if (how === "proxy") {
        if (!status.running) {
          const why = proxyFailure(await api.start(true));
          if (why) throw why;
        } else await api.systemProxy(true);
      } else {
        await api.setTUN(true);
        if (!status.running) await api.start(false);
      }
      turnedOn.current = true;
      markGuideStartedCore(false);
      setOnWith(how);
      setChecks(await api.checkSites().catch(() => []));
    });

  const steps: { n: Step; label: string }[] = [
    { n: 1, label: t("onb.step1") },
    { n: 2, label: t("onb.step2") },
    { n: 3, label: t("onb.step3") },
  ];
  const Card = ({ icon, title, body, onClick, badge, disabled }: { icon: React.ReactNode; title: string; body: string; onClick: () => void; badge?: string; disabled?: boolean }) => (
    <button
      disabled={disabled || busy}
      onClick={onClick}
      className="card flex w-full items-start gap-3.5 p-4 text-start transition-shadow hover:shadow-[0_0_0_1px_rgb(var(--accent2)/0.5)] disabled:opacity-50 disabled:hover:shadow-card"
    >
      <span className="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-soft/30 text-accent">{icon}</span>
      <span className="min-w-0 flex-1">
        <span className="flex flex-wrap items-center gap-2 text-[14px] font-semibold">
          {title}
          {badge && <span className="rounded-full bg-accent px-2 py-px text-[10.5px] font-medium text-bg">{badge}</span>}
        </span>
        <span className="mt-0.5 block text-[12.5px] leading-snug text-muted">{body}</span>
      </span>
    </button>
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
      <div className="drag h-8 shrink-0" />
      <div className="mx-auto w-full max-w-[640px] px-8 pb-10">
        <div className="flex items-center justify-between gap-4">
          <h1 className="text-[22px] font-semibold tracking-tight">{t("onb.title")}</h1>
          <button className="shrink-0 text-[13px] text-muted hover:text-fg hover:underline" onClick={() => exit("skipped")}>
            {t("onb.skip")}
          </button>
        </div>
        <ol className="mt-4 flex items-center gap-2" aria-label={t("onb.title")}>
          {steps.map((s, i) => (
            <li key={s.n} className="flex min-w-0 flex-1 items-center gap-2" aria-current={s.n === step ? "step" : undefined}>
              <span
                className={`flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-[12px] font-semibold ${
                  s.n < step ? "bg-good text-bg" : s.n === step ? "bg-accent text-bg" : "bg-fg/10 text-muted"
                }`}
              >
                {s.n < step ? <Check size={13} strokeWidth={3} /> : s.n}
              </span>
              <span className={`truncate text-[13px] ${s.n === step ? "font-semibold" : "text-muted"}`}>{s.label}</span>
              {i < steps.length - 1 && <span className="h-px min-w-3 flex-1 bg-line" />}
            </li>
          ))}
        </ol>

        {step === 1 && (
          <section className="mt-6 space-y-3">
            <p className="text-[13px] leading-relaxed text-muted">{t("onb.importBody")}</p>
            {found.slice(0, 1).map((p) => (
              <Card
                key={p.id}
                icon={<Repeat size={17} />}
                title={t("onb.migrate", { app: p.software })}
                body={t("onb.migrateBody", { name: p.name, n: p.proxies })}
                badge={t("onb.recommended")}
                onClick={() => setDialog("migration")}
              />
            ))}
            <Card icon={<Rss size={17} />} title={t("home.addSub")} body={t("onb.subBody")} onClick={() => setDialog("sub")} />
            <Card icon={<ClipboardPaste size={17} />} title={t("onb.paste")} body={t("onb.pasteBody")} onClick={() => setDialog("import")} />
          </section>
        )}

        {step === 2 && (
          <section className="mt-6 space-y-3">
            <div className="card p-4">
              <div className="text-[12px] text-muted">{t("onb.chosen")}</div>
              <div className="mt-1 flex items-center gap-2 text-[16px] font-semibold">
                <Sparkles size={16} className="text-accent" />
                {chosen && chosen !== "DIRECT" ? lineName(status, chosen, t("home.auto")) : t("home.noLine")}
                {chosen && delays?.[chosen] && (
                  <span className={`text-[13px] font-medium ${delays[chosen].error ? "text-bad" : "text-good"}`}>
                    {delayFailure(delays[chosen], t)?.label ?? t("net.ms", { ms: delays[chosen].ms ?? 0 })}
                  </span>
                )}
              </div>
              <p className="mt-1 text-[12.5px] leading-snug text-muted">{t("onb.chosenBody")}</p>
            </div>
            {!delays && (
              <div className="card flex flex-wrap items-center gap-3 p-4">
                <p className="min-w-0 flex-1 text-[12.5px] leading-snug text-muted">{status.running ? t("onb.testBody") : t("onb.testStartBody")}</p>
                <button className="btn-primary shrink-0" disabled={busy} onClick={test}>
                  {busy && <Loader2 size={13} className="animate-spin" />} {t("onb.test")}
                </button>
              </div>
            )}
            {delays && (
              <div className="card divide-y divide-line/60" role="list">
                {lines.map((m) => {
                  const d = delays[m];
                  const fail = delayFailure(d, t);
                  const active = m === chosen;
                  return (
                    <button
                      key={m}
                      role="listitem"
                      disabled={busy}
                      onClick={() => group && !active && run(async () => void (await api.select(group.name, m)))}
                      className={`flex w-full items-center gap-3 px-4 py-2.5 text-start text-[13px] ${active ? "bg-soft/20" : "hover:bg-fg/[0.03]"}`}
                    >
                      <span className="min-w-0 flex-1">
                        <span className="block truncate">{lineName(status, m, t("home.auto"))}</span>
                        {/* Why it failed, as on the Lines page. The core's own words can name the server: only in the tooltip, not in a screenshot. */}
                        {fail?.cause && <span className="block break-words text-[12px] text-muted" title={fail.raw} data-line-failure>{fail.cause}</span>}
                      </span>
                      <span className={`shrink-0 tabular-nums ${fail ? "text-bad" : "text-muted"}`}>{fail ? fail.label : d ? t("net.ms", { ms: d.ms ?? 0 }) : "—"}</span>
                      <span className={`flex h-5 w-5 shrink-0 items-center justify-center rounded-full ${active ? "bg-accent text-bg" : ""}`}>{active && <Check size={12} strokeWidth={3} />}</span>
                    </button>
                  );
                })}
              </div>
            )}
            {delays && lines.length > 0 && lines.every((m) => delays[m]?.error) && <p className="text-[12.5px] text-bad">{t("onb.allDown")}</p>}
            <div className="flex justify-between gap-2 pt-1">
              <button className="btn-ghost" onClick={() => setStep(1)}>
                {t("onb.back")}
              </button>
              <button className="btn-primary" disabled={busy || !chosen || chosen === "DIRECT"} onClick={() => setStep(3)}>
                {t("onb.next")}
              </button>
            </div>
          </section>
        )}

        {step === 3 && !onWith && (
          <section className="mt-6 space-y-3">
            <p className="text-[13px] leading-relaxed text-muted">{t("onb.onBody")}</p>
            <Card
              icon={<Globe2 size={17} />}
              title={t("onb.proxy")}
              badge={spUnsupported ? undefined : t("onb.recommended")}
              body={spUnsupported ? t("ov.sysproxyNA", { addr: status.listen }) : t("onb.proxyBody")}
              disabled={spUnsupported}
              onClick={() => turnOn("proxy")}
            />
            <Card
              icon={<MonitorSmartphone size={17} />}
              title={t("onb.tun")}
              body={!status.helper ? t("tun.na") : needsManualHelper(status) ? t("onb.tunManual", { cmd: status.helper_setup?.command ?? "" }) : t("onb.tunBody")}
              disabled={tunBlocked}
              onClick={() => turnOn("tun")}
            />
            <div className="flex justify-between gap-2 pt-1">
              <button className="btn-ghost" onClick={() => setStep(2)}>
                {t("onb.back")}
              </button>
              {spUnsupported && tunBlocked && (
                <button
                  className="btn-primary"
                  onClick={() => {
                    turnedOn.current = true; // they point their apps at it by hand
                    exit("done");
                  }}
                >
                  {t("onb.finishManual")}
                </button>
              )}
            </div>
          </section>
        )}

        {step === 3 && onWith && (
          <section className="mt-6 space-y-3">
            <div className="card flex items-start gap-3 p-4">
              {unreachable ? <XCircle size={22} className="mt-0.5 shrink-0 text-bad" /> : <ShieldCheck size={22} className={`mt-0.5 shrink-0 ${checks ? "text-good" : "text-muted"}`} />}
              <div>
                <div className="text-[16px] font-semibold">{t(!checks ? "onb.turnedOn" : unreachable ? "onb.onButDown" : "onb.online")}</div>
                <p className="mt-0.5 text-[12.5px] text-muted">{t(onWith === "proxy" ? "onb.onlineProxy" : "onb.onlineTun")}</p>
              </div>
            </div>
            <div className="card p-4 text-[13px]">
              <div className="text-[12px] text-muted">{t("onb.check")}</div>
              {!checks ? (
                <div className="mt-2 flex items-center gap-2 text-muted">
                  <Loader2 size={13} className="animate-spin" /> {t("onb.checking")}
                </div>
              ) : checks.length === 0 ? (
                <p className="mt-2 text-muted">{t("onb.checkNone")}</p>
              ) : (
                <ul className="mt-2 space-y-1">
                  {checks.map((c) => (
                    <li key={c.id} className="flex items-center gap-2">
                      {c.ok ? <CheckCircle2 size={14} className="text-good" /> : <XCircle size={14} className="text-bad" />}
                      <span dir="auto" className="min-w-0 flex-1 truncate">{c.name}</span>
                      <span className="shrink-0 tabular-nums text-muted">{c.ok && c.ms !== undefined ? t("net.ms", { ms: c.ms }) : c.ok ? "" : t("q.down")}</span>
                    </li>
                  ))}
                </ul>
              )}
              {unreachable && <p className="mt-2 text-[12.5px] text-bad">{t("onb.checkFailed")}</p>}
            </div>
            <div className="flex justify-end">
              <button className="btn-primary" onClick={() => exit("done")}>
                {t("onb.finish")}
              </button>
            </div>
          </section>
        )}
      </div>
      {dialog === "import" && <ImportDialog onClose={() => setDialog(undefined)} onDone={() => (setDialog(undefined), refresh())} onSubscribe={(u) => (setSubURL(u), setDialog("sub"))} />}
      {dialog === "sub" && <AddSubscriptionDialog initialURL={subURL} onClose={() => (setDialog(undefined), setSubURL(""))} onDone={() => (setDialog(undefined), setSubURL(""), refresh())} />}
      {dialog === "migration" && <MigrationDialog onClose={() => setDialog(undefined)} onDone={() => (setDialog(undefined), refresh())} />}
    </div>
  );
}
