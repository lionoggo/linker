import type { GroupState, Status } from "./api";

// The group a beginner's "location" choice controls: the first select
// group that is not an app's own (usually "Proxy"). Everything else stays
// in Advanced.
export function mainGroup(status?: Status): GroupState | undefined {
  return status?.groups?.find((g) => g.type === "select" && !g.name.startsWith("App: "));
}

// lostMainGroup: there are groups, but none to choose a line in, since the
// main group was made automatic. Adding an automatic group repairs it.
export function lostMainGroup(status?: Status): boolean {
  return !mainGroup(status) && !!status?.groups?.some((g) => !g.name.startsWith("App: ") && g.members.some((m) => m !== "DIRECT" && m !== "REJECT"));
}

// The node traffic actually leaves from, following nested groups.
export function currentNode(status?: Status): string | undefined {
  const g = mainGroup(status);
  // An automatic group still testing has no line yet: no place to show.
  if (g && !g.now && isAutoGroup(status, g.selected)) return undefined;
  return g?.now || g?.selected;
}

// isAutoGroup: a group that picks its line by itself, a url-test group or
// a smart one (Linker's "Auto", which picks per destination).
export function isAutoGroup(status: Status | undefined, name: string): boolean {
  return !!status?.groups?.some((x) => x.name === name && (x.type === "url-test" || x.type === "smart"));
}

// The automatic member ("pick the fastest"), if the main group has one.
export function autoMember(status?: Status): string | undefined {
  const g = mainGroup(status);
  return g?.members.find((m) => isAutoGroup(status, m));
}

// exitPath follows the main group through nested groups: the groups passed
// and the node traffic leaves from ("Proxy → Auto → jp-01").
export function exitPath(status?: Status): { path: string[]; exit?: string } {
  const g = mainGroup(status);
  if (!g) return { path: [] };
  const groups = new Map((status?.groups ?? []).map((x) => [x.name, x]));
  const path = [g.name];
  let cur = g.selected;
  for (let i = 0; i < 8 && groups.has(cur); i++) {
    path.push(cur);
    const x = groups.get(cur)!;
    cur = x.selected || x.now || "";
  }
  return { path, exit: g.now || cur || undefined };
}
