import { useNotificationToasts } from "./notifications";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  Activity,
  Archive,
  MonitorSmartphone,
  Bot,
  FileCode2,
  Globe2,
  LayoutDashboard,
  ListOrdered,
  Network,
  Radio,
  BarChart3,
  ScrollText,
  Settings as Gear,
  Loader2,
} from "lucide-react";
import { showAnchor, useApp } from "./state";
import { useHealth, useHealthSource } from "./home/useHealth";
import { api } from "./api";
import { keepWindowOnLinker } from "./appLinks";
import { QuickLinkConfirm } from "./components/QuickLinkConfirm";
import { useT, type Key } from "./i18n";
import { usePoll } from "./components/ui";
import { SUBS_CHANGED, subTroubles } from "./subs";
import { PageBoundary } from "./components/PageBoundary";
import { ReleaseNotesDialog, UpdateNotice } from "./components/Update";
import { bytes, speed } from "./format";
import { tellAppReady } from "./appready";
import Home from "./pages/Home";
import Locations, { TAB_KEY, type LinesTab } from "./pages/Locations";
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

// The sidebar: Overview, then one level of labelled sections in the order
// people reach for them (proxy, activity, tools, configuration), and
// Settings pinned at the bottom. Nothing folds away: people coming from
// Surge or Clash use Requests, Data usage and Logs every day.
const pages = [
  { id: "home", label: "nav.overview", icon: LayoutDashboard, el: Home },
  { id: "locations", label: "nav.locations", icon: Globe2, el: Locations },
  { id: "rules", label: "nav.rules", icon: ListOrdered, el: Rules },
  { id: "devices", label: "nav.devices", icon: MonitorSmartphone, el: Devices },
  { id: "requests", label: "nav.requests", icon: Radio, el: Requests },
  { id: "stats", label: "nav.stats", icon: BarChart3, el: Stats },
  { id: "logs", label: "nav.logs", icon: ScrollText, el: Logs },
  { id: "diagnostics", label: "nav.diagnostics", icon: Activity, el: Overview },
  { id: "audit", label: "audit.title", icon: Network, el: NetworkAudit },
  { id: "agents", label: "nav.ai", icon: Bot, el: Agents },
  { id: "profile", label: "nav.profile", icon: FileCode2, el: Profile },
  { id: "backups", label: "backup.title", icon: Archive, el: Backups },
  { id: "settings", label: "nav.settings", icon: Gear, el: Settings },
] as const;

type Page = (typeof pages)[number];
export type PageId = Page["id"];

// Sections of the list; a section without a label has no heading.
const sections: { label?: Key; ids: PageId[] }[] = [
  { ids: ["home"] },
  { label: "nav.groupProxy", ids: ["locations", "rules", "devices"] },
  { label: "nav.groupActivity", ids: ["requests", "stats", "logs"] },
  { label: "nav.groupTools", ids: ["diagnostics", "audit", "agents"] },
  { label: "nav.groupConfig", ids: ["profile", "backups"] },
];

// ⌘1…⌘7 (Ctrl on Windows) open the first pages in the order shown;
// ⌘, opens Settings, as in every Mac app.
const numbered: PageId[] = ["home", "locations", "rules", "devices", "requests", "stats", "logs"];

