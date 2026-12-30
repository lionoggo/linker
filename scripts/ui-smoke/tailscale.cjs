// Focused browser regressions. Every request is fulfilled locally; no
// daemon, system proxy, Helper, real profile or tailnet is operated.
"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");
const playwright = require("playwright");
const DIST = path.resolve(process.env.UI_SMOKE_DIST || path.join(__dirname, "../../internal/webui/dist"));
const OUT = process.env.UI_SMOKE_DIR ? path.join(process.env.UI_SMOKE_DIR, "tailnet") : fs.mkdtempSync(path.join(os.tmpdir(), "linker-tailnet-ui-"));
fs.mkdirSync(OUT, { recursive: true });
const engines = (process.env.UI_SMOKE_ENGINES || "chromium").split(",");
let pass = 0;

async function fixture(browser, options = {}) {
  const context = await browser.newContext({ viewport: { width: 1100, height: 800 }, ...options });
  await context.addInitScript(() => {
    if (!localStorage.getItem("linker.lang")) localStorage.setItem("linker.lang", "en");
    localStorage.setItem("linker.onboarding", "done");
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (value) => { (window.copiedValues ||= []).push(value); } } });
  });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const state = {
    status: { version: "fixture", core: "sing-box", running: true, mode: "rule", groups: [], revision: "r1", features: { tailscale: true, network_audit: false }, accent: "mist", accent_chosen: true },
    settings: { listen: "127.0.0.1:17890", browser_listen: "", test_url: "http://127.0.0.1/", dns_remote: [], dns_direct: [], fake_ip_filter: [], allow_lan: false },
    tailnet: { configured: true, running: true, state: "Running", joined: true, key_saved: false, exit_node_want: "", exit_node_from: "profile", profile_revision: "r1", self: { id: "self", host_name: "MacBook", dns_name: "macbook.fixture.ts.net", ips: ["100.64.0.10", "fd7a:115c:a1e0::10"], owner: "self@example.test", os: "macOS", online: true }, config: { name: "PRIVATE", hostname: "fixture", advertise_tags: ["tag:fixture"], ephemeral: true, taildrop_dir: "/tmp/fixture", future_option: true }, peers: [{ id: "p1", host_name: "Exit one", owner: "self@example.test", ips: ["100.64.0.2"], online: true, exit_node_option: true }, { id: "p2", host_name: "Offline exit", owner: "other@example.test", ips: ["100.64.0.3"], online: false, exit_node_option: true }] },
    mutations: [], conflict: false, statusError: false, helperFailure: false, loginFailure: false, browserFailure: false, nativeBrowser: true, browserSupported: true, loginURL: "https://login.example.test/fixture",
  };
  await page.route("**/*", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.hostname !== "linker-fixture.test") return route.abort();
    if (!url.pathname.startsWith("/v1/")) {
      const file = path.join(DIST, url.pathname === "/" ? "index.html" : url.pathname);
      if (!fs.existsSync(file)) return route.fulfill({ status: 404, body: "" });
      return route.fulfill({ contentType: file.endsWith(".js") ? "application/javascript" : file.endsWith(".css") ? "text/css" : "text/html", body: fs.readFileSync(file) });
    }
    let body = {};
    if (req.method() !== "GET") {
      const input = req.postDataJSON();
      state.mutations.push({ method: req.method(), path: url.pathname, input });
      if (url.pathname === "/v1/settings") {
        state.settings = { ...state.settings, ...input };
        body = { changed: true, applied: true, summary: "Settings saved" };
      } else if (url.pathname === "/v1/helper/install") {
        if (state.helperFailure) return route.fulfill({ status: 503, json: { error: "unavailable", message: "Administrator authorization cancelled", retryable: true } });
        state.status.helper = "ready";
        if (state.status.running) { state.status.running = false; state.tailnet.running = false; }
        body = state.status;
      } else if (url.pathname === "/v1/tailscale") {
        if (state.conflict) return route.fulfill({ status: 409, json: { error: "conflict", reason_code: "profile.conflict", message: "profile changed", retryable: false } });
        body = { changed: true, applied: !input.dry_run, dry_run: !!input.dry_run, summary: "Tailnet settings checked", summary_code: input.off ? "tailscale.off" : "tailscale.settings", revision: "r1" };
        if (!input.dry_run) {
          const wasConfigured = state.tailnet.configured;
          state.tailnet.configured = !input.off;
          if (!input.off && !wasConfigured) { state.tailnet.state = "NeedsLogin"; state.tailnet.running = state.status.running; }
          if (input.config) state.tailnet.config = input.config;
          if (input.preserve_external !== undefined) state.settings.tun_preserve_tailscale = input.preserve_external;
          if (input.off) { state.tailnet.running = false; state.tailnet.state = ""; }
        }
      } else if (url.pathname === "/v1/app/open-url") {
        if (state.browserFailure) return route.fulfill({ status: 500, json: { error: "internal", reason_code: "app.open_url_failed", message: "could not open the default browser", retryable: true } });
        body = { opened: true };
      } else if (url.pathname === "/v1/core/start") {
        state.status.running = true; state.tailnet.running = true;
        body = { changed: true, summary: "Core started" };
      } else if (url.pathname === "/v1/tailscale/exit-node") {
        if (state.exitFailure) return route.fulfill({ status: 503, json: { error: "unavailable", message: "Exit change failed", retryable: true } });
        state.tailnet.exit_node_want = input.peer;
        body = { changed: true, summary: "Exit node changed" };
      } else if (url.pathname === "/v1/tailscale/login") {
        if (state.loginFailure) return route.fulfill({ status: 503, json: { error: "unavailable", message: "Authentication temporarily unavailable", retryable: true } });
        body = { changed: true, summary: "Login requested", auth_url: state.loginURL };
        state.tailnet.auth_url = state.loginURL;
      } else if (url.pathname === "/v1/tailscale/logout") {
        state.tailnet.joined = false; state.tailnet.state = "NeedsLogin"; delete state.tailnet.auth_url;
        body = { changed: true, summary: "Logged out" };
      } else throw new Error(`unexpected mutation: ${url.pathname}`);
    } else {
      switch (url.pathname) {
        case "/v1/status": body = state.status; break;
        case "/v1/settings": body = state.settings; break;
        case "/v1/tailscale":
          if (state.statusError) return route.fulfill({ status: 503, json: { error: "unavailable", message: "fixture unavailable", retryable: true } });
          body = state.tailnet; break;
        case "/v1/rules": body = { revision: "r1", rules: [...Array.from({ length: 300 }, (_, i) => ({ type: "DOMAIN", value: `large-${i}.test`, line: `DOMAIN,large-${i}.test,REJECT`, policy: "REJECT" })), { type: "MATCH", line: "MATCH,DIRECT", policy: "DIRECT" }] }; break;
        case "/v1/notifications": body = { settings: {}, recent: [] }; break;
        case "/v1/delays": body = { delays: {} }; break;
        case "/v1/network": body = { known: false, policies: [] }; break;
        case "/v1/update": body = { current: "fixture", available: false }; break;
        case "/v1/traffic": body = { down_bps: 0, up_bps: 0 }; break;
        case "/v1/app": body = { app: state.nativeBrowser, open_url: state.browserSupported }; break;
        case "/v1/app/action": body = null; break;
        case "/v1/subscriptions": body = []; break;
        case "/v1/regions": body = {}; break; // by line name: none measured
        case "/v1/listeners": body = { listeners: [], sub_rules: [] }; break;
        case "/v1/app/clash-links": body = { supported: false, on: false }; break;
        case "/v1/rules/types": body = { types: [{ type: "DOMAIN", kind: "domain", example: "example.com" }, { type: "MATCH", kind: "final" }], policies: ["DIRECT", "REJECT", "PRIVATE"], groups: [], rule_sets: [] }; break;
        // A shape made up by accident can crash the page or hide a crash.
        default: throw new Error(`no fixture for GET ${url.pathname}`);
      }
    }
    return route.fulfill({ json: body });
  });
  let navigation = 0;
  const go = async (hash = "settings") => {
    await page.goto(`http://linker-fixture.test/?fixture=${++navigation}#${hash}`);
    await page.locator(hash === "settings" ? "[data-accent-choice]" : "[data-rules-table]").first().waitFor();
    if (hash === "settings") await tab("sharing"); // where the Tailscale card is
  };
  const tab = (id) => page.locator(`[data-settings-tab="${id}"]`).click();
  // The page can show what follows a request before the request is made (the
  // login button reads "Reopen login page" while the browser is still being
  // asked for): wait for the requests themselves, then compare.
  const sent = async (from, paths) => {
    for (let i = 0; i < 400 && state.mutations.length < from + paths.length; i++) await page.waitForTimeout(25);
    assert.deepEqual(state.mutations.slice(from).map((m) => m.path), paths);
  };
  const open = async () => { await page.getByRole("button", { name: "Manage Tailscale", exact: true }).click(); await page.locator("[data-tailscale-editor]").waitFor(); };
  const check = (name) => { assert.deepEqual(errors, []); console.log(`PASS ${name}`); pass++; };
  return { context, page, state, go, tab, open, check, sent };
}

