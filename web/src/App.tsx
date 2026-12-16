import { useNotificationToasts } from "./notifications";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  Activity,
  Archive,
  AppWindow,
  MonitorSmartphone,
  Bot,
  ChevronRight,
  FileCode2,
  Globe2,
  House,
  ListOrdered,
  Network,
  Radio,
  BarChart3,
  ScrollText,
  Signpost,
  Settings as Gear,
  Loader2,
} from "lucide-react";
import { useApp } from "./state";
import { api } from "./api";
import { QuickLinkConfirm } from "./components/QuickLinkConfirm";
import { useT } from "./i18n";
import { PageBoundary } from "./components/PageBoundary";
import { LogoMark } from "./components/LogoMark";
import { ReleaseNotesDialog, UpdateNotice } from "./components/Update";
import { speed } from "./format";
import Home from "./pages/Home";
import Locations, { TAB_KEY, type LinesTab } from "./pages/Locations";
import Apps from "./pages/Apps";
import Sites from "./pages/Sites";
import Devices from "./pages/Devices";
import NetworkAudit from "./pages/NetworkAudit";
import Overview from "./pages/Overview";
import Requests from "./pages/Requests";
import Logs from "./pages/Logs";
import Stats from "./pages/Stats";
import Rules from "./pages/Rules";
import Agents from "./pages/Agents";
import Profile from "./pages/Profile";
import Backups from "./pages/Backups";
import Settings from "./pages/Settings";

// Everyday pages first; what only experts and agents need sits in Advanced.
const main = [
  { id: "home", label: "nav.home", icon: House, el: Home },
  { id: "locations", label: "nav.locations", icon: Globe2, el: Locations },
  { id: "apps", label: "nav.apps", icon: AppWindow, el: Apps },
  { id: "devices", label: "nav.devices", icon: MonitorSmartphone, el: Devices },
  { id: "sites", label: "nav.sites", icon: Signpost, el: Sites },
  { id: "agents", label: "nav.ai", icon: Bot, el: Agents },
  { id: "settings", label: "nav.settings", icon: Gear, el: Settings },
] as const;
const advanced = [
  { id: "requests", label: "nav.requests", icon: Radio, el: Requests },
  { id: "stats", label: "nav.stats", icon: BarChart3, el: Stats },
  { id: "rules", label: "nav.rules", icon: ListOrdered, el: Rules },
  { id: "logs", label: "nav.logs", icon: ScrollText, el: Logs },
  { id: "overview", label: "nav.diagnostics", icon: Activity, el: Overview },
  { id: "backups", label: "backup.title", icon: Archive, el: Backups },
  { id: "profile", label: "nav.profile", icon: FileCode2, el: Profile },
  { id: "audit", label: "audit.title", icon: Network, el: NetworkAudit },
] as const;
const pages = [...main, ...advanced];

// Advanced pages in small labelled groups, so the expanded list reads as
// two short sections rather than one long column. (Subscriptions and
// Policy groups are tabs of the Lines page now; Rules joined the
// configuration pages.)
const advancedGroups = [
  { label: "nav.groupMonitor", ids: ["requests", "stats", "logs", "overview", "audit"] },
  { label: "nav.groupConfig", ids: ["rules", "backups", "profile"] },
] as const;

// Pages that became tabs of the Lines page: their old addresses (a
// bookmark, goTo from elsewhere) open the tab.
const moved: Record<string, LinesTab> = { subscriptions: "nodes", policies: "groups" };
function openMoved(id: string): string {
  const [page, sub] = id.split(":");
  const tab = moved[id] ?? (page === "locations" && (sub === "nodes" || sub === "groups") ? sub : undefined);
  if (!tab) return id;
  try {
    localStorage.setItem(TAB_KEY, tab);
  } catch {
    // storage unavailable
  }
  window.dispatchEvent(new CustomEvent("linker-lines-tab", { detail: tab }));
  return "locations";
}

export type PageId = (typeof pages)[number]["id"];

function initialPage(): PageId {
  const h = openMoved(location.hash.slice(1)) as PageId;
  return pages.some((p) => p.id === h) ? h : "home";
}

function stored(key: string, def: boolean) {
  try {
    const v = localStorage.getItem(key);
    return v === null ? def : v === "1";
  } catch {
    return def;
  }
}

