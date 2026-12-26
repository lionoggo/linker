import type { Subscription } from "./api";

// What about the subscriptions needs a look, for the dot in the sidebar:
// the daemon's plan alert (expired, exhausted, expiring, low), or updates
// that keep failing. One failed update is not news: the next try often
// works, and the lines from before stay.
export const FAILING_FROM = 3;

export type SubTrouble =
  | { name: string; kind: "expired" | "exhausted" }
  | { name: string; kind: "expiring"; days: number }
  | { name: string; kind: "low"; left: number }
  | { name: string; kind: "failing"; times: number };

export function subTroubles(subs: Subscription[] | undefined): SubTrouble[] {
  const out: SubTrouble[] = [];
  for (const { name, usage: u, last_error, failures = 0 } of subs ?? []) {
    if (u?.alert === "expired" || u?.alert === "exhausted") out.push({ name, kind: u.alert });
    else if (u?.alert === "expiring") out.push({ name, kind: "expiring", days: u.days_left ?? 0 });
    else if (u?.alert === "low") out.push({ name, kind: "low", left: u.remaining });
    if (last_error && failures >= FAILING_FROM) out.push({ name, kind: "failing", times: failures });
  }
  return out;
}

// Pages that change subscriptions say so, and the dot looks again.
export const SUBS_CHANGED = "linker-subs-changed";
export const subsChanged = () => window.dispatchEvent(new CustomEvent(SUBS_CHANGED));
