import type { GroupState, LineSource, NodeInfo } from "../../api";

// Pure rules of the Nodes tab: which lines are copies, which may be
// deleted in bulk, what a removal does to sources turned off (lines_off).

export const MANUAL = "profile";
const subID = (name: string) => `subscription:${name}`;

// duplicateCopies are the lines added by hand that a subscription serves
// too, where both sources are in use. A pair with a source turned off is
// left alone: merging it would leave the line only in a source the person
// turned off, or touch lines they set aside.
export function duplicateCopies(nodes: NodeInfo[], inUse: (source: string) => boolean): NodeInfo[] {
  return nodes.filter((n) => n.same_as && n.same_as_subscription && inUse(MANUAL) && inUse(subID(n.same_as_subscription)));
}

// hiddenCopies are the lines left out of the list so each pair shows once,
// when the main group has both. The one that stays is the first of `keep`
// (the line chosen, then the line traffic leaves from) in the pair, else
// the hand-added one: what groups and rules name.
export function hiddenCopies(copies: NodeInfo[], inMain: ReadonlySet<string>, keep: (string | undefined)[]): Set<string> {
  const hide = new Set<string>();
  for (const n of copies) {
    if (!inMain.has(n.name) || !inMain.has(n.same_as!)) continue;
    const stays = keep.find((k) => k === n.name || k === n.same_as) ?? n.name;
    hide.add(stays === n.name ? n.same_as! : n.name);
  }
  return hide;
}

// offReturns says whether taking n lines of source id away (all of them by
// default) leaves no source in use with lines, so the daemon uses the
// sources turned off again.
export function offReturns(sources: (LineSource & { on: boolean })[], id: string, n = Infinity): boolean {
  const left = (s: LineSource) => (s.id === id ? s.lines - n : s.lines);
  return !sources.some((s) => s.on && left(s) > 0) && sources.some((s) => !s.on && left(s) > 0);
}

// offersAuto: the main group could take an automatic group. It has none and
// at least two lines. An automatic group whose lines are all of sources
// turned off is reported as a select group that only rejects: it is there,
// and picks again once its source is back.
export function offersAuto(main: GroupState | undefined, groups: GroupState[]): boolean {
  if (!main) return false;
  const byName = new Map(groups.map((g) => [g.name, g]));
  let lines = 0;
  for (const m of main.members) {
    const g = byName.get(m);
    if (g && (g.type === "url-test" || g.type === "smart" || (g.members.length === 1 && g.members[0] === "REJECT"))) return false;
    if (!g && m !== "DIRECT" && m !== "REJECT") lines++;
  }
  return lines >= 2;
}

// leadingTo is every line and group that reaches name through group members
// or proxy chains, name included: none of them can be what name connects
// through. One walk backwards, whatever the number of lines.
export function leadingTo(name: string, groups: Pick<GroupState, "name" | "members">[], via: Record<string, string>): Set<string> {
  const from = new Map<string, string[]>();
  const add = (to: string, x: string) => {
    const l = from.get(to);
    if (l) l.push(x);
    else from.set(to, [x]);
  };
  for (const g of groups) for (const m of g.members) add(m, g.name);
  for (const [x, v] of Object.entries(via)) if (v) add(v, x);
  const seen = new Set([name]);
  const stack = [name];
  while (stack.length)
    for (const x of from.get(stack.pop()!) ?? [])
      if (!seen.has(x)) {
        seen.add(x);
        stack.push(x);
      }
  return seen;
}
