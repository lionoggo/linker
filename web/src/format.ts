export function bytes(n: number): string {
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(1)} GB`;
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MB`;
  if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(n >= 10 << 10 ? 0 : 1)} KB`;
  return `${n} B`;
}

export function speed(bps: number): string {
  return `${bytes(bps)}/s`;
}

export function appName(path?: string): string {
  if (!path) return "";
  const base = path.split(/[\\/]/).pop() ?? path;
  // /Applications/Foo.app/Contents/MacOS/Foo -> Foo
  const m = path.match(/([^/]+)\.app\//);
  return m ? m[1] : base.replace(/\.exe$/i, "");
}

export function age(iso: string): string {
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 60) return `${Math.floor(s)}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  return `${Math.floor(s / 3600)}h`;
}

// processRuleName is the name PROCESS-NAME rules match: the executable's
// file name (Foo for /Applications/Foo.app/Contents/MacOS/Foo, chrome.exe on Windows).
export function processRuleName(path?: string): string {
  if (!path) return "";
  return path.split(/[\\/]/).pop() ?? path;
}

const twoPartTLDs = new Set(["co.uk", "com.cn", "com.hk", "com.tw", "co.jp", "com.au", "net.cn", "org.cn", "co.kr", "com.sg"]);

// siteOf returns the registrable domain: api.openai.com -> openai.com.
export function siteOf(host: string): string {
  if (!host || /^[\d.:]+$/.test(host)) return host;
  const parts = host.toLowerCase().split(".");
  if (parts.length <= 2) return parts.join(".");
  const last2 = parts.slice(-2).join(".");
  return twoPartTLDs.has(last2) ? parts.slice(-3).join(".") : last2;
}

// cutMiddle returns text, or text without its middle when it does not fit:
// what tells similar line names apart is often at their end.
export function cutMiddle(text: string, fits: (s: string) => boolean): string {
  if (fits(text)) return text;
  // Whole characters as people see them: a flag or an accent is not split.
  const chars = typeof Intl.Segmenter === "function" ? Array.from(new Intl.Segmenter().segment(text), (s) => s.segment) : Array.from(text);
  // Keeps n characters, the odd one at the end.
  const cut = (n: number) => chars.slice(0, Math.floor(n / 2)).join("").trimEnd() + "…" + chars.slice(chars.length - Math.ceil(n / 2)).join("").trimStart();
  let best = 0;
  let low = 1;
  let high = chars.length - 1;
  while (low <= high) {
    const n = Math.floor((low + high) / 2);
    if (fits(cut(n))) {
      best = n;
      low = n + 1;
    } else {
      high = n - 1;
    }
  }
  return cut(best);
}
