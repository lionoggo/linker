import { Fragment, useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { Info } from "lucide-react";
import { Listeners } from "../components/Listeners";
import { hotkeyActions, HotkeySettings } from "../components/HotkeySettings";
import { NetworkPolicies } from "../components/NetworkPolicies";
import { TailscaleSettings } from "../components/TailscaleSettings";
import { api, proxyFailure, signedOut, type Settings as S } from "../api";
import { goTo, useApp } from "../state";
import { words } from "../settingsFind";
import { FindProvider, Findable, FindSection, useFound } from "../components/SettingsFind";
import { SearchToggle } from "../components/filters";
import { setGuideState } from "../onboarding";
import { useT, type LangPref } from "../i18n";
import { PageHeader, PageLoad, Segmented, Switch, useKept, useToast } from "../components/ui";
import { EnhancedState, EnhancedSwitch, HelperSetup, HelperUpdate, needsManualHelper } from "../components/Enhanced";
import { reloadUpdate, UpdateRow, useUpdatesOff } from "../components/Update";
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
    <div className="px-5 py-3.5" data-fake-ip-filter>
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
      anchor="glass"
      find={words.theme}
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

// LANAuthRows: the LAN password under "Allow LAN". Turning it on asks for
// both at once (Linker opens no LAN port without a password); once set,
// each changes on its own. The password is never read back.
function LANAuthRows({ s, busy, save }: { s: S; busy: boolean; save: (patch: Partial<S>) => Promise<boolean> }) {
  const { t } = useT();
  const on = !!s.lan_user;
  const [adding, setAdding] = useState(false);
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const [change, setChange] = useState("");
  useEffect(() => {
    if (on) setAdding(false);
  }, [on]);
  const turnOn = async () => {
    if (await save({ lan_user: user.trim(), lan_password: password })) {
      setPassword("");
      setAdding(false);
    }
  };
  const hint = (
    <>
      {t("set.lan.auth.hint")}
      {on && !s.lan_password_set && (
        <span className="mt-1 block text-warn" role="status" data-lan-auth-missing>
          {t("set.lan.auth.missing")}
        </span>
      )}
    </>
  );
  return (
    <>
      <Row anchor="lan-password" find={words.lan} title={t("set.lan.auth")} hint={hint}>
        <Switch
          label={t("set.lan.auth")}
          on={on || adding}
          disabled={busy}
          onChange={(v) => {
            if (v) setAdding(true);
            else if (adding && !on) setAdding(false);
            else save({ lan_user: "" });
          }}
        />
      </Row>
      {adding && !on && (
        <div className="space-y-2 border-b border-line/60 px-5 py-3.5" data-lan-auth-new>
          <div className="flex flex-wrap items-center gap-2">
            <input className="field w-40 font-mono text-[12px]" aria-label={t("set.lan.user")} placeholder={t("set.lan.user")} value={user} maxLength={64} autoComplete="off" spellCheck={false} onChange={(e) => setUser(e.target.value)} data-lan-user />
            <input className="field w-48 text-[12px]" type="password" aria-label={t("set.lan.password")} placeholder={t("set.lan.password")} value={password} maxLength={128} autoComplete="new-password" onChange={(e) => setPassword(e.target.value)} onKeyDown={(e) => e.key === "Enter" && user.trim() && password && turnOn()} data-lan-password />
            <button className="btn-primary h-8 text-[12px]" disabled={busy || !user.trim() || !password} onClick={turnOn}>
              {t("set.lan.auth.save")}
            </button>
            <button className="btn-ghost h-8 text-[12px]" disabled={busy} onClick={() => setAdding(false)}>
              {t("backup.cancel")}
            </button>
          </div>
          {user.includes(":") && <p className="text-[12px] text-bad">{t("set.lan.user.colon")}</p>}
        </div>
      )}
      {on && (
        <>
          <Row anchor="lan-user" find={words.lan} title={t("set.lan.user")} hint={t("set.lan.user.hint")}>
            <Field value={s.lan_user ?? ""} label={t("set.lan.user")} width="w-40" onCommit={(v) => (v ? save({ lan_user: v }) : Promise.resolve(false))} />
          </Row>
          <Row anchor="lan-password-change" find={words.lan} title={t("set.lan.password")} hint={t("set.lan.password.hint")}>
            <input
              className="field w-48 text-[12px]"
              type="password"
              aria-label={t("set.lan.password")}
              placeholder={s.lan_password_set ? t("set.lan.password.saved") : t("set.lan.password")}
              value={change}
              maxLength={128}
              autoComplete="new-password"
              disabled={busy}
              onChange={(e) => setChange(e.target.value)}
              onBlur={async () => {
                if (change && (await save({ lan_password: change }))) setChange("");
              }}
              onKeyDown={(e) => e.key === "Enter" && (e.target as HTMLInputElement).blur()}
              data-lan-password-change
            />
          </Row>
        </>
      )}
    </>
  );
}

// anchor: the row's name. Links elsewhere open Settings at it
// (goTo("settings", anchor)), whichever tab it is in.
// find: other words the search in Settings finds this row by.
function Row({ title, hint, children, anchor, find }: { title: string; hint: React.ReactNode; children: React.ReactNode; anchor: string; find?: string }) {
  const found = useFound(title, hint, find);
  return (
    <div className={`${found ? "flex" : "hidden"} items-center justify-between gap-6 border-b border-line/60 px-5 py-3.5 last:border-0`} data-anchor={anchor} data-find-row>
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
  const [on, setOn] = useKept<Record<string, boolean>>(api.notifications);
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
    <section className="card overflow-hidden" aria-label={t("set.notes")}>
      {noteKinds.map((k) => (
        <Row key={k} anchor={`note-${k}`} find={words.notes} title={t(`set.note.${k}`)} hint={t(`set.note.${k}.hint`)}>
          <Switch label={t(`set.note.${k}`)} on={!!on?.[k]} disabled={!on || busy} onChange={(v) => set(k, v)} />
        </Row>
      ))}
    </section>
  );
}

// A tab is made of cards, and a card of rows. A row that does not apply here
// (another system, a server, nothing to offer) is false or null: a card
// without rows and a tab without cards are not shown.
interface SettingsCard {
  title?: string;
  rows: ReactNode[];
  own?: boolean; // the rows draw their own cards
}
interface SettingsTab {
  id: string;
  label: string;
  note?: string; // what changing something here does, or what it is for
  risk?: boolean; // a wrong value can leave apps without a connection
  cards: SettingsCard[];
}
const filled = (c: SettingsCard) => c.rows.some(Boolean);

// The tab last open, for as long as this window lives: a new one starts on
// the first.
let lastTab = "general";

export default function Settings() {
  const { refresh, status } = useApp();
  const { t, pref, setPref } = useT();
  const toast = useToast();
  const [s, setS] = useKept<S>(api.settings);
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
  // The search in the header covers every tab: they are then listed one
  // under the other, without the rows it does not find.
  const [q, setQ] = useState("");
  const updatesOff = useUpdatesOff();
  const [helperBusy, setHelperBusy] = useState(false);
  const finding = q.trim() !== "";
  const page = useRef<HTMLDivElement>(null);
  const [none, setNone] = useState(false);
  useEffect(() => {
    if (!finding) return setNone(false);
    page.current?.scrollTo({ top: 0 });
    setNone(![...(page.current?.querySelectorAll<HTMLElement>("[data-find-row]") ?? [])].some((r) => r.offsetHeight > 0));
  }, [q, finding]);
  const [tab, setTab] = useState(lastTab);
  const openTab = (id: string) => {
    lastTab = id;
    setTab(id);
  };
  useEffect(() => {
    page.current?.scrollTo({ top: 0 });
  }, [tab, finding]);
  // A link to a row (showAnchor) says which tab the row is in.
  useEffect(() => {
    const f = (e: Event) => {
      setQ("");
      openTab((e as CustomEvent<string>).detail);
    };
    window.addEventListener("linker-settings-tab", f);
    return () => window.removeEventListener("linker-settings-tab", f);
  }, []);
  if (!s)
    return (
      <>
        <PageHeader full title={t("set.title")} subtitle={t("set.subtitle")} />
        <div className="flex-1 px-10 pb-10">
          <PageLoad shape="rows" error={loadError} onRetry={load} />
        </div>
      </>
    );

  // Every change applies at once; there is no Save button. Only what changed
  // is sent: s may be older than Linker's settings (the accent chosen above,
  // or a change made in another window), and must not undo them.
  const save = async (patch: Partial<S>): Promise<boolean> => {
    setBusy(true);
    try {
      const dnsEdit = "dns_servers" in patch || "dns_policy" in patch;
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
      const ch = await api.patchSettings(dnsEdit ? { ...patch, profile_revision: s.profile_revision } : patch);
      if (ch.summary_code !== "settings.unchanged" && ch.summary !== "settings unchanged") toast.ok(t("set.saved") + (ch.reloaded ? ` · ${t("prof.reloaded")}` : ""));
      const why = proxyFailure(ch);
      if (why) toast.fail(why);
      ch.warnings?.filter((w) => !why || !w.startsWith("system proxy:")).forEach((w) => toast.fail(w));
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

  // Who can use the extra SOCKS and HTTP ports: the compiler opens them like
  // the proxy port, to the network only with LAN access on, and then with the
  // LAN password when there is one (not at all while it is missing).
  const extraPortWho = t(!s.allow_lan ? "set.extraPort.local" : !s.lan_user ? "set.extraPort.open" : s.lan_password_set ? "set.extraPort.auth" : "set.extraPort.missing");

  // Which row is where. Every setting is in one tab only.
  const tabs: SettingsTab[] = [
    {
      id: "general",
      label: t("set.general"),
      cards: [
        {
          rows: [
            web && (
              <Row anchor="account" find={words.account} title={t(server ? "web.session.server" : "web.session")} hint={t(server ? "web.session.serverHint" : "web.session.hint")}>
                <button
                  className="btn-ghost"
                  onClick={() =>
                    api.webLogout().then(
                      () => signedOut(),
                      (e) => toast.fail(e),
                    )
                  }
                >
                  {t("web.signOut")}
                </button>
              </Row>
            ),
            <Findable anchor="version" line text={[t("set.updateReminders"), words.update]}>
              <UpdateRow />
            </Findable>,
            s.update_reminders !== undefined && !updatesOff && (
              <Row anchor="update-reminders" find={words.update} title={t("set.updateReminders")} hint={t("set.updateReminders.hint")}>
                <Switch
                  label={t("set.updateReminders")}
                  on={s.update_reminders}
                  disabled={busy}
                  onChange={async (v) => {
                    if (await save({ update_reminders: v })) reloadUpdate();
                  }}
                />
              </Row>
            ),
          ],
        },
        {
          rows: [
            <Row anchor="language" find={words.lang} title={t("set.lang")} hint={t("set.lang.hint")}>
              <Segmented<LangPref>
                compact
                value={pref}
                options={[
                  { value: "system", label: t("set.lang.system") },
                  { value: "zh", label: "简体中文" },
                  { value: "zh-TW", label: "繁體中文" },
                  { value: "en", label: "English" },
                ]}
                onChange={setPref}
              />
            </Row>,
            <Row anchor="appearance" find={words.theme} title={t("set.theme")} hint={t("set.theme.hint")}>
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
            </Row>,
            <GlassRow />,
            <Row anchor="accent" find={words.accent} title={t("set.accent")} hint={t("set.accent.hint")}>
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
            </Row>,
          ],
        },
        {
          rows: [
            <Row anchor="guide" find={words.guide} title={t("onb.reopen")} hint={t("onb.reopenHint")}>
              <button
                className="btn-ghost"
                onClick={() => {
                  setGuideState("active");
                  goTo("home");
                }}
              >
                {t("onb.reopenButton")}
              </button>
            </Row>,
          ],
        },
      ],
    },
    {
      id: "desktop",
      label: t("set.tab.desktop"),
      cards: [
        {
          rows: [
            server ? (
              <Row anchor="server" title={t("srv.title")} hint={<span data-server-note>{t("srv.hint")}</span>}>
                <button className="btn-ghost" onClick={() => goTo("devices")}>
                  {t("devices.open")}
                </button>
              </Row>
            ) : (
              <Row anchor="login" find={words.login} title={t("set.login")} hint={s.launch_at_login_supported ? t("set.login.hint") : t("set.login.na")}>
                <Switch
                  label={t("set.login")}
                  on={!!s.launch_at_login}
                  disabled={!s.launch_at_login_supported || busy}
                  onChange={(v) => save({ launch_at_login: v })}
                />
              </Row>
            ),
            s.launch_silently !== undefined && (
              <Row anchor="silent" find={words.silent} title={t("set.silent")} hint={t("set.silent.hint")}>
                <Switch label={t("set.silent")} on={s.launch_silently} disabled={busy} onChange={(v) => save({ launch_silently: v })} />
              </Row>
            ),
            s.lightweight_window !== undefined && (
              <Row anchor="free-window" find={words.light} title={t("set.light")} hint={t("set.light.hint")}>
                <Switch label={t("set.light")} on={s.lightweight_window} disabled={busy} onChange={(v) => save({ lightweight_window: v })} />
              </Row>
            ),
            s.hide_dock_icon !== undefined && (
              <Row anchor="dock" find={words.dock} title={t("set.dock")} hint={t("set.dock.hint")}>
                <Switch label={t("set.dock")} on={s.hide_dock_icon} disabled={busy} onChange={(v) => save({ hide_dock_icon: v })} />
              </Row>
            ),
            s.menu_bar_speed !== undefined && !server && (
              <Row anchor="menu-speed" find={words.menuSpeed} title={t("set.menuSpeed")} hint={t("set.menuSpeed.hint")}>
                <Switch label={t("set.menuSpeed")} on={s.menu_bar_speed} disabled={busy} onChange={(v) => save({ menu_bar_speed: v })} />
              </Row>
            ),
          ],
        },
        {
          own: true,
          rows: [
            <Findable anchor="hotkeys" text={[t("hotkey.title"), t("hotkey.hint"), ...hotkeyActions.map((a) => t(`hotkey.${a}`)), words.hotkeys]}>
              <HotkeySettings />
            </Findable>,
          ],
        },
        {
          title: t("set.links"),
          rows: [
            clash?.supported && (
              <Row anchor="clash-links" find={words.links} title={t("link.clash")} hint={t("link.clashHint")}>
                <Switch label={t("link.clash")} on={clash.on} disabled={clashBusy} onChange={setClash} />
              </Row>
            ),
            s.quick_links_trusted !== undefined && (
              <Row anchor="trusted-links" find={words.links} title={t("link.settings")} hint={t("link.settingsHint")}>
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
            ),
          ],
        },
      ],
    },
    {
      id: "connection",
      label: t("set.tab.connection"),
      note: t("set.reloads.risk"),
      risk: true,
      cards: [
        {
          rows: [
            !server && (
              <Row
                anchor="enhanced"
                find={words.tun}
                title={t("tun.title")}
                hint={
                  <>
                    {t(status?.helper_setup ? "tun.hintManual" : "tun.hint")}
                    <span className="mt-1 block">
                      <EnhancedState />
                    </span>
                    {status?.tun_needs_admin && <span className="mt-1 block">{t("tun.needsAdminBody")}</span>}
                  </>
                }
              >
                <div className="flex items-center gap-3">
                  <HelperUpdate disabled={busy} />
                  <EnhancedSwitch />
                </div>
              </Row>
            ),
            // Where a person starts the Helper by hand, the row above says how.
            !!status?.helper && status.helper !== "ready" && (server || !needsManualHelper(status)) && (
              <Findable anchor="helper" line text={["Linker Helper", t("tun.installHelper"), t("tun.upgradeHelper"), words.tun]}>
                <div className="px-5 py-3.5">
                  <HelperSetup disabled={busy} onBusyChange={setHelperBusy} />
                </div>
              </Findable>
            ),
            !server && status?.features?.tailscale !== true && (
              <Row anchor="preserve-tailscale" find={words.tailscale} title={t("audit.bypass")} hint={t("audit.bypassHint")}>
                <Switch label={t("audit.bypass")} on={!!s.tun_preserve_tailscale} disabled={busy} onChange={(v) => save({ tun_preserve_tailscale: v })} />
              </Row>
            ),
          ],
        },
        {
          title: t("set.tunGroup"),
          rows: [
            !server && (
              <Row anchor="tun-stack" find={words.stack} title={t("set.tunStack")} hint={t("set.tunStack.hint")}>
                <select className="field h-8 w-40 py-0" value={s.tun_stack ?? "mixed"} disabled={busy} aria-label={t("set.tunStack")} onChange={(e) => save({ tun_stack: e.target.value })}>
                  <option value="mixed">{t("set.tunStack.mixed")}</option>
                  <option value="system">{t("set.tunStack.system")}</option>
                  <option value="gvisor">gVisor</option>
                </select>
              </Row>
            ),
            !server && (
              <Row anchor="mtu" find={words.mtu} title={t("set.tunMTU")} hint={t("set.tunMTU.hint")}>
                <Field
                  value={s.tun_mtu ? String(s.tun_mtu) : ""}
                  label={t("set.tunMTU")}
                  width="w-28"
                  // Empty: the core's default; anything that is not a whole number is
                  // sent as -1 so the daemon says what is allowed.
                  onCommit={(v) => save({ tun_mtu: v === "" ? 0 : /^\d+$/.test(v) ? Number(v) : -1 })}
                />
              </Row>
            ),
            !server && (
              <Row anchor="strict-route" find={words.strict} title={t("set.tunStrict")} hint={s.tun_strict_route === false ? <span className="text-warn">{t("set.tunStrict.off")}</span> : t("set.tunStrict.hint")}>
                <Switch label={t("set.tunStrict")} on={s.tun_strict_route !== false} disabled={busy} onChange={(v) => save({ tun_strict_route: v })} />
              </Row>
            ),
          ],
        },
        {
          rows: [
            <Row anchor="ipv6" find={words.ipv6} title={t("set.ipv6")} hint={t("set.ipv6.hint")}>
              <Switch label={t("set.ipv6")} on={s.ipv6 !== false} disabled={busy} onChange={(v) => save({ ipv6: v })} />
            </Row>,
            !server && (
              <Row
                anchor="ipv6-ula"
                find={words.ipv6}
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
            ),
            <Row anchor="test-url" find={words.test} title={t("set.test")} hint={t("set.test.hint")}>
              <Field value={s.test_url} width="w-72" label={t("set.test")} onCommit={(v) => save({ test_url: v })} />
            </Row>,
          ],
        },
        {
          own: true,
          rows: [
            <Findable anchor="networks" text={[t("np.title"), t("np.hint"), words.networks]}>
              <NetworkPolicies />
            </Findable>,
          ],
        },
      ],
    },
    {
      id: "dns",
      label: t("set.tab.dns"),
      note: t("set.reloads.risk"),
      risk: true,
      cards: [
        {
          rows: [
            <Row anchor="dns" find={words.dns} title={t("set.dnsRemote")} hint={t("set.dnsRemote.hint")}>
              <Field value={list(s.dns_remote)} width="w-72" label={t("set.dnsRemote")} onCommit={(v) => save({ dns_remote: parse(v) })} />
            </Row>,
            s.dns_remote_detour && (
              <Row anchor="dns-detour" find={words.dns} title={t("set.dnsRemoteDetour")} hint={t("set.dnsRemoteDetour.hint")}>
                <div data-dns-remote-detour>
                  <Segmented
                    value={s.dns_remote_detour}
                    disabled={busy}
                    options={[
                      { value: "proxy", label: t("set.dnsRemoteDetour.proxy") },
                      { value: "direct", label: t("set.dnsRemoteDetour.direct") },
                    ]}
                    onChange={(v) => void save({ dns_remote_detour: v })}
                  />
                </div>
              </Row>
            ),
            <Row anchor="dns-direct" find={words.dns} title={t("set.dnsDirect")} hint={t("set.dnsDirect.hint")}>
              <Field value={list(s.dns_direct)} width="w-72" label={t("set.dnsDirect")} onCommit={(v) => save({ dns_direct: parse(v) })} />
            </Row>,
            <Findable anchor="hosts" line text={[t("set.dns.hosts"), t("set.dns.hosts.hint"), words.hosts]}>
              <DnsHosts s={s} save={save} busy={busy} />
            </Findable>,
            <Findable anchor="dns-resolvers" line text={[t("set.dns.resolvers"), t("set.dns.resolvers.hint"), words.dns]}>
              <DnsResolverList s={s} save={save} busy={busy} />
            </Findable>,
            <Findable anchor="dns-policy" line text={[t("set.dns.policy"), t("set.dns.policy.hint"), words.dns]}>
              <DnsPolicyList s={s} save={save} busy={busy} />
            </Findable>,
            <Findable anchor="dns-lookup" line text={[t("set.dns.lookup"), t("set.dns.lookup.hint"), words.dns]}>
              <DnsLookup />
            </Findable>,
          ],
        },
        {
          rows: [
            <Findable anchor="fake-ip" text={[t("set.fakeIPFilter"), t("set.fakeIPFilter.hint"), words.fakeip]}>
              <FakeIPFilter value={s.fake_ip_filter ?? []} busy={busy} save={(v) => save({ fake_ip_filter: v })} />
            </Findable>,
          ],
        },
      ],
    },
    {
      id: "sharing",
      label: t("set.tab.sharing"),
      note: t("set.reloads"),
      cards: [
        {
          rows: [
            <Row
              anchor="lan"
              find={words.lan}
              title={t("set.lan")}
              hint={
                <>
                  {t("set.lan.hint")} <button className="text-accent hover:underline" onClick={() => goTo("devices")}>{t("devices.open")}</button>
                  {(s.socks_listen || s.http_listen) && (
                    <span className="mt-1 block" data-lan-extra-ports>
                      {t(s.lan_user ? "set.lan.extraPortsAuth" : "set.lan.extraPorts", { ports: [s.socks_listen, s.http_listen].filter(Boolean).join(", ") })}
                    </span>
                  )}
                </>
              }
            >
              <Switch label={t("set.lan")} on={s.allow_lan} disabled={busy} onChange={(v) => save({ allow_lan: v })} />
            </Row>,
            s.allow_lan && s.lan_user !== undefined && <LANAuthRows s={s} busy={busy} save={save} />,
          ],
        },
        // Last: its list of devices can grow without moving anything.
        {
          own: true,
          rows: [
            status?.features?.tailscale === true && (
              <Findable anchor="tailscale" text={["Tailscale", words.tailscale]}>
                <TailscaleSettings visible={finding || tab === "sharing"} preserve={!!s.tun_preserve_tailscale} settingsBusy={busy || helperBusy} server={server} onChanged={() => { void load(); refresh(); }} />
              </Findable>
            ),
          ],
        },
      ],
    },
    {
      id: "ports",
      label: t("set.tab.ports"),
      note: t("set.reloads.risk"),
      risk: true,
      cards: [
        {
          rows: [
            <Row anchor="port" find={words.ports} title={t("set.listen")} hint={t("set.listen.hint")}>
              <Field value={s.listen} label={t("set.listen")} onCommit={(v) => save({ listen: v })} />
            </Row>,
            <Row anchor="browser-port" find={words.ports} title={t("set.browser")} hint={t("set.browser.hint")}>
              <Field value={s.browser_listen} label={t("set.browser")} onCommit={(v) => save({ browser_listen: v })} />
            </Row>,
            <Row anchor="socks-port" find={words.ports} title={t("set.socks")} hint={t("set.socks.hint", { who: extraPortWho })}>
              <Field value={s.socks_listen ?? ""} label={t("set.socks")} placeholder="127.0.0.1:7892" onCommit={(v) => save({ socks_listen: v })} />
            </Row>,
            <Row anchor="http-port" find={words.ports} title={t("set.http")} hint={t("set.http.hint", { who: extraPortWho })}>
              <Field value={s.http_listen ?? ""} label={t("set.http")} placeholder="127.0.0.1:7893" onCommit={(v) => save({ http_listen: v })} />
            </Row>,
          ],
        },
        {
          rows: [
            <Findable anchor="listeners" text={[t("lis.title"), words.listeners]}>
              <Listeners />
            </Findable>,
          ],
        },
      ],
    },
    {
      id: "notifications",
      label: t("set.notes"),
      note: t("set.notes.hint"),
      cards: [{ own: true, rows: [<NotificationSettings />] }],
    },
  ];
  const offered = tabs.filter((x) => x.cards.some(filled));
  const current = offered.some((x) => x.id === tab) ? tab : offered[0].id;

  return (
    <>
      <PageHeader full title={t("set.title")} subtitle={t("set.subtitle")}>
        <SearchToggle value={q} onChange={setQ} placeholder={t("set.find")} hotkey />
      </PageHeader>
      {!finding && (
        <div className="shrink-0 px-10 pb-4">
          <Segmented tabs="settings-tab" compact label={t("set.tabs")} value={current} onChange={openTab} options={offered.map((x) => ({ value: x.id, label: x.label }))} />
        </div>
      )}
      <FindProvider q={q}>
        <div ref={page} className="flex-1 space-y-8 overflow-y-auto px-10 pb-10" data-finding={finding || undefined}>
          {none && (
            <div className="flex flex-col items-center gap-2 py-16 text-center text-[13px]" data-find-none>
              <p className="text-muted">{t("set.find.none", { q: q.trim() })}</p>
              <button className="btn-ghost" onClick={() => setQ("")}>
                {t("loc.clearSearch")}
              </button>
            </div>
          )}
          {/* Every tab stays in the page, hidden or not: what is typed but
              not saved yet is still there after a look at another one. */}
          {offered.map((x) => (
            <div
              key={x.id}
              role={finding ? "group" : "tabpanel"}
              aria-label={x.label}
              hidden={!finding && x.id !== current}
              className="space-y-4"
              data-settings-panel={x.id}
            >
              {finding && <h2 className="px-1 text-[14px] font-semibold">{x.label}</h2>}
              {x.note && (
                <p className="flex items-start gap-1.5 px-1 text-[12px] text-muted" data-settings-note data-find-hide>
                  {x.risk && <Info size={13} className="mt-0.5 shrink-0 text-warn" aria-hidden="true" />}
                  {x.note}
                </p>
              )}
              {x.cards.map((c, i) => {
                if (!filled(c)) return null;
                const rows = <FindSection text={`${x.label} ${c.title ?? ""}`}>{c.rows.map((r, j) => r && <Fragment key={j}>{r}</Fragment>)}</FindSection>;
                if (c.own) return <Fragment key={i}>{rows}</Fragment>;
                return (
                  <section key={i}>
                    {c.title && <h2 className="label px-1 pb-1.5">{c.title}</h2>}
                    <div className="card overflow-hidden">{rows}</div>
                  </section>
                );
              })}
            </div>
          ))}
        </div>
      </FindProvider>
    </>
  );
}
