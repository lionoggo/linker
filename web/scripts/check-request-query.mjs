// Runs web/src/requests.ts on the search cases the daemon's tests use
// (internal/daemon/testdata/request_query.json), so the page and the API
// search the same way. node scripts/check-request-query.mjs
import { readFileSync } from "node:fs";
import { build } from "esbuild";

const out = await build({ entryPoints: [new URL("../src/requests.ts", import.meta.url).pathname], bundle: true, format: "esm", write: false, platform: "node" });
const mod = await import("data:text/javascript;base64," + Buffer.from(out.outputFiles[0].text).toString("base64"));
const tc = JSON.parse(readFileSync(new URL("../../internal/daemon/testdata/request_query.json", import.meta.url), "utf8"));
let bad = 0;
for (const c of tc.cases) {
  const got = tc.requests.filter((r) => mod.matchQuery(mod.parseQuery(c.q), r)).map((r) => r.id);
  if (JSON.stringify(got) !== JSON.stringify(c.want)) {
    console.error(`q ${JSON.stringify(c.q)}: ${JSON.stringify(got)}, want ${JSON.stringify(c.want)}`);
    bad++;
  }
}
const r = (id, host, via, extra = {}) => ({ id, host, dest_port: "443", process: "/usr/bin/curl", chain: ["Proxy", via], ...extra });
const folded = mod.collapseRequests([r("1", "a", "hk"), r("2", "a", "hk"), r("3", "a", "jp"), r("4", "a", "jp", { active: true }), r("5", "a", "hk")]);
const fs = folded.map((x) => `${x.id}×${x.count ?? 0}`).join(",");
if (fs !== "1×2,3×0,4×0,5×0") {
  console.error("collapse:", fs);
  bad++;
}
if (bad) process.exit(1);
console.log(`ok: ${tc.cases.length} search cases, collapse`);
