import { useEffect, useState, useSyncExternalStore } from "react";
import { NetworkPolicies } from "../components/NetworkPolicies";
import { TailscaleSettings } from "../components/TailscaleSettings";
import { api, type Settings as S } from "../api";
import { goTo, useApp } from "../state";
import { setGuideState } from "../onboarding";
import { useT, type LangPref } from "../i18n";
import { PageHeader, PageLoad, Segmented, Switch, useToast } from "../components/ui";
import { EnhancedState, EnhancedSwitch, HelperUpdate } from "../components/Enhanced";
import { UpdateRow } from "../components/Update";
import { DnsHosts, DnsLookup, DnsPolicyList, DnsResolverList } from "../components/DnsSettings";
import { getGlassSnapshot, onGlass, setGlass } from "../glass";
import { accents, chooseAccent, getAccent, getTheme, isAccent, setTheme, type Accent, type Theme } from "../theme";

// Field edits a text setting and saves it when the field loses focus or on
// Enter; Escape puts the saved value back. A failed save reverts too.
function Field({ value, onCommit, label, width = "w-48", placeholder }: { value: string; onCommit: (v: string) => Promise<boolean>; label: string; width?: string; placeholder?: string }) {
  const [draft, setDraft] = useState(value);
  useEffect(() => setDraft(value), [value]);
  const commit = async () => {
    if (draft.trim() === value) return setDraft(value);
    if (!(await onCommit(draft.trim()))) setDraft(value);
  };
  return (
    <input
      className={`field ${width} font-mono text-[12px]`}
      value={draft}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === "Enter") (e.target as HTMLInputElement).blur();
        if (e.key === "Escape") {
          setDraft(value);
          setTimeout(() => (e.target as HTMLInputElement).blur());
        }
      }}
      aria-label={label}
      placeholder={placeholder}
      spellCheck={false}
    />
  );
}

// FakeIPFilter edits fake_ip_filter, one entry per line; saved as a
// whole, so the daemon checks every line and names a bad one.
function FakeIPFilter({ value, busy, save }: { value: string[]; busy: boolean; save: (v: string[]) => Promise<boolean> }) {
  const { t } = useT();
  const joined = value.join("\n");
  const [draft, setDraft] = useState(joined);
  useEffect(() => setDraft(joined), [joined]);
  const lines = draft.split("\n").map((l) => l.trim()).filter(Boolean);
  const dirty = lines.join("\n") !== joined;
  return (
    <div className="border-b border-line/60 px-5 py-3.5" data-fake-ip-filter>
      <div className="font-medium">{t("set.fakeIPFilter")}</div>
      <div className="mt-0.5 text-[12px] text-muted">{t("set.fakeIPFilter.hint")}</div>
      <textarea
        className="field mt-2 h-28 w-full resize-y font-mono text-[12px]"
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        placeholder={"+.example.com\ntime.apple.com\ngeosite:apple"}
        aria-label={t("set.fakeIPFilter")}
        spellCheck={false}
      />
      <div className="mt-2 flex items-center justify-between gap-3 text-[12px] text-muted">
        <span>{t("set.fakeIPFilter.count", { n: lines.length })}</span>
        <span className="flex gap-2">
          {dirty && (
            <button className="btn-ghost" disabled={busy} onClick={() => setDraft(joined)}>
              {t("set.fakeIPFilter.reset")}
            </button>
          )}
          <button className="btn-primary" disabled={busy || !dirty} onClick={() => save(lines)} data-fake-ip-filter-save>
            {t("set.fakeIPFilter.save")}
          </button>
        </span>
      </div>
    </div>
  );
}

// Offered only where the app says it can show it (macOS 26 or later).
function GlassRow() {
  const { t } = useT();
  const glass = useSyncExternalStore(onGlass, getGlassSnapshot);
  if (!glass.available) return null;
  return (
    <Row
      title={t("set.glass")}
      hint={
        <>
          {t("set.glass.hint")}
          {glass.wanted && glass.held && (
            <span className="block text-warn" role="status" data-glass-held={glass.held}>
              {t(`set.glass.${glass.held}`)}
            </span>
          )}
        </>
      }
    >
      <Switch label={t("set.glass")} on={glass.wanted} onChange={setGlass} />
    </Row>
  );
}

