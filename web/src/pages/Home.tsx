import { useCallback, useEffect, useRef, useState } from "react";
import { PlanBar, urgent } from "../components/SubPlan";
import { ArrowDown, ArrowUp, ChevronRight, ClipboardPaste, FileCode2, Loader2, Power, RefreshCw, Rss, Stethoscope } from "lucide-react";
import { api, type Diagnosis, type Probe } from "../api";
import { goTo, useApp } from "../state";
import { useT } from "../i18n";
import { bytes, speed } from "../format";
import { placeOf, qualityOf } from "../region";
import { autoMember, currentNode, mainGroup } from "../simple";
import { Segmented, usePoll, useToast } from "../components/ui";
import { reasonText } from "../errors";
import { EnhancedSwitch, needsManualHelper } from "../components/Enhanced";
import { Spark } from "../components/Spark";
import { Flag } from "../components/Flag";
import { AddSubscriptionDialog, ImportDialog } from "../components/dialogs";
import { MigrationDialog } from "../components/MigrationDialog";
import { Onboarding } from "../components/Onboarding";
import { setGuideState, showGuide } from "../onboarding";
import { AppIcon } from "./Apps";

export default function Home() {
  const { status, refresh, traffic, delays, regions } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [dialog, setDialog] = useState<"import" | "sub" | "migration">();
  const [subURL, setSubURL] = useState("");
  const [, setGuideTick] = useState(0);
  // A server's service (`linker server install`) has no enhanced mode.
  const [server, setServer] = useState(false);
  useEffect(() => {
    api.appInfo().then((v) => setServer(!!v?.server));
  }, []);
  // The mode to return to after a pause (smart or everything).
  const [lastMode, setLastMode] = useState(() => {
    try {
      return localStorage.getItem("linker.lastMode") === "global" ? "global" : "rule";
    } catch {
      return "rule";
    }
  });
  const liveMode = status?.mode;
  useEffect(() => {
    if (liveMode === "rule" || liveMode === "global") {
      setLastMode(liveMode);
      try {
        localStorage.setItem("linker.lastMode", liveMode);
      } catch {
        /* fine without it */
      }
    }
  }, [liveMode]);
  if (!status) return null;
  const on = status.running;
  const paused = on && status.mode === "direct";
  const active = on && !paused;
  const node = currentNode(status);
  const group = mainGroup(status);
  const isAuto = group && autoMember(status) === group.selected;
  // DIRECT is no line at all: say so instead of naming a place.
  const direct = node === "DIRECT";
  const place = node && !direct ? placeOf(node, lang, regions[node]?.country, regions[node]?.city) : undefined;
  // A busy port with a free one next to it: one click moves Linker there.
  const issue = status.start_issue;
  const movable = issue?.setting === "listen" || issue?.setting === "socks_listen" || issue?.setting === "http_listen";
  const freeListen = !status.running && issue?.reason === "port_in_use" && movable ? issue.free_listen : undefined;
  const useFreePort = async () => {
    if (!freeListen || !issue) return;
    setBusy(true);
    try {
      await api.patchSettings({ [issue.setting]: freeListen });
      await api.start(true);
      toast.ok(t("home.movedPort", { addr: freeListen }));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };
  const startError = !status.running && status.last_error ? reasonText(status.last_error_code, status.last_error_args, status.last_error, t) ?? { text: status.last_error, raw: status.last_error, hint: undefined } : undefined;
  const d = node ? delays[node] : undefined;
  const q = qualityOf(d?.ms, d?.error);

  // The big button pauses and resumes: Linker stays on (its port keeps
  // answering, so apps set to use it keep working), and only stops using
  // locations. Turning Linker off entirely is in the menu bar.
  const toggle = async () => {
    setBusy(true);
    try {
      if (active) {
        await api.setMode("direct");
        toast.ok(t("home.pausedToast"));
      } else if (paused) {
        await api.setMode(lastMode);
        toast.ok(t("home.resumedToast"));
      } else {
        const ch = await api.start(true);
        if (status.mode === "direct") await api.setMode(lastMode);
        const proxied = !ch.warnings?.some((w) => w.startsWith("system proxy"));
        toast.ok(proxied ? t("home.onToast") : t("ov.startedNoProxy", { addr: status.listen }));
      }
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };

  const setMode = async (m: string) => {
    try {
      await api.setMode(m);
      refresh();
    } catch (e) {
      toast.fail(e);
    }
  };

  if (showGuide(status)) {
    return (
      <Onboarding
        onExit={(state) => {
          setGuideState(state);
          setGuideTick((n) => n + 1);
        }}
      />
    );
  }

  if (status.nodes === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center px-10 pb-16 text-center">
        <div className="drag absolute inset-x-0 top-0 h-10" />
        <div className="flex h-20 w-20 items-center justify-center rounded-full bg-soft/30 text-accent">
          <Power size={34} strokeWidth={2.2} />
        </div>
        <h1 className="mt-6 text-[26px] font-semibold tracking-tight">{t("home.welcome")}</h1>
        <p className="mt-2 max-w-md text-[14px] leading-relaxed text-muted">{t("home.welcomeBody")}</p>
        <div className="mt-8 flex gap-3">
          <button className="btn-primary h-10 px-5 text-[14px]" onClick={() => setDialog("import")}>
            <ClipboardPaste size={15} /> {t("home.pasteLink")}
          </button>
          <button className="btn-ghost h-10 px-5 text-[14px]" onClick={() => setDialog("sub")}>
            <Rss size={15} /> {t("home.addSub")}
          </button>
        </div>
        <button className="mt-3 inline-flex items-center gap-1.5 text-[13px] text-accent2 hover:underline" onClick={() => setDialog("import")}>
          <FileCode2 size={14} /> {t("home.importClash")}
        </button>
        <p className="mt-6 text-[12px] text-muted">{t("home.welcomeHint")}</p>
        <button className="mt-4 text-[13px] text-accent2 hover:underline" onClick={() => setDialog("migration")}>{t("migration.entry")}</button>
        {dialog === "import" && <ImportDialog onClose={() => setDialog(undefined)} onDone={() => (setDialog(undefined), refresh())} onSubscribe={(u) => (setSubURL(u), setDialog("sub"))} />}
        {dialog === "sub" && <AddSubscriptionDialog initialURL={subURL} onClose={() => (setDialog(undefined), setSubURL(""))} onDone={() => (setDialog(undefined), setSubURL(""), refresh())} />}
        {dialog === "migration" && <MigrationDialog onClose={() => setDialog(undefined)} onDone={() => {setDialog(undefined);refresh();}} />}
      </div>
    );
  }

  const qualityText = { great: t("q.great"), ok: t("q.ok"), slow: t("q.slow"), down: t("q.down"), unknown: t("q.unknown") }[q];
  const qualityTone = { great: "text-good", ok: "text-warn", slow: "text-bad", down: "text-bad", unknown: "text-muted" }[q];
  const modes = [
    { value: "rule", label: t("home.mode.smart"), body: t("home.mode.smartBody") },
    { value: "global", label: t("home.mode.allShort"), body: t("home.mode.allBody") },
    { value: "direct", label: t("home.mode.pause"), body: t("home.mode.pauseBody") },
  ];
  const mode = modes.find((m) => m.value === status.mode) ?? modes[0];

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <div className="drag h-8 shrink-0" />
      <div className="mx-auto flex min-h-0 w-full max-w-[1040px] flex-1 flex-col gap-3.5 px-8 pb-6">
        {/* Connection and live traffic */}
        <section className="card shrink-0 px-5 pb-3 pt-5">
          <div className="flex items-center gap-5">
            <div className="min-w-0 flex-1">
              <h1 className="flex items-center gap-3 text-[22px] font-semibold tracking-tight">
                <span className="relative flex h-2.5 w-2.5 shrink-0" aria-hidden>
                  {active && <span className="absolute inset-0 animate-ping rounded-full bg-good/40" />}
                  <span className={`relative h-2.5 w-2.5 rounded-full ${active ? "bg-good" : paused ? "bg-warn" : "bg-fg/25"}`} />
                </span>
                {paused ? t("home.paused") : on ? t("home.connected") : t("home.notConnected")}
                {!on && (
                  <button className="btn-primary h-8 px-3.5 text-[13px] font-medium tracking-normal" onClick={toggle} disabled={busy}>
                    {busy ? <Loader2 size={13} className="animate-spin" /> : <Power size={13} />} {t("home.turnOn")}
                  </button>
                )}
              </h1>
              <p className="mt-0.5 flex items-center gap-1.5 text-[13px] text-muted">
                {active && place && <Flag code={place.code} size={15} />}
                <span className="truncate">
                  {paused
                    ? t("home.pausedBodyMode")
                    : on
                    ? direct
                      ? t("home.usingDirect")
                      : place
                      ? t("home.using", { place: isAuto ? t("home.autoPlace", { place: place.place }) : place.place })
                      : t("home.usingUnknown")
                    : startError
                    ? ""
                    : t("home.tapToConnect")}
                </span>
                {active && !direct && <span className={`shrink-0 font-medium ${qualityTone}`}>· {qualityText}{d?.ms ? ` ${d.ms} ms` : ""}</span>}
                {active && (direct || q === "down") && (
                  <button className="shrink-0 font-medium text-accent2 hover:underline" onClick={() => goTo("locations")}>
                    · {t(direct ? "home.pickLine" : "home.switchLine")}
                  </button>
                )}
                {!on && startError && (
                  <span className="min-w-0 text-bad" title={startError.raw}>
                    {startError.text}
                    {startError.hint && !freeListen && <span className="ml-1 text-muted">{startError.hint}</span>}
                  </span>
                )}
                {!on && freeListen && (
                  <button className="btn-ghost ml-1 h-7 shrink-0 px-2.5 text-[12px]" disabled={busy} onClick={useFreePort}>
                    {t("home.useFreePort", { port: freeListen.split(":").pop() ?? freeListen })}
                  </button>
                )}
              </p>
            </div>
            <div className="flex shrink-0 gap-6">
              {[
                { icon: <ArrowUp size={12} />, label: t("ov.upload"), v: traffic?.up_bps, total: traffic?.up_total },
                { icon: <ArrowDown size={12} />, label: t("ov.download"), v: traffic?.down_bps, total: traffic?.down_total },
              ].map((x) => (
                <div key={x.label} className="text-right">
                  <div className="flex items-center justify-end gap-1 text-[11px] text-muted">
                    {x.icon} {x.label}
                  </div>
                  <div className="font-mono text-[18px] font-semibold tabular-nums">{on && traffic ? speed(x.v ?? 0) : "—"}</div>
                  <div className="font-mono text-[10.5px] tabular-nums text-muted">{traffic ? bytes(x.total ?? 0) : ""}</div>
                </div>
              ))}
            </div>
          </div>
          <div className="mt-3">
            <Spark history={on ? traffic?.history ?? [] : []} height={56} id="home-spark" />
            <div className="flex items-center justify-end gap-3 text-[10.5px] text-muted">
              {on && traffic ? <span>{t("home.conns", { n: traffic.connections })}</span> : null}
              <button className="flex items-center text-accent2 hover:underline" onClick={() => goTo("stats")}>
                {t("home.usage")} <ChevronRight size={12} />
              </button>
            </div>
          </div>
        </section>

        {/* Location, mode, network check */}
        <div className="grid shrink-0 grid-cols-3 gap-3.5">
          <button onClick={() => goTo("locations")} className="card flex flex-col p-4 text-left transition-shadow hover:shadow-[0_0_0_1px_rgb(var(--accent2)/0.5)]">
            <div className="flex items-center justify-between text-[12px] text-muted">
              {t("home.location")}
              <span className="flex items-center text-accent2">
                {t("home.change")} <ChevronRight size={14} />
              </span>
            </div>
            <div className="mt-2.5 flex items-center gap-3">
              <Flag code={place?.code} size={30} />
              <div className="min-w-0">
                <div className="truncate text-[15px] font-semibold">{direct ? t("home.noLine") : isAuto ? t("home.auto") : place?.place ?? "—"}</div>
                <div className="truncate text-[11.5px] text-muted">{direct ? t("home.noLineHint") : (node && status.nicknames?.[node]) || place?.label}</div>
              </div>
            </div>
          </button>
          <div className="card p-4">
            <div className="text-[12px] text-muted">{t("home.how")}</div>
            <div className="mt-2.5 max-w-full overflow-hidden">
              <Segmented compact value={mode.value} options={modes} onChange={setMode} />
            </div>
            <p className="mt-2 text-[11.5px] leading-snug text-muted">{mode.body}</p>
            {status.network_policy && (
              <button className="mt-1 text-left text-[11.5px] leading-snug text-accent2 hover:underline" onClick={() => goTo("settings")}>
                {t("home.byNetwork", { name: status.network_policy })}
              </button>
            )}
            {!server && status.helper !== "" && status.helper !== undefined && (
              <div className="mt-2.5 flex items-center justify-between gap-3 border-t border-line/70 pt-2.5" title={t(status.helper_setup ? "tun.hintManual" : "tun.hint")}>
                <div className="min-w-0">
                  <div className="text-[12.5px] font-medium">{t("tun.title")}</div>
                  {needsManualHelper(status) ? (
                    <button className="block max-w-full text-left text-[11px] leading-snug text-accent2 hover:underline" onClick={() => goTo("settings")}>
                      {t("tun.manualShort")}
                    </button>
                  ) : (
                    <div className="truncate text-[11px] text-muted">{t("tun.short")}</div>
                  )}
                </div>
                <EnhancedSwitch />
              </div>
            )}
          </div>
          <NetCheck on={on} lineDown={active && !direct && q === "down"} />
        </div>

        <Stats />

        {/* Fills the rest of the window: as many rows as fit, no scrolling. */}
        <div className="grid min-h-0 flex-1 grid-cols-2 gap-3.5">
          <Fastest />
          <OnlineApps />
        </div>
      </div>
    </div>
  );
}

