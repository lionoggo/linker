// The one network check behind the status card, the sidebar and the
// Network check card: a single run at a time, retested while someone is
// watching, and thrown away when the line changes so that an old line's
// result is never shown for the new one.
import type { Diagnosis } from "../api";

export interface DiagnosisState {
  result?: Diagnosis;
  busy: boolean;
}

export function createDiagnosisStore(fetch: () => Promise<Diagnosis>, { interval = 90_000, stale = 60_000, hidden = () => typeof document !== "undefined" && document.visibilityState === "hidden" } = {}) {
  let state: DiagnosisState = { busy: false };
  let line: string | undefined; // undefined: Linker is off
  let generation = 0;
  let inflight: Promise<void> | undefined;
  let watchers = 0;
  let timer: ReturnType<typeof setInterval> | undefined;
  const listeners = new Set<() => void>();
  const set = (next: DiagnosisState) => {
    state = next;
    listeners.forEach((l) => l());
  };

  // run starts a check, or joins the one already running.
  function run(): Promise<void> {
    if (inflight) return inflight;
    const mine = generation;
    set({ ...state, busy: true });
    const p = fetch().then(
      (result) => {
        if (mine !== generation) return;
        inflight = undefined;
        set({ result, busy: false });
      },
      (e) => {
        if (mine !== generation) return;
        inflight = undefined;
        set({ ...state, busy: false });
        throw e;
      },
    );
    inflight = p;
    return p;
  }
  // The timed runs try again next time.
  const quietly = () => void run().catch(() => {});
  const runIfStale = () => {
    if (line === undefined) return;
    if (!state.result || Date.now() - Date.parse(state.result.checked_at) > stale) quietly();
  };

  return {
    run,
    get: () => state,
    subscribe(l: () => void) {
      listeners.add(l);
      return () => void listeners.delete(l);
    },
    // setLine says which line is in use ("" while it is not known), or
    // undefined while Linker is off. A change drops the result and any run
    // still on its way.
    setLine(next: string | undefined) {
      if (next === line) return;
      line = next;
      generation++;
      inflight = undefined;
      set({ busy: false });
      if (watchers > 0) runIfStale();
    },
    // watch keeps the result fresh until the returned function is called.
    watch() {
      if (watchers++ === 0) timer = setInterval(() => line !== undefined && !hidden() && quietly(), interval);
      runIfStale();
      return () => {
        if (--watchers === 0) clearInterval(timer);
      };
    },
  };
}
