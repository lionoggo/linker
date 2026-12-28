// Checks web/src/subs.ts: when the sidebar shows a dot on Subscriptions.
// node scripts/check-subs.mjs
import { build } from "esbuild";

const out = await build({ entryPoints: [new URL("../src/subs.ts", import.meta.url).pathname], bundle: true, format: "esm", write: false, platform: "node" });
const { subTroubles } = await import("data:text/javascript;base64," + Buffer.from(out.outputFiles[0].text).toString("base64"));
const sub = (extra) => ({ name: "A", url: "", nodes: 1, ...extra });
const plan = (alert, extra) => sub({ usage: { used: 1, total: 10, remaining: 9, alert, ...extra } });
const cases = [
  ["loading", undefined, []],
  ["fine", [sub(), plan(undefined)], []],
  ["expired", [plan("expired", { days_left: 0 })], [{ name: "A", kind: "expired" }]],
  ["exhausted", [plan("exhausted")], [{ name: "A", kind: "exhausted" }]],
  ["expiring", [plan("expiring", { days_left: 3 })], [{ name: "A", kind: "expiring", days: 3 }]],
  ["low", [plan("low", { remaining: 5 })], [{ name: "A", kind: "low", left: 5 }]],
  ["two failures", [sub({ last_error: "timeout", failures: 2 })], []],
  ["three failures", [sub({ last_error: "timeout", failures: 3 })], [{ name: "A", kind: "failing", times: 3 }]],
  ["works again", [sub({ failures: 3 })], []],
  ["both", [{ ...plan("expired"), last_error: "403", failures: 9 }], [{ name: "A", kind: "expired" }, { name: "A", kind: "failing", times: 9 }]],
];
let bad = 0;
for (const [what, subs, want] of cases) {
  const got = JSON.stringify(subTroubles(subs));
  if (got !== JSON.stringify(want)) {
    console.error(`${what}: ${got}, want ${JSON.stringify(want)}`);
    bad++;
  }
}
if (bad) process.exit(1);
console.log(`ok: ${cases.length} subscription dot cases`);