// useFit counts how many rows of rowHeight fit in the element.
function useFit(rowHeight: number) {
  const ref = useRef<HTMLDivElement>(null);
  const [n, setN] = useState(4);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setN(Math.max(1, Math.floor(el.clientHeight / rowHeight))));
    ro.observe(el);
    return () => ro.disconnect();
  }, [rowHeight]);
  return [ref, n] as const;
}

// Fastest: the quickest lines right now. Display only: switching lives on
// the Locations page, so a stray click here cannot change the line.
function Fastest() {
  const { status, delays, regions } = useApp();
  const { t, lang } = useT();
  const [ref, fit] = useFit(42);
  const group = mainGroup(status);
  const lines = (group?.members ?? [])
    .filter((m) => delays[m]?.ms && !delays[m]?.error)
    .sort((a, b) => (delays[a]?.ms ?? 0) - (delays[b]?.ms ?? 0))
    .slice(0, fit);
  return (
    <section className="card flex min-h-0 flex-col p-4">
      <div className="flex items-center justify-between text-[12px] text-muted">
        {t("home.fastest")}
        <button className="flex items-center text-accent2 hover:underline" onClick={() => goTo("locations")}>
          {t("home.all")} <ChevronRight size={14} />
        </button>
      </div>
      <div ref={ref} className="mt-2 min-h-0 flex-1 overflow-hidden">
        {lines.length === 0 && <p className="pt-2 text-[12px] text-muted">{t("home.fastestEmpty")}</p>}
        {lines.map((m) => {
          const p = placeOf(m, lang, regions[m]?.country, regions[m]?.city);
          const active = group?.selected === m;
          return (
            <div key={m} className={`flex h-[42px] w-full items-center gap-3 rounded-lg px-2 ${active ? "bg-soft/20" : ""}`}>
              <Flag code={p.code} size={18} />
              <span className="min-w-0 flex-1 truncate text-[13px]">{status?.nicknames?.[m] || p.label}</span>
              <span className="shrink-0 text-[11.5px] text-muted">{p.place}</span>
              <span className="w-14 shrink-0 text-right font-mono text-[12px] tabular-nums">{delays[m]?.ms} ms</span>
            </div>
          );
        })}
      </div>
    </section>
  );
}

