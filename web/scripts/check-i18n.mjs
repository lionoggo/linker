// Checks web/src/i18n.tsx: every language has every key once, counts take
// their plural form, and the system's languages pick one of ours.
// node scripts/check-i18n.mjs
import { readFileSync } from "node:fs";
import { build } from "esbuild";

const out = await build({
  entryPoints: [new URL("../src/i18n.tsx", import.meta.url).pathname],
  bundle: true, format: "esm", write: false, platform: "node", external: ["react", "react/jsx-runtime"],
  // Only the pure functions are used here; React stays out.
  plugins: [{ name: "no-react", setup(b) {
    b.onResolve({ filter: /^react/ }, (a) => ({ path: a.path, namespace: "stub" }));
    b.onLoad({ filter: /.*/, namespace: "stub" }, () => ({ contents: "const f = () => ({}); export const createContext = f, useCallback = f, useContext = f, useEffect = f, useState = f, jsx = f, jsxs = f, Fragment = f;" }));
  } }],
});
const { format, systemLang, dateLocale, isZh, chain } = await import("data:text/javascript;base64," + Buffer.from(out.outputFiles[0].text).toString("base64"));
let bad = 0;
const wrongNames = [];
const same = (got, want, what) => {
  if (got === want) return;
  console.error(`${what}: ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
  bad++;
};
const en = "{n, plural, one {# line} other {# lines}}";
for (const [n, want] of [[0, "0 lines"], [1, "1 line"], ["1", "1 line"], [21, "21 lines"]]) same(format(en, { n }), want, `en ${n}`);
for (const [tags, want] of [[["en-GB", "zh"], "en"], [["zh-Hant-HK"], "zh-TW"], [["zh-CN", "en"], "zh"], [["fr", "de"], "en"], [["ru-RU", "zh-CN"], "zh"], [["fa-IR"], "en"], [[], "en"]])
  same(systemLang(tags), want, `system ${tags}`);
same(["en", "zh", "zh-TW"].map(dateLocale).join(), "en-US,zh-CN,zh-TW", "dates");
same(format("{a}", { a: "1.2 GB" }), "1.2 GB", "values");
same(chain(["A", "B"]), "A → B", "path");
same([isZh("en"), isZh("zh"), isZh("zh-TW")].join(), "false,true,true", "isZh");

// The dictionaries, read as text: a key twice in one is a silent overwrite
// (tsc catches it only while the file type-checks), and a value with a
// {name} the English does not have would show it raw.
const src = readFileSync(new URL("../src/i18n.tsx", import.meta.url), "utf8");
const dicts = Object.fromEntries(["en", "zh", "zhTW"].map((d) => {
  const from = src.search(new RegExp(`^const ${d}\\b.*\\{$`, "m"));
  const body = src.slice(from, src.indexOf("\n};", from));
  const seen = new Map();
  for (const m of body.matchAll(/^  "([^"]+)":\s*("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')/gm)) {
    if (seen.has(m[1])) same(m[1], undefined, `twice in ${d}`);
    seen.set(m[1], m[2]);
  }
  return [d, seen];
}));
const names = (v) => new Set([...v.matchAll(/\{(\w+)[,}]/g)].map((m) => m[1]));
for (const d of ["zh", "zhTW"]) {
  for (const [k, v] of dicts.en) {
    if (!dicts[d].has(k)) same(undefined, k, `missing in ${d}`);
    else if ([...names(dicts[d].get(k))].some((n) => !names(v).has(n))) wrongNames.push(`${d} ${k}`);
  }
  for (const k of dicts[d].keys()) if (!dicts.en.has(k)) same(k, undefined, `only in ${d}`);
}
same(wrongNames.join(", "), "", "{names} the English does not have");
if (bad) process.exit(1);
console.log("ok: i18n");
