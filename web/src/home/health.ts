// "Is it working?" decided in one place: the Overview headline and the
// sidebar status both come from healthOf, so they never disagree. Pure:
// no React, no requests.
import type { Delay, Diagnosis, NodeInfo, Probe, Status, Subscription } from "../api";
import type { Lang } from "../i18n";
import { placeOf, qualityOf } from "../region";
import { currentNode, mainGroup } from "../simple";

export type Health = "loading" | "noLines" | "off" | "paused" | "offline" | "down" | "bypass" | "local" | "unsteady" | "slow" | "ok";

export interface HealthInput {
  status?: Status;
  delays: Record<string, Delay>;
  diagnosis?: Diagnosis;
  server?: boolean; // `linker server` or the LAN web UI; undefined: not known yet
  dismissed: boolean; // "don't remind me" about browsers skipping Linker
}

export const goneProbe = (p?: Probe) => !!p && p.samples > 0 && p.lost >= p.samples;

// lineDown: the current line answers nothing. A speed test and a network
// check can both tell; when both did, the newer one counts.
export function lineDown(node: string | undefined, delay: Delay | undefined, d: Diagnosis | undefined): boolean {
  if (!node || node === "DIRECT") return false;
  const failed = qualityOf(delay?.ms, delay?.error) === "down";
  if (!d?.line || d.node !== node) return failed;
  const gone = goneProbe(d.line);
  if (delay?.at) return Date.parse(delay.at) > Date.parse(d.checked_at) ? failed : gone;
  return failed || gone;
}

// skipped: neither the system proxy nor enhanced mode sends traffic to
// Linker. Another program's system proxy counts as none: status.capture
// says so; an older daemon has only the switch.
export const skipped = (s: Status) => (s.capture ? s.capture === "none" && !!s.system_proxy : s.system_proxy?.enabled === false);

// healthOf: the first that applies wins, the most severe first.
export function healthOf({ status, delays, diagnosis, server, dismissed }: HealthInput): Health {
  if (!status) return "loading";
  if (status.nodes === 0) return "noLines";
  if (!status.running) return "off";
  if (status.mode === "direct") return "paused";
  if (diagnosis?.verdict === "offline") return "offline";
  const node = currentNode(status);
  const delay = node ? delays[node] : undefined;
  if (lineDown(node, delay, diagnosis)) return "down";
  if (server === false && !dismissed && !status.tun && skipped(status)) return "bypass";
  if (diagnosis?.local.bad) return "local";
  if (node && node !== "DIRECT") {
    if (diagnosis?.line?.bad && diagnosis.node === node && !goneProbe(diagnosis.line)) return "unsteady";
    if (qualityOf(delay?.ms, delay?.error) === "slow") return "slow";
  }
  return "ok";
}

// The daemon's limits for a bad result without the line
// (internal/daemon/diagnose.go), to say which of them it was. The check
// dials public DNS servers directly, so Wi-Fi, the cable, the router and
// the broadband are all in it.
const LOCAL_LOSS_PCT = 20;
const LOCAL_JITTER_MS = 60;

export function localCause(p: Probe): "loss" | "jitter" | "slow" {
  if (p.samples > 0 && p.lost * 100 >= LOCAL_LOSS_PCT * p.samples) return "loss";
  return (p.jitter_ms ?? 0) > LOCAL_JITTER_MS ? "jitter" : "slow";
}

export interface Suggestion {
  name: string;
  code: string;
  label: string;
  ms: number;
}

// serviceNotes: the services the line cannot fully reach, to name under it.
// They come from an earlier check, so say nothing while the line does not
// answer at all.
export function serviceNotes(health: Health, services: { name: string; status: string }[]): { limited: string[]; blocked: string[] } {
  const unreachable = health === "down" || health === "offline";
  const named = (status: string) => (unreachable ? [] : services.filter((s) => s.status === status).map((s) => s.name));
  return { limited: named("partial"), blocked: named("blocked") };
}

export type Spent = "exhausted" | "expired";

// spentPlan: the line comes from a subscription whose plan the daemon
// already reports as used up or expired. Lines added by hand have none.
export function spentPlan(node: string | undefined, nodes: NodeInfo[] | undefined, subs: Subscription[] | undefined): Spent | undefined {
  const source = nodes?.find((n) => n.name === node)?.source;
  if (!source?.startsWith("subscription:")) return undefined;
  const name = source.slice("subscription:".length);
  const alert = subs?.find((s) => s.name === name)?.usage?.alert;
  return alert === "exhausted" || alert === "expired" ? alert : undefined;
}

// suggestLines: up to two faster lines to switch to with one click. Only
// lines that answered their speed test and are known to come out outside
// mainland China; never the current one, DIRECT, REJECT, a group, or a line
// usable turns down (one whose plan is spent).
export function suggestLines(status: Status | undefined, delays: Record<string, Delay>, regions: Record<string, { country?: string; city?: string }>, lang: Lang, usable: (name: string) => boolean = () => true): Suggestion[] {
  const group = mainGroup(status);
  if (!group) return [];
  const current = currentNode(status);
  const groups = new Set((status?.groups ?? []).map((g) => g.name));
  const out: Suggestion[] = [];
  for (const m of group.members) {
    if (m === current || m === "DIRECT" || m === "REJECT" || groups.has(m) || !usable(m)) continue;
    const d = delays[m];
    if (!d?.ms || d.error) continue;
    const p = placeOf(m, lang, regions[m]?.country, regions[m]?.city);
    if (!p.code || p.code === "CN") continue;
    out.push({ name: m, code: p.code, label: status?.nicknames?.[m] || p.label, ms: d.ms });
  }
  return out.sort((a, b) => a.ms - b.ms).slice(0, 2);
}