// OnlineApps: apps using the network now and where they go.
function OnlineApps() {
  const { regions } = useApp();
  const { t, lang } = useT();
  const [ref, fit] = useFit(42);
  const apps = (usePoll(api.apps, 5000).data?.apps ?? [])
    .filter((a) => !a.background)
    .sort((a, b) => Date.parse(b.last_seen) - Date.parse(a.last_seen))
    .slice(0, fit);
  return (
    <section className="card flex min-h-0 flex-col p-4">
      <div className="flex items-center justify-between text-[12px] text-muted">
        {t("home.onlineApps")}
        <button className="flex items-center text-accent2 hover:underline" onClick={() => goTo("apps")}>
          {t("home.all")} <ChevronRight size={14} />
        </button>
      </div>
      <div ref={ref} className="mt-2 min-h-0 flex-1 overflow-hidden">
        {apps.length === 0 && <p className="pt-2 text-[12px] text-muted">{t("apps.emptyOn")}</p>}
        {apps.map((a) => {
          const p = a.via && a.via !== "DIRECT" ? placeOf(a.via, lang, regions[a.via]?.country, regions[a.via]?.city) : undefined;
          return (
            <div key={a.path} className="flex h-[42px] items-center gap-3 px-2">
              <AppIcon app={a} size={24} />
              <span className="min-w-0 flex-1 truncate text-[13px]">{a.name}</span>
              <span className="flex shrink-0 items-center gap-1.5 text-[11.5px] text-muted">
                {p ? <Flag code={p.code} size={14} /> : null}
                {p ? p.place : a.via ? t("apps.viaDirect") : ""}
              </span>
            </div>
          );
        })}
      </div>
    </section>
  );
}

