// Checks web/src/format.ts cutMiddle: a long name loses its middle, not its end.
// node scripts/check-cut.mjs
import { build } from "esbuild";

const out = await build({ entryPoints: [new URL("../src/format.ts", import.meta.url).pathname], bundle: true, format: "esm", write: false, platform: "node" });
const { cutMiddle } = await import("data:text/javascript;base64," + Buffer.from(out.outputFiles[0].text).toString("base64"));
const cases = [
  ["fits", "Tokyo 01", 8, "Tokyo 01"],
  ["odd one at the end", "abcdefghij", 6, "ab…hij"],
  ["no spaces at the cut", "Tokyo Premium Line 01", 10, "Toky…ne 01"],
  ["one character", "abcdefghij", 2, "…j"],
  ["no room", "abcdefghij", 0, "…"],
  ["flags stay whole", "🇯🇵🇯🇵🇯🇵🇯🇵", 9, "🇯🇵…🇯🇵"],
];
let bad = 0;
for (const [what, text, room, want] of cases) {
  const got = cutMiddle(text, (s) => s.length <= room);
  if (got !== want) {
    console.error(`${what}: ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    bad++;
  }
}
if (bad) process.exit(1);
console.log(`ok: ${cases.length} name cutting cases`);
