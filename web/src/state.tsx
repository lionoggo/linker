import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { api, type Delay, type Region, type Status, type Traffic } from "./api";
import { usePoll } from "./components/ui";
import { syncAccent } from "./theme";

// App-wide state: daemon status and traffic (polled) and the latest latency results.
interface AppState {
  status?: Status;
  traffic?: Traffic;
  regions: Record<string, Region>;
  offline: boolean;
  down?: { since: number; tries: number }; // while the status fails
  refresh: () => void;
  delays: Record<string, Delay>;
  testing: Set<string>;
  runTest: (names: string[]) => Promise<void>;
}

const Ctx = createContext<AppState | null>(null);

export function AppStateProvider({ children }: { children: ReactNode }) {
  const { data: status, error, reload } = usePoll(api.status, 2000);
  // How long the status has failed, and how often: Linker counts as gone
  // after a few seconds, even when it answered earlier (it may have quit
  // or got stuck), and the offline screen shows the retries.
  const [down, setDown] = useState<{ since: number; tries: number }>();
  useEffect(() => {
    if (error) setDown((d) => (d ? { ...d, tries: d.tries + 1 } : { since: Date.now(), tries: 1 }));
    else setDown(undefined);
  }, [error]);
  // The accent colour is Linker's: follow it (and hand over this
  // browser's earlier choice once; see theme.ts).
  useEffect(() => {
    syncAccent(status, (accent) => api.patchSettings({ accent }));
  }, [status?.accent, status?.accent_chosen]); // eslint-disable-line react-hooks/exhaustive-deps
  const offline = !!error && (!status || (!!down && (down.tries >= 3 || Date.now() - down.since > 4000)));
  const { data: traffic } = usePoll(api.traffic, 1000);
  // Measured exit countries fill in after Linker turns on; poll gently.
  const { data: regions } = usePoll(api.regions, 10000);
  const [delays, setDelays] = useState<Record<string, Delay>>({});
  const [testing, setTesting] = useState<Set<string>>(new Set());

  const runTest = useCallback(async (names: string[]) => {
    setTesting((s) => new Set([...s, ...names]));
    try {
      const res = await api.test({ names, timeout_ms: 5000 });
      const at = new Date().toISOString();
      setDelays((d) => {
        const next = { ...d };
        for (const r of res.results) next[r.name] = { ...r, at };
        return next;
      });
    } finally {
      setTesting((s) => {
        const next = new Set(s);
        names.forEach((n) => next.delete(n));
        return next;
      });
    }
  }, []);

  // The daemon keeps the last latency per node, across restarts: tests made
  // in the menu bar, the CLI or by an agent, and ours. Merge them in,
  // keeping whichever measurement is newer. Old ones stay: pages show their
  // age, and only the Test button measures again.
  const lastLoad = useRef(0);
  const loadCached = useCallback(async () => {
    lastLoad.current = Date.now();
    const { delays: cached } = await api.delays(0);
    setDelays((d) => {
      const next: Record<string, Delay> = { ...d };
      for (const [n, v] of Object.entries(cached)) {
        const mine = next[n];
        if (!mine?.at || Date.parse(v.at) > Date.parse(mine.at)) next[n] = { name: n, ...v };
      }
      return next;
    });
    return cached;
  }, []);
  useEffect(() => {
    loadCached().catch(() => {});
    const tick = setInterval(() => document.visibilityState !== "hidden" && loadCached().catch(() => {}), 30000);
    // Back in front: read again, at most every five seconds.
    const onShow = () => document.visibilityState === "visible" && Date.now() - lastLoad.current > 5000 && loadCached().catch(() => {});
    document.addEventListener("visibilitychange", onShow);
    window.addEventListener("focus", onShow);
    return () => {
      clearInterval(tick);
      document.removeEventListener("visibilitychange", onShow);
      window.removeEventListener("focus", onShow);
    };
  }, [loadCached]);

  // Test the nodes without a fresh result once when Linker turns on (or is
  // already on at launch), so latency badges are filled without the user
  // asking.
  const wasRunning = useRef(false);
  useEffect(() => {
    const running = !!status?.running;
    if (running && !wasRunning.current) {
      const names = new Set<string>();
      for (const g of status?.groups ?? []) for (const m of g.members) if (m !== "DIRECT" && m !== "REJECT") names.add(m);
      loadCached()
        .catch(() => ({}) as Record<string, unknown>)
        .then((cached) => {
          const todo = [...names].filter((n) => !(n in cached));
          if (todo.length) return runTest(todo);
        })
        .catch(() => {});
    }
    wasRunning.current = running;
  }, [status?.running, status?.groups, runTest, loadCached]);

  return (
    <Ctx.Provider value={{ status, traffic, regions: regions ?? {}, offline, down, refresh: reload, delays, testing, runTest }}>{children}</Ctx.Provider>
  );
}

