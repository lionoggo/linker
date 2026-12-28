import type { GroupState, NodeInfo, ProfileGroup } from "../../api";

// The logic of the Line groups tab and its editor, without React.

// Step is one choice on the way down nested groups: member m of group g.
export type Step = { g: GroupState; m: string };

// selectionsOf is what to choose, and in which order, so that traffic
// takes the way path describes: the innermost group first, so it never
// passes through another of a group's lines meanwhile. Groups that pick by
// themselves and choices already made are left out.
export function selectionsOf(path: Step[]): { group: string; member: string }[] {
  return [...path]
    .reverse()
    .filter(({ g, m }) => g.type === "select" && g.selected !== m)
    .map(({ g, m }) => ({ group: g.name, member: m }));
}

// linesOf is the lines among members and in the groups among them, once
// each (as the daemon expands a group for a service check).
export function linesOf(members: string[], groups: Map<string, GroupState>, isLine: (name: string) => boolean): string[] {
  const out = new Set<string>();
  const seen = new Set<string>();
  const walk = (list: string[]) => {
    for (const m of list) {
      const sub = groups.get(m);
      if (!sub) {
        if (isLine(m)) out.add(m);
      } else if (!seen.has(m)) {
        seen.add(m);
        walk(sub.members);
      }
    }
  };
  walk(members);
  return [...out];
}

// leadsTo says whether group from contains target, itself or further down:
// such a group cannot be a member of target.
export function leadsTo(groups: Map<string, GroupState>, from: string, target: string): boolean {
  const seen = new Set<string>();
  const stack = [from];
  while (stack.length) {
    const x = stack.pop()!;
    if (x === target) return true;
    if (seen.has(x)) continue;
    seen.add(x);
    stack.push(...(groups.get(x)?.members ?? []));
  }
  return false;
}

export const GROUP_TYPES = ["select", "url-test", "fallback", "load-balance", "smart"] as const;
export type GroupType = (typeof GROUP_TYPES)[number];

export interface GroupForm {
  name: string;
  type: string;
  members: string[];
  use: string[];
  filter: string;
  url: string;
  interval: string;
  strategy: string;
}

// groupRequest is the whole group to save: settings the form has no field
// for (include_all, country, tolerance, timeout) stay as they were. pick
// says how a group of its type picks, so it goes when the type changes.
export function groupRequest(f: GroupForm, was?: ProfileGroup): ProfileGroup {
  const auto = f.type !== "select";
  return {
    ...(was ?? {}),
    name: f.name.trim(),
    type: f.type,
    proxies: f.members.length ? f.members : undefined,
    use: f.use.length ? f.use : undefined,
    filter: f.use.length && f.filter.trim() ? f.filter.trim() : undefined,
    pick: f.type === was?.type ? was.pick : undefined,
    url: auto && f.url.trim() ? f.url.trim() : undefined,
    interval: auto && f.interval ? f.interval : undefined,
    strategy: f.type === "load-balance" && f.strategy ? f.strategy : undefined,
  };
}

// The editor's list of members to tick: a heading, or a member.
export type PickItem = { head: "gone" | "policies" } | { head: "source"; source: string } | { m: string; kind: "gone" | "builtin" | "tailnet" | "group" | "line" };

// pickItems lists what a group can have as members: ticked ones that no
// longer exist (so they can be unticked), DIRECT, REJECT, the tailnet and
// groups, then the lines of each source. match filters by name. With
// onlyTicked it is the ticked ones alone, in the group's order.
export function pickItems(o: { members: string[]; groups: string[]; tailnet: string; nodes: NodeInfo[]; match?: (name: string) => boolean; onlyTicked?: boolean }): PickItem[] {
  const match = o.match ?? (() => true);
  const kinds = new Map<string, "builtin" | "tailnet" | "group" | "line">();
  for (const n of o.nodes) kinds.set(n.name, "line");
  for (const g of o.groups) kinds.set(g, "group");
  if (o.tailnet) kinds.set(o.tailnet, "tailnet");
  kinds.set("DIRECT", "builtin").set("REJECT", "builtin");
  const item = (m: string): PickItem => ({ m, kind: kinds.get(m) ?? "gone" });
  if (o.onlyTicked) return o.members.filter(match).map(item);
  const out: PickItem[] = [];
  const section = (head: PickItem, names: string[]) => {
    const shown = names.filter(match);
    if (shown.length) out.push(head, ...shown.map(item));
  };
  section({ head: "gone" }, o.members.filter((m) => !kinds.has(m)));
  section({ head: "policies" }, ["DIRECT", "REJECT", ...(o.tailnet ? [o.tailnet] : []), ...o.groups]);
  const sources = new Map<string, string[]>();
  for (const n of o.nodes) {
    const list = sources.get(n.source);
    if (list) list.push(n.name);
    else sources.set(n.source, [n.name]);
  }
  for (const [source, names] of sources) section({ head: "source", source }, names);
  return out;
}

// tailnetRefused: the tailnet is a member only where a person picks the
// line; it is never tested or scored (the daemon refuses it elsewhere).
export const tailnetRefused = (g: ProfileGroup, tailnet: string) => !!tailnet && !!g.proxies?.includes(tailnet) && (g.type !== "select" || !!g.pick);