function Row({ title, hint, children }: { title: string; hint: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-6 border-b border-line/60 px-5 py-3.5 last:border-0">
      <div className="min-w-0">
        <div className="font-medium">{title}</div>
        <div className="mt-0.5 text-[12px] text-muted">{hint}</div>
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

const noteKinds = ["subscription", "enhanced", "update", "failover", "network", "temporary", "performance"] as const;

// NotificationSettings turns kinds of notifications on or off. Turning one
// on in the app asks the system for permission (macOS asks once).
function NotificationSettings() {
  const { t } = useT();
  const toast = useToast();
  const [on, setOn] = useState<Record<string, boolean>>();
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    // A since past every id: only the switches.
    api.notifications(Number.MAX_SAFE_INTEGER).then((n) => setOn(n.settings), () => setOn({}));
  }, []);
  const set = async (kind: string, v: boolean) => {
    setBusy(true);
    try {
      setOn((await api.setNotifications({ [kind]: v })).settings);
      // Only the app shows system notifications and can ask for permission.
      if (v && (await api.appInfo())?.app) {
        const a = await api.authorizeNotifications();
        if (a && !a.authorized) toast.fail(t("set.note.denied"));
      }
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <section aria-label={t("set.notes")}>
          <div className="px-1 pb-1.5">
            <h2 className="label">{t("set.notes")}</h2>
            <p className="mt-0.5 text-[12px] text-muted">{t("set.notes.hint")}</p>
          </div>
          <div className="card overflow-hidden">
      {noteKinds.map((k) => (
        <Row key={k} title={t(`set.note.${k}`)} hint={t(`set.note.${k}.hint`)}>
          <Switch label={t(`set.note.${k}`)} on={!!on?.[k]} disabled={!on || busy} onChange={(v) => set(k, v)} />
        </Row>
      ))}
    </div>
        </section>
  );
}

export default function Settings() {
  const { refresh, status } = useApp();
  const { t, pref, setPref } = useT();
  const toast = useToast();
  const [s, setS] = useState<S>();
  const [loadError, setLoadError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const [theme, setThemeState] = useState<Theme>(getTheme);
  const [accent, setAccentState] = useState<Accent>(getAccent);
  // Linker keeps the accent: follow a change made in another window.
  useEffect(() => {
    if (isAccent(status?.accent)) setAccentState(status.accent);
  }, [status?.accent]);
  const pickAccent = async (a: Accent) => {
    const previous = accent;
    setAccentState(a);
    try {
      await chooseAccent(a, (accent) => api.patchSettings({ accent }), previous);
      refresh();
    } catch (e) {
      setAccentState(previous);
      toast.fail(e);
    }
  };
  // Swatches show each colour as it is in the theme in force, following
  // the system's light or dark while the page is open.
  const [systemDark, setSystemDark] = useState(() => !!window.matchMedia?.("(prefers-color-scheme: dark)").matches);
  useEffect(() => {
    const mq = window.matchMedia?.("(prefers-color-scheme: dark)");
    if (!mq) return;
    const on = () => setSystemDark(mq.matches);
    mq.addEventListener?.("change", on);
    return () => mq.removeEventListener?.("change", on);
  }, []);
  const dark = theme === "dark" || (theme === "system" && systemDark);
  const [web, setWeb] = useState(false); // the LAN web UI, signed in with a password
  // A server's service (`linker server install`): no desktop, so no system
  // proxy, launch at login, menu bar or enhanced mode.
  const [server, setServer] = useState(false);
  useEffect(() => {
    api.appInfo().then((v) => {
      setWeb(!!v?.web);
      setServer(!!v?.server);
    });
  }, []);
  // clash:// links: the desktop app answers; elsewhere the row is hidden.
  const [clash, setClashState] = useState<{ supported: boolean; on: boolean } | null>(null);
  const [clashBusy, setClashBusy] = useState(false);
  useEffect(() => {
    api.appInfo().then((v) => (v?.app ? api.clashLinks().then(setClashState) : undefined));
  }, []);
  const setClash = async (on: boolean) => {
    setClashBusy(true);
    try {
      setClashState(await api.setClashLinks(on));
    } catch (e) {
      toast.fail(e);
      // Show what the system has now (macOS may confirm a takeover later).
      api.clashLinks().then((v) => v && setClashState(v));
    } finally {
      setClashBusy(false);
    }
  };
  const load = () =>
    api.settings().then(
      (v) => (setS(v), setLoadError(undefined)),
      setLoadError,
    );
  useEffect(() => {
    load();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps
  if (!s)
    return (
      <>
        <PageHeader full title={t("set.title")} subtitle={t("set.subtitle")} />
        <div className="flex-1 px-10 pb-10">
          <PageLoad error={loadError} onRetry={load} />
        </div>
      </>
    );

  // Every change applies at once; there is no Save button.
  const save = async (patch: Partial<S>): Promise<boolean> => {
    setBusy(true);
    try {
      const dnsEdit = "dns_servers" in patch || "dns_policy" in patch;
      const body: S = { ...s, ...patch };
      if (!("launch_at_login" in patch)) delete body.launch_at_login;
      if (!("menu_bar_speed" in patch)) delete body.menu_bar_speed;
      if (!("quick_links_trusted" in patch)) delete body.quick_links_trusted;
      if (!("launch_silently" in patch)) delete body.launch_silently;
      if (!("lightweight_window" in patch)) delete body.lightweight_window;
      if (!("dns_servers" in patch)) delete body.dns_servers;
      if (!("dns_policy" in patch)) delete body.dns_policy;
      // The home page and the accent are changed elsewhere (the home page,
      // another window, an agent): sending back what this page loaded
      // would undo those changes.
      delete body.home_layout;
      delete (body as { accent?: string }).accent;
      // Do not optimistically render a resolver's private URL in the
      // list. Load the masked response after saving the DNS collections.
      // A daemon that reports no profile revision predates named resolvers
      // and would silently ignore them. Like the CLI, refuse only edits that
      // use named resolvers; plain server policies still work there.
      const namedEdit = "dns_servers" in patch || (patch.dns_policy ?? []).some((p) => !!p.resolver);
      if (namedEdit && !s.profile_revision) {
        toast.fail(t("set.dnsUnsupported"));
        return false;
      }
      if (!dnsEdit) setS({ ...s, ...patch });
      const ch = dnsEdit ? await api.patchSettings({ ...patch, profile_revision: s.profile_revision }) : await api.putSettings(body);
      if (ch.summary_code !== "settings.unchanged" && ch.summary !== "settings unchanged") toast.ok(t("set.saved") + (ch.reloaded ? ` · ${t("prof.reloaded")}` : ""));
      ch.warnings?.forEach((w) => toast.fail(w));
      await load();
      refresh();
      return true;
    } catch (e) {
      toast.fail(e);
      await load();
      return false;
    } finally {
      setBusy(false);
    }
  };

  const list = (v: string[]) => v.join(", ");
  const parse = (v: string) => v.split(/[,\s]+/).filter(Boolean);

  return (
    <>
      <PageHeader full title={t("set.title")} subtitle={t("set.subtitle")} />
      <div className="flex-1 space-y-4 overflow-y-auto px-10 pb-10">
        {status?.features?.tailscale === true && <TailscaleSettings preserve={!!s.tun_preserve_tailscale} settingsBusy={busy} onChanged={() => { void load(); refresh(); }} />}
        {web && (
          <section className="card overflow-hidden">
            <Row title={t(server ? "web.session.server" : "web.session")} hint={t(server ? "web.session.serverHint" : "web.session.hint")}>
              <button
                className="btn-ghost"
                onClick={() =>
                  api.webLogout().then(
                    () => location.assign("/login"),
                    (e) => toast.fail(e),
                  )
                }
              >
                {t("web.signOut")}
              </button>
            </Row>
          </section>
        )}
        <section className="card overflow-hidden">
          <Row title={t("backup.title")} hint={t("backup.subtitle")}>
            <button className="btn-ghost" onClick={() => goTo("backups")}>{t("backup.open")}</button>
          </Row>
          <Row title={t("onb.reopen")} hint={t("onb.reopenHint")}>
            <button
              className="btn-ghost"
              onClick={() => {
                setGuideState("active");
                goTo("home");
              }}
            >
              {t("onb.reopenButton")}
            </button>
          </Row>
        </section>
        <section>
          <h2 className="label px-1 pb-1.5">{t("set.general")}</h2>
          <div className="card overflow-hidden">
          <UpdateRow />
          <Row title={t("set.lang")} hint={t("set.lang.hint")}>
            <Segmented<LangPref>
              value={pref}
              options={[
                { value: "system", label: t("set.lang.system") },
                { value: "zh", label: "简体中文" },
                { value: "zh-TW", label: "繁體中文" },
                { value: "en", label: "English" },
              ]}
              onChange={setPref}
            />
          </Row>
          <Row title={t("set.theme")} hint={t("set.theme.hint")}>
            <Segmented
              value={theme}
              options={[
                { value: "system", label: t("set.theme.system") },
                { value: "light", label: t("set.theme.light") },
                { value: "dark", label: t("set.theme.dark") },
              ]}
              onChange={(v) => {
                setTheme(v);
                setThemeState(v);
              }}
            />
          </Row>
          <GlassRow />
          <Row title={t("set.accent")} hint={t("set.accent.hint")}>
            <div className="flex items-center gap-2" role="radiogroup" aria-label={t("set.accent")}>
              {accents.map((a) => (
                <button
                  key={a.id}
                  role="radio"
                  aria-checked={accent === a.id}
                  aria-label={t(`set.accent.${a.id}`)}
                  title={t(`set.accent.${a.id}`)}
                  onClick={() => accent !== a.id && pickAccent(a.id)}
                  data-accent-choice={a.id}
                  className={`h-6 w-6 rounded-full transition-shadow ${accent === a.id ? "shadow-[0_0_0_2px_rgb(var(--panel)),0_0_0_4px_rgb(var(--fg))]" : "hover:shadow-[0_0_0_2px_rgb(var(--panel)),0_0_0_4px_rgb(var(--line))]"}`}
                  style={{ background: `rgb(${dark ? a.dark : a.light})` }}
                />
              ))}
            </div>
          </Row>
          {server ? (
            <Row title={t("srv.title")} hint={<span data-server-note>{t("srv.hint")}</span>}>
              <button className="btn-ghost" onClick={() => goTo("devices")}>
                {t("devices.open")}
              </button>
            </Row>
          ) : (
            <Row title={t("set.login")} hint={s.launch_at_login_supported ? t("set.login.hint") : t("set.login.na")}>
              <Switch
                label={t("set.login")}
                on={!!s.launch_at_login}
                disabled={!s.launch_at_login_supported || busy}
                onChange={(v) => save({ launch_at_login: v })}
              />
            </Row>
          )}
          {s.launch_silently !== undefined && (
            <Row title={t("set.silent")} hint={t("set.silent.hint")}>
              <Switch label={t("set.silent")} on={s.launch_silently} disabled={busy} onChange={(v) => save({ launch_silently: v })} />
            </Row>
          )}
          {s.lightweight_window !== undefined && (
            <Row title={t("set.light")} hint={t("set.light.hint")}>
              <Switch label={t("set.light")} on={s.lightweight_window} disabled={busy} onChange={(v) => save({ lightweight_window: v })} />
            </Row>
          )}
          {s.menu_bar_speed !== undefined && !server && (
            <Row title={t("set.menuSpeed")} hint={t("set.menuSpeed.hint")}>
              <Switch label={t("set.menuSpeed")} on={s.menu_bar_speed} disabled={busy} onChange={(v) => save({ menu_bar_speed: v })} />
            </Row>
          )}
          {clash?.supported && (
            <Row title={t("link.clash")} hint={t("link.clashHint")}>
              <Switch label={t("link.clash")} on={clash.on} disabled={clashBusy} onChange={setClash} />
            </Row>
          )}
          {s.quick_links_trusted !== undefined && (
            <Row title={t("link.settings")} hint={t("link.settingsHint")}>
              {s.quick_links_trusted.length === 0 ? (
                <span className="text-[12px] text-muted">{t("link.none")}</span>
              ) : (
                <div className="flex flex-col items-end gap-1.5">
                  {s.quick_links_trusted.map((k) => (
                    <div key={k} className="flex items-center gap-2 text-[12px]">
                      <span>{t(`link.kind.${k}` as "link.kind.mode")}</span>
                      <button
                        className="btn-ghost h-7 px-2.5 text-[12px]"
                        disabled={busy}
                        onClick={() => save({ quick_links_trusted: s.quick_links_trusted!.filter((x) => x !== k) })}
                      >
                        {t("link.revoke")}
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </Row>
          )}
          {!server && (
            <>
            <Row
              title={t("tun.title")}
              hint={
                <>
                  {t(status?.helper_setup ? "tun.hintManual" : "tun.hint")}
                  <span className="mt-1 block">
                    <EnhancedState />
                  </span>
                </>
              }
            >
              <div className="flex items-center gap-3">
                <HelperUpdate disabled={busy} />
                <EnhancedSwitch />
              </div>
            </Row>
            {status?.features?.network_audit !== false && (
              <Row title={t("audit.title")} hint={t("audit.subtitle")}>
                <button className="btn-ghost" onClick={() => goTo("audit")}>{t("audit.open")}</button>
              </Row>
            )}
            {status?.features?.tailscale !== true && <Row title={t("audit.bypass")} hint={t("audit.bypassHint")}>
              <Switch label={t("audit.bypass")} on={!!s.tun_preserve_tailscale} disabled={busy} onChange={v => save({tun_preserve_tailscale: v})} />
            </Row>}
            </>
          )}
          <Row
            title={t("set.lan")}
            hint={
              <>
                {t("set.lan.hint")} <button className="text-accent hover:underline" onClick={() => goTo("devices")}>{t("devices.open")}</button>
                {(s.socks_listen || s.http_listen) && (
                  <span className="mt-1 block" data-lan-extra-ports>
                    {t("set.lan.extraPorts", { ports: [s.socks_listen, s.http_listen].filter(Boolean).join(", ") })}
                  </span>
                )}
              </>
            }
          >
            <Switch label={t("set.lan")} on={s.allow_lan} disabled={busy} onChange={(v) => save({ allow_lan: v })} />
          </Row>
        </div>
        </section>

        <NetworkPolicies />

        <NotificationSettings />
        <section>
          <h2 className="label px-1 pb-1.5">{t("set.network")}</h2>
          <div className="card overflow-hidden">
          <Row title={t("set.listen")} hint={t("set.listen.hint")}>
            <Field value={s.listen} label={t("set.listen")} onCommit={(v) => save({ listen: v })} />
          </Row>
          <Row title={t("set.browser")} hint={t("set.browser.hint")}>
            <Field value={s.browser_listen} label={t("set.browser")} onCommit={(v) => save({ browser_listen: v })} />
          </Row>
          <Row title={t("set.test")} hint={t("set.test.hint")}>
            <Field value={s.test_url} width="w-72" label={t("set.test")} onCommit={(v) => save({ test_url: v })} />
          </Row>
        </div>
        </section>

        <section>
          <h2 className="label px-1 pb-1.5">{t("set.dnsSection")}</h2>
          <div className="card overflow-hidden">
          <Row title={t("set.dnsRemote")} hint={t("set.dnsRemote.hint")}>
            <Field value={list(s.dns_remote)} width="w-72" label={t("set.dnsRemote")} onCommit={(v) => save({ dns_remote: parse(v) })} />
          </Row>
          <Row title={t("set.dnsDirect")} hint={t("set.dnsDirect.hint")}>
            <Field value={list(s.dns_direct)} width="w-72" label={t("set.dnsDirect")} onCommit={(v) => save({ dns_direct: parse(v) })} />
          </Row>
          <DnsHosts s={s} save={save} busy={busy} />
          <DnsResolverList s={s} save={save} busy={busy} />
          <DnsPolicyList s={s} save={save} busy={busy} />
          <DnsLookup />
        </div>
        </section>

        <details className="card overflow-hidden" data-advanced-network>
          <summary className="label cursor-pointer select-none px-5 py-2.5">{t("set.advanced")}</summary>
          <p className="border-t border-line px-5 py-2.5 text-[12px] text-muted">{t("set.advanced.hint")}</p>
          <Row title={t("set.socks")} hint={t("set.socks.hint")}>
            <Field value={s.socks_listen ?? ""} label={t("set.socks")} placeholder="127.0.0.1:7892" onCommit={(v) => save({ socks_listen: v })} />
          </Row>
          <Row title={t("set.http")} hint={t("set.http.hint")}>
            <Field value={s.http_listen ?? ""} label={t("set.http")} placeholder="127.0.0.1:7893" onCommit={(v) => save({ http_listen: v })} />
          </Row>
          <FakeIPFilter value={s.fake_ip_filter ?? []} busy={busy} save={(v) => save({ fake_ip_filter: v })} />
          <Row title={t("set.ipv6")} hint={t("set.ipv6.hint")}>
            <Switch label={t("set.ipv6")} on={s.ipv6 !== false} disabled={busy} onChange={(v) => save({ ipv6: v })} />
          </Row>
          {!server && (
            <Row
              title={t("set.ipv6AllowULA")}
              hint={
                s.ipv6 !== false ? (
                  <span className="text-warn">{t("set.ipv6AllowULA.hintOn")}</span>
                ) : !status?.tun ? (
                  t("set.ipv6AllowULA.hintTun")
                ) : (
                  t("set.ipv6AllowULA.hint")
                )
              }
            >
              <Switch label={t("set.ipv6AllowULA")} on={s.ipv6_allow_ula === true} disabled={busy} onChange={(v) => save({ ipv6_allow_ula: v })} />
            </Row>
          )}
          {!server && (
            <>
            <div className="label border-y border-line px-5 py-2" data-advanced-tun>
              {t("set.tunGroup")}
            </div>
            <Row title={t("set.tunStack")} hint={t("set.tunStack.hint")}>
              <select className="field h-8 w-40 py-0" value={s.tun_stack ?? "mixed"} disabled={busy} aria-label={t("set.tunStack")} onChange={(e) => save({ tun_stack: e.target.value })}>
                <option value="mixed">{t("set.tunStack.mixed")}</option>
                <option value="system">{t("set.tunStack.system")}</option>
                <option value="gvisor">gVisor</option>
              </select>
            </Row>
            <Row title={t("set.tunMTU")} hint={t("set.tunMTU.hint")}>
              <Field
                value={s.tun_mtu ? String(s.tun_mtu) : ""}
                label={t("set.tunMTU")}
                width="w-28"
                // Empty: the core's default; anything that is not a whole number is
                // sent as -1 so the daemon says what is allowed.
                onCommit={(v) => save({ tun_mtu: v === "" ? 0 : /^\d+$/.test(v) ? Number(v) : -1 })}
              />
            </Row>
            <Row title={t("set.tunStrict")} hint={s.tun_strict_route === false ? <span className="text-warn">{t("set.tunStrict.off")}</span> : t("set.tunStrict.hint")}>
              <Switch label={t("set.tunStrict")} on={s.tun_strict_route !== false} disabled={busy} onChange={(v) => save({ tun_strict_route: v })} />
            </Row>
            </>
          )}
        </details>
      </div>
    </>
  );
}