export function useApp() {
  const v = useContext(Ctx);
  if (!v) throw new Error("useApp outside provider");
  return v;
}

// anchorPages: settings that live on another page than the name callers
// know it by. The system proxy switch is on Diagnostics, which "overview"
// (now the home page) used to name.
const anchorPages: Record<string, string> = { sysproxy: "diagnostics" };

// goTo opens a page. With an anchor it then brings the element marked
// data-anchor="<anchor>" into view (opening the Settings tab or the folded
// section around it) and flashes it, so a link from Home lands on the
// setting it names.
export function goTo(page: string, anchor?: string) {
  window.dispatchEvent(new CustomEvent("linker-go", { detail: (anchor && anchorPages[anchor]) || page }));
  if (anchor) showAnchor(anchor);
}

// scrollerOf is what scrolls around an element.
function scrollerOf(el: HTMLElement): HTMLElement | null {
  for (let p = el.parentElement; p; p = p.parentElement) if (/auto|scroll/.test(getComputedStyle(p).overflowY)) return p;
  return null;
}

let stopAnchor = () => {};

export function showAnchor(anchor: string) {
  stopAnchor();
  let timer: number | undefined;
  let top: number | undefined; // where it was in the page when scrolled to
  // The page may still be loading its data: look again for a few seconds.
  let deadline = Date.now() + 8000;
  const taken = ["wheel", "touchstart", "pointerdown", "keydown"];
  const stop = () => {
    window.clearTimeout(timer);
    for (const e of taken) window.removeEventListener(e, stop, true);
  };
  stopAnchor = stop;
  const look = () => {
    if (Date.now() > deadline) return stop();
    timer = window.setTimeout(look, 80);
    const el = document.querySelector<HTMLElement>(`[data-anchor="${CSS.escape(anchor)}"]`);
    if (!el) return;
    if (top === undefined) {
      const tab = el.closest<HTMLElement>("[data-settings-panel]")?.dataset.settingsPanel;
      if (tab) window.dispatchEvent(new CustomEvent("linker-settings-tab", { detail: tab }));
      for (let d = el.closest("details"); d; d = d.parentElement?.closest("details") ?? null) d.open = true;
    }
    if (!el.offsetHeight) return; // its tab is about to show
    const scroller = scrollerOf(el);
    const now = el.getBoundingClientRect().top + (scroller?.scrollTop ?? 0);
    if (top !== undefined && Math.abs(now - top) < 1) return;
    el.scrollIntoView({ block: "center", behavior: "smooth" });
    if (top === undefined) {
      el.classList.remove("anchor-flash");
      void el.offsetWidth; // restart the animation when it is already running
      el.classList.add("anchor-flash");
      window.setTimeout(() => el.classList.remove("anchor-flash"), 2000);
      // What loads late above it (a card that asks first) pushes it away:
      // follow it for a while, until the person takes over.
      deadline = Date.now() + 6000;
      for (const e of taken) window.addEventListener(e, stop, true);
    }
    top = now;
  };
  timer = window.setTimeout(look, 0);
}