// Pages that became tabs of the Lines page: their old addresses (a
// bookmark, goTo from elsewhere) open the tab.
const moved: Record<string, LinesTab> = { subscriptions: "nodes", policies: "groups" };
function openMoved(id: string): string {
  const [page, sub] = id.split(":");
  if (page === "apps") return "requests";
  // "overview" named Diagnostics until the home page took the name.
  if (page === "overview") return "home";
  if (page === "sites") return "rules";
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

function initialPage(): PageId {
  const h = openMoved(location.hash.slice(1)) as PageId;
  return pages.some((p) => p.id === h) ? h : "home";
}

export default function App() {
  const [page, setPage] = useState<PageId>(initialPage);
  const { status, offline, traffic } = useApp();
  const { t, pref } = useT();
  useNotificationToasts();
  useHealthSource();
  const health = useHealth();
  const subDot = useSubDot();
  // The desktop app's tray menu, notifications and prompts follow the
  // language chosen in Settings: tell the app (it keeps a copy).
  useEffect(() => {
    api.appInfo().then((v) => (v?.lang ? api.setAppLang(pref).catch(() => undefined) : undefined));
  }, [pref]);
  useEffect(() => {
    let off: (() => void) | undefined;
    let gone = false;
    api.appInfo().then((v) => {
      if (v?.open && !gone) off = keepWindowOnLinker();
    });
    return () => {
      gone = true;
      off?.();
    };
  }, []);
  // Pages this platform does not offer (status.features): their entries
  // are hidden. An older daemon that does not say keeps them.
  const offered = (id: PageId) => !(id === "audit" && status?.features && !status.features.network_audit);
  useEffect(() => {
    if (!offered(page)) setPage("home");
  }, [page, status?.features?.network_audit]); // eslint-disable-line react-hooks/exhaustive-deps
  const navigation = useRef<HTMLElement>(null);
  const activeItem = useRef<HTMLButtonElement>(null);
  const [selection, setSelection] = useState<{ top: number; height: number } | null>(null);
  useLayoutEffect(() => {
    const container = navigation.current;
    if (!container) return;
    const measure = () => {
      // Settings, pinned below the list, has its own highlight.
      const button = activeItem.current;
      if (!button || !container.contains(button)) {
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
  }, [page, t]);
  useEffect(() => {
    history.replaceState(null, "", `#${page}`);
    const go = (e: Event) => {
      // "whats-new" (an update notification) opens the release notes over
      // Settings, at the version.
      if ((e as CustomEvent<string>).detail === "whats-new") {
        setPage("settings");
        showAnchor("version");
        window.dispatchEvent(new CustomEvent("linker-whats-new"));
        return;
      }
      // Going to the Lines page from elsewhere (Change line, the tray)
      // opens its Nodes tab: picking a line is what it is for.
      const detail = (e as CustomEvent<string>).detail;
      const id = openMoved(detail === "locations" ? "locations:nodes" : detail) as PageId;
      if (pages.some((p) => p.id === id)) setPage(id);
    };
    const key = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return;
      // Not under an open dialog: leaving the page would drop its edits.
      if (document.querySelector("[role=dialog][aria-modal=true]")) return;
      if (e.key === ",") {
        e.preventDefault();
        setPage("settings");
        return;
      }
      const i = Number(e.key) - 1;
      if (i >= 0 && i < numbered.length) {
        e.preventDefault();
        setPage(numbered[i]);
      }
    };
    window.addEventListener("linker-go", go);
    window.addEventListener("keydown", key);
    tellAppReady(); // "linker-go" is heard from here on
    return () => {
      window.removeEventListener("linker-go", go);
      window.removeEventListener("keydown", key);
    };
  }, [page]);
  const Page = pages.find((p) => p.id === page)!.el;
  const running = status?.running;
  const paused = running && status?.mode === "direct";
  const mac = /Mac/.test(navigator.platform);

  // A page's shortcut key (",", "1"…"7") or "".
  const shortcut = (id: PageId) => {
    if (id === "settings") return ",";
    const i = numbered.indexOf(id);
    return i < 0 ? "" : String(i + 1);
  };
  const item = (id: PageId) => {
    const p = pages.find((x) => x.id === id)!;
    const Icon = p.icon;
    const active = p.id === page;
    const key = shortcut(p.id);
    return (
      <button
        key={p.id}
        ref={active ? activeItem : undefined}
        aria-current={active ? "page" : undefined}
        aria-keyshortcuts={key ? `${mac ? "Meta" : "Control"}+${key}` : undefined}
        onClick={() => setPage(p.id)}
        title={p.id === "locations" && subDot ? subDot : key ? `${t(p.label)}  ${mac ? "⌘" : "Ctrl+"}${key}` : t(p.label)}
        className={`relative z-10 flex h-7 items-center gap-2.5 rounded-[7px] px-2.5 text-[13px] transition-colors ${
          active ? "font-medium text-fg" : "text-fg/75 hover:bg-fg/[0.05] hover:text-fg"
        }`}
      >
        <Icon size={16} strokeWidth={active ? 2.1 : 1.7} className={active ? "text-accent2" : ""} />
        <span className="flex-1 truncate text-start">{t(p.label)}</span>
        {p.id === "locations" && <Dot why={subDot} />}
        {p.id === "requests" && running && traffic && traffic.connections > 0 && (
          <span className="rounded-full bg-fg/[0.07] px-1.5 text-[10px] tabular-nums text-muted">{traffic.connections}</span>
        )}
      </button>
    );
  };
  // The same words and colour as the Overview's headline.
  const state = offline ? t("state.offline") : health.title;
  // What is on, after the state: the mode (Direct mode is the state
  // itself) and enhanced mode.
  const extras = running && !offline
    ? [paused ? "" : status?.mode === "global" ? t("home.mode.all") : t("home.mode.smart"), status?.tun ? t("tun.title") : ""].filter(Boolean)
    : [];

  return (
    <div className="flex h-full overflow-hidden">
      {/* macOS draws its window buttons over the sidebar's top; elsewhere the
          system title bar sits above it, so no room is kept. */}
      <aside data-sidebar className={`drag flex h-full min-h-0 w-[220px] shrink-0 flex-col border-e border-line bg-sidebar ${mac ? "pt-12" : "pt-5"}`}>
        {/* The list scrolls on its own when the window is shorter than it, so
            the page itself never moves. */}
        <div className="no-drag sidebar-scroll min-h-0 flex-1 overflow-y-auto px-2.5 pb-2">
          <nav ref={navigation} className="relative" aria-label={t("nav.pages")}>
            {selection && (
              <div
                aria-hidden="true"
                className="sidebar-selection pointer-events-none absolute inset-x-0 top-0 rounded-[7px] bg-fg/[0.09]"
                style={{ height: selection.height, transform: `translate3d(0, ${selection.top}px, 0)` }}
              />
            )}
            {sections.map((s, i) => {
              const ids = s.ids.filter(offered);
              if (!ids.length) return null;
              return (
                <div key={s.label ?? i} className={s.label ? "mt-3" : undefined}>
                  {s.label && <div aria-hidden="true" className="px-2.5 pb-0.5 pt-1 text-[11px] text-muted">{t(s.label)}</div>}
                  <div role={s.label ? "group" : undefined} aria-label={s.label ? t(s.label) : undefined} className="relative flex flex-col gap-px">
                    {ids.map(item)}
                  </div>
                </div>
              );
            })}
          </nav>
        </div>
        <div className="no-drag shrink-0 space-y-1.5 border-t border-line/70 px-2.5 pb-3 pt-2">
          {/* As wide as the nav items above: the card needs the room. */}
          <UpdateNotice />
          <div className="relative">
            {page === "settings" && <div aria-hidden="true" className="pointer-events-none absolute inset-0 rounded-[7px] bg-fg/[0.09]" />}
            <div className="relative flex flex-col">{item("settings")}</div>
          </div>
          {/* Room for three lines, kept when there are fewer: a change of state
              does not move Settings. */}
          <div className="min-h-[52px] px-2.5 pt-0.5 text-[11px] text-muted" data-sidebar-status>
            {/* Only the state is announced, not the speed that changes every second. */}
            <div className="flex min-w-0 items-start gap-2" role="status">
              <span className={`mt-[5px] h-1.5 w-1.5 shrink-0 rounded-full ${offline ? "bg-bad" : health.dot}`} />
              {/* The state, then what is on, on a line of its own. */}
              <span className="min-w-0 break-words">
                <span className="block text-fg/85">{state}</span>
                {extras.length > 0 && <span className="block">{extras.join(" · ")}</span>}
              </span>
            </div>
            {running && traffic && (
              <div className="mt-0.5 pl-3.5 font-mono tabular-nums">
                ↓ {speed(traffic.down_bps)} · ↑ {speed(traffic.up_bps)}
              </div>
            )}
          </div>
        </div>
      </aside>
      <main className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-bg">
        <div className="mx-auto flex w-full max-w-[1080px] min-h-0 flex-1 flex-col">
          <div key={page} className="page-in flex min-h-0 flex-1 flex-col">
            <PageBoundary title={t("page.errorTitle")} body={t("page.errorBody")} retry={t("page.retry")}>
              {offline ? <Offline /> : <Page />}
            </PageBoundary>
          </div>
          {!offline && <QuickLinkConfirm />}
          {!offline && <ReleaseNotesDialog />}
        </div>
      </main>
    </div>
  );
}

// useSubDot is why Lines (where the subscriptions are) has a dot in the
// sidebar, one reason a line, or undefined when nothing needs a look.
function useSubDot(): string | undefined {
  const { t } = useT();
  const { data, reload } = usePoll(api.subscriptions, 30000);
  useEffect(() => {
    window.addEventListener(SUBS_CHANGED, reload);
    return () => window.removeEventListener(SUBS_CHANGED, reload);
  }, [reload]);
  const why = subTroubles(data).map((x) => {
    switch (x.kind) {
      case "expiring":
        return t("nav.subs.expiring", { name: x.name, n: x.days });
      case "low":
        return t("nav.subs.low", { name: x.name, left: bytes(x.left) });
      case "failing":
        return t("nav.subs.failing", { name: x.name, n: x.times });
      default:
        return t(`nav.subs.${x.kind}`, { name: x.name });
    }
  });
  return why.length ? why.join("\n") : undefined;
}

// Dot says that something behind a sidebar entry needs a look; screen
// readers hear why, the pointer shows it as the entry's tooltip.
function Dot({ why, className = "" }: { why?: string; className?: string }) {
  if (!why) return null;
  return (
    <span className={`h-1.5 w-1.5 shrink-0 rounded-full bg-warn ${className}`} data-sub-dot>
      <span className="sr-only">{why}</span>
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
