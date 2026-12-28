// Renders the README's desktop screenshot from the built UI
// (internal/webui/dist) in Chromium, with fixture data only: a real daemon
// with six fixture lines that point at a local port nobody listens on, and
// the live parts (traffic, latency, places, apps online, the network check,
// the subscription) answered from fixtures below. Then draws the window: a
// rounded panel with a soft shadow, as the desktop app's window.
//
//   make build
//   node scripts/readme-hero/desktop.cjs --lang zh --out docs/assets/linker-home.png
//   node scripts/readme-hero/desktop.cjs --lang en --theme dark --out /tmp/home-dark.png
//
// --lang en | zh | zh-TW; --theme light | dark. Needs Playwright (Chromium)
// and Pillow (python3) for the window frame. Touches no real profile.
const { chromium } = require("playwright");
const { spawn, execFileSync } = require("child_process");
const fs = require("fs");
const http = require("http");
const net = require("net");
const os = require("os");
const path = require("path");

const ROOT = path.resolve(__dirname, "..", "..");
const DIST = path.join(ROOT, "internal", "webui", "dist");
const BIN = path.join(ROOT, "bin", process.platform === "win32" ? "linker.exe" : "linker");
// The window as in the screenshot it replaces: 1198 x 858 at 2x.
const VIEW = { width: 1198, height: 858 };

const args = Object.fromEntries(
  process.argv.slice(2).reduce((acc, a, i, all) => (a.startsWith("--") ? [...acc, [a.slice(2), all[i + 1]]] : acc), []),
);
const LANG = args.lang || "en";
const THEME = args.theme || "light";
const OUT = path.resolve(args.out || `linker-home-${LANG}-${THEME}.png`);

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const freePort = () =>
  new Promise((resolve) => {
    const s = net.createServer().listen(0, "127.0.0.1", () => {
      const p = s.address().port;
      s.close(() => resolve(p));
    });
  });

// The six lines of every Linker screenshot (ios/Screenshots/Fixtures.swift).
const LINES = [
  { name: "Tokyo 01", country: "JP", city: "Tokyo", ms: 46 },
  { name: "Tokyo 02", country: "JP", city: "Tokyo", ms: 58 },
  { name: "Hong Kong 01", country: "HK", city: "Hong Kong", ms: 71 },
  { name: "Singapore 01", country: "SG", city: "Singapore", ms: 94 },
  { name: "Los Angeles 01", country: "US", city: "Los Angeles", ms: 168 },
  { name: "Frankfurt 01", country: "DE", city: "Frankfurt am Main", ms: 212 },
];

function fixtures() {
  const now = new Date().toISOString();
  const ago = (s) => new Date(Date.now() - s * 1000).toISOString();
  const history = Array.from({ length: 60 }, (_, i) => ({
    up: Math.round(2600 + 900 * Math.cos(i / 5)),
    down: Math.max(0, Math.round(520000 + 380000 * Math.sin(i / 6) + ((i * 7919) % 160000))),
  }));
  return {
    "/v1/traffic": { running: true, up_bps: 3072, down_bps: 649216, up_total: 41628467, down_total: 1825361100, connections: 23, history },
    "/v1/delays": { delays: Object.fromEntries(LINES.map((l) => [l.name, { ms: l.ms, at: now }])) },
    "/v1/regions": Object.fromEntries(LINES.map((l, i) => [l.name, { country: l.country, city: l.city, ip: `203.0.113.${10 + i}`, checked_at: now }])),
    "/v1/apps": {
      apps: [
        { name: "Safari", path: "/Applications/Safari.app", match: "Safari", last_seen: ago(2), via: "Tokyo 01" },
        { name: "Slack", path: "/Applications/Slack.app", match: "Slack", last_seen: ago(5), via: "DIRECT" },
        { name: "Spotify", path: "/Applications/Spotify.app", match: "Spotify", last_seen: ago(8), via: "Tokyo 01" },
        { name: "Visual Studio Code", path: "/Applications/Visual Studio Code.app", match: "Code", last_seen: ago(12), via: "Singapore 01" },
        { name: "Mail", path: "/Applications/Mail.app", match: "Mail", last_seen: ago(30), via: "Tokyo 02" },
      ],
    },
    "/v1/diagnose": {
      verdict: "ok",
      local: { target: "Wi-Fi", samples: 10, lost: 0, avg_ms: 8, jitter_ms: 2, bad: false },
      line: { samples: 6, lost: 0, avg_ms: 49, jitter_ms: 6, bad: false },
      node: "Tokyo 01",
      checked_at: now,
    },
    "/v1/subscriptions": [{ name: "Coastline", url: "https://sub.example.com/…", interval: "12h0m0s", nodes: 6, updated_at: ago(3600) }],
    "/v1/update": { current: "dev", latest: "dev", available: false },
  };
}

