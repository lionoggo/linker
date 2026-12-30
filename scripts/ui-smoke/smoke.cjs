// UI smoke test: the built UI (internal/webui/dist) against a real daemon,
// in a real browser. Everything is local: a test home and ports, nodes that
// point at a closed local port, and a local stand-in for the update check.
//
//   make ui-smoke                 (builds bin/linker first)
//   node scripts/ui-smoke/smoke.cjs
//
// Environment:
//   LINKER_BIN    linker binary (default <repo>/bin/linker)
//   UI_SMOKE_DIR  work folder for the daemon home, screenshots and log.json
//                 (default: a new temporary folder; kept after the run)
//   UI_SMOKE_SHOTS=all  also screenshot pages that pass
//   UI_SMOKE_ONLY=<text>  run only the steps whose name contains it, while
//                 working on one (CI runs them all)
//   UI_SMOKE_DIST built UI to test (default <repo>/internal/webui/dist)
//   UI_SMOKE_DNS=1  only check named resolvers using an isolated Helper label
//   UI_SMOKE_WEB=1  test the LAN web UI instead (a router: daemon run
//                 --web-addr): sign in on its login page with a test
//                 password, run every check through the daemon's web
//                 address with that session, then sign out
//
// Prints PASS/FAIL per check and "RESULT pass=N fail=M"; exits 1 on any
// failure, 2 when it cannot start.
"use strict";
const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");
const http = require("node:http");
// Fixture lines point at closed local ports, each line its own: Linker
// skips a line that is already there under another name (the same
// server, port and password). base keeps each step's ports apart.
const cred = Buffer.from("aes-128-gcm:ui-smoke").toString("base64url");
const lines = (names, base) => names.map((n, i) => `ss://${cred}@127.0.0.1:${base + i}#${encodeURIComponent(n)}`).join("\n");
const net = require("node:net");
const { spawn } = require("node:child_process");

let chromium;
try {
  ({ chromium } = require("playwright"));
} catch {
  console.error("ui-smoke: playwright not found; run `npm ci` in scripts/ui-smoke (and `npx playwright install chromium`)");
  process.exit(2);
}

const ROOT = path.resolve(__dirname, "../..");
const BIN = process.env.LINKER_BIN || path.join(ROOT, "bin", "linker");
const DIST = path.resolve(process.env.UI_SMOKE_DIST || path.join(ROOT, "internal", "webui", "dist"));
const OUT = process.env.UI_SMOKE_DIR || fs.mkdtempSync(path.join(os.tmpdir(), "linker-ui-smoke-"));
const ALL_SHOTS = process.env.UI_SMOKE_SHOTS === "all";
const DNS_ONLY = process.env.UI_SMOKE_DNS === "1";
const WEB = !DNS_ONLY && process.env.UI_SMOKE_WEB === "1";
const ONLY = (process.env.UI_SMOKE_ONLY || "").toLowerCase(); // only the steps whose name has this
const WEB_PASSWORD = "ui-smoke-password"; // a fixture, not a secret

// Pages in sidebar order (web/src/App.tsx).
const PAGES = ["home", "locations", "rules", "requests", "devices", "agents", "settings", "policies", "stats", "logs", "subscriptions", "diagnostics", "backups", "profile", "audit"];
const WIDTHS = [1100, 860];
const THEMES = ["light", "dark"];

let pass = 0;
let fail = 0;
const log = { checks: [], console: [] };
const ok = (name) => {
  pass++;
  log.checks.push({ name, ok: true });
  console.log(`PASS ${name}`);
};
const bad = (name, why) => {
  fail++;
  log.checks.push({ name, ok: false, why });
  console.log(`FAIL ${name}${why ? `: ${why}` : ""}`);
};
const die = (msg) => {
  console.error(`ui-smoke: ${msg}`);
  process.exit(2);
};
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const slug = (s) => s.replace(/[^a-z0-9]+/gi, "-").replace(/^-|-$/g, "").toLowerCase();

// freePort finds a port for a program that starts later. Not one the
// system picks (listen(0)): that comes from the range outgoing connections
// use (32768 and up on Linux), so any connection could take it before the
// program does ("address already in use"). And above the fixture lines'
// ports (21000 to 26999, see lines()): a line on the same port as the first
// two is the same line, and importing it would skip it.
const givenPorts = new Set();
async function freePort() {
  for (let i = 0; i < 100; i++) {
    const port = 27000 + Math.floor(Math.random() * 5000);
    if (givenPorts.has(port)) continue;
    givenPorts.add(port);
    const free = await new Promise((resolve) => {
      const s = net.createServer();
      s.unref();
      s.on("error", () => resolve(false));
      s.listen(port, "127.0.0.1", () => s.close(() => resolve(true)));
    });
    if (free) return port;
  }
  throw new Error("no free port between 27000 and 32000");
}

function listen(server) {
  return new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(server.address().port)));
}

const TYPES = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png", ".woff2": "font/woff2", ".json": "application/json" };

async function main() {
  if (!fs.existsSync(BIN)) die(`no linker binary at ${BIN} (run make build)`);
  if (!fs.existsSync(path.join(DIST, "index.html"))) die(`no built UI in ${DIST} (run make web)`);
  const home = path.join(OUT, "home");
  const shots = path.join(OUT, "screenshots");
  fs.mkdirSync(home, { recursive: true });
  fs.mkdirSync(shots, { recursive: true });
  console.log(`ui-smoke: binary ${BIN}, output in ${OUT}`);

  // Local stand-in for the GitHub release API (update check).
  const updates = http.createServer((req, res) => {
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ tag_name: "v0.0.1", name: "v0.0.1", body: "", html_url: "http://127.0.0.1/", published_at: "2026-01-01T00:00:00Z", assets: [] }));
  });
  const updatesPort = await listen(updates);

  const [apiPort, mixedPort, deadPort, webPort] = await Promise.all([freePort(), freePort(), freePort(), freePort()]);
  // Nodes point at a local port nobody listens on: the core starts, but no
  // traffic leaves the machine. Passwords are fixtures, not secrets.
  fs.writeFileSync(
    path.join(home, "profile.yaml"),
    `mode: rule
listen: 127.0.0.1:${mixedPort}
proxies:
  - {name: Tokyo 01, type: shadowsocks, server: 127.0.0.1, port: ${deadPort}, method: aes-128-gcm, password: ui-smoke}
  - {name: US West, type: shadowsocks, server: 127.0.0.1, port: ${deadPort}, method: aes-128-gcm, password: ui-smoke}
groups:
  - {name: Proxy, type: select, proxies: [Tokyo 01, US West, DIRECT]}
  - {name: AI, type: select, proxies: [US West, Tokyo 01]}
rules:
  - SRC-IP-CIDR,192.0.2.23/32,DIRECT
  - PROCESS-NAME,Telegram,Proxy
  - DOMAIN-SUFFIX,example.com,AI
  - AND,((DOMAIN-SUFFIX,example.net),(NETWORK,udp)),REJECT
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - MATCH,Proxy
`,
    { mode: 0o600 },
  );

  // Data used so far: two days and three hours, by app, line and LAN
  // device (192.0.2.x stands in for phones on the LAN), with more apps than
  // the ranking shows so "Other" appears.
  {
    const pad = (n) => String(n).padStart(2, "0");
    const date = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
    const now = new Date();
    const yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
    const MB = 1 << 20;
    const bucket = (k) => {
      const apps = { Safari: [k * 3 * MB, k * 90 * MB], Telegram: [k * MB, k * 25 * MB], Slack: [k * MB, k * 8 * MB] };
      for (let i = 1; i <= 12; i++) apps[`helper-${i}`] = [k * 10000, k * (13 - i) * 100000];
      return {
        apps,
        vias: { "Tokyo 01": [k * 4 * MB, k * 100 * MB], DIRECT: [k * MB, k * 24 * MB] },
        devices: { "192.0.2.20": [k * MB, k * 30 * MB], "192.0.2.21": [k * 100000, k * 2 * MB] },
      };
    };
    // Hourly detail for the start day and the day after. The page's
    // "Today" is the daemon's local day when the Data usage step runs, not
    // when this fixture is written: a run that crosses midnight would
    // otherwise find no hours for the new day, show "No data" and no chart.
    const tomorrow = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
    const hours = {};
    for (const h of [Math.max(0, now.getHours() - 2), now.getHours()]) hours[`${date(now)}T${pad(h)}`] = bucket(1);
    for (const h of [0, 1]) hours[`${date(tomorrow)}T${pad(h)}`] = bucket(1);
    fs.writeFileSync(path.join(home, "stats.json"), JSON.stringify({ version: 2, days: { [date(yesterday)]: bucket(3), [date(now)]: bucket(2) }, hours }), { mode: 0o600 });
  }

  // Service check results kept from an earlier check (unlock.json), so the
  // Lines page has tags without asking any service: Tokyo 01 works with
  // Netflix in Japan and ChatGPT, Claude refuses it; US West has Netflix's
  // own titles only, YouTube Premium with limits, Claude, and Gemini gave
  // no answer.
  {
    const at = new Date(Date.now() - 60 * 60 * 1000).toISOString();
    const results = {
      "Tokyo 01": { netflix: { status: "available", region: "JP", checked_at: at }, chatgpt: { status: "available", region: "JP", checked_at: at }, claude: { status: "blocked", checked_at: at } },
      "US West": { netflix: { status: "partial", region: "US", checked_at: at }, claude: { status: "available", region: "US", checked_at: at }, "youtube-premium": { status: "partial", checked_at: at }, gemini: { status: "error", error: "timeout", checked_at: at } },
    };
    fs.writeFileSync(path.join(home, "unlock.json"), JSON.stringify({ results }), { mode: 0o600 });
  }

  const daemonLog = fs.openSync(path.join(OUT, "daemon.log"), "w");
  // A foreign application's configuration lives in a separate fake OS home.
  // Only the daemon receives this HOME; Playwright keeps its browser cache.
  const sourceHome = path.join(OUT, "source-home");
  const sourceData = path.join(sourceHome, "AppData", "Roaming");
  const sourceRoot = process.platform === "darwin"
    ? path.join(sourceHome, "Library", "Application Support", "io.github.clash-verge-rev.clash-verge-rev")
    : process.platform === "win32" ? path.join(sourceData, "io.github.clash-verge-rev.clash-verge-rev")
      : path.join(sourceHome, ".local", "share", "io.github.clash-verge-rev.clash-verge-rev");
  fs.mkdirSync(path.join(sourceRoot, "profiles"), { recursive: true });
  fs.writeFileSync(path.join(sourceRoot, "profiles.yaml"), "current: active\nitems:\n  - {uid: active, file: active.yaml, name: Migration fixture, type: local}\n  - {uid: broken, file: broken.yaml, name: Unreadable fixture, type: local}\n", { mode: 0o600 });
  const sourceFile = path.join(sourceRoot, "profiles", "active.yaml");
  const sourceBody = `proxies: [{name: Migration node, type: http, server: 127.0.0.1, port: ${deadPort}, username: fixture, password: migration-secret}]\nproxy-groups: [{name: Imported, type: select, proxies: [Migration node]}]\nrules: ["MATCH,Imported"]\n`;
  fs.writeFileSync(sourceFile, sourceBody, { mode: 0o600 });
  fs.writeFileSync(path.join(sourceRoot, "profiles", "broken.yaml"), "proxies: [", { mode: 0o600 });
  const sourceMTime = fs.statSync(sourceFile).mtimeMs;
  if (WEB) {
    const set = require("node:child_process").spawnSync(BIN, ["--home", home, "web", "password"], { input: `${WEB_PASSWORD}\n` });
    if (set.status !== 0) die(`linker web password failed: ${set.stdout}${set.stderr}`);
  }
  // A stand-in for Claude Code, found on PATH like the real one: the
  // assistant can hand chats to it (Linux and macOS only).
  const fakeBin = path.join(OUT, "fake-bin");
  fs.mkdirSync(fakeBin, { recursive: true });
  fs.writeFileSync(path.join(fakeBin, "claude"), FAKE_CLAUDE.replace("ARGS_FILE", JSON.stringify(path.join(OUT, "fake-claude-args.json"))), { mode: 0o755 });
  const daemonArgs = ["--home", home, "daemon", "run", "--addr", `127.0.0.1:${apiPort}`];
  if (DNS_ONLY) daemonArgs.push("--helper-label", `dev.linker.helper.ui-dns-${process.pid}`, "--no-updates");
  if (WEB) daemonArgs.push("--web-addr", `127.0.0.1:${webPort}`);
  const daemon = spawn(BIN, daemonArgs, {
    env: { ...process.env, HOME: sourceHome, USERPROFILE: sourceHome, APPDATA: sourceData, XDG_CONFIG_HOME: path.join(sourceHome, ".config"), LINKER_HOME: "", LINKER_SECRETS: "file" /* never a real keychain */, LINKER_UPDATE_API: `http://127.0.0.1:${updatesPort}/latest`, PATH: `${fakeBin}${path.delimiter}${process.env.PATH}` },
    stdio: ["ignore", daemonLog, daemonLog],
  });
  let daemonExit;
  daemon.on("exit", (code) => (daemonExit = code));
  const epFile = path.join(home, "daemon.json");
  for (let i = 0; i < 100 && !fs.existsSync(epFile) && daemonExit === undefined; i++) await sleep(100);
  if (!fs.existsSync(epFile)) die(`daemon did not start (see ${path.join(OUT, "daemon.log")})`);
  const ep = JSON.parse(fs.readFileSync(epFile, "utf8"));

  // The desktop app serves the UI and /v1 from one origin without a token;
  // this server does the same: dist files, and /v1 forwarded with the token.
  const ui = http.createServer((req, res) => {
    if (req.url.startsWith("/v1/")) {
      const up = http.request(
        { host: "127.0.0.1", port: apiPort, path: req.url, method: req.method, headers: { ...req.headers, host: `127.0.0.1:${apiPort}`, authorization: `Bearer ${ep.token}` } },
        (r) => {
          res.writeHead(r.statusCode, r.headers);
          r.pipe(res);
        },
      );
      up.on("error", (e) => {
        res.writeHead(502);
        res.end(String(e));
      });
      req.pipe(up);
      return;
    }
    let file = path.normalize(path.join(DIST, decodeURIComponent(req.url.split("?")[0])));
    if (!file.startsWith(DIST) || !fs.existsSync(file) || fs.statSync(file).isDirectory()) file = path.join(DIST, "index.html");
    res.writeHead(200, { "Content-Type": TYPES[path.extname(file)] || "application/octet-stream" });
    fs.createReadStream(file).pipe(res);
  });
  const uiPort = await listen(ui);
  let base = `http://127.0.0.1:${uiPort}`;
  let cookie = ""; // the web UI's session (UI_SMOKE_WEB)
  const api = async (method, p, body) => {
    const headers = body ? { "Content-Type": "application/json" } : {};
    if (cookie) Object.assign(headers, { Cookie: cookie, Origin: base });
    const r = await fetch(base + p, { method, headers, body: body ? JSON.stringify(body) : undefined });
    const data = await r.json().catch(() => undefined);
    if (!r.ok) throw new Error(`${method} ${p}: ${r.status} ${data?.message ?? ""}`);
    return data;
  };

  // Start the core so pages render in the connected state.
  try {
    await api("POST", "/v1/core/start", {});
    ok("core starts with local-only nodes");
  } catch (e) {
    bad("core starts with local-only nodes", e.message);
  }

  englishCounts();
  const browser = await chromium.launch({ args: ["--no-proxy-server"] });
  tolerateGoneRequests(browser);
  const started = Date.now();
  try {
    if (WEB) {
      base = `http://127.0.0.1:${webPort}`;
      for (let i = 0; i < 50; i++) {
        if (await fetch(base + "/v1/web/state").then(() => true, () => false)) break;
        await sleep(100);
      }
      const session = await webSignIn(browser, base, shots);
      if (!session) throw new Error("web sign-in failed; nothing else to test");
      cookie = `${session.name}=${session.value}`;
      // Every page below runs in a browser signed in with this session.
      const newContext = browser.newContext.bind(browser);
      browser.newContext = async (opts) => {
        const ctx = await newContext(opts);
        await ctx.addCookies([session]);
        return ctx;
      };
    }
    if (DNS_ONLY) {
      await namedDNS(browser, base, api, shots);
    } else {
      for (const theme of THEMES) for (const width of WIDTHS) await sweep(browser, base, theme, width, shots);
      await accentChecks(browser, base, api, shots);
      await homeCards(browser, base, api, shots);
      await overviewText(browser, base, api, shots);
      await interactions(browser, base, api, shots);
      await settingsTabs(browser, base, api, shots);
      await languageAndKeys(browser, base, api, shots);
      await ruleSets(browser, base, api, shots);
      await listenersAndSubRules(browser, base, api, shots);
      await desktopGateway(browser, base, api, shots);
      await assistantChecks(browser, base, api, shots);
      if (fs.readFileSync(sourceFile, "utf8") !== sourceBody || fs.statSync(sourceFile).mtimeMs !== sourceMTime) bad("migration source stays read-only", "source bytes or modification time changed");
      else ok("migration source stays read-only");
      if (ALL_SHOTS) await sidebarShots(browser, base, shots);
    }
    if (WEB) await webSignOut(browser, base, shots);
  } finally {
    await browser.close();
    try {
      await api("POST", "/v1/core/stop", {});
    } catch {
      // the daemon is going away anyway
    }
    daemon.kill("SIGTERM");
    ui.close();
    updates.close();
  }
  fs.writeFileSync(path.join(OUT, "log.json"), JSON.stringify(log, null, 2));
  console.log(`ui-smoke: browser checks took ${((Date.now() - started) / 1000).toFixed(1)}s`);
  console.log(`RESULT pass=${pass} fail=${fail}`);
  process.exit(fail === 0 && pass > 0 ? 0 : 1);
}

async function namedDNS(browser, base, api, shots) {
  const ctx = await browser.newContext({ viewport: { width: 1000, height: 820 } });
  const endpoint = `https://127.0.0.1:${await freePort()}`;
  const privatePath = "/fixture-resolver-path";
  const domain = "named-dns.test";
  const resolver = "test-doh";
  try {
    await ctx.route("**/*", (r) => new URL(r.request().url()).origin === base ? r.continue() : r.abort());
    await ctx.addInitScript(() => {
      localStorage.setItem("linker.lang", "en");
      localStorage.setItem("linker.onboarding", "done");
    });
    const page = await ctx.newPage();
    const problems = watch(page, () => "named DNS");
    await page.goto(`${base}/#settings`);
    await settingsTab(page, "dns");
    const settings = settingsPanel(page, "dns");
    const form = settings.locator("form");
    const editor = (name) => form.getByRole("textbox", { name, exact: true });
    const add = settings.getByRole("button", { name: "Add", exact: true });
    const save = async (action) => {
      const [response] = await Promise.all([
        page.waitForResponse((r) => r.url().endsWith("/v1/settings") && r.request().method() === "PATCH", { timeout: 8000 }),
        action(),
      ]);
      if (!response.ok()) throw new Error(`saving DNS settings returned HTTP ${response.status()}`);
    };
    await step(page, problems, shots, "DNS: add a named resolver; do not reveal the URL path", async () => {
      await settings.getByRole("button", { name: /^Named DNS resolvers/ }).click();
      await editor("Resolver name").fill(resolver);
      await editor("DNS server").fill(endpoint + privatePath);
      await editor("Outbound policy").fill("AI");
      await save(() => add.click());
      await settings.getByText(endpoint + "/… · AI", { exact: true }).waitFor();
      const s = await api("GET", "/v1/settings");
      if (s.dns_servers?.[0].url !== endpoint + "/…" || JSON.stringify(s).includes(privatePath)) throw new Error("resolver URL was not masked");
    });
    await step(page, problems, shots, "DNS: reference the resolver and protect it from deletion", async () => {
      await settings.getByRole("button", { name: /^DNS by domain/ }).click();
      await settings.getByRole("textbox", { name: "Domains", exact: true }).fill(domain);
      await settings.getByRole("combobox", { name: "Resolver name", exact: true }).selectOption(resolver);
      await save(() => add.last().click());
      await settings.getByRole("button", { name: `Remove ${domain}`, exact: true }).waitFor();
      if (await settings.getByRole("button", { name: `Remove ${resolver}`, exact: true }).isEnabled()) throw new Error("resolver is removable while referenced");
    });
    await step(page, problems, shots, "DNS: a normalized domain edit replaces its policy in place", async () => {
      const setPolicy = async (match, named) => {
        await settings.getByRole("textbox", { name: "Domains", exact: true }).fill(match);
        await settings.getByRole("combobox", { name: "Resolver name", exact: true }).selectOption(named ? resolver : "");
        if (!named) await settings.getByRole("textbox", { name: "DNS server", exact: true }).last().fill("direct");
        await save(() => add.last().click());
        await settings.getByRole("button", { name: `Remove ${domain}`, exact: true }).waitFor();
      };
      await setPolicy(`+.${domain.toUpperCase()}.`, false);
      let s = await api("GET", "/v1/settings");
      if (s.dns_policy.length !== 1 || s.dns_policy[0].match !== domain || s.dns_policy[0].server !== "direct") throw new Error("domain edit appended instead of replacing");
      await settings.locator("button:not([disabled])").and(page.getByRole("button", { name: `Remove ${resolver}`, exact: true })).waitFor();
      await setPolicy(domain, true);
      s = await api("GET", "/v1/settings");
      if (s.dns_policy.length !== 1 || s.dns_policy[0].match !== domain || s.dns_policy[0].resolver !== resolver) throw new Error("named policy was not restored in place");
    });
    await step(page, problems, shots, "DNS: changing via requires the full URL; REJECT displays SERVFAIL", async () => {
      await settings.getByRole("button", { name: `Edit ${resolver}`, exact: true }).first().click();
      await editor("Outbound policy").fill("REJECT");
      const submit = form.getByRole("button", { name: `Edit ${resolver}`, exact: true });
      if (await submit.isEnabled()) throw new Error("retargeting is allowed with a hidden URL");
      await editor("DNS server").fill(endpoint + privatePath);
      await save(() => submit.click());
      await settings.getByText(endpoint + "/… · REJECT", { exact: true }).waitFor();
      await settings.getByRole("textbox", { name: "Look up a name" }).fill(domain);
      await settings.getByRole("button", { name: "Look up", exact: true }).click();
      await settings.getByText("— (SERVFAIL)", { exact: true }).waitFor();
      await settings.getByText(`${resolver} (${endpoint}/…) via REJECT`, { exact: true }).waitFor();
      if ((await settings.innerText()).includes(privatePath)) throw new Error("DNS lookup leaked its URL path");
    });
  } finally {
    await ctx.close();
  }
}

// webSignIn: the LAN web UI's sign-in page in both themes and widths, a
// wrong password, then the right one. Returns the session cookie.
async function webSignIn(browser, base, shots) {
  for (const theme of THEMES)
    for (const width of WIDTHS) {
      const ctx = await browser.newContext({ viewport: { width, height: 800 }, colorScheme: theme });
      const page = await ctx.newPage();
      const problems = watch(page, () => `web login ${theme} ${width}`);
      await page.goto(base + "/");
      await page.waitForSelector("#pw", { state: "visible" });
      if (new URL(page.url()).pathname === "/login") ok(`web ${theme} ${width}: signed out, / goes to the sign-in page`);
      else bad(`web ${theme} ${width}: signed out, / goes to the sign-in page`, page.url());
      const wide = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
      if (wide) bad(`web ${theme} ${width}: sign-in page fits`, "scrolls sideways");
      await page.screenshot({ path: path.join(shots, `web-login-${theme}-${width}.png`) });
      if (problems.length) bad(`web ${theme} ${width}: sign-in page without errors`, problems.join("; "));
      else ok(`web ${theme} ${width}: sign-in page without errors`);
      await ctx.close();
    }
  const ctx = await browser.newContext({ viewport: { width: 1100, height: 800 } });
  const page = await ctx.newPage();
  await page.goto(base + "/login");
  await page.fill("#pw", "not the password");
  await page.click("#go");
  await page.waitForFunction(() => document.getElementById("msg").textContent !== "");
  const msg = await page.textContent("#msg");
  if (/wrong password/i.test(msg)) ok("web: a wrong password is refused and said so");
  else bad("web: a wrong password is refused and said so", msg);
  await page.screenshot({ path: path.join(shots, "web-login-wrong.png") });
  await page.fill("#pw", WEB_PASSWORD);
  await Promise.all([page.waitForURL((u) => u.pathname === "/"), page.click("#go")]);
  await page.waitForSelector("nav, aside", { timeout: 15000 }).catch(() => {});
  const session = (await ctx.cookies()).find((c) => c.name === "linker_session");
  if (session && session.httpOnly && session.sameSite === "Strict") ok("web: signed in, HttpOnly SameSite=Strict session cookie");
  else bad("web: signed in, HttpOnly SameSite=Strict session cookie", JSON.stringify(session));
  const status = await page.evaluate(() => fetch("/v1/status").then((r) => r.status));
  if (status === 200) ok("web: the API answers the signed-in browser");
  else bad("web: the API answers the signed-in browser", String(status));
  await ctx.close();
  return session;
}

// webSignOut: Settings shows the web session; Sign out ends it, and the
// next API call sends the browser back to the sign-in page.
async function webSignOut(browser, base, shots) {
  const ctx = await browser.newContext({ viewport: { width: 1100, height: 800 } });
  const page = await ctx.newPage();
  await page.goto(base + "/#settings");
  const button = page.getByRole("button", { name: "Sign out" });
  try {
    await button.waitFor({ timeout: 15000 });
    ok("web: Settings offers Sign out");
  } catch {
    bad("web: Settings offers Sign out", "no button");
    await ctx.close();
    return;
  }
  await page.screenshot({ path: path.join(shots, "web-settings-signout.png") });
  await Promise.all([page.waitForURL((u) => u.pathname === "/login"), button.click()]);
  ok("web: Sign out goes to the sign-in page");
  const status = await page.evaluate(() => fetch("/v1/status").then((r) => r.status));
  if (status === 401) ok("web: after signing out the API refuses the browser");
  else bad("web: after signing out the API refuses the browser", String(status));
  await ctx.close();
}

// watch collects what a page reports: console errors, uncaught errors,
// failed or 5xx API requests.
function watch(page, where) {
  const problems = [];
  page.on("console", (m) => {
    if (m.type() === "error") problems.push(`console: ${m.text()}`);
    if (m.type() === "error" || m.type() === "warning") log.console.push({ where: where(), type: m.type(), text: m.text() });
  });
  page.on("pageerror", (e) => {
    problems.push(`pageerror: ${e.message}`);
    log.console.push({ where: where(), type: "pageerror", text: String(e.stack || e) });
  });
  page.on("requestfailed", (r) => {
    // Polls cut short by navigation are not failures.
    if (r.failure()?.errorText === "net::ERR_ABORTED") return;
    problems.push(`request failed: ${r.method()} ${new URL(r.url()).pathname} ${r.failure()?.errorText}`);
  });
  page.on("response", (r) => {
    if (r.status() >= 500) problems.push(`HTTP ${r.status()}: ${r.request().method()} ${new URL(r.url()).pathname}`);
  });
  return problems;
}

// tolerateGoneRequests: a stub that first asks the daemon (route.fetch) may
// still wait for it when its page reloads, closes or drops the stub. Its
// request is gone then, and answering it throws outside every step, which
// would end the whole run. Any other error in a stub still does.
const GONE = /Route is already handled|Request context disposed|response has been disposed|has been closed/;
function tolerateGoneRequests(browser) {
  const newContext = browser.newContext.bind(browser);
  browser.newContext = async (options) => {
    const ctx = await newContext(options);
    ctx.on("page", (page) => {
      const wrapped = new WeakMap(); // stub -> what is registered for it
      const route = page.route.bind(page);
      const unroute = page.unroute.bind(page);
      page.route = (url, stub, opts) => {
        const run = async (...args) => {
          try {
            await stub(...args);
          } catch (e) {
            if (!GONE.test(String(e?.message))) throw e;
          }
        };
        wrapped.set(stub, run);
        return route(url, run, opts);
      };
      page.unroute = (url, stub) => unroute(url, stub && (wrapped.get(stub) ?? stub));
    });
    return ctx;
  };
}

async function newPage(browser, base, theme, width, where) {
  const ctx = await browser.newContext({ viewport: { width, height: 800 }, colorScheme: theme });
  await ctx.addInitScript(
    ([th]) => {
      localStorage.setItem("linker.theme", th);
      localStorage.setItem("linker.lang", "en");
    },
    [theme],
  );
  const page = await ctx.newPage();
  const problems = watch(page, where);
  await page.goto(`${base}/#home`);
  await page.waitForSelector("main");
  return { ctx, page, problems };
}

// settingsTab opens a tab of Settings, on a page that shows Settings.
const settingsTab = (page, id) => page.locator(`[data-settings-tab="${id}"]`).click({ timeout: 8000 });
const settingsPanel = (page, id) => page.locator(`main [data-settings-panel="${id}"]`);

// overflow lists elements that scroll sideways: the page itself, or any
// element whose content is wider than it and may scroll.
function overflow(page) {
  return page.evaluate(() => {
    const out = [];
    const de = document.documentElement;
    if (de.scrollWidth > de.clientWidth + 1) out.push(`page ${de.scrollWidth}px > ${de.clientWidth}px`);
    for (const el of document.querySelectorAll("body *")) {
      const ox = getComputedStyle(el).overflowX;
      if ((ox === "auto" || ox === "scroll") && el.scrollWidth > el.clientWidth + 1) {
        const name = el.tagName.toLowerCase() + (el.className && typeof el.className === "string" ? "." + el.className.trim().split(/\s+/).slice(0, 3).join(".") : "");
        out.push(`${name} ${el.scrollWidth}px > ${el.clientWidth}px`);
      }
    }
    return out;
  });
}

// windowScroll reports when the window itself is taller than the viewport
// or has been scrolled: only the sidebar list and the page content may
// scroll, or the title bar and sidebar slide out of view.
function windowScroll(page) {
  return page.evaluate(() => {
    const out = [];
    const h = window.innerHeight;
    for (const [name, el] of [["page", document.documentElement], ["#root", document.getElementById("root")]]) {
      if (el && el.scrollHeight > h + 1) out.push(`vertical scroll: ${name} ${el.scrollHeight}px > ${h}px`);
    }
    if (window.scrollY || document.documentElement.scrollTop) out.push(`window scrolled by ${window.scrollY}px`);
    return out;
  });
}

// sidebarShots saves the sidebar, in Chinese, light and
// dark, for reviewing its layout by eye.
async function sidebarShots(browser, base, shots) {
  for (const theme of THEMES) {
    const ctx = await browser.newContext({ viewport: { width: 1100, height: 900 }, colorScheme: theme });
    await ctx.addInitScript(([th]) => {
      localStorage.setItem("linker.theme", th);
      localStorage.setItem("linker.lang", "zh");
    }, [theme]);
    const page = await ctx.newPage();
    await page.goto(`${base}/#rules`);
    await page.waitForSelector("main h1");
    await sleep(400);
    await page.screenshot({ path: path.join(shots, `sidebar-zh-${theme}.png`), clip: { x: 0, y: 0, width: 440, height: 900 } });
    await ctx.close();
  }
}

async function sweep(browser, base, theme, width, shots) {
  let current = "home";
  const { ctx, page, problems } = await newPage(browser, base, theme, width, () => `${current} ${theme} ${width}`);
  try {
    for (const id of PAGES) {
      current = id;
      const name = `${id} (${theme}, ${width})`;
      problems.length = 0;
      await page.evaluate((h) => (location.hash = h), id);
      await page.reload();
      await page.waitForSelector("main h1, main [role=alert]", { timeout: 8000 }).catch(() => {});
      await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
      await sleep(250);
      const found = [...problems];
      const crashed = await page.locator("text=Something went wrong").count();
      if (crashed) found.push("page shows its error screen");
      const active = await page.locator("nav [aria-current=page], aside [aria-current=page]").count();
      if (!active) found.push("no sidebar item is current");
      found.push(...(await overflow(page)).map((o) => `horizontal scroll: ${o}`));
      found.push(...(await windowScroll(page)));
      if (found.length) {
        bad(name, found.join("; "));
        await page.screenshot({ path: path.join(shots, `${slug(name)}.png`), fullPage: true });
      } else {
        ok(name);
        if (ALL_SHOTS) await page.screenshot({ path: path.join(shots, `${slug(name)}.png`) });
      }
    }
    current = "Surge import";
    await step(page, problems, shots, `Surge import preview (${theme}, ${width})`, async () => {
      await page.evaluate(() => localStorage.setItem("linker.loc.tab", "nodes"));
      await page.goto(`${base}/#locations`);
      await page.reload(); // The app reads its initial page from the hash on load.
      await page.locator("main [data-add-source]").click();
      await page.getByRole("menuitem", { name: "Lines by hand" }).click();
      const dialog = page.getByRole("dialog");
      const conf = [
        "[Proxy] // synthetic example",
        "Demo = http, 127.0.0.1, 18081, tfo=true, test-url=http://127.0.0.1/test",
        "[Proxy Group]",
        "Proxy = select, Demo, DIRECT",
        "[Rule]",
        "DOMAIN-SUFFIX,example.invalid,DIRECT",
        "FINAL,Proxy",
      ].join("\n");
      // Any file can be chosen: a filter greys out, on macOS, a .json
      // configuration or a subscription saved without an extension.
      if ((await dialog.locator("input[type=file]").getAttribute("accept")) !== null) throw new Error("the configuration file button filters files by extension");
      await dialog.locator("input[type=file]").setInputFiles({ name: "subscribe", mimeType: "application/octet-stream", buffer: Buffer.from("trojan://secret@127.0.0.1:18443#No Extension") });
      // The file is read asynchronously: wait for the box to fill.
      await until(async () => (await dialog.locator("textarea").inputValue()) === "trojan://secret@127.0.0.1:18443#No Extension", "a file without an extension filled the box");
      await dialog.locator("input[type=file]").setInputFiles({ name: "example.conf", mimeType: "text/plain", buffer: Buffer.from(conf) });
      await dialog.getByRole("status").filter({ hasText: "Detected Surge" }).waitFor();
      const apply = dialog.getByRole("button", { name: "Import", exact: true });
      if (await apply.isEnabled()) throw new Error("configuration import enabled before preview");
      await dialog.getByRole("button", { name: "Preview", exact: true }).click();
      await dialog.getByText("1 line · 1 group · 2 rules", { exact: true }).waitFor();
      if (!(await apply.isEnabled())) throw new Error("configuration import disabled after preview");
      await dialog.getByText(/tfo is not imported/).waitFor();
      await dialog.getByText(/test-url is not imported/).waitFor();
      const sideways = await overflow(page);
      if (sideways.length) throw new Error(sideways.join("; "));
      // Keep all four required review images even when the test passes.
      await page.screenshot({ path: path.join(shots, `surge-import-${theme}-${width}.png`) });
      await dialog.locator("textarea").fill(conf + "\n# edited");
      if (await apply.isEnabled()) throw new Error("editing retained a stale preview");
      // The first-run subscription shortcut shares this dialog; keep it
      // working when switching from a whole configuration back to a URL.
      await dialog.locator("textarea").fill("http://127.0.0.1:18081/subscription");
      await dialog.getByRole("button", { name: "Add as subscription", exact: true }).click();
      const subscription = page.getByRole("dialog");
      await subscription.locator("input").first().waitFor();
      if (await subscription.locator("input").first().inputValue() !== "http://127.0.0.1:18081/subscription") throw new Error("subscription shortcut lost the pasted URL");
      await subscription.getByRole("button", { name: "Close", exact: true }).click();
    });
    current = "Skipped lines";
    await step(page, problems, shots, `Skipped lines say why (${theme}, ${width})`, async () => {
      await page.evaluate(() => localStorage.setItem("linker.loc.tab", "nodes"));
      await page.goto(`${base}/#locations`);
      await page.reload();
      await page.locator("main [data-add-source]").click();
      await page.getByRole("menuitem", { name: "Lines by hand" }).click();
      const dialog = page.getByRole("dialog");
      const uuid = "8d5b1f3e-2c4a-4f1b-9e7d-6a0c3b2e1f00";
      const apply = dialog.getByRole("button", { name: "Import", exact: true });
      // Only lines Linker can't connect with (Trojan over XHTTP; Linker runs
      // XHTTP for VLESS only): the preview names each, in the app's words,
      // and never shows the link (the rest of it is the UUID).
      await dialog.locator("textarea").fill(`trojan://${uuid}@ru.example.com:443?type=xhttp&security=reality#RU XHTTP\ntrojan://${uuid}@nl.example.com:443?type=xhttp`);
      await dialog.getByRole("button", { name: "Preview", exact: true }).click();
      await dialog.getByText("RU XHTTP uses the XHTTP transport, which Linker can't connect with yet.", { exact: true }).waitFor();
      await dialog.getByText("trojan line to nl.example.com:443 uses the XHTTP transport, which Linker can't connect with yet.", { exact: true }).waitFor();
      // What the dialog shows, the pasted text in the box aside.
      const shown = await dialog.evaluate((d) => { const c = d.cloneNode(true); c.querySelectorAll("textarea").forEach((t) => t.remove()); return c.textContent; });
      if (shown.includes(uuid.slice(0, 8))) throw new Error("the import preview shows a UUID");
      if (await apply.isEnabled()) throw new Error("import enabled with nothing to import");
      await page.screenshot({ path: path.join(shots, `skipped-xhttp-${theme}-${width}.png`) });
      // An AmneziaWG configuration file imports as one line...
      const awg = "[Interface]\nPrivateKey = YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE=\nAddress = 10.8.0.2/32\nJc = 4\nJmin = 40\nJmax = 70\nS1 = 15\nS2 = 68\nH1 = 1020\nH2 = 2020\nH3 = 3020\nH4 = 4020\n\n[Peer]\nPublicKey = YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE=\nAllowedIPs = 0.0.0.0/0\nEndpoint = awg.example.com:51820\n";
      await dialog.locator("textarea").fill(awg);
      await dialog.getByRole("button", { name: "Preview", exact: true }).click();
      await dialog.getByText("1 line (WireGuard configuration)", { exact: true }).waitFor();
      if (!(await apply.isEnabled())) throw new Error("an AmneziaWG configuration cannot be imported");
      // ...but one that uses AmneziaWG 1.5's J1-J3 or Itime is skipped, saying why.
      await dialog.locator("textarea").fill(awg.replace("Jc = 4\n", "Jc = 4\nJ1 = <b 0xabcdef>\n"));
      await dialog.getByRole("button", { name: "Preview", exact: true }).click();
      await dialog.getByText("awg.example.com:51820 uses AmneziaWG 1.5 settings (J1–J3, Itime) that later versions dropped. Ask for an AmneziaWG 2.0 or newer configuration.", { exact: true }).waitFor();
      if (await apply.isEnabled()) throw new Error("import enabled for an AmneziaWG 1.5 configuration");
      await page.screenshot({ path: path.join(shots, `skipped-awg15-${theme}-${width}.png`) });
      // The same file as plain WireGuard imports as one line.
      await dialog.locator("textarea").fill(awg.replace(/^(Jc|Jmin|Jmax|S1|S2|H1|H2|H3|H4) = .*\n/gm, ""));
      await dialog.getByRole("button", { name: "Preview", exact: true }).click();
      await dialog.getByText("1 line (WireGuard configuration)", { exact: true }).waitFor();
      if (!(await apply.isEnabled())) throw new Error("a WireGuard configuration cannot be imported");
      await dialog.getByRole("button", { name: "Close", exact: true }).click();
    });
    current = "Migration preview";
    await step(page, problems, shots, `Migration preview (${theme}, ${width})`, async () => {
      await page.goto(`${base}/#backups`);
      await page.reload();
      await page.getByRole("button", { name: "Migrate from Surge / Clash", exact: true }).click();
      const dialog = page.getByRole("dialog");
      await dialog.getByText("Migration fixture", { exact: true }).waitFor();
      await dialog.getByText("The configuration or its index has an invalid format.", { exact: true }).waitFor();
      const radios = dialog.getByRole("radio");
      if ((await radios.first().evaluate((e) => getComputedStyle(e).appearance)) !== "none") throw new Error("a radio button drawn by the system");
      // The app's focus ring for keyboard users (this runs in both themes).
      await radios.first().focus();
      await page.keyboard.press("Tab");
      await page.keyboard.press("Shift+Tab");
      const ring = await radios.first().evaluate((e) => {
        const c = getComputedStyle(e);
        return { focused: e === document.activeElement, style: c.outlineStyle, width: c.outlineWidth };
      });
      if (!ring.focused || ring.style !== "solid" || ring.width !== "2px") throw new Error(`focused radio: ${JSON.stringify(ring)}`);
      if (await radios.count() !== 2 || await radios.nth(1).isEnabled()) throw new Error("unreadable source is selectable or missing");
      const apply = dialog.getByRole("button", { name: "Import", exact: true });
      if (await apply.isEnabled()) throw new Error("migration enabled without preview");
      await dialog.getByRole("button", { name: "Preview", exact: true }).click();
      await dialog.getByText("1 line · 1 group · 1 rule", { exact: true }).waitFor();
      if (!(await apply.isEnabled())) throw new Error("migration preview cannot be applied");
      if ((await page.content()).includes("migration-secret")) throw new Error("source credentials reached the UI");
      const sideways = await overflow(page);
      if (sideways.length) throw new Error(sideways.join("; "));
      await page.screenshot({ path: path.join(shots, `migration-${theme}-${width}.png`) });
      await dialog.getByRole("button", { name: "Check again", exact: true }).click();
      await dialog.getByText("Migration fixture", { exact: true }).waitFor();
      if (await apply.isEnabled()) throw new Error("checking sources retained a stale preview");
      await dialog.getByRole("button", { name: "Close", exact: true }).click();
    });
    current = "Dock icon setting (macOS app fixture)";
    await step(page, problems, shots, `Settings › Hide the Dock icon when the window is closed (${theme}, ${width})`, async () => {
      // The daemon here runs on Linux, where the setting is left out: the
      // macOS app's answer is simulated on top of the real one. What the
      // Dock does is checked on a Mac in Linker Preview.
      let dock = false;
      let sent;
      const fixture = async (route) => {
        if (route.request().method() === "PATCH") {
          sent = route.request().postDataJSON();
          if (typeof sent.hide_dock_icon === "boolean") dock = sent.hide_dock_icon;
          await route.fulfill({ json: { changed: true, summary: "settings changed", summary_code: "settings.changed" } });
          return;
        }
        const real = await (await route.fetch()).json();
        await route.fulfill({ json: { ...real, launch_silently: true, lightweight_window: false, hide_dock_icon: dock } });
      };
      await page.route("**/v1/settings", fixture);
      try {
        await page.goto(`${base}/#settings`);
        await page.reload();
        await settingsTab(page, "desktop");
        const sw = page.getByRole("switch", { name: "Hide the Dock icon when the window is closed", exact: true });
        await sw.waitFor();
        // Next to the lightweight window option, after it.
        const order = await page.getByRole("switch").evaluateAll((els) => els.map((el) => el.getAttribute("aria-label")));
        if (order.indexOf("Hide the Dock icon when the window is closed") !== order.indexOf("Free the window when closed") + 1) throw new Error(`not next to the lightweight window option: ${order.join(", ")}`);
        if ((await sw.getAttribute("aria-checked")) !== "false") throw new Error("on by default");
        await sw.click();
        await until(async () => sent && sent.hide_dock_icon === true, "the setting sent");
        if ("lightweight_window" in sent || "launch_silently" in sent) throw new Error("other window settings sent along");
        await until(async () => (await sw.getAttribute("aria-checked")) === "true", "switch on");
        await sw.scrollIntoViewIfNeeded();
        const sideways = await overflow(page);
        if (sideways.length) throw new Error(sideways.join("; "));
        await page.screenshot({ path: path.join(shots, `settings-dock-${theme}-${width}.png`) });
      } finally {
        await page.unroute("**/v1/settings", fixture);
      }
      // The real daemon (not macOS): no such row.
      await page.reload();
      await settingsTab(page, "desktop");
      await page.getByRole("switch", { name: "Open at login", exact: true }).waitFor();
      if (await page.getByRole("switch", { name: "Hide the Dock icon when the window is closed", exact: true }).count()) throw new Error("shown off macOS");
    });
    current = "Toasts stand out over the lines";
    await step(page, problems, shots, `Toasts, popovers, menus: edges, shadow and readable text (${theme}, ${width})`, async () => {
      const api = async (method, p, body) => {
        const r = await page.request.fetch(base + p, { method, headers: { Origin: base }, data: body });
        if (!r.ok()) throw new Error(`${method} ${p}: ${r.status()} ${await r.text()}`);
        return r.json();
      };
      const saved = await api("GET", "/v1/profile?secrets=true");
      const was = (await api("GET", "/v1/status")).groups.find((g) => g.name === "Proxy").selected;
      const places = ["Singapore", "Hong Kong", "Seoul", "Frankfurt", "London", "Paris", "Toronto", "Sydney"];
      const names = Array.from({ length: 24 }, (_, i) => `${i < 12 ? "Tokyo" : places[i % 8]} T${String(i + 1).padStart(2, "0")}`);
      const nodes = names.map((n, i) => `{name: ${n}, type: shadowsocks, server: 127.0.0.1, port: ${1200 + i}, method: aes-128-gcm, password: ui-smoke}`);
      const go = async (id) => {
        await page.goto(`${base}/#${id}`);
        await page.reload();
        await page.locator("main h1").first().waitFor();
        await sleep(300);
      };
      const refuse = (r) => r.fulfill({ status: 503, json: { error: "unavailable", message: "smoke: the speed test did not start", suggestion: "turn Linker on, then test again", retryable: true } });
      try {
        const yaml = saved.yaml
          .replace(/^proxies:\n( *)- /m, (_, ind) => `proxies:\n${nodes.map((n) => `${ind}- ${n}\n`).join("")}${ind}- `)
          .replace(/(- name: Proxy\n[\s\S]*?proxies:\n)( *)- /, (_, head, ind) => `${head}${names.map((n) => `${ind}- ${n}\n`).join("")}${ind}- `);
        await api("PUT", "/v1/profile", { revision: saved.revision, yaml });
        await page.evaluate(() => localStorage.setItem("linker.loc.tab", "nodes"));
        await page.goto(`${base}/#locations`);
        await page.reload();
        await page.route("**/v1/test", refuse);
        // A line chosen: a confirmation with Undo. A test refused: an error.
        await linesStill(page);
        await page.locator('main [data-line="Tokyo T03"]').click();
        await page.locator("[data-toast=ok]").first().waitFor();
        await page.getByRole("button", { name: "Test speed", exact: true }).click();
        await page.locator("[data-toast=error]").first().waitFor();
        // From the start of the list, with the pointer away from it.
        await page.mouse.move(5, 5);
        await page.evaluate(() => {
          let box = document.querySelector("main [data-line]");
          while (getComputedStyle(box).overflowY !== "auto") box = box.parentElement;
          box.scrollTop = 0;
        });
        await sleep(250);
        await page.screenshot({ path: path.join(shots, `toasts-${theme}-${width}.png`) });
        const bad = await floats(page, "[data-toast]");
        if ((await page.locator("[data-toast]").evaluateAll((els) => Math.min(...els.map((el) => el.getBoundingClientRect().left - el.parentElement.getBoundingClientRect().left)))) < 16)
          bad.push("the stack cuts the shadow off at the side");
        if (bad.length) throw new Error(bad.join("; "));
        const sideways = await overflow(page);
        if (sideways.length) throw new Error(sideways.join("; "));

        // Popovers, menus and hover notes stand out the same way.
        const weak = [];
        const look = async (name, open, sel) => {
          await open();
          await page.locator(sel).first().waitFor();
          await sleep(250);
          await page.screenshot({ path: path.join(shots, `float-${name}-${theme}-${width}.png`) });
          weak.push(...(await floats(page, sel)).map((x) => `${name}: ${x}`));
          await page.keyboard.press("Escape");
        };
        await go("locations");
        await page.locator("main [data-line]").first().waitFor();
        await look("filters", () => page.locator("main [data-filters-button]").click(), "main [role=dialog]");
        await look("add-source", () => page.locator("main [data-add-source]").click(), "main [role=menu]");
        await look("more", () => page.locator('main [data-source="profile"] [aria-haspopup=menu]').click(), "main [role=menu]");
        await go("stats");
        await look("chart-note", () => page.locator("main [data-chart] [aria-label]").last().hover({ force: true }), "main [data-chart-note]");
        if (weak.length) throw new Error(weak.join("; "));
      } finally {
        await page.unroute("**/v1/test", refuse);
        await api("POST", "/v1/groups/select", { group: "Proxy", member: was }).catch(() => {});
        const now = await api("GET", "/v1/profile");
        await api("PUT", "/v1/profile", { revision: now.revision, yaml: saved.yaml });
        const rest = problems.filter((p) => !/v1\/test|status of 503/.test(p));
        problems.length = 0;
        problems.push(...rest);
      }
    });
    current = "Global shortcut settings (desktop API fixture)";
    await step(page, problems, shots, `Global shortcuts: edit, conflict, clear and unsupported (${theme}, ${width})`, async () => {
      // Only the desktop API is simulated. This verifies UI behavior, not OS
      // registration; native delivery is checked separately in Linker Preview.
      let supported = true;
      let view = { supported: true, ready: true, bindings: {}, active: {}, errors: {} };
      await page.route("**/v1/app", (route) => route.fulfill({ json: { app: true, restart: false, hotkeys: supported } }));
      await page.route("**/v1/app/action", (route) => route.fulfill({ status: 204, body: "" }));
      // Settings now also asks about Clash URL registration. Like Preview,
      // this fixture has no system URL-handler registration to change.
      await page.route("**/v1/app/clash-links", (route) => route.fulfill({ json: { supported: false, on: false } }));
      await page.route("**/v1/app/hotkeys", async (route) => {
        if (route.request().method() === "PATCH") {
          const { action, key } = route.request().postDataJSON();
          if (key && Object.entries(view.bindings).some(([other, value]) => other !== action && value === key)) {
            await route.fulfill({ status: 409, json: { error: "conflict", message: "Shortcut already assigned to another action", retryable: false } });
            return;
          }
          delete view.bindings[action];
          delete view.active[action];
          if (view.action_errors) delete view.action_errors[action];
          if (view.warnings) delete view.warnings[action];
          if (key) view.bindings[action] = view.active[action] = key;
        }
        await route.fulfill({ json: view });
      });
      await page.goto(`${base}/#settings`);
      await page.reload();
      await settingsTab(page, "desktop");
      const section = page.getByRole("region", { name: "Global shortcuts", exact: true });
      await section.waitFor();
      if (await section.locator("input").count() !== 6) throw new Error("missing shortcut actions");
      for (const value of await section.locator("input").evaluateAll((els) => els.map((el) => el.value))) {
        if (value) throw new Error("shortcut bound by default");
      }
      const window = section.locator('[data-hotkey="window"]');
      await window.locator("input").fill("Ctrl+Alt+L");
      await window.getByRole("button", { name: "Apply", exact: true }).click();
      await window.getByText("Active", { exact: true }).waitFor();
      const rule = section.locator('[data-hotkey="mode_rule"]');
      await rule.locator("input").fill("Ctrl+Alt+L");
      await rule.getByRole("button", { name: "Apply", exact: true }).click();
      await rule.getByRole("alert").waitFor();
      if (!/already assigned/.test(await rule.innerText()) || view.bindings.mode_rule || view.bindings.window !== "Ctrl+Alt+L") throw new Error("conflict changed a saved binding");
      // Incoming native action feedback must not look like registration failure.
      view.bindings.system_proxy = view.active.system_proxy = "Ctrl+Alt+P";
      view.bindings.tun = view.active.tun = "Ctrl+Alt+T";
      view.warnings = { system_proxy: ["The core is not running; start it first."] };
      view.action_errors = { tun: "Helper unavailable" };
      const proxy = section.locator('[data-hotkey="system_proxy"]');
      const tun = section.locator('[data-hotkey="tun"]');
      await proxy.getByRole("status").waitFor();
      await tun.getByRole("alert").waitFor();
      if (await proxy.getByRole("alert").count() || !/Action notice/.test(await proxy.innerText())) throw new Error("warning shown as an error");
      if (!/The shortcut ran, but the action failed/.test(await tun.innerText()) || /Could not register or save/.test(await tun.innerText())) throw new Error("action failure labeled as registration failure");
      if (await tun.locator("input").getAttribute("aria-invalid") === "true") throw new Error("action failure invalidated the bound key");
      await tun.getByText("Active", { exact: true }).waitFor();
      // The deliberately refused PATCH may produce a browser console line.
      await sleep(200);
      problems.length = 0;
      await section.scrollIntoViewIfNeeded();
      const sideways = await overflow(page);
      if (sideways.length) throw new Error(sideways.join("; "));
      await page.screenshot({ path: path.join(shots, `settings-hotkeys-${theme}-${width}.png`) });
      await window.getByRole("button", { name: "Clear Show / hide window shortcut", exact: true }).click();
      await until(async () => !view.bindings.window && await window.locator("input").inputValue() === "", "shortcut cleared");
      await page.reload();
      await settingsTab(page, "desktop");
      await section.waitFor();
      if (await window.locator("input").inputValue() !== "") throw new Error("clear did not survive reload");
      supported = false;
      await page.reload();
      await page.waitForLoadState("networkidle");
      await settingsTab(page, "desktop");
      if (await page.getByRole("region", { name: "Global shortcuts", exact: true, includeHidden: true }).count()) throw new Error("unsupported platform exposed shortcut settings");
      // Keep the app fixture until this context closes: QuickLinkConfirm
      // continues polling while the desktop page is mounted.
    });
  } finally {
    await ctx.close();
  }
}

// step runs one interaction; a failure records a screenshot and the
// problems the page reported.
// floats says what keeps the floating things matching sel from standing out
// over the page: no visible edge, no deep shadow, or text hard to read on
// what is really behind it.
function floats(page, sel) {
  return page.evaluate((sel) => {
    const rgba = (c) => { const [r, g, b, a = 1] = (c.match(/[\d.]+/g) || [0, 0, 0, 0]).map(Number); return [r, g, b, a]; };
    const over = (top, base) => base.map((v, i) => (i > 2 ? 1 : top[i] * top[3] + v * (1 - top[3])));
    const lum = (c) => { const [r, g, b] = c.slice(0, 3).map((v) => ((v /= 255) <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)); return 0.2126 * r + 0.7152 * g + 0.0722 * b; };
    const out = [];
    for (const el of document.querySelectorAll(sel)) {
      const kind = el.dataset.toast || el.getAttribute("role") || el.tagName.toLowerCase();
      const css = getComputedStyle(el);
      const ring = css.boxShadow.match(/rgba?\([^)]*\) 0px 0px 0px 1px/);
      if (!ring || rgba(ring[0].split(")")[0])[3] < 0.12) out.push(`${kind}: no edge (${css.boxShadow})`);
      if (!/0px 10px 28px/.test(css.boxShadow)) out.push(`${kind}: no deep shadow`);
      const ground = rgba(css.backgroundColor);
      if (ground[3] < 1) out.push(`${kind}: see-through (${css.backgroundColor})`);
      for (const x of el.querySelectorAll("*")) {
        if (x.closest(":disabled, svg") || !x.getClientRects().length || ![...x.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim())) continue;
        const chain = [];
        for (let p = x; p !== el; p = p.parentElement) chain.unshift(rgba(getComputedStyle(p).backgroundColor));
        const back = chain.reduce((base, c) => over(c, base), ground);
        const [lo, hi] = [lum(over(rgba(getComputedStyle(x).color), back)), lum(back)].sort((p, q) => p - q);
        const c = (hi + 0.05) / (lo + 0.05);
        // The state red is one colour for the whole app: 4.09 on white.
        if (c < (x.closest(".text-bad") ? 4 : 4.5)) out.push(`${kind}: "${x.textContent.trim().slice(0, 30)}" contrast ${c.toFixed(2)}`);
      }
    }
    return out;
  }, sel);
}

async function step(page, problems, shots, name, fn) {
  if (ONLY && !name.toLowerCase().includes(ONLY)) return;
  problems.length = 0;
  try {
    await fn();
    await sleep(200);
    if (problems.length) throw new Error(problems.join("; "));
    ok(name);
  } catch (e) {
    bad(name, String(e.message || e));
    await page.screenshot({ path: path.join(shots, `${slug(name)}.png`), fullPage: true }).catch(() => {});
  }
}

// viaLinker sends one plain HTTP request for site through Linker's proxy
// port (listen, host:port). The lines point at a closed port, so the core
// answers 502 and closes the connection; a fresh connection per request
// (agent: false) keeps a later request from reusing that closing socket and
// being reset before it reaches Linker. A request that fails on the client
// side is logged with its host, so a lost request shows in the output.
function viaLinker(listen, site) {
  const host = listen.slice(0, listen.lastIndexOf(":"));
  const port = Number(listen.slice(listen.lastIndexOf(":") + 1));
  return new Promise((done) => {
    const req = http.request({ host, port, method: "GET", path: `http://${site}/`, headers: { host: site }, agent: false }, (res) => {
      res.resume();
      res.on("end", () => done(res.statusCode));
    });
    req.on("error", (e) => {
      console.log(`  request to ${site} through Linker failed: ${e.code || e.message}`);
      done();
    });
    req.setTimeout(3000, () => req.destroy(new Error("no answer in 3s")));
    req.end();
  });
}

// homeCards puts every card the UI offers on the home page through the
// card picker, saves it, and checks each one draws without its error note,
// in both widths; a screenshot of every card is kept for review
// (home-card-<id>-<width>.png). New cards are covered without changes
// here. Then the default page comes back.
async function homeCards(browser, base, api, shots) {
  for (const width of WIDTHS) {
    let current = `home cards ${width}`;
    const { ctx, page, problems } = await newPage(browser, base, "light", width, () => current);
    try {
      let ids = [];
      await step(page, problems, shots, `home cards: add every card (${width})`, async () => {
        await api("PATCH", "/v1/settings", { home_layout: { version: 1, cards: [] } });
        await page.reload();
        await page.getByText("Overview has no cards.").waitFor();
        await page.locator("main").getByRole("button", { name: "Add a card" }).last().click();
        const dialog = page.getByRole("dialog");
        await dialog.locator("[data-card-option]").first().waitFor();
        ids = await dialog.locator("[data-card-option]").evaluateAll((els) => els.map((e) => e.getAttribute("data-card-option")));
        if (ids.length < 8) throw new Error(`the picker offers ${ids.length} cards`);
        while (await dialog.locator("[data-card-option]").count()) await dialog.locator("[data-card-option]").first().getByRole("button", { name: "Add", exact: true }).click();
        await dialog.getByText("Every card is already on Overview.").waitFor();
        await dialog.getByRole("button", { name: "Close" }).click();
        // While arranging, every card's name shows in full, also on the
        // narrowest cards (their controls go on a line of their own).
        const cut = await page.locator("main [data-card-title]").evaluateAll((els) => els.filter((e) => e.scrollWidth > e.clientWidth + 1).map((e) => e.textContent));
        if (cut.length) throw new Error(`card names cut off while arranging: ${cut.join(", ")}`);
        await page.getByRole("button", { name: "Done", exact: true }).click();
        await until(async () => {
          const set = await api("GET", "/v1/settings");
          return set.home_layout && set.home_layout.cards.map((c) => c.id).join() === ids.join();
        }, "the layout to be saved");
      });
      await step(page, problems, shots, `home cards: every card draws (${width})`, async () => {
        await page.reload();
        await page.locator("main section[data-card]").first().waitFor();
        await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
        await sleep(400);
        const failed = await page.locator("main [data-card-failed]").count();
        if (failed) throw new Error(`${failed} card(s) show their error note`);
        for (const id of ids) {
          const card = page.locator(`main section[data-card="${id}"]`);
          if (!(await card.count())) throw new Error(`card ${id} is not on the page`);
          // A card with nothing to show is kept out of sight.
          if (await card.isVisible()) await card.screenshot({ path: path.join(shots, `home-card-${id}-${width}.png`) });
        }
        const sideways = await overflow(page);
        if (sideways.length) throw new Error(sideways.join("; "));
      });
      await step(page, problems, shots, `home cards: back to the default (${width})`, async () => {
        await api("PATCH", "/v1/settings", { home_layout_reset: true });
        await page.reload();
        await page.locator('main section[data-card="connection"]').waitFor();
        const set = await api("GET", "/v1/settings");
        if (set.home_layout) throw new Error("reset kept a layout");
      });
    } finally {
      await ctx.close();
    }
  }
}

// overviewText: on an arranged home page (optional cards, narrow ones too)
// no text on a card or at the foot of the sidebar is cut off, in the three
// languages and both widths, and looking at it leaves the saved layout as
// it was.
async function overviewText(browser, base, api, shots) {
  const sized = (list) => list.map((x) => ({ id: x.split(":")[0], size: x.split(":")[1] }));
  const layouts = {
    arranged: sized(["mode:third", "connection:twoThirds", "netcheck:third", "performance:twoThirds", "today:third", "location:twoThirds", "overview:third", "plan:third", "countries:twoThirds"]),
    narrow: sized(["netcheck:third", "performance:third", "overview:third", "countries:third", "fastest:third", "location:third"]),
  };
  // Stand-ins for what this run has none of: located lines, a Helper, a plan.
  const names = ["Tokyo 01", "US West"];
  const mib = 1 << 20;
  const at = new Date().toISOString();
  const fixtures = {
    "/v1/regions": { "Tokyo 01": { country: "JP", checked_at: at }, "US West": { country: "US", checked_at: at } },
    "/v1/delays": { delays: Object.fromEntries(names.map((n, i) => [n, { ms: 180 + i, at }])) },
    "/v1/performance": {
      at,
      memory: 448 * mib,
      processes: [
        { role: "linker", memory: 215 * mib, cpu_percent: 6.9, started: at },
        { role: "helper", memory: 233 * mib, cpu_percent: 1.6 },
      ],
      history: [],
      core_starts: [{ at, took_ms: 2100, enhanced: true }, { at, took_ms: 2300, enhanced: true }],
    },
    "/v1/subscriptions": [{ name: "subscription.example.com", url: "https://example.com/…", nodes: 2, updated_at: at, usage: { used: 1 << 30, total: 1024 * (1 << 30), remaining: 1023 * (1 << 30) } }],
  };
  try {
    for (const [name, cards] of Object.entries(layouts)) {
      await api("PATCH", "/v1/settings", { home_layout: { version: 1, cards } });
      const saved = JSON.stringify((await api("GET", "/v1/settings")).home_layout);
      for (const lang of ["en", "zh", "zh-TW"]) {
        const ctx = await browser.newContext({ viewport: { width: 1100, height: 800 }, colorScheme: "dark" });
        await ctx.addInitScript((l) => localStorage.setItem("linker.lang", l), lang);
        const page = await ctx.newPage();
        let width = 1100;
        const problems = watch(page, () => `overview text ${name} ${lang} ${width}`);
        try {
          await page.route("**/v1/*", (route) => {
            const body = fixtures[new URL(route.request().url()).pathname];
            return body ? route.fulfill({ json: body }) : route.continue();
          });
          await page.goto(`${base}/#home`);
          await page.locator("main section[data-card]").first().waitFor();
          for (width of WIDTHS) {
            await step(page, problems, shots, `Overview text is not cut off (${name}, ${lang}, ${width})`, async () => {
              await page.setViewportSize({ width, height: 800 });
              await page.locator("main [data-perf-details]").waitFor();
              await sleep(400);
              const cut = await page.evaluate(() => {
                const out = [];
                for (const root of document.querySelectorAll("main section[data-card], aside [data-sidebar-status]")) {
                  if (root.hidden) continue;
                  const where = root.dataset.card || "sidebar";
                  for (const el of [root, ...root.querySelectorAll("*")]) {
                    // A line's long name loses its middle on purpose, with
                    // the whole name in its tooltip (MiddleCut).
                    if (el.closest("[data-cut], .sr-only") || !el.textContent) continue;
                    const s = getComputedStyle(el);
                    const x = s.overflowX !== "visible" && el.scrollWidth > el.clientWidth + 1;
                    const y = s.overflowY === "hidden" && el.scrollHeight > el.clientHeight + 1;
                    if (x || y) out.push(`${where}: ${el.textContent.slice(0, 40)}`);
                  }
                }
                const settings = [...document.querySelectorAll("aside button")].pop().getBoundingClientRect();
                if (settings.bottom > window.innerHeight) out.push("Settings is out of view");
                return out;
              });
              if (cut.length) throw new Error(cut.join("; "));
            });
          }
        } finally {
          await ctx.close();
        }
      }
      await step({ screenshot: async () => {} }, [], shots, `Overview: the saved layout is unchanged (${name})`, async () => {
        const now = JSON.stringify((await api("GET", "/v1/settings")).home_layout);
        if (now !== saved) throw new Error(`saved ${saved}, now ${now}`);
      });
    }
  } finally {
    await api("PATCH", "/v1/settings", { home_layout_reset: true });
  }
}

// outlet picks where a new or edited rule sends traffic: Direct and Block
// are buttons, anything else comes from the proxy list.
async function outlet(dlg, policy) {
  const goes = dlg.getByRole("group", { name: "Goes", exact: true });
  const label = { DIRECT: "Direct", REJECT: "Block" }[policy];
  if (label) return goes.getByRole("button", { name: label, exact: true }).click();
  await goes.getByRole("button", { name: "Proxy", exact: true }).click();
  await dlg.getByRole("combobox", { name: "Policy", exact: true }).selectOption(policy);
}

// The Lines page brings the current line into view when it opens and keeps it
// there for up to 3 s while more loads, until the person scrolls or presses
// something. A click in that moment can land on a line that has just moved.
// Waits until the list stands still, then ends that as a scroll would.
async function linesStill(page) {
  const top = () =>
    page.locator("main [data-line]").first().evaluate((el) => {
      let box = el;
      while (box && getComputedStyle(box).overflowY !== "auto") box = box.parentElement;
      return box ? box.scrollTop : 0;
    });
  await page.locator("main [data-line]").first().waitFor();
  let before = await top();
  let still = 0;
  await until(async () => {
    await sleep(100);
    const now = await top();
    still = now === before ? still + 1 : 0;
    before = now;
    return still >= 4;
  }, "the lines to stand still");
  await page.locator("main [data-line]").first().dispatchEvent("wheel");
  await sleep(50);
}

async function until(fn, what, ms = 8000) {
  const end = Date.now() + ms;
  let last;
  while (Date.now() < end) {
    last = await fn();
    if (last) return last;
    await sleep(150);
  }
  throw new Error(`timed out waiting for ${what}`);
}

async function interactions(browser, base, api, shots) {
  let current = "interactions";
  const { ctx, page, problems } = await newPage(browser, base, "light", 1100, () => current);
  // Subscriptions and Policy groups are tabs of the Lines page: "locations"
  // and "subscriptions" open its Nodes tab with every folded failing line
  // shown, "policies" its Line groups tab with every group open.
  const go = async (id) => {
    current = id;
    const tab = { locations: "nodes", subscriptions: "nodes", policies: "groups" }[id];
    await page.evaluate(([h, t]) => {
      if (t) localStorage.setItem("linker.loc.tab", t);
      location.hash = h;
    }, [tab ? "locations" : id, tab]);
    await page.reload();
    await page.waitForSelector("main h1");
    if (tab === "nodes") await page.locator("main [data-sources]").waitFor().catch(() => {});
    if (tab === "groups") {
      await page.locator("main [data-group]").first().waitFor().catch(() => {});
      const closed = page.locator('main [data-group] > button[aria-expanded="false"]');
      for (let i = 0; i < 50 && (await closed.count()); i++) await closed.first().click();
    }
  };
  // openImport opens the dialog for lines added by hand (Add source).
  const openImport = async () => {
    await page.locator("main [data-add-source]").click();
    await page.getByRole("menuitem", { name: "Lines by hand" }).click();
  };
  try {
    await step(page, problems, shots, "Navigation: retired Apps and Sites addresses open Requests and Rules", async () => {
      await go("apps");
      await page.getByRole("heading", { name: "Requests", exact: true }).waitFor();
      await go("sites");
      await page.getByRole("heading", { name: "Rules", exact: true }).waitFor();
      if (await page.locator('aside button').filter({ hasText: /^(Apps|Sites|Network observation)$/ }).count()) throw new Error("retired navigation remains");
    });

    await step(page, problems, shots, "Devices: tailnet peers follow the LAN devices, marked, with LAN sharing off", async () => {
      const devices = "**/v1/devices";
      const lan = "**/v1/lan";
      const now = new Date().toISOString();
      await page.route(lan, (route) => route.fulfill({ json: { allow_lan: false, running: true, listen: "127.0.0.1:17890", port: 17890, addresses: [] } }));
      await page.route(devices, (route) => route.fulfill({
        json: {
          days: 90,
          devices: [
            { ip: "192.0.2.20", name: "LAN phone", up: 1024, down: 2048, active: 0, last_seen: now, recent: [], route: "follow", source: "lan" },
            { ip: "100.64.0.2", name: "exit", up: 0, down: 0, active: 0, last_seen: now, recent: [], route: "follow", source: "tailnet", tailnet: { online: true, uses_this_machine: false, addresses: ["100.64.0.2", "fd7a:115c:a1e0::2"] } },
            { ip: "100.64.0.3", name: "sleepy", up: 0, down: 0, active: 0, recent: [], route: "direct", policy: "DIRECT", source: "tailnet", tailnet: { online: false, uses_this_machine: true, addresses: ["100.64.0.3"] } },
          ],
        },
      }));
      try {
        await go("devices");
        await page.locator('[data-source="tailnet"]').first().waitFor({ timeout: 8000 });
        const sources = await page.locator("[data-source]").evaluateAll((els) => els.map((e) => e.getAttribute("data-source")));
        if (sources.join(",") !== "lan,tailnet,tailnet") throw new Error(`order ${sources.join(",")}`);
        if (await page.locator('[data-source="tailnet"][data-online="false"]').count() !== 1) throw new Error("the offline peer is not marked");
        if (await page.getByText("Offline", { exact: true }).count() !== 1) throw new Error("no Offline marker");
        if (await page.locator('[data-source="tailnet"]').first().getByText("Tailnet", { exact: true }).count() !== 1) throw new Error("no Tailnet badge");
        if (await page.getByText("The route takes effect when this device uses this computer as its exit node or subnet router.", { exact: true }).count() !== 1) throw new Error("no hint for the peer that never used this computer");
        if (await page.getByText("Turn on LAN access to see the address, port and setup QR code.", { exact: true }).count() !== 1) throw new Error("LAN sharing is not off in this check");
      } finally {
        await page.unroute(devices);
        await page.unroute(lan);
      }
    });

    await step(page, problems, shots, "sidebar: one level of labelled groups, Settings pinned with the state", async () => {
      await go("home");
      const want = { Proxy: "Lines,Rules,Devices", Activity: "Requests,Data usage,Logs", Configuration: "Profile,Backup & restore" };
      for (const [label, items] of Object.entries(want)) {
        const got = await page.locator(`aside nav [role=group][aria-label="${label}"] button`).evaluateAll((bs) => bs.map((b) => b.innerText.trim().split("\n")[0]).join(","));
        if (got !== items) throw new Error(`${label}: ${got}`);
      }
      if (!(await page.locator('aside nav [role=group][aria-label="Tools"] button', { hasText: "Diagnostics" }).count())) throw new Error("no Diagnostics under Tools");
      if (await page.locator("aside button", { hasText: /^Advanced$/ }).count()) throw new Error("Advanced still folds pages away");
      if (!/^(Connected|Not connected|Direct mode|No internet|Line not reachable|Line is|Browsers skip Linker|Your network is unsteady)/.test((await page.locator("aside [data-sidebar-status]").innerText()).trim())) throw new Error("no connection state at the bottom");
      if ((await page.locator("main h1").innerText()) !== "Overview") throw new Error("Overview has no title");
      await page.keyboard.press("ControlOrMeta+,");
      await page.getByRole("heading", { name: "Settings", exact: true }).waitFor();
      if ((await page.locator('aside [aria-current=page]').innerText()).trim() !== "Settings") throw new Error("Settings is not current after ⌘,");
      await page.keyboard.press("ControlOrMeta+7");
      await page.getByRole("heading", { name: "Logs", exact: true }).waitFor();
      // Subscriptions and Policy groups are tabs of the Lines page now.
      for (const gone of ["Policy groups", "Subscriptions"]) {
        if (await page.locator("aside nav button", { hasText: gone }).count()) throw new Error(`${gone} is still in the sidebar`);
      }
    });

    await step(page, problems, shots, "Overview: the default cards, one status with the sidebar, details by keyboard", async () => {
      await go("home");
      const main = page.locator("main");
      await main.locator('section[data-card="today"]').waitFor();
      const ids = await main.locator("section[data-card]").evaluateAll((els) => els.filter((e) => !e.hidden).map((e) => e.dataset.card));
      // The plan card stays out of the page without a subscription.
      if (ids.join().replace(",plan", "") !== "connection,location,mode,today") throw new Error(`default cards: ${ids}`);
      const headline = main.locator("[data-headline]");
      const agree = async () => (await page.locator("aside [data-sidebar-status]").innerText()).trim().startsWith((await headline.innerText()).trim());
      await until(agree, "the headline and the sidebar to agree");
      // The fixture's lines point at a closed port: never "Connected".
      await until(async () => (await headline.innerText()) !== "Connected", "a dead line not to show as connected", 20000);
      await until(agree, "the headline and the sidebar to agree on a dead line");
      for (const width of [1100, 860]) {
        await page.setViewportSize({ width, height: 800 });
        await sleep(200);
        const found = await overflow(page);
        if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
        const cut = await main.locator('section[data-card="mode"] [role=group]').evaluate((e) => e.scrollWidth > e.parentElement.clientWidth + 1);
        if (cut) throw new Error(`${width}px: the mode choices are cut off`);
        for (const theme of ["dark", "light"]) {
          await page.evaluate((v) => (document.documentElement.dataset.theme = v), theme);
          await page.screenshot({ path: path.join(shots, `overview-default-${theme}-${width}.png`) });
        }
      }
      await page.setViewportSize({ width: 1100, height: 800 });
      // The line's details: open and close from the keyboard, focus back.
      const current = main.locator("[data-current]");
      await current.focus();
      await page.keyboard.press("Enter");
      const pop = main.locator("[data-pop]");
      await pop.waitFor();
      await page.keyboard.press("Escape");
      await pop.waitFor({ state: "detached" });
      if (!(await current.evaluate((e) => e === document.activeElement))) throw new Error("focus did not return after Escape");
      await current.click();
      await pop.waitFor();
      await main.locator("h1").click();
      await pop.waitFor({ state: "detached" });
    });

    await step(page, problems, shots, "short window: the sidebar scrolls, the window does not", async () => {
      await page.setViewportSize({ width: 1100, height: 560 });
      await go("home");
      const last = page.locator("aside .sidebar-scroll nav button").last();
      await last.scrollIntoViewIfNeeded();
      await last.click();
      await page.waitForSelector("main h1");
      await page.mouse.move(600, 300);
      await page.mouse.wheel(0, 2000);
      await sleep(200);
      const found = await windowScroll(page);
      const top = await page.evaluate(() => document.querySelector("aside").getBoundingClientRect().top);
      if (top !== 0) found.push(`sidebar moved to ${top}px`);
      if (found.length) throw new Error(found.join("; "));
      if (ALL_SHOTS) await page.screenshot({ path: path.join(shots, "short-window.png") });
      await page.setViewportSize({ width: 1100, height: 800 });
    });

    await step(page, problems, shots, "switch mode on Home (global, direct, rule)", async () => {
      await go("home");
      for (const [label, mode] of [
        ["Global", "global"],
        ["Direct", "direct"],
        ["Rule", "rule"],
      ]) {
        await page.locator("main button", { hasText: new RegExp(`^${label}$`) }).first().click();
        await until(async () => (await api("GET", "/v1/status")).mode === mode, `mode ${mode}`);
      }
    });

    await step(page, problems, shots, "Home: the main group on the smart Auto says Automatic and the line in use", async () => {
      // The automatic group Linker makes is a smart group, which sing-box
      // does not see as a group: Home must still say "Automatic" and name
      // the line it uses, never the group as if it were a place.
      const saved = await api("GET", "/v1/profile?secrets=true");
      try {
        const members = (await api("GET", "/v1/status")).groups.find((g) => g.name === "Proxy").members;
        await api("POST", "/v1/groups/set", { group: { name: "Auto", type: "smart", include_all: true } });
        await api("POST", "/v1/groups/set", { group: { name: "Proxy", type: "select", proxies: ["Auto", ...members] } });
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Auto" });
        // The fixture's lines point at a closed port, so no health check
        // passes and Auto may have no line yet: then Proxy reports none
        // (never "Auto" as if it were a line), and Home says Automatic
        // without a place. Once Auto has a line, Home names its place.
        const proxy = async () => (await api("GET", "/v1/status")).groups.find((x) => x.name === "Proxy");
        await until(async () => (await proxy())?.selected === "Auto", "Proxy on Auto");
        await go("home");
        const main = page.locator("main");
        await until(async () => (await main.innerText()).includes("Automatic (fastest)"), "Home says Automatic");
        const now = (await proxy()).now;
        if (now === "Auto") throw new Error("Proxy reports the group Auto as its line");
        const text = await main.innerText();
        if (text.includes("Auto (picked automatically)")) throw new Error(`Home shows the group as a place: ${text.slice(0, 300)}`);
        if (now && !text.includes("Automatic (fastest) · ")) throw new Error(`Home names no line though Auto is on ${now}: ${text.slice(0, 300)}`);
        if (ALL_SHOTS) await page.screenshot({ path: path.join(shots, "home-smart-auto.png") });
      } finally {
        // Back on a line the saved profile has, then the saved profile:
        // no saved choice is left naming a member that is gone.
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" }).catch(() => {});
        const now = await api("GET", "/v1/profile");
        await api("PUT", "/v1/profile", { revision: now.revision, yaml: saved.yaml });
      }
    });

    // The Overview with these optional cards added while f runs.
    const withCards = async (ids, f) => {
      const base = ["connection", "location", "mode", "today"].map((id) => ({ id, size: id === "connection" ? "twoThirds" : "third" }));
      await api("PATCH", "/v1/settings", { home_layout: { version: 1, cards: [...base, ...ids.map((id) => ({ id, size: "full" }))] } });
      try {
        await go("home");
        await page.reload();
        await f();
      } finally {
        await api("PATCH", "/v1/settings", { home_layout_reset: true });
        await page.reload();
      }
    };

    await step(page, problems, shots, "Home: traffic that goes around Linker is the headline, with one click to turn the system proxy on", async () => {
      // This run has no system proxy to change (LINKER_NO_SYSPROXY):
      // stubbed as on a Mac or Windows PC whose system proxy is off, or
      // points at another program: capture "none". The line answers.
      let fixed = false;
      let other = false;
      const stubStatus = async (route) => {
        const res = await route.fetch();
        const st = await res.json();
        st.running = true;
        st.mode = "rule";
        st.system_proxy = fixed ? { enabled: true, owned: true, server: st.listen } : other ? { enabled: true, owned: false, server: "127.0.0.1:9" } : { enabled: false };
        st.capture = fixed ? "system_proxy" : "none";
        await route.fulfill({ response: res, json: st });
      };
      const st0 = await api("GET", "/v1/status");
      const lines = st0.groups.flatMap((g) => g.members);
      const at = () => new Date().toISOString();
      const delays = (route) => route.fulfill({ json: { delays: Object.fromEntries(lines.map((n) => [n, { ms: 46, at: at() }])) } });
      const diagnose = (route) => route.fulfill({ json: { verdict: "ok", checked_at: at(), local: { avg_ms: 5, jitter_ms: 1, lost: 0, samples: 10 } } });
      let refused = false;
      const adminRefusal = { error: "unavailable", message: "macOS lets only an administrator change the system proxy: networksetup", retryable: false, reason_code: "sysproxy.admin" };
      const stubFix = (route) => {
        if (!refused) {
          // First as on a Mac where only an administrator may change it.
          refused = true;
          return route.fulfill({ status: 503, json: adminRefusal });
        }
        fixed = true;
        return route.fulfill({ json: { applied: true, changed: true, summary_code: "sysproxy.on", summary: "system proxy on" } });
      };
      const stubs = [["**/v1/status", stubStatus], ["**/v1/delays?*", delays], ["**/v1/diagnose", diagnose], ["**/v1/system-proxy", stubFix]];
      for (const [u, f] of stubs) await page.route(u, f);
      try {
        await go("home");
        await page.reload();
        const card = page.locator('main section[data-card="connection"]');
        const headline = card.locator("[data-headline]");
        await until(async () => (await headline.innerText().catch(() => "")) === "Browsers skip Linker", "the headline to say browsers skip Linker");
        if (!(await card.innerText()).includes("System proxy and enhanced mode are both off.")) throw new Error(`card: ${await card.innerText()}`);
        for (const theme of THEMES) {
          await page.evaluate((v) => (document.documentElement.dataset.theme = v), theme);
          await page.screenshot({ path: path.join(shots, `home-bypass-${theme}.png`) });
        }
        // On, but for another program: just as bad, and said so.
        other = true;
        await until(async () => (await card.innerText()).includes("points at another program"), "another program's proxy named");
        other = false;
        const fix = card.getByRole("button", { name: "Turn on system proxy" });
        await fix.click();
        await page.getByText("macOS lets only an administrator change the system proxy").first().waitFor({ timeout: 8000 });
        await page.getByText("Turn on enhanced mode: it needs no system proxy").waitFor({ timeout: 8000 });
        // That refused request is the point: the browser logs it.
        const rest = problems.filter((p) => !/status of 503|HTTP 503: POST \/v1\/system-proxy/.test(p));
        problems.length = 0;
        problems.push(...rest);
        if ((await headline.innerText()) !== "Browsers skip Linker") throw new Error("the warning went although the system proxy is off");
        await page.screenshot({ path: path.join(shots, "home-sysproxy-admin.png") });
        await fix.click();
        await until(async () => (await headline.innerText()) === "Connected", "Connected once the system proxy is on");
      } finally {
        for (const [u, f] of stubs) await page.unroute(u, f);
        await page.reload();
        await page.waitForSelector("main h1");
      }
      // The real daemon here: no system proxy to turn on, so no warning.
      await sleep(500);
      if ((await page.locator("main [data-headline]").innerText()) === "Browsers skip Linker") throw new Error("warned where there is no system proxy");
    });

    await step(page, problems, shots, "Home: a mode change shows at once, waits with a spinner and takes no other click meanwhile (#88)", async () => {
      // The answer is held, as a reload in enhanced mode takes seconds:
      // quick clicks then queued reloads until the app lost Linker.
      const before = (await api("GET", "/v1/status")).mode;
      const label = { rule: "Rule", global: "Global", direct: "Direct" };
      const [target, other] = before === "global" ? ["rule", "direct"] : ["global", before === "direct" ? "rule" : "direct"];
      let release = () => {};
      const held = new Promise((r) => (release = r));
      const posts = [];
      const hold = async (route) => {
        if (route.request().method() !== "POST") return route.continue();
        posts.push(route.request().postDataJSON().mode);
        await held;
        await route.continue();
      };
      await page.route("**/v1/mode", hold);
      try {
        await go("home");
        const ctl = page.locator("main [data-mode-control]");
        await ctl.waitFor();
        const btn = (m) => ctl.getByRole("button", { name: label[m], exact: true });
        await btn(before).click(); // the mode in effect: nothing to send
        await sleep(300);
        if (posts.length) throw new Error(`the current mode was sent: ${posts}`);
        await btn(target).click();
        await until(async () => (await btn(target).getAttribute("aria-pressed")) === "true", "the choice shown at once");
        await page.locator("main [data-mode-busy]").waitFor();
        if (!(await btn(other).isDisabled())) throw new Error("the control takes clicks while the change runs");
        await btn(other).click({ force: true }).catch(() => {});
        await sleep(200);
        if (posts.join(",") !== target) throw new Error(`sent ${posts.join(",")}, want ${target} only`);
        await page.screenshot({ path: path.join(shots, "home-mode-busy.png") });
        release();
        // After the answer the choice stays pressed: the old mode must not
        // come back while the status catches up (it flashed for one poll).
        const flashed = [];
        for (const t0 = Date.now(); Date.now() - t0 < 2000; ) {
          if ((await btn(before).getAttribute("aria-pressed")) === "true") flashed.push(Date.now() - t0);
          await sleep(25);
        }
        if (flashed.length) throw new Error(`the old mode showed again after the answer (at ${flashed[0]} ms)`);
        await until(async () => (await page.locator("main [data-mode-busy]").count()) === 0, "the spinner gone");
        await until(async () => (await api("GET", "/v1/status")).mode === target, "the mode applied");
        if ((await btn(target).getAttribute("aria-pressed")) !== "true") throw new Error("the new mode is not shown once applied");
        if (await btn(other).isDisabled()) throw new Error("still disabled after the change");
      } finally {
        release();
        await page.unroute("**/v1/mode", hold);
        await api("POST", "/v1/mode", { mode: before }).catch(() => {});
      }
    });

    await step(page, problems, shots, "Home: the exit IP hides for screenshots and stays hidden after a reload", async () => {
      // The fixture's lines reach nothing, so no exit location is ever
      // found: stand in one for the line in use (a documentation address).
      const ip = "203.0.113.7";
      const st = await api("GET", "/v1/status");
      const proxy = st.groups.find((g) => g.name === "Proxy");
      const line = proxy.now || proxy.selected;
      const regions = async (route) => route.fulfill({ json: { [line]: { country: "JP", city: "Tokyo", ip, checked_at: new Date().toISOString() } } });
      await page.route("**/v1/regions", regions);
      try {
        await page.evaluate(() => localStorage.removeItem("linker.hideExitIP"));
        await go("home");
        const details = async () => {
          if (!(await page.locator("main [data-pop]").count())) await page.locator("main [data-current]").click();
          await page.locator("main [data-pop] [data-exit-ip]").waitFor();
        };
        await details();
        const value = page.locator("main [data-exit-ip-value]");
        await until(async () => (await value.innerText().catch(() => "")) === ip, "the exit IP on Home");
        await page.screenshot({ path: path.join(shots, "home-exit-ip-shown.png") });
        await page.locator("main [data-exit-ip-toggle]").click();
        const masked = await value.innerText();
        if (masked.includes("203") || !masked.includes("•")) throw new Error(`hidden exit IP still shows: ${masked}`);
        if (!(await page.locator("main").innerText()).includes("Exit IP")) throw new Error("no Exit IP label");
        await page.screenshot({ path: path.join(shots, "home-exit-ip-hidden.png") });
        await go("home");
        await page.reload();
        await details();
        await until(async () => (await value.innerText().catch(() => "")).includes("•"), "the exit IP still hidden after a reload");
        if ((await page.locator("main").innerText()).includes(ip)) throw new Error("the exit IP shows somewhere else on Home");
        await page.locator("main [data-exit-ip-toggle]").click();
        await until(async () => (await value.innerText()) === ip, "the exit IP shown again");
      } finally {
        await page.unroute("**/v1/regions", regions);
        await page.evaluate(() => localStorage.removeItem("linker.hideExitIP")).catch(() => {});
      }
    });

    await step(page, problems, shots, "Home: a long name is whole in the Line card and loses its middle, not its end, in Fastest lines", () => withCards(["fastest"], async () => {
      // The fixture's lines reach nothing: made-up lines with delays, whose
      // names share a long start and differ only at the end.
      const names = [1, 2, 3, 4, 5].map((i) => `Japan Tokyo Premium IEPL Dedicated Line Netflix Disney ChatGPT Unlock Low Latency 0${i} x${i}.0`);
      const all = [...names, "Singapore 01"];
      const st = await api("GET", "/v1/status");
      const main = { name: "Proxy", type: "select", members: all, selected: all[0], now: all[0] };
      const status = async (route) => route.fulfill({ json: { ...st, nicknames: {}, groups: [main, ...st.groups.filter((g) => g.name !== "Proxy")] } });
      const at = new Date().toISOString();
      const delays = async (route) => route.fulfill({ json: { delays: Object.fromEntries(all.map((n, i) => [n, { ms: 46 + 13 * i, at }])) } });
      const size = page.viewportSize();
      await page.route("**/v1/status", status);
      await page.route("**/v1/delays?*", delays);
      try {
        await go("home");
        const card = page.locator("main [data-card=fastest]");
        await until(async () => (await card.innerText()).includes("46 ms"), "the made-up delays on Home");
        // Tall enough for every row, then narrower: the cut follows.
        for (const width of [1100, 860]) {
          await page.setViewportSize({ width, height: 1000 });
          await sleep(200);
          await page.screenshot({ path: path.join(shots, `home-long-names-${width}.png`) });
          const inUse = await page.locator("main [data-current]").evaluate((el) => ({ text: el.textContent, over: el.scrollWidth - el.clientWidth }));
          if (!inUse.text.includes(all[0]) || inUse.over > 0) throw new Error(`the Line card at ${width}: ${JSON.stringify(inUse)}`);
          const rows = await card.locator("[data-cut]").evaluateAll((els) =>
            els.map((el) => {
              const seen = el.querySelector("[aria-hidden]");
              return { text: seen.textContent, title: el.title, over: seen.getBoundingClientRect().width - el.getBoundingClientRect().width };
            }),
          );
          if (rows.length < 3) throw new Error(`${rows.length} rows at ${width}`);
          for (const [i, r] of rows.entries()) {
            const name = all[i];
            // The card is as wide as the page: at 1100 a long name may fit.
            const cut = r.text !== name;
            if (width === 860 && i < names.length && !cut) throw new Error(`"${name}" is not cut at ${width}`);
            if (r.over > 0.5) throw new Error(`"${r.text}" is ${r.over}px too wide at ${width}`);
            if (cut && (!r.text.startsWith(name.slice(0, 3)) || !r.text.includes("…") || !r.text.endsWith(name.slice(-3)))) throw new Error(`"${name}" shows as "${r.text}" at ${width}`);
            if (r.title !== (cut ? name : "")) throw new Error(`the tooltip of "${name}" is "${r.title}"`);
          }
        }
      } finally {
        await page.unroute("**/v1/status", status);
        await page.unroute("**/v1/delays?*", delays);
        await page.setViewportSize(size);
      }
    }));

    await step(page, problems, shots, "Home: the network check says when the network's DNS server stopped answering and public servers took over", () => withCards(["netcheck"], async () => {
      // As in enhanced mode on a network whose router DNS is down (#290):
      // the status is stubbed; this run is not in enhanced mode.
      const stub = async (route) => {
        const res = await route.fetch();
        const st = await res.json();
        st.running = true;
        st.direct_dns = { failing: true, since: new Date(Date.now() - 120000).toISOString(), fallbacks: ["223.5.5.5", "1.1.1.1"], fallback_answers: 12 };
        await route.fulfill({ response: res, json: st });
      };
      await page.route("**/v1/status", stub);
      try {
        await go("home");
        const row = page.locator("main [data-dns-down]");
        await row.waitFor({ timeout: 8000 });
        const text = (await row.textContent()) || "";
        if (!text.includes("Network's DNS server") || !text.includes("223.5.5.5, 1.1.1.1")) throw new Error(`DNS row: ${text}`);
        await page.screenshot({ path: path.join(shots, "home-dns-down.png") });
      } finally {
        await page.unroute("**/v1/status", stub);
      }
      await page.reload();
      await page.waitForSelector("main h1");
      await sleep(500);
      if (await page.locator("main [data-dns-down]").count()) throw new Error("DNS warning without a failing DNS server");
    }));

    await step(page, problems, shots, "Home: a status chip opens Settings at its row and flashes it", () => withCards(["overview"], async () => {
      for (const key of ["ipv6", "lan", "dns"]) {
        await go("home");
        const chip = page.locator(`main [data-status-chip="${key}"]`);
        await chip.waitFor();
        await chip.click();
        await until(async () => (await page.evaluate(() => location.hash)) === "#settings", `Settings from the ${key} chip`);
        const row = page.locator(`main [data-anchor="${key}"]`);
        await until(async () => (await row.getAttribute("class").catch(() => ""))?.includes("anchor-flash"), `the ${key} row flashing`);
        // It is in another tab than the first: that one must be opened.
        await until(async () => row.isVisible(), `the ${key} row visible`);
        await until(async () => row.evaluate((el) => {
          const r = el.getBoundingClientRect();
          return r.top >= 0 && r.bottom <= window.innerHeight;
        }), `the ${key} row scrolled into view`);
        if (key === "ipv6" && ALL_SHOTS) await page.screenshot({ path: path.join(shots, "settings-anchor-ipv6.png") });
      }
      // The chip says what the setting is: turning IPv6 off shows on Home.
      const before = await api("GET", "/v1/settings");
      try {
        await api("PATCH", "/v1/settings", { ipv6: false });
        await go("home");
        await until(async () => (await page.locator('main [data-status-chip="ipv6"]').innerText()).includes("Off"), "IPv6 Off on Home");
      } finally {
        await api("PATCH", "/v1/settings", { ipv6: before.ipv6 !== false });
      }
    }));

    await step(page, problems, shots, "Home: the system proxy chip says On only when the proxy set is Linker's own", () => withCards(["overview"], async () => {
      let owned = true;
      const status = async (r) => {
        const res = await r.fetch();
        const json = { ...(await res.json()), running: true };
        json.system_proxy = { ...json.system_proxy, enabled: true, owned };
        return r.fulfill({ response: res, json });
      };
      await page.route("**/v1/status", status);
      try {
        for (const [own, says] of [[true, "On"], [false, "Off"]]) {
          owned = own;
          await go("home");
          await page.reload();
          const chip = page.locator('main [data-status-chip="sysproxy"]');
          await chip.waitFor();
          await sleep(300);
          const value = (await chip.locator("span").last().innerText()).trim();
          if (value !== says) throw new Error(`enabled, owned ${own}: the chip says "${value}", not ${says}`);
        }
      } finally {
        await page.unroute("**/v1/status", status);
        await page.reload();
      }
    }));

    await step(page, problems, shots, "Home: a busy port names the program that uses it, or another copy of Linker", async () => {
      let holder = { holder_pid: 4242, holder_name: "OtherProxy" };
      const status = async (r) => {
        const res = await r.fetch();
        const json = { ...(await res.json()), running: false };
        json.start_issue = { reason: "port_in_use", setting: "listen", listen: json.listen, free_listen: "127.0.0.1:27999", ...holder };
        return r.fulfill({ response: res, json });
      };
      await page.route("**/v1/status", status);
      try {
        await go("home");
        const says = page.locator("main [data-port-holder]");
        await until(async () => (await says.count()) === 1 && (await says.innerText()).includes("used by OtherProxy (process 4242)"), "the program and its process");
        for (const width of WIDTHS) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
          await page.screenshot({ path: path.join(shots, `home-port-holder-${width}.png`) });
        }
        holder = { holder_pid: 4243, holder_linker: true };
        await until(async () => (await says.innerText()).includes("another copy of Linker that is still running (process 4243)"), "another copy of Linker");
      } finally {
        await page.setViewportSize({ width: 1100, height: 800 });
        await page.unroute("**/v1/status", status);
      }
    });

    await step(page, problems, shots, "Diagnostics: a start whose system proxy macOS refused says why in a toast", async () => {
      // As on a Mac where only an administrator may change the system
      // proxy: the core starts, the change carries system_proxy_reason.
      // Status and start are stubbed; the real core keeps running.
      const stubStatus = async (route) => {
        const res = await route.fetch();
        const st = await res.json();
        st.running = false;
        await route.fulfill({ response: res, json: st });
      };
      let asked = null;
      const stubStart = (route) => {
        asked = route.request().postDataJSON();
        return route.fulfill({
          json: { applied: true, summary: "core started on 127.0.0.1:7890", warnings: ["system proxy: macOS lets only an administrator change the system proxy: networksetup"], system_proxy_reason: "sysproxy.admin" },
        });
      };
      await page.route("**/v1/status", stubStatus);
      await page.route("**/v1/core/start", stubStart);
      try {
        await go("diagnostics");
        await page.locator('main button[aria-label="Start"]').click();
        await page.getByText("Turn on enhanced mode: it needs no system proxy").waitFor({ timeout: 8000 });
        if (!asked || !asked.system_proxy) throw new Error(`start asked ${JSON.stringify(asked)}`);
        const body = await page.locator("body").innerText();
        if (!body.includes("macOS lets only an administrator change the system proxy")) throw new Error("no reason in the toast");
        // The English warning is not shown as a second toast.
        if (body.includes("system proxy: macOS")) throw new Error("the raw warning shows too");
      } finally {
        await page.unroute("**/v1/status", stubStatus);
        await page.unroute("**/v1/core/start", stubStart);
      }
      await page.reload();
      await page.waitForSelector("main h1");
    });

    await step(page, problems, shots, "Data usage: ranges, dimensions, one Other item, an item's curve", async () => {
      await go("stats");
      const items = page.locator("main [data-item]");
      const title = page.locator("main [data-chart-title]");
      await items.first().waitFor();
      const names = await items.evaluateAll((els) => els.map((e) => e.getAttribute("data-item")));
      // 15 apps: the top 10, then one "Other", last.
      if (names.length !== 11 || names[0] !== "Safari" || names[10] !== "Other") throw new Error(`apps ranking: ${names.join(", ")}`);
      if ((await items.last().locator("span").first().innerText()) !== "Other") throw new Error("Other is not labelled Other");
      await items.nth(1).click();
      await until(async () => (await title.innerText()) === "Telegram", "Telegram in the chart");
      if ((await items.nth(1).getAttribute("aria-pressed")) !== "true") throw new Error("picked item not pressed");
      await page.locator("main button", { hasText: /^Show all$/ }).click();
      await until(async () => (await title.innerText()) === "All traffic", "back to all traffic");
      await page.locator("main button", { hasText: /^Today$/ }).first().click();
      // The hours the daemon gives for its own local day, as the page uses them.
      const todayBuckets = (await api("GET", "/v1/stats/series?range=today")).buckets;
      if (todayBuckets.length !== 24 || !todayBuckets.every((b, i) => b.endsWith(`T${String(i).padStart(2, "0")}`))) throw new Error(`today's buckets: ${todayBuckets.join(", ")}`);
      await until(async () => (await page.locator("main [data-chart] [aria-label]").count()) === 24, "24 hourly bars");
      await page.locator("main button", { hasText: /^By line$/ }).click();
      await until(async () => (await items.first().getAttribute("data-item")) === "Tokyo 01", "lines ranked");
      await page.locator("main button", { hasText: /^By device$/ }).click();
      await until(async () => (await items.first().getAttribute("data-item")) === "192.0.2.20", "devices ranked");
      await page.locator("main button", { hasText: /^30 days$/ }).click();
      await until(async () => (await page.locator("main [data-chart] [aria-label]").count()) === 30, "30 daily bars");
      for (const width of [860, 1100]) {
        await page.setViewportSize({ width, height: 800 });
        await sleep(150);
        const found = await overflow(page);
        if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
      }
    });

    await step(page, problems, shots, "Requests: search and remembered filters; Details explains the actual rule", async () => {
      // Requests through Linker's own port; the lines point at a closed
      // port, so nothing leaves the machine, but each request is listed.
      const listen = (await api("GET", "/v1/status")).listen;
      const via = (site) => viaLinker(listen, site);
      const sites = ["a.example.com", "b.example.com", "c.example.com", "one.test", "two.test", "three.test"];
      for (const site of sites) await via(site);
      let missing = sites;
      try {
        await until(async () => {
          const listed = new Set((await api("GET", "/v1/requests?limit=100")).requests.map((r) => r.host));
          missing = sites.filter((s) => !listed.has(s));
          return missing.length === 0;
        }, "requests listed");
      } catch (e) {
        throw new Error(`${e.message}: not listed ${missing.join(", ")}`);
      }
      // The lines' port is closed: each request failed, and says so with a
      // reason code and the line, never an address.
      await until(
        async () => (await api("GET", "/v1/requests?state=failed&limit=100")).requests.filter((r) => /example\.com|\.test$/.test(r.host) && r.error_code === "conn.refused").length >= 6,
        "failures recorded",
      );
      for (const r of (await api("GET", "/v1/requests?state=failed&limit=100")).requests) {
        if (/127\.0\.0\.1|:\d+|ui-smoke/.test(r.error)) throw new Error(`the failure shows an address or secret: ${r.error}`);
      }
      await go("requests");
      const shown = page.locator("main [data-shown]");
      const filters = page.locator("main [data-filters-button]");
      // One row: state chips, a search icon, Filters; no counts until filtered.
      if ((await filters.getAttribute("aria-expanded")) !== "false") throw new Error("the filters popover is open at first");
      if ((await page.locator("main [data-search]").count()) || (await shown.count())) throw new Error("search field or summary shown before filtering");
      const failedChip = page.locator('main [role=group][aria-label="State"] button', { hasText: "Failed" });
      if (Number(await failedChip.locator("span").last().innerText()) < 6) throw new Error(`Failed count: ${await failedChip.innerText()}`);
      await failedChip.click();
      await page.locator("main [data-request]").first().locator("button").first().click();
      const why = page.locator('[data-request-detail] [data-error-code="conn.refused"]');
      await why.waitFor();
      const whyText = await why.innerText();
      if (!/(Tokyo 01|US West) · Connection refused/.test(whyText) || /127\.0\.0\.1/.test(whyText)) throw new Error(`failure details: ${whyText}`);
      await page.keyboard.press("Escape");
      await failedChip.click();
      // The popover by keyboard: Enter opens it with focus inside, Esc
      // closes it and gives focus back to the button.
      await filters.focus();
      await page.keyboard.press("Enter");
      await until(async () => (await filters.getAttribute("aria-expanded")) === "true", "popover opened by Enter");
      await until(async () => page.evaluate(() => !!document.activeElement?.closest("main [role=dialog]")), "focus moved into the popover");
      const rule = page.locator('main [role=dialog] [role=group][aria-label="Rule"] button', { hasText: "example.com" });
      await rule.first().click();
      await until(async () => (await filters.innerText()).trim() === "Filters · 1", "filter count on the button");
      await until(async () => /^3 of /.test(await shown.innerText()), "three example.com requests");
      await page.keyboard.press("Escape");
      await until(async () => (await filters.getAttribute("aria-expanded")) === "false", "Esc closes the popover");
      if (!(await page.evaluate(() => document.activeElement?.hasAttribute("data-filters-button")))) throw new Error("focus not back on Filters after Esc");
      // Remembered, and removable from its tag.
      await go("requests");
      await until(async () => /^3 of /.test(await shown.innerText()), "filter remembered after reload");
      await page.locator("main button[aria-label^='Remove filter']").click();
      await until(async () => (await shown.count()) === 0, "tag removes the filter; no summary without filters");
      // Search: "/" opens it, Esc clears and folds it back.
      await page.locator("main h1").click();
      await page.keyboard.press("/");
      await until(async () => page.evaluate(() => document.activeElement?.hasAttribute("data-search")), "/ opens the search");
      await page.keyboard.type("two.test");
      await until(async () => /^1 of /.test(await shown.innerText()), "search");
      // A row opens its details in a side panel, writing no rule; the panel
      // leaves the list usable and Escape closes it.
      const row = page.locator("main [data-request]").first();
      await row.locator("button").click();
      await page.locator("[data-request-detail]").waitFor();
      await page.locator("[data-request-edit-rule]").waitFor();
      if (await page.locator("[data-route-site]").count()) throw new Error("direct route control remains");
      if (await page.locator("[aria-modal=true]").count()) throw new Error("the details block the page");
      await page.keyboard.press("Escape");
      await until(async () => (await page.locator("[data-request-detail]").count()) === 0, "Esc closes the details");
      await page.locator("main [data-search]").focus();
      await page.keyboard.press("Escape");
      await until(async () => (await page.locator("main [data-search]").count()) === 0 && (await shown.count()) === 0, "Esc clears and folds the search");
      await until(async () => page.evaluate(() => document.activeElement?.hasAttribute("data-search-toggle")), "focus back on the search icon");
      // Arrows move the selection, and the selected row stays in view. The
      // panel is beside the list at 1100px and over its right side at 860px.
      for (let i = 0; i < 12; i++) await via(`row${i}.test`);
      await until(async () => (await page.locator("main [data-request]").count()) >= 18, "a list longer than its card");
      const layout = () =>
        page.evaluate(() => {
          const row = document.querySelector("main [data-request][aria-current]");
          const a = row.getBoundingClientRect();
          const list = document.querySelector("main [data-request-list]").getBoundingClientRect();
          const panel = document.querySelector("[data-request-detail]").getBoundingClientRect();
          // The row can be clicked at its left, and what it shows is not under the panel.
          const hit = document.elementFromPoint(a.left + 20, a.top + a.height / 2);
          const right = Math.max(...[...row.querySelectorAll("button span")].map((e) => e.getBoundingClientRect().right));
          return { inView: a.top >= list.top - 1 && a.bottom <= list.bottom + 1, clickable: row.contains(hit), covered: right > panel.left + 1, beside: panel.left >= list.right, strip: panel.left - list.left, fullHeight: Math.abs(panel.height - list.height) };
        });
      const selectedRow = async (where, width) => {
        const l = await layout();
        if (!l.inView || !l.clickable || l.covered) throw new Error(`${width}px, ${where}: ${JSON.stringify(l)}`);
        if (width >= 1024 ? !l.beside || l.fullHeight > 1 : l.beside || l.strip < 230) throw new Error(`${width}px, ${where}: the panel: ${JSON.stringify(l)}`);
      };
      // The top of a row, from the top of the list.
      const rowTop = (n) => page.evaluate((i) => document.querySelectorAll("main [data-request]")[i].getBoundingClientRect().top - document.querySelector("main [data-request-list]").getBoundingClientRect().top, n);
      const detail = page.locator("[data-request-detail]");
      for (const width of [860, 1100]) {
        await page.setViewportSize({ width, height: 760 });
        await page.locator("main [data-request-list]").evaluate((e) => (e.scrollTop = 200));
        const shown = await page.evaluate(() => {
          const list = document.querySelector("main [data-request-list]").getBoundingClientRect();
          return [...document.querySelectorAll("main [data-request]")].findIndex((e) => e.getBoundingClientRect().top > list.top + 150);
        });
        // Opening and closing leave the row where it was.
        const before = await rowTop(shown);
        await page.locator("main [data-request] button").nth(shown).click();
        await detail.waitFor();
        if (Math.abs((await rowTop(shown)) - before) > 1) throw new Error(`${width}px: opening moved the row from ${before} to ${await rowTop(shown)}`);
        await selectedRow("opened", width);
        await page.keyboard.press("Escape");
        await until(async () => (await detail.count()) === 0, "Esc closes the details");
        if (Math.abs((await rowTop(shown)) - before) > 1) throw new Error(`${width}px: closing moved the row from ${before} to ${await rowTop(shown)}`);
        await page.locator("main [data-request-list]").evaluate((e) => (e.scrollTop = 0));
        await page.locator("main [data-request] button").first().click();
        await detail.waitFor();
        const count = await page.locator("main [data-request]").count();
        for (let i = 1; i < count; i++) {
          await page.keyboard.press("ArrowDown");
          await sleep(20);
          await selectedRow(`down ${i}`, width);
        }
        await page.keyboard.press("ArrowUp");
        await sleep(20);
        await selectedRow("up", width);
        const found = await overflow(page);
        if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
        // Crossing the breakpoint keeps the selected row in view.
        const other = width === 860 ? 1100 : 860;
        await page.setViewportSize({ width: other, height: 760 });
        await sleep(200);
        await selectedRow(`resized from ${width}`, other);
        await page.keyboard.press("Escape");
        await until(async () => (await detail.count()) === 0, "Esc closes the details");
        await page.locator("main [data-request-list]").evaluate((e) => (e.scrollTop = 0));
      }
      // Enter opens into the panel, another row swaps its content in place,
      // and Escape gives the focus back to the selected row.
      const rows = page.locator("main [data-request] button");
      const title = page.locator("[data-request-detail] h2");
      await page.setViewportSize({ width: 860, height: 760 }); // the panel floats here
      await rows.nth(0).focus();
      await page.keyboard.press("Enter");
      await until(async () => page.evaluate(() => !!document.activeElement?.hasAttribute("data-request-detail")), "Enter moves focus into the details");
      const first = await title.innerText();
      await rows.nth(2).click({ position: { x: 30, y: 20 } }); // the strip left of the panel
      await until(async () => (await title.innerText()) !== first, "another row swaps the details");
      await page.keyboard.press("Escape");
      await until(async () => page.evaluate(() => !!document.activeElement?.closest("main [data-request]")), "focus back on the row");
      // The rule reads as the profile's line.
      await page.locator("main [data-request] button", { hasText: "c.example.com" }).first().click();
      await until(async () => (await page.locator("[data-request-detail]").innerText()).includes("DOMAIN-SUFFIX,example.com,AI"), "the profile's rule line");
      await page.keyboard.press("Escape");
      await page.setViewportSize({ width: 1100, height: 760 });
    });

    await step(page, problems, shots, "Requests: every word must match and -word excludes; Pause holds the list, Resume catches up", async () => {
      const listen = (await api("GET", "/v1/status")).listen;
      const via = (site) => viaLinker(listen, site);
      const recorded = (site) => until(async () => (await api("GET", `/v1/requests?q=${site}&limit=10`)).requests.length > 0, `${site} recorded`);
      const sites = ["x.words.test", "y.words.test", "z.words.test"];
      for (const site of sites) await via(site);
      for (const site of sites) await recorded(site);
      await go("requests");
      const listed = (site) => page.locator("main [data-request]", { hasText: site });
      await page.locator("main h1").click();
      await page.keyboard.press("/");
      await page.locator("main [data-search]").fill("words test -x.words");
      await until(async () => (await listed("words.test").count()) === 2 && (await listed("x.words.test").count()) === 0, "a search that excludes x.words");
      await page.locator("main [data-search]").focus();
      await page.keyboard.press("Escape");
      await until(async () => (await listed("x.words.test").count()) === 1, "search cleared");
      // Paused, the list does not change; resumed, it catches up.
      const pause = page.locator("main [data-testid=req-pause]");
      await pause.click();
      await page.locator("main [data-testid=req-paused]").waitFor();
      await via("later.test");
      await recorded("later.test");
      await sleep(2500);
      if (await listed("later.test").count()) throw new Error("a paused list showed a new request");
      for (const width of WIDTHS) {
        await page.setViewportSize({ width, height: 800 });
        await sleep(150);
        const found = await overflow(page);
        if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
      }
      await page.setViewportSize({ width: 1100, height: 800 });
      await pause.click();
      await until(async () => (await listed("later.test").count()) > 0 && (await page.locator("main [data-testid=req-paused]").count()) === 0, "the resumed list shows the new request");
    });

    // Panel states: checked at both widths and, with UI_SMOKE_SHOTS=all,
    // photographed in both themes and the languages given. pick is undefined
    // for the page with nothing selected.
    const panelShots = async (name, pick, langs = ["zh"]) => {
      const panel = page.locator("[data-request-detail]");
      const show = async (width) => {
        await page.setViewportSize({ width, height: 760 });
        if (!pick) return;
        await pick();
        await panel.waitFor();
      };
      const hide = async () => {
        if (!pick) return;
        await page.keyboard.press("Escape");
        await until(async () => (await panel.count()) === 0, "Esc closes the details");
      };
      for (const width of WIDTHS) {
        await show(width);
        const found = await overflow(page);
        if (found.length) throw new Error(`${name} at ${width}px: ${found.join("; ")}`);
        // The close button and the actions stay in view, inside the panel.
        const broken = pick && (await panel.evaluate((d) => {
          const box = d.getBoundingClientRect();
          return [...d.querySelectorAll("header button, footer button")].some((e) => {
            const r = e.getBoundingClientRect();
            return r.left < box.left - 1 || r.right > box.right + 1 || r.top < box.top - 1 || r.bottom > box.bottom + 1;
          });
        }));
        if (broken) throw new Error(`${name} at ${width}px: a button is outside the panel`);
        await hide();
      }
      if (!ALL_SHOTS) return;
      // The language set by newPage is overridden.
      await page.addInitScript(() => {
        const l = sessionStorage.getItem("shot.lang");
        if (l) localStorage.setItem("linker.lang", l);
      });
      const speak = async (lang) => {
        await page.evaluate((l) => sessionStorage.setItem("shot.lang", l), lang);
        await page.reload();
      };
      for (const lang of langs) {
        await speak(lang);
        for (const width of WIDTHS) {
          await show(width);
          for (const theme of THEMES) {
            await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
            await sleep(500); // colour transitions
            await page.screenshot({ path: path.join(shots, `request-panel-${name}-${lang}-${theme}-${width}.png`) });
          }
          await page.evaluate(() => (document.documentElement.dataset.theme = "light"));
          await hide();
        }
      }
      await speak("en");
    };

    await step(page, problems, shots, "Requests: an open connection can be closed from the details", async () => {
      // A real connection held open by a local server, sent directly.
      const held = http.createServer((req, res) => {
        res.writeHead(200);
        res.write("x".repeat(4096));
      });
      const port = await listen(held);
      const listenAt = (await api("GET", "/v1/status")).listen;
      const host = listenAt.slice(0, listenAt.lastIndexOf(":"));
      let request;
      try {
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "DIRECT" });
        request = http.request({ host, port: Number(listenAt.slice(listenAt.lastIndexOf(":") + 1)), path: `http://127.0.0.1:${port}/`, headers: { host: `127.0.0.1:${port}` }, agent: false }, (res) => {
          res.on("data", () => {});
          res.on("error", () => {});
        });
        request.on("error", () => {});
        request.end();
        const open = async () => (await api("GET", "/v1/requests?state=active&limit=100")).requests.some((r) => r.dest_port === String(port));
        await until(open, "an open connection");
        await go("requests");
        const row = page.locator("main [data-request] button", { hasText: `127.0.0.1:${port}` });
        await panelShots("open", () => row.click());
        await row.click();
        // The final rule: the note says so, and promises nothing below it.
        await until(async () => (await page.locator("[data-rule-note]").innerText()).includes("took the default route"), "the default route note");
        await page.locator("[data-request-detail] footer button", { hasText: "Close connection" }).click();
        await until(async () => !(await open()), "the connection closed");
        await until(async () => (await page.locator("[data-request-detail] footer button", { hasText: "Close connection" }).count()) === 0, "no Close connection once it ended");
        await page.keyboard.press("Escape");
      } finally {
        request?.destroy();
        held.closeAllConnections();
        held.close();
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" });
      }
    });

    await step(page, problems, shots, "Requests: long names and a LAN device fit the row and the details (fixture data)", async () => {
      // The page's own answers are replaced: a LAN device and long names
      // cannot be produced by a daemon that only listens on this computer.
      const { revision, rules } = await api("GET", "/v1/rules");
      const index = rules.findIndex((r) => r.line.includes("example.com"));
      const at = new Date(Date.now() - 125000).toISOString();
      const base = { network: "tcp", dest_port: "443", inbound: "mixed/mixed-in", rule: "domain_suffix=example.com", rule_index: index, rule_revision: revision, upload: 92000, download: 48210000, start: at, via: "proxy" };
      const line = "US West · IEPL premium relay (San Jose) 03";
      const longHost = "a-very-long-subdomain-name.cdn-edge-node-17.assets.static-content.example.com";
      const requests = [
        { ...base, id: "fixture-long", host: longHost, app: "Microsoft Edge Beta Helper (Renderer)", source_ip: "127.0.0.1", source_port: "52001", chain: ["AI", line], active: true },
        { ...base, id: "fixture-lan", host: "updates.example.com", source_ip: "192.0.2.20", source_port: "61022", chain: ["Proxy", "Tokyo 01"], active: true },
        { ...base, id: "fixture-failed", host: "chat.example.com", app: "Telegram", source_ip: "127.0.0.1", source_port: "52098", chain: ["AI", line], end: at, upload: 0, download: 0, error: `${line}: connection refused`, error_code: "conn.refused" },
        // Routed by other rules, and by a rule that is no profile line.
        { ...base, id: "fixture-stale", host: "old.example.com", source_ip: "127.0.0.1", chain: ["AI", line], end: at, rule_revision: "earlier" },
        { ...base, id: "fixture-builtin", host: "builtin.example.com", source_ip: "127.0.0.1", chain: ["DIRECT"], end: at, rule: "ip_is_private=true", rule_index: undefined },
      ];
      const reply = (body) => (route) => route.fulfill({ contentType: "application/json", body: JSON.stringify(body) });
      const list = /\/v1\/requests(\?|$)/;
      await page.route(list, reply({ requests, total: requests.length }));
      await page.route("**/v1/devices", reply({ days: 90, devices: [{ ip: "192.0.2.20", name: "Living room TV", up: 0, down: 0, active: 1, recent: [], route: "follow" }] }));
      try {
        await go("home");
        await go("requests");
        const row = (id) => page.locator(`main [data-request="${id}"] button`);
        await until(async () => (await row("fixture-lan").innerText()).includes("Living room TV"), "the device's name in its row");
        const failed = await row("fixture-failed").innerText();
        if (!failed.includes("US West") || !failed.includes("Connection refused")) throw new Error(`failed row: ${failed}`);
        const tip = await row("fixture-failed").locator("[title*='Connection refused']").getAttribute("title");
        if (tip !== `${line} · Connection refused`) throw new Error(`failed row tooltip: ${tip}`);
        await panelShots("none");
        await panelShots("failed", () => row("fixture-failed").click(), ["zh", "en", "zh-TW"]);
        await panelShots("long", () => row("fixture-long").click());
        // A long host is cut off, its port is not: in the row and the header.
        await page.setViewportSize({ width: 860, height: 760 });
        await row("fixture-long").click();
        for (const where of ['main [data-request="fixture-long"] button', "[data-request-detail] h2"]) {
          const shown = await page.locator(`${where} span`, { hasText: /^:443$/ }).first().evaluate((e) => {
            const r = e.getBoundingClientRect();
            return r.width > 10 && r.right <= e.parentElement.getBoundingClientRect().right + 1;
          });
          if (!shown) throw new Error(`the port is cut off in ${where}`);
        }
        await page.keyboard.press("Escape");
        await panelShots("lan", () => row("fixture-lan").click());
        // Beside the list the failed row still names its line and why.
        await page.setViewportSize({ width: 860, height: 760 });
        await row("fixture-lan").click();
        const compact = row("fixture-failed");
        if ((await compact.locator(`[title="Telegram → ${line} · Connection refused"]`).count()) !== 1) throw new Error("compact failed row: no full text on hover");
        const reason = await compact.locator("span", { hasText: /^Connection refused$/ }).evaluate((e) => e.scrollWidth <= e.clientWidth && e.getBoundingClientRect().right <= document.querySelector("[data-request-detail]").getBoundingClientRect().left);
        if (!reason) throw new Error("compact failed row: the reason is cut off");
        await page.keyboard.press("Escape");
        for (const [id, say] of [["fixture-stale", "may have changed"], ["fixture-builtin", "cannot be edited from this request"]]) {
          await row(id).click();
          await until(async () => (await page.locator("[data-rule-note]").innerText()).includes(say), `the note of ${id}`);
          await page.keyboard.press("Escape");
        }
        await row("fixture-lan").click();
        const text = await page.locator("[data-request-detail]").innerText();
        if (!text.includes("Living room TV · 192.0.2.20:61022")) throw new Error(`LAN source: ${text}`);
        await page.keyboard.press("Escape");
      } finally {
        await page.unroute(list);
        await page.unroute("**/v1/devices");
      }
    });

    await step(page, problems, shots, "Requests: By app sums open connections and live speed per app, sorts by speed or total, and a click shows that app's connections; it closes the details", async () => {
      // Live speeds need traffic that lasts; this run has none, so the
      // history is a fixture: Chrome downloading fast on two connections,
      // Telegram slowly on one, curl done (most bytes, no speed).
      const now = Date.now();
      const iso = (ms) => new Date(now - ms).toISOString();
      const fixture = {
        total: 5,
        requests: [
          { id: "c1", network: "tcp", host: "video.example", app: "Google Chrome", process: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", rule: "MATCH", chain: ["Proxy", "Tokyo 01"], upload: 52000, download: 31000000, start: iso(40000), active: true, via: "proxy", up_bps: 6200, down_bps: 2400000 },
          { id: "c2", network: "tcp", host: "api.example", app: "Google Chrome", process: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", rule: "MATCH", chain: ["Proxy", "Tokyo 01"], upload: 9000, download: 120000, start: iso(30000), active: true, via: "proxy", up_bps: 800, down_bps: 15000 },
          { id: "t1", network: "tcp", host: "149.154.167.51", app: "Telegram", process: "/Applications/Telegram.app/Contents/MacOS/Telegram", rule: "IP-CIDR,149.154.160.0/20", chain: ["Proxy", "Tokyo 01"], upload: 4000, download: 90000, start: iso(90000), active: true, via: "proxy", up_bps: 300, down_bps: 2100 },
          { id: "u1", network: "tcp", host: "mirror.example", app: "curl", process: "/usr/bin/curl", rule: "DOMAIN-SUFFIX,example", chain: ["DIRECT"], upload: 1000, download: 480000000, start: iso(600000), end: iso(300000), via: "direct" },
          { id: "u2", network: "tcp", host: "mirror.example", app: "curl", process: "/usr/bin/curl", rule: "DOMAIN-SUFFIX,example", chain: ["DIRECT"], upload: 1000, download: 1000, start: iso(700000), end: iso(690000), via: "direct" },
        ],
      };
      const stub = (route) => route.fulfill({ json: fixture });
      await page.route("**/v1/requests?*", stub);
      try {
        await page.evaluate(() => {
          for (const k of ["linker.req.q", "linker.req.state", "linker.req.app", "linker.req.line", "linker.req.rule", "linker.req.appSort"]) localStorage.removeItem(k);
          localStorage.setItem("linker.req.view", "apps");
        });
        await go("requests");
        const list = page.locator("main [data-testid=req-apps]");
        await list.waitFor({ timeout: 8000 });
        const order = async () => list.locator("[data-req-app]").evaluateAll((els) => els.map((e) => e.getAttribute("data-req-app")));
        let got = await order();
        if (got.join(",") !== "Google Chrome,Telegram,curl") throw new Error(`by speed: ${got}`);
        const chrome = list.locator('[data-req-app="Google Chrome"]');
        const chromeText = await chrome.innerText();
        if (!chromeText.includes("2 open · 2 requests") || !chromeText.includes("/s")) throw new Error(`Chrome row: ${chromeText}`);
        const curlSpeed = await list.locator('[data-req-app="curl"] [data-testid=req-app-speed]').innerText();
        if (curlSpeed.trim() !== "—") throw new Error(`curl (closed) shows a speed: ${curlSpeed}`);
        for (const width of WIDTHS) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
          await page.screenshot({ path: path.join(shots, `requests-by-app-${width}.png`) });
        }
        await page.setViewportSize({ width: 1100, height: 800 });
        await page.getByRole("button", { name: "Total", exact: true }).click();
        await until(async () => (await order())[0] === "curl", "curl first by total");
        await page.getByRole("button", { name: "Speed", exact: true }).click();
        await until(async () => (await order())[0] === "Google Chrome", "Chrome first by speed again");
        // A click shows the app's connections, filtered, each with its speed.
        await chrome.click();
        await page.locator("main [data-request=c1]").waitFor({ timeout: 8000 });
        if (await page.locator("main [data-request=t1]").count()) throw new Error("the list is not filtered to Chrome");
        // textContent, not innerText: rows are in content-visibility:auto
        // blocks, and innerText of a block not yet painted is "".
        const speedEl = page.locator("main [data-request=c1] [data-testid=req-speed]");
        await speedEl.waitFor({ timeout: 8000 });
        const sp = (await speedEl.textContent()) || "";
        if (!sp.includes("↓2.3 MB/s")) throw new Error(`connection speed: ${sp}`);
        if (await page.locator("main [data-request=u1] [data-testid=req-speed]").count()) throw new Error("a closed connection shows a speed");
        // By app has no rows to select: open details close.
        await page.locator("main [data-request=c1] button").click();
        await page.locator("[data-request-detail]").waitFor();
        await page.getByRole("button", { name: "By app", exact: true }).click();
        await list.locator("[data-req-app]").first().waitFor();
        if (await page.locator("[data-request-detail]").count()) throw new Error("the details stay open beside By app");
      } finally {
        await page.setViewportSize({ width: 1100, height: 800 });
        await page.unroute("**/v1/requests?*", stub);
        await page.evaluate(() => {
          for (const k of ["linker.req.app", "linker.req.view", "linker.req.appSort"]) localStorage.removeItem(k);
        });
      }
    });

    // requestStub answers GET /v1/requests with what rows() gives.
    const requestStub = async (rows, fn) => {
      const list = /\/v1\/requests(\?|$)/;
      const forget = () => page.evaluate(() => Object.keys(localStorage).filter((k) => k.startsWith("linker.req.")).forEach((k) => localStorage.removeItem(k)));
      await forget();
      await page.route(list, (r) => r.fulfill({ json: { requests: rows(), total: rows().length } }));
      try {
        await fn();
      } finally {
        await page.unroute(list);
        await forget();
      }
    };
    const requestAt = Date.now();
    const madeUp = (id, host, i) => ({ id, host, app: "Safari", network: "tcp", dest_port: "443", rule: "final", chain: ["Proxy", "Tokyo 01"], upload: 1000, download: 2000, start: new Date(requestAt - i * 1000).toISOString(), end: new Date(requestAt - i * 1000 + 500).toISOString(), via: "proxy" });

    await step(page, problems, shots, "Requests: of 1000 only the rows near the view are drawn, and the ones being read stay put when new ones come", async () => {
      let rows = Array.from({ length: 1000 }, (_, i) => madeUp(`m${i}`, `h${i}.many.test`, i));
      await requestStub(() => rows, async () => {
        await go("requests");
        const list = page.locator("main [data-request-list]");
        const drawn = async () => {
          const n = await page.locator("main [data-request]").count();
          if (n < 10 || n >= 80) throw new Error(`${n} rows drawn, want fewer than 80`);
        };
        await page.locator('main [data-request="m0"]').waitFor();
        await drawn();
        await list.evaluate((el) => (el.scrollTop = el.scrollHeight / 2));
        // A row in the middle of the view, and how far down the list it is.
        const middle = () => list.evaluate((el) => {
          const box = el.getBoundingClientRect();
          const row = [...el.querySelectorAll("[data-row-key]")].find((r) => r.getBoundingClientRect().top > box.top + box.height / 2);
          return row && { key: row.dataset.rowKey, y: row.getBoundingClientRect().top - box.top };
        });
        const was = await until(middle, "rows in the middle of the list");
        await sleep(200);
        await drawn();
        rows = [...Array.from({ length: 5 }, (_, i) => madeUp(`n${i}`, `n${i}.many.test`, -5 + i)), ...rows];
        await until(async () => (await page.locator("main [data-request]").first().getAttribute("aria-setsize")) === "1005", "the new requests in the list");
        const now = await list.evaluate((el, key) => {
          const row = el.querySelector(`[data-row-key="${key}"]`);
          return row && row.getBoundingClientRect().top - el.getBoundingClientRect().top;
        }, was.key);
        if (now === null || Math.abs(now - was.y) > 2) throw new Error(`the row moved from ${was.y} to ${now}`);
        await drawn();
      });
    });

    await step(page, problems, shots, "Requests: repeats fold into one row with their number, which stays selected as it grows", async () => {
      let rows = [madeUp("r2", "again.test", 1), madeUp("r1", "again.test", 2), madeUp("o1", "other.test", 3)];
      await requestStub(() => rows, async () => {
        await go("requests");
        const row = page.locator('main [data-row-key="r1"]');
        const times = row.locator("[data-testid=req-count]");
        await until(async () => (await times.count()) === 1 && (await times.textContent()).trim() === "×2", "×2");
        await row.locator("button").click();
        await page.locator("[data-request-detail]").waitFor();
        rows = [madeUp("r3", "again.test", 0), ...rows];
        await until(async () => (await times.textContent()).trim() === "×3", "×3");
        if ((await row.getAttribute("aria-current")) !== "true" || (await page.locator("main [data-request][aria-current=true]").count()) !== 1) throw new Error("the row lost its selection");
        if (!(await page.locator("[data-request-detail]").innerText()).includes("again.test")) throw new Error("the details changed");
        await page.keyboard.press("Escape");
        await page.locator("main [data-testid=req-fold]").click();
        await until(async () => (await page.locator("main [data-request]").count()) === 4, "each request in a row of its own");
      });
    });

    await step(page, problems, shots, "Requests: Ask the assistant shows only once the assistant is set up", async () => {
      let ready = false;
      const assistant = async (r) => {
        const res = await r.fetch();
        return r.fulfill({ status: 200, json: { ...(await res.json()), ready } });
      };
      await page.route("**/v1/assistant", assistant);
      try {
        await requestStub(() => [madeUp("a1", "ask.test", 1)], async () => {
          const ask = page.locator("[data-request-ask]");
          for (ready of [false, true]) {
            await go("requests");
            const read = page.waitForResponse((r) => new URL(r.url()).pathname === "/v1/assistant");
            await page.locator('main [data-request="a1"] button').click();
            await read;
            await page.locator("[data-request-edit-rule]").waitFor();
            await sleep(200);
            if ((await ask.count()) !== (ready ? 1 : 0)) throw new Error(ready ? "no Ask the assistant" : "Ask the assistant without a model");
          }
          for (const width of WIDTHS) {
            await page.setViewportSize({ width, height: 800 });
            await sleep(150);
            const found = await overflow(page);
            if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
          }
        });
      } finally {
        await page.setViewportSize({ width: 1100, height: 800 });
        await page.unroute("**/v1/assistant", assistant);
      }
    });

    await step(page, problems, shots, "Backups: scheduled backups switch, interval, keep, back up now; listed as Scheduled", async () => {
      await go("backups");
      const card = page.locator("main [data-autobackup]");
      await card.waitFor();
      await card.locator("button[role=switch]").click();
      await until(async () => (await api("GET", "/v1/backups/schedule")).enabled === true, "turned on");
      await card.locator("[data-autobackup-interval]").selectOption("12h");
      await card.locator("[data-autobackup-keep]").selectOption("3");
      await until(async () => {
        const a = await api("GET", "/v1/backups/schedule");
        return a.interval === "12h" && a.keep === 3;
      }, "interval and keep saved");
      await card.locator("[data-autobackup-run]").click();
      await until(async () => (await page.locator("main [data-backup-kind=auto]").count()) === 1, "listed as Scheduled");
      if (!/1 kept/.test(await card.innerText())) throw new Error(`count: ${await card.innerText()}`);
      for (const width of [860, 1100]) {
        await page.setViewportSize({ width, height: 800 });
        await sleep(150);
        const found = await overflow(page);
        if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
        if (ALL_SHOTS) await page.screenshot({ path: path.join(shots, `autobackup-on-${width}.png`), fullPage: true });
      }
      await api("PATCH", "/v1/backups/schedule", { enabled: false });
    });

    await step(page, problems, shots, "Backups: WebDAV set up with a write-only password, plain-http warning, test, upload without credentials", async () => {
      // A WebDAV server in this process: Basic auth, MKCOL, PUT, PROPFIND, DELETE.
      const dav = { files: new Map(), dirs: new Set(["/"]), auth: [] };
      const davServer = http.createServer((req, res) => {
        const chunks = [];
        req.on("data", (c) => chunks.push(c));
        req.on("end", () => {
          dav.auth.push(req.headers.authorization || "");
          if (req.headers.authorization !== "Basic " + Buffer.from("smoke:dav-smoke-pw").toString("base64")) return res.writeHead(401).end();
          const p = decodeURIComponent(new URL(req.url, "http://x").pathname);
          const dir = p.replace(/\/?$/, "/");
          if (req.method === "MKCOL") return res.writeHead(dav.dirs.has(dir) ? 405 : (dav.dirs.add(dir), 201)).end();
          if (req.method === "PUT") return dav.files.set(p, Buffer.concat(chunks)), res.writeHead(201).end();
          if (req.method === "DELETE") return res.writeHead(dav.files.delete(p) ? 204 : 404).end();
          if (req.method === "GET") return dav.files.has(p) ? res.writeHead(200).end(dav.files.get(p)) : res.writeHead(404).end();
          if (req.method === "PROPFIND") {
            const items = [...dav.files.keys()].filter((f) => f.startsWith(dir) && !f.slice(dir.length).includes("/"));
            const body = `<?xml version="1.0"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>${dir}</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>${items.map((f) => `<D:response><D:href>${f}</D:href><D:propstat><D:prop><D:resourcetype/><D:getcontentlength>${dav.files.get(f).length}</D:getcontentlength><D:getlastmodified>${new Date().toUTCString()}</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`).join("")}</D:multistatus>`;
            return res.writeHead(207, { "Content-Type": "application/xml" }).end(body);
          }
          res.writeHead(405).end();
        });
      });
      await new Promise((r) => davServer.listen(0, "127.0.0.1", r));
      try {
        const davURL = `http://127.0.0.1:${davServer.address().port}/linker`;
        await go("backups");
        const card = page.locator("main [data-webdav]");
        await card.waitFor();
        await card.locator("[data-webdav-setup]").click(); // not set up: the form is folded
        await card.locator("[data-webdav-url]").fill(davURL);
        await card.locator("[data-webdav-http]").waitFor(); // plain http: the warning shows
        await card.locator("[data-webdav-user]").fill("smoke");
        await card.locator("[data-webdav-password]").fill("dav-smoke-pw");
        await card.locator("[data-webdav-save]").click();
        await until(async () => (await api("GET", "/v1/backups/webdav")).password_set === true, "password saved");
        const view = JSON.stringify(await api("GET", "/v1/backups/webdav"));
        if (view.includes("dav-smoke-pw")) throw new Error("the API returned the password");
        await until(async () => (await card.locator("[data-webdav-password]").inputValue()) === "", "the password field is emptied");
        await card.locator("[data-webdav-test]").click();
        await until(async () => (await page.locator("text=WebDAV works").count()) > 0, "test passes");
        await card.locator("[data-webdav-upload]").click();
        await until(async () => [...dav.files.keys()].some((f) => /^\/linker\/linker-[a-z0-9-]+-\d{8}-\d{6}\.linker-backup\.json$/.test(f)), "a backup uploaded");
        for (const [name, body] of dav.files) {
          const text = body.toString();
          if (text.includes(cred) || /"password":\s*"ui-smoke"/.test(text)) throw new Error(`${name} holds a node credential`);
        }
        const logs = JSON.stringify(await api("GET", "/v1/logs?limit=2000"));
        if (logs.includes("dav-smoke-pw")) throw new Error("the WebDAV password is in the log");
        // Restore from WebDAV: the folder's backups, one previewed.
        await card.locator("[data-webdav-list]").click();
        const row = card.locator("[data-webdav-file]").first();
        await row.waitFor();
        await row.getByRole("button").last().click();
        await until(async () => (await page.locator("text=/WebDAV · /").count()) > 0, "the WebDAV backup previewed");
        for (const width of [860, 1100]) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
          if (ALL_SHOTS) await card.screenshot({ path: path.join(shots, `webdav-${width}.png`) });
        }
      } finally {
        await api("PATCH", "/v1/backups/webdav", { enabled: false, url: "", clear_password: true });
        davServer.close();
      }
    });

    await step(page, problems, shots, "Backups: encrypted download with a passphrase; the file opens only with it", async () => {
      const phrase = "smoke backup passphrase";
      await go("backups");
      const actions = page.locator("main [data-backup-actions]");
      await actions.waitFor();
      // Including credentials turns encryption on; two different
      // passphrases keep Download off and say so.
      await actions.getByText("Include node credentials").click();
      if (!(await actions.locator("[data-backup-encrypt]").isChecked())) throw new Error("credentials did not turn encryption on");
      await actions.locator("[data-backup-passphrase]").fill(phrase);
      await actions.locator("[data-backup-passphrase-again]").fill(phrase + "x");
      await actions.locator("text=The two passphrases are not the same.").waitFor();
      if (!(await actions.locator("[data-backup-download]").isDisabled())) throw new Error("Download is on with different passphrases");
      // Recovery points download with the same options: off as well.
      const points = page.locator("main [data-backup-point-download]");
      if ((await points.count()) === 0) await api("POST", "/v1/profile/checkpoint", { reason: "ui-smoke" }), await points.first().waitFor();
      for (const b of await points.all()) if (!(await b.isDisabled())) throw new Error("a recovery point downloads with different passphrases");
      await actions.locator("[data-backup-passphrase-again]").fill(phrase);
      const theme = (t) => page.evaluate((v) => (v ? document.documentElement.setAttribute("data-theme", v) : document.documentElement.removeAttribute("data-theme")), t);
      const before = await page.evaluate(() => document.documentElement.getAttribute("data-theme"));
      for (const scheme of ["light", "dark"]) {
        await theme(scheme);
        await sleep(150);
        await actions.screenshot({ path: path.join(shots, `backup-encrypt-${scheme}.png`) });
      }
      await theme(before);
      const [download] = await Promise.all([page.waitForEvent("download"), actions.locator("[data-backup-download]").click()]);
      if (!/\.linker-backup\.enc$/.test(download.suggestedFilename())) throw new Error(`file name: ${download.suggestedFilename()}`);
      const file = path.join(shots, "..", download.suggestedFilename());
      await download.saveAs(file);
      const text = fs.readFileSync(file, "utf8");
      if (!text.includes("linker-backup-encrypted") || text.includes(cred) || text.includes(phrase)) throw new Error("the file is not encrypted, or shows a secret");
      // Import: it asks for the passphrase; a wrong one says so.
      await actions.locator("input[type=file]").setInputFiles(file);
      const locked = page.locator("main [data-backup-locked]");
      await locked.waitFor();
      await locked.locator("[data-backup-open-passphrase]").fill("not the passphrase");
      await locked.locator("[data-backup-open]").click();
      await locked.locator("text=Wrong passphrase").waitFor();
      // The refused preview (401, wrong passphrase) is expected.
      const rest = problems.filter((p) => !/status of 401/.test(p));
      problems.length = 0;
      problems.push(...rest);
      for (const scheme of ["light", "dark"]) {
        await theme(scheme);
        await sleep(150);
        await locked.screenshot({ path: path.join(shots, `backup-unlock-${scheme}.png`) });
      }
      await theme(before);
      await locked.locator("[data-backup-open-passphrase]").fill(phrase);
      await locked.locator("[data-backup-open]").click();
      await until(async () => (await locked.count()) === 0 && (await page.locator("main section[aria-label='Review changes']").count()) > 0, "previewed with the passphrase");
      for (const width of [860, 1100]) {
        await page.setViewportSize({ width, height: 800 });
        await sleep(150);
        const found = await overflow(page);
        if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
      }
      const logs = JSON.stringify(await api("GET", "/v1/logs?limit=2000"));
      if (logs.includes(phrase)) throw new Error("the passphrase is in the log");
      await actions.getByText("Include node credentials").click();
    });

    await step(page, problems, shots, "Restore without credentials: the line is kept, marked and refused; adding its link again fills it in", async () => {
      const name = "Restore Check";
      const link = `ss://${cred}@127.0.0.1:25001#${encodeURIComponent(name)}`;
      await api("POST", "/v1/nodes/import", { text: link });
      // A public backup, then the line is gone here: restoring it brings
      // the line back without its password.
      const exp = await api("POST", "/v1/profile/backup", { include_secrets: false });
      await api("POST", "/v1/nodes/remove", { names: [name] });
      const preview = await api("POST", "/v1/profile/restore/preview", { data: exp.data });
      if (!preview.can_apply || !(preview.warning_details || []).some((w) => w.code === "missing_credentials" && w.params?.name === name)) throw new Error(`preview: can_apply ${preview.can_apply}, issues ${JSON.stringify(preview.issues)}, warnings ${JSON.stringify(preview.warning_details)}`);
      await api("POST", "/v1/profile/restore", { preview_id: preview.preview_id });
      const nodes = (await api("GET", "/v1/nodes")).nodes;
      if (!nodes.some((n) => n.name === name && n.missing_credentials)) throw new Error("not marked");
      const compiled = await api("GET", "/v1/profile/compiled");
      const out = compiled.outbounds.find((o) => o.tag === name);
      if (!out || out.type !== "block" || out.server) throw new Error(`outbound: ${JSON.stringify(out)}`);
      try {
        await go("locations");
        const badge = page.locator(`main [data-missing-credentials="${name}"]`);
        await until(async () => (await badge.count()) > 0, "marked on the Lines page");
        if (ALL_SHOTS) await page.locator(`main [data-line="${name}"]`).first().screenshot({ path: path.join(shots, "missing-credentials-line.png") });
        await badge.first().click();
        const dialog = page.getByRole("dialog");
        await dialog.locator("textarea").fill(link);
        await dialog.getByRole("button", { name: "Import" }).click();
        await until(async () => !(await api("GET", "/v1/nodes")).nodes.some((n) => n.name === name && n.missing_credentials), "filled in");
        await until(async () => (await badge.count()) === 0, "the mark is gone");
        const again = (await api("GET", "/v1/profile/compiled")).outbounds.find((o) => o.tag === name);
        if (!again || again.type !== "shadowsocks") throw new Error(`after filling: ${JSON.stringify(again && again.type)}`);
      } finally {
        await api("POST", "/v1/nodes/remove", { names: [name] }).catch(() => {});
      }
    });

    await step(page, problems, shots, "Logs: level filter, search, pause counts new lines, copy, export report; secrets masked", async () => {
      const listen = (await api("GET", "/v1/status")).listen;
      const via = (site) => viaLinker(listen, site);
      await via("logs-one.test");
      await until(async () => (await api("GET", "/v1/logs?source=core&level=error&limit=50")).logs.length > 0, "core errors logged");
      // The fixture's node password never reaches the log.
      const raw = JSON.stringify(await api("GET", "/v1/logs?limit=2000"));
      if (raw.includes("ui-smoke-password") || /password: ui-smoke\b/.test(raw)) throw new Error("a password is in the log");
      await go("logs");
      const rows = page.locator("main [data-logs] [data-log-level]");
      await until(async () => (await rows.count()) > 0, "log lines shown");
      const shown = page.locator("main [data-shown]");
      // Errors only.
      const errors = page.locator('main [role=group][aria-label="Level"] button', { hasText: "Errors" });
      await errors.click();
      await until(async () => /^\d+ of /.test(await shown.innerText()), "level filter summary");
      const levels = await rows.evaluateAll((els) => [...new Set(els.map((e) => e.getAttribute("data-log-level")))]);
      if (levels.some((l) => l !== "error")) throw new Error(`levels under Errors: ${levels}`);
      // Pause: new lines are counted, not shown.
      const before = await rows.count();
      await page.locator("main [data-logs-pause]").click();
      await via("logs-two.test");
      await until(async () => /\(\d+ new line/.test(await page.locator("main [data-logs-pause]").innerText()), "new lines counted while paused");
      if ((await rows.count()) !== before) throw new Error("the list changed while paused");
      await page.locator("main [data-logs-pause]").click();
      await until(async () => (await rows.count()) > before, "resume shows the new lines");
      // Search narrows to the second site.
      await page.locator("main h1").click();
      await page.keyboard.press("/");
      await until(async () => page.evaluate(() => document.activeElement?.hasAttribute("data-search")), "/ opens the search");
      await page.keyboard.type("logs-two.test");
      await until(async () => (await rows.count()) > 0 && (await rows.allInnerTexts()).every((x) => x.includes("logs-two.test")), "search");
      await page.locator("main [data-logs-copy]").click();
      await until(async () => (await page.locator("text=/\\d+ lines? copied/").count()) > 0, "copy says how many lines");
      const text = await page.locator("main").innerText();
      if (text.includes("ui-smoke-password")) throw new Error("a password is on the Logs page");
      // Export report: a zip with diagnostics.json and logs.txt, no password.
      const [download] = await Promise.all([page.waitForEvent("download"), page.locator("main [data-logs-export]").click()]);
      if (!/^linker-diagnostics-\d{8}-\d{6}\.zip$/.test(download.suggestedFilename())) throw new Error(`report name: ${download.suggestedFilename()}`);
      const zip = fs.readFileSync(await download.path());
      if (zip.subarray(0, 2).toString() !== "PK" || !zip.includes("diagnostics.json") || !zip.includes("logs.txt")) throw new Error("the report is not the expected zip");
      const report = await api("GET", "/v1/diagnostics");
      const reportText = JSON.stringify(report);
      if (/password: ui-smoke\b|"ui-smoke"|ui-smoke-password|aes-128-gcm:/.test(reportText) || reportText.includes(cred)) throw new Error("a secret is in the report");
      if (!report.profile.nodes.some((n) => n.name === "Tokyo 01")) throw new Error("the report lists no nodes");
      await page.locator("main [data-search]").focus();
      await page.keyboard.press("Escape");
      await errors.click();
      for (const width of [860, 1100]) {
        await page.setViewportSize({ width, height: 800 });
        await sleep(150);
        const found = await overflow(page);
        if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
      }
    });

    await step(page, problems, shots, "Policy groups: a big group has its own search and region filter; the current member is marked", async () => {
      const names = Array.from({ length: 30 }, (_, i) => `${i % 2 ? "🇯🇵 Osaka" : "🇺🇸 Dallas"} Q${String(i).padStart(2, "0")}`);
      await api("POST", "/v1/nodes/import", { text: lines(names, 21000) });
      try {
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" });
        await go("policies");
        const card = page.locator('main [data-group="Proxy"]');
        await card.waitFor();
        if (!(await card.locator("[data-group-current]").innerText()).includes("Tokyo 01")) throw new Error("no current member in the header");
        if ((await card.locator('[data-member="Tokyo 01"]').getAttribute("aria-current")) !== "true") throw new Error("the current member is not marked");
        const members = card.locator("[data-member]");
        const all = await members.count();
        if (await card.locator("[data-shown]").count()) throw new Error("a summary before filtering");
        await card.locator('[role=group] button', { hasText: /^Japan/ }).click();
        await until(async () => (await members.count()) < all && (await members.count()) >= 15, "region filter");
        await card.locator("[data-search-toggle]").click();
        await card.locator("[data-search]").fill("Q01");
        await until(async () => (await members.count()) === 1, "search within the group");
        await go("policies");
        await until(async () => (await card.locator("[data-member]").count()) === 1, "group filters remembered");
        if (!(await card.locator("[data-search]").count())) throw new Error("a remembered search is folded");
        await card.locator("button", { hasText: "Clear filters" }).click();
        await until(async () => (await card.locator("[data-member]").count()) === all, "cleared");
        // A group folds to its name and what it uses, and opens again.
        const head = card.locator(":scope > button");
        await head.click();
        await until(async () => (await card.locator("[data-member]").count()) === 0 && (await head.getAttribute("aria-expanded")) === "false", "the group folds");
        await head.click();
        await until(async () => (await card.locator("[data-member]").count()) > 0, "the group opens");
      } finally {
        await api("POST", "/v1/nodes/remove", { names });
        await page.evaluate(() => Object.keys(localStorage).filter((k) => /^linker\.(pol|req)\./.test(k)).forEach((k) => localStorage.removeItem(k)));
      }
    });

    await step(page, problems, shots, "Lines: service tags, Check services with its first-use note, Works with filter", async () => {
      // A line never checked, at a closed local port: a check through it
      // fails at once, and nothing leaves the machine.
      await api("POST", "/v1/nodes/import", { text: lines(["Smoke unchecked"], 23900) });
      try {
        await page.evaluate(() => ["linker.unl.noted", "linker.loc.works", "linker.loc.src", "linker.loc.region", "linker.loc.q"].forEach((k) => localStorage.removeItem(k)));
        await go("locations");
        const tag = (line, svc) => page.locator(`main [data-line="${line}"] [data-unlock-tag="${svc}"]`);
        await tag("Tokyo 01", "netflix").waitFor();
        const want = [
          ["Tokyo 01", "netflix", "Netflix JP", "available"],
          ["Tokyo 01", "chatgpt", "ChatGPT JP", "available"],
          ["Tokyo 01", "claude", "Claude ✗", "blocked"],
          ["US West", "netflix", "Netflix US · own titles", "partial"],
          ["US West", "youtube-premium", "YouTube Premium · limited", "partial"],
          ["US West", "gemini", "Gemini !", "error"],
        ];
        // Sections off screen are not rendered (content-visibility: auto),
        // and innerText of what is not rendered is "": read the tag's text
        // from the DOM, after bringing its row into view.
        for (const [line, svc, text, status] of want) {
          // textContent: a tag that does not fit is behind "+N", not shown.
          const el = tag(line, svc);
          if ((await el.textContent()).trim() !== text) throw new Error(`${line} ${svc} tag: ${await el.textContent()}`);
          if ((await el.getAttribute("data-unlock-status")) !== status) throw new Error(`${line} ${svc} status`);
        }
        // Works first: the blocked one after them.
        const order = await page.locator('main [data-line="Tokyo 01"] [data-unlock-tag]').evaluateAll((els) => els.map((e) => e.getAttribute("data-unlock-tag")));
        if (order.join() !== "netflix,chatgpt,claude") throw new Error(`tag order ${order.join()}`);
        const title = await tag("US West", "gemini").getAttribute("title");
        if (!/^Gemini: no answer \(timed out\)\nChecked /.test(title || "")) throw new Error(`error title: ${title}`);
        if (/127\.0\.0\.1/.test(title)) throw new Error("an address in a tag's title");
        // Screen readers hear what the hover says.
        if ((await tag("US West", "gemini").getAttribute("aria-label")) !== title) throw new Error("a tag's aria-label is not its title");
        // What does not fit on the line is listed by "+N", by keyboard too.
        const more = page.locator('main [data-line="US West"] [data-unlock-more]');
        if (await more.count()) {
          await more.focus();
          await page.keyboard.press("Enter");
          const all = page.locator("[role=dialog] [data-unlock-all]");
          await all.first().waitFor();
          if ((await all.count()) !== (await page.locator('main [data-line="US West"] [data-unlock-tag]').count())) throw new Error("+N does not list every result");
          await page.keyboard.press("Escape");
          if (await all.count()) throw new Error("Esc leaves the service list open");
        }
        await page.locator('main [data-line="Smoke unchecked"]').waitFor();
        if (await page.locator('main [data-line="Smoke unchecked"] [data-unlock-tags]').count()) throw new Error("a line never checked has tags");

        // Works with: available and own titles stay; refused and unchecked go.
        const shownLines = async () => (await page.locator("main [data-line]").evaluateAll((els) => els.map((e) => e.getAttribute("data-line")))).sort().join();
        await page.locator("main [data-filters-button]").click();
        const works = page.locator('[role=dialog] [role=group][aria-label="Works with"]');
        await works.waitFor();
        await works.locator("button", { hasText: /^Netflix/ }).click();
        await until(async () => (await shownLines()) === "Tokyo 01,US West", "Works with Netflix keeps available and own titles");
        await works.locator("button", { hasText: /^Claude/ }).click();
        await until(async () => (await shownLines()) === "US West", "Works with Claude leaves out the refused line");
        if (ALL_SHOTS) await page.screenshot({ path: path.join(shots, "lines-works-with.png") });
        await page.keyboard.press("Escape");
        const chip = page.locator("main button", { hasText: "Works with Claude" });
        await chip.waitFor();
        await chip.click();
        await until(async () => (await shownLines()) === "Smoke unchecked,Tokyo 01,US West", "Works with cleared");

        // Check services: the first time, a note under the toolbar; the
        // check can be stopped.
        const check = page.locator("main [data-unlock-check]");
        if ((await check.innerText()).trim() !== "Check services") throw new Error(`button: ${await check.innerText()}`);
        if (await page.locator("main [data-unlock-note]").count()) throw new Error("the note shows before the first check");
        await check.click();
        const note = page.locator("main [data-unlock-note]");
        await note.waitFor();
        if (!(await note.innerText()).includes("through the lines shown")) throw new Error(`note: ${await note.innerText()}`);
        if (!((await note.locator("a").getAttribute("href")) || "").includes("privacy.md#service-checks")) throw new Error("the note does not link the privacy policy");
        await until(async () => (await page.locator("main [data-unlock-running], main [data-unlock-stop]").count()) > 0 || (await api("GET", "/v1/unlock")).results["Smoke unchecked"], "the check starts");
        if (await page.locator("main [data-unlock-stop]").count()) {
          await page.locator("main [data-unlock-stop]").click().catch(() => {});
        }
        await until(async () => !(await api("GET", "/v1/unlock")).running && (await page.locator("main [data-unlock-check]").count()) > 0, "the check ends", 20000);
        if (await page.locator("main [data-unlock-tag]").filter({ hasText: /127\.0\.0\.1/ }).count()) throw new Error("an address in a tag");
        // Once on this device: not again after a reload.
        await go("locations");
        await page.locator("main [data-unlock-check]").click();
        await sleep(600);
        if (await page.locator("main [data-unlock-note]").count()) throw new Error("the first-use note shows again");
        if (await page.locator("main [data-unlock-stop]").count()) await page.locator("main [data-unlock-stop]").click().catch(() => {});
        await until(async () => !(await api("GET", "/v1/unlock")).running, "the second check ends", 20000);
        for (const width of [860, 1100]) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`Lines ${width}px: ${found.join("; ")}`);
        }
        await page.setViewportSize({ width: 1100, height: 800 });
      } finally {
        await api("POST", "/v1/unlock/cancel", {}).catch(() => {});
        await api("POST", "/v1/nodes/remove", { names: ["Smoke unchecked"] });
        await page.evaluate(() => ["linker.loc.works"].forEach((k) => localStorage.removeItem(k)));
      }
    });

    await step(page, problems, shots, "Lines: 600 lines filter fast, filters are remembered, the current line is shown and found", async () => {
      // Lines that point at a closed local port: nothing leaves the machine.
      const places = ["🇯🇵 Tokyo", "🇺🇸 Seattle", "🇭🇰 Hong Kong", "🇸🇬 Singapore", "🇩🇪 Frankfurt", "🇬🇧 London", "🇰🇷 Seoul", "🇹🇼 Taipei"];
      const names = Array.from({ length: 600 }, (_, i) => `${places[i % places.length]} P${String(i).padStart(3, "0")}`);
      const text = lines(names, 22000);
      await api("POST", "/v1/nodes/import", { text });
      try {
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" });
        await go("locations");
        const shown = page.locator("main [data-shown]");
        await until(async () => (await page.locator("main [data-line]").count()) >= 600, "600 lines listed");
        if (await page.locator("main [data-current-card]").count()) throw new Error("the current line card is back");
        if (!(await page.locator("main [data-locate]").getAttribute("title")).includes("Tokyo 01")) throw new Error("the locate button does not name the current line");
        if ((await page.locator('main [data-line="Tokyo 01"]').getAttribute("aria-current")) !== "true") throw new Error("the current line is not marked");
        const timed = async (what, act, done, ms) => {
          const t0 = Date.now();
          await act();
          await until(done, what, 3000);
          const took = Date.now() - t0;
          if (took > ms) throw new Error(`${what} took ${took} ms (limit ${ms})`);
          return took;
        };
        // One row: region chips, a search icon, Filters; no summary yet.
        if ((await shown.count()) || (await page.locator("main [data-search]").count())) throw new Error("search field or summary shown before filtering");
        const total = String(await page.locator("main [data-line]").count());
        await page.locator("main h1").click();
        const search = await timed(
          "search",
          async () => {
            await page.keyboard.press("/");
            await until(async () => page.evaluate(() => document.activeElement?.hasAttribute("data-search")), "/ opens the search", 1000);
            await page.keyboard.type("P123");
          },
          async () => /^1 of /.test(await shown.innerText().catch(() => "")),
          900,
        );
        if ((await shown.innerText()).match(/of (\d+)/)?.[1] !== total) throw new Error(`summary: ${await shown.innerText()}, ${total} lines`);
        // Regions the search leaves empty give their place up: no "0" chips.
        const counts = await page.locator('main [role=group][aria-label="Region"] > button').allInnerTexts();
        if (counts.some((c) => /\s0$/.test(c.trim()))) throw new Error(`empty regions still shown: ${counts.join(", ")}`);
        await page.keyboard.press("Escape");
        await until(async () => (await shown.count()) === 0 && (await page.locator("main [data-search]").count()) === 0, "search cleared and folded");
        await page.keyboard.press("Control+f");
        await until(async () => page.evaluate(() => document.activeElement?.hasAttribute("data-search")), "Ctrl+F opens the search");
        await page.keyboard.press("Escape");
        // Filters popover: Tab walks through it and out (closing it); Esc
        // closes it with focus back on the button; grouping and sorting
        // are not counted as filters.
        const filters = page.locator("main [data-filters-button]");
        await filters.click();
        await until(async () => page.evaluate(() => !!document.activeElement?.closest("main [role=dialog]")), "focus in the popover");
        for (let i = 0; i < 12 && (await filters.getAttribute("aria-expanded")) === "true"; i++) await page.keyboard.press("Tab");
        if ((await filters.getAttribute("aria-expanded")) !== "false") throw new Error("Tab out of the popover does not close it");
        await filters.click();
        await page.locator("main [role=dialog] button", { hasText: "By speed" }).click();
        if ((await filters.innerText()).trim() !== "Filters") throw new Error(`sorting counted as a filter: ${await filters.innerText()}`);
        await page.locator("main [role=dialog] button", { hasText: "As listed" }).click();
        await page.keyboard.press("Escape");
        if (!(await page.evaluate(() => document.activeElement?.hasAttribute("data-filters-button")))) throw new Error("focus not back on Filters after Esc");
        // More: the regions past the first five, in a popover; Esc gives
        // focus back.
        const more = page.locator("main [data-more]");
        await more.click();
        const taipei = page.locator("main [role=dialog] button", { hasText: /^Taiwan/ });
        await taipei.waitFor();
        await page.keyboard.press("Escape");
        if (!(await page.evaluate(() => document.activeElement?.hasAttribute("data-more")))) throw new Error("focus not back on More after Esc");
        await more.click();
        await taipei.click();
        await until(async () => (await shown.innerText()).startsWith("75 of"), "a region from More");
        await page.locator("main button", { hasText: "Clear filters" }).click();
        await until(async () => (await shown.count()) === 0, "cleared");
        const japan = page.locator("main [role=group] button", { hasText: /^Japan/ });
        const chip = await timed("region filter", () => japan.click(), async () => (await shown.innerText().catch(() => "")).startsWith("76 of"), 500);
        // Remembered on this device.
        await go("locations");
        await until(async () => (await shown.innerText()).startsWith("76 of"), "filter remembered after reload");
        if ((await japan.getAttribute("aria-pressed")) !== "true") throw new Error("the Japan chip is not pressed after reload");
        // Show in list: the filter keeps Tokyo 01; with US only it must clear it.
        await page.locator("main [role=group] button", { hasText: /^United States/ }).click();
        await until(async () => (await shown.innerText()).startsWith("76 of"), "US filter");
        await page.locator("main [data-locate]").click();
        await until(async () => (await shown.count()) === 0, "locate clears the filter");
        await until(
          async () => page.locator('main [data-line="Tokyo 01"]').evaluate((el) => {
            const r = el.getBoundingClientRect();
            return r.top >= 0 && r.bottom <= innerHeight;
          }),
          "the current line scrolled into view",
        );
        // Lines are cards (no list view any more); the current one is
        // marked; a click switches lines.
        if (await page.locator('main [role=group][aria-label="View"]').count()) throw new Error("the list/cards switch is back");
        await page.locator("main [data-cards]").first().waitFor();
        if ((await page.locator('main [data-cards] [data-line="Tokyo 01"]').getAttribute("aria-current")) !== "true") throw new Error("the current card is not marked");
        await page.locator('main [data-cards] [data-line="US West"]').click();
        await until(async () => (await api("GET", "/v1/status")).groups.find((g) => g.name === "Proxy")?.selected === "US West", "a card click switches lines");
        // Opening the page scrolls to the current line, even far down.
        const far = names[names.length - 1];
        await api("POST", "/v1/groups/select", { group: "Proxy", member: far });
        await page.reload();
        await page.waitForSelector("main h1");
        await until(
          async () => page.locator(`main [data-line="${far}"]`).evaluate((el) => {
            const r = el.getBoundingClientRect();
            return r.top >= 0 && r.bottom <= innerHeight;
          }),
          "the current line shown on opening the page",
        );
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" });
        for (const width of [860, 1100]) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
        }
        console.log(`  lines: search ${search} ms, region filter ${chip} ms with ${total} lines`);
      } finally {
        await api("POST", "/v1/nodes/remove", { names });
        await page.evaluate(() => Object.keys(localStorage).filter((k) => k.startsWith("linker.loc.")).forEach((k) => localStorage.removeItem(k)));
      }
    });

    await step(page, problems, shots, "popovers stay inside the window and never widen the page (Lines, Requests, Policy groups; 1100 and 860)", async () => {
      // Eight regions, so every chip row has a "More" at its right end.
      const places = ["🇯🇵 Tokyo", "🇺🇸 Seattle", "🇭🇰 Hong Kong", "🇸🇬 Singapore", "🇩🇪 Frankfurt", "🇬🇧 London", "🇰🇷 Seoul", "🇹🇼 Taipei"];
      const names = Array.from({ length: 24 }, (_, i) => `${places[i % places.length]} W${String(i).padStart(2, "0")}`);
      await api("POST", "/v1/nodes/import", { text: lines(names, 23000) });
      // inside: the page and the main area do not scroll sideways and the
      // open panel lies within the window.
      const inside = () =>
        page.evaluate(() => {
          const out = [];
          const de = document.documentElement;
          if (de.scrollWidth > de.clientWidth + 1) out.push(`page ${de.scrollWidth} > ${de.clientWidth}`);
          for (const el of document.querySelectorAll("main, main *")) {
            const cs = getComputedStyle(el);
            if (["auto", "scroll"].includes(cs.overflowY) && el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 200 && !el.closest("[role=dialog], [aria-hidden]"))
              out.push(`${el.tagName.toLowerCase()}.${String(el.className).split(" ").slice(0, 3).join(".")} ${el.scrollWidth} > ${el.clientWidth}`);
          }
          for (const d of document.querySelectorAll("main [role=dialog]")) {
            const r = d.getBoundingClientRect();
            if (r.left < 0 || r.right > de.clientWidth + 1 || r.top < 0 || r.bottom > innerHeight + 1) out.push(`panel at ${Math.round(r.left)}..${Math.round(r.right)} x ${Math.round(r.top)}..${Math.round(r.bottom)}`);
          }
          return out;
        });
      const check = async (where, open) => {
        await open();
        await page.locator("main [role=dialog]").first().waitFor();
        await sleep(100);
        const found = await inside();
        await page.keyboard.press("Escape");
        if (found.length) throw new Error(`${where}: ${found.join("; ")}`);
      };
      try {
        for (const width of [1100, 860]) {
          await page.setViewportSize({ width, height: 800 });
          await go("locations");
          await page.locator("main [data-line]").first().waitFor();
          await check(`Lines More ${width}`, () => page.locator("main [data-more]").first().click());
          await check(`Lines Filters ${width}`, () => page.locator("main [data-filters-button]").click());
          await go("requests");
          await check(`Requests Filters ${width}`, () => page.locator("main [data-filters-button]").click());
          await go("policies");
          const card = page.locator('main [data-group="Proxy"]');
          await card.waitFor();
          await check(`Policy group More ${width}`, () => card.locator("[data-more]").click());
          // The group's More is at the right edge of the window.
          const right = await card.locator("[data-more]").evaluate((el) => document.documentElement.clientWidth - el.getBoundingClientRect().right);
          if (right > 320) throw new Error(`the group's More is not near the right edge (${Math.round(right)}px from it)`);
        }
        // The group header says what is used in a quiet line, no pill; the
        // member's card carries the tag.
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" });
        await go("policies");
        const head = page.locator('main [data-group="Proxy"] [data-group-current]');
        await until(async () => /^Using: Tokyo 01/.test(await head.innerText()), "the group's using line");
        if (await head.locator("span.rounded-full").count()) throw new Error("a pill in the group header");
        const member = page.locator('main [data-group="Proxy"] [data-member="Tokyo 01"]');
        // Waited for: a long group's members are drawn a frame after the header
        // (content-visibility), and have no innerText until then.
        await until(async () => (await member.innerText()).includes("Current"), "the current member's tag");
      } finally {
        await page.setViewportSize({ width: 1100, height: 800 });
        await api("POST", "/v1/nodes/remove", { names });
      }
    });

    await step(page, problems, shots, "Lines: source cards filter what is shown (by keyboard too); a source's switch takes its lines out of use for real; removing the source in use moves to a line left", async () => {
      // A subscription served from here: two lines on a closed port.
      const body = lines(["🇯🇵 Sub JP 1", "🇯🇵 Sub JP 2"], 24000);
      const srv = http.createServer((_, res) => res.end(body));
      await new Promise((r) => srv.listen(0, "127.0.0.1", r));
      const subURL = `http://127.0.0.1:${srv.address().port}/sub`;
      const proxy = async () => (await api("GET", "/v1/status")).groups.find((g) => g.name === "Proxy");
      const src = (id) => page.locator(`main [data-sources] [data-source="${id}"]`);
      try {
        await api("POST", "/v1/subscriptions/add", { name: "Smoke Sub", url: subURL, group: "Proxy", update: true });
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" });
        await go("locations");
        await src("subscription:Smoke Sub").waitFor();
        const shownLines = async () => page.locator("main [data-line]").count();
        const total = await shownLines();
        // A source card shows only its lines; All sources comes back. By
        // keyboard: Tab to a card, Enter.
        await src("subscription:Smoke Sub").focus();
        await page.keyboard.press("Enter");
        await until(async () => (await shownLines()) === 2 && (await src("subscription:Smoke Sub").getAttribute("aria-pressed")) === "true", "only its lines shown");
        await src("all").focus();
        await page.keyboard.press("Enter");
        await until(async () => (await shownLines()) === total && (await src("all").getAttribute("aria-pressed")) === "true", "every line again");
        // Filtering changed nothing in Linker.
        if ((await api("GET", "/v1/status")).sources.some((x) => !x.enabled)) throw new Error("browsing a source turned another off");
        // The switch: lines added by hand off. Tokyo 01 was in use, so the
        // main group moves to the subscription's line, and its lines leave
        // the main group; they stay shown, dimmed, with a note.
        await src("profile").getByRole("switch").click();
        await until(async () => (await api("GET", "/v1/status")).sources.find((x) => x.id === "profile")?.enabled === false, "the source turned off");
        const g = await proxy();
        if (!/^🇯🇵 Sub JP [12]$/.test(g.selected)) throw new Error(`selected: ${g.selected}`);
        if (g.members.includes("Tokyo 01")) throw new Error("a line of the source turned off is still in the main group");
        const note = page.locator('main [data-source-off="profile"]');
        await note.waitFor();
        if ((await shownLines()) !== total) throw new Error("lines of the source turned off are hidden");
        // The last source in use cannot be turned off.
        await src("subscription:Smoke Sub").getByRole("switch").click();
        await page.getByText("At least one source stays in use").first().waitFor();
        if ((await api("GET", "/v1/status")).sources.find((x) => x.id === "subscription:Smoke Sub")?.enabled !== true) throw new Error("the last source in use was turned off");
        // Back on from the note.
        await note.getByRole("button", { name: "Turn on" }).click();
        await until(async () => (await api("GET", "/v1/status")).sources.every((x) => x.enabled) && (await note.count()) === 0, "back on");
        // The original API form still works: only this source.
        await api("POST", "/v1/lines/from", { source: "subscription:Smoke Sub" });
        await go("locations");
        if ((await src("profile").getByRole("switch").getAttribute("aria-checked")) !== "false") throw new Error("lines_from not shown as the other sources off");
        await api("POST", "/v1/lines/from", { source: "all" });
        // Removing the subscription whose line is in use moves to a line left.
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "🇯🇵 Sub JP 1" });
        await api("POST", "/v1/subscriptions/remove", { names: ["Smoke Sub"] });
        const after = await proxy();
        if (!after.selected || after.selected.startsWith("🇯🇵 Sub JP") || after.selected === "Auto") throw new Error(`after removal: ${after.selected}`);
        for (const width of [860, 1100]) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
        }
      } finally {
        await api("POST", "/v1/lines/from", { source: "all" }).catch(() => {});
        if ((await api("GET", "/v1/subscriptions")).some((x) => x.name === "Smoke Sub")) await api("POST", "/v1/subscriptions/remove", { names: ["Smoke Sub"] });
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" });
        srv.close();
        await page.setViewportSize({ width: 1100, height: 800 });
      }
    });

    // A subscription of two lines served from here, removed at the end.
    const withSub = async (name, names, port, fn) => {
      let down = false;
      const srv = http.createServer((_, res) => {
        if (down) res.writeHead(503);
        res.end(down ? "" : lines(names, port));
      });
      await listen(srv);
      const subs = () => api("GET", "/v1/subscriptions");
      const card = page.locator(`main [data-source="subscription:${name}"]`);
      const menu = async (item) => {
        await card.locator("[aria-haspopup=menu]").click();
        await page.getByRole("menuitem", { name: item, exact: true }).click();
      };
      const url = `http://127.0.0.1:${srv.address().port}/sub`;
      try {
        await api("POST", "/v1/subscriptions/add", { name, url, group: "Proxy", update: true });
        await fn({ url, subs, card, menu, setDown: (v) => (down = v) });
      } finally {
        if ((await subs()).some((x) => x.name === name)) await api("POST", "/v1/subscriptions/remove", { names: [name] });
        srv.close();
      }
    };
    // expected takes the given problems out: a refusal the step asks for.
    const expected = (re) => {
      const rest = problems.filter((p) => !re.test(p));
      problems.length = 0;
      problems.push(...rest);
    };
    const undoButton = page.locator("[data-toast=ok]").getByRole("button", { name: "Undo", exact: true });

    await step(page, problems, shots, "Lines: Remove source asks first; Cancel keeps it, Undo brings it back, or says why not", async () => {
      await withSub("Smoke Remove", ["Rem HK 1", "Rem JP 1"], 25400, async ({ subs, card, menu, setDown }) => {
        const there = async () => (await subs()).find((x) => x.name === "Smoke Remove")?.nodes;
        const dlg = page.getByRole("dialog");
        await go("subscriptions");
        await menu("Remove source");
        await dlg.locator("[data-delete-confirm]").waitFor();
        if (!(await dlg.innerText()).includes("Its 2 lines go with it")) throw new Error(`dialog: ${await dlg.innerText()}`);
        await page.screenshot({ path: path.join(shots, "source-remove.png") });
        await dlg.getByRole("button", { name: "Cancel", exact: true }).click();
        await dlg.waitFor({ state: "detached" });
        if ((await there()) !== 2) throw new Error("removed by Cancel");
        await menu("Remove source");
        await dlg.locator("[data-delete-confirm]").click();
        await until(async () => (await there()) === undefined && (await card.count()) === 0, "the source removed");
        await undoButton.click();
        await until(async () => (await there()) === 2 && (await card.count()) === 1, "back with its lines");
        // While its address is down Undo cannot bring the lines back.
        await page.reload();
        await menu("Remove source");
        await dlg.locator("[data-delete-confirm]").click();
        await until(async () => (await there()) === undefined, "removed again");
        setDown(true);
        await undoButton.click();
        await page.locator("[data-toast=error]", { hasText: "could not be added back now" }).waitFor();
        expected(/status of [45]\d\d|HTTP 5\d\d/);
        if ((await there()) !== undefined) throw new Error("added back without its lines");
      });
    });

    await step(page, problems, shots, "Lines: a subscription's QR code is drawn only after the warning is passed", async () => {
      await withSub("Smoke QR", ["QR HK 1", "QR JP 1"], 25410, async ({ url, menu }) => {
        await go("subscriptions");
        await menu("Show QR code");
        const box = page.locator("[data-sub-qr]");
        const code = box.locator("svg:has(title)"); // the icons have no title
        await box.locator("[role=note]").waitFor();
        if (await code.count()) throw new Error("the code shows before the button");
        await box.getByRole("button", { name: "Show QR code" }).click();
        await code.waitFor();
        if ((await page.getByRole("dialog").innerText()).includes(url)) throw new Error("the address is written out");
        await page.keyboard.press("Escape");
        await box.waitFor({ state: "detached" });
      });
    });

    await step(page, problems, shots, "Lines: Add an automatic group; the line in use stays until Use it now", async () => {
      const saved = await api("GET", "/v1/profile?secrets=true");
      const groups = async () => (await api("GET", "/v1/status")).groups;
      const proxy = async () => (await groups()).find((g) => g.name === "Proxy");
      try {
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" });
        await page.evaluate(() => localStorage.removeItem("linker.loc.autoClosed"));
        await go("locations");
        const offer = page.locator("main [data-auto-add]");
        await offer.getByRole("button", { name: "Add an automatic group (fastest line)" }).click();
        const auto = await until(async () => (await groups()).find((g) => ["url-test", "smart"].includes(g.type))?.name, "the automatic group");
        const g = await proxy();
        if (!g.members.includes(auto)) throw new Error(`${auto} is not in Proxy: ${g.members}`);
        if (g.selected !== "Tokyo 01") throw new Error(`adding it changed the line: ${g.selected}`);
        await offer.waitFor({ state: "detached" });
        await page.locator("[data-toast=ok]", { hasText: "The line in use has not changed" }).getByRole("button", { name: "Use it now" }).click();
        await until(async () => (await proxy()).selected === auto, "the automatic group in use");
      } finally {
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" }).catch(() => {});
        const now = await api("GET", "/v1/profile");
        await api("PUT", "/v1/profile", { revision: now.revision, yaml: saved.yaml });
      }
    });

    await step(page, problems, shots, "Lines: hand-added copies of a subscription's lines show once, with a notice; removing them asks, keeps the choice, and Undo brings them back", async () => {
      const names = ["Dup HK 1", "Dup JP 1"];
      const saved = await api("GET", "/v1/profile?secrets=true");
      try {
        await withSub("Smoke Dup", names, 25300, async () => {
          // The same lines also in the profile, named in the main group.
          const cur = await api("GET", "/v1/profile?secrets=true");
          const copies = names.map((n, i) => `{name: ${n}, type: shadowsocks, server: 127.0.0.1, port: ${25300 + i}, method: aes-128-gcm, password: ui-smoke}`);
          const yaml = cur.yaml
            .replace(/^proxies:\n( *)- /m, (_, ind) => `proxies:\n${copies.map((n) => `${ind}- ${n}\n`).join("")}${ind}- `)
            .replace(/(- name: Proxy\n[\s\S]*?proxies:\n)( *)- /, (_, head, ind) => `${head}${names.map((n) => `${ind}- ${n}\n`).join("")}${ind}- `);
          await api("PUT", "/v1/profile", { revision: cur.revision, yaml });
          const dups = async () => (await api("GET", "/v1/nodes")).nodes.filter((n) => n.name.includes("Dup"));
          if ((await dups()).find((n) => n.name === "Dup HK 1")?.same_as !== "Smoke Dup/Dup HK 1") throw new Error(`same_as: ${JSON.stringify(await dups())}`);
          await api("POST", "/v1/groups/select", { group: "Proxy", member: "Smoke Dup/Dup JP 1" });
          await page.evaluate(() => localStorage.removeItem("linker.loc.dupesClosed"));
          await go("locations");
          const notice = page.locator("main [data-dup-lines]");
          await until(async () => (await notice.count()) === 1 && (await notice.getAttribute("data-dup-lines")) === "2", "the notice about two copies");
          // One card per line: the copy of HK by hand, the chosen one of JP.
          const all = ["Dup HK 1", "Smoke Dup/Dup HK 1", "Dup JP 1", "Smoke Dup/Dup JP 1"];
          const counts = await Promise.all(all.map((n) => page.locator(`main [data-line="${n}"]`).count()));
          if (counts.join() !== "1,0,0,1") throw new Error(`cards: ${counts}`);
          for (const n of ["Dup HK 1", "Smoke Dup/Dup JP 1"])
            if (!(await page.locator(`main [data-line="${n}"]`).textContent()).includes("Smoke Dup")) throw new Error(`${n} is not under the subscription`);
          await page.screenshot({ path: path.join(shots, "lines-dup-notice.png") });
          const dlg = page.getByRole("dialog", { name: "Remove 2 hand-added copies?" });
          await notice.locator("[data-dedupe]").click();
          await dlg.getByRole("button", { name: "Cancel", exact: true }).click();
          await dlg.waitFor({ state: "detached" });
          if ((await dups()).length !== 4) throw new Error("removed by Cancel");
          await notice.locator("[data-dedupe]").click();
          await dlg.locator("[data-delete-confirm]").click();
          await notice.waitFor({ state: "detached" });
          const left = (await dups()).map((n) => `${n.name}:${n.source}`).sort().join();
          if (left !== "Dup HK 1:subscription:Smoke Dup,Dup JP 1:subscription:Smoke Dup") throw new Error(`left: ${left}`);
          const sel = (await api("GET", "/v1/groups")).find((g) => g.name === "Proxy")?.selected;
          if (sel !== "Dup JP 1") throw new Error(`selection: ${sel}`);
          await undoButton.click();
          await notice.waitFor();
          if ((await dups()).length !== 4) throw new Error("Undo did not bring the copies back");
        });
      } finally {
        const now = await api("GET", "/v1/profile");
        await api("PUT", "/v1/profile", { revision: now.revision, yaml: saved.yaml });
        await api("POST", "/v1/groups/select", { group: "Proxy", member: "Tokyo 01" });
      }
    });

    await step(page, problems, shots, "Lines: delete one added by hand, and those that failed the test, after asking; a source turned off does not count", async () => {
      const names = ["Del one", "Del two", "Del three"];
      await api("POST", "/v1/nodes/import", { text: lines(names, 23700) });
      const has = async () => (await api("GET", "/v1/nodes")).nodes.map((n) => n.name).filter((n) => names.includes(n)).sort().join();
      const status = "**/v1/status";
      const off = async (r) => {
        const res = await r.fetch();
        const json = await res.json();
        json.sources = [...json.sources.map((s) => ({ ...s, enabled: s.id !== "profile" })), { id: "subscription:Other", name: "Other", lines: 1, enabled: true }];
        return r.fulfill({ response: res, json });
      };
      try {
        await go("locations");
        const dlg = page.getByRole("dialog");
        const del = async () => {
          const row = page.locator('main [data-line="Del one"]');
          await row.hover();
          await row.locator("[aria-haspopup=menu]").click();
          await page.getByRole("menuitem", { name: "Delete", exact: true }).click();
        };
        await del();
        await dlg.getByRole("button", { name: "Cancel", exact: true }).click();
        await dlg.waitFor({ state: "detached" });
        if ((await has()) !== "Del one,Del three,Del two") throw new Error("deleted by Cancel");
        await del();
        await dlg.locator("[data-delete-confirm]").click();
        await until(async () => (await has()) === "Del three,Del two", "one deleted");
        // The two left point at closed ports: both fail their test.
        await api("POST", "/v1/test", { names: ["Del two", "Del three"] }).catch(() => {});
        await page.evaluate(() => (localStorage.removeItem("linker.loc.failedClosed"), localStorage.setItem("linker.loc.q", "Del t")));
        await page.reload();
        const note = page.locator("main [data-failed-lines]");
        const failed = (n) => until(async () => (await note.count()) === 1 && (await note.getAttribute("data-failed-lines")) === n, `${n} failed lines said`);
        await failed("2");
        // Lines of a source turned off (made up) are not in use: not counted.
        await page.route(status, off);
        await page.locator('main [data-source-off="profile"]').waitFor();
        await until(async () => (await note.count()) === 0, "no failed lines of a source turned off");
        await page.unroute(status, off);
        await failed("2");
        await note.getByRole("button", { name: "Delete them…" }).click();
        await page.screenshot({ path: path.join(shots, "failed-lines-dialog.png") });
        await dlg.locator("[data-delete-confirm]").click();
        await until(async () => (await has()) === "" && (await note.count()) === 0, "both deleted, the note gone");
      } finally {
        await page.unroute(status, off);
        await page.evaluate(() => (localStorage.removeItem("linker.loc.q"), localStorage.removeItem("linker.loc.failedClosed")));
        await api("POST", "/v1/nodes/remove", { names }).catch(() => {});
      }
    });

    await step(page, problems, shots, "Lines: with 500 more lines the filter row stays at the top, and Via draws its choices a page at a time", async () => {
      // Made up in the page's answer only: the profile keeps its two lines.
      const more = async (r) => {
        const res = await r.fetch();
        const json = await res.json();
        const one = json.nodes.find((n) => n.name === "US West");
        for (let i = 0; i < 500; i++) json.nodes.push({ ...one, name: `🇺🇸 Many ${String(i).padStart(3, "0")}` });
        return r.fulfill({ response: res, json });
      };
      await page.route("**/v1/nodes", more);
      try {
        await go("locations");
        await until(async () => (await page.locator("main [data-line]").count()) >= 502, "the lines listed");
        const bar = page.locator("main [data-filters]");
        const list = bar.locator("xpath=..");
        const scrollTo = (y) => list.evaluate((el, top) => (el.scrollTop = top), y);
        // Wheel first: until then the list keeps the line in use in view.
        await page.mouse.move(700, 500);
        await page.mouse.wheel(0, -200);
        await until(async () => ((await scrollTo(0)), await sleep(50), (await bar.getAttribute("data-stuck")) === null), "not stuck at the start");
        await scrollTo(3000);
        await until(async () => (await bar.getAttribute("data-stuck")) !== null, "stuck while the lines scroll under it");
        const gap = await bar.evaluate((el) => Math.abs(el.getBoundingClientRect().top - el.parentElement.getBoundingClientRect().top));
        if (gap > 1.5) throw new Error(`the filter row is ${gap}px from the top`);
        await page.screenshot({ path: path.join(shots, "lines-filters-stuck.png") });
        await scrollTo(0);
        await until(async () => (await bar.getAttribute("data-stuck")) === null, "in its place again");

        const row = page.locator('main [data-line="Tokyo 01"]');
        await row.hover();
        await row.locator("[aria-haspopup=menu]").click();
        await page.getByRole("menuitem", { name: "Via…", exact: true }).click();
        const choices = page.locator("[data-via-choices]");
        await choices.waitFor();
        if (Number(await choices.getAttribute("data-via-choices")) < 500) throw new Error(`${await choices.getAttribute("data-via-choices")} choices`);
        const radios = choices.locator("[role=radio]");
        const first = await radios.count();
        if (first < 2 || first > 81) throw new Error(`${first} choices drawn at first, want at most 81`);
        await choices.evaluate((el) => (el.scrollTop = el.scrollHeight));
        await until(async () => (await radios.count()) > first, "more choices drawn while scrolling");
        await page.getByRole("dialog").locator("input").fill("Many 499");
        await until(async () => (await radios.count()) === 1, "the search finds one not drawn before");
        await page.keyboard.press("Escape");
      } finally {
        await page.unroute("**/v1/nodes", more);
      }
    });

    await step(page, problems, shots, "Lines: while Linker is off, Test speed and Check services say why on hover, focus and tap, and do nothing", async () => {
      const words = {
        en: ["Turn Linker on to test speed.", "Turn Linker on to check services."],
        "zh-TW": ["請先開啟 Linker 再測速。", "請先開啟 Linker 再檢測服務。"],
      };
      for (const [theme, width, lang] of [["light", 1100, "en"], ["dark", 860, "zh-TW"]]) {
        const where = `${theme} ${width} ${lang}`;
        const own = await newPage(browser, base, theme, width, () => `Linker off ${where}`);
        const p = own.page;
        try {
          let running = false;
          const asked = [];
          await p.route("**/v1/status", async (r) => {
            const res = await r.fetch();
            await r.fulfill({ response: res, json: { ...(await res.json()), running } });
          });
          p.on("request", (r) => r.method() === "POST" && /\/v1\/(test|unlock\/check)$/.test(new URL(r.url()).pathname) && asked.push(r.url()));
          await p.addInitScript((l) => localStorage.setItem("linker.lang", l), lang); // the last one added wins
          await p.evaluate(() => (location.hash = "locations"));
          await p.reload();
          for (const [i, sel] of ["[data-test-lines]", "[data-unlock-check]"].entries()) {
            const button = p.locator(`main ${sel}`);
            await p.locator(`main ${sel}[aria-disabled="true"]`).waitFor({ timeout: 10000 });
            const note = p.getByRole("tooltip").filter({ hasText: words[lang][i] });
            const shown = async (how) => {
              await note.waitFor({ timeout: 3000 }).catch(() => {
                throw new Error(`${where} ${sel}: no reason on ${how}`);
              });
              const r = await note.boundingBox();
              const area = await p.locator("main").boundingBox();
              if (r.x < area.x || r.x + r.width > width) throw new Error(`${where} ${sel}: the note is cut off (${Math.round(r.x)}..${Math.round(r.x + r.width)}, page ${Math.round(area.x)}..${width})`);
            };
            const gone = () => note.waitFor({ state: "hidden", timeout: 3000 });
            const box = await button.boundingBox();
            await button.hover();
            await shown("hover");
            if (i === 0) await p.screenshot({ path: path.join(shots, `lines-off-reason-${lang}-${theme}-${width}.png`) });
            await p.mouse.move(5, 5);
            await gone();
            await button.focus();
            await shown("focus");
            if ((await button.evaluate((el) => document.getElementById(el.getAttribute("aria-describedby"))?.textContent)) !== words[lang][i]) throw new Error(`${where} ${sel}: a screen reader does not get the reason`);
            await p.keyboard.press("Enter");
            await p.keyboard.press("Escape");
            await gone();
            // At its place: click() would wait for a button that is not off.
            await p.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
            await p.mouse.move(5, 5);
            await shown("tap");
            await button.evaluate((el) => el.blur());
            await gone();
            const after = await button.boundingBox();
            if (JSON.stringify(after) !== JSON.stringify(box)) throw new Error(`${where} ${sel}: the button moved`);
          }
          if (asked.length) throw new Error(`${where}: asked for ${asked.join(", ")} while off`);
          const wide = await overflow(p);
          if (wide.length) throw new Error(`${where}: scrolls sideways: ${wide.join(", ")}`);
          // On again: plain buttons, no note.
          running = true;
          await p.reload();
          await p.locator("main [data-test-lines]:not([aria-disabled]):enabled").waitFor({ timeout: 10000 });
          await p.locator("main [data-test-lines]").hover();
          await sleep(150);
          if (await p.locator("main [role=tooltip]").count()) throw new Error(`${where}: a reason although Linker is on`);
          if (own.problems.length) throw new Error(`${where}: ${own.problems.join("; ")}`);
        } finally {
          await own.ctx.close();
        }
      }
    });

    await step(page, problems, shots, "Lines: Undo after a switch goes back, unless the line changed since", async () => {
      const using = async () => (await api("GET", "/v1/status")).groups.find((g) => g.name === "Proxy").selected;
      const pick = (member) => api("POST", "/v1/groups/select", { group: "Proxy", member });
      const undo = page.locator("[data-toast=ok]").getByRole("button", { name: "Undo", exact: true });
      const row = (n) => page.locator(`main [data-line="${n}"]`);
      const press = (n) => row(n).click({ position: { x: 12, y: 12 } });
      try {
        await pick("Tokyo 01");
        await go("locations");
        await press("US West");
        await until(async () => (await using()) === "US West", "switched");
        await undo.waitFor();
        await page.screenshot({ path: path.join(shots, "line-switch-undo.png") });
        await undo.click();
        await until(async () => (await using()) === "Tokyo 01", "back on the line before");
        await page.locator("[data-toast=ok]", { hasText: "Back to" }).waitFor();

        // A second switch takes the first one's Undo away.
        await until(async () => (await row("Tokyo 01").innerText()).length > 0 && (await undo.count()) === 0, "no Undo of an Undo");
        await page.reload();
        await page.waitForSelector("main h1");
        await press("US West");
        await undo.waitFor();
        await until(async () => (await using()) === "US West", "switched again");
        await page.waitForTimeout(2300); // the page has seen the new choice
        await press("Tokyo 01");
        await until(async () => (await using()) === "Tokyo 01", "and back by hand");
        await until(async () => (await undo.count()) === 1, "one Undo at a time");

        // Changed elsewhere (menu bar, CLI): Undo leaves that choice alone.
        await pick("DIRECT");
        await undo.click();
        await page.locator("[data-toast=info]", { hasText: "changed since" }).waitFor();
        if ((await using()) !== "DIRECT") throw new Error(`Undo replaced a newer choice: ${await using()}`);
      } finally {
        await pick("Tokyo 01");
      }
    });

    await step(page, problems, shots, "making the main group automatic keeps the lines on the Lines page; a profile left without them gets them back", async () => {
      const saved = await api("GET", "/v1/profile?secrets=true");
      const groups = async () => (await api("GET", "/v1/status")).groups;
      const selected = async (name) => (await groups()).find((g) => g.name === name)?.selected;
      const chosen = await selected("Proxy");
      const cards = page.locator("main [data-line]");
      const theme = (v) => page.evaluate((x) => (x ? document.documentElement.setAttribute("data-theme", x) : document.documentElement.removeAttribute("data-theme")), v);
      const before = await page.evaluate(() => document.documentElement.getAttribute("data-theme"));
      const lost = page.locator("main [data-lines-lost]");
      try {
        // Policy groups > Edit > Type: Automatic, on the main group.
        await go("policies");
        await page.locator("main button[aria-label='Edit group Proxy']").click();
        const dlg = page.locator("[role=dialog]");
        await dlg.locator("select[aria-label=Type]").selectOption("url-test");
        await dlg.locator("[data-main-auto]").waitFor();
        const save = dlg.locator("button.btn-primary", { hasText: "Save" });
        await until(async () => !(await save.isDisabled()), "Save on");
        await page.screenshot({ path: path.join(shots, "main-group-automatic.png") });
        await save.click();
        await dlg.waitFor({ state: "detached" });
        const auto = await until(async () => {
          const s = await selected("Proxy");
          return s !== chosen && s;
        }, "the automatic group chosen");
        const members = (await groups()).find((g) => g.name === auto).members;
        if (members.join(",") !== "Tokyo 01,US West") throw new Error(`${auto} has ${members.join(",")}`);
        await go("locations");
        await until(async () => (await cards.count()) === 2, "both lines on the Lines page");
        if (await lost.count()) throw new Error("the lines are said to be gone");

        // A profile an earlier version left without a main group.
        const now = await api("GET", "/v1/profile");
        const yaml = saved.yaml.replace(/type: select/g, "type: url-test");
        if (yaml === saved.yaml) throw new Error("no select group to change");
        await api("PUT", "/v1/profile", { revision: now.revision, yaml });
        await lost.waitFor();
        for (const [width, scheme] of [
          [1100, "light"],
          [1100, "dark"],
          [860, "light"],
          [860, "dark"],
        ]) {
          await page.setViewportSize({ width, height: 720 });
          await theme(scheme);
          await sleep(200);
          const wide = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
          if (wide) throw new Error(`the page is wider than the window at ${width}`);
          await page.screenshot({ path: path.join(shots, `lines-lost-${width}-${scheme}.png`) });
        }
        await lost.getByRole("button", { name: "Show my lines" }).click();
        await lost.waitFor({ state: "detached" });
        await until(async () => (await groups()).some((g) => g.type === "select" && !g.name.startsWith("App: ")), "a group to choose a line in");
        await until(async () => (await cards.count()) === 2, "both lines still listed");
      } finally {
        await page.setViewportSize({ width: 1100, height: 800 });
        await theme(before);
        const now = await api("GET", "/v1/profile");
        await api("PUT", "/v1/profile", { revision: now.revision, yaml: saved.yaml });
        await api("POST", "/v1/groups/select", { group: "Proxy", member: chosen });
      }
    });

    await step(page, problems, shots, "Line groups: Check services beside Test speed asks for the group's lines and can be stopped; results are tags on members", async () => {
      // The fixture's results show on the AI group's members; its Check
      // services asks for the group's lines (answered here, so nothing is
      // checked for real).
      const endpoint = "**/v1/unlock/check";
      const asked = [];
      let canceled = false;
      let release;
      const held = new Promise((r) => (release = r));
      await page.route(endpoint, async (route) => {
        const req = route.request().postDataJSON();
        asked.push(req);
        if (req.dry_run) return route.fulfill({ json: { results: {}, checked: 0, pending: { "US West": ["netflix"] } } });
        await held;
        return route.fulfill({ json: { results: {}, checked: 0, canceled: true } });
      });
      await page.route("**/v1/unlock/cancel", (route) => {
        canceled = true;
        release();
        return route.fulfill({ json: { canceled: true } });
      });
      try {
        await go("policies");
        const card = page.locator('main [data-group="AI"]');
        const tag = card.locator('[data-member="Tokyo 01"] [data-unlock-tag="netflix"]');
        await tag.waitFor({ timeout: 10000 });
        if (((await tag.textContent()) || "").trim() !== "Netflix JP") throw new Error(`tag: ${await tag.textContent()}`);
        const check = card.locator("[data-unlock-check]");
        if ((await check.innerText()).trim() !== "Check services") throw new Error(`button: ${await check.innerText()}`);
        if (!/2 lines/.test((await check.getAttribute("title")) || "")) throw new Error(`hover: ${await check.getAttribute("title")}`);
        await page.screenshot({ path: path.join(shots, "policies-check-services.png") });
        // The dry run says one check is due; the check itself is held until
        // Stop. Only the card it was started from offers that.
        await check.click();
        const stop = page.locator("main [data-unlock-stop]");
        await stop.waitFor();
        if (!asked[0].dry_run || (asked[0].nodes || []).join() !== "US West,Tokyo 01") throw new Error(`asked ${JSON.stringify(asked[0])}`);
        if ((await stop.count()) !== 1 || (await card.locator("[data-unlock-stop]").count()) !== 1) throw new Error("Stop is not on the card the check was started from alone");
        await stop.click();
        await until(() => canceled, "the cancel request");
        await check.waitFor();
        for (const width of [860, 1100]) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`Line groups ${width}px: ${found.join("; ")}`);
        }
      } finally {
        release();
        await page.setViewportSize({ width: 1100, height: 800 });
        await page.unroute(endpoint);
        await page.unroute("**/v1/unlock/cancel");
      }
    });

    await step(page, problems, shots, "Line groups: create, rename and delete a group", async () => {
      const saved = await api("GET", "/v1/profile?secrets=true");
      const config = async (name) => (await api("GET", "/v1/groups/config")).groups.find((g) => g.name === name);
      const rule = "DOMAIN-SUFFIX,group-smoke.example,Smoke group";
      try {
        await go("policies");
        await page.locator("main [data-new-group]").click();
        const dlg = page.locator("[role=dialog]");
        await dlg.locator("[data-group-name]").fill("Smoke group");
        await dlg.locator("select[aria-label=Type]").selectOption("fallback");
        await dlg.locator("select[aria-label='Test every']").selectOption("5m");
        for (const m of ["Tokyo 01", "US West"]) await dlg.locator(`[data-pick="${m}"] input[type=checkbox]`).check();
        const save = dlg.locator("button.btn-primary", { hasText: "Save" });
        await until(async () => !(await save.isDisabled()), "Save on once the group checks out");
        await page.screenshot({ path: path.join(shots, "group-editor-new.png") });
        await save.click();
        await dlg.waitFor({ state: "detached" });
        const made = await until(() => config("Smoke group"), "the new group in the profile");
        if (made.type !== "fallback" || made.proxies.join(",") !== "Tokyo 01,US West" || made.interval !== "5m") throw new Error(`saved as ${JSON.stringify(made)}`);
        const card = page.locator('main [data-group="Smoke group"]');
        await until(async () => (await card.locator("[data-member]").count()) === 2, "the new group's card, open, with its members");

        // A rule uses it: renaming lists the rule, and the rule follows.
        await api("POST", "/v1/rules/add", { rule, position: 0 });
        await card.locator("button[aria-label='Edit group Smoke group']").click();
        await dlg.locator("[data-group-name]").fill("Smoke renamed");
        await until(async () => (await dlg.locator("[data-group-follows]").count()) && (await dlg.locator("[data-group-follows]").innerText()).includes("group-smoke.example"), "the rule listed under the rename");
        await page.screenshot({ path: path.join(shots, "group-editor-rename.png") });
        await until(async () => !(await save.isDisabled()), "Save on for the rename");
        await save.click();
        await dlg.waitFor({ state: "detached" });
        await until(() => config("Smoke renamed"), "renamed in the profile");
        const rules = (await api("GET", "/v1/profile")).yaml;
        if (!rules.includes("group-smoke.example,Smoke renamed") || rules.includes("Smoke group")) throw new Error("the rule did not follow the rename");

        // Still used by the rule: Delete names it and deletes nothing.
        const renamed = page.locator('main [data-group="Smoke renamed"]');
        await renamed.waitFor();
        await renamed.locator("button[aria-label='Delete group Smoke renamed']").click();
        await until(async () => (await dlg.locator("[data-group-delete=in-use]").count()) === 1, "in-use answer");
        if (!(await dlg.innerText()).includes("rule DOMAIN-SUFFIX,group-smoke.example,Smoke renamed")) throw new Error("the rule using it is not named");
        if (await dlg.locator("button", { hasText: "Delete" }).count()) throw new Error("Delete offered for a group in use");
        // The refused dry run is expected (422 and its console line).
        expected(/status of 4(09|22)/);
        await page.screenshot({ path: path.join(shots, "group-delete-in-use.png") });
        await dlg.locator("button", { hasText: "Close" }).last().click();
        await dlg.waitFor({ state: "detached" });

        // Once nothing uses it, Delete asks and deletes.
        await api("POST", "/v1/rules/remove", { rule: "DOMAIN-SUFFIX,group-smoke.example,Smoke renamed" });
        await renamed.locator("button[aria-label='Delete group Smoke renamed']").click();
        await until(async () => (await dlg.locator("[data-group-delete=ok]").count()) === 1, "ok to delete");
        await dlg.locator("button", { hasText: "Delete" }).click();
        await dlg.waitFor({ state: "detached" });
        await until(async () => !(await config("Smoke renamed")), "group deleted");
        // Groups that overrides add or Linker's own have no Edit button;
        // the profile's own do.
        if (!(await page.locator("main button[aria-label='Edit group Proxy']").count())) throw new Error("no Edit on the profile's Proxy group");
      } finally {
        const now = await api("GET", "/v1/profile");
        await api("PUT", "/v1/profile", { revision: now.revision, yaml: saved.yaml });
      }
    });

    await step(page, problems, shots, "Line groups: groups inside groups open in place, and a line picked there is really used", async () => {
      const saved = await api("GET", "/v1/profile?secrets=true");
      const names = ["🇭🇰 HK 1", "🇭🇰 HK 2", "🇯🇵 JP 1", "🇯🇵 JP 2"];
      const now = async (n) => (await api("GET", "/v1/status")).groups.find((g) => g.name === n)?.selected;
      try {
        await api("POST", "/v1/nodes/import", { text: lines(names, 23800) });
        const set = (name, proxies) => api("POST", "/v1/groups/set", { group: { name, type: "select", proxies } });
        await set("Main HK", names.slice(0, 2));
        await set("Main JP", names.slice(2));
        await set("Main provider", ["Main HK", "Main JP"]);
        await set("Spare provider", ["Tokyo 01"]);
        await set("Top", ["Spare provider", "Main provider"]);
        await go("policies");
        const card = page.locator('main [data-group="Top"]');
        await card.waitFor();
        if ((await now("Top")) !== "Spare provider") throw new Error("starts elsewhere");
        // The arrow only opens; nothing changes until a member is chosen.
        await card.locator('[data-open-group="Main provider"]').click();
        await card.locator('[data-open-group="Main JP"]').click();
        if ((await now("Top")) !== "Spare provider") throw new Error("opening a group chose it");
        const jp2 = card.locator(`[data-nested="Main JP"] [data-member="${names[3]}"]`);
        for (const width of [1100, 860]) {
          await page.setViewportSize({ width, height: 800 });
          await jp2.scrollIntoViewIfNeeded();
          if (await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)) throw new Error(`wider than the window at ${width}`);
          if (ALL_SHOTS) await page.screenshot({ path: path.join(shots, `nested-groups-${width}.png`) });
        }
        await page.setViewportSize({ width: 1100, height: 800 });
        // Choosing the line switches all three groups on the way.
        await jp2.click();
        await until(async () => (await now("Main JP")) === names[3] && (await now("Main provider")) === "Main JP" && (await now("Top")) === "Main provider", "every group on the way switched");
        await until(async () => (await card.locator("[data-group-current]").innerText()).includes(names[3]), "the card names the line in use");
        // What is open, and a folded card, are remembered.
        await page.locator('main [data-group="Main HK"] [data-fold]').click();
        await page.reload();
        await jp2.waitFor();
        await until(async () => (await jp2.getAttribute("aria-current")) === "true", "the line is marked");
        if (await page.locator('main [data-group="Main HK"] [data-member]').count()) throw new Error("the folded card opened again");
        await card.locator('[data-open-group="Main provider"]').click();
        await until(async () => (await card.locator("[data-nested]").count()) === 0, "closed again");
      } finally {
        await page.setViewportSize({ width: 1100, height: 800 });
        await page.evaluate(() => Object.keys(localStorage).filter((k) => /^linker\.(pol\.open\.|lines\.open$)/.test(k)).forEach((k) => localStorage.removeItem(k)));
        const end = await api("GET", "/v1/profile");
        await api("PUT", "/v1/profile", { revision: end.revision, yaml: saved.yaml });
      }
    });

    await step(page, problems, shots, "Line groups: a group with 300 members draws 120, then more as the end comes into view", async () => {
      const many = async (r) => {
        const res = await r.fetch();
        const json = await res.json();
        const g = json.groups.find((x) => x.name === "Proxy");
        g.members = Array.from({ length: 300 }, (_, i) => (i ? `Extra ${String(i).padStart(3, "0")}` : g.selected));
        return r.fulfill({ response: res, json });
      };
      await page.route("**/v1/status", many);
      try {
        await go("policies");
        const card = page.locator('main [data-group="Proxy"]');
        await card.locator("[data-group-more]").waitFor({ state: "attached" });
        // How many are drawn and how many are said to be left, in one look:
        // the page may draw the next ones between two. They add up to 300 at
        // every look.
        const look = async () => {
          const [drawn, more] = await card.evaluate((c) => [c.querySelectorAll("[data-member]").length, c.querySelector("[data-group-more]")?.textContent ?? ""]);
          if (more !== (drawn < 300 ? `Show more (${300 - drawn} left)` : "")) throw new Error(`${drawn} members drawn, ${more || "nothing more offered"}`);
          return drawn;
        };
        // go() opens the folded group below, which can scroll the end of the
        // first page into view and ask for the second; never all at once.
        let drawn = await look();
        if (drawn !== 120 && drawn !== 240) throw new Error(`${drawn} members drawn at first`);
        while (drawn < 300) {
          const was = drawn;
          await card.evaluate((c) => c.querySelector("[data-group-more]")?.scrollIntoView({ block: "center" }));
          await until(async () => (drawn = await look()) > was, "more members drawn");
        }
      } finally {
        await page.unroute("**/v1/status", many);
      }
    });

    await step(page, problems, shots, "Subscriptions: overrides stay a quiet link; create one with a rule (preview first), list it, switch it off; Clash Verge Rev import dry run", async () => {
      const body = lines(["Ovr HK 1", "Ovr JP 1"], 25000);
      const srv = http.createServer((_, res) => res.end(body));
      await new Promise((r) => srv.listen(0, "127.0.0.1", r));
      const names = async () => (await api("GET", "/v1/overrides")).overrides.map((o) => o.name);
      try {
        await api("POST", "/v1/subscriptions/add", { name: "Smoke Ovr", url: `http://127.0.0.1:${srv.address().port}/sub`, group: "Proxy", update: true });
        if ((await names()).length) throw new Error(`overrides before the test: ${await names()}`);
        await go("subscriptions");
        // No overrides: the source card has no count, its menu opens
        // them; the all-subscriptions row is a quiet link.
        const card = page.locator('main [data-source="subscription:Smoke Ovr"]');
        const link = card.locator("[data-overrides-link]");
        await card.waitFor();
        if (await link.count()) throw new Error("an overrides count without overrides");
        const all = page.locator(`main [data-overrides-scope="all"]`);
        if ((await all.innerText()).trim() !== "Overrides for all subscriptions" || (await all.evaluate((e) => e.classList.contains("card")))) throw new Error("the all-subscriptions row is not a quiet link");
        // Create one with a rule through the editor.
        await card.getByRole("button", { name: "More for Smoke Ovr" }).click();
        await page.getByRole("menuitem", { name: "Overrides…" }).click();
        const dialog = page.getByRole("dialog");
        await dialog.getByText("No overrides yet.").waitFor();
        await dialog.getByRole("button", { name: "New override" }).click();
        await dialog.getByText("Before your rules").waitFor();
        if ((await dialog.locator("[data-scope]").innerText()).trim() !== "Smoke Ovr") throw new Error("scope is not fixed to the subscription");
        await dialog.getByPlaceholder("My fixes").fill("Smoke override");
        await dialog.getByRole("button", { name: "Add rule" }).first().click();
        await dialog.getByRole("button", { name: "Text", exact: true }).click();
        await dialog.locator("form textarea").fill("DOMAIN-SUFFIX,smoke-ovr.example,DIRECT");
        await dialog.getByText("Valid rule").waitFor();
        await dialog.locator("form").locator("..").getByRole("button", { name: "Add rule", exact: true }).click();
        await dialog.locator('[data-rule="prepend"]', { hasText: "smoke-ovr.example" }).waitFor();
        if (await dialog.getByRole("button", { name: "Save", exact: true }).count()) throw new Error("Save offered before a preview");
        await dialog.getByRole("button", { name: "Preview", exact: true }).click();
        const preview = dialog.locator("[data-preview]");
        await preview.getByText("DOMAIN-SUFFIX,smoke-ovr.example,DIRECT", { exact: false }).waitFor();
        if ((await names()).length) throw new Error("the preview saved");
        await dialog.getByRole("button", { name: "Save", exact: true }).click();
        await until(async () => (await names()).includes("Smoke override"), "the override saved");
        await page.getByRole("button", { name: "Undo" }).waitFor();
        await dialog.locator('[data-override="Smoke override"]').waitFor();
        await until(async () => (await link.innerText()).trim() === "1 override", "the card counts it");
        // Switch it off.
        await dialog.getByRole("switch", { name: "Override Smoke override on or off" }).click();
        await until(async () => (await api("GET", "/v1/overrides")).overrides.find((o) => o.name === "Smoke override")?.enabled === false, "switched off");
        await until(async () => (await link.innerText()).includes("1 off"), "the card says it is off");
        // Switching on an override with a security change previews it first.
        await api("POST", "/v1/overrides/set", { override: { name: "Smoke lax", scope: "subscription:Smoke Ovr", enabled: false, nodes: { add: [{ name: "Smoke lax node", type: "trojan", server: "lax.example", port: 443, password: "smoke-pw", tls: { enabled: true, insecure: true } }] } } });
        await dialog.locator('[data-override="Smoke lax"]').waitFor();
        await dialog.getByRole("switch", { name: "Override Smoke lax on or off" }).click();
        const ask = dialog.locator("[data-enable-preview]");
        await ask.getByText("Security change", { exact: true }).waitFor();
        if ((await api("GET", "/v1/overrides")).overrides.find((o) => o.name === "Smoke lax")?.enabled !== false) throw new Error("switched on before the security change was confirmed");
        await ask.getByRole("button", { name: "Switch on", exact: true }).click();
        await until(async () => (await api("GET", "/v1/overrides")).overrides.find((o) => o.name === "Smoke lax")?.enabled !== false, "switched on after confirming");
        // Clash Verge Rev import: a dry run lists the change and what is skipped.
        await dialog.getByRole("button", { name: "Import from Clash Verge Rev" }).click();
        const cvr = page.getByRole("dialog");
        await cvr.getByLabel("Override file").fill("prepend:\n  - DOMAIN-SUFFIX,cvr-smoke.example,DIRECT\n  - MATCH,DIRECT\n");
        await cvr.getByRole("button", { name: "Preview", exact: true }).click();
        const res = cvr.locator("[data-cvr-preview]");
        await res.getByText("cvr-smoke.example", { exact: false }).waitFor();
        await res.getByText("Not imported").waitFor();
        if ((await names()).includes("cvr")) throw new Error("the CVR dry run saved");
        const found = await overflow(page);
        if (found.length) throw new Error(found.join("; "));
        await cvr.getByRole("button", { name: "Close", exact: true }).click();
        await page.getByRole("dialog").getByRole("button", { name: "Close", exact: true }).click();
      } finally {
        for (const n of await names()) await api("POST", "/v1/overrides/remove", { name: n });
        if ((await api("GET", "/v1/subscriptions")).some((x) => x.name === "Smoke Ovr")) await api("POST", "/v1/subscriptions/remove", { names: ["Smoke Ovr"] });
        srv.close();
      }
    });

    // Subscriptions are source cards on the Lines page: the card's menu edits
    // one, "Add source" adds one.
    const editSource = async (pg, name) => {
      const menu = pg.locator(`main [data-source="subscription:${name}"] [aria-haspopup=menu]`);
      await menu.waitFor();
      // A list that moves closes an open menu.
      if (await pg.locator("main [data-line]").count()) await linesStill(pg);
      await menu.click();
      await pg.getByRole("menuitem", { name: /^(Edit subscription|编辑订阅)/ }).click();
    };
    const addSubscription = async (pg) => {
      await pg.locator("main [data-add-source]").click();
      await pg.getByRole("menuitem", { name: /^(Subscription link|订阅链接)/ }).click();
    };

    await step(page, problems, shots, "Subscriptions: renaming one in its edit dialog lists what follows (group, lines setting) and saves it all at once", async () => {
      const body = lines(["Ren HK 1", "Ren JP 1"], 25200);
      const srv = http.createServer((_, res) => res.end(body));
      await new Promise((r) => srv.listen(0, "127.0.0.1", r));
      const has = async (n) => (await api("GET", "/v1/subscriptions")).some((x) => x.name === n);
      try {
        await api("POST", "/v1/subscriptions/add", { name: "Smoke Ren", url: `http://127.0.0.1:${srv.address().port}/sub`, group: "Proxy", update: true });
        await api("POST", "/v1/lines/from", { source: "subscription:Smoke Ren" });
        await go("subscriptions");
        await editSource(page, "Smoke Ren");
        const dialog = page.locator("[role=dialog]", { hasText: "Edit Smoke Ren" });
        const field = dialog.locator("[data-sub-name]");
        await field.fill("Smoke Renamed");
        const follows = dialog.locator("[data-sub-follows]");
        await follows.waitFor();
        await until(async () => /Proxy/.test(await follows.textContent()) && /lines_from/.test(await follows.textContent()), "the group and the lines setting listed");
        // A dry run: nothing changed yet.
        if (!(await has("Smoke Ren"))) throw new Error("renamed before Save");
        await dialog.screenshot({ path: path.join(shots, "subscription-rename.png") });
        await dialog.getByRole("button", { name: "Save", exact: true }).click();
        await until(async () => (await has("Smoke Renamed")) && !(await has("Smoke Ren")), "renamed");
        if ((await api("GET", "/v1/status")).lines_from !== "subscription:Smoke Renamed") throw new Error("lines_from did not follow");
        await page.locator('main [data-source="subscription:Smoke Renamed"]').waitFor();
        // A taken name is refused in the dialog before saving.
        await api("POST", "/v1/subscriptions/add", { name: "Smoke Taken", url: `http://127.0.0.1:${srv.address().port}/sub`, group: "Proxy", update: true });
        await go("subscriptions");
        await editSource(page, "Smoke Renamed");
        const again = page.locator("[role=dialog]", { hasText: "Edit Smoke Renamed" });
        await again.locator("[data-sub-name]").fill("Smoke Taken");
        await again.getByText("already named").waitFor();
        if (!(await again.getByRole("button", { name: "Save", exact: true }).isDisabled())) throw new Error("Save enabled with a taken name");
        await page.keyboard.press("Escape");
        // The dry run's 409 is the expected answer, not a problem.
        const rest = problems.filter((p) => !/status of 409/.test(p));
        problems.length = 0;
        problems.push(...rest);
      } finally {
        await api("POST", "/v1/lines/from", { source: "" }).catch(() => {});
        for (const n of ["Smoke Ren", "Smoke Renamed", "Smoke Taken"]) if (await has(n)) await api("POST", "/v1/subscriptions/remove", { names: [n] });
        srv.close();
      }
    });

    await step(page, problems, shots, "Subscriptions: a User-Agent set in the edit dialog is sent on the next download; emptying it goes back to Linker's", async () => {
      const body = lines(["UA HK 1"], 25400);
      const seen = [];
      const srv = http.createServer((req, res) => (seen.push(req.headers["user-agent"]), res.end(body)));
      await new Promise((r) => srv.listen(0, "127.0.0.1", r));
      const sub = async () => (await api("GET", "/v1/subscriptions")).find((x) => x.name === "Smoke UA");
      try {
        await api("POST", "/v1/subscriptions/add", { name: "Smoke UA", url: `http://127.0.0.1:${srv.address().port}/sub`, update: true });
        if (!/^Linker\//.test(seen.at(-1) || "")) throw new Error(`added with ${seen.at(-1)}`);
        await go("subscriptions");
        await editSource(page, "Smoke UA");
        const dialog = page.locator("[role=dialog]", { hasText: "Edit Smoke UA" });
        const field = dialog.locator("[data-sub-ua]");
        await field.waitFor();
        if ((await field.inputValue()) !== "" || (await field.getAttribute("placeholder")) !== "leave empty for Linker's own") throw new Error("the field is not empty with its hint");
        await field.fill("clash-verge/v2.6.0");
        const n = seen.length;
        await dialog.getByRole("button", { name: "Save", exact: true }).click();
        await until(async () => (await sub())?.user_agent === "clash-verge/v2.6.0", "saved");
        // Saving a new User-Agent downloads the subscription with it.
        await until(async () => seen.length > n && seen.at(-1) === "clash-verge/v2.6.0", "downloaded with the new User-Agent");
        // For review by eye: the dialog with a User-Agent, light and dark,
        // both widths; nothing scrolls sideways.
        for (const theme of THEMES)
          for (const width of WIDTHS) {
            const shot = await newPage(browser, base, theme, width, () => `subscription user agent ${theme} ${width}`);
            try {
              await shot.page.evaluate(() => (location.hash = "subscriptions"));
              await shot.page.reload();
              await editSource(shot.page, "Smoke UA");
              const d = shot.page.locator("[role=dialog]", { hasText: "Edit Smoke UA" });
              await d.locator("[data-sub-ua]").waitFor();
              await sleep(300);
              if ((await d.locator("[data-sub-ua]").inputValue()) !== "clash-verge/v2.6.0") throw new Error("the dialog does not show the saved User-Agent");
              const found = await overflow(shot.page);
              if (found.length) throw new Error(`${theme} ${width}px: ${found.join("; ")}`);
              await shot.page.screenshot({ path: path.join(shots, `subscription-user-agent-${theme}-${width}.png`) });
            } finally {
              await shot.ctx.close();
            }
          }
        // Emptied: Linker's own again.
        await editSource(page, "Smoke UA");
        await field.fill("");
        await dialog.getByRole("button", { name: "Save", exact: true }).click();
        await until(async () => !(await sub())?.user_agent, "cleared");
        await until(async () => /^Linker\//.test(seen.at(-1) || ""), "downloaded with Linker's own again");
      } finally {
        if (await sub()) await api("POST", "/v1/subscriptions/remove", { names: ["Smoke UA"] });
        srv.close();
      }
    });

    await step(page, problems, shots, "Subscriptions: Add tries other clients' User-Agents; when none works the folded User-Agent field opens, and one typed there is sent and kept", async () => {
      const body = lines(["Panel HK 1"], 25500);
      const page404 = "<!DOCTYPE html><html><body>unsupported client</body></html>";
      // One panel answers clash-verge; the other only the client it names.
      const seen = [];
      const srv = http.createServer((req, res) => {
        const ua = req.headers["user-agent"] || "";
        seen.push(`${req.url} ${ua}`);
        const ok = req.url === "/verge" ? ua.startsWith("clash-verge/") : ua === "PanelClient/3";
        if (ok) return res.end(body);
        res.setHeader("Content-Type", "text/html");
        res.end(page404);
      });
      await new Promise((r) => srv.listen(0, "127.0.0.1", r));
      const at = (p) => `http://127.0.0.1:${srv.address().port}${p}`;
      const sub = async (n) => (await api("GET", "/v1/subscriptions")).find((x) => x.name === n);
      const open = async (pg, fresh) => {
        await pg.evaluate(() => (location.hash = "subscriptions"));
        if (fresh) await pg.reload();
        await addSubscription(pg);
        const d = pg.locator("[role=dialog]", { hasText: "Add subscription" });
        await d.locator("[data-sub-add-more]").waitFor();
        return d;
      };
      try {
        await go("subscriptions");
        // Fallback: clash-verge gets it, and is kept.
        let dialog = await open(page);
        if (await dialog.locator("[data-sub-add-more]").evaluate((e) => e.open)) throw new Error("the User-Agent fold starts open");
        await dialog.getByPlaceholder("https://…").fill(at("/verge"));
        await dialog.locator("input").nth(1).fill("Smoke Verge");
        await dialog.getByRole("button", { name: "Add and update" }).click();
        await until(async () => (await sub("Smoke Verge"))?.user_agent === "clash-verge/v2.0.0", "added with clash-verge kept");
        // Nothing works: the error, and the fold opens on its own.
        dialog = await open(page);
        await dialog.getByPlaceholder("https://…").fill(at("/own"));
        await dialog.locator("input").nth(1).fill("Smoke Panel");
        await dialog.getByRole("button", { name: "Add and update" }).click();
        await until(async () => dialog.locator("[data-sub-add-more]").evaluate((e) => e.open), "the User-Agent fold opened after the failure");
        await page.getByText("That address answered with a web page").first().waitFor();
        await sleep(300);
        await page.screenshot({ path: path.join(shots, "add-subscription-user-agent-after-failure.png") });
        await dialog.locator("[data-sub-add-ua]").fill("PanelClient/3");
        await dialog.getByRole("button", { name: "Add and update" }).click();
        await until(async () => (await sub("Smoke Panel"))?.user_agent === "PanelClient/3", "added with the typed User-Agent");
        // The first Add's 503 (not a subscription) is the expected answer.
        const rest = problems.filter((p) => !/status of 503|HTTP 503: POST \/v1\/subscriptions\/add/.test(p));
        problems.length = 0;
        problems.push(...rest);
        // For review by eye: the dialog with the fold open, light and
        // dark, both widths; nothing scrolls sideways.
        for (const theme of THEMES)
          for (const width of WIDTHS) {
            const shot = await newPage(browser, base, theme, width, () => `add subscription user agent ${theme} ${width}`);
            try {
              const d = await open(shot.page, true);
              await d.getByPlaceholder("https://…").fill("https://panel.example.com:8443/api/v1/client/subscribe");
              await d.locator("[data-sub-add-more] summary").click();
              await d.locator("[data-sub-add-ua]").fill("clash-verge/v2.0.0");
              await sleep(300);
              const found = await overflow(shot.page);
              if (found.length) throw new Error(`${theme} ${width}px: ${found.join("; ")}`);
              await shot.page.screenshot({ path: path.join(shots, `add-subscription-user-agent-${theme}-${width}.png`) });
            } finally {
              await shot.ctx.close();
            }
          }
      } finally {
        for (const n of ["Smoke Verge", "Smoke Panel"]) if (await sub(n)) await api("POST", "/v1/subscriptions/remove", { names: [n] });
        srv.close();
      }
    });

    await step(page, problems, shots, "Subscriptions: Update via, in Add's More options and the edit dialog; System proxy without one to use updates automatically and says why", async () => {
      const body = lines(["Via HK 1"], 25600);
      let hits = 0;
      const srv = http.createServer((_, res) => (hits++, res.end(body)));
      await new Promise((r) => srv.listen(0, "127.0.0.1", r));
      const sub = async () => (await api("GET", "/v1/subscriptions")).find((x) => x.name === "Smoke Via");
      const notes = ["Last update went automatically", "上次按自动更新了"];
      try {
        // Added from the dialog, with System proxy picked under More options.
        await go("subscriptions");
        await addSubscription(page);
        let dialog = page.locator("[role=dialog]", { hasText: "Add subscription" });
        await dialog.getByPlaceholder("https://…").fill(`http://127.0.0.1:${srv.address().port}/sub`);
        await dialog.locator("input").nth(1).fill("Smoke Via");
        await dialog.locator("[data-sub-add-more] summary").click();
        const pick = dialog.locator("[data-sub-add-via]");
        if ((await pick.inputValue()) !== "") throw new Error("Update via does not start on Automatic");
        await pick.selectOption("system_proxy");
        await dialog.getByRole("button", { name: "Add and update" }).click();
        await until(async () => (await sub())?.update_via === "system_proxy", "added with update_via system_proxy");
        // This test machine has no system proxy Linker could use: it
        // updated automatically (directly), and says why.
        const added = await sub();
        if (!added.update_via_note || hits < 1) throw new Error(`no note after an automatic update: ${JSON.stringify(added)}`);
        await editSource(page, "Smoke Via");
        dialog = page.locator("[role=dialog]", { hasText: "Edit Smoke Via" });
        await dialog.locator("[data-sub-via]").waitFor();
        if ((await dialog.locator("[data-sub-via]").inputValue()) !== "system_proxy") throw new Error("the edit dialog does not show System proxy");
        const note = await dialog.locator("[data-sub-via-note]").innerText();
        if (!notes.some((n) => note.startsWith(n))) throw new Error(`note: ${note}`);
        // For review by eye: both dialogs, English and Chinese, light and
        // dark, both widths; nothing scrolls sideways.
        for (const lang of ["en", "zh"])
          for (const theme of THEMES)
            for (const width of WIDTHS) {
              const shot = await newPage(browser, base, theme, width, () => `update via ${lang} ${theme} ${width}`);
              try {
                await shot.page.addInitScript((l) => localStorage.setItem("linker.lang", l), lang); // the last one added wins
                await shot.page.evaluate(() => (location.hash = "subscriptions"));
                await shot.page.reload();
                await editSource(shot.page, "Smoke Via");
                const d = shot.page.locator("[role=dialog]").last();
                await d.locator("[data-sub-via-note]").waitFor();
                await sleep(300);
                let found = await overflow(shot.page);
                if (found.length) throw new Error(`edit ${lang} ${theme} ${width}px: ${found.join("; ")}`);
                await shot.page.screenshot({ path: path.join(shots, `subscription-update-via-${lang}-${theme}-${width}.png`) });
                await shot.page.keyboard.press("Escape");
                await shot.page.locator("[role=dialog]").waitFor({ state: "detached" });
                await addSubscription(shot.page);
                const a = shot.page.locator("[role=dialog]").last();
                await a.getByPlaceholder("https://…").fill("https://panel.example.com:8443/api/v1/client/subscribe");
                await a.locator("[data-sub-add-more] summary").click();
                await a.locator("[data-sub-add-via]").selectOption("system_proxy");
                await sleep(300);
                found = await overflow(shot.page);
                if (found.length) throw new Error(`add ${lang} ${theme} ${width}px: ${found.join("; ")}`);
                await shot.page.screenshot({ path: path.join(shots, `add-subscription-update-via-${lang}-${theme}-${width}.png`) });
              } finally {
                await shot.ctx.close();
              }
            }
        // Back to Automatic in the edit dialog: saved, and no note. A new
        // way to update downloads the subscription again after the save:
        // wait for that download, or removing it below races the request.
        const before = hits;
        await dialog.locator("[data-sub-via]").selectOption("");
        await dialog.getByRole("button", { name: "Save", exact: true }).click();
        await until(async () => { const x = await sub(); return x && !x.update_via && !x.update_via_note; }, "back to automatic");
        await until(async () => hits > before, "downloaded again after the new way to update");
        await dialog.waitFor({ state: "detached" });
        await until(async () => !(await page.locator("main .animate-spin").count()), "the update after saving finished");
      } finally {
        if (await sub()) await api("POST", "/v1/subscriptions/remove", { names: ["Smoke Via"] });
        srv.close();
      }
    });

    await step(page, problems, shots, "Subscriptions: a dot on Lines in the sidebar says what needs a look, and goes with the problem or the subscription", async () => {
      const name = "Smoke Plan";
      let info = "upload=0; download=95; total=100";
      let down = false;
      const srv = http.createServer((_, res) => {
        if (down) res.writeHead(503);
        else res.setHeader("subscription-userinfo", info);
        res.end(down ? "" : lines(["Plan HK 1", "Plan JP 1"], 25300));
      });
      await listen(srv);
      const subs = () => api("GET", "/v1/subscriptions");
      const update = () => api("POST", "/v1/subscriptions/update", { names: [name] }).catch(() => {});
      const dots = page.locator("aside [data-sub-dot]");
      const why = async (want) => {
        await go("subscriptions");
        await until(async () => (want ? (await dots.count()) === 1 && (await dots.textContent()).includes(want) : (await dots.count()) === 0), `sidebar dot: ${want || "none"}`);
      };
      const menu = async (item) => {
        await page.locator(`main [data-source="subscription:${name}"] [aria-haspopup=menu]`).click();
        await page.getByRole("menuitem", { name: item, exact: true }).click();
      };
      try {
        await api("POST", "/v1/subscriptions/add", { name, url: `http://127.0.0.1:${srv.address().port}/sub`, group: "Proxy", update: true });
        await why(`${name}: data running low`);
        for (const theme of THEMES)
          for (const width of WIDTHS) {
            const at = `${theme} ${width}`;
            const p = await newPage(browser, base, theme, width, () => `subscription dot ${at}`);
            try {
              await p.page.goto(`${base}/#subscriptions`);
              await p.page.reload(); // the app reads the hash on load
              await p.page.locator("aside [data-sub-dot]").waitFor();
              const entry = p.page.locator("aside button", { has: p.page.locator("[data-sub-dot]") });
              if (!(await entry.innerText()).startsWith("Lines") || !(await entry.getAttribute("title")).includes("data running low")) throw new Error(`${at}: the dot is not on Lines with its reason`);
              await p.page.screenshot({ path: path.join(shots, `subscription-dot-${theme}-${width}.png`) });
              const wide = await overflow(p.page);
              if (wide.length) throw new Error(`${at}: ${wide.join(", ")}`);
              if (p.problems.length) throw new Error(`${at}: ${p.problems.join("; ")}`);
            } finally {
              await p.ctx.close();
            }
          }

        // Fixed at the provider: gone after an update on the page.
        info = "upload=0; download=5; total=100";
        await menu("Update now");
        await until(async () => (await dots.count()) === 0, "the dot goes away with the problem");
        info = `upload=0; download=5; total=100; expire=${Math.floor(Date.now() / 1000) + 3 * 86400 - 60}`;
        await update();
        await why(`${name}: expires in`);
        // One or two failed updates are not news; three are.
        info = "upload=0; download=5; total=100";
        await update();
        down = true;
        await update();
        await update();
        await why("");
        await update();
        await why(`${name}: the last 3 updates failed`);
        // Removed on the page: no dot for a subscription that is gone.
        await menu("Remove source");
        await page.getByRole("dialog").locator("[data-delete-confirm]").click();
        await until(async () => !(await subs()).some((x) => x.name === name), "removed");
        await until(async () => (await dots.count()) === 0, "no dot for a removed subscription");
      } finally {
        if ((await subs()).some((x) => x.name === name)) await api("POST", "/v1/subscriptions/remove", { names: [name] });
        srv.close();
      }
    });

    await step(page, problems, shots, "Overrides elsewhere: Lines tags added and changed nodes; Rules lists override rules read only in place, struck-through deletions; Edit opens the override", async () => {
      const body = lines(["Mark HK 1", "Mark JP 1"], 25100);
      const srv = http.createServer((_, res) => res.end(body));
      await new Promise((r) => srv.listen(0, "127.0.0.1", r));
      try {
        await api("POST", "/v1/subscriptions/add", { name: "Smoke Marks", url: `http://127.0.0.1:${srv.address().port}/sub`, group: "Proxy", update: true });
        await api("POST", "/v1/overrides/set", {
          override: {
            name: "Smoke marks",
            scope: "subscription:Smoke Marks",
            nodes: { patch: [{ match: "Mark HK", via: "US West" }], add: [{ name: "Smoke added", type: "trojan", server: "added.example", port: 443, password: "smoke-pw" }] },
            rules: { prepend: ["DOMAIN-SUFFIX,smoke-mark.example,DIRECT"], delete: ["PROCESS-NAME,Telegram,Proxy"] },
          },
        });
        const nodes = (await api("GET", "/v1/nodes")).nodes;
        const hk = nodes.find((n) => n.name.includes("Mark HK 1"));
        if (nodes.find((n) => n.name === "Smoke added")?.added_by !== "Smoke marks" || hk?.changed_by?.[0]?.override !== "Smoke marks" || hk.changed_by[0].fields.join() !== "via") throw new Error(`nodes api: ${JSON.stringify(nodes.map((n) => [n.name, n.added_by, n.changed_by]))}`);

        // Lines: quiet tags on the added and the changed line; the tag
        // opens the override, not the line.
        await go("locations");
        const added = page.locator('main [data-line="Smoke added"] [data-override-mark]');
        await added.waitFor();
        // textContent: a section off screen is not rendered
        // (content-visibility) and has no innerText.
        if ((await added.textContent()).trim() !== "Added by override Smoke marks") throw new Error(`added tag: ${await added.textContent()}`);
        const changed = page.locator('main [data-line*="Mark HK 1"] [data-override-mark]');
        if ((await changed.textContent()).trim() !== "Changed by override Smoke marks") throw new Error(`changed tag: ${await changed.textContent()}`);
        if ((await changed.getAttribute("title")) !== "Override Smoke marks changes: via") throw new Error(`changed title: ${await changed.getAttribute("title")}`);
        if (await page.locator('main [data-line*="Mark JP 1"] [data-override-mark]').count()) throw new Error("a line no override touched is tagged");
        const before = (await api("GET", "/v1/groups")).find?.((g) => g.name === "Proxy")?.selected;
        await changed.click();
        const editor = page.getByRole("dialog", { name: "Override Smoke marks" });
        await editor.waitFor();
        const after = (await api("GET", "/v1/groups")).find?.((g) => g.name === "Proxy")?.selected;
        if (before !== after) throw new Error("clicking the tag picked the line");
        await editor.getByRole("button", { name: "Close", exact: true }).click();
        for (const width of [860, 1100]) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`Lines ${width}px: ${found.join("; ")}`);
        }
        await page.setViewportSize({ width: 1100, height: 800 });

        // No Delete in the line's menu for a node an override added (it is
        // not in the profile's proxies).
        await go("locations");
        const addedCard = page.locator('main [data-line="Smoke added"]');
        await addedCard.hover();
        await addedCard.getByRole("button", { name: /^More for / }).click();
        await page.getByRole("menuitem", { name: /^Share / }).waitFor();
        if (await page.getByRole("menuitem", { name: "Delete" }).count()) throw new Error("Delete offered for a node an override added");
        await page.keyboard.press("Escape");

        // Rules: the override's rule in its place (after the device rule,
        // before your own), read only; the rule it deletes struck through.
        await go("rules");
        const orow = page.locator('main [data-override-rule="Smoke marks"]');
        await orow.waitFor();
        if (!(await orow.innerText()).includes("smoke-mark.example") || !(await orow.innerText()).includes("Override Smoke marks")) throw new Error(`override row: ${await orow.innerText()}`);
        const order = await page.locator("main tbody tr").evaluateAll((rs) => rs.filter((r) => !r.dataset.removedBy).map((r) => (r.dataset.overrideRule ? "O" : r.innerText.includes("192.0.2.23") ? "D" : r.innerText.includes("Telegram") ? "T" : r.innerText.includes("example.com") ? "E" : "")).filter(Boolean).join(""));
        if (order !== "DOE") throw new Error(`order: ${order}`);
        await orow.hover();
        const controls = await orow.locator("button").evaluateAll((bs) => bs.map((b) => b.getAttribute("aria-label")));
        if (controls.length !== 2 || controls.filter(Boolean).join(",") !== "Edit source") throw new Error(`override row controls: ${controls}`);
        if ((await orow.getAttribute("draggable")) === "true") throw new Error("override row draggable");
        const showRemoved = page.getByRole("checkbox", { name: "Show rules removed by overrides", exact: true });
        if (!(await showRemoved.isChecked())) throw new Error("removed configuration rows are hidden by default");
        const gone = page.locator('main tr[data-removed-by="Smoke marks"]');
        await gone.getByText("Removed by override Smoke marks").waitFor();
        if (!(await gone.locator(".line-through").count())) throw new Error("deleted rule not struck through");
        await gone.getByRole("button", { name: "Edit inactive rule", exact: true }).waitFor();
        if (!(await gone.locator("button[aria-label^=\"Remove rule\"]").count()) || (await gone.getAttribute("draggable")) !== "true") throw new Error("inactive profile row cannot be removed or moved");
        await showRemoved.uncheck();
        await gone.waitFor({ state: "detached" });
        await showRemoved.check();
        await gone.waitFor();
        // Own rules keep their numbers: the endpoints count only them.
        const own = (await api("GET", "/v1/rules")).rules;
        if (own.some((r) => r.line.includes("smoke-mark.example")) || own.find((r) => r.line.startsWith("PROCESS-NAME,Telegram"))?.removed_by !== "Smoke marks") throw new Error("rules list");
        await orow.locator("[data-override-edit]").click();
        const ed = page.getByRole("dialog", { name: "Override Smoke marks" });
        await ed.waitFor();
        await ed.locator('[data-rule="prepend"]', { hasText: "smoke-mark.example" }).waitFor();
        await ed.getByRole("button", { name: "Close", exact: true }).click();
        await page.getByRole("button", { name: "New rule", exact: true }).click();
        const add = page.getByRole("dialog", { name: "New rule", exact: true });
        const currentRules = await api("GET", "/v1/rules");
        await add.getByRole("textbox", { name: "Website", exact: true }).fill("insertion-choices.test");
        await add.locator("[data-rule-position]").getByRole("button", { name: "Change", exact: true }).click();
        const insertion = await add.getByRole("combobox", { name: "Insertion point", exact: true }).locator("option").all();
        if (insertion.length < 2) throw new Error("insertion choices are missing");
        for (const option of insertion) {
          const value = await option.getAttribute("value");
          if (!value) continue;
          const index = currentRules.rules.findIndex((r) => r.line === value);
          const ordinal = currentRules.effective.findIndex((r) => !r.layer && r.index === index) + 1;
          if (!(await option.innerText()).startsWith(`#${ordinal} ·`)) throw new Error("insertion choices use profile indexes instead of displayed numbers");
        }
        await add.getByRole("button", { name: "Cancel", exact: true }).click();

        for (const width of [860, 1100]) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`Rules ${width}px: ${found.join("; ")}`);
        }
      } finally {
        await page.setViewportSize({ width: 1100, height: 800 });
        if ((await api("GET", "/v1/overrides")).overrides.some((o) => o.name === "Smoke marks")) await api("POST", "/v1/overrides/remove", { name: "Smoke marks" });
        if ((await api("GET", "/v1/subscriptions")).some((x) => x.name === "Smoke Marks")) await api("POST", "/v1/subscriptions/remove", { names: ["Smoke Marks"] });
        srv.close();
      }
    });

    // The desktop app (Wails) holds back what it sends to the window until
    // the page says it listens: without that, the tray menu, notifications
    // and linker:// links raise an open window but never change its page.
    await step(page, problems, shots, "Desktop app: the page says it listens, once, and then opens the page it is asked for", async () => {
      for (const kind of ["webkit", "webview2"]) {
        const ctx = await browser.newContext({ viewport: { width: 1100, height: 800 } });
        try {
          await ctx.addInitScript((k) => {
            window.told = [];
            const postMessage = (m) => {
              window.told.push(m);
              window.dispatchEvent(new CustomEvent("linker-go", { detail: "rules" })); // what the app was holding back
            };
            if (k === "webkit") window.webkit = { messageHandlers: { external: { postMessage } } };
            else (window.chrome ??= {}).webview = { postMessage };
          }, kind);
          const pg = await ctx.newPage();
          await pg.goto(`${base}/#home`);
          await pg.waitForFunction(() => location.hash === "#rules", null, { timeout: 10000 });
          // The glass sidebar asks through the same door (web/src/glass.ts).
          const told = await pg.evaluate(() => window.told.filter((m) => !String(m).startsWith("linker-glass:")));
          if (told.join() !== "wails:runtime:ready") throw new Error(`${kind}: told the app ${JSON.stringify(told)}`);
        } finally {
          await ctx.close();
        }
      }
    });

    await step(page, problems, shots, "Page switches: no loader for a quick answer or a page seen before, a skeleton when it is slow, still with reduced motion", async () => {
      const nav = (pg, id) => pg.evaluate((d) => window.dispatchEvent(new CustomEvent("linker-go", { detail: d })), id);
      const slow = (ms) => async (route) => {
        await sleep(ms);
        await route.continue().catch(() => {});
      };
      const own = await newPage(browser, base, "light", 1100, () => "page switches");
      const pg = own.page;
      try {
        await pg.locator("main [data-card]").first().waitFor({ timeout: 10000 });
        // Every skeleton that ever shows is counted, however short.
        await pg.evaluate(() => {
          window.__skeletons = 0;
          new MutationObserver((ms) => {
            for (const m of ms) for (const n of m.addedNodes) if (n.nodeType === 1 && (n.matches("[data-skeleton]") || n.querySelector("[data-skeleton]"))) window.__skeletons++;
          }).observe(document.body, { childList: true, subtree: true });
        });
        const all = ["locations", "settings", "home", "devices", "requests", "stats", "rules", "logs", "backups", "home"];
        // First visits; an answer slower than the wait may show one, here on a busy machine.
        for (const id of all) {
          await nav(pg, id);
          await sleep(500);
        }
        // Seen before: with every answer slow, each page still shows its
        // content in its first frames, and no loader.
        await pg.route(/\/v1\/(settings|lan|devices|requests|stats|rules|subscriptions|logs|nodes|profile\/backups)/, slow(900));
        await pg.evaluate(() => (window.__skeletons = 0));
        const has = { locations: "[data-line]", settings: "[data-find-row]", home: "[data-card]", rules: "table", backups: "[data-autobackup]" };
        for (const id of all) {
          await nav(pg, id);
          await sleep(120);
          if (has[id] && !(await pg.locator(`main ${has[id]}`).count())) throw new Error(`${id}: opened again without its content`);
          await sleep(300);
        }
        const n = await pg.evaluate(() => window.__skeletons);
        if (n) throw new Error(`${n} loaders on pages seen before`);
      } finally {
        await own.ctx.close();
      }
      // The first start with a slow Linker: Home and Rules, light and dark.
      for (const theme of THEMES)
        for (const [id, shape, answer] of [["home", "home", "**/v1/status"], ["rules", "rows", "**/v1/rules"]]) {
          const shot = await newPage(browser, base, theme, 1100, () => `skeleton ${id} ${theme}`);
          try {
            await shot.page.route(answer, slow(2500));
            await shot.page.evaluate((h) => (location.hash = h), id);
            await shot.page.reload();
            await shot.page.waitForSelector("main");
            if (await shot.page.locator("[data-skeleton]").count()) throw new Error(`${id}: a skeleton at once`);
            const sk = shot.page.locator(`main [data-skeleton="${shape}"]`);
            await sk.waitFor({ timeout: 2000 });
            if ((await sk.getByRole("status").innerText()) !== "Loading…") throw new Error(`${id}: nothing for screen readers`);
            await sleep(700);
            const wide = await overflow(shot.page);
            if (wide.length) throw new Error(`${id}: ${wide.join("; ")}`);
            await shot.page.screenshot({ path: path.join(shots, `skeleton-${id}-${theme}.png`) });
            const light = () => shot.page.evaluate(() => [getComputedStyle(document.querySelector(".bone"), "::after").animationName, getComputedStyle(document.querySelector(".page-in")).animationName].join());
            if ((await light()) !== "bone-light,page-in") throw new Error(`motion: ${await light()}`);
            await shot.page.emulateMedia({ reducedMotion: "reduce" });
            if ((await light()) !== "none,none") throw new Error(`reduced motion: ${await light()}`);
            await sk.waitFor({ state: "detached", timeout: 8000 });
          } finally {
            await shot.ctx.close();
          }
        }
    });

    await step(page, problems, shots, "Line gone: the rule of a line the subscription then drops stays, marked Line gone, using Proxy on Rules, and uses the line again once it is back", async () => {
      let body = lines(["Gone HK 1", "Gone JP 1"], 25200);
      const srv = http.createServer((_, res) => res.end(body));
      await new Promise((r) => srv.listen(0, "127.0.0.1", r));
      const name = "Smoke Gone";
      try {
        await api("POST", "/v1/subscriptions/add", { name, url: `http://127.0.0.1:${srv.address().port}/sub`, group: "Proxy", update: true });
        const jp = (await api("GET", "/v1/nodes")).nodes.find((n) => n.name.includes("Gone JP 1"))?.name;
        if (!jp) throw new Error("no Gone JP 1 line");
        await api("POST", "/v1/sites/route", { domain: "smoke-gone.example", via: `node:${jp}` });
        body = lines(["Gone HK 1"], 25200);
        const res = await api("POST", "/v1/subscriptions/update", { names: [name] });
        if (!res[0]?.warnings?.some((w) => w.includes("smoke-gone.example"))) throw new Error(`update warnings: ${JSON.stringify(res)}`);
        const badge = async (where) => {
          await go(where);
          const b = page.locator(`main [data-gone="${jp}"]`).first();
          await b.waitFor();
          if ((await b.innerText()).trim() !== "Line gone, using Proxy") throw new Error(`${where} badge: ${await b.innerText()}`);
          for (const width of [860, 1100]) {
            await page.setViewportSize({ width, height: 800 });
            await sleep(150);
            const found = await overflow(page);
            if (found.length) throw new Error(`${where} ${width}px: ${found.join("; ")}`);
          }
          await page.setViewportSize({ width: 1100, height: 800 });
        };
        await badge("rules");
        // The choice stays the gone line's, named as written.
        const row = page.locator("main tbody tr", { has: page.locator(`[data-gone="${jp}"]`) }).first();
        const text = await row.innerText();
        if (!text.includes("smoke-gone.example") || !text.includes(jp)) throw new Error(`the rule's row: ${text}`);
        await page.locator(`main [data-gone="${jp}"]`).first().scrollIntoViewIfNeeded();
        await page.screenshot({ path: path.join(shots, "line-gone-rules.png") });
        body = lines(["Gone HK 1", "Gone JP 1"], 25200);
        await api("POST", "/v1/subscriptions/update", { names: [name] });
        await until(async () => !(await api("GET", "/v1/rules")).rules.some((r) => r.gone), "the rule uses the line again");
        await go("rules");
        await sleep(300);
        if (await page.locator("main [data-gone]").count()) throw new Error("badge stays with the line back");
      } finally {
        await page.setViewportSize({ width: 1100, height: 800 });
        await api("POST", "/v1/sites/route", { domain: "smoke-gone.example", via: "off" }).catch(() => {});
        if ((await api("GET", "/v1/subscriptions")).some((x) => x.name === name)) await api("POST", "/v1/subscriptions/remove", { names: [name] });
        srv.close();
      }
    });

    await step(page, problems, shots, "Settings › Version: one row per update state; release notes in a dialog, in the page's language", async () => {
      // The update API is answered here: Linker must not download a real
      // release in a test.
      const notes = "**Downloads.** `Linker_v9.0.0_macos.dmg` is the Mac app.\n\n- **Faster:** lines load quicker.\n- The `linker` CLI says more.\n\n**中文**\n\n**下载。** `Linker_v9.0.0_macos.dmg` 是 Mac 版。\n\n- **更快：** 线路加载更快。\n- `linker` 命令行说得更清楚。";
      const rel = { current: "v0.3.8", latest: "v9.0.0", notes, url: "https://example.invalid/r", asset: "Linker_v9.0.0_macos.dmg", can_install: true, newer: true };
      let cur = { ...rel, current: "v9.0.0", newer: false };
      const posts = [];
      const upd = (r) => {
        if (r.request().method() === "POST") {
          const what = new URL(r.request().url()).pathname;
          posts.push(what);
          if (what.endsWith("/download")) cur = { ...rel, downloading: true, progress: { done: 15000000, total: 50000000 } };
          if (what.endsWith("/cancel")) cur = { ...rel };
        }
        return r.fulfill({ json: cur });
      };
      await page.route("**/v1/update**", upd);
      const row = page.locator("main [data-update]");
      const show = async (state, phase) => {
        cur = state;
        await page.goto(`${base}/#settings`);
        await page.reload();
        await until(async () => (await row.getAttribute("data-update")) === phase, `the ${phase} row`);
      };
      try {
        await page.evaluate(() => localStorage.removeItem("linker-update-dismissed"));
        await show(cur, "latest");
        if (!(await row.innerText()).includes("Up to date")) throw new Error(`latest: ${await row.innerText()}`);
        await row.getByRole("button", { name: "Check for updates" }).waitFor();

        await show({ ...rel }, "newer");
        if (!(await row.innerText()).includes("New version v9.0.0")) throw new Error(`newer: ${await row.innerText()}`);
        // The notes open in a dialog, English part only, as Markdown.
        const link = row.locator("[data-release-notes]");
        await link.click();
        const dlg = page.locator("[role=dialog][aria-modal=true]");
        await dlg.getByText("What's new in v9.0.0", { exact: true }).waitFor();
        const body = dlg.locator("[data-release-notes-body]");
        if ((await body.locator("li").count()) !== 2 || (await body.locator("strong").first().innerText()) !== "Faster:" || (await body.locator("code").count()) !== 1)
          throw new Error(`notes: ${await body.innerHTML()}`);
        if (/Downloads|更快/.test(await body.innerText())) throw new Error(`notes kept another part: ${await body.innerText()}`);
        await page.keyboard.press("Escape");
        await dlg.waitFor({ state: "detached" });
        // Update: progress with a percentage, and Cancel.
        await row.getByRole("button", { name: "Update", exact: true }).click();
        await until(async () => (await row.getAttribute("data-update")) === "downloading" && (await row.locator("[data-progress]").innerText()) === "30% · 50 MB", "download progress");
        if (!posts.includes("/v1/update/download")) throw new Error(`posts: ${posts}`);
        await row.getByRole("button", { name: "Cancel" }).click();
        await until(async () => (await row.getAttribute("data-update")) === "newer", "cancelled");
        if (!posts.includes("/v1/update/cancel")) throw new Error(`posts: ${posts}`);

        await show({ ...rel, download_error: "download: timeout", download_error_code: "update.network" }, "failed");
        if (!(await row.innerText()).includes("Couldn't reach the download server")) throw new Error(`failed: ${await row.innerText()}`);
        await row.getByRole("button", { name: "Try again" }).waitFor();

        await show({ ...rel, downloaded: true }, "downloaded");
        await row.getByRole("button", { name: "Restart to update" }).waitFor();
        // The sidebar card opens the same dialog, with the same next step.
        await page.locator("[data-update-notice] button", { hasText: "What's new" }).click();
        await dlg.getByRole("button", { name: "Restart to update" }).waitFor();
        await page.keyboard.press("Escape");
        // Chinese pages show the Chinese part.
        await page.locator("main button", { hasText: /^简体中文$/ }).click();
        await until(async () => (await page.locator("main h1").innerText()) === "设置", "Simplified Chinese");
        await row.locator("[data-release-notes]").click();
        await dlg.getByText("v9.0.0 更新内容", { exact: true }).waitFor();
        const zh = await dlg.locator("[data-release-notes-body]").innerText();
        if (!zh.includes("更快") || /Faster|下载。/.test(zh)) throw new Error(`zh notes: ${zh}`);
        await page.keyboard.press("Escape");
        await page.locator("main button", { hasText: /^English$/ }).click();
        await until(async () => (await page.locator("main h1").innerText()) === "Settings", "back to English");
        // An update notification opens Settings with the notes.
        await page.goto(`${base}/#home`);
        await page.reload();
        await page.evaluate(() => window.dispatchEvent(new CustomEvent("linker-go", { detail: "whats-new" })));
        await dlg.getByText("What's new in v9.0.0", { exact: true }).waitFor();
        await page.keyboard.press("Escape");
        for (const width of [860, 1100]) {
          await page.setViewportSize({ width, height: 800 });
          await sleep(150);
          const found = await overflow(page);
          if (found.length) throw new Error(`${width}px: ${found.join("; ")}`);
        }
      } finally {
        await page.unroute("**/v1/update**", upd);
        await page.setViewportSize({ width: 1100, height: 800 });
      }
    });

    await step(page, problems, shots, "Settings › Version: this build does not update itself: the row says so, nothing to check, remind of or install", async () => {
      // The daemon's own answer, no fixture.
      const u = await api("GET", "/v1/update");
      if (!u.disabled || u.can_install) throw new Error(`update state: ${JSON.stringify(u)}`);
      await go("settings");
      const row = page.locator("main [data-update]");
      await until(async () => (await row.getAttribute("data-update")) === "disabled", "the disabled row");
      if (!(await row.innerText()).includes("This build does not update itself")) throw new Error(`row: ${await row.innerText()}`);
      if (await row.getByRole("button").count()) throw new Error("the row still has a button");
      if (await page.getByRole("switch", { name: "Check for new versions automatically" }).count()) throw new Error("the reminder switch shows");
      if (await page.locator("[data-update-notice]").count()) throw new Error("the sidebar offers a release");
    });

    await step(page, problems, shots, "Settings: 繁體中文 switches the pages, font and <html lang>, and back", async () => {
      await go("settings");
      await page.locator("main button", { hasText: /^繁體中文$/ }).click();
      await until(async () => (await page.locator("main h1").innerText()) === "設定", "Traditional title");
      const state = await page.evaluate(() => ({ lang: document.documentElement.lang, saved: localStorage.getItem("linker.lang"), font: getComputedStyle(document.body).fontFamily }));
      if (state.lang !== "zh-TW" || state.saved !== "zh-TW" || !state.font.includes("PingFang TC")) throw new Error(JSON.stringify(state));
      await page.locator("main button", { hasText: /^English$/ }).click();
      await until(async () => (await page.locator("main h1").innerText()) === "Settings", "back to English");
    });

    await step(page, problems, shots, "Settings: notification switches show the defaults and save", async () => {
      await go("settings");
      await settingsTab(page, "notifications");
      const sw = (name) => page.locator(`section[aria-label="Notifications"] [role=switch][aria-label="${name}"]`);
      await sw("Subscription plans").waitFor();
      await until(async () => !(await sw("Subscription plans").isDisabled()), "switches loaded");
      const want = { "Subscription plans": "true", "Enhanced mode problems": "true", "New versions": "true", "Line failovers": "false", "Network policies": "false" };
      for (const [name, on] of Object.entries(want)) {
        if ((await sw(name).getAttribute("aria-checked")) !== on) throw new Error(`${name} is not ${on} by default`);
      }
      await sw("Line failovers").click();
      await until(async () => (await api("GET", "/v1/notifications")).settings.failover === true, "failover saved");
      await go("settings");
      await settingsTab(page, "notifications");
      await until(async () => (await sw("Line failovers").getAttribute("aria-checked")) === "true", "failover still on after reload");
      await sw("Line failovers").click();
      await until(async () => (await api("GET", "/v1/notifications")).settings.failover === false, "failover off again");
    });

    // A closed or hidden window must not keep asking: in the app a request
    // nobody answers is kept for good.
    await step(page, problems, shots, "Notifications: a hidden page does not ask, and catches up once shown", async () => {
      let looks = 0;
      const count = (r) => new URL(r.url()).pathname === "/v1/notifications" && looks++;
      const visibility = (state) => page.evaluate((s) => {
        Object.defineProperty(document, "visibilityState", { configurable: true, get: () => s });
        document.dispatchEvent(new Event("visibilitychange"));
      }, state);
      page.on("request", count);
      try {
        await visibility("hidden");
        looks = 0;
        await sleep(11000);
        if (looks) throw new Error(`the hidden page asked for notifications ${looks} times`);
        await visibility("visible");
        await sleep(1000);
        if (!looks) throw new Error("the page did not look once shown again");
      } finally {
        page.off("request", count);
        await page.evaluate(() => delete document.visibilityState);
      }
    });

    await step(page, problems, shots, "Settings › DNS: Reach remote DNS shows Through proxy, Direct saves dns.remote_detour, and back", async () => {
      const profileYAML = async () => (await api("GET", "/v1/profile")).yaml || JSON.stringify(await api("GET", "/v1/profile"));
      try {
        await go("settings");
        await settingsTab(page, "dns");
        const row = page.locator("[data-dns-remote-detour]");
        await row.waitFor();
        const pressed = async () => (await row.locator("button[aria-pressed=true]").textContent())?.trim();
        if ((await pressed()) !== "Through proxy") throw new Error(`default: ${await pressed()}`);
        await row.getByRole("button", { name: "Direct", exact: true }).click();
        await until(async () => (await api("GET", "/v1/settings")).dns_remote_detour === "direct", "direct saved");
        await until(async () => (await pressed()) === "Direct", "Direct shown");
        // For review by eye: the DNS card with Direct chosen, light and
        // dark, both widths; nothing scrolls sideways.
        for (const theme of THEMES)
          for (const width of WIDTHS) {
            const shot = await newPage(browser, base, theme, width, () => `remote DNS detour ${theme} ${width}`);
            try {
              await shot.page.evaluate(() => (location.hash = "settings"));
              await shot.page.reload();
              await settingsTab(shot.page, "dns");
              const r = shot.page.locator("[data-dns-remote-detour]");
              await r.waitFor();
              await until(async () => (await r.locator("button[aria-pressed=true]").textContent())?.trim() === "Direct", `Direct shown (${theme} ${width})`);
              const card = shot.page.locator("section", { has: r });
              await card.scrollIntoViewIfNeeded();
              await sleep(300);
              const found = await overflow(shot.page);
              if (found.length) throw new Error(`${theme} ${width}px: ${found.join("; ")}`);
              await card.screenshot({ path: path.join(shots, `settings-remote-dns-detour-${theme}-${width}.png`) });
            } finally {
              await shot.ctx.close();
            }
          }
        await row.getByRole("button", { name: "Through proxy", exact: true }).click();
        await until(async () => (await api("GET", "/v1/settings")).dns_remote_detour === "proxy", "proxy saved");
        // proxy is the default: the profile does not keep the key.
        if (/remote_detour/.test(await profileYAML())) throw new Error("the profile keeps remote_detour after going back to proxy");
      } finally {
        await api("PATCH", "/v1/settings", { dns_remote_detour: "proxy" }).catch(() => {});
      }
    });

    await step(page, problems, shots, "Settings › Ports: a SOCKS port saves, a clash is refused in words, empty turns it off", async () => {
      await go("settings");
      if (await page.getByLabel("SOCKS port").isVisible()) throw new Error("the ports show on the first tab");
      await settingsTab(page, "ports");
      const adv = settingsPanel(page, "ports");
      const socks = adv.getByLabel("SOCKS port");
      await socks.waitFor();
      const port = `127.0.0.1:${await freePort()}`;
      await socks.fill(port);
      await socks.press("Enter");
      await until(async () => (await api("GET", "/v1/settings")).socks_listen === port, "socks_listen saved");
      await settingsTab(page, "sharing");
      await page.locator("[data-lan-extra-ports]").waitFor();
      await settingsTab(page, "ports");
      // The HTTP port on the same number: refused, with a readable reason.
      const httpField = adv.getByLabel("HTTP port");
      await httpField.fill(port.replace("127.0.0.1", "0.0.0.0"));
      await httpField.press("Enter");
      await until(async () => (await page.locator(".border-bad").allInnerTexts()).some((t) => /already one of Linker's ports/.test(t)), "a readable clash message");
      if ((await api("GET", "/v1/settings")).http_listen !== "") throw new Error("a clashing HTTP port was saved");
      // The refused PATCH /v1/settings is expected (400 and its console line).
      const rest = problems.filter((p) => !/status of 400/.test(p));
      problems.length = 0;
      problems.push(...rest);
      await socks.fill("");
      await socks.press("Enter");
      await until(async () => (await api("GET", "/v1/settings")).socks_listen === "", "socks_listen off");
    });

    await step(page, problems, shots, "Settings › Connection: IPv6 off and on, enhanced-mode stack and MTU save; a bad MTU is refused in words", async () => {
      await go("settings");
      await settingsTab(page, "connection");
      const adv = settingsPanel(page, "connection");
      const ipv6 = adv.locator('[role=switch][aria-label="IPv6"]');
      const ula = adv.locator('[role=switch][aria-label="Allow private ULA IPv6"]');
      await ipv6.click();
      await until(async () => (await api("GET", "/v1/settings")).ipv6 === false, "ipv6 off saved");
      await ula.click();
      await until(async () => (await api("GET", "/v1/settings")).ipv6_allow_ula === true, "ULA on saved");
      await ula.click();
      await until(async () => (await api("GET", "/v1/settings")).ipv6_allow_ula === false, "ULA off again");
      await ipv6.click();
      await until(async () => (await api("GET", "/v1/settings")).ipv6 === true, "ipv6 on again");
      await adv.getByLabel("Network stack").selectOption("gvisor");
      await until(async () => (await api("GET", "/v1/settings")).tun_stack === "gvisor", "stack saved");
      const mtu = adv.getByLabel("MTU");
      await mtu.fill("1000");
      await mtu.press("Enter");
      await until(async () => (await page.locator(".border-bad").allInnerTexts()).some((t) => /MTU 1000 is out of range: use 1280 to 9000/.test(t)), "a readable MTU message");
      await mtu.fill("1500");
      await mtu.press("Enter");
      await until(async () => (await api("GET", "/v1/settings")).tun_mtu === 1500, "MTU saved");
      // Back to the defaults: the profile has none of them again.
      await adv.getByLabel("Network stack").selectOption("mixed");
      await mtu.fill("");
      await mtu.press("Enter");
      await until(async () => {
        const st = await api("GET", "/v1/settings");
        return st.tun_stack === "mixed" && st.tun_mtu === 0;
      }, "defaults again");
      const yaml = (await api("GET", "/v1/profile")).yaml;
      if (/tun_stack|tun_mtu|ipv6/.test(yaml)) throw new Error("defaults left in the profile");
      const rest = problems.filter((p) => !/status of 422|status of 400/.test(p));
      problems.length = 0;
      problems.push(...rest);
    });

    await step(page, problems, shots, "Settings › DNS: the Fake IP filter saves one entry per line; a bad line or an unknown rule list is refused in words", async () => {
      await go("settings");
      await settingsTab(page, "dns");
      const adv = settingsPanel(page, "dns");
      const box = adv.locator("[data-fake-ip-filter] textarea");
      const saveBtn = adv.locator("[data-fake-ip-filter-save]");
      await box.fill("+.corp.example\n\ntime.apple.com\n");
      await saveBtn.click();
      await until(async () => (await api("GET", "/v1/settings")).fake_ip_filter.join(",") === "+.corp.example,time.apple.com", "filter saved");
      for (const [line, msg] of [["exa mple", /is not a Fake IP filter entry/], ["rule-set:nope", /there is no rule list named nope/]]) {
        await box.fill("+.corp.example\n" + line);
        await saveBtn.click();
        await until(async () => (await page.locator(".border-bad").allInnerTexts()).some((t) => msg.test(t)), `a readable message for ${line}`);
      }
      if ((await api("GET", "/v1/settings")).fake_ip_filter.length !== 2) throw new Error("a refused list was saved");
      await box.fill("");
      await saveBtn.click();
      await until(async () => (await api("GET", "/v1/settings")).fake_ip_filter.length === 0, "filter cleared");
      const rest = problems.filter((p) => !/status of 422/.test(p));
      problems.length = 0;
      problems.push(...rest);
    });

    await step(page, problems, shots, "Rules page: a temporary rule shows its end and can be extended and ended", async () => {
      const made = await api("POST", "/v1/sites/route", { domain: "temp-smoke.example", via: "direct", for: "2h" });
      const end = Date.parse(made.temporary.expires);
      await go("rules");
      await page.locator("[data-manage-rulelists]").click();
      await page.locator("[data-rule-source-tabs]").getByRole("button", { name: "Temporary rules", exact: true }).click();
      const section = page.locator('section[aria-label="Temporary rules"]');
      await section.waitFor();
      if (!(await section.textContent()).includes("temp-smoke.example")) throw new Error("the temporary rule is not listed");
      await section.locator("button", { hasText: "+1 hour" }).click();
      await until(async () => {
        const r = (await api("GET", "/v1/temporary")).rules.find((x) => x.subject === "site:temp-smoke.example");
        return r && Date.parse(r.expires) >= end + 3600e3 - 1000;
      }, "extended by an hour");
      await section.locator("button", { hasText: "End now" }).click();
      await until(async () => !(await api("GET", "/v1/temporary")).rules.some((x) => x.subject === "site:temp-smoke.example"), "ended");
      await section.waitFor({ state: "detached" });
    });

    await step(page, problems, shots, "Rules page: a pasted module is previewed, added, marked in effective Rules, turned off and removed", async () => {
      await api("POST", "/v1/sites/route", { domain: "mod-smoke.example", via: "direct" });
      await go("rules");
      await page.locator("[data-manage-rulelists]").click();
      await page.locator("[data-rule-source-tabs]").getByRole("button", { name: "Modules", exact: true }).click();
      const section = page.locator('section[aria-label="Modules"]');
      await section.waitFor();
      await section.locator("button", { hasText: "Add module" }).click();
      const dialog = page.getByRole("dialog", { name: "Add a module", exact: true });
      await dialog.locator("button", { hasText: "Paste text" }).click();
      await dialog.locator("textarea").fill("#!name=Smoke Module\n[Rule]\nDOMAIN-SUFFIX,mod-smoke.example,REJECT\nDOMAIN-SUFFIX,other-smoke.example,PROXY\n[Script]\nx = type=cron\n");
      await dialog.locator("button", { hasText: "Preview" }).click();
      await dialog.getByText("Decides these instead of your own routes").waitFor();
      if (!(await dialog.textContent()).includes("scripts are never run")) throw new Error("the skipped [Script] section is not shown");
      if ((await api("GET", "/v1/modules")).modules.length !== 0) throw new Error("the preview added the module");
      await dialog.locator("button", { hasText: "Add and turn on" }).click();
      await dialog.waitFor({ state: "detached" });
      await until(async () => (await api("GET", "/v1/modules")).modules.some((m) => m.name === "Smoke Module" && m.enabled), "module added");
      await section.getByText("Smoke Module").waitFor();
      const ex = await api("POST", "/v1/route/explain", { host: "mod-smoke.example" });
      if (ex.layer !== "module:Smoke Module") throw new Error(`explain layer ${ex.layer}`);
      await page.keyboard.press("Escape");
      await page.locator('main tr[data-layer="module:Smoke Module"]').first().waitFor();
      await page.locator("[data-manage-rulelists]").click();
      await page.locator("[data-rule-source-tabs]").getByRole("button", { name: "Modules", exact: true }).click();
      await page.getByRole("switch", { name: "Module Smoke Module" }).click();
      await until(async () => (await api("GET", "/v1/modules")).modules.some((m) => m.name === "Smoke Module" && !m.enabled), "module off");
      await page.getByRole("button", { name: "Remove Smoke Module" }).click();
      await until(async () => (await api("GET", "/v1/modules")).modules.length === 0, "module removed");
      await api("POST", "/v1/sites/route", { domain: "mod-smoke.example", via: "off" });
    });

    await step(page, problems, shots, "Profile page hides node secrets until confirmed", async () => {
      await go("profile");
      const area = page.locator("main textarea");
      await until(async () => (await area.inputValue()).includes("Tokyo 01"), "profile YAML");
      const hidden = await area.inputValue();
      // The fixture's node password is "ui-smoke".
      if (hidden.includes("password: ui-smoke") || !hidden.includes("***")) throw new Error("profile shows the node password by default");
      await page.click("main button:has-text('Show secrets')");
      const warn = page.locator("[role=alertdialog]");
      await warn.waitFor();
      if ((await area.inputValue()).includes("password: ui-smoke")) throw new Error("secrets shown before confirming");
      await warn.locator("button", { hasText: "Show it anyway" }).click();
      await until(async () => (await area.inputValue()).includes("password: ui-smoke"), "secrets after confirming");
      // Leaving the page hides them again.
      await go("profile");
      await until(async () => (await area.inputValue()).includes("Tokyo 01"), "profile YAML again");
      if ((await area.inputValue()).includes("password: ui-smoke")) throw new Error("secrets still shown after leaving the page");
    });

    // #293: many warnings of one kind are one expandable line, and the
    // Check/Save result stays pinned above the editor instead of being a
    // toast the warnings push away.
    await step(page, problems, shots, "Profile result pinned above the editor, warnings grouped", async () => {
      const saved = await api("GET", "/v1/profile?secrets=true");
      try {
        await go("profile");
        const area = page.locator("main textarea");
        await until(async () => (await area.inputValue()).includes("Tokyo 01"), "profile YAML");
        const extra = [
          "overrides:",
          "  - name: Smoke fixes",
          "    scope: all",
          "    nodes:",
          `      remove: [${Array.from({ length: 12 }, (_, i) => `"^nomatch${i}"`).join(", ")}]`,
          "smoke_unknown_a: 1",
          "smoke_unknown_b: 2",
        ].join("\n");
        await area.fill(`${(await area.inputValue()).trimEnd()}\n${extra}\n`);
        await page.click("main button:has-text('Check')");
        const bar = page.locator("main [data-result]");
        await bar.waitFor();
        if ((await bar.getAttribute("data-result")) !== "ok") throw new Error(`check failed: ${await bar.innerText()}`);
        await until(async () => (await bar.innerText()).includes("12 override warnings"), "12 override warnings in one line");
        if (!(await bar.innerText()).includes("2 unknown profile keys")) throw new Error("unknown keys not grouped");
        if (await page.locator("[data-toast=warn], [data-toast=error]").count()) throw new Error("warnings shown as toasts");
        await bar.locator("button", { hasText: "12 override warnings" }).click();
        await until(async () => (await bar.locator("li").count()) === 12, "the 12 warnings listed when opened");
        await page.screenshot({ path: path.join(shots, "profile-result-check.png") });
        await page.click("main button:has-text('Save')");
        await until(async () => (await bar.innerText()).startsWith("Saved"), "Saved pinned above the editor");
        if (!(await bar.innerText()).includes("12 override warnings")) throw new Error("save result lost its warnings");
        if (await page.locator("[data-toast=warn], [data-toast=error]").count()) throw new Error("save warnings shown as toasts");
        await page.screenshot({ path: path.join(shots, "profile-result-saved.png") });
        await bar.locator("button[aria-label=Close]").click();
        await until(async () => (await bar.count()) === 0, "result closed");
      } finally {
        const now = await api("GET", "/v1/profile");
        await api("PUT", "/v1/profile", { revision: now.revision, yaml: saved.yaml });
      }
    });

    await step(page, problems, shots, "LAN password: set in Settings, shown on Devices only when asked (the QR too), changed, turned off", async () => {
      const pass = "s3cret-pw:1";
      // A LAN address of its own, so the page looks the same on any
      // machine; the auth comes from the daemon as it is.
      const fakeAddr = async (pg) =>
        pg.route(/\/v1\/lan(\?|$)/, async (route) => {
          const res = await route.fetch();
          route.fulfill({ response: res, json: { ...(await res.json()), addresses: [{ ip: "192.168.1.20", interface: "en0" }], gateway: undefined } });
        });
      try {
        await api("PATCH", "/v1/settings", { allow_lan: true });
        await go("settings");
        await settingsTab(page, "sharing");
        const sw = page.getByRole("switch", { name: "Require a password" });
        await sw.waitFor();
        await sw.click();
        await page.locator("[data-lan-user]").fill("phone");
        await page.locator("[data-lan-password]").fill(pass);
        await page.getByRole("button", { name: "Turn on", exact: true }).click();
        await until(async () => {
          const st = await api("GET", "/v1/settings");
          return st.lan_user === "phone" && st.lan_password_set;
        }, "saved");
        if (JSON.stringify(await api("GET", "/v1/settings")).includes(pass)) throw new Error("GET /v1/settings shows the password");
        if (JSON.stringify(await api("GET", "/v1/lan")).includes(pass)) throw new Error("GET /v1/lan shows the password without secrets");
        if ((await api("GET", "/v1/lan?secrets=true")).auth?.password !== pass) throw new Error("secrets=true does not give the password");
        // Settings rows, light and dark, both widths.
        for (const theme of THEMES)
          for (const width of WIDTHS) {
            const shot = await newPage(browser, base, theme, width, () => `lan password settings ${theme} ${width}`);
            try {
              await shot.page.evaluate(() => (location.hash = "settings"));
              await shot.page.reload();
              await settingsTab(shot.page, "sharing");
              const row = shot.page.locator("[data-anchor=lan]");
              await row.waitFor();
              await shot.page.getByRole("switch", { name: "Require a password" }).waitFor();
              // The LAN rows at the top of the page.
              await row.evaluate((e) => e.scrollIntoView({ block: "start" }));
              await sleep(300);
              const found = await overflow(shot.page);
              if (found.length) throw new Error(`${theme} ${width}px: ${found.join("; ")}`);
              await shot.page.screenshot({ path: path.join(shots, `lan-password-settings-${theme}-${width}.png`) });
            } finally {
              await shot.ctx.close();
            }
          }
        // Devices: the username; the password and the QR wait for Show.
        for (const theme of THEMES)
          for (const width of WIDTHS) {
            const shot = await newPage(browser, base, theme, width, () => `lan password devices ${theme} ${width}`);
            try {
              await fakeAddr(shot.page);
              await shot.page.evaluate(() => (location.hash = "devices"));
              await shot.page.reload();
              const auth = shot.page.locator("[data-lan-auth]");
              await auth.getByText("phone").waitFor();
              if ((await shot.page.content()).includes(pass)) throw new Error("the page has the password before Show");
              await shot.page.locator("[data-lan-qr-hidden]").waitFor();
              await shot.page.getByText("Devices that use gateway mode or reach Linker through enhanced mode are not asked").waitFor();
              const card = shot.page.locator("section", { has: auth });
              const found = await overflow(shot.page);
              if (found.length) throw new Error(`${theme} ${width}px: ${found.join("; ")}`);
              await sleep(300);
              await card.screenshot({ path: path.join(shots, `lan-password-devices-${theme}-${width}.png`) });
              await shot.page.locator("[data-lan-reveal]").click();
              await shot.page.locator("[data-lan-password-shown]").getByText(pass, { exact: true }).waitFor();
              await shot.page.locator("[data-lan-qr=auth]").waitFor();
              await sleep(300);
              await card.screenshot({ path: path.join(shots, `lan-password-devices-shown-${theme}-${width}.png`) });
              // Hide again.
              await shot.page.locator("[data-lan-reveal]").click();
              await shot.page.locator("[data-lan-qr-hidden]").waitFor();
            } finally {
              await shot.ctx.close();
            }
          }
        // A new password from its row; the username stays.
        await go("settings");
        await settingsTab(page, "sharing");
        const change = page.locator("[data-lan-password-change]");
        await change.fill("another-pw");
        await change.press("Enter");
        await until(async () => (await api("GET", "/v1/lan?secrets=true")).auth?.password === "another-pw", "password changed");
        if ((await api("GET", "/v1/settings")).lan_user !== "phone") throw new Error("the username changed with the password");
        // Off: no username, no password.
        await page.getByRole("switch", { name: "Require a password" }).click();
        await until(async () => (await api("GET", "/v1/settings")).lan_user === "", "turned off");
        if ((await api("GET", "/v1/lan")).auth) throw new Error("still asks for a password");
      } finally {
        await api("PATCH", "/v1/settings", { lan_user: "", allow_lan: false }).catch(() => {});
      }
    });

    await step(page, problems, shots, "Devices: name a device, change it and clear it", async () => {
      const saved = await api("GET", "/v1/profile?secrets=true");
      const nameOf = async () => (await api("GET", "/v1/devices")).devices.find((d) => d.ip === "192.0.2.20")?.name || "";
      try {
        await go("devices");
        const row = page.locator("main div.px-5.py-4", { hasText: "192.0.2.20" }).first();
        const pencil = row.getByRole("button", { name: "Name this device" });
        for (const name of ["Living room TV", "Bedroom TV", ""]) {
          await pencil.click();
          await row.getByRole("textbox", { name: "Name this device" }).fill(name);
          await row.getByRole("button", { name: "Save", exact: true }).click();
          await until(async () => (await nameOf()) === name, `named "${name}"`);
          await until(async () => name === "" || (await row.innerText()).includes(name), "shown on the page");
          if (ALL_SHOTS && name === "Bedroom TV") await page.screenshot({ path: path.join(shots, "device-named.png") });
        }
      } finally {
        await api("PUT", "/v1/profile", { yaml: saved.yaml });
      }
    });

    await step(page, problems, shots, "Settings: search by Ctrl+F finds rows in every tab by name and by other words, says which tab, and goes back to it", async () => {
      for (const theme of THEMES)
        for (const width of WIDTHS) {
          const at = `${theme} ${width}`;
          const p = await newPage(browser, base, theme, width, () => `settings search ${at}`);
          try {
            await p.page.goto(`${base}/#settings`);
            await p.page.reload();
            await p.page.locator("[data-find-row]").first().waitFor();
            await settingsTab(p.page, "sharing");
            const shown = () => p.page.evaluate(() => [...document.querySelectorAll("[data-find-row]")].filter((e) => e.offsetHeight > 0).map((e) => e.innerText.split("\n")[0]));
            const all = (await shown()).length;
            await p.page.keyboard.press("Control+f");
            const input = p.page.locator("[data-search]");
            await until(() => input.evaluate((e) => e === document.activeElement), `${at}: Ctrl+F opens the search`);
            const find = async (q, want, not) => {
              await input.fill(q);
              await sleep(120);
              const got = await shown();
              for (const w of want) if (!got.includes(w)) throw new Error(`${at}: "${q}" misses ${w}: ${got.join(", ")}`);
              for (const w of not) if (got.includes(w)) throw new Error(`${at}: "${q}" shows ${w}`);
              const empty = await p.page.evaluate(() => [...document.querySelectorAll("[data-finding] .card, [data-finding] section, [data-finding] [data-settings-panel]")].filter((c) => !c.parentElement.closest("[data-find-row]")).filter((c) => c.offsetHeight > 0 && ![...c.querySelectorAll("[data-find-row]")].some((r) => r.offsetHeight > 0)).length);
              if (empty) throw new Error(`${at}: "${q}" leaves ${empty} empty groups`);
              // Each result is under the name of its tab.
              const lost = await p.page.evaluate(() => [...document.querySelectorAll("[data-find-row]")].filter((e) => e.offsetHeight > 0 && !(e.closest("[data-settings-panel]")?.querySelector("h2")?.offsetHeight > 0)).length);
              if (lost) throw new Error(`${at}: "${q}": ${lost} rows without their tab's name`);
              const wide = await overflow(p.page);
              if (wide.length) throw new Error(`${at}: "${q}": ${wide.join(", ")}`);
            };
            await find("TUN", ["Enhanced mode", "Network stack"], ["Appearance", "Language"]);
            await p.page.screenshot({ path: path.join(shots, `settings-search-${theme}-${width}.png`) });
            await find("开机", ["Open at login"], ["Appearance", "Enhanced mode"]);
            await find("mtu", ["MTU"], ["Appearance"]);
            await find("no such setting", [], ["Appearance"]);
            await p.page.locator("[data-find-none]", { hasText: "no such setting" }).waitFor();
            await p.page.keyboard.press("Escape");
            await until(async () => (await shown()).length === all, `${at}: Esc shows every row again`);
            if ((await p.page.locator("[data-settings-tab][aria-selected=true]").getAttribute("data-settings-tab")) !== "sharing") throw new Error(`${at}: not back on the tab from before the search`);
            if (p.problems.length) throw new Error(`${at}: ${p.problems.join("; ")}`);
          } finally {
            await p.ctx.close();
          }
        }
    });

    await step(page, problems, shots, "Checkboxes, radios and drop-downs are the app's own (the line group dialog)", async () => {
      for (const theme of THEMES)
        for (const width of WIDTHS) {
          const at = `${theme} ${width}`;
          const p = await newPage(browser, base, theme, width, () => `checkboxes ${at}`);
          try {
            await p.page.goto(`${base}/#policies`);
            await p.page.reload(); // the app reads the hash on load
            await p.page.locator("main [data-new-group]").click();
            const dlg = p.page.locator("[role=dialog]");
            const label = dlg.locator("label", { hasText: "Tokyo 01" });
            const tick = label.locator("input[type=checkbox]");
            await tick.waitFor();
            await p.page.screenshot({ path: path.join(shots, `group-dialog-${theme}-${width}.png`) });
            const looks = (el) => el.evaluate((e) => {
              const c = getComputedStyle(e);
              return { appearance: c.appearance, bg: c.backgroundColor, outline: c.outlineStyle, w: e.offsetWidth, h: e.offsetHeight };
            });
            for (const el of await dlg.locator("input[type=checkbox], input[type=radio], select").all())
              if ((await looks(el)).appearance !== "none") throw new Error(`${at}: a control drawn by the system in the dialog`);
            // The words are part of the target; the keyboard works too.
            const was = await tick.isChecked();
            await label.getByText("Tokyo 01", { exact: true }).click();
            if ((await tick.isChecked()) === was) throw new Error(`${at}: a click on the label does nothing`);
            await tick.focus();
            await p.page.keyboard.press("Space");
            if ((await tick.isChecked()) !== was) throw new Error(`${at}: Space does nothing`);
            await p.page.keyboard.press("Tab");
            await p.page.keyboard.press("Shift+Tab");
            await sleep(200); // colours fade in
            const ring = await looks(tick);
            if (ring.outline !== "solid" || ring.w !== 16 || ring.h !== 16) throw new Error(`${at}: focused checkbox ${JSON.stringify(ring)}`);
            await tick.setChecked(true);
            await sleep(200);
            const on = (await looks(tick)).bg;
            await tick.setChecked(false);
            await sleep(200);
            if (on === (await looks(tick)).bg) throw new Error(`${at}: checked looks like unchecked`);
            const wide = await overflow(p.page);
            if (wide.length) throw new Error(`${at}: ${wide.join(", ")}`);
            if (p.problems.length) throw new Error(`${at}: ${p.problems.join("; ")}`);
          } finally {
            await p.ctx.close();
          }
        }
    });

    await step(page, problems, shots, "Rules: draft, append, edit in place, undo, and preview removal", async () => {
      await go("rules");
      const before = (await api("GET", "/v1/rules")).rules.map((r) => r.line);
      await page.getByRole("button", { name: "New rule", exact: true }).click();
      const dlg = page.getByRole("dialog");
      const site = dlg.getByRole("textbox", { name: "Website", exact: true });
      await until(() => site.evaluate((el) => el === document.activeElement), "focus in the website field");
      await page.screenshot({ path: path.join(shots, "rule-editor-empty.png") });
      await site.fill("https://ui-smoke.test/some/page");
      await dlg.locator("select[aria-label=Policy]").selectOption("AI");
      await dlg.locator("[data-rule-apply]:enabled").waitFor();
      await dlg.locator("[data-rule-summary]", { hasText: "ui-smoke.test" }).waitFor();
      await page.screenshot({ path: path.join(shots, "rule-editor-site.png") });
      if ((await api("GET", "/v1/rules")).rules.map((r) => r.line).join("|") !== before.join("|")) throw new Error("draft wrote rules");
      await dlg.locator("[data-rule-apply]").click();
      await dlg.waitFor({ state: "detached" });
      let rules = (await api("GET", "/v1/rules")).rules.map((r) => r.line);
      const index = rules.length - 2;
      if (rules[index] !== "DOMAIN-SUFFIX,ui-smoke.test,AI" || rules.filter((_, i) => i !== index).join("|") !== before.join("|")) throw new Error("new rule reordered existing conditions");
      const row = page.locator("main tbody tr", { hasText: "ui-smoke.test" });
      await row.getByRole("button", { name: /^Edit \d+$/ }).click();
      await outlet(dlg, "DIRECT");
      await dlg.locator("[data-rule-apply]:enabled").waitFor();
      await dlg.locator("[data-rule-apply]").click();
      await dlg.waitFor({ state: "detached" });
      rules = (await api("GET", "/v1/rules")).rules.map((r) => r.line);
      if (rules[index] !== "DOMAIN-SUFFIX,ui-smoke.test,DIRECT") throw new Error("edit moved the condition");
      await page.getByRole("button", { name: "Undo", exact: true }).last().click();
      await until(async () => (await api("GET", "/v1/rules")).rules[index]?.policy === "AI", "undo only the edit");
      await row.locator("button[aria-label^='Remove rule']").click();
      await dlg.locator("[data-rule-apply]:enabled").waitFor();
      if (!(await api("GET", "/v1/rules")).rules.some((r) => r.line.includes("ui-smoke.test"))) throw new Error("remove preview already wrote rules");
      await dlg.locator("[data-rule-apply]").click();
      await until(async () => !(await api("GET", "/v1/rules")).rules.some((r) => r.line.includes("ui-smoke.test")), "rule removal");
      await row.waitFor({ state: "detached" });
    });

    for (const kind of ["update", "remove", "move"]) for (const concurrent of ["insert", "remove"]) {
      await step(page, problems, shots, `Rules: ${kind} conflict after concurrent ${concurrent} requires selecting again`, async () => {
        const prefix = "DOMAIN,conflict-prefix.test,DIRECT";
        const target = "DOMAIN,conflict-target.test,DIRECT";
        const unrelated = "DOMAIN,conflict-unrelated.test,DIRECT";
        const inserted = "DOMAIN,conflict-inserted.test,DIRECT";
        let previews = 0;
        const countPreview = (req) => { if (req.url().endsWith("/v1/rules/preview")) previews++; };
        page.on("request", countPreview);
        try {
          for (const rule of [prefix, target, unrelated]) await api("POST", "/v1/rules/add", { rule });
          await go("rules");
          const row = page.locator("main tbody tr", { hasText: "conflict-target.test" });
          await row.waitFor();
          if (kind === "update") await row.getByRole("button", { name: /^Edit \d+$/ }).click();
          if (kind === "remove") await row.getByRole("button", { name: /^Remove rule / }).click();
          if (kind === "move") await row.getByRole("button", { name: "Move up", exact: true }).click();
          const dlg = page.getByRole("dialog");
          if (kind === "update") await outlet(dlg, "REJECT");
          await dlg.locator("[data-rule-apply]:enabled").waitFor();
          const reviewed = previews;
          const list = (await api("GET", "/v1/rules")).rules;
          if (concurrent === "insert") await api("POST", "/v1/rules/add", { rule: inserted, position: list.findIndex((r) => r.line === target) });
          else await api("POST", "/v1/rules/remove", { rule: prefix });
          const before = (await api("GET", "/v1/rules")).rules.map((r) => r.line);
          const conflict = page.waitForResponse((r) => new URL(r.url()).pathname === "/v1/rules/apply" && r.status() === 409);
          await dlg.locator("[data-rule-apply]").click();
          if ((await (await conflict).json()).error !== "conflict") throw new Error("the daemon did not reject the stale preview as a conflict");
          await dlg.waitFor({ state: "detached" });
          await page.getByText("Routing choices changed. The list has been refreshed; select the rule again and review a new preview.", { exact: true }).waitFor();
          await until(async () => Number(await row.getAttribute("data-rule-index")) === before.indexOf(target), "refreshed target index");
          if (previews !== reviewed) throw new Error("conflict automatically previewed the stale indexes");
          if ((await api("GET", "/v1/rules")).rules.map((r) => r.line).join("|") !== before.join("|")) throw new Error("conflicted edit changed an unrelated condition");
          // A new selection resolves the target's current index before save.
          await row.getByRole("button", { name: /^Edit \d+$/ }).click();
          await outlet(dlg, "REJECT");
          await dlg.locator("[data-rule-apply]:enabled").waitFor();
          await dlg.locator("[data-rule-apply]").click();
          await dlg.waitFor({ state: "detached" });
          const after = (await api("GET", "/v1/rules")).rules.map((r) => r.line);
          if (after.join("|") !== before.map((line) => line === target ? "DOMAIN,conflict-target.test,REJECT" : line).join("|")) throw new Error("fresh selection did not update only the original target");
          // The one verified 409 emits Chromium's own resource error.
          // Keep every other console, page and request failure visible.
          const expected = problems.filter((p) => /console: Failed to load resource:.*status of 409/.test(p));
          if (expected.length > 1) throw new Error("more than one conflict response occurred");
          const rest = problems.filter((p) => !expected.includes(p));
          problems.length = 0; problems.push(...rest);
        } finally {
          page.off("request", countPreview);
          await page.keyboard.press("Escape");
          for (const rule of [prefix, target, "DOMAIN,conflict-target.test,REJECT", unrelated, inserted]) {
            if ((await api("GET", "/v1/rules")).rules.some((r) => r.line === rule)) await api("POST", "/v1/rules/remove", { rule });
          }
        }
      });
    }

    await step(page, problems, shots, "Rules: a covered website requires reviewing an explicit insertion point", async () => {
      const broad = "DOMAIN-SUFFIX,shadow-ui.test,DIRECT";
      const specific = "DOMAIN-SUFFIX,accounts.shadow-ui.test,AI";
      await api("POST", "/v1/rules/add", { rule: broad });
      try {
        await go("rules");
        await page.getByRole("button", { name: "New rule", exact: true }).click();
        const dlg = page.getByRole("dialog", { name: "New rule", exact: true });
        await dlg.getByRole("textbox", { name: "Website", exact: true }).fill("accounts.shadow-ui.test");
        await dlg.locator("select[aria-label=Policy]").selectOption("AI");
        await dlg.locator("[data-rule-shadow]").waitFor();
        await page.screenshot({ path: path.join(shots, "rule-editor-covered.png") });
        if (!(await dlg.locator("[data-rule-apply]").isDisabled())) throw new Error("covered new rule can be applied without review");
        await dlg.locator("[data-rule-resolve]").click();
        await dlg.locator("[data-rule-apply]:enabled").waitFor();
        await dlg.locator("[data-rule-apply]").click();
        await dlg.waitFor({ state: "detached" });
        const rules = (await api("GET", "/v1/rules")).rules.map((r) => r.line);
        if (rules.indexOf(specific) >= rules.indexOf(broad) || rules.indexOf(specific) < 0) throw new Error("the selected insertion point was not applied");
        const ex = await api("POST", "/v1/route/explain", { host: "accounts.shadow-ui.test" });
        if (ex.policy !== "AI") throw new Error("the more specific condition remains covered");
      } finally {
        const rules = (await api("GET", "/v1/rules")).rules;
        for (const rule of [specific, broad]) if (rules.some((r) => r.line === rule)) await api("POST", "/v1/rules/remove", { rule });
      }
    });

    await step(page, problems, shots, "Rules: live selection invalidates a test without invalidating configured rule identity", async () => {
      const group = (await api("GET", "/v1/groups")).find((g) => g.name === "AI");
      const before = await api("GET", "/v1/rules");
      const selected = group.selected;
      try {
        await go("rules");
        const tester = page.locator("[data-rule-test]");
        await tester.locator("input").first().fill("example.com");
        await tester.getByRole("button", { name: "Test", exact: true }).click();
        await page.locator("[data-rule-test-result]").waitFor();
        const member = group.members.find((m) => m !== selected);
        await api("POST", "/v1/groups/select", { group: "AI", member });
        const after = await api("GET", "/v1/rules");
        if (before.revision !== after.revision || before.preview_base === after.preview_base) throw new Error("selection mixed request identity with preview state");
        await page.locator("[data-rule-test-result]").waitFor({ state: "detached", timeout: 15000 });
        if (await tester.locator("input").first().inputValue() !== "example.com") throw new Error("selection cleared the test input");
      } finally {
        if (selected) await api("POST", "/v1/groups/select", { group: "AI", member: selected });
      }
    });

    await step(page, problems, shots, "Rules: generic conditions and raw text remain directly available", async () => {
      const added = [];
      const apply = async (dlg, line) => {
        await dlg.locator("[data-rule-apply]:enabled").waitFor();
        if (await dlg.locator("[data-rule-samples][open]").count()) throw new Error("example details are expanded by default");
        const exposed = await dlg.locator("[data-rule-apply]").evaluate((button) => {
          const b = button.getBoundingClientRect();
          return document.elementFromPoint(b.x + b.width / 2, b.y + b.height / 2)?.closest('[role="dialog"]') === button.closest('[role="dialog"]');
        });
        if (!exposed) throw new Error("a notification obscures the dialog's apply button");
        await dlg.locator("[data-rule-apply]").click();
        await dlg.waitFor({ state: "detached" });
        if (!(await api("GET", "/v1/rules")).rules.some((r) => r.line === line)) throw new Error(`saved condition differs: ${line}`);
        added.push(line);
      };
      try {
        await go("rules");
        for (const [type, value, nr] of [["PROCESS-NAME", "Fidelity Helper", false], ["IP-CIDR", "198.51.100.0/24", true], ["DOMAIN-KEYWORD", "fidelity-keyword", false]]) {
          await page.getByRole("button", { name: "New rule", exact: true }).click();
          const dlg = page.getByRole("dialog", { name: "New rule", exact: true });
          const match = dlg.getByRole("group", { name: "Match", exact: true });
          if (type === "PROCESS-NAME") {
            await match.getByRole("button", { name: "App", exact: true }).click();
            await dlg.getByRole("textbox", { name: "App", exact: true }).fill(value);
          } else {
            await match.getByRole("button", { name: "Other", exact: true }).click();
            await dlg.getByRole("combobox", { name: "Type", exact: true }).selectOption(type);
            await dlg.getByRole("textbox", { name: "Value", exact: true }).fill(value);
          }
          if (await dlg.getByRole("textbox", { name: "Website", exact: true }).count()) throw new Error("duplicate website input remains");
          await outlet(dlg, "REJECT");
          if (nr) await dlg.getByRole("checkbox", { name: /no-resolve/ }).check();
          if (type === "IP-CIDR") await page.screenshot({ path: path.join(shots, "rule-generic-editor.png") });
          await apply(dlg, `${type},${value},REJECT${nr ? ",no-resolve" : ""}`);
        }
        await page.getByRole("button", { name: "New rule", exact: true }).click();
        let dlg = page.getByRole("dialog", { name: "New rule", exact: true });
        await dlg.getByRole("button", { name: "Text", exact: true }).click();
        if (await dlg.getByRole("combobox", { name: "Policy", exact: true }).count()) throw new Error("text mode exposes an independent policy selector");
        await dlg.locator("textarea").fill("DOMAIN,mode.fidelity.test,REJECT");
        await dlg.locator("[data-rule-apply]:enabled").waitFor();
        await dlg.getByRole("button", { name: "Form", exact: true }).click();
        if (await dlg.getByRole("group", { name: "Goes", exact: true }).getByRole("button", { name: "Block", exact: true }).getAttribute("aria-pressed") !== "true") throw new Error("text policy did not transfer to form");
        await outlet(dlg, "DIRECT");
        await dlg.getByRole("button", { name: "Text", exact: true }).click();
        if (await dlg.locator("textarea").inputValue() !== "DOMAIN,mode.fidelity.test,DIRECT") throw new Error("form policy did not transfer to text");
        await apply(dlg, "DOMAIN,mode.fidelity.test,DIRECT");
        await page.getByRole("button", { name: "New rule", exact: true }).click();
        dlg = page.getByRole("dialog", { name: "New rule", exact: true });
        await dlg.getByRole("group", { name: "Match", exact: true }).getByRole("button", { name: "Other", exact: true }).click();
        await dlg.getByRole("combobox", { name: "Type", exact: true }).first().selectOption("AND");
        await dlg.getByRole("textbox", { name: "Value", exact: true }).fill("logic.fidelity.test");
        await dlg.getByRole("button", { name: "Add condition", exact: true }).click();
        await dlg.getByRole("combobox", { name: "Type", exact: true }).nth(2).selectOption("NETWORK");
        await dlg.getByRole("combobox", { name: "Value", exact: true }).selectOption("udp");
        await outlet(dlg, "REJECT");
        await apply(dlg, "AND,((DOMAIN-SUFFIX,logic.fidelity.test),(NETWORK,udp)),REJECT");
      } finally {
        for (const rule of added) await api("POST", "/v1/rules/remove", { rule });
      }
    });

    await step(page, problems, shots, "Rules: inactive profile conditions can move and be removed", async () => {
      const rule = "DOMAIN,inactive.fidelity.test,DIRECT";
      await api("POST", "/v1/rules/add", { rule });
      await api("POST", "/v1/overrides/set", { override: { name: "Inactive fidelity", rules: { delete: [rule] } } });
      try {
        await go("rules");
        const row = page.locator('main tr[data-removed-by="Inactive fidelity"]');
        await row.waitFor();
        const original = (await api("GET", "/v1/rules")).rules.findIndex((r) => r.line === rule);
        await row.getByRole("button", { name: "Move up", exact: true }).click();
        const move = page.getByRole("dialog", { name: "Move rule", exact: true });
        await move.locator("[data-rule-apply]:enabled").waitFor();
        await move.locator("[data-rule-crossed]").waitFor();
        await move.locator("[data-rule-apply]").click();
        await move.waitFor({ state: "detached" });
        const current = (await api("GET", "/v1/rules")).rules.findIndex((r) => r.line === rule);
        if (current !== original - 1) throw new Error("inactive condition was not moved in its profile");
        await row.getByRole("button", { name: /^Remove rule / }).click();
        const remove = page.getByRole("dialog", { name: "Remove rule", exact: true });
        await remove.locator("[data-rule-apply]:enabled").waitFor();
        await remove.locator("[data-rule-apply]").click();
        await row.waitFor({ state: "detached" });
        if ((await api("GET", "/v1/rules")).rules.some((r) => r.line === rule)) throw new Error("inactive condition remains in the profile");
      } finally {
        await api("POST", "/v1/overrides/remove", { name: "Inactive fidelity" });
        if ((await api("GET", "/v1/rules")).rules.some((r) => r.line === rule)) await api("POST", "/v1/rules/remove", { rule });
      }
    });

    await step(page, problems, shots, "Rules: large lists keep testing visible and invalidate old matches", async () => {
      const saved = await api("GET", "/v1/profile?secrets=true");
      const yaml = saved.yaml.replace(/^( *)- MATCH,(.+)$/m, (_, indent, policy) => Array.from({ length: 300 }, (_, i) => `${indent}- DOMAIN,large-${i}.fidelity.test,REJECT`).join("\n") + `\n${indent}- MATCH,${policy}`);
      if (yaml === saved.yaml) throw new Error("the fixture final rule was not found");
      try {
        await api("PUT", "/v1/profile", { yaml, revision: saved.revision });
        await go("rules");
        await page.locator("main [data-rules-table] th", { hasText: "Type" }).waitFor();
        await page.locator("main [data-rules-table]").hover({ position: { x: 200, y: 60 } });
        await page.mouse.wheel(0, 20000);
        await page.waitForFunction(() => {
          const table = document.querySelector("[data-rules-table]");
          const scroller = table.parentElement.parentElement;
          const last = table.querySelector("tbody tr:last-child").getBoundingClientRect();
          const bounds = scroller.getBoundingClientRect();
          return scroller.scrollTop > 0 && last.top >= bounds.top && last.bottom <= Math.min(bounds.bottom, innerHeight);
        });
        const box = await page.locator("[data-rule-test]").boundingBox();
        if (!box || box.y < 0 || box.y + box.height > 800) throw new Error("testing leaves the viewport when the list scrolls");
        const tester = page.locator("[data-rule-test]");
        await tester.locator("input").first().fill("a.example.com");
        await tester.getByRole("button", { name: "Test", exact: true }).click();
        await page.locator("[data-rule-test-result]").waitFor();
        const row = page.locator("main [data-rule-hit]");
        await row.waitFor();
        const height = (await row.boundingBox()).height;
        if (height > 48) throw new Error(`compact row is ${height}px tall`);
        await page.screenshot({ path: path.join(shots, "rule-compact-list.png") });
        const index = Number(await row.getAttribute("data-rule-index"));
        await row.getByRole("button", { name: /^Edit \d+$/ }).click();
        const dlg = page.getByRole("dialog");
        await outlet(dlg, "REJECT");
        await dlg.locator("[data-rule-apply]:enabled").waitFor();
        await dlg.locator("[data-rule-apply]").click();
        await dlg.waitFor({ state: "detached" });
        await page.locator("[data-rule-test-result]").waitFor({ state: "detached" });
        if (await page.locator("main [data-rule-hit]").count()) throw new Error("an old match is still highlighted");
        if (await tester.locator("input").first().inputValue() !== "a.example.com") throw new Error("invalidating a result erased the test input");
        if ((await api("GET", "/v1/rules")).rules[index].policy !== "REJECT") throw new Error("edit was not saved");
      } finally {
        const now = await api("GET", "/v1/profile?secrets=true");
        await api("PUT", "/v1/profile", { yaml: saved.yaml, revision: now.revision });
      }
    });

    await step(page, problems, shots, "Rule sources: subscribe without a route, then remove the subscription and its rule", async () => {
      const server = http.createServer((_, res) => { res.writeHead(200, { "Content-Type": "text/plain" }); res.end("DOMAIN-SUFFIX,subscription.fidelity.test\n"); });
      const port = await listen(server);
      const rule = "RULE-SET,FidelityList,REJECT";
      try {
        await go("rules");
        const before = (await api("GET", "/v1/rules")).rules.map((r) => r.line);
        await page.locator("[data-manage-rulelists]").click();
        const manager = page.getByRole("dialog", { name: "Manage rule sources", exact: true });
        await manager.getByRole("button", { name: "Subscribe to a rule list", exact: true }).click();
        await manager.getByRole("textbox", { name: "Rule list URL", exact: true }).fill(`http://127.0.0.1:${port}/list`);
        await manager.getByRole("textbox", { name: "Name (optional)", exact: true }).fill("FidelityList");
        await manager.locator("form").getByRole("button", { name: "Subscribe to a rule list", exact: true }).click();
        await manager.getByRole("button", { name: "Unsubscribe FidelityList", exact: true }).waitFor();
        if ((await api("GET", "/v1/rules")).rules.map((r) => r.line).join("|") !== before.join("|")) throw new Error("subscribing reordered or created routing rules");
        await api("POST", "/v1/rules/add", { rule });
        await manager.getByRole("button", { name: "Unsubscribe FidelityList", exact: true }).click();
        const confirm = page.getByRole("dialog", { name: "Unsubscribe FidelityList", exact: true });
        await confirm.getByRole("button", { name: "Unsubscribe", exact: true }).click();
        await confirm.waitFor({ state: "detached" });
        if ((await api("GET", "/v1/sites")).lists.some((l) => l.name === "FidelityList")) throw new Error("subscription remains");
        if ((await api("GET", "/v1/rules")).rules.map((r) => r.line).join("|") !== before.join("|")) throw new Error("unsubscribe did not remove only its routing rule");
      } finally {
        if ((await api("GET", "/v1/sites")).lists.some((l) => l.name === "FidelityList")) await api("POST", "/v1/rulelists/remove", { names: ["FidelityList"] });
        server.close();
      }
    });

    await step(page, problems, shots, "share a node from its card's menu and export nodes from the Lines page's More", async () => {
      await go("locations");
      const lineCard = page.locator('main [data-line="Tokyo 01"]');
      await lineCard.hover();
      await lineCard.getByRole("button", { name: "More for Tokyo 01" }).click();
      await page.getByRole("menuitem", { name: "Share Tokyo 01" }).click();
      const dlg = page.locator("[role=dialog]");
      const link = dlg.locator("textarea");
      await until(async () => (await link.inputValue()).startsWith("ss://"), "placeholder share link");
      const placeholder = await link.inputValue();
      const qr = dlg.locator("svg:has(title)");
      if (await qr.count()) throw new Error("QR code shown without secrets");
      await dlg.locator("[role=switch]").click();
      if (await qr.count()) throw new Error("QR code shown before confirming");
      await dlg.locator("button", { hasText: "Show it anyway" }).click();
      await until(async () => (await link.inputValue()) !== placeholder && (await qr.count()) === 1, "share link with secrets and QR code");
      await page.keyboard.press("Escape");
      await dlg.waitFor({ state: "detached" });
      await page.locator("main").getByRole("button", { name: "More", exact: true }).first().click();
      await page.getByRole("menuitem", { name: "Export lines…" }).click();
      await until(async () => (await dlg.locator("textarea").inputValue()).startsWith("# Secrets are placeholders"), "Clash export");
      await dlg.locator("button", { hasText: "sing-box" }).click();
      await until(async () => (await dlg.locator("textarea").inputValue()).includes('"outbounds"'), "sing-box export");
      await page.keyboard.press("Escape");
      await dlg.waitFor({ state: "detached" });
    });

    await step(page, problems, shots, "Compatibility: site route adds before MATCH and updates in place", async () => {
      const before = (await api("GET", "/v1/rules")).rules.map((r) => r.line);
      await api("POST", "/v1/sites/route", { domain: "legacy-site.test", via: "proxy" });
      let list = (await api("GET", "/v1/rules")).rules;
      const index = list.findIndex((r) => r.value === "legacy-site.test");
      if (index !== list.length - 2 || list.filter((_, i) => i !== index).map((r) => r.line).join("|") !== before.join("|")) throw new Error("legacy site add reordered rules");
      await api("POST", "/v1/sites/route", { domain: "legacy-site.test", via: "direct" });
      list = (await api("GET", "/v1/rules")).rules;
      if (list[index].value !== "legacy-site.test" || list[index].policy !== "DIRECT") throw new Error("legacy site edit moved");
      await go("rules");
      await page.locator("main tr", { hasText: "legacy-site.test" }).waitFor();
      await api("POST", "/v1/sites/route", { domain: "legacy-site.test", via: "off" });
      if ((await api("GET", "/v1/rules")).rules.map((r) => r.line).join("|") !== before.join("|")) throw new Error("legacy site removal changed existing rules");
    });

    await step(page, problems, shots, "Clash config: the import dialog previews what comes in and what it replaces", async () => {
      await go("locations");
      await openImport();
      const dlg = page.locator("[role=dialog]");
      await dlg.locator("textarea").fill(`proxies:
  - {name: Smoke SS, type: ss, server: 127.0.0.1, port: 9, cipher: aes-128-gcm, password: ui-smoke}
proxy-groups:
  - {name: Smoke, type: select, proxies: [Smoke SS, DIRECT]}
rules:
  - MATCH,Smoke
`);
      const before = (await api("GET", "/v1/groups")).map((g) => g.name).join(",");
      await dlg.getByRole("button", { name: "Preview", exact: true }).click();
      await dlg.locator("text=/Replaces your \\d+ lines?/").waitFor({ timeout: 5000 });
      await dlg.locator("text=Lines: Smoke SS").waitFor({ timeout: 3000 });
      await page.keyboard.press("Escape");
      await dlg.waitFor({ state: "detached" });
      if ((await api("GET", "/v1/groups")).map((g) => g.name).join(",") !== before) throw new Error("previewing changed the profile");
    });

    await step(page, problems, shots, "Clash config: this computer's settings are kept unless ticked", async () => {
      const saved = await api("GET", "/v1/profile?secrets=true");
      const status = await api("GET", "/v1/status");
      const settings = await api("GET", "/v1/settings");
      await go("locations");
      await openImport();
      const dlg = page.locator("[role=dialog]");
      const other = status.mode === "global" ? "direct" : "global";
      await dlg.locator("textarea").fill(`mode: ${other}
hosts: {smoke-a.test: 10.0.0.2, smoke-b.test: 10.0.0.3}
proxies:
  - {name: Smoke SS, type: ss, server: 127.0.0.1, port: 9, cipher: aes-128-gcm, password: ui-smoke}
proxy-groups:
  - {name: Smoke, type: select, proxies: [Smoke SS, DIRECT]}
rules:
  - MATCH,Smoke
`);
      await dlg.getByRole("button", { name: "Preview", exact: true }).click();
      await dlg.getByText("The config also sets these settings of this computer", { exact: true }).waitFor({ timeout: 5000 });
      const mode = dlg.getByRole("checkbox", { name: "Use the config's Mode" });
      const hosts = dlg.getByRole("checkbox", { name: "Use the config's Hosts" });
      if ((await mode.isChecked()) || (await hosts.isChecked())) throw new Error("a setting is ticked by default");
      await hosts.check();
      await dlg.getByText(/Using the config's 2 entries/).waitFor();
      await page.screenshot({ path: path.join(shots, "import-local-settings.png") });
      await dlg.getByRole("button", { name: "Import", exact: true }).click();
      await dlg.waitFor({ state: "detached" });
      const after = await api("GET", "/v1/settings");
      if ((await api("GET", "/v1/status")).mode !== status.mode) throw new Error("import changed the mode without asking");
      if (after.test_url !== settings.test_url) throw new Error("import changed the test URL");
      if (!after.dns_hosts?.["smoke-a.test"]) throw new Error("ticked hosts were not taken from the config");
      const now = await api("GET", "/v1/profile");
      await api("PUT", "/v1/profile", { revision: now.revision, yaml: saved.yaml });
    });

    await step(page, problems, shots, "enhanced mode where the helper is not running: clear hint, switch stays off, page responsive", async () => {
      await go("settings");
      await settingsTab(page, "connection");
      const status = await api("GET", "/v1/status");
      const sw = page.locator("button[role=switch][aria-label='Enhanced mode']").first();
      await sw.waitFor();
      if (!status.helper) {
        // No Linker Helper on this system: the switch is disabled and says why.
        if (await sw.isEnabled()) throw new Error("switch enabled although the helper is not available");
        await page.locator("text=Not available on this system yet").first().waitFor({ timeout: 3000 });
      } else if (status.helper_setup && status.helper !== "ready") {
        // This Linker cannot install the helper (the CLI daemon, Linux): the
        // page says up front which command starts it, and the switch cannot
        // turn on (so no "preflight" or install error appears).
        if (await sw.isEnabled()) throw new Error("switch can be turned on although the helper must be started by hand");
        const cmd = page.locator("main code", { hasText: status.helper_setup.command });
        await cmd.first().waitFor({ timeout: 3000 });
        if (/installed when you turn this on/.test(await page.locator("main").innerText())) throw new Error("still promises to install the helper");
        log.checks.push({ name: "enhanced mode on this system", command: status.helper_setup.command, mode: status.helper_setup.mode });
        await go("home");
        await page.locator("main button", { hasText: "Start the Linker Helper first" }).first().waitFor({ timeout: 3000 });
      } else {
        // The helper cannot be installed here: turning it on must fail with
        // a message and leave the switch off, without hanging.
        await sw.click();
        const plan = page.locator("[role=dialog] button", { hasText: "Continue" });
        if (await plan.isVisible().catch(() => false)) await plan.click();
        // Error toasts: the preflight check may say it could not run first;
        // the refusal itself must follow and say why.
        const texts = async () => (await page.locator(".border-bad").allInnerTexts()).map((t) => t.replace(/\s+/g, " ").trim());
        const refusal = /not available|not supported|unsupported|cannot install|helper/i;
        let seen = [];
        try {
          await until(async () => (seen = await texts()).some((t) => refusal.test(t)), "a message saying enhanced mode is unavailable", 15000);
        } catch {
          throw new Error(`no clear message; error toasts: ${JSON.stringify(seen)}`);
        }
        log.checks.push({ name: "enhanced mode messages on Linux", texts: seen });
        await until(async () => (await sw.getAttribute("aria-checked")) === "false" && (await sw.isEnabled()), "the switch to settle off", 15000);
        if ((await api("GET", "/v1/status")).tun) throw new Error("status says tun is on");
        // The refused POST /v1/tun is expected (501 and its console line).
        const rest = problems.filter((p) => !/\/v1\/tun\b|status of 501/.test(p));
        problems.length = 0;
        problems.push(...rest);
      }
      await go("home");
    });
    await step(page, problems, shots, "Settings reopens the getting started guide; Skip leaves it", async () => {
      await go("settings");
      await page.getByRole("button", { name: "Open guide", exact: true }).click();
      await page.getByRole("heading", { name: "Get started in three steps" }).waitFor();
      // Lines exist already, so the guide starts at picking one.
      await page.locator('li[aria-current="step"]', { hasText: "Pick a line" }).waitFor();
      await page.screenshot({ path: path.join(shots, "onboarding-reopened.png") });
      // The test lines point at closed ports: each says why it failed.
      await page.getByRole("button", { name: "Test speed", exact: true }).click();
      await until(async () => (await page.locator("[data-line-failure]").count()) > 0, "a failed line says why");
      const why = await page.locator("[data-line-failure]").first().innerText();
      if (!/refused/i.test(why) || /127\.0\.0\.1/.test(why)) throw new Error(`the reason reads: ${why}`);
      await page.screenshot({ path: path.join(shots, "onboarding-failed.png") });
      await page.getByRole("button", { name: "Skip", exact: true }).click();
      await page.getByRole("heading", { name: "Get started in three steps" }).waitFor({ state: "detached" });
      await go("home");
      if (await page.getByRole("heading", { name: "Get started in three steps" }).count()) throw new Error("the guide came back after Skip");
    });
    await step(page, problems, shots, "first run: the guide recommends migrating, imports, and moves on to picking a line", async () => {
      const status = await api("GET", "/v1/status");
      const profile = await api("GET", "/v1/profile");
      await api("PUT", "/v1/profile", { revision: profile.revision, yaml: `mode: rule\nlisten: ${status.listen}\ngroups: [{name: Proxy, type: select, proxies: [DIRECT]}]\nrules: ["MATCH,Proxy"]\n` });
      // A person who never saw the guide and has no lines gets it.
      await page.evaluate(() => localStorage.removeItem("linker.onboarding"));
      await go("home");
      await page.getByRole("heading", { name: "Get started in three steps" }).waitFor();
      const first = page.locator("main section button").first();
      await first.getByText("Recommended", { exact: true }).waitFor();
      if (!/^Move over from /.test((await first.innerText()).trim())) throw new Error(`the first choice is not migration: ${await first.innerText()}`);
      await page.screenshot({ path: path.join(shots, "onboarding-import.png") });
      await first.click();
      const dialog = page.getByRole("dialog");
      await dialog.getByText("Migration fixture", { exact: true }).waitFor();
      await dialog.getByRole("button", { name: "Preview", exact: true }).click();
      await dialog.getByText("1 line · 1 group · 1 rule", { exact: true }).waitFor();
      await dialog.getByRole("button", { name: "Import", exact: true }).click();
      await dialog.waitFor({ state: "detached" });
      if ((await api("GET", "/v1/status")).nodes !== 1) throw new Error("migration did not import the detected node");
      const backups = (await api("GET", "/v1/profile/backups")).backups;
      if (!backups.some(point => point.reason === "before Clash import")) throw new Error("migration did not save its recovery point");
      await page.locator('li[aria-current="step"]', { hasText: "Pick a line" }).waitFor();
      await page.getByRole("button", { name: "Skip", exact: true }).click();
      await page.getByRole("heading", { name: "Get started in three steps" }).waitFor({ state: "detached" });
    });
  } finally {
    await ctx.close();
  }
}

// languageAndKeys: every page in Chinese shows no English sentences and in
// English no Chinese (names, addresses and code excepted); dialogs take focus,
// keep Tab inside, close on Esc and give focus back, and Enter in a field
// presses the dialog's main button.
// SIMPLIFIED: characters only Simplified Chinese writes; Traditional pages
// must not show them (the same list the Go tests use).
const SIMPLIFIED = fs
  .readFileSync(path.join(__dirname, "..", "..", "internal", "i18n", "simplified.txt"), "utf8")
  .split("\n")
  .filter((l) => !l.startsWith("#"))
  .join("");
// The language picker names each language in its own words.
const LANG_NAMES = ["English", "中文", "简体中文", "繁體中文"];

// ruleSets: the Rules page's rule sets card with a list served locally
// whose address carries tokens in its path and query. The card shows the
// host only, no token anywhere on the page or in the API; the list's first
// copy asks before the core restarts, then shows its rule.
async function ruleSets(browser, base, api, shots) {
  const TOKENS = ["smk7tok3nPath42", "smk8tok3nQuery77"];
  let ready = false;
  const lists = http.createServer((req, res) => {
    if (!ready || !req.url.startsWith(`/sub/${TOKENS[0]}/list.txt`)) {
      res.writeHead(404);
      res.end("not yet");
      return;
    }
    res.writeHead(200, { "Content-Type": "text/plain" });
    res.end("DOMAIN-SUFFIX,smoke-ads.test\n");
  });
  const port = await listen(lists);
  const saved = await api("GET", "/v1/profile?secrets=true");
  const { ctx, page, problems } = await newPage(browser, base, "light", 1100, () => "rule sets");
  const leaks = async () => {
    const seen = (await page.content()) + JSON.stringify(await api("GET", "/v1/rulesets"));
    const found = TOKENS.filter((x) => seen.includes(x));
    if (found.length) throw new Error(`token text shown: ${found.length} of ${TOKENS.length}`);
  };
  try {
    const url = `http://127.0.0.1:${port}/sub/${TOKENS[0]}/list.txt?key=${TOKENS[1]}`;
    const card = page.getByRole("region", { name: "Rule sets and Geo data" });

    await step(page, problems, shots, "rule sets: a list not downloaded yet, its host only", async () => {
      // The rule goes first, indented like the rules already there.
      const yaml = `${saved.yaml.replace(/^rules:\n( *)- /m, (_, ind) => `rules:\n${ind}- RULE-SET,SmokeList,REJECT\n${ind}- `)}rule_sets:\n  - {name: SmokeList, url: "${url}", format: list}\n`;
      if (/^rule_sets:/m.test(saved.yaml)) throw new Error("the profile already has rule_sets");
      await api("PUT", "/v1/profile", { yaml, revision: saved.revision });
      await page.evaluate(() => (location.hash = "rules"));
      await page.reload();
      await page.waitForSelector("main h1");
      await page.locator("[data-manage-rulelists]").click();
      await card.getByText("SmokeList", { exact: true }).waitFor({ timeout: 8000 });
      await card.getByText(`127.0.0.1:${port}`).waitFor({ timeout: 5000 });
      await card.getByText("Not downloaded yet", { exact: false }).first().waitFor({ timeout: 5000 });
      // The start fetched it at once and failed: the card says so, with a retry.
      const banner = card.getByTestId("rule-data");
      await banner.getByText("Could not download SmokeList yet", { exact: false }).waitFor({ timeout: 10000 });
      await banner.getByRole("button", { name: "Try now" }).waitFor({ timeout: 2000 });
      await leaks();
      for (const theme of THEMES)
        for (const width of WIDTHS) {
          const p2 = await newPage(browser, base, theme, width, () => `rule sets ${theme} ${width}`);
          try {
            await p2.page.evaluate(() => (location.hash = "rules"));
            await p2.page.reload();
            await p2.page.locator("[data-manage-rulelists]").click();
            const c2 = p2.page.getByRole("region", { name: "Rule sets and Geo data" });
            await c2.getByTestId("rule-data").waitFor({ timeout: 8000 });
            await c2.screenshot({ path: path.join(shots, `rulesets-pending-${theme}-${width}.png`) });
            if (p2.problems.length) throw new Error(`${theme} ${width}: ${p2.problems.join("; ")}`);
          } finally {
            await p2.ctx.close();
          }
        }
    });

    await step(page, problems, shots, "rule sets: a first copy asks before restarting the core", async () => {
      ready = true;
      await card.getByRole("button", { name: "Update SmokeList" }).click();
      const dlg = page.getByRole("dialog").last();
      await dlg.waitFor({ timeout: 8000 });
      if (!(await dlg.innerText()).includes("SmokeList")) throw new Error("the dialog does not name the list");
      await page.screenshot({ path: path.join(shots, "rulesets-confirm.png") });
      await dlg.getByRole("button", { name: "Update and restart" }).click();
      await until(async () => (await card.innerText()).includes("1 rule") && !(await card.innerText()).includes("Not downloaded"), "the list's first copy", 15000);
      const r = (await api("GET", "/v1/rulesets")).rule_sets.find((x) => x.name === "SmokeList");
      if (r?.loaded !== "local") throw new Error(`loaded = ${r?.loaded}`);
      await until(async () => (await card.getByTestId("rule-data").count()) === 0, "the missing-data note to go", 8000);
      await leaks();
      await card.screenshot({ path: path.join(shots, "rulesets-card.png") });
    });

    await step(page, problems, shots, "rule sets: a Helper too old to load changes in place is said, with the way to its update", async () => {
      // Simulated: the smoke daemon has no helper.
      const HINT = "An update replaces them in place: open connections stay.";
      const open = async (p, outdated, stale) => {
        const patch = (more) => async (r) => {
          const res = await r.fetch();
          return r.fulfill({ response: res, json: { ...(await res.json()), ...more } });
        };
        await p.unrouteAll({ behavior: "wait" });
        await p.route("**/v1/rulesets", patch(outdated ? { helper_outdated: true } : {}));
        await p.route("**/v1/status", patch(stale ? { tun: true, helper: "ready", helper_stale: true } : {}));
        await p.evaluate(() => (location.hash = "rules"));
        await p.reload();
        await p.locator("[data-manage-rulelists]").click();
        const c = p.getByRole("region", { name: "Rule sets and Geo data" });
        await c.getByText("SmokeList", { exact: true }).waitFor({ timeout: 8000 });
        if (!(await c.innerText()).includes(HINT)) throw new Error("the card does not say that updates are in place");
        return { c, note: c.getByTestId("rs-helper-outdated") };
      };
      for (const [outdated, stale] of [[false, false], [false, true], [true, false]]) {
        const { note } = await open(page, outdated, stale);
        await page.waitForTimeout(300);
        if (await note.count()) throw new Error(`the note shows with helper_outdated ${outdated}, helper_stale ${stale}`);
      }
      const { note } = await open(page, true, true);
      await note.waitFor({ timeout: 5000 });
      await note.click();
      await page.locator("[data-testid=helper-stale]").waitFor({ timeout: 8000 });
      await page.unrouteAll({ behavior: "wait" });
      for (const theme of THEMES)
        for (const width of WIDTHS) {
          const p2 = await newPage(browser, base, theme, width, () => `rule sets, outdated Helper ${theme} ${width}`);
          try {
            const o = await open(p2.page, true, true);
            await o.note.waitFor({ timeout: 5000 });
            await o.c.screenshot({ path: path.join(shots, `rulesets-helper-outdated-${theme}-${width}.png`) });
            const wide = await overflow(p2.page);
            if (wide.length) throw new Error(`${theme} ${width}: scrolls sideways: ${wide.join("; ")}`);
            await p2.page.unrouteAll({ behavior: "wait" });
            if (p2.problems.length) throw new Error(`${theme} ${width}: ${p2.problems.join("; ")}`);
          } finally {
            await p2.ctx.close();
          }
        }
    });
  } finally {
    await ctx.close();
    const now = await api("GET", "/v1/profile?secrets=true").catch(() => undefined);
    if (now) await api("PUT", "/v1/profile", { yaml: saved.yaml, revision: now.revision }).catch(() => {});
    lists.close();
  }
}

// fakeModel is an OpenAI-compatible model service on a local port for the
// assistant checks: asked something, it looks where the site goes
// (explain_route), proposes a rule (add_rule), then says to apply the card.
async function fakeModel() {
  const server = http.createServer((req, res) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      let msgs = [];
      try {
        msgs = JSON.parse(body).messages || [];
      } catch {
        // an empty request is answered like a first one
      }
      const last = msgs[msgs.length - 1] || {};
      res.writeHead(200, { "Content-Type": "text/event-stream" });
      const send = (v) => res.write(`data: ${JSON.stringify(v)}\n\n`);
      const call = (name, args) =>
        send({ choices: [{ index: 0, delta: { tool_calls: [{ index: 0, id: `call_${Date.now()}`, type: "function", function: { name, arguments: JSON.stringify(args) } }] } }] });
      if (last.role === "user") {
        send({ choices: [{ index: 0, delta: { content: "Let me check where it goes." } }] });
        call("explain_route", { host: "assist-smoke.example" });
      } else if (last.role === "tool" && String(last.content).includes('"proposal"')) {
        send({ choices: [{ index: 0, delta: { content: "**Checked.** Apply the card to send `assist-smoke.example` direct:\n\n- it adds one rule\n- Undo puts it back" } }] });
      } else {
        call("add_rule", { rule: "DOMAIN-SUFFIX,assist-smoke.example,DIRECT" });
      }
      send({ choices: [{ index: 0, delta: {}, finish_reason: "stop" }] });
      send({ choices: [], usage: { prompt_tokens: 1200, completion_tokens: 40 } });
      res.end("data: [DONE]\n\n");
    });
  });
  const port = await listen(server);
  return { server, base: `http://127.0.0.1:${port}/v1` };
}

// assistantChecks: the AI assistant page against a local stand-in model.
// The setup card first; then, in light and dark at both widths, a question
// gives tool steps, a reply and a proposal card that changes nothing until
// applied; once: apply, Undo, and the history.
// FAKE_CLAUDE answers like `claude -p --output-format stream-json` and
// keeps its arguments, so the check can see Claude Code's own tools denied.
const FAKE_CLAUDE = `#!/usr/bin/env node
const fs = require("fs");
fs.writeFileSync(ARGS_FILE, JSON.stringify(process.argv.slice(2)));
let input = "";
process.stdin.on("data", (d) => (input += d));
process.stdin.on("end", () => {
  const line = (v) => process.stdout.write(JSON.stringify(v) + "\\n");
  line({ type: "system", subtype: "init", session_id: "smoke-session" });
  line({ type: "assistant", session_id: "smoke-session", message: { content: [{ type: "text", text: "Claude Code here: your rules look fine." }] } });
  line({ type: "result", subtype: "success", is_error: false, result: "done", session_id: "smoke-session", total_cost_usd: 0.01 });
});
`;

async function assistantChecks(browser, base, api, shots) {
  if (WEB) {
    const { ctx, page, problems } = await newPage(browser, base, "light", 1100, () => "assistant-web");
    await step(page, problems, shots, "AI assistant on the LAN web page: off until the router allows it", async () => {
      await page.evaluate(() => (location.hash = "agents"));
      await page.reload();
      await page.getByText("The assistant is off on this web page").waitFor();
      await page.getByText("linker assistant set --lan-web").waitFor();
    });
    await ctx.close();
    return;
  }
  const model = await fakeModel();
  const rules = async () => JSON.stringify(await api("GET", "/v1/rules"));
  try {
    for (const theme of THEMES)
      for (const width of WIDTHS) {
        const first = theme === THEMES[0] && width === WIDTHS[0];
        const { ctx, page, problems } = await newPage(browser, base, theme, width, () => `assistant-${theme}-${width}`);
        try {
          if (width === WIDTHS[0])
            await step(page, problems, shots, `AI assistant: the setup card until a model is set; then the chat (${theme})`, async () => {
              await api("DELETE", "/v1/assistant/conversations/all");
              await api("PATCH", "/v1/assistant", { provider: "anthropic", model: "" });
              await page.evaluate(() => (location.hash = "agents"));
              await page.reload();
              await page.getByText("Set up the assistant").waitFor();
              await page.screenshot({ path: path.join(shots, `assistant-setup-${theme}-${width}.png`) });
              await api("PATCH", "/v1/assistant", { provider: "openai", base_url: model.base, model: "smoke-model" });
              const st = await api("GET", "/v1/assistant");
              if (!st.ready || st.key_set) throw new Error(`not ready: ${JSON.stringify(st)}`);
            });
          await step(page, problems, shots, `AI assistant: a question gives steps, a reply and a proposal that changes nothing yet (${theme}, ${width})`, async () => {
            await api("DELETE", "/v1/assistant/conversations/all");
            await page.evaluate(() => localStorage.removeItem("linker.assistant.conversation"));
            await page.evaluate(() => (location.hash = "agents"));
            await page.reload();
            const box = page.getByRole("textbox", { name: "Ask about your network…" });
            await box.waitFor();
            await page.getByText("What can I help with?").waitFor();
            await box.fill("Send assist-smoke.example direct, my key is sk-test-0123456789abcdefABCDEF");
            await box.press("Enter");
            const card = page.locator("[data-proposal]");
            await card.waitFor({ timeout: 15000 });
            await page.getByText("Apply the card to send").waitFor();
            await page.getByText("1 link or key kept on this computer").waitFor();
            if (!(await card.textContent()).includes("assist-smoke.example")) throw new Error("the card does not show the rule");
            if ((await rules()).includes("assist-smoke.example")) throw new Error("the proposal changed the rules before it was applied");
            const pending = await card.locator(".font-semibold").first().textContent();
            if (!/^Add a rule (at the top|as rule \d+)/.test(pending)) throw new Error(`the pending card reads "${pending}", not what Apply will do`);
            const o = await overflow(page);
            if (o.length) throw new Error(`sideways scroll: ${o.join(", ")}`);
            await page.screenshot({ path: path.join(shots, `assistant-proposal-${theme}-${width}.png`) });
          });
          if (first)
            await step(page, problems, shots, "AI assistant: apply the card, Undo it; the history lists the chat", async () => {
              const card = page.locator("[data-proposal]");
              await card.getByRole("button", { name: "Apply", exact: true }).click();
              await card.getByText("Applied").waitFor();
              await card.getByText(/^Rule added/).waitFor();
              await until(async () => (await rules()).includes("DOMAIN-SUFFIX,assist-smoke.example,DIRECT"), "rule applied");
              await page.screenshot({ path: path.join(shots, `assistant-applied-${theme}-${width}.png`) });
              // Undo restores the recovery point saved before the change. A
              // restore is checked as a whole, and earlier checks leave state
              // it refuses (a saved choice a group no longer has): then Undo
              // says why it can't, which counts too.
              const seen = [];
              page.on("response", (r) => r.url().includes("/v1/profile/restore") && seen.push(`${r.status()} ${new URL(r.url()).pathname}`));
              await card.getByRole("button", { name: "Undo" }).click();
              const undone = await until(async () => {
                if (!(await rules()).includes("assist-smoke.example")) return "undone";
                const why = await page.locator(".border-bad").allTextContents().catch(() => []);
                return why.find((x) => x.trim() !== "");
              }, "Undo removes the rule or says why it can't", 60000).catch((e) => {
                throw new Error(`${e.message} (restore requests: ${seen.join(", ") || "none"})`);
              });
              if (undone !== "undone") await api("POST", "/v1/rules/remove", { rule: "DOMAIN-SUFFIX,assist-smoke.example,DIRECT", if_exists: true });
              // Backups says what the point was saved before, in the page's
              // language; an older point, without a code, keeps its English
              // change after translated words.
              await api("POST", "/v1/profile/checkpoint", { reason: "before the assistant's change: mode set to global" });
              for (const [lang, want, old] of [
                ["en", /^Before the AI assistant's change: Add a rule (at the top|as rule \d+)/, "Before the AI assistant's change: mode set to global"],
                ["zh", /^AI 助手修改前：(在最前面添加一条规则|添加规则，作为第 \d+ 条)/, "AI 助手修改前：mode set to global"],
                ["zh-TW", /^AI 助手修改前：(在最前面新增一條規則|新增規則，作為第 \d+ 條)/, "AI 助手修改前：mode set to global"],
              ]) {
                const shot = await newPage(browser, base, "light", 1100, () => `assistant backup ${lang}`);
                try {
                  await shot.page.addInitScript((l) => localStorage.setItem("linker.lang", l), lang); // the last one added wins
                  await shot.page.evaluate(() => (location.hash = "backups"));
                  await shot.page.reload();
                  await shot.page.locator("main p", { hasText: old }).first().waitFor({ timeout: 10000 });
                  await shot.page.locator("main p", { hasText: want }).first().waitFor({ timeout: 10000 });
                  await shot.page.screenshot({ path: path.join(shots, `backups-assistant-reason-${lang}.png`) });
                } finally {
                  await shot.ctx.close();
                }
              }
              await page.getByRole("button", { name: "History" }).click();
              const dialog = page.getByRole("dialog");
              await dialog.getByText("Send assist-smoke.example direct").waitFor();
              if ((await dialog.textContent()).includes("0123456789abcdef")) throw new Error("the history shows the pasted key");
              await page.keyboard.press("Escape");
              await page.getByRole("button", { name: "Assistant settings" }).first().click();
              await page.getByText("Set up the assistant").waitFor();
              await page.getByRole("button", { name: "Cancel" }).click();
              await page.getByRole("textbox", { name: "Ask about your network…" }).waitFor();
            });
        } finally {
          await ctx.close();
        }
      }
    if (process.platform !== "win32") {
      const { ctx, page, problems } = await newPage(browser, base, "light", 1100, () => "assistant-claude-code");
      try {
        await step(page, problems, shots, "AI assistant: hand chats to Claude Code found on this computer", async () => {
          await api("DELETE", "/v1/assistant/conversations/all");
          const st = await api("GET", "/v1/assistant");
          if (!st.delegates?.some((d) => d.kind === "claude-code")) throw new Error(`Claude Code not found: ${JSON.stringify(st.delegates ?? [])}`);
          await page.evaluate(() => (location.hash = "agents"));
          await page.reload();
          await page.getByRole("button", { name: "Assistant settings" }).first().click();
          await page.getByText("Set up the assistant").waitFor();
          await page.getByRole("button", { name: "Claude Code", exact: true }).click();
          await page.getByText("Linker needs no key").waitFor();
          await page.getByText(/^Found at .*fake-bin/).waitFor();
          if (await page.getByText("API key", { exact: true }).isVisible()) throw new Error("Claude Code asks for a key");
          await page.waitForTimeout(400); // the segmented control's transition
          await page.screenshot({ path: path.join(shots, "assistant-claude-code-setup.png") });
          await page.getByRole("button", { name: "Save", exact: true }).click();
          const box = page.getByRole("textbox", { name: "Ask about your network…" });
          await box.waitFor();
          await page.getByText("Claude Code · Claude Code's default").waitFor();
          await box.fill("Are my rules fine?");
          await box.press("Enter");
          await page.getByText("Claude Code here: your rules look fine.").waitFor({ timeout: 15000 });
          const args = JSON.parse(fs.readFileSync(path.join(OUT, "fake-claude-args.json"), "utf8"));
          for (const want of ["--disallowedTools", "Bash", "--permission-mode", "dontAsk", "mcp__linker"]) {
            if (!args.includes(want)) throw new Error(`Claude Code started without ${want}: ${args.join(" ")}`);
          }
        });
      } finally {
        await ctx.close();
      }
      // The same card in dark, for a look (no further checks).
      const dark = await newPage(browser, base, "dark", 1100, () => "assistant-claude-code-dark");
      try {
        await step(dark.page, dark.problems, shots, "AI assistant: the Claude Code setup card (dark)", async () => {
          await dark.page.evaluate(() => (location.hash = "agents"));
          await dark.page.reload();
          await dark.page.getByRole("button", { name: "Assistant settings" }).first().click();
          await dark.page.getByText("Linker needs no key").waitFor();
          await dark.page.waitForTimeout(400);
          await dark.page.screenshot({ path: path.join(shots, "assistant-claude-code-setup-dark.png") });
        });
      } finally {
        await dark.ctx.close();
      }
    }
  } finally {
    await api("DELETE", "/v1/assistant/conversations/all").catch(() => {});
    await api("PATCH", "/v1/assistant", { provider: "anthropic", model: "", base_url: "" }).catch(() => {});
    model.server.close();
  }
}

// desktopGateway: gateway mode on the Devices page. Turned on for real it
// says enhanced mode is needed (the smoke profile has none); the working
// state, with the values a phone sets, is drawn from a stubbed /v1/lan in
// both themes and widths. Turned off again at the end.
async function desktopGateway(browser, base, api, shots) {
  const lan = await api("GET", "/v1/lan");
  if (!lan.desktop_gateway?.supported || lan.gateway?.supported) return;
  const { ctx, page, problems } = await newPage(browser, base, "light", 1100, () => "desktop-gateway");
  const card = page.locator('main [data-testid="desktop-gateway"]');
  try {
    await step(page, problems, shots, "gateway mode: off, it warns there is no password", async () => {
      await page.evaluate(() => (location.hash = "devices"));
      await page.reload();
      await card.waitFor({ timeout: 8000 });
      await card.getByText("Turn it on only on a network you trust").waitFor({ timeout: 3000 });
    });
    await step(page, problems, shots, "gateway mode: on without enhanced mode asks for it", async () => {
      await card.getByRole("button", { name: "Turn on gateway mode" }).click();
      await card.getByText("Gateway mode works through enhanced mode").waitFor({ timeout: 8000 });
      await card.getByRole("button", { name: "Turn on enhanced mode" }).waitFor({ timeout: 3000 });
      const g = (await api("GET", "/v1/lan")).desktop_gateway;
      if (!g.enabled || g.active || g.reason !== "needs_tun") throw new Error(`status ${JSON.stringify(g)}`);
    });
    await step(page, problems, shots, "gateway mode: the switch turns it off", async () => {
      await card.getByRole("switch", { name: "Gateway mode" }).click();
      await card.getByRole("button", { name: "Turn on gateway mode" }).waitFor({ timeout: 8000 });
      if ((await api("GET", "/v1/lan")).desktop_gateway.enabled) throw new Error("still on");
    });
  } finally {
    await ctx.close();
    await api("POST", "/v1/lan/gateway", { enabled: false }).catch(() => {});
  }
  const active = {
    supported: true, enabled: true, active: true, interface: "en0", dns: false, dns_error: "listen udp 192.168.1.20:53: bind: address already in use",
    addresses: [{ ip: "192.168.1.20", netmask: "255.255.255.0", prefix: 24 }, { ip: "10.0.0.5", netmask: "255.255.0.0", prefix: 16 }],
  };
  for (const theme of THEMES) for (const width of WIDTHS) {
    const { ctx, page, problems } = await newPage(browser, base, theme, width, () => "desktop-gateway-shot");
    await page.route("**/v1/lan", async (route) => {
      const res = await route.fetch();
      route.fulfill({ response: res, json: { ...(await res.json()), desktop_gateway: active } });
    });
    await step(page, problems, shots, `gateway mode: working, the values to set (${theme} ${width})`, async () => {
      await page.evaluate(() => (location.hash = "devices"));
      await page.reload();
      const c = page.locator('main [data-testid="desktop-gateway"]');
      await c.getByText("255.255.255.0").waitFor({ timeout: 8000 });
      await c.getByText("an unused address in 192.168.1.0/24").waitFor({ timeout: 3000 });
      await c.getByText("could not start on port 53").waitFor({ timeout: 3000 });
      await c.scrollIntoViewIfNeeded();
      await c.screenshot({ path: path.join(shots, `devices-gateway-${theme}-${width}.png`) });
    });
    await ctx.close();
  }
}

// listenersAndSubRules: a sub-rule table made on the Rules page, checked
// before it is saved; a listener on it made in Settings › Ports, with
// the warning for a port open to other devices without a password, and
// its password never shown.
async function listenersAndSubRules(browser, base, api, shots) {
  const PASSWORD = "smk9listenerPw31";
  const saved = await api("GET", "/v1/profile?secrets=true");
  const port = await freePort();
  const { ctx, page, problems } = await newPage(browser, base, "light", 1100, () => "listeners");
  const go = async (hash) => {
    await page.evaluate((h) => (location.hash = h), hash);
    await page.reload();
    await page.waitForSelector("main h1");
  };
  // The tables are in the Rules page's source manager, on a tab of their own.
  const openSubRules = async (pg = page) => {
    await pg.locator("[data-manage-rulelists]").click();
    await pg.locator("[data-rule-source-tabs]").getByRole("button", { name: "Sub-rule tables", exact: true }).click();
  };
  try {
    const card = page.locator("[data-sub-rules]");
    await step(page, problems, shots, "sub-rules: a new table without MATCH says it falls back, and saves", async () => {
      await go("rules");
      await openSubRules();
      await card.waitFor({ timeout: 8000 });
      await card.locator("[data-sub-rules-new]").click();
      await card.getByLabel("Name").fill("smoke-work");
      await card.locator("[data-sub-rules-text]").fill("DOMAIN-SUFFIX,corp.example.com,DIRECT\nNETWORK,udp,REJECT");
      await card.locator("[data-sub-rules-fallback]").getByText("falls back to the main rules").waitFor({ timeout: 3000 });
      await card.locator("[data-sub-rules-save]").click();
      await card.locator('[data-sub-rules-tab="smoke-work"]').waitFor({ timeout: 8000 });
      const ts = await api("GET", "/v1/sub-rules");
      const w = ts.find((x) => x.name === "smoke-work");
      if (!w || w.rules.length !== 2) throw new Error(`saved ${JSON.stringify(ts)}`);
    });
    await step(page, problems, shots, "sub-rules: a wrong line is refused before saving, and said so", async () => {
      await card.locator('[data-sub-rules-tab="smoke-work"]').click();
      await card.locator("[data-sub-rules-text]").fill("MATCH,DIRECT\nNETWORK,udp,REJECT");
      await card.locator("[data-sub-rules-save]").click();
      await card.locator("[data-sub-rules-problem]").getByText("MATCH must be the last rule").waitFor({ timeout: 5000 });
      // The refused dry run is expected (422 and its console line).
      const rest = problems.filter((p) => !/status of 422/.test(p));
      problems.length = 0;
      problems.push(...rest);
      const w = (await api("GET", "/v1/sub-rules")).find((x) => x.name === "smoke-work");
      if (w.rules[0] !== "DOMAIN-SUFFIX,corp.example.com,DIRECT") throw new Error("the wrong table was saved");
      await card.getByRole("button", { name: "Cancel" }).click();
    });
    const sec = page.locator("main [data-listeners]");
    await step(page, problems, shots, "listeners: open without a password warns; saved on the sub-rule table", async () => {
      await go("settings");
      await settingsTab(page, "ports");
      await sec.locator("[data-listener-add]").click();
      const form = sec.locator("[data-listener-form]");
      await form.getByLabel("Name").fill("smoke-lis");
      await form.getByLabel("Address").fill(`0.0.0.0:${port}`);
      await form.locator("[data-listener-form-warning]").getByText("without a password").waitFor({ timeout: 3000 });
      // Saved on this computer only: a test opens no port to the network.
      await form.getByLabel("Address").fill(`127.0.0.1:${port}`);
      if (await form.locator("[data-listener-form-warning]").count()) throw new Error("warning for a loopback address");
      await form.getByRole("radio", { name: "Sub-rule table" }).or(form.getByRole("button", { name: "Sub-rule table" })).first().click();
      await form.getByLabel("Table").selectOption("smoke-work");
      await form.getByLabel("User").fill("me");
      await form.getByLabel("Password").fill(PASSWORD);
      await form.locator("[data-listener-save]").click();
      await sec.locator('[data-listener="smoke-lis"]').waitFor({ timeout: 8000 });
      const l = (await api("GET", "/v1/listeners")).listeners.find((x) => x.name === "smoke-lis");
      if (!l || l.rules !== "smoke-work" || l.users?.[0]?.password !== "***") throw new Error(`saved ${JSON.stringify(l)}`);
      const real = (await api("GET", "/v1/listeners?secrets=true")).listeners.find((x) => x.name === "smoke-lis");
      if (real.users[0].password !== PASSWORD) throw new Error("the password was not saved");
      if ((await page.content()).includes(PASSWORD)) throw new Error("the page shows the password");
    });
    await step(page, problems, shots, "listeners: editing keeps the hidden password", async () => {
      await sec.getByRole("button", { name: "Edit smoke-lis" }).click();
      const form = sec.locator("[data-listener-form]");
      await form.getByRole("button", { name: "One policy" }).or(form.getByRole("radio", { name: "One policy" })).first().click();
      await form.locator("[data-listener-save]").click();
      await until(async () => (await api("GET", "/v1/listeners")).listeners.find((x) => x.name === "smoke-lis")?.policy, "the policy to be saved");
      const real = (await api("GET", "/v1/listeners?secrets=true")).listeners.find((x) => x.name === "smoke-lis");
      if (real.users[0].password !== PASSWORD) throw new Error("editing lost the password");
      // Backups names the point saved before it, in the page's language.
      for (const [lang, want] of [["en", "Before: Listener smoke-lis saved on"], ["zh", "修改前：已保存监听端口 smoke-lis"], ["zh-TW", "修改前：已儲存監聽連接埠 smoke-lis"]]) {
        const shot = await newPage(browser, base, "light", 1100, () => `listener backup ${lang}`);
        try {
          await shot.page.addInitScript((l) => localStorage.setItem("linker.lang", l), lang); // the last one added wins
          await shot.page.evaluate(() => (location.hash = "backups"));
          await shot.page.reload();
          await shot.page.locator("main p", { hasText: want }).first().waitFor({ timeout: 10000 });
          await shot.page.screenshot({ path: path.join(shots, `backups-listener-reason-${lang}.png`) });
        } finally {
          await shot.ctx.close();
        }
      }
    });
    await step(page, problems, shots, "listeners: a speed cap is checked, saved, shown in the row and removed when cleared", async () => {
      const listener = async () => (await api("GET", "/v1/listeners")).listeners.find((x) => x.name === "smoke-lis");
      await sec.getByRole("button", { name: "Edit smoke-lis" }).click();
      let form = sec.locator("[data-listener-form]");
      await form.locator("[data-listener-limit-down]").fill("20");
      await form.locator("[data-listener-limit-up]").fill("fast");
      await form.getByText("Use 0.1 to 100000 Mbit/s").waitFor({ timeout: 3000 });
      if (await form.locator("[data-listener-save]").isEnabled()) throw new Error("a bad cap can be saved");
      await form.locator("[data-listener-limit-up]").fill("5");
      await form.locator("[data-listener-save]").click();
      await until(async () => (await listener())?.limit?.down === 20 && (await listener())?.limit?.up === 5, "the cap to be saved");
      const cap = sec.locator('[data-listener="smoke-lis"] [data-listener-cap]');
      await cap.getByText("cap ↓20 ↑5 Mbit/s").waitFor({ timeout: 5000 });
      await sec.getByRole("button", { name: "Edit smoke-lis" }).click();
      form = sec.locator("[data-listener-form]");
      if ((await form.locator("[data-listener-limit-down]").inputValue()) !== "20") throw new Error("the form does not show the saved cap");
      await form.locator("[data-listener-limit-down]").fill("");
      await form.locator("[data-listener-limit-up]").fill("");
      await form.locator("[data-listener-save]").click();
      await until(async () => !(await listener())?.limit, "the cap to be removed");
      await until(async () => (await cap.count()) === 0, "the row to drop the cap");
      for (const theme of THEMES)
        for (const width of WIDTHS) {
          const p2 = await newPage(browser, base, theme, width, () => `listeners ${theme} ${width}`);
          try {
            await p2.page.evaluate(() => (location.hash = "settings"));
            await p2.page.reload();
            await p2.page.waitForSelector("main h1");
            await settingsTab(p2.page, "ports");
            const s2 = p2.page.locator("main [data-listeners]");
            await s2.locator('[data-listener="smoke-lis"]').waitFor({ timeout: 8000 });
            await s2.locator("[data-listener-add]").click();
            await s2.getByLabel("Address").fill("0.0.0.0:7920");
            await s2.locator("[data-listener-form-warning]").waitFor({ timeout: 3000 });
            await s2.screenshot({ path: path.join(shots, `listeners-${theme}-${width}.png`) });
            await p2.page.evaluate(() => (location.hash = "rules"));
            await p2.page.reload();
            await openSubRules(p2.page);
            const c2 = p2.page.locator("[data-sub-rules]");
            await c2.locator('[data-sub-rules-tab="smoke-work"]').click();
            await c2.locator("[data-sub-rules-fallback]").waitFor({ timeout: 5000 });
            await c2.screenshot({ path: path.join(shots, `sub-rules-${theme}-${width}.png`) });
            const wide = await overflow(p2.page);
            if (wide.length) throw new Error(`${theme} ${width}: scrolls sideways: ${wide.join(", ")}`);
            if (p2.problems.length) throw new Error(`${theme} ${width}: ${p2.problems.join("; ")}`);
          } finally {
            await p2.ctx.close();
          }
        }
    });
    await step(page, problems, shots, "sub-rules: a table a listener uses is not deleted", async () => {
      await go("settings");
      await settingsTab(page, "ports");
      await sec.getByRole("button", { name: "Edit smoke-lis" }).click();
      const form = sec.locator("[data-listener-form]");
      await form.getByRole("button", { name: "Sub-rule table" }).or(form.getByRole("radio", { name: "Sub-rule table" })).first().click();
      await form.getByLabel("Table").selectOption("smoke-work");
      await form.locator("[data-listener-save]").click();
      await until(async () => (await api("GET", "/v1/listeners")).listeners.find((x) => x.name === "smoke-lis")?.rules, "the table to be saved");
      await go("rules");
      await openSubRules();
      await card.locator('[data-sub-rules-tab="smoke-work"]').click();
      await card.getByRole("button", { name: "Delete table" }).click();
      await card.locator("[data-sub-rules-problem]").getByText("still in use").waitFor({ timeout: 5000 });
      // The refused removal is expected (422 and its console line).
      const rest = problems.filter((p) => !/status of 422/.test(p));
      problems.length = 0;
      problems.push(...rest);
      if (!(await api("GET", "/v1/sub-rules")).some((x) => x.name === "smoke-work")) throw new Error("deleted anyway");
    });
  } finally {
    await ctx.close();
    const now = await api("GET", "/v1/profile?secrets=true").catch(() => undefined);
    if (now) await api("PUT", "/v1/profile", { yaml: saved.yaml, revision: now.revision }).catch(() => {});
  }
}

// macApp answers as the macOS app does, with everything Settings can show
// there; what the page changes stays in view (nothing reaches the daemon).
async function macApp(page, view) {
  const seen = { patches: [], installs: 0 };
  await page.route("**/v1/app", (r) => r.fulfill({ json: { app: true, restart: true, hotkeys: true, ...view.app } }));
  await page.route("**/v1/app/action", (r) => r.fulfill({ status: 204, body: "" }));
  await page.route("**/v1/app/clash-links", (r) => r.fulfill({ json: { supported: true, on: false } }));
  await page.route("**/v1/app/hotkeys", async (r) => {
    if (view.slow) await sleep(view.slow);
    return r.fulfill({ json: { supported: true, ready: true, bindings: { system_proxy: "Cmd+Shift+P" }, active: { system_proxy: "Cmd+Shift+P" }, errors: {} } });
  });
  await page.route("**/v1/update", (r) => r.fulfill({ json: { current: "0.7.23", latest: "0.7.23", newer: false, can_install: true, checked_at: new Date().toISOString() } }));
  await page.route("**/v1/network", (r) => r.fulfill({ json: { known: true, network: { interface: "en0", type: "wifi", gateway: "192.0.2.1", router_mac: "00:00:5e:00:53:01" }, policies: [{ name: "Office", match: { router: ["00:00:5e:00:53:02"] }, mode: "rule" }] } }));
  await page.route("**/v1/tailscale", async (r) => {
    if (view.slow) await sleep(view.slow);
    return r.fulfill({ json: view.tailnet ?? { configured: false, running: false, profile_revision: "r1" } });
  });
  await page.route("**/v1/helper/install", async (r) => {
    seen.installs++;
    view.status = { ...view.status, helper: "ready" };
    const res = await r.fetch({ url: r.request().url().replace("/v1/helper/install", "/v1/status"), method: "GET" });
    return r.fulfill({ response: res, json: { ...(await res.json()), ...view.status, helper_setup: undefined } });
  });
  await page.route("**/v1/status", async (r) => {
    const res = await r.fetch();
    const json = await res.json();
    delete json.helper_setup;
    return r.fulfill({ response: res, json: { ...json, version: "0.7.23", helper: "ready", ...view.status, features: { ...json.features, tailscale: true, network_audit: true, ...view.features } } });
  });
  await page.route("**/v1/settings", async (r) => {
    if (r.request().method() !== "GET") {
      const patch = r.request().postDataJSON();
      seen.patches.push(patch);
      view.settings = { ...view.settings, ...patch };
      return r.fulfill({ json: { changed: true, applied: true, summary: "settings saved", summary_code: "settings.saved" } });
    }
    const res = await r.fetch();
    const app = { launch_at_login_supported: true, launch_at_login: true, launch_silently: true, lightweight_window: false, hide_dock_icon: false, menu_bar_speed: true, update_reminders: true, quick_links_trusted: ["mode"], allow_lan: true, lan_user: "home", lan_password_set: true, dns_remote_detour: "proxy", profile_revision: "r1" };
    return r.fulfill({ response: res, json: { ...(await res.json()), ...app, ...view.settings } });
  });
  return seen;
}

// Which row is in which tab, with everything shown.
const SETTINGS_ROWS = {
  general: ["version", "update-reminders", "language", "appearance", "glass", "accent", "guide"],
  desktop: ["login", "silent", "free-window", "dock", "menu-speed", "hotkeys", "clash-links", "trusted-links"],
  connection: ["enhanced", "tun-stack", "mtu", "strict-route", "ipv6", "ipv6-ula", "test-url", "networks"],
  dns: ["dns", "dns-detour", "dns-direct", "hosts", "dns-resolvers", "dns-policy", "dns-lookup", "fake-ip"],
  sharing: ["lan", "lan-password", "lan-user", "lan-password-change", "tailscale"],
  ports: ["port", "browser-port", "socks-port", "http-port", "listeners"],
  notifications: ["note-subscription", "note-enhanced", "note-update", "note-failover", "note-network", "note-temporary", "note-performance"],
};

// clipped lists texts of Settings that are cut off, and tabs on two rows.
const clipped = (page) => page.evaluate(() => {
  const out = [];
  const box = document.querySelector("main").getBoundingClientRect();
  for (const el of document.querySelectorAll("[data-settings-tab], [data-settings-panel] *")) {
    const r = el.getBoundingClientRect();
    if (!r.width || !r.height || el.closest("svg")) continue;
    const css = getComputedStyle(el);
    const text = [...el.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim());
    if (r.right > box.right + 1 || r.left < box.left - 1) out.push(`outside: ${el.textContent.slice(0, 40)}`);
    // sr-only texts are cut on purpose; a text field scrolls.
    if (text && css.position !== "absolute" && !["TEXTAREA", "SELECT", "INPUT"].includes(el.tagName) && css.overflowX !== "visible" && el.scrollWidth > el.clientWidth + 1) out.push(`cut: ${el.textContent.slice(0, 40)}`);
    if (text && ![10, 11, 12, 13, 14, 18, 24].includes(parseFloat(css.fontSize))) out.push(`${css.fontSize}: ${el.textContent.slice(0, 40)}`);
  }
  const tabs = [...document.querySelectorAll("[data-settings-tab]")];
  if (new Set(tabs.map((e) => Math.round(e.getBoundingClientRect().top))).size > 1) out.push("the tabs take two rows");
  return out;
});

// settingsTabs: Settings' tabs, with the macOS app's answers simulated.
async function settingsTabs(browser, base, api, shots) {
  const open = async (width, { theme = "dark", lang = "en", hash = "settings", ...view } = {}) => {
    const p = await newPage(browser, base, theme, width, () => `settings tabs ${lang} ${theme} ${width}`);
    p.seen = await macApp(p.page, view);
    p.view = view;
    await p.page.addInitScript((l) => {
      localStorage.setItem("linker.lang", l);
      localStorage.setItem("linker.onboarding", "done");
      // The macOS 26 app says it can show glass (glass.ts).
      const answer = () => window.dispatchEvent(new CustomEvent("linker-glass", { detail: { available: true, clear: false, held: "" } }));
      window.webkit = { messageHandlers: { external: { postMessage: (m) => String(m).startsWith("linker-glass:") && setTimeout(answer, 0) } } };
    }, lang);
    await p.page.goto(`${base}/#${hash}`);
    await p.page.reload();
    if (hash === "settings") await p.page.locator("[data-settings-tab]").first().waitFor();
    else await p.page.locator("main h1").waitFor();
    return p;
  };
  const current = (page) => page.locator("[data-settings-tab][aria-selected=true]").getAttribute("data-settings-tab");
  const rowsIn = (page) => page.evaluate(() => {
    const out = {};
    for (const panel of document.querySelectorAll("[data-settings-panel]")) out[panel.dataset.settingsPanel] = [...panel.querySelectorAll("[data-find-row]")].filter((e) => e.childNodes.length).map((e) => e.dataset.anchor);
    return out;
  });
  const same = (got, want, what) => {
    if (JSON.stringify(got) !== JSON.stringify(want)) throw new Error(`${what}: ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
  };
  // landed: the row is flashing, in the window, on its tab, and stays there.
  const landed = async (page, anchor, tab) => {
    const row = page.locator(`main [data-anchor="${anchor}"]`);
    await until(async () => (await row.getAttribute("class").catch(() => ""))?.includes("anchor-flash"), `the ${anchor} row flashing`);
    const inView = () => row.evaluate((el) => {
      const r = el.getBoundingClientRect();
      const box = el.closest("[data-settings-panel]").parentElement.getBoundingClientRect();
      return r.height > 0 && r.top >= box.top - 1 && (r.bottom <= box.bottom + 1 || r.top <= box.top + 40);
    });
    await until(inView, `the ${anchor} row in view`);
    await sleep(1600);
    if (!(await inView())) throw new Error(`the ${anchor} row moved out of view`);
    same(await current(page), tab, `tab of ${anchor}`);
  };
  // Runs like the others, on a page of its own.
  const check = async (name, width, view, fn) => {
    if (ONLY && !name.toLowerCase().includes(ONLY)) return;
    const p = await open(width, view);
    try {
      await step(p.page, p.problems, shots, name, () => fn(p));
    } finally {
      await p.ctx.close();
    }
  };

  await check("Settings tabs: every setting is there once, in its tab", 1100, {}, async ({ page }) => {
    await until(async () => (await rowsIn(page)).desktop?.includes("hotkeys") && (await rowsIn(page)).general.includes("glass"), "the rows the app adds");
    same(await rowsIn(page), SETTINGS_ROWS, "rows");
    // What the sidebar offers is not repeated here.
    for (const name of ["Manage backups", "Open audit"]) if (await page.getByRole("button", { name, exact: true, includeHidden: true }).count()) throw new Error(`${name} is still in Settings`);
    for (const name of ["Backup & restore", "Tunnel audit"]) if (!(await page.locator("aside button", { hasText: name }).count())) throw new Error(`the sidebar has no ${name}`);
    if (await page.locator("main details").count()) throw new Error("something is folded away");
    if (/advanced/i.test(await page.locator("main").evaluate((e) => e.textContent))) throw new Error("something is called Advanced");
    // Only the tabs whose changes reload the core say so.
    const notes = await page.evaluate(() => [...document.querySelectorAll("[data-settings-panel]")].filter((p) => /interrupt connections/.test(p.querySelector("[data-settings-note]")?.textContent ?? "")).map((p) => p.dataset.settingsPanel));
    same(notes, ["connection", "dns", "sharing", "ports"], "tabs that warn");
  });
  const without = (tab, ...rows) => SETTINGS_ROWS[tab].filter((r) => !rows.includes(r));
  await check("Settings tabs: Windows without administrator rights, an old build without Tailscale", 1100, { status: { helper: undefined, tun: true, tun_needs_admin: true, admin_supported: true }, features: { tailscale: false }, settings: { hide_dock_icon: undefined } }, async ({ page }) => {
    const rows = await rowsIn(page);
    same(rows.connection, ["enhanced", "preserve-tailscale", ...without("connection", "enhanced")], "connection");
    same(rows.sharing, without("sharing", "tailscale"), "sharing");
    if (rows.desktop.includes("dock")) throw new Error("the Dock icon off macOS");
    await settingsTab(page, "connection");
    await page.getByText("Windows only lets an elevated process", { exact: false }).waitFor();
  });
  await check("Settings tabs: a server's web page: account, no desktop or enhanced mode, no empty tab", 860, { app: { app: false, web: true, server: true, hotkeys: false }, status: { helper: "missing" }, settings: { launch_silently: undefined, lightweight_window: undefined, hide_dock_icon: undefined, menu_bar_speed: undefined, quick_links_trusted: undefined } }, async ({ page }) => {
    await until(async () => (await rowsIn(page)).desktop?.includes("server"), "the server's note");
    const rows = await rowsIn(page);
    same(rows.general[0], "account", "first row");
    same(rows.desktop, ["server"], "desktop");
    same(rows.connection, ["helper", "ipv6", "test-url", "networks"], "connection");
    for (const [tab, list] of Object.entries(rows)) if (!list.length) throw new Error(`${tab} is empty`);
    same(await page.locator("[data-settings-tab]").count(), Object.keys(rows).length, "tabs");
    for (const name of ["Backup & restore", "Tunnel audit"]) if (!(await page.locator("aside button", { hasText: name }).first().isVisible())) throw new Error(`the sidebar has no ${name}`);
    await page.getByRole("button", { name: "Sign out" }).waitFor();
  });

  for (const width of WIDTHS) {
    await check(`Settings tabs: links from Overview land on their row (${width})`, width, { hash: "home", slow: 900, status: { network_policy: "Office" }, settings: { home_layout: { version: 1, cards: [{ id: "connection", size: "twoThirds" }, { id: "mode", size: "third" }, { id: "overview", size: "full" }] } } }, async ({ page }) => {
      const home = async () => {
        await page.locator("aside button", { hasText: "Overview" }).first().click();
        await page.locator("main [data-status-chip]").first().waitFor();
      };
      for (const [key, tab] of [["dns", "dns"], ["ipv6", "connection"], ["lan", "sharing"]]) {
        // Afresh: the cards above (Tailscale, shortcuts) come late.
        await page.goto(`${base}/#home`);
        await page.reload();
        await page.locator(`main [data-status-chip="${key}"]`).click();
        await landed(page, key, tab);
      }
      await home();
      await page.locator("main button", { hasText: "Office" }).first().click();
      await landed(page, "networks", "connection");
    });
    await check(`Settings tabs: the update card, an update notification and Devices land on their row (${width})`, width, { hash: "home" }, async ({ page }) => {
      await page.route("**/v1/update", (r) => r.fulfill({ json: { current: "0.7.23", latest: "0.7.24", newer: true, reminders: true, can_install: false, notes: "Fixes", url: "http://127.0.0.1/", checked_at: new Date().toISOString() } }));
      await page.reload();
      // From another tab: the version is on the first.
      await page.locator("aside button", { hasText: "Settings" }).first().click();
      await settingsTab(page, "ports");
      await page.locator("[data-update-notice]").getByRole("button", { name: "How to update" }).click();
      await landed(page, "version", "general");
      await settingsTab(page, "ports");
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("linker-go", { detail: "whats-new" })));
      await page.getByRole("dialog").waitFor();
      await landed(page, "version", "general");
      await page.keyboard.press("Escape");
      await page.route(/\/v1\/lan(\?|$)/, async (r) => {
        const res = await r.fetch();
        return r.fulfill({ response: res, json: { ...(await res.json()), allow_lan: true, auth: { username: "home", password_set: false }, addresses: [{ ip: "192.0.2.20", interface: "en0" }] } });
      });
      await page.locator("aside button", { hasText: "Devices" }).first().click();
      await page.locator("[data-lan-auth-missing] button").click();
      await landed(page, "lan", "sharing");
      // linker://open?page=settings and the tray name only the page.
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("linker-go", { detail: "settings" })));
      await page.locator("[data-settings-tab]").first().waitFor();
    });
    await check(`Settings tabs: Tailscale sends to the Helper in Connection; installing it there works (${width})`, width, { status: { helper: "missing", tun: true, running: false } }, async ({ page, seen }) => {
      await settingsTab(page, "sharing");
      const card = page.locator("[data-tailscale-settings]");
      if (await card.getByRole("button", { name: "Install Helper" }).count()) throw new Error("the install button is still in the Tailscale card");
      await card.locator("[data-helper-needed] [data-helper-link]").click();
      await landed(page, "helper", "connection");
      // The dialog that is blocked by it points there too, and closes.
      await settingsTab(page, "sharing");
      await card.getByRole("button", { name: "Built-in", exact: true }).click();
      const dialog = page.getByRole("dialog");
      await dialog.getByText("Settings › Connection › Enhanced mode", { exact: false }).waitFor();
      await dialog.locator("[data-helper-link]").click();
      await dialog.waitFor({ state: "detached" });
      await landed(page, "helper", "connection");
      await page.locator("[data-helper-setup]").getByRole("button", { name: "Install Helper", exact: true }).click();
      same(seen.installs, 0, "installs before the confirmation");
      await page.getByRole("dialog").getByRole("button", { name: "Confirm installation / upgrade", exact: true }).click();
      await until(async () => seen.installs === 1 && !(await page.locator("[data-helper-setup]").count()), "the Helper installed");
    });
    await check(`Settings tabs: a Helper started by hand: Overview and Tailscale send to the enhanced mode row (${width})`, width, { hash: "home", status: { helper: "missing", helper_setup: { mode: "run", command: "sudo linker helper run" } } }, async ({ page }) => {
      await page.locator("main button", { hasText: "Start the Linker Helper first" }).first().click();
      await landed(page, "enhanced", "connection");
      if (await page.locator("[data-helper-setup]").count()) throw new Error("the command is there twice");
      await page.locator('[data-anchor="enhanced"] code', { hasText: "sudo linker helper run" }).waitFor();
      await settingsTab(page, "sharing");
      await page.locator("[data-helper-needed] [data-helper-link]").click();
      await landed(page, "enhanced", "connection");
    });
  }

  const tailnet = (n) => ({ configured: true, running: true, state: "Running", joined: true, exit_node_want: "", exit_node_from: "profile", profile_revision: "r1", config: {}, self: { id: "self", host_name: "MacBook", ips: ["100.64.0.10"], owner: "self@example.test", online: true }, peers: Array.from({ length: n }, (_, i) => ({ id: `p${i}`, host_name: `Device ${i + 1}`, ips: [`100.64.0.${20 + i}`], online: i % 2 === 0 })) });
  for (const width of WIDTHS)
    await check(`Settings tabs: Sharing has the local network first, Tailscale and its devices last (${width})`, width, { hash: "home", slow: 900, tailnet: tailnet(11) }, async ({ page }) => {
      const lan = page.locator('main [data-anchor="lan"]');
      // A link lands on its row, also with the list still loading below it.
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("linker-go", { detail: "settings" })));
      await settingsTab(page, "sharing");
      const before = await lan.boundingBox();
      await page.locator("[data-tailscale-devices] [data-tailnet-self]").waitFor();
      same(await lan.boundingBox(), before, "place of the first row");
      same((await rowsIn(page)).sharing, SETTINGS_ROWS.sharing, "order");
      same(await page.locator("[data-tailscale-devices] [data-tailnet-self], [data-tailscale-devices] [data-tailnet-peer]").count(), 5, "devices");
      await page.getByRole("button", { name: "View all 12 devices" }).waitFor();
      const found = [...(await overflow(page)), ...(await clipped(page))];
      if (found.length) throw new Error(found.join("; "));
      // A search is for settings: the card is found, its devices are not.
      await page.keyboard.press("Control+f");
      await page.locator("[data-search]").fill("tailscale");
      await page.locator("[data-tailscale-settings]").waitFor();
      if (await page.locator("[data-tailscale-devices] [data-tailnet-peer]").first().isVisible()) throw new Error("devices among the settings found");
      await page.locator("[data-search]").fill("Device 3");
      await page.locator("[data-find-none]").waitFor();
      await page.keyboard.press("Escape");
      await page.locator("[data-tailscale-devices] [data-tailnet-self]").waitFor();
    });

  // Who can use the extra ports, as the compiler opens them (loopback only,
  // to the network, to the network with the password, or not without it).
  const extraPorts = {
    en: ["Only this computer can use it while “Allow devices on your network” is off.", "Devices on your network can use it too, without a password.", "Devices on your network can use it too, with the username and password set in Sharing; this computer needs none.", "Devices on your network can't connect: the password in Sharing is missing."],
    zh: ["「允许局域网设备连接」关闭时，只有这台电脑能用。", "局域网里的设备也能用，无需密码。", "局域网里的设备也能用，但要输入「共享」里设置的用户名和密码；这台电脑不需要。", "「共享」里的密码缺失，局域网里的设备无法连接。"],
    "zh-TW": ["「允許區域網路裝置連線」關閉時，只有這台電腦能用。", "區域網路裡的裝置也能用，無需密碼。", "區域網路裡的裝置也能用，但要輸入「共享」裡設定的使用者名稱和密碼；這台電腦不需要。", "「共享」裡的密碼缺失，區域網路裡的裝置無法連線。"],
  };
  const lanCases = [{ allow_lan: false }, { lan_user: "", lan_password_set: false }, {}, { lan_password_set: false }];
  for (const [lang, texts] of Object.entries(extraPorts))
    await check(`Settings tabs: the SOCKS and HTTP ports say who can use them (${lang})`, 860, { lang }, async ({ page, view }) => {
      const says = async (i) => {
        for (const anchor of ["socks-port", "http-port"]) {
          const row = page.locator(`main [data-anchor="${anchor}"]`);
          await row.getByText(texts[i], { exact: false }).waitFor({ timeout: 5000 });
          const all = await row.textContent();
          for (const [j, other] of texts.entries()) if (j !== i && all.includes(other)) throw new Error(`${anchor} also says: ${other}`);
        }
      };
      for (const [i, settings] of lanCases.entries()) {
        view.settings = settings;
        await page.reload();
        await settingsTab(page, "ports");
        await says(i);
        const found = [...(await overflow(page)), ...(await clipped(page))];
        if (found.length) throw new Error(found.join("; "));
      }
      // Turning the password off in Sharing changes the texts at once.
      view.settings = {};
      await page.reload();
      await settingsTab(page, "ports");
      await says(2);
      await settingsTab(page, "sharing");
      await page.locator('[data-anchor="lan-password"]').getByRole("switch").click();
      await settingsTab(page, "ports");
      await says(1);
    });

  await check("Settings tabs: typed text survives another tab, a search and a link", 1100, {}, async ({ page, seen }) => {
    await settingsTab(page, "dns");
    await page.locator("[data-fake-ip-filter] textarea").fill("+.draft.example");
    await page.locator('[data-anchor="hosts"] button[aria-expanded]').click();
    await page.locator('[data-anchor="hosts"] input').first().fill("draft.lan");
    await settingsTab(page, "connection");
    await page.getByRole("button", { name: "Add this network" }).click();
    await page.locator("#np-name").fill("Draft office");
    await settingsTab(page, "ports");
    await page.locator("[data-listener-add]").click();
    await page.locator("#lis-name").fill("draft-port");
    await settingsTab(page, "desktop");
    await page.locator("#hotkey-window").fill("Cmd+Shift+L");
    await settingsTab(page, "general");
    await page.keyboard.press("Control+f");
    await page.locator("[data-search]").fill("mtu");
    await page.keyboard.press("Escape");
    same(await current(page), "general", "tab after the search");
    await settingsTab(page, "sharing");
    const want = { "[data-fake-ip-filter] textarea": "+.draft.example", '[data-anchor="hosts"] input >> nth=0': "draft.lan", "#np-name": "Draft office", "#lis-name": "draft-port", "#hotkey-window": "Cmd+Shift+L" };
    for (const [sel, value] of Object.entries(want)) same(await page.locator(sel).inputValue(), value, sel);
    same(seen.patches, [], "saved meanwhile");
    // A field that saves when it is left does so, also by choosing a tab.
    await settingsTab(page, "ports");
    await page.getByLabel("Proxy port").fill("127.0.0.1:27123");
    await settingsTab(page, "general");
    await until(async () => seen.patches.length === 1, "the port saved");
    same(seen.patches, [{ listen: "127.0.0.1:27123" }], "patches");
    // The tab is kept while the app is open, not after.
    await settingsTab(page, "dns");
    await page.locator("aside button", { hasText: "Logs" }).first().click();
    await page.locator("aside button", { hasText: "Settings" }).first().click();
    same(await current(page), "dns", "tab when back on the page");
    await page.reload();
    await page.locator("[data-settings-tab]").first().waitFor();
    same(await current(page), "general", "tab after a new start");
  });
  await check("Settings tabs: arrows, Home and End change the tab, Tab enters it, focus shows", 1100, {}, async ({ page }) => {
    const ids = Object.keys(SETTINGS_ROWS);
    await page.locator("[data-settings-tab=general]").focus();
    const focused = () => page.evaluate(() => document.activeElement?.dataset.settingsTab);
    const press = async (key, want) => {
      await page.keyboard.press(key);
      await until(async () => (await focused()) === want, `${key} to ${want}`);
      same(await current(page), want, key);
      const ring = await page.evaluate(() => getComputedStyle(document.activeElement).outlineStyle);
      if (ring !== "solid") throw new Error(`no focus ring on ${want}`);
    };
    for (const id of ids.slice(1)) await press("ArrowRight", id);
    await press("ArrowRight", "general");
    await press("End", "notifications");
    await press("ArrowLeft", "ports");
    await press("Home", "general");
    await press("ArrowRight", "desktop");
    await page.keyboard.press("Tab");
    if (!(await page.evaluate(() => !!document.activeElement.closest('[data-settings-panel="desktop"]')))) throw new Error("Tab does not enter the tab's content");
    await page.keyboard.press("Shift+Tab");
    same(await focused(), "desktop", "Shift+Tab");
    if ((await page.locator('[role=tablist][aria-label="Settings tabs"] [role=tab]').count()) !== ids.length) throw new Error("not a list of tabs");
    same(await page.locator("main [role=tabpanel]:visible").count(), 1, "panels shown");
  });
  for (const width of WIDTHS)
    for (const lang of ["en", "zh", "zh-TW"])
      for (const [state, view] of [["ready", {}], ["Helper missing", { status: { helper: "missing", tun: false } }]])
        await check(`Settings tabs: nothing cut off or scrolling sideways (${lang}, ${width}, ${state})`, width, { lang, theme: state === "ready" ? "dark" : "light", ...view }, async ({ page }) => {
          for (const id of Object.keys(SETTINGS_ROWS)) {
            await settingsTab(page, id);
            await sleep(80);
            const found = [...(await overflow(page)), ...(await clipped(page)), ...(await windowScroll(page))];
            if (found.length) throw new Error(`${id}: ${found.join("; ")}`);
            if (ALL_SHOTS) await page.screenshot({ path: path.join(shots, `settings-tab-${id}-${lang}-${width}-${slug(state)}.png`) });
          }
        });
}

async function languageAndKeys(browser, base, api, shots) {
  for (const lang of ["zh", "zh-TW", "en"]) {
    const ctx = await browser.newContext({ viewport: { width: 1100, height: 800 } });
    await ctx.addInitScript(([l]) => {
      localStorage.setItem("linker.lang", l);
      localStorage.setItem("linker.onboarding", "done");
    }, [lang]);
    const page = await ctx.newPage();
    const found = [];
    for (const id of PAGES) {
      await page.goto(`${base}/#${id}`);
      await page.reload();
      await page.waitForSelector("main h1", { timeout: 8000 }).catch(() => {});
      await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
      const hits = await page.evaluate(([lang, simplified, langNames]) => {
        const vis = (el) => { const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0 && getComputedStyle(el).visibility !== "hidden"; };
        const texts = [];
        const w = document.createTreeWalker(document.querySelector("main") || document.body, NodeFilter.SHOW_TEXT);
        let n;
        while ((n = w.nextNode())) {
          const el = n.parentElement;
          const t = n.textContent.trim();
          // Code, names and addresses are the same in every language.
          if (!t || !el || !vis(el) || el.closest("textarea, code, pre, .font-mono, input, [translate=no]")) continue;
          texts.push(t);
        }
        for (const el of document.querySelectorAll("main [aria-label], main [placeholder]")) if (vis(el)) for (const a of ["aria-label", "placeholder"]) { const v = el.getAttribute(a); if (v) texts.push(v); }
        const clean = (t) => t.replace(/https?:\/\/\S+|\S+\.\S+|\b[\w-]+:\/\/\S*/g, "");
        const own = texts.filter((t) => !langNames.includes(t));
        const english = (t) => /\b[A-Za-z]{3,}[ ,']+[a-z]{2,}[ ,']+[a-z]{2,}\b/.test(clean(t));
        if (lang === "en") return own.filter((t) => /[\u4e00-\u9fff]/.test(t));
        if (lang === "zh") return own.filter(english);
        // Traditional: no English sentences and no Simplified-only characters.
        return own.filter((t) => english(t) || [...t].some((c) => simplified.includes(c)));
      }, [lang, SIMPLIFIED, LANG_NAMES]);
      for (const h of hits) found.push(`${id}: ${h.slice(0, 80)}`);
    }
    const name =
      lang === "zh-TW"
        ? "Traditional Chinese pages show no English sentences or Simplified characters"
        : `${lang === "zh" ? "Chinese" : "English"} pages show no text in the other language`;
    if (found.length) bad(name, [...new Set(found)].slice(0, 12).join("; "));
    else ok(name);
    await ctx.close();
  }

  const { ctx, page, problems } = await newPage(browser, base, "light", 1100, () => "keyboard");
  try {
    await step(page, problems, shots, "pages this platform does not offer are hidden (tunnel audit outside macOS)", async () => {
      const features = (await api("GET", "/v1/status")).features ?? {};
      await page.goto(`${base}/#audit`);
      await page.reload();
      await page.waitForSelector("main h1");
      const entry = await page.locator("aside button", { hasText: "Tunnel audit" }).count();
      if (features.network_audit === false) {
        if (entry) throw new Error("the sidebar shows Tunnel audit where it is not offered");
        if (!(await page.locator("aside [aria-current=page]", { hasText: "Overview" }).count())) throw new Error("#audit did not go back to Overview");
      } else if (!entry) throw new Error("the sidebar hides Tunnel audit where it is offered");
    });
    await step(page, problems, shots, "Linker stops answering mid-session: the offline screen shows retries, then recovers", async () => {
      await page.goto(`${base}/#home`);
      await page.reload();
      await page.waitForSelector("main h1");
      const down = (r) => r.abort("connectionrefused");
      // In a browser (the CLI daemon): the command to start it.
      await page.route("**/v1/status", down);
      const browserTitle = page.getByText("Can't reach the Linker daemon", { exact: true });
      await browserTitle.waitFor({ timeout: 15000 });
      await page.getByText("linker daemon run", { exact: true }).waitFor();
      await page.getByText(/Waited \d+ s · try \d+/).waitFor();
      await page.screenshot({ path: path.join(shots, "offline-browser.png") });
      await page.unroute("**/v1/status", down);
      await browserTitle.waitFor({ state: "detached", timeout: 10000 });
      // In the app: no command, a reconnecting message.
      const app = (r) => r.fulfill({ json: { app: true, restart: true } });
      await page.route("**/v1/app", app);
      await page.route("**/v1/status", down);
      const appTitle = page.getByText("Linker's background isn't responding. Reconnecting…", { exact: true });
      await appTitle.waitFor({ timeout: 15000 });
      if (await page.getByText("linker daemon run", { exact: true }).count()) throw new Error("the app shows the CLI command");
      await page.screenshot({ path: path.join(shots, "offline-app.png") });
      await page.unroute("**/v1/status", down);
      await page.unroute("**/v1/app", app);
      await appTitle.waitFor({ state: "detached", timeout: 10000 });
      // The refused requests are the point of this step.
      const rest = problems.filter((p) => !/v1\/status|ERR_CONNECTION_REFUSED|Failed to load resource/.test(p));
      problems.length = 0;
      problems.push(...rest);
    });
    await step(page, problems, shots, "an outdated Linker Helper in enhanced mode: the home page asks to update it, Later hides it until the next start", async () => {
      // Simulated: the smoke daemon has no helper.
      let stale = true;
      let installs = 0;
      const status = async (r) => {
        const res = await r.fetch();
        const json = await res.json();
        if (stale) Object.assign(json, { tun: true, helper: "outdated", helper_stale: true });
        return r.fulfill({ response: res, json });
      };
      const install = async (r) => {
        installs++;
        stale = false;
        const res = await r.fetch({ url: r.request().url().replace("/v1/helper/install", "/v1/status"), method: "GET" });
        return r.fulfill({ response: res, json: await res.json() });
      };
      // Which stage failed, in the error.
      const at = (what, p) => p.catch((e) => {
        throw new Error(`${what}: ${e.message}`);
      });
      // In-app navigation (a reload would start the app again).
      const nav = (label) => page.locator("aside button", { hasText: label }).first().click();
      await page.route("**/v1/status", status);
      await page.route("**/v1/helper/install", install);
      try {
        await page.goto(`${base}/#home`);
        await page.reload();
        const banner = page.locator("[data-testid=helper-stale]");
        await at("banner on Home", banner.waitFor({ timeout: 10000 }));
        await banner.getByText("The Linker Helper is from an older version", { exact: true }).waitFor();
        await page.screenshot({ path: path.join(shots, "helper-stale-home.png") });
        // Later: gone for this session.
        await nav("Lines");
        await page.locator("main [data-sources]").waitFor();
        await nav("Overview");
        await at("banner back on Home", banner.waitFor());
        await banner.getByRole("button", { name: "Later" }).click();
        await at("banner gone after Later", banner.waitFor({ state: "detached" }));
        await nav("Lines");
        await page.locator("main [data-sources]").waitFor();
        await nav("Overview");
        await page.locator("main h1").waitFor();
        if (await banner.count()) throw new Error("the banner came back in the same session after Later");
        // The next start asks again; Update now updates and the banner goes.
        await page.reload();
        await at("banner after a restart", banner.waitFor({ timeout: 10000 }));
        await banner.getByRole("button", { name: "Update now" }).click();
        await at(`banner gone after Update now (installs ${installs})`, banner.waitFor({ state: "detached", timeout: 10000 }));
        if (installs !== 1) throw new Error(`helper install called ${installs} times`);
        await at("toast after the update", page.getByText("Linker Helper updated; this version's fixes are active now").waitFor());
      } finally {
        await page.unroute("**/v1/status", status);
        await page.unroute("**/v1/helper/install", install);
      }
    });
    await step(page, problems, shots, "the Linker Helper restarted unexpectedly: Home says Linker is reconnecting, then why it gave up", async () => {
      // Simulated: the smoke daemon has no helper.
      let rec = { state: "reconnecting", since: new Date().toISOString() };
      const status = async (r) => {
        const res = await r.fetch();
        const json = await res.json();
        Object.assign(json, { tun: true, helper: "ready", running: false });
        if (rec) json.helper_recovery = rec;
        else delete json.helper_recovery;
        return r.fulfill({ response: res, json });
      };
      await page.route("**/v1/status", status);
      try {
        await page.goto(`${base}/#home`);
        await page.reload();
        const notice = page.locator("[data-testid=helper-recovery]");
        await notice.waitFor({ timeout: 10000 });
        await notice.getByText("Reconnecting…", { exact: true }).waitFor();
        if ((await notice.getAttribute("data-state")) !== "reconnecting") throw new Error("not in the reconnecting state");
        await page.screenshot({ path: path.join(shots, "helper-recovery-reconnecting.png") });
        rec = { state: "failed", since: rec.since, tries: 5, error: "tun: permission denied" };
        await page.reload();
        await notice.getByText("Linker could not reconnect", { exact: true }).waitFor({ timeout: 10000 });
        await notice.getByText(/tun: permission denied/).waitFor();
        await page.screenshot({ path: path.join(shots, "helper-recovery-failed.png") });
        rec = null;
        await page.reload();
        await page.locator("main h1").waitFor();
        await notice.waitFor({ state: "detached", timeout: 10000 });
      } finally {
        await page.unroute("**/v1/status", status);
      }
    });
    await step(page, problems, shots, "enhanced mode saved but not elevated: a slim notice above the cards of the home page", async () => {
      // Simulated: Windows' elevated app model after an install or a start
      // at login: enhanced mode is saved (tun) but this process is not
      // elevated, so the core runs in normal mode.
      let restarts = 0;
      const status = async (r) => {
        const res = await r.fetch();
        const json = await res.json();
        Object.assign(json, { tun: true, tun_needs_admin: true, admin_supported: true, helper: "missing", capture: "tun" });
        delete json.admin;
        delete json.helper_setup;
        return r.fulfill({ response: res, json });
      };
      const restart = async (r) => {
        restarts++;
        return r.fulfill({ json: { restarting: true } });
      };
      await page.route("**/v1/status", status);
      await page.route("**/v1/app/restart-as-admin", restart);
      try {
        await page.goto(`${base}/#home`);
        await page.reload();
        const banner = page.locator("[data-testid=tun-needs-admin]");
        await banner.waitFor({ timeout: 10000 });
        await banner.getByText("Enhanced mode needs administrator rights", { exact: true }).waitFor();
        await banner.getByText("Restart as administrator once to turn it on (UAC asks).", { exact: true }).waitFor();
        const m = await banner.evaluate((el) => {
          const r = el.getBoundingClientRect();
          const lines = [...el.querySelectorAll("p")].map((p) => Math.round(p.getBoundingClientRect().height));
          const card = document.querySelector("main [data-card]");
          return { h: Math.round(r.height), lines, top: Math.round(r.top), cardTop: card ? Math.round(card.getBoundingClientRect().top) : -1 };
        });
        if (m.lines.length !== 2 || m.lines[0] > 24 || m.lines[1] > 22) throw new Error(`the notice text wraps: ${JSON.stringify(m.lines)}`);
        if (m.h > 64) throw new Error(`the notice is ${m.h}px tall; a slim notice is at most 64`);
        if (m.cardTop < 0 || m.top >= m.cardTop) throw new Error(`the notice is not above the cards: top ${m.top}, first card ${m.cardTop}`);
        // The longer why lives in the tooltip and in Settings.
        const tip = (await banner.getAttribute("title")) || "";
        if (!/elevated process create the virtual network interface/.test(tip)) throw new Error("the notice's tooltip lost the explanation");
        await page.screenshot({ path: path.join(shots, "tun-needs-admin-home.png") });
        // The one restart button asks for the UAC restart.
        await banner.getByRole("button", { name: "Restart as administrator" }).click();
        await page.getByText("Restarting Linker as administrator…").first().waitFor({ timeout: 5000 });
        if (restarts !== 1) throw new Error(`restart-as-admin called ${restarts} times, want 1`);
        await page.locator("aside button", { hasText: "Settings" }).first().click();
        await settingsTab(page, "connection");
        await page.getByText("Windows only lets an elevated process create the virtual network interface", { exact: false }).first().waitFor({ timeout: 10000 });
        await page.screenshot({ path: path.join(shots, "tun-needs-admin-settings.png") });
      } finally {
        await page.unroute("**/v1/status", status);
        await page.unroute("**/v1/app/restart-as-admin", restart);
      }
    });
    await step(page, problems, shots, "macOS 13+: the Linker Helper in the app waits for approval; Settings says where and opens System Settings", async () => {
      // Simulated: the smoke daemon has no SMAppService.
      let approves = 0;
      const status = async (r) => {
        const res = await r.fetch();
        const json = await res.json();
        Object.assign(json, { helper: "missing", helper_registration: "requires_approval" });
        return r.fulfill({ response: res, json });
      };
      const approve = async (r) => {
        const res = await r.fetch({ url: r.request().url().replace("/v1/helper/approve", "/v1/status"), method: "GET" });
        await r.fulfill({ response: res, json: await res.json() });
        approves++; // after answering: the route goes once this is seen
      };
      await page.route("**/v1/status", status);
      await page.route("**/v1/helper/approve", approve);
      try {
        await page.goto(`${base}/#settings`);
        await page.reload();
        await settingsTab(page, "connection");
        const line = page.locator('main [data-anchor="enhanced"] [data-testid=helper-approval]');
        await line.getByText("Login Items & Extensions", { exact: false }).waitFor({ timeout: 10000 });
        await line.scrollIntoViewIfNeeded();
        if (ALL_SHOTS) await page.screenshot({ path: path.join(shots, "helper-approval-settings.png") });
        await line.getByRole("button", { name: "Open System Settings" }).click();
        await until(async () => approves === 1, "the approve call");
      } finally {
        await page.unroute("**/v1/status", status);
        await page.unroute("**/v1/helper/approve", approve);
      }
    });
    await step(page, problems, shots, "linker:// links: the app asks first; allow with remember, Esc cancels, Settings revokes", async () => {
      // The desktop app's routes, simulated: the CLI daemon has none.
      let pending = { id: "smoke1", expires: new Date(Date.now() + 60000).toISOString(), action: { kind: "mode", mode: "global" } };
      const answers = [];
      const app = (r) => r.fulfill({ json: { app: true, restart: true } });
      const action = (r) => (pending ? r.fulfill({ json: pending }) : r.fulfill({ status: 204, body: "" }));
      const answer = (r) => {
        answers.push({ id: r.request().url().split("/").pop(), ...r.request().postDataJSON() });
        pending = undefined;
        return r.fulfill({ json: { done: true } });
      };
      await page.route("**/v1/app", app);
      await page.route("**/v1/app/action", action);
      await page.route("**/v1/app/action/*", answer);
      await page.route("**/v1/app/clash-links", (r) => r.fulfill({ json: { supported: false, on: false } }));
      await page.goto(`${base}/#home`);
      await page.reload();
      const dlg = page.getByRole("dialog", { name: "Allow this link?" });
      await dlg.getByText("A link from another program or web page wants to:", { exact: true }).waitFor({ timeout: 8000 });
      await dlg.getByText("Switch Linker to Global mode", { exact: true }).waitFor();
      if (await dlg.getByRole("button", { name: "Allow", exact: true }).evaluate((b) => b === document.activeElement)) throw new Error("Allow has the focus: a stray Enter would approve");
      await page.screenshot({ path: path.join(shots, "link-confirm.png") });
      await dlg.getByRole("checkbox", { name: "Don't ask again for mode changes" }).check();
      await dlg.getByRole("button", { name: "Allow", exact: true }).click();
      await dlg.waitFor({ state: "detached" });
      if (JSON.stringify(answers[0]) !== JSON.stringify({ id: "smoke1", allow: true, remember: true })) throw new Error(`answer: ${JSON.stringify(answers[0])}`);
      pending = { id: "smoke2", expires: new Date(Date.now() + 60000).toISOString(), action: { kind: "select", group: "Proxy", member: "Smoke SS" } };
      await dlg.getByText("Use Smoke SS in Proxy", { exact: true }).waitFor({ timeout: 8000 });
      await page.keyboard.press("Escape");
      await dlg.waitFor({ state: "detached" });
      if (JSON.stringify(answers[1]) !== JSON.stringify({ id: "smoke2", allow: false, remember: false })) throw new Error(`Esc: ${JSON.stringify(answers[1])}`);
      // A temporary route says where the site goes and when that ends.
      const routeEnds = new Date(Date.now() + 3600000);
      pending = { id: "smoke3", expires: new Date(Date.now() + 60000).toISOString(), action: { kind: "route", site: "chat.openai.com", via: "US", for: "1h", until: routeEnds.toISOString() } };
      await dlg.getByText(/^Send chat\.openai\.com through United States until .*\d{2}/).waitFor({ timeout: 8000 });
      await dlg.getByRole("checkbox", { name: "Don't ask again for temporary routes" }).check();
      await page.screenshot({ path: path.join(shots, "link-confirm-route.png") });
      await dlg.getByRole("button", { name: "Allow", exact: true }).click();
      await dlg.waitFor({ state: "detached" });
      if (JSON.stringify(answers[2]) !== JSON.stringify({ id: "smoke3", allow: true, remember: true })) throw new Error(`route: ${JSON.stringify(answers[2])}`);
      // A one-click subscription import: the name and the domain, a warning
      // for http, and no "don't ask again".
      pending = { id: "smoke4", expires: new Date(Date.now() + 60000).toISOString(), action: { kind: "install-config", sub_name: "Air Cloud", sub_host: "http://sub.example.com/…", insecure: true } };
      await dlg.getByText("Add the subscription \u201cAir Cloud\u201d from sub.example.com", { exact: true }).waitFor({ timeout: 8000 });
      await dlg.getByText(/is not encrypted \(http\)/).waitFor();
      if (await dlg.getByRole("checkbox").count()) throw new Error("a subscription import offers \"don't ask again\"");
      await page.screenshot({ path: path.join(shots, "link-confirm-install.png") });
      await dlg.getByRole("button", { name: "Cancel", exact: true }).click();
      await dlg.waitFor({ state: "detached" });
      if (JSON.stringify(answers[3]) !== JSON.stringify({ id: "smoke4", allow: false, remember: false })) throw new Error(`install: ${JSON.stringify(answers[3])}`);
      pending = { id: "smoke5", expires: new Date(Date.now() + 60000).toISOString(), action: { kind: "install-config", sub_name: "Air", sub_host: "https://sub.example.com/…", existing: "Air" } };
      await dlg.getByText("Update your subscription \u201cAir\u201d: you added this address already", { exact: true }).waitFor({ timeout: 8000 });
      if (await dlg.getByText(/not encrypted/).count()) throw new Error("an https import shows the http warning");
      await dlg.getByRole("button", { name: "Allow", exact: true }).click();
      await dlg.waitFor({ state: "detached" });
      if (JSON.stringify(answers[4]) !== JSON.stringify({ id: "smoke5", allow: true, remember: false })) throw new Error(`install existing: ${JSON.stringify(answers[4])}`);
      // Settings lists what runs without asking and can ask again.
      const puts = [];
      const settings = async (r) => {
        try {
          if (r.request().method() === "GET") {
            const res = await r.fetch();
            return await r.fulfill({ response: res, json: { ...(await res.json()), quick_links_trusted: ["mode"] } });
          }
          puts.push(r.request().postDataJSON());
          return await r.fulfill({ json: { applied: true, summary: "settings saved", summary_code: "settings.saved", revision: "x" } });
        } catch {
          // The reload below can cancel a request still being answered;
          // the page asks again.
        }
      };
      await page.route("**/v1/settings", settings);
      await page.goto(`${base}/#settings`);
      await page.reload();
      await settingsTab(page, "desktop");
      await page.getByText("Links that run without asking", { exact: true }).waitFor();
      await page.getByRole("button", { name: "Ask again", exact: true }).click();
      await until(async () => puts.length > 0, "the settings to be saved");
      if (JSON.stringify(puts[0].quick_links_trusted) !== "[]") throw new Error(`revoke sent ${JSON.stringify(puts[0].quick_links_trusted)}`);
      await page.unroute("**/v1/settings", settings);
      await page.unroute("**/v1/app/action/*", answer);
      await page.unroute("**/v1/app/action", action);
      await page.unroute("**/v1/app", app);
      await page.unroute("**/v1/app/clash-links");
    });
    await step(page, problems, shots, "in the app, links to other sites open in the browser and a dropped link does not replace the page", async () => {
      const opened = [];
      await page.route("**/v1/app", (r) => r.fulfill({ json: { app: true, restart: true, open: true } }));
      await page.route("**/v1/app/action", (r) => r.fulfill({ status: 204, body: "" }));
      await page.route("**/v1/app/clash-links", (r) => r.fulfill({ json: { supported: false, on: false } }));
      await page.route("**/v1/app/open", (r) => {
        opened.push(r.request().postDataJSON().url);
        return r.fulfill({ json: { opened: true } });
      });
      const asked = page.waitForResponse("**/v1/app");
      await page.goto(`${base}/#home`);
      await page.reload();
      await asked;
      await sleep(500);
      const before = page.url();
      const windows = page.context().pages().length;
      const res = await page.evaluate(() => {
        const click = (href, target) => {
          const a = document.createElement("a");
          a.href = href;
          if (target) a.target = target;
          a.textContent = "x";
          document.body.append(a);
          const went = a.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
          a.remove();
          return went;
        };
        const drop = (on) => {
          const data = new DataTransfer();
          data.setData("text/uri-list", "https://example.com/dropped");
          return on.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer: data }));
        };
        const field = document.createElement("input");
        document.body.append(field);
        const out = [click("https://example.com/blank", "_blank"), click("https://example.com/plain"), drop(document.body), drop(field), click("#home")];
        field.remove();
        return out;
      });
      // false: the page kept the click or drop from the web view.
      if (JSON.stringify(res) !== "[false,false,false,true,true]") throw new Error(`handled ${JSON.stringify(res)}`);
      await until(async () => opened.length === 2, "two links opened");
      if (opened.join() !== "https://example.com/blank,https://example.com/plain") throw new Error(`opened ${opened}`);
      if (page.url() !== before || page.context().pages().length !== windows) throw new Error(`the window went to ${page.url()}`);
      for (const p of ["open", "clash-links", "action"]) await page.unroute(`**/v1/app/${p}`);
      await page.unroute("**/v1/app");
    });
    await step(page, problems, shots, "Settings: the clash:// takeover switch (desktop app only) asks the app to turn it on", async () => {
      let state = { supported: true, on: false };
      const puts = [];
      await page.route("**/v1/app", (r) => r.fulfill({ json: { app: true, restart: true } }));
      await page.route("**/v1/app/action", (r) => r.fulfill({ status: 204, body: "" }));
      await page.route("**/v1/app/clash-links", (r) => {
        if (r.request().method() === "PUT") {
          puts.push(r.request().postDataJSON());
          state = { ...state, on: r.request().postDataJSON().on };
        }
        return r.fulfill({ json: state });
      });
      await page.goto(`${base}/#settings`);
      await page.reload();
      await settingsTab(page, "desktop");
      const sw = page.getByRole("switch", { name: "Open clash:// links" });
      await sw.waitFor({ timeout: 8000 });
      if ((await sw.getAttribute("aria-checked")) !== "false") throw new Error("the takeover starts on");
      await sw.scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(shots, "settings-clash-links.png") });
      await sw.click();
      await until(async () => (await sw.getAttribute("aria-checked")) === "true", "switch on");
      if (JSON.stringify(puts) !== JSON.stringify([{ on: true }])) throw new Error(`puts ${JSON.stringify(puts)}`);
      await page.unroute("**/v1/app/clash-links");
      await page.unroute("**/v1/app/action");
      await page.unroute("**/v1/app");
      // Outside the desktop app the row is not there (and nothing asks for it).
      await page.reload();
      await settingsTab(page, "desktop");
      await page.getByRole("switch", { name: "Open at login", exact: true }).waitFor();
      if (await page.getByRole("switch", { name: "Open clash:// links" }).count()) throw new Error("the switch shows without the app");
    });
    await step(page, problems, shots, "a server's service (linker server install): desktop-only items give way to a note", async () => {
      await page.route("**/v1/app", (r) => r.fulfill({ json: { app: false, restart: false, server: true } }));
      await page.goto(`${base}/#diagnostics`);
      await page.reload();
      await page.locator("[data-server-proxy]").waitFor({ timeout: 8000 });
      if (await page.getByRole("switch", { name: "System proxy" }).count()) throw new Error("the system proxy switch shows on a server");
      await page.locator("[data-server-proxy]").click();
      await until(async () => page.url().includes("#devices"), "Devices opened");
      await page.goto(`${base}/#settings`);
      await page.reload();
      await settingsTab(page, "desktop");
      await page.locator("[data-server-note]").waitFor({ timeout: 8000 });
      for (const name of ["Open at login", "Enhanced mode"]) {
        if (await page.getByRole("switch", { name, exact: true, includeHidden: true }).count()) throw new Error(`${name} shows on a server`);
      }
      if (await page.locator('[data-anchor="tun-stack"], [data-anchor="mtu"], [data-anchor="strict-route"], [data-anchor="ipv6-ula"]').count()) throw new Error("the TUN settings show on a server");
      await page.locator("[data-server-note]").scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(shots, "settings-server.png") });
      await page.unroute("**/v1/app");
      // Not a server: the switches are back.
      await page.reload();
      await settingsTab(page, "desktop");
      await page.getByRole("switch", { name: "Open at login" }).waitFor({ timeout: 8000 });
    });

    await step(page, problems, shots, "dialogs: focus moves in, Tab stays inside, Esc closes and gives focus back", async () => {
      await page.evaluate(() => localStorage.setItem("linker.loc.tab", "groups"));
      await page.goto(`${base}/#locations`);
      await page.reload();
      const add = page.locator("main [data-new-group]");
      await page.locator("main [data-new-group]:enabled").waitFor(); // once the groups are read
      await add.focus();
      await page.keyboard.press("Enter");
      const dlg = page.getByRole("dialog");
      await dlg.waitFor();
      if (!(await dlg.evaluate((d) => d.contains(document.activeElement)))) throw new Error("focus did not move into the dialog");
      for (let i = 0; i < 12; i++) {
        await page.keyboard.press("Tab");
        if (!(await dlg.evaluate((d) => d.contains(document.activeElement)))) throw new Error(`Tab ${i + 1} left the dialog`);
      }
      await page.keyboard.press("Shift+Tab");
      if (!(await dlg.evaluate((d) => d.contains(document.activeElement)))) throw new Error("Shift+Tab left the dialog");
      await page.keyboard.press("Escape");
      await dlg.waitFor({ state: "detached" });
      if (!(await add.evaluate((b) => b === document.activeElement))) throw new Error("focus did not return to the button that opened the dialog");
    });
    await step(page, problems, shots, "dialogs: Enter in a field presses the main button", async () => {
      await page.goto(`${base}/#subscriptions`);
      await page.reload();
      await page.locator("main [data-add-source]").click();
      await page.getByRole("menuitem", { name: "Subscription link" }).click();
      const dlg = page.getByRole("dialog");
      await dlg.waitFor();
      await dlg.locator("input").first().fill("http://127.0.0.1:9/ui-smoke-enter");
      await dlg.locator("input").nth(1).fill("Smoke Enter");
      const sent = page.waitForRequest((r) => r.url().includes("/v1/subscriptions/add") && r.method() === "POST", { timeout: 5000 });
      await page.keyboard.press("Enter");
      await sent;
      // The address is dead, so the first update fails and the dialog stays.
      await page.waitForTimeout(1500);
      if (await dlg.count()) await page.keyboard.press("Escape");
      await dlg.waitFor({ state: "detached" });
      const subs = await api("GET", "/v1/subscriptions");
      if (subs.some((x) => x.name === "Smoke Enter")) await api("POST", "/v1/subscriptions/remove", { names: ["Smoke Enter"] });
      // The dead address's failed refresh is expected.
      const rest = problems.filter((p) => !/ui-smoke-enter|status of 5\d\d|\/v1\/subscriptions\/add/.test(p));
      problems.length = 0;
      problems.push(...rest);
    });
  } finally {
    await ctx.close();
  }
}

// englishCounts checks the English dictionary without a browser: counts
// use the plural form ({n, plural, one {# line} other {# lines}}), so the
// app never says "1 lines" or "line(s)".
function englishCounts() {
  const src = fs.readFileSync(path.join(__dirname, "..", "..", "web", "src", "i18n.tsx"), "utf8");
  const enEnd = src.indexOf('"home.welcome": "欢迎使用 Linker"');
  const en = src.slice(0, src.lastIndexOf("\n};", enEnd));
  const entries = [...en.matchAll(/^\s*"([^"]+)":\s*"((?:[^"\\]|\\.)*)"/gm)].map((m) => [m[1], JSON.parse(`"${m[2]}"`)]);
  // The app's own formatter, taken from the source.
  const start = src.indexOf("export function format(");
  const body = src
    .slice(start, src.indexOf("\n}\n", start) + 3)
    .replace(/export function format\([^)]*\): string/, "function format(s, vars, lang = 'en')")
    .replace("const forms: Record<string, string> = {};", "const forms = {};");
  const format = new Function(`const dir = () => "ltr"; ${body}; return format;`)();
  const countVar = /\{(n|count|nodes|groups|rules|p|g|r|total|kept|renamed|days)\}\s+([a-z]+)\b/g;
  const found = [];
  for (const [key, value] of entries) {
    if (value.includes("(s)")) found.push(`${key}: "(s)"`);
    const plain = value.replace(/\{\w+, plural,(?:[^{}]|\{[^{}]*\})*\}/g, "");
    for (const m of plain.matchAll(countVar)) if (/s$/.test(m[2]) && !["is", "was", "has", "this", "ms"].includes(m[2])) found.push(`${key}: "{${m[1]}} ${m[2]}" without a plural form`);
    if (value.includes(", plural,")) {
      const vars = Object.fromEntries([...value.matchAll(/\{(\w+)[,}]/g)].map((m) => [m[1], 1]));
      const one = format(value, vars);
      if (/\b1 [a-z]+s\b/.test(one) && !/\b1 (is|was|has)\b/.test(one)) found.push(`${key}: "${one}" with a count of 1`);
    }
  }
  if (found.length) bad("English counts use plural forms", found.slice(0, 15).join("; "));
  else ok("English counts use plural forms");
}

// The accent colours (LNK-84), as web/src/index.css defines them: Linker
// keeps the choice, every window follows it from the status.
const ACCENTS = {
  mist: { light: "95 115 134", dark: "152 174 198" },
  sage: { light: "94 118 101", dark: "150 182 158" },
  mint: { light: "83 119 116", dark: "142 186 180" },
  clay: { light: "138 105 88", dark: "212 170 148" },
  mono: { light: "18 18 20", dark: "236 236 238" },
};

const accentVar = (page) => page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--accent").trim());

// accentPage opens Settings with the given browser storage already there
// (set once, so reloads keep what the app writes).
async function accentPage(browser, base, theme, width, storage, lang = "en") {
  const ctx = await browser.newContext({ viewport: { width, height: 800 }, colorScheme: theme });
  await ctx.addInitScript(
    ([th, st, lg]) => {
      if (sessionStorage.getItem("accent-init")) return;
      sessionStorage.setItem("accent-init", "1");
      localStorage.setItem("linker.theme", th);
      localStorage.setItem("linker.lang", lg);
      localStorage.setItem("linker.onboarding", "done");
      for (const [k, v] of Object.entries(st)) localStorage.setItem(k, v);
    },
    [theme, storage, lang],
  );
  const page = await ctx.newPage();
  const problems = watch(page, () => `accent ${theme} ${width}`);
  await page.goto(`${base}/#settings`);
  await page.waitForSelector("main [data-accent-choice]");
  return { ctx, page, problems };
}

async function accentChecks(browser, base, api, shots) {
  // Migration: this browser chose clay before Linker kept the accent, and
  // Linker has none yet: the UI hands it over once.
  {
    const st = await api("GET", "/v1/status");
    if (st.accent !== "mist" || st.accent_chosen) bad("accent: none chosen at first (mist)", JSON.stringify([st.accent, st.accent_chosen]));
    else ok("accent: none chosen at first (mist)");
    const { ctx, page, problems } = await accentPage(browser, base, "light", 1100, { "linker.accent": "clay" });
    await step(page, problems, shots, "accent: this browser's earlier choice goes to Linker once", async () => {
      await until(async () => (await api("GET", "/v1/status")).accent === "clay", "Linker to have clay");
      const s = await api("GET", "/v1/settings");
      if (!s.accent_chosen) throw new Error("not chosen");
      if ((await accentVar(page)) !== ACCENTS.clay.light) throw new Error(`--accent ${await accentVar(page)}`);
      if ((await page.evaluate(() => localStorage.getItem("linker.accent.migrated"))) !== "1") throw new Error("not marked migrated");
      // Once: a different colour in this browser's storage now is only a
      // cache, and Linker's comes back.
      await page.evaluate(() => localStorage.setItem("linker.accent", "mint"));
      await page.reload();
      await page.waitForSelector("main [data-accent-choice]");
      await until(async () => (await accentVar(page)) === ACCENTS.clay.light, "clay again after reload");
      await sleep(2500);
      if ((await api("GET", "/v1/status")).accent !== "clay") throw new Error("sent again");
    });
    await ctx.close();
  }
  // Linker already has one: it wins over another browser's old choice.
  {
    await api("PATCH", "/v1/settings", { accent: "sage" });
    const { ctx, page, problems } = await accentPage(browser, base, "dark", 1100, { "linker.accent": "mint" });
    await step(page, problems, shots, "accent: Linker's choice wins over this browser's old one", async () => {
      await until(async () => (await accentVar(page)) === ACCENTS.sage.dark, "sage");
      await sleep(2500);
      if ((await api("GET", "/v1/status")).accent !== "sage") throw new Error("the browser's old choice replaced Linker's");
      if ((await page.evaluate(() => localStorage.getItem("linker.accent"))) !== "sage") throw new Error("cache not updated");
    });
    await ctx.close();
  }
  // Every accent in light and dark, chosen in Settings: the colour in
  // force, Linker's setting, and a second window following on its next
  // status poll (every 2 s).
  for (const theme of THEMES)
    for (const width of WIDTHS) {
      const { ctx, page, problems } = await accentPage(browser, base, theme, width, {});
      const other = await ctx.newPage();
      await other.goto(`${base}/#locations`);
      await other.waitForSelector("main h1");
      // Settings initially renders its local default before the first status
      // arrives. Wait for the persisted choice before testing another click:
      // clicking that initial default would otherwise be a deliberate no-op.
      const initial = (await api("GET", "/v1/status")).accent;
      await until(async () =>
        (await page.locator(`main [data-accent-choice="${initial}"]`).getAttribute("aria-checked")) === "true" &&
        (await accentVar(page)) === ACCENTS[initial][theme],
      "Settings to follow the persisted accent", 5000);
      for (const [id, want] of Object.entries(ACCENTS)) {
        await step(page, problems, shots, `accent ${id} (${theme}, ${width})`, async () => {
          await page.locator(`main [data-accent-choice="${id}"]`).click();
          await until(async () => (await accentVar(page)) === want[theme], `--accent ${want[theme]}`, 3000);
          if ((await page.locator(`main [data-accent-choice="${id}"]`).getAttribute("aria-checked")) !== "true") throw new Error("swatch not checked");
          await until(async () => (await api("GET", "/v1/status")).accent === id, "Linker to keep it", 3000);
          await until(async () => (await accentVar(other)) === want[theme], "the other window to follow", 5000);
          const sideways = [...(await overflow(page)), ...(await overflow(other))];
          if (sideways.length) throw new Error(sideways.join("; "));
          if (ALL_SHOTS) await page.screenshot({ path: path.join(shots, `accent-${id}-${theme}-${width}.png`) });
        });
      }
      await ctx.close();
    }
  // Another setting changed right after the accent, with Settings open all
  // along, sends only itself: not the accent the page loaded with, nor a
  // setting changed elsewhere meanwhile.
  {
    await api("PATCH", "/v1/settings", { accent: "mist" });
    const { ctx, page, problems } = await accentPage(browser, base, "light", 1100, {});
    await step(page, problems, shots, "accent: stays when another setting is changed right after it", async () => {
      const before = await api("GET", "/v1/settings");
      const ipv6 = page.getByRole("switch", { name: "IPv6", exact: true });
      try {
        await page.locator('main [data-accent-choice="clay"]').click();
        await until(async () => (await api("GET", "/v1/status")).accent === "clay", "Linker to have clay", 3000);
        await api("PATCH", "/v1/settings", { update_reminders: !before.update_reminders });
        await settingsTab(page, "connection");
        await ipv6.click();
        await until(async () => ((await api("GET", "/v1/settings")).ipv6 !== false) !== (before.ipv6 !== false), "IPv6 saved", 5000);
        await sleep(2500); // a status poll
        const after = await api("GET", "/v1/settings");
        if (after.accent !== "clay") throw new Error(`Linker's accent went back to ${after.accent}`);
        if (after.update_reminders === before.update_reminders) throw new Error("a setting changed elsewhere was undone");
        if ((await accentVar(page)) !== ACCENTS.clay.light) throw new Error(`--accent ${await accentVar(page)}`);
        if ((await page.locator('main [data-accent-choice="clay"]').getAttribute("aria-checked")) !== "true") throw new Error("swatch not checked");
      } finally {
        await api("PATCH", "/v1/settings", { ipv6: before.ipv6 !== false, update_reminders: before.update_reminders !== false });
      }
    });
    await ctx.close();
  }
  // With the system theme, the swatches follow a change of the system's
  // light or dark while Settings is open.
  {
    const ctx = await browser.newContext({ viewport: { width: 1100, height: 800 }, colorScheme: "light" });
    await ctx.addInitScript(() => {
      localStorage.setItem("linker.theme", "system");
      localStorage.setItem("linker.lang", "en");
      localStorage.setItem("linker.onboarding", "done");
    });
    const page = await ctx.newPage();
    const problems = watch(page, () => "accent swatches follow the system");
    await page.goto(`${base}/#settings`);
    await page.waitForSelector("main [data-accent-choice]");
    await step(page, problems, shots, "accent: swatches follow a system light/dark change", async () => {
      const swatch = () => page.locator('main [data-accent-choice="sage"]').evaluate((el) => getComputedStyle(el).backgroundColor);
      if ((await swatch()) !== "rgb(94, 118, 101)") throw new Error(`light swatch ${await swatch()}`);
      await page.emulateMedia({ colorScheme: "dark" });
      await until(async () => (await swatch()) === "rgb(150, 182, 158)", "the dark swatch", 3000);
      await page.emulateMedia({ colorScheme: "light" });
      await until(async () => (await swatch()) === "rgb(94, 118, 101)", "the light swatch again", 3000);
    });
    await ctx.close();
  }
  // A failed save puts Linker's colour back.
  {
    const { ctx, page, problems } = await accentPage(browser, base, "light", 860, {});
    await page.route("**/v1/settings", (r) => (r.request().method() === "PATCH" ? r.fulfill({ status: 400, contentType: "application/json", body: JSON.stringify({ error: "bad_request", message: "refused for the test" }) }) : r.continue()));
    const before = (await api("GET", "/v1/status")).accent;
    await step(page, problems, shots, "accent: a failed save shows Linker's colour again", async () => {
      problems.push = () => 0; // the refused request is expected here
      await page.locator('main [data-accent-choice="clay"]').click();
      await until(async () => (await accentVar(page)) === ACCENTS[before].light, `back to ${before}`, 3000);
      if ((await page.locator(`main [data-accent-choice="${before}"]`).getAttribute("aria-checked")) !== "true") throw new Error("swatch not back");
    });
    await ctx.close();
  }
  // The new hint in three languages.
  const hints = { en: "Linker keeps it, so its web page uses it too.", zh: "由 Linker 保存，它的网页也用同一个。", "zh-TW": "由 Linker 保存，它的網頁也用同一個。" };
  for (const [lang, text] of Object.entries(hints)) {
    const { ctx, page, problems } = await accentPage(browser, base, "light", 860, {}, lang);
    await step(page, problems, shots, `accent hint in ${lang}`, async () => {
      await page.getByText(text).waitFor({ timeout: 4000 });
      const sideways = await overflow(page);
      if (sideways.length) throw new Error(sideways.join("; "));
    });
    await ctx.close();
  }
  await api("PATCH", "/v1/settings", { accent: "mist" });
}

// routeSite adds ui-smoke.test on the Sites page with the page's own form.
async function routeSite(page) {
  const input = page.locator("main input[placeholder*='.']").first();
  await input.waitFor();
  await input.fill("ui-smoke.test");
  await input.press("Enter");
}

main().catch((e) => {
  console.error(e);
  process.exit(2);
});