// Stats: subscriptions, nodes, countries and apps at a glance.
function Stats() {
  const { status, regions } = useApp();
  const { t, lang } = useT();
  const subs = usePoll(api.subscriptions, 30000).data;
  const plan = urgent(subs);
  const apps = usePoll(api.apps, 10000).data?.apps.filter((a) => !a.background);
  const group = mainGroup(status);
  const nodes = (group?.members ?? []).filter((m) => m !== "DIRECT" && m !== "REJECT" && !status?.groups?.some((g) => g.name === m));
  const counts = new Map<string, number>();
  let unknown = 0;
  let dead = 0;
  for (const n of nodes) {
    const c = regions[n]?.country?.toUpperCase();
    if (c) counts.set(c, (counts.get(c) ?? 0) + 1);
    else if (regions[n]?.error) dead++;
    else unknown++;
  }
  const countries = [...counts.entries()].sort((a, b) => b[1] - a[1]);
  const tiles = [
    { label: t("home.stat.subs", { n: subs?.length ?? "—" }), value: subs?.length ?? "—", page: "locations:nodes" },
    { label: t("home.stat.nodes", { n: status?.nodes ?? nodes.length }), value: status?.nodes ?? nodes.length, page: "locations" },
    { label: t("home.stat.countries", { n: countries.length }), value: countries.length, page: "locations" },
    { label: t("home.stat.apps", { n: apps?.length ?? "—" }), value: apps?.length ?? "—", page: "apps" },
  ];
  const shown = countries.slice(0, 8);
  return (
    <section className="card shrink-0 p-4">
      <div className="grid grid-cols-4 gap-3">
        {tiles.map((x) => (
          <button key={x.label} onClick={() => goTo(x.page)} className="flex items-baseline gap-2 rounded-lg bg-fg/[0.035] px-3.5 py-2.5 text-left transition-colors hover:bg-fg/[0.06]">
            <span className="font-mono text-[20px] font-semibold tabular-nums">{x.value}</span>
            <span className="truncate text-[12px] text-muted">{x.label}</span>
          </button>
        ))}
      </div>
      {plan?.usage && (
        <button onClick={() => goTo("locations:nodes")} className="mt-3 block w-full rounded-lg px-1 text-left transition-colors hover:bg-fg/[0.03]" title={plan.name}>
          <div className="text-[12px] text-muted">{t("plan.of", { name: plan.name })}</div>
          <PlanBar usage={plan.usage} compact />
        </button>
      )}
      {countries.length > 0 && (
        <div className="mt-3 flex flex-wrap items-center gap-1.5 overflow-hidden" style={{ maxHeight: 30 }}>
          {shown.map(([code, n]) => (
            <button
              key={code}
              onClick={() => goTo("locations")}
              className="flex items-center gap-1.5 rounded-full bg-fg/[0.04] py-1 pl-2 pr-2.5 text-[12px] transition-colors hover:bg-fg/[0.07]"
            >
              <Flag code={code} size={14} />
              <span>{placeOf(code, lang, code).place}</span>
              <span className="tabular-nums text-muted">{n}</span>
            </button>
          ))}
          {countries.length > shown.length && <span className="px-1 text-[12px] text-muted">+{countries.length - shown.length}</span>}
          {dead > 0 && (
            <button className="px-1 text-[12px] text-muted hover:text-fg" onClick={() => goTo("locations")}>
              {t("home.stat.dead", { n: dead })}
            </button>
          )}
          {unknown > 0 && <span className="px-1 text-[12px] text-muted">{t("home.stat.unknown", { n: unknown })}</span>}
        </div>
      )}
    </section>
  );
}

// The last check survives leaving the page.
let lastCheck: Diagnosis | undefined;

// NetCheck tells whether slowness comes from this computer's own network
// (Wi-Fi, mobile data) or from the node, so people know what to change.
function NetCheck({ on, lineDown }: { on: boolean; lineDown?: boolean }) {
  const { t } = useT();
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
  useEffect(() => {
    if (!on) return;
    const stale = !lastCheck || Date.now() - Date.parse(lastCheck.checked_at) > 60_000;
    if (stale) run();
    const id = setInterval(() => document.visibilityState !== "hidden" && run(), 90_000);
    return () => clearInterval(id);
  }, [on, run]);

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
    <section className="card flex flex-col p-4">
      <div className="flex items-center justify-between text-[12px] text-muted">
        <span className="flex items-center gap-1.5">
          <Stethoscope size={13} /> {t("net.title")}
        </span>
        <button className="flex items-center gap-1 text-accent2 hover:underline disabled:opacity-50" onClick={run} disabled={busy}>
          <RefreshCw size={11} className={busy ? "animate-spin" : ""} /> {t("net.again")}
        </button>
      </div>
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
    </section>
  );
}
