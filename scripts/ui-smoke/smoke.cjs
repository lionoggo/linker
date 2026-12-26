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

function freePort() {
  return new Promise((resolve, reject) => {
    const s = net.createServer();
    s.unref();
    s.on("error", reject);
    s.listen(0, "127.0.0.1", () => {
      const { port } = s.address();
      s.close(() => resolve(port));
    });
  });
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
  const daemonArgs = ["--home", home, "daemon", "run", "--addr", `127.0.0.1:${apiPort}`];
  if (DNS_ONLY) daemonArgs.push("--helper-label", `dev.linker.helper.ui-dns-${process.pid}`, "--no-updates");
  if (WEB) daemonArgs.push("--web-addr", `127.0.0.1:${webPort}`);
  const daemon = spawn(BIN, daemonArgs, {
    env: { ...process.env, HOME: sourceHome, USERPROFILE: sourceHome, APPDATA: sourceData, XDG_CONFIG_HOME: path.join(sourceHome, ".config"), LINKER_HOME: "", LINKER_SECRETS: "file" /* never a real keychain */, LINKER_UPDATE_API: `http://127.0.0.1:${updatesPort}/latest` },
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
      await interactions(browser, base, api, shots);
      await languageAndKeys(browser, base, api, shots);
      await ruleSets(browser, base, api, shots);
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
    const settings = page.locator("main section").filter({ hasText: "Advanced · DNS" });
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
    current = "Migration preview";
    await step(page, problems, shots, `Migration preview (${theme}, ${width})`, async () => {
      await page.goto(`${base}/#backups`);
      await page.reload();
      await page.getByRole("button", { name: "Migrate from Surge / Clash", exact: true }).click();
      const dialog = page.getByRole("dialog");
      await dialog.getByText("Migration fixture", { exact: true }).waitFor();
      await dialog.getByText("The configuration or its index has an invalid format.", { exact: true }).waitFor();
      const radios = dialog.getByRole("radio");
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
  } finally {
    await ctx.close();
  }
}

// step runs one interaction; a failure records a screenshot and the
// problems the page reported.
async function step(page, problems, shots, name, fn) {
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

// outlet picks where a new or edited rule sends traffic: Direct and Block
// are buttons, anything else comes from the proxy list.
async function outlet(dlg, policy) {
  const goes = dlg.getByRole("group", { name: "Goes", exact: true });
  const label = { DIRECT: "Direct", REJECT: "Block" }[policy];
  if (label) return goes.getByRole("button", { name: label, exact: true }).click();
  await goes.getByRole("button", { name: "Proxy", exact: true }).click();
  await dlg.getByRole("combobox", { name: "Policy", exact: true }).selectOption(policy);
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
        if (!(await member.innerText()).includes("Current")) throw new Error("the current member has no tag");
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
        if ((await added.innerText()).trim() !== "Added by override Smoke marks") throw new Error(`added tag: ${await added.innerText()}`);
        const changed = page.locator('main [data-line*="Mark HK 1"] [data-override-mark]');
        if ((await changed.innerText()).trim() !== "Changed by override Smoke marks") throw new Error(`changed tag: ${await changed.innerText()}`);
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
          if (what.endsWith("/download")) cur = { ...rel, downloading: true, progress: { done: 30, total: 100 } };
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
        await until(async () => (await row.getAttribute("data-update")) === "downloading" && (await row.locator("[data-progress]").innerText()) === "30%", "download progress");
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

    await step(page, problems, shots, "Settings › Advanced network: folded by default; a SOCKS port saves, a clash is refused in words, empty turns it off", async () => {
      await go("settings");
      const adv = page.locator("[data-advanced-network]");
      await adv.waitFor();
      if (await adv.evaluate((d) => d.open)) throw new Error("the advanced section is open by default");
      await adv.locator("summary").click();
      const socks = adv.getByLabel("SOCKS port");
      await socks.waitFor();
      const port = `127.0.0.1:${await freePort()}`;
      await socks.fill(port);
      await socks.press("Enter");
      await until(async () => (await api("GET", "/v1/settings")).socks_listen === port, "socks_listen saved");
      await page.locator("[data-lan-extra-ports]").waitFor();
      // The HTTP port on the same number: refused, with a readable reason.
      const httpField = adv.getByLabel("HTTP port");
      await httpField.fill(port.replace("127.0.0.1", "0.0.0.0"));
      await httpField.press("Enter");
      await until(async () => (await page.locator(".border-bad").allInnerTexts()).some((t) => /already one of Linker's ports/.test(t)), "a readable clash message");
      if ((await api("GET", "/v1/settings")).http_listen !== "") throw new Error("a clashing HTTP port was saved");
      // The refused PUT /v1/settings is expected (400 and its console line).
      const rest = problems.filter((p) => !/status of 400/.test(p));
      problems.length = 0;
      problems.push(...rest);
      await socks.fill("");
      await socks.press("Enter");
      await until(async () => (await api("GET", "/v1/settings")).socks_listen === "", "socks_listen off");
    });

    await step(page, problems, shots, "Settings › Advanced network: IPv6 off and on, enhanced-mode stack and MTU save; a bad MTU is refused in words", async () => {
      await go("settings");
      const adv = page.locator("[data-advanced-network]");
      if (!(await adv.evaluate((d) => d.open))) await adv.locator("summary").click();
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

    await step(page, problems, shots, "Settings › Advanced network: the Fake IP filter saves one entry per line; a bad line or an unknown rule list is refused in words", async () => {
      await go("settings");
      const adv = page.locator("[data-advanced-network]");
      if (!(await adv.evaluate((d) => d.open))) await adv.locator("summary").click();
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
      await leaks();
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
      await leaks();
      await card.screenshot({ path: path.join(shots, "rulesets-card.png") });
    });
  } finally {
    await ctx.close();
    const now = await api("GET", "/v1/profile?secrets=true").catch(() => undefined);
    if (now) await api("PUT", "/v1/profile", { yaml: saved.yaml, revision: now.revision }).catch(() => {});
    lists.close();
  }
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
      await page.getByRole("switch").first().waitFor();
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
      await page.locator("[data-server-note]").waitFor({ timeout: 8000 });
      for (const name of ["Open at login", "Enhanced mode"]) {
        if (await page.getByRole("switch", { name, exact: true }).count()) throw new Error(`${name} shows on a server`);
      }
      if (await page.locator("[data-advanced-tun]").count()) throw new Error("the TUN settings show on a server");
      await page.locator("[data-server-note]").scrollIntoViewIfNeeded();
      await page.screenshot({ path: path.join(shots, "settings-server.png") });
      await page.unroute("**/v1/app");
      // Not a server: the switches are back.
      await page.reload();
      await page.getByRole("switch", { name: "Open at login" }).waitFor({ timeout: 8000 });
    });

    await step(page, problems, shots, "dialogs: focus moves in, Tab stays inside, Esc closes and gives focus back", async () => {
      await page.evaluate(() => localStorage.setItem("linker.loc.tab", "groups"));
      await page.goto(`${base}/#locations`);
      await page.reload();
      const add = page.locator("main [data-new-group]");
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
    .replace(/export function format\([^)]*\): string/, "function format(s, vars)")
    .replace("const forms: Record<string, string> = {};", "const forms = {};");
  const format = new Function(`${body}; return format;`)();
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