async function run(browser, engine) {
  const { context, page, state, go, tab, check, sent } = await fixture(browser);
  const home = () => page.locator('[data-tailnet-view="home"]');
  const panel = () => page.locator('[data-tailscale-panel]');
  const editor = () => page.locator('[data-tailscale-editor]');
  const openPanel = async () => { await page.locator('[data-tailscale-open]:enabled').click(); await home().waitFor(); };
  const close = async () => {
    // A login or save can still be settling: Escape is ignored while the
    // panel is busy, so press it again once the request has finished.
    for (let i = 0; i < 100; i++) {
      await page.keyboard.press('Escape');
      if ((await page.getByRole('dialog').count()) === 0) return;
      await page.waitForTimeout(50);
    }
    await page.getByRole('dialog').waitFor({ state: 'detached' });
  };
  const back = async () => { await page.getByRole('button', { name: 'Back to tailnet', exact: true }).click(); await home().waitFor(); };
  const self = async () => { await page.getByRole('button', { name: 'This device MacBook', exact: true }).click(); await page.locator('[data-tailnet-view="peer"]').waitFor(); };
  const more = async () => { await page.getByRole('dialog').getByRole('button', { name: 'More actions', exact: true }).click(); };
  const options = async () => { if (!(await panel().count())) await openPanel(); await self(); await more(); await page.getByRole('menuitem', { name: 'Network options', exact: true }).click(); await editor().waitFor(); };
  const apply = async () => { await page.locator('[data-tailscale-save]:enabled').click(); await home().waitFor(); };
  const tick = () => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  try {
    await go(); await page.locator('[data-tailscale-open]:enabled').waitFor();
    assert.equal(await page.locator('[data-tailscale-settings]').getByRole('radio').count(), 0);
    assert.equal(await page.locator('[data-tailscale-settings] input, [data-tailscale-settings] select').count(), 0);
    assert.equal(await page.locator('[data-tailscale-open]').innerText(), 'View devices');
    await openPanel(); assert.equal(state.mutations.length, 0);
    assert.equal(await page.getByRole('dialog').count(), 1);
    assert.equal(await panel().getByRole('button', { name: 'Tailnet settings', exact: true }).count(), 0);
    assert.match(await panel().innerText(), /Connected[\s\S]*self@example.test/);
    check(`${engine}: compact card opens a read-only connected device list without setup controls`);

    await self(); await page.getByText('More addresses', { exact: true }).click();
    await page.getByRole('button', { name: 'Copy IPv6', exact: true }).click();
    assert.equal(await page.evaluate(() => window.copiedValues.at(-1)), 'fd7a:115c:a1e0::10');
    assert.match(await panel().innerText(), /Copied/);
    await more(); assert.equal(await page.getByRole('menuitem', { name: 'Log out of tailnet', exact: true }).count(), 1);
    await page.getByRole('button', { name: 'More actions', exact: true }).last().click(); await back();
    await page.getByRole('button', { name: 'View device Exit one', exact: true }).click();
    assert.equal(await page.getByRole('dialog').getByRole('button', { name: 'More actions', exact: true }).count(), 0);
    assert.equal(await page.getByRole('button', { name: 'Copy IPv4', exact: true }).count(), 1);
    await back(); await close();
    await page.waitForFunction(() => document.querySelector('[data-tailscale-open]') === document.activeElement);
    check(`${engine}: address copy has feedback, More stays local and closing restores focus`);

    await options(); const beforeOptions = state.mutations.length;
    assert.equal(await page.locator('[data-tailscale-save]').count(), 0);
    assert.equal(await editor().getByRole('button', { name: 'Inbound', exact: true }).count(), 0);
    assert.equal(await editor().getByRole('textbox').count(), 0);
    await page.getByLabel('Use device', { exact: true }).selectOption('100.64.0.2');
    await page.waitForFunction(() => document.querySelector('#tailnet-exit')?.disabled === false);
    assert.equal(state.mutations.length, beforeOptions + 1);
    assert.equal(state.mutations.at(-1).path, '/v1/tailscale/exit-node');
    assert.equal(await page.locator('#tailnet-exit option[value="100.64.0.3"]').isDisabled(), true);
    state.exitFailure = true;
    await page.getByLabel('Use device', { exact: true }).selectOption('');
    await editor().getByRole('alert').waitFor();
    assert.equal(await page.getByLabel('Use device', { exact: true }).inputValue(), '100.64.0.2');
    state.exitFailure = false;
    await page.getByLabel('Use device', { exact: true }).selectOption('');
    await page.waitForFunction(() => document.querySelector('#tailnet-exit')?.disabled === false);
    assert.equal(state.tailnet.exit_node_want, '');
    check(`${engine}: one exit selector applies live, clears defaults and retains the old choice on failure`);

    await page.getByRole('switch', { name: 'Access networks shared by other devices', exact: true }).click();
    assert.equal(state.mutations.at(-1).path, '/v1/tailscale/exit-node');
    await apply(); const input = state.mutations.at(-1).input;
    assert.equal(input.config.accept_routes, true); assert.equal(input.config.name, 'PRIVATE');
    assert.equal(input.config.future_option, true); assert.equal(input.config.ephemeral, true);
    assert.deepEqual(input.config.advertise_tags, ['tag:fixture']); assert.equal(input.config.taildrop_dir, '/tmp/fixture');
    assert.equal(input.profile_revision, 'r1'); assert.equal(input.dry_run, false);
    check(`${engine}: profile network edits apply once and preserve hidden fields`);

    await options(); await page.getByRole('button', { name: /Share this device’s network/ }).click();
    await page.getByRole('switch', { name: 'Share local network', exact: true }).click();
    assert(await page.locator('[data-tailscale-save]').isDisabled());
    await page.getByRole('textbox', { name: 'Local subnets', exact: true }).fill('192.168.50.0/24');
    assert.match(await editor().innerText(), /Saving locally does not grant approval/);
    await page.getByRole('button', { name: 'Back to tailnet', exact: true }).click();
    await page.getByRole('button', { name: /Share this device’s network/ }).click();
    assert.equal(await page.getByRole('textbox', { name: 'Local subnets', exact: true }).inputValue(), '192.168.50.0/24');
    await apply(); assert.deepEqual(state.mutations.at(-1).input.config.advertise_routes, ['192.168.50.0/24']);
    check(`${engine}: optional sharing preserves drafts and distinguishes administrator approval`);

    state.tailnet.config.allow_local_ports = [22]; await close(); await go(); await options();
    const beforeLegacy = state.mutations.length;
    await page.getByRole('button', { name: 'Use default service access', exact: true }).click();
    assert.equal(state.mutations.length, beforeLegacy); assert.match(await editor().innerText(), /own ports remain blocked/);
    await apply(); assert.equal(state.mutations.length, beforeLegacy + 1);
    assert.deepEqual(state.mutations.at(-1).input.config.allow_local_ports, []);
    check(`${engine}: legacy restrictions are cleared only by an explicit optional Apply`);

    await options(); await page.getByRole('switch', { name: 'Access networks shared by other devices', exact: true }).click();
    state.conflict = true; const beforeConflict = state.mutations.length;
    await page.locator('[data-tailscale-save]:enabled').click(); await editor().getByRole('alert').first().waitFor();
    assert.equal(state.mutations.length, beforeConflict + 1); assert(await page.locator('[data-tailscale-save]').isDisabled());
    assert.equal(await page.getByRole('dialog').count(), 1); state.conflict = false;
    await page.getByRole('button', { name: 'Return and read current settings', exact: true }).click(); await home().waitFor(); await close();
    check(`${engine}: stale profile changes remain visible and cannot silently retry`);

    state.tailnet.peers = []; await go(); await options();
    assert.equal(await page.locator('#tailnet-exit').count(), 0); assert.match(await editor().innerText(), /No device currently offers/);
    await back(); assert.match(await panel().innerText(), /This device is connected/); await close();
    check(`${engine}: empty devices and no available exits do not suggest another setup step`);

    state.tailnet.state = 'NeedsLogin'; state.tailnet.joined = false; delete state.tailnet.auth_url;
    await go(); const beforeLogin = state.mutations.length; await openPanel();
    await page.getByRole('button', { name: 'Reopen login page', exact: true }).waitFor();
    await sent(beforeLogin, ['/v1/tailscale/login', '/v1/app/open-url']);
    assert.equal(state.mutations.at(-1).input.url, state.loginURL);
    state.browserFailure = true; await page.getByRole('button', { name: 'Reopen login page', exact: true }).click();
    await panel().getByRole('alert').waitFor(); assert.equal(await page.getByRole('button', { name: 'Retry opening login page', exact: true }).count(), 1);
    await page.getByRole('button', { name: 'Copy login link', exact: true }).click();
    assert.equal(await page.evaluate(() => window.copiedValues.at(-1)), state.loginURL);
    state.browserFailure = false; const beforeQR = state.mutations.length;
    await page.getByRole('button', { name: 'Log in with QR code', exact: true }).click();
    await page.locator('[data-tailnet-view="qr"]').waitFor(); assert.equal(state.mutations.length, beforeQR);
    state.tailnet.state = 'Running'; state.tailnet.joined = true; await tick(); await home().waitFor();
    assert.equal(await page.getByRole('dialog').count(), 1); await close();
    check(`${engine}: one login action opens the browser, failures have alternatives and authorization returns to devices`);

    state.tailnet.state = 'NeedsMachineAuth'; state.tailnet.joined = true; state.tailnet.auth_url = state.loginURL;
    await go(); const beforeApproval = state.mutations.length; await openPanel();
    assert.match(await panel().innerText(), /Waiting for administrator approval/);
    assert.equal(await panel().getByRole('button', { name: 'Log in to Tailscale', exact: true }).count(), 0);
    assert.equal(await page.getByRole('button', { name: 'Open management console', exact: true }).count(), 1);
    assert.equal(state.mutations.length, beforeApproval);
    await page.getByRole('button', { name: 'This device MacBook', exact: true }).click();
    await page.locator('[data-tailnet-view="peer"]').waitFor(); await more();
    await page.getByRole('menuitem', { name: 'Log out of tailnet', exact: true }).click();
    await page.getByRole('button', { name: 'Confirm logout', exact: true }).click(); await home().waitFor();
    assert.equal(state.mutations.length, beforeApproval + 1); assert.equal(state.mutations.at(-1).path, '/v1/tailscale/logout');
    await close();
    check(`${engine}: machine approval requests no login and keeps this-device logout reachable`);

    state.tailnet.state = 'Running'; state.tailnet.joined = true; delete state.tailnet.auth_url;
    await go(); await openPanel(); await self(); await more();
    const beforeLogout = state.mutations.length;
    await page.getByRole('menuitem', { name: 'Log out of tailnet', exact: true }).click();
    await page.getByRole('button', { name: 'Cancel', exact: true }).click();
    assert.equal(state.mutations.length, beforeLogout); await more();
    await page.getByRole('menuitem', { name: 'Log out of tailnet', exact: true }).click();
    await page.getByRole('button', { name: 'Confirm logout', exact: true }).click(); await home().waitFor();
    assert.equal(state.mutations.at(-1).path, '/v1/tailscale/logout'); await close();
    check(`${engine}: logout is a separate confirmed action and Cancel keeps this-device details`);

    state.tailnet.state = 'Running'; state.tailnet.joined = true; delete state.tailnet.auth_url;
    await go(); await page.locator('[data-tailscale-settings]').getByRole('button', { name: 'More actions', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Switch to external client', exact: true }).click();
    const beforeMode = state.mutations.length; await page.getByRole('button', { name: 'Cancel', exact: true }).click();
    assert.equal(state.mutations.length, beforeMode);
    await page.locator('[data-tailscale-settings]').getByRole('button', { name: 'More actions', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Switch to external client', exact: true }).click();
    await page.locator('[data-tailscale-mode-save]').click();
    await page.waitForFunction(() => document.querySelector('[data-tailscale-summary]')?.textContent.includes('Managed by external client'));
    assert.equal(state.mutations.length, beforeMode + 1); assert.equal(state.mutations.at(-1).input.off, true); assert.equal(state.mutations.at(-1).input.preserve_external, true);
    await page.locator('[data-tailscale-open]').click(); await page.locator('[data-tailscale-mode-save]').click();
    await home().waitFor(); await page.getByRole('button', { name: 'Reopen login page', exact: true }).waitFor();
    assert.equal(state.settings.tun_preserve_tailscale, false); assert.equal(state.tailnet.configured, true); await close();
    check(`${engine}: secondary mode actions are focused, atomic and continue directly into login`);

    state.tailnet.state = 'NeedsLogin'; state.tailnet.joined = false; state.tailnet.auth_url = state.loginURL;
    state.status.running = false; state.tailnet.running = false; await go();
    const beforeStart = state.mutations.length; await openPanel(); await page.getByRole('button', { name: 'Reopen login page', exact: true }).waitFor();
    await sent(beforeStart, ['/v1/core/start', '/v1/app/open-url']);
    assert.equal(state.mutations[beforeStart].input.system_proxy, false); await close();
    check(`${engine}: a stopped core starts only after explicit Login without taking system proxy ownership`);

    state.nativeBrowser = false; await go(); await openPanel();
    const link = page.getByRole('link', { name: 'Reopen login page', exact: true }); await link.waitFor();
    assert.equal(await link.getAttribute('href'), state.loginURL); await close(); state.nativeBrowser = true;
    state.tailnet.auth_url = 'javascript:alert(1)'; state.loginFailure = true; await go(); await openPanel();
    await panel().getByRole('alert').waitFor(); assert.equal(await panel().getByRole('link').count(), 0);
    state.loginFailure = false; await close();
    check(`${engine}: web clients keep direct links and unsafe login URLs are rejected`);

    state.tailnet.state = 'Running'; state.tailnet.joined = true; delete state.tailnet.auth_url;
    state.tailnet.running = false; await go();
    assert.match(await page.locator('[data-tailscale-summary]').innerText(), /Connection paused/);
    state.tailnet.running = true; state.statusError = true; state.status.helper = 'outdated';
    // Linker's own proxy (owned): an upgrade never takes over another app's.
    state.status.running = true; state.status.system_proxy = { enabled: true, owned: true }; await go();
    assert(await page.locator('[data-tailscale-open]').isDisabled());
    assert.equal(await page.locator('[data-tailscale-settings]').getByRole('button', { name: 'Upgrade Helper' }).count(), 0);
    await page.locator('[data-helper-needed] [data-helper-link]').click(); await page.locator('[data-anchor="helper"].anchor-flash').waitFor();
    assert(!(await page.getByRole('button', { name: 'Upgrade Helper', exact: true }).isDisabled()));
    state.statusError = false; await go(); await tab('connection');
    const beforeRunningUpgrade = state.mutations.length;
    await page.getByRole('button', { name: 'Upgrade Helper', exact: true }).click();
    await page.getByRole('button', { name: 'Confirm installation / upgrade', exact: true }).click();
    await page.getByRole('dialog').waitFor({ state: 'detached' });
    await sent(beforeRunningUpgrade, ['/v1/helper/install', '/v1/core/start']);
    assert.equal(state.mutations.at(-1).input.system_proxy, true);
    check(`${engine}: Helper upgrade restores a core that was running and its system proxy`);
    state.status.helper = 'outdated'; state.status.running = false; state.tailnet.running = false; await go(); await tab('connection');
    const beforeStoppedUpgrade = state.mutations.length;
    await page.getByRole('button', { name: 'Upgrade Helper', exact: true }).click();
    await page.getByRole('button', { name: 'Confirm installation / upgrade', exact: true }).click();
    await page.getByRole('dialog').waitFor({ state: 'detached' });
    assert.deepEqual(state.mutations.slice(beforeStoppedUpgrade).map((m) => m.path), ['/v1/helper/install']);
    check(`${engine}: Helper upgrade leaves a core that was stopped stopped`);

    state.status.helper = 'ready'; state.status.running = true; state.status.system_proxy = { enabled: false };
    state.status.features.tailscale = false; await go();
    assert.equal(await page.locator('[data-tailscale-settings]').count(), 0);
    await tab('connection');
    assert.equal(await page.getByRole('switch', { name: 'Preserve Tailscale networking', exact: true }).count(), 1);
    check(`${engine}: stale Running is not shown as connected, failed reads keep repair available and old builds retain their controls`);

    state.status.features.tailscale = true; state.tailnet.configured = true; state.tailnet.state = 'Running';
    state.tailnet.joined = true; state.tailnet.running = true; state.tailnet.error = 'tailnet endpoint unavailable';
    await go();
    const cardMenu = page.locator('[data-tailscale-settings]').getByRole('button', { name: 'More actions', exact: true });
    // go() waits for the page's settings, not for the tailnet's status: until
    // that answers the card has nothing to act on and its menu is disabled.
    await page.locator('[data-tailscale-summary]').waitFor();
    assert.equal(await cardMenu.isDisabled(), false);
    await cardMenu.click(); await page.getByRole('menuitem', { name: 'Disable built-in Tailscale', exact: true }).click();
    const beforeStatusDisable = state.mutations.length; await page.locator('[data-tailscale-mode-save]').click();
    await page.locator('[data-tailscale-mode-save]').waitFor({ state: 'detached' });
    assert.equal(state.mutations.length, beforeStatusDisable + 1); assert.equal(state.mutations.at(-1).input.off, true);
    state.tailnet.configured = true; state.tailnet.state = 'Running'; state.tailnet.joined = true; state.tailnet.running = true;
    await go(); await cardMenu.click(); await page.getByRole('menuitem', { name: 'Switch to external client', exact: true }).click();
    const beforeStatusExternal = state.mutations.length; await page.locator('[data-tailscale-mode-save]').click();
    await page.locator('[data-tailscale-mode-save]').waitFor({ state: 'detached' });
    assert.equal(state.mutations.length, beforeStatusExternal + 1);
    assert.equal(state.mutations.at(-1).input.off, true); assert.equal(state.mutations.at(-1).input.preserve_external, true);
    assert.equal(state.settings.tun_preserve_tailscale, true);
    check(`${engine}: a tailnet status error keeps version-checked disable and external-client actions`);

    state.settings.tun_preserve_tailscale = false; state.tailnet.configured = true;
    state.tailnet.state = 'Running'; state.tailnet.joined = true; state.tailnet.running = true;
    await go(); await openPanel(); await self(); await more();
    const beforeErrorLogout = state.mutations.length;
    await page.getByRole('menuitem', { name: 'Log out of tailnet', exact: true }).click();
    await page.getByRole('button', { name: 'Confirm logout', exact: true }).click(); await home().waitFor();
    assert.equal(state.mutations.length, beforeErrorLogout + 1); assert.equal(state.mutations.at(-1).path, '/v1/tailscale/logout');
    await close(); delete state.tailnet.error; state.tailnet.state = 'Running'; state.tailnet.joined = true;
    check(`${engine}: a status error keeps logout reachable for an associated identity`);

    for (const [width, height] of [[1100, 800], [860, 600]]) {
      await page.setViewportSize({ width, height }); await go('rules');
      await page.locator('[data-rules-table]').hover({ position: { x: 200, y: 60 } }); await page.mouse.wheel(0, 20000);
      await page.waitForFunction(() => { const table = document.querySelector('[data-rules-table]'); const scroller = table.parentElement.parentElement; const last = table.querySelector('tbody tr:last-child').getBoundingClientRect(); const bounds = scroller.getBoundingClientRect(); return scroller.scrollTop > 0 && last.top >= bounds.top && last.bottom <= Math.min(bounds.bottom, innerHeight); });
      await page.mouse.wheel(0, -20000); await page.waitForFunction(() => document.querySelector('[data-rules-table]').parentElement.parentElement.scrollTop === 0);
      check(`${engine}: real wheel reaches both ends of the long rule list at ${width}x${height}`);
    }
    state.status.features.tailscale = true;
    state.tailnet.peers = Array.from({ length: 30 }, (_, i) => ({ id: `long${i}`, host_name: `Device ${i}`, ips: [`100.64.1.${i + 1}`], online: true }));
    await go(); await openPanel();
    await panel().getByRole('button', { name: 'View device Device 29', exact: true }).scrollIntoViewIfNeeded();
    const scroll = await panel().evaluate((el) => el.parentElement.scrollTop); assert(scroll > 0);
    await panel().getByRole('button', { name: 'View device Device 29', exact: true }).click(); await back();
    assert.equal(await panel().evaluate((el) => el.parentElement.scrollTop), scroll); await close();
    check(`${engine}: device details restore list scroll while the header stays fixed`);

    state.tailnet.peers = [{ id: 'p1', host_name: 'Exit one', ips: ['100.64.0.2'], online: true, exit_node_option: true }];
    for (const lang of ['en', 'zh', 'zh-TW']) for (const theme of ['light', 'dark']) {
      await page.evaluate(([lang, theme]) => { localStorage.setItem('linker.lang', lang); localStorage.setItem('linker.theme', theme); }, [lang, theme]);
      await go(); await page.screenshot({ path: path.join(OUT, `${engine}-${lang}-${theme}-card.png`) });
      await openPanel(); await page.screenshot({ path: path.join(OUT, `${engine}-${lang}-${theme}-devices.png`) });
      const selfNames = { en: 'This device MacBook', zh: '此设备 MacBook', 'zh-TW': '此裝置 MacBook' };
      await page.getByRole('button', { name: selfNames[lang], exact: true }).click(); await page.screenshot({ path: path.join(OUT, `${engine}-${lang}-${theme}-details.png`) });
      const moreNames = { en: 'More actions', zh: '更多操作', 'zh-TW': '更多操作' };
      await page.getByRole('dialog').getByRole('button', { name: moreNames[lang], exact: true }).click();
      await page.getByRole('menuitem', { name: { en: 'Network options', zh: '网络选项', 'zh-TW': '網路選項' }[lang], exact: true }).click();
      await editor().waitFor(); assert.equal(await page.getByRole('dialog').count(), 1);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
      await page.screenshot({ path: path.join(OUT, `${engine}-${lang}-${theme}-options.png`) });
      await close(); check(`${engine}: ${lang} ${theme} card, devices, details and optional functions fit the short window`);
    }
  } finally { await context.close(); }
}

(async () => {
  for (const engine of engines) {
    const browser = await playwright[engine].launch({ headless: true });
    try { await run(browser, engine); } finally { await browser.close(); }
  }
  console.log(`RESULT pass=${pass} fail=0; screenshots ${OUT}`);
})().catch((e) => { console.error(e); process.exitCode = 1; });
