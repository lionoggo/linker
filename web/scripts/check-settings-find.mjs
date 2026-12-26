// Checks web/src/settingsFind.ts: the words the search in Settings knows.
// node scripts/check-settings-find.mjs
import { build } from "esbuild";

const out = await build({ entryPoints: [new URL("../src/settingsFind.ts", import.meta.url).pathname], bundle: true, format: "esm", write: false, platform: "node" });
const { finds, words } = await import("data:text/javascript;base64," + Buffer.from(out.outputFiles[0].text).toString("base64"));
let bad = 0;
const want = (q, keep, ...texts) => {
  if (finds(q, ...texts) === keep) return;
  console.error(`${JSON.stringify(q)} ${keep ? "misses" : "finds"} ${JSON.stringify(texts[0])}`);
  bad++;
};
want("", true, "anything");
want("TUN", true, "增强模式", words.tun);
want("虚拟网卡", true, "Enhanced mode", words.tun);
want("开机", true, "Launch at login", words.login);
want("開機", true, "登入時啟動", words.login);
want("tun", false, "An opportunity, fortunately"); // from the start of a word
want("dark mode", true, "Theme", words.theme); // every word, any order
want("dark dns", false, "Theme", words.theme);
want("ＤＮＳ", true, "DNS servers"); // full width
want("  Port ", true, "Local port");
want("开机", false, "Theme", words.theme);
if (bad) process.exit(1);
console.log("ok: settings search");
