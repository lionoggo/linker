import type { Request } from "./api";

// Request search and repeats, as GET /v1/requests does them
// (internal/daemon/requests.go); internal/daemon/testdata/request_query.json
// holds the cases both must pass (scripts/check-request-query.mjs runs
// this copy on them).

export interface QueryTerm {
  text: string; // lower case
  not: boolean;
}

// parseQuery splits a search into terms: words separated by spaces,
// "a phrase" in double quotes, -word or -"a phrase" to exclude.
export function parseQuery(q: string): QueryTerm[] {
  const out: QueryTerm[] = [];
  const s = [...q.toLowerCase()];
  const space = (c: string) => c === " " || c === "\t";
  for (let i = 0; i < s.length; ) {
    if (space(s[i])) {
      i++;
      continue;
    }
    const t: QueryTerm = { text: "", not: false };
    if (s[i] === "-") {
      t.not = true;
      i++;
    }
    let w = "";
    if (i < s.length && s[i] === '"') {
      i++;
      while (i < s.length && s[i] !== '"') w += s[i++];
      i++;
    } else {
      while (i < s.length && !space(s[i])) w += s[i++];
    }
    t.text = w.trim();
    if (t.text) out.push(t);
  }
  return out;
}

// matchQuery: every term matches the host, address, app, rule or a hop of
// the route; a term with not must match none of them. more is what
// else the page shows for the request (the rule as the profile writes it).
export function matchQuery(terms: QueryTerm[], r: Request, ...more: (string | undefined)[]): boolean {
  if (!terms.length) return true;
  const fields = [r.host, r.dest_ip, r.app, r.rule, ...(r.chain ?? []), ...more].map((v) => (v ?? "").toLowerCase());
  return terms.every((t) => fields.some((v) => v.includes(t.text)) !== t.not);
}

function repeatKey(r: Request): string {
  const outcome = r.active ? "open" : r.error ? "failed:" + (r.error_code ?? "") : "ok";
  const chain = r.chain ?? [];
  return [r.host || r.dest_ip || "", r.dest_port ?? "", r.process || r.app || "", chain[chain.length - 1] ?? "", outcome].join("\0");
}

// collapseRequests folds runs of the same request (target, app, line and
// outcome) next to each other into the first (newest), with count.
export function collapseRequests(rs: Request[]): Request[] {
  const out: Request[] = [];
  let prev = "";
  for (const r of rs) {
    const k = repeatKey(r);
    if (out.length && k === prev) {
      const last = out[out.length - 1];
      out[out.length - 1] = { ...last, count: (last.count ?? 1) + 1 };
      continue;
    }
    out.push(r);
    prev = k;
  }
  return out;
}

// ListRow is one row of the Requests page: a request, or a run of repeats
// with the newest of them in r. key stays the same while the run grows
// (new repeats come in front), so the row keeps its place and focus.
export interface ListRow {
  r: Request;
  key: string;
}

export interface RowList {
  rows: ListRow[];
  at: Map<string, number>; // request id -> its row, also for folded ones
}

export function listRows(rs: Request[], fold: boolean): RowList {
  const rows: ListRow[] = [];
  const at = new Map<string, number>();
  let i = 0;
  for (const r of fold ? collapseRequests(rs) : rs) {
    const n = fold ? r.count ?? 1 : 1;
    for (const x of rs.slice(i, i + n)) at.set(x.id, rows.length);
    i += n;
    rows.push({ r, key: rs[i - 1].id });
  }
  return { rows, at };
}

// Rows drawn above and below those in view, for scrolling and Tab.
export const SPARE = 10;

// drawnFrom is the first row to draw with the list scrolled to top: in
// steps of 5, so that not every pixel scrolled draws the list anew.
export function drawnFrom(top: number, rowHeight: number): number {
  const first = Math.floor(top / rowHeight);
  return Math.max(0, first - (first % 5) - SPARE);
}

// drawnRows is the part of n rows to draw: from, moved up at the end of the
// list so that the window is full, and enough for a window with room for fit.
export function drawnRows(from: number, fit: number, n: number): [number, number] {
  const start = Math.min(from, Math.max(0, n - fit));
  return [start, Math.min(n, start + fit + 5 + 2 * SPARE)];
}

// rowShift is how many rows the ones being read moved down from one list to
// the next: by the first of keep that is in both; 0 when none is.
export function rowShift(was: ListRow[], now: ListRow[], keep: (string | undefined)[]): number {
  const next = new Map(now.map((x, i) => [x.key, i]));
  const key = keep.find((k) => k !== undefined && next.has(k));
  const before = key === undefined ? -1 : was.findIndex((x) => x.key === key);
  return before < 0 ? 0 : next.get(key!)! - before;
}

// AppTotal is one app of the By app view ("" for an unknown one).
export interface AppTotal {
  app: string;
  active: number;
  requests: number;
  up: number;
  down: number;
  upBps: number;
  downBps: number;
}

// appTotals sums requests by app: open connections, live speed (the open
// ones' speeds added up) and bytes. Sorted by speed (then open connections,
// then bytes) or by bytes, as GET /v1/requests/apps does.
export function appTotals(rs: Request[], sort: "speed" | "total"): AppTotal[] {
  const by = new Map<string, AppTotal>();
  for (const r of rs) {
    const app = r.app ?? "";
    let a = by.get(app);
    if (!a) by.set(app, (a = { app, active: 0, requests: 0, up: 0, down: 0, upBps: 0, downBps: 0 }));
    a.requests++;
    a.up += r.upload;
    a.down += r.download;
    if (r.active) {
      a.active++;
      a.upBps += r.up_bps ?? 0;
      a.downBps += r.down_bps ?? 0;
    }
  }
  const total = (a: AppTotal) => a.up + a.down;
  const now = (a: AppTotal) => a.upBps + a.downBps;
  return [...by.values()].sort((a, b) => (sort === "total" ? total(b) - total(a) || now(b) - now(a) : now(b) - now(a) || b.active - a.active || total(b) - total(a)));
}
