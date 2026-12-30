import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronRight, Loader2 } from "lucide-react";
import { api, type Change, type TailscaleSet, type TailscaleStatus } from "../api";
import { useT, type T } from "../i18n";
import { words } from "../settingsFind";
import { useApp } from "../state";
import { useFound } from "./SettingsFind";
import { errorMessage, Modal, Segmented, usePoll, useToast } from "./ui";
import { TailscalePanel, tailnetState, type TailnetDevice } from "./TailscalePanel";
import { DeviceRow, HelperHint, HelperNeeded, onlineFirst } from "./TailscaleUI";

// The card names this many devices; the panel has them all.
const SHOWN = 5;
// Devices from a read older than this are not shown as they are now.
const STALE_AFTER = 10_000;

type Mode = "builtin" | "external" | "off";
const modeHints = { off: "ts.hintOff", external: "ts.hintExternal", builtin: "ts.hintBuiltin" } as const;

// tailscaleFind is what the search in Settings finds the card by. Its
// devices are not settings and are left out.
export const tailscaleFind = (t: T) => [t("ts.title"), t("ts.modeExternal"), t("ts.modeBuiltin"), t("ts.accountRow"), words.tailscale];

function ModeChange({ mode, from, request, block, side, onClose, onSaved, onConflict }: { mode: Mode; from: Mode; request: TailscaleSet; block?: ReactNode; side: boolean; onClose: () => void; onSaved: (change: Change) => void; onConflict: () => void }) {
  const { t } = useT();
  // Off from external mode only stops preserving the external client.
  const offLabel = from === "external" ? "ts.stopPreserving" : "ts.disable";
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const apply = async () => {
    if (busy || block) return;
    setBusy(true); setFailure(undefined);
    try { onSaved(await api.setTailscale({ ...request, dry_run: false })); }
    catch (e) { setFailure(errorMessage(e, t)); onConflict(); }
    finally { setBusy(false); }
  };
  return <Modal title={t(mode === "builtin" ? "ts.chooseBuiltin" : mode === "external" ? "ts.chooseExternal" : offLabel)} side={side} onClose={() => { if (!busy) onClose(); }} footer={<>
    <button className="btn-ghost" disabled={busy} onClick={onClose}>{t("route.cancel")}</button>
    <button className="btn-primary" disabled={busy || !!block} onClick={apply} data-tailscale-mode-save>{busy && <Loader2 size={13} className="animate-spin" />}{t(mode === "builtin" ? "ts.enableAndLogin" : mode === "external" ? "ts.useExternal" : offLabel)}</button>
  </>}><div className="space-y-3 text-[13px]" data-tailscale-mode-confirm>
    <p>{t(mode === "builtin" ? "ts.builtinHint" : mode === "external" ? "ts.externalModeHint" : from === "external" ? "ts.stopPreservingHint" : "ts.disableHint")}</p>
    <p className="text-[12px] text-muted">{t("ts.modeImpact")}</p>
    {block && <p role="alert" className="text-warn">{block}</p>}{failure && <p role="alert" className="text-bad">{failure}</p>}
  </div></Modal>;
}

// useTailnet reads the tailnet's status while the card can be seen (shown).
// fresh: the last read is recent enough to say which devices are online.
// Reading starts nothing: not the core, not a login.
function useTailnet(shown: boolean) {
  const [fresh, setFresh] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>();
  useEffect(() => () => clearTimeout(timer.current), []);
  const read = useCallback(async () => {
    const status = await api.tailscale();
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setFresh(false), STALE_AFTER);
    setFresh(true);
    return status;
  }, []);
  return { ...usePoll(read, 3000, !shown, api.tailscale), fresh };
}