export default function App() {
  const [page, setPage] = useState<PageId>(initialPage);
  const [showAdvanced, setShowAdvanced] = useState(() => stored("linker.advanced", false) || advanced.some((p) => p.id === initialPage()));
  const { status, offline, traffic } = useApp();
  const { t } = useT();
  useNotificationToasts();
  // Pages this platform does not offer (status.features): their entries
  // are hidden. An older daemon that does not say keeps them.
  const offered = (id: PageId) => !(id === "audit" && status?.features && !status.features.network_audit);
  useEffect(() => {
    if (!offered(page)) setPage("home");
  }, [page, status?.features?.network_audit]); // eslint-disable-line react-hooks/exhaustive-deps
  const navigation = useRef<HTMLDivElement>(null);
  const activeItem = useRef<HTMLButtonElement>(null);
  const [selection, setSelection] = useState<{ top: number; height: number } | null>(null);
  useLayoutEffect(() => {
    const container = navigation.current;
    if (!container) return;
    const measure = () => {
      const button = activeItem.current;
      if (!button) {
        setSelection(null);
        return;
      }
      const bounds = button.getBoundingClientRect();
      const top = bounds.top - container.getBoundingClientRect().top;
      setSelection((previous) => previous?.top === top && previous.height === bounds.height
        ? previous : { top, height: bounds.height });
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(container);
    return () => observer.disconnect();
  }, [page, showAdvanced, t]);
  useEffect(() => {
    history.replaceState(null, "", `#${page}`);
    const go = (e: Event) => {
      // "whats-new" (an update notification) opens the release notes over
      // Settings.
      if ((e as CustomEvent<string>).detail === "whats-new") {
        setPage("settings");
        window.dispatchEvent(new CustomEvent("linker-whats-new"));
        return;
      }
      // Going to the Lines page from elsewhere (Change line, the tray)
      // opens its Nodes tab: picking a line is what it is for.
      const detail = (e as CustomEvent<string>).detail;
      const id = openMoved(detail === "locations" ? "locations:nodes" : detail) as PageId;
      if (advanced.some((p) => p.id === id)) setShowAdvanced(true);
      setPage(id);
    };
    // ⌘1…⌘5 (Ctrl on Windows) switch the main pages.
    const key = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return;
      const i = Number(e.key) - 1;
      if (i >= 0 && i < main.length) {
        e.preventDefault();
        setPage(main[i].id);
      }
    };
    window.addEventListener("linker-go", go);
    window.addEventListener("keydown", key);
    return () => {
      window.removeEventListener("linker-go", go);
      window.removeEventListener("keydown", key);
    };
  }, [page]);
  useEffect(() => {
    try {
      localStorage.setItem("linker.advanced", showAdvanced ? "1" : "0");
    } catch {
      // storage unavailable
    }
  }, [showAdvanced]);
  const Page = pages.find((p) => p.id === page)!.el;
  const running = status?.running;
  const paused = running && status?.mode === "direct";
  const mac = /Mac/.test(navigator.platform);

  const item = (p: (typeof pages)[number], i?: number, compact = false) => {
    const Icon = p.icon;
    const active = p.id === page;
    return (
      <button
        key={p.id}
        ref={active ? activeItem : undefined}
        aria-current={active ? "page" : undefined}
        onClick={() => setPage(p.id)}
        title={i !== undefined ? `${t(p.label)}  ${mac ? "⌘" : "Ctrl+"}${i + 1}` : t(p.label)}
        className={`relative z-10 flex items-center gap-3 rounded-lg px-3 transition-colors ${compact ? "h-8 text-[13px]" : "h-9 text-[13.5px]"} ${
          active ? "font-medium text-fg" : "text-fg/70 hover:bg-fg/[0.04] hover:text-fg"
        }`}
      >
        <Icon size={compact ? 15 : 16} strokeWidth={active ? 2.1 : 1.7} className={active ? "text-accent2" : ""} />
        <span className="flex-1 text-left">{t(p.label)}</span>
        {p.id === "requests" && running && traffic && traffic.connections > 0 && (
          <span className="rounded-full bg-fg/[0.07] px-1.5 text-[10px] tabular-nums text-muted">{traffic.connections}</span>
        )}
      </button>
    );
  };

  return (
    <div className="flex h-full overflow-hidden">
      <aside className="drag flex h-full min-h-0 w-[220px] shrink-0 flex-col bg-sidebar pb-4 pt-12">
        <div className="mb-6 flex shrink-0 items-center gap-3 px-[22px]">
          <Logo />
          <div className="min-w-0">
            <div className="text-[15px] font-semibold leading-tight">Linker</div>
            <div className="mt-0.5 flex items-center gap-1.5 text-[11.5px] text-muted">
              <span className={`h-1.5 w-1.5 rounded-full ${offline ? "bg-bad" : paused ? "bg-warn" : running ? "bg-good" : "bg-muted/50"}`} />
              {offline ? t("state.offline") : paused ? t("home.paused") : running ? t("home.connected") : t("home.notConnected")}
            </div>
          </div>
        </div>
        {/* The list scrolls on its own when the window is shorter than it, so
            the page itself never moves. */}
        <div className="no-drag sidebar-scroll min-h-0 flex-1 overflow-y-auto px-3.5">
        <div ref={navigation} className="relative">
          {selection && (
            <div
              aria-hidden="true"
              className="sidebar-selection pointer-events-none absolute inset-x-0 top-0 rounded-lg bg-panel shadow-card"
              style={{ height: selection.height, transform: `translate3d(0, ${selection.top}px, 0)` }}
            />
          )}
          <nav className="no-drag relative flex flex-col gap-1">{main.map((p, i) => item(p, i))}</nav>
          <div className="relative mx-3 mt-5 border-t border-line/70" />
          <button
            className="no-drag relative mt-3 flex h-8 w-full items-center rounded-lg px-3 text-[12.5px] font-medium text-muted transition-colors hover:bg-fg/[0.04] hover:text-fg"
            onClick={() => setShowAdvanced((v) => !v)}
            aria-expanded={showAdvanced}
          >
            <span className="flex-1 text-left">{t("nav.advanced")}</span>
            <ChevronRight size={14} className={`transition-transform ${showAdvanced ? "rotate-90" : ""}`} />
          </button>
          {showAdvanced && (
            <div className="relative">
              {advancedGroups.map((g) => (
                <div key={g.label} className="mt-2">
                  <div className="px-3 pb-1 pt-1.5 text-[11px] text-muted/80">{t(g.label)}</div>
                  <nav className="no-drag relative flex flex-col gap-0.5" aria-label={t(g.label)}>
                    {g.ids.filter(offered).map((id) => item(advanced.find((p) => p.id === id)!, undefined, true))}
                  </nav>
                </div>
              ))}
            </div>
          )}
        </div>
        </div>
        <div className="no-drag mt-3 shrink-0 space-y-2 px-3.5 text-[11px] text-muted">
          {/* As wide as the nav items above: the card needs the room. */}
          <UpdateNotice />
          {running && traffic && (
            <div className="px-3 font-mono tabular-nums">
              ↓ {speed(traffic.down_bps)} · ↑ {speed(traffic.up_bps)}
            </div>
          )}
        </div>
      </aside>
      <main className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-bg">
        <div className="mx-auto flex w-full max-w-[1080px] min-h-0 flex-1 flex-col">
          <PageBoundary key={page} title={t("page.errorTitle")} body={t("page.errorBody")} retry={t("page.retry")}>
            {offline ? <Offline /> : <Page />}
          </PageBoundary>
          {!offline && <QuickLinkConfirm />}
          {!offline && <ReleaseNotesDialog />}
        </div>
      </main>
    </div>
  );
}

