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