// CardRow looks like the rows of the other cards in Settings.
function CardRow({ title, hint, children }: { title: string; hint: ReactNode; children: ReactNode }) {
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

// visible: the card's tab is open, or a search lists every tab.
// onChanged reads the settings again and ends when they are there.
export function TailscaleSettings({ visible, preserve, settingsBusy, server, onChanged }: { visible: boolean; preserve: boolean; settingsBusy: boolean; server: boolean; onChanged: () => Promise<unknown> }) {
  const { t } = useT();
  const toast = useToast();
  const { status, refresh } = useApp();
  const [loginAfterMode, setLoginAfterMode] = useState(false);
  const [panel, setPanel] = useState(false);
  const [device, setDevice] = useState<TailnetDevice>(); // the panel starts with its details
  const card = useRef<HTMLElement>(null);
  const opener = useRef<HTMLElement | null>(null); // has the focus again when the panel or the confirmation closes
  const accountButton = useRef<HTMLButtonElement>(null);
  const shown = useFound(...tailscaleFind(t)) && visible;
  const [mode, setMode] = useState<{ mode: Mode; request: TailscaleSet }>();
  // The mode just saved, until both reads that tell it (the tailnet's and the
  // settings) are newer: between the two they would say "off".
  const [saved, setSaved] = useState<{ mode: Mode; before?: TailscaleStatus; settings: boolean }>();
  const { data, error, fresh, reload } = useTailnet(shown || panel || !!mode);
  useEffect(() => {
    if (saved?.settings && data !== saved.before) setSaved(undefined);
  }, [saved, data]);
  // A failed read leaves no usable configuration. A status error from a
  // successful read still carries the configuration and its revision:
  // mode changes do not need the endpoints to be healthy.
  const loadFailed = !!error || !data;
  const unavailable = loadFailed || !!data?.error;
  const busy = settingsBusy || !!mode;
  const current: Mode = saved?.mode ?? (data?.configured ? "builtin" : preserve ? "external" : "off");
  const live = current === "builtin" && !!status?.running && !!data?.running && data.state === "Running" && !unavailable;
  const loggedOut = !live && data?.state !== "NeedsMachineAuth" && (!data?.joined || data.state === "NeedsLogin");
  const revision = data?.profile_revision || status?.revision;
  const configurable = !!data && !!revision && !loadFailed;
  // Only opens the confirmation: the mode changes when that is saved.
  const choose = (next: Mode) => {
    if (!configurable || busy || next === current) return;
    setMode({ mode: next, request: { profile_revision: revision, ...(next === "builtin" ? { config: { ...data.config }, preserve_external: false } : { off: true, preserve_external: next === "external" }) } });
  };
  const changed = () => { reload(); refresh(); return onChanged(); };
  const helperBlocked = !!status?.tun && (status.helper === "missing" || status.helper === "outdated");
  const block = mode?.mode === "builtin" ? helperBlocked ? <HelperHint server={server} onLeave={() => { setMode(undefined); setPanel(false); }} /> : status?.tun && data?.external_client ? t("ts.externalHint") : undefined : undefined;
  const others = onlineFirst(data?.peers);
  const total = others.length + (data?.self ? 1 : 0);
  // Without a device the panel starts with the list, or with the login.
  const open = (from: HTMLElement, d?: TailnetDevice) => {
    opener.current = from;
    setDevice(d);
    setLoginAfterMode(!d && loggedOut);
    setPanel(true);
  };
  const refocus = () => requestAnimationFrame(() => {
    const back = [opener.current, accountButton.current, card.current?.querySelector<HTMLElement>('[aria-pressed="true"]')];
    back.find((el) => el?.isConnected)?.focus();
  });
  const onSaved = (next: Mode) => {
    toast.ok(t("ts.modeChanged"));
    if (next === "builtin") {
      opener.current = null; // the panel then closes on the Account row's button
      setDevice(undefined); setLoginAfterMode(true); setPanel(true);
    } else { setPanel(false); refocus(); }
    setMode(undefined);
    setSaved({ mode: next, before: data, settings: false });
    void changed().finally(() => setSaved((was) => was && { ...was, settings: true }));
  };
  const account = current === "builtin" && !!data?.configured;
  const problem = unavailable && (!!error || !!data) && (
    <span className="text-warn" role="status" data-tailscale-problem>
      {data ? t("ts.statusError") : t("page.loadFailed", { reason: errorMessage(error, t) })}{" "}
      <button className="text-accent hover:underline" disabled={busy} onClick={reload}>{t(data ? "ts.refresh" : "page.retry")}</button>
    </span>
  );
  return <section className="space-y-4" aria-label={t("ts.title")} data-tailscale-settings ref={card}>
    <div className="card overflow-hidden">
      <CardRow title={t("ts.title")} hint={<>
        {data ? <span data-tailscale-hint={current}>{t(modeHints[current])}</span> : !error && <span role="status">{t("page.loading")}</span>}
        {problem && !account && <span className="mt-1 block first:mt-0">{problem}</span>}
        <HelperNeeded server={server} />
      </>}>
        {/* Safari does not focus a button that is clicked: keep which it was. */}
        <div onClickCapture={(e) => { opener.current = (e.target as HTMLElement).closest("button"); }}>
          <Segmented<Mode | "">
            label={t("ts.title")}
            value={data ? current : ""}
            disabled={busy || !configurable}
            options={[
              { value: "off", label: t("ts.modeOff") },
              { value: "external", label: t("ts.modeExternal") },
              { value: "builtin", label: t("ts.modeBuiltin") },
            ]}
            onChange={(v) => v && choose(v)}
          />
        </div>
      </CardRow>
      {account && <CardRow title={t("ts.accountRow")} hint={<span className="flex items-baseline gap-2">
        <span className={`h-2 w-2 shrink-0 rounded-full ${live ? "bg-good" : unavailable ? "bg-warn" : "bg-muted/60"}`} />
        {problem || <span className="min-w-0 break-words" data-tailscale-summary>{tailnetState(data, !!status?.running, false, t)}{live && data.self?.owner ? ` · ${data.self.owner}` : ""}</span>}
      </span>}>
        <button className="btn-ghost" aria-label={t(loggedOut ? "ts.openAuth" : "ts.manage")} disabled={busy || panel || !configurable} onClick={(e) => open(e.currentTarget)} data-tailscale-open ref={accountButton}>{t(loggedOut ? "ts.logIn" : "ts.manageShort")}</button>
      </CardRow>}
    </div>
    {/* A search is for settings: it leaves the devices out. */}
    {live && !preserve && <div className="card overflow-hidden [&>button]:px-5" data-tailscale-devices data-find-hide>
      {!fresh ? <p className="flex min-h-16 items-center px-5 text-[12px] text-muted" role="status">{t("page.loading")}</p> : <>
        {data.self && <DeviceRow peer={data.self} self online disabled={busy} onOpen={(from) => open(from, { self: true })} />}
        {others.slice(0, SHOWN - (data.self ? 1 : 0)).map((p) => <DeviceRow key={p.id} peer={p} online={!!p.online} disabled={busy} onOpen={(from) => open(from, { self: false, id: p.id })} />)}
        {!others.length && <p className="border-t border-line/70 px-5 py-3.5 text-[12px] text-muted first:border-0">{t("ts.noPeers")}</p>}
        {/* Manage opens the same list: this is only for what is not shown. */}
        {total > SHOWN && <button className="flex min-h-11 w-full items-center justify-between gap-3 border-t border-line/70 py-2 text-left text-[13px] font-medium text-accent-ink hover:bg-fg/[0.025]" disabled={busy || panel} onClick={(e) => open(e.currentTarget)} data-tailscale-all>{t("ts.openAll", { n: total })}<ChevronRight size={16} className="shrink-0 text-muted" /></button>}
      </>}
    </div>}
    {panel && !mode && <TailscalePanel device={device} server={server} data={data} error={error} preserve={preserve} reload={reload} onChanged={() => void changed()} requestLogin={loginAfterMode} onLoginHandled={() => setLoginAfterMode(false)} onClose={() => { setPanel(false); refocus(); }} onMode={() => choose("builtin")} />}
    {mode && <ModeChange mode={mode.mode} from={current} request={mode.request} block={block} side={panel} onClose={() => { setMode(undefined); if (!panel) refocus(); }} onConflict={() => void changed()} onSaved={() => onSaved(mode.mode)} />}
  </section>;
}