function Logo() {
  return (
    <span className="flex h-[30px] w-[30px] shrink-0 items-center justify-center rounded-[8px] bg-fg text-bg">
      <LogoMark size={15} />
    </span>
  );
}

// Offline: Linker's background does not answer. In the app it reconnects
// by itself, shows how long it has tried, and after a while offers to
// restart Linker; in a browser (the CLI daemon, development) it also says
// how to start the daemon.
function Offline() {
  const { t } = useT();
  const { down } = useApp();
  const [inApp, setInApp] = useState<{ restart: boolean } | null>();
  const [now, setNow] = useState(Date.now());
  const [restart, setRestart] = useState<"idle" | "busy" | "failed">("idle");
  useEffect(() => {
    api.appInfo().then((v) => setInApp(v?.app ? { restart: v.restart } : null));
    const tick = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(tick);
  }, []);
  const secs = down ? Math.max(0, Math.round((now - down.since) / 1000)) : 0;
  const tries = down?.tries ?? 0;
  const progress = t("offline.progress", { s: secs, n: tries });
  if (inApp === undefined) return null; // asking the app, a moment
  if (!inApp) {
    const [before, after] = t("offline.body").split("{cmd}");
    return (
      <div className="flex flex-1 items-center justify-center p-8" role="alert">
        <div className="card max-w-sm p-6 text-center">
          <div className="text-[15px] font-semibold">{t("offline.title")}</div>
          <p className="mt-2 text-muted">
            {before}
            <code className="selectable rounded bg-fg/5 px-1 font-mono">linker daemon run</code>
            {after}
          </p>
          <p className="mt-3 flex items-center justify-center gap-1.5 text-[12px] text-muted">
            <Loader2 size={12} className="animate-spin" /> {progress}
          </p>
        </div>
      </div>
    );
  }
  const doRestart = async () => {
    setRestart("busy");
    try {
      await api.restartApp(); // the app quits and opens again
    } catch {
      setRestart("failed");
    }
  };
  return (
    <div className="flex flex-1 items-center justify-center p-8" role="alert">
      <div className="card max-w-sm p-6 text-center">
        <div className="text-[15px] font-semibold">{t("offline.appTitle")}</div>
        <p className="mt-2 flex items-center justify-center gap-1.5 text-[12.5px] text-muted">
          <Loader2 size={12} className="animate-spin" /> {progress}
        </p>
        {secs >= 30 && inApp.restart && (
          <div className="mt-4 space-y-2">
            <p className="text-[12.5px] leading-relaxed text-muted">{t("offline.restartBody")}</p>
            <button className="btn-primary" disabled={restart === "busy"} onClick={doRestart}>
              {restart === "busy" && <Loader2 size={13} className="animate-spin" />} {t(restart === "busy" ? "offline.restarting" : "offline.restart")}
            </button>
            {restart === "failed" && <p className="text-[12px] text-bad">{t("offline.restartFailed")}</p>}
          </div>
        )}
      </div>
    </div>
  );
}
