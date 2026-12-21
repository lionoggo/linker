import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { api, type Subscription } from "../api";

// Small things cards share: a header line, a way to say "nothing to show
// right now", the page's environment and data more than one card reads.

// CardHeader: the card's name on the left, an optional link on the right.
export function CardHeader({ icon, children, action, onAction, disabled }: { icon?: ReactNode; children: ReactNode; action?: ReactNode; onAction?: () => void; disabled?: boolean }) {
  return (
    <div className="flex items-center justify-between gap-2 text-[12px] text-muted">
      <span className="flex min-w-0 items-center gap-1.5 truncate">
        {icon}
        {children}
      </span>
      {action && (
        <button className="flex shrink-0 items-center gap-1 text-accent2 hover:underline disabled:opacity-50" onClick={onAction} disabled={disabled}>
          {action}
          {typeof action === "string" && <ChevronRight size={14} />}
        </button>
      )}
    </div>
  );
}

// useCardEmpty: a card with nothing to show right now (no plan to report,
// no countries yet) says so and renders nothing; the page then leaves it
// out of the grid, but still shows it while it is being arranged.
export const EmptyCtx = createContext<(empty: boolean) => void>(() => {});
export function useCardEmpty(empty: boolean) {
  const report = useContext(EmptyCtx);
  useEffect(() => {
    report(empty);
  }, [empty, report]);
}

// HomeEnv is what the page learned once for every card.
export interface HomeEnv {
  server: boolean; // `linker server`: no enhanced mode
}
export const HomeEnvCtx = createContext<HomeEnv>({ server: false });
export const useHomeEnv = () => useContext(HomeEnvCtx);

// sharedPoll: one poll however many cards read the same thing, running
// only while one of them is on the page, and read again when the window
// comes back to the front (as usePoll does).
function sharedPoll<T>(fn: () => Promise<T>, ms: number) {
  let data: T | undefined;
  let timer: ReturnType<typeof setInterval> | undefined;
  const onShow = () => document.visibilityState === "visible" && load();
  const listeners = new Set<(v: T | undefined) => void>();
  const load = () =>
    fn().then(
      (v) => {
        data = v;
        listeners.forEach((l) => l(v));
      },
      () => {},
    );
  return function useShared(): T | undefined {
    const [v, setV] = useState<T | undefined>(data);
    useEffect(() => {
      listeners.add(setV);
      if (listeners.size === 1) {
        load();
        timer = setInterval(() => document.visibilityState !== "hidden" && load(), ms);
        document.addEventListener("visibilitychange", onShow);
      }
      return () => {
        listeners.delete(setV);
        if (!listeners.size && timer) {
          clearInterval(timer);
          timer = undefined;
          document.removeEventListener("visibilitychange", onShow);
        }
      };
    }, []);
    return v;
  };
}

export const useSubscriptions = sharedPoll<Subscription[]>(api.subscriptions, 30000);
