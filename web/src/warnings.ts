// Warnings from a save or a check come as one line each. A profile with
// many overrides can give dozens, so they are put together by kind (#293):
// one "12 override warnings" line that opens to the list, instead of a
// toast for each.

export type WarningKind = "override" | "unknownKey" | "systemProxy" | "other";

export interface WarningGroup {
  kind: WarningKind;
  items: string[];
}

// warningKind tells a warning's kind from the daemon's wording
// (internal/daemon/service.go): `override "x": ...`, `unknown profile key
// "x": ...`, `system proxy: ...`.
export function warningKind(w: string): WarningKind {
  if (/^override\s+"/.test(w)) return "override";
  if (w.startsWith("unknown profile key")) return "unknownKey";
  if (w.startsWith("system proxy:")) return "systemProxy";
  return "other";
}

// groupWarnings keeps the order in which each kind first appears, and the
// warnings' own order within a kind. Repeated lines are shown once.
export function groupWarnings(ws: readonly string[]): WarningGroup[] {
  const groups: WarningGroup[] = [];
  const seen = new Set<string>();
  for (const w of ws) {
    if (!w || seen.has(w)) continue;
    seen.add(w);
    const kind = warningKind(w);
    const g = groups.find((x) => x.kind === kind);
    if (g) g.items.push(w);
    else groups.push({ kind, items: [w] });
  }
  return groups;
}