(async () => {
  if (!fs.existsSync(BIN)) throw new Error(`no ${BIN}: run make build`);
  if (!fs.existsSync(path.join(DIST, "index.html"))) throw new Error("no internal/webui/dist: run make web");
  const home = fs.mkdtempSync(path.join(os.tmpdir(), "linker-readme-"));
  const [apiPort, mixedPort, deadPort] = await Promise.all([freePort(), freePort(), freePort()]);
  const proxies = LINES.map((l) => `  - {name: ${l.name}, type: shadowsocks, server: 127.0.0.1, port: ${deadPort}, method: aes-128-gcm, password: fixture}`).join("\n");
  fs.writeFileSync(
    path.join(home, "profile.yaml"),
    `mode: rule\nlisten: 127.0.0.1:${mixedPort}\nproxies:\n${proxies}\ngroups:\n  - {name: Proxy, type: select, proxies: [${LINES.map((l) => l.name).join(", ")}, DIRECT]}\nrules:\n  - MATCH,Proxy\n`,
    { mode: 0o600 },
  );
  const daemon = spawn(BIN, ["--home", home, "daemon", "run", "--addr", `127.0.0.1:${apiPort}`], {
    env: { ...process.env, HOME: home, USERPROFILE: home, LINKER_HOME: "", LINKER_SECRETS: "file", LINKER_UPDATE_API: "http://127.0.0.1:9/none" },
    stdio: "ignore",
  });
  const epFile = path.join(home, "daemon.json");
  for (let i = 0; i < 100 && !fs.existsSync(epFile); i++) await sleep(100);
  const ep = JSON.parse(fs.readFileSync(epFile, "utf8"));
  const daemonFetch = (p, opts = {}) =>
    fetch(`http://127.0.0.1:${apiPort}${p}`, { ...opts, headers: { ...(opts.headers || {}), authorization: `Bearer ${ep.token}`, "content-type": "application/json" } });
  await daemonFetch("/v1/core/start", { method: "POST", body: "{}" });
  await daemonFetch("/v1/groups/select", { method: "POST", body: JSON.stringify({ group: "Proxy", member: "Tokyo 01" }) });

  const fx = fixtures();
  const browser = await chromium.launch({ args: ["--no-proxy-server"] });
  try {
    const ctx = await browser.newContext({ viewport: VIEW, deviceScaleFactor: 2, colorScheme: THEME, locale: LANG === "en" ? "en-US" : LANG === "zh-TW" ? "zh-TW" : "zh-CN" });
    await ctx.addInitScript(
      ([lang]) => {
        localStorage.setItem("linker.lang", lang);
        localStorage.setItem("linker.onboarding", "done");
      },
      [LANG === "zh" ? "zh" : LANG],
    );
    const page = await ctx.newPage();
    await page.route("**/*", async (route) => {
      const req = route.request();
      const u = new URL(req.url());
      if (u.pathname.startsWith("/v1/")) {
        if (fx[u.pathname]) return route.fulfill({ json: fx[u.pathname] });
        const r = await daemonFetch(u.pathname + u.search, { method: req.method(), body: req.postData() || undefined });
        let body = Buffer.from(await r.arrayBuffer());
        // As on a Mac with the Linker Helper installed: no Linux
        // "start the helper by hand" hint under Enhanced mode.
        if (u.pathname === "/v1/status" && r.ok) {
          const st = JSON.parse(body.toString());
          st.helper = "ready";
          delete st.helper_setup;
          body = Buffer.from(JSON.stringify(st));
        }
        return route.fulfill({ status: r.status, body, contentType: r.headers.get("content-type") || "application/json" });
      }
      let file = path.join(DIST, decodeURIComponent(u.pathname));
      if (!file.startsWith(DIST) || !fs.existsSync(file) || fs.statSync(file).isDirectory()) file = path.join(DIST, "index.html");
      const type = { ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png", ".woff2": "font/woff2" }[path.extname(file)] || "text/html";
      return route.fulfill({ body: fs.readFileSync(file), contentType: type });
    });
    await page.goto("http://linker.test/");
    await page.waitForTimeout(3000);
    const raw = OUT.replace(/\.png$/, "") + ".raw.png";
    await page.screenshot({ path: raw });
    // The window: rounded corners and a soft shadow, on the same canvas as
    // the screenshot it replaces (2560 x 1880, the window at 82, 82).
    execFileSync("python3", [path.join(__dirname, "window.py"), raw, OUT], { stdio: "inherit" });
    fs.unlinkSync(raw);
  } finally {
    await browser.close();
    daemon.kill("SIGTERM");
  }
})().catch((e) => {
  console.error(e);
  process.exit(1);
});
