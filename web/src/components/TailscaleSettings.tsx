import { useRef, useState } from "react";
import { ChevronRight, ExternalLink, Loader2, Network, Power } from "lucide-react";
import { api, type Change, type TailscaleSet } from "../api";
import { useT } from "../i18n";
import { useApp } from "../state";
import { errorMessage, Modal, PageLoad, usePoll, useToast } from "./ui";
import { HelperSetup } from "./Enhanced";
import { TailscalePanel, tailnetState } from "./TailscalePanel";
import { TailnetMenu } from "./TailscaleUI";

type Mode = "builtin" | "external" | "off";

function ModeChange({ mode, from, request, block, side, onClose, onSaved, onConflict }: { mode: Mode; from: Mode; request: TailscaleSet; block?: string; side: boolean; onClose: () => void; onSaved: (change: Change) => void; onConflict: () => void }) {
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

export function TailscaleSettings({ preserve, settingsBusy, onChanged }: { preserve: boolean; settingsBusy: boolean; onChanged: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const { status, refresh } = useApp();
  const { data, error, reload } = usePoll(api.tailscale, 3000);
  const openButton = useRef<HTMLButtonElement>(null);
  const [loginAfterMode, setLoginAfterMode] = useState(false);
  const [panel, setPanel] = useState(false);
  const [helperBusy, setHelperBusy] = useState(false);
  const [mode, setMode] = useState<{ mode: Mode; request: TailscaleSet }>();
  // A failed read leaves no usable configuration. A status error from a
  // successful read still carries the configuration and its revision:
  // mode changes do not need the endpoints to be healthy.
  const loadFailed = !!error || !data;
  const unavailable = loadFailed || !!data?.error;
  const busy = settingsBusy || helperBusy || !!mode;
  const current: Mode = data?.configured ? "builtin" : preserve ? "external" : "off";
  const live = current === "builtin" && !!status?.running && !!data?.running && data.state === "Running" && !unavailable;
  const revision = data?.profile_revision || status?.revision;
  const configurable = !!data && !!revision && !loadFailed;
  const choose = (next: Mode) => {
    if (!configurable || busy || next === current) return;
    setMode({ mode: next, request: { profile_revision: revision, ...(next === "builtin" ? { config: { ...data.config }, preserve_external: false } : { off: true, preserve_external: next === "external" }) } });
  };
  const changed = () => { reload(); refresh(); onChanged(); };
  const helperBlocked = !!status?.tun && (status.helper === "missing" || status.helper === "outdated");
  const block = mode?.mode === "builtin" ? helperBlocked ? t("ts.helperHint") : status?.tun && data?.external_client ? t("ts.externalHint") : undefined : undefined;
  const open = () => {
    if (current === "off") choose("builtin");
    else if (current === "external") choose("builtin");
    else { setLoginAfterMode(!live && data?.state !== "NeedsMachineAuth" && !data?.joined); setPanel(true); }
  };
  return <section className="card" aria-label={t("ts.title")} data-tailscale-settings>
    <div className="flex items-center justify-between gap-3 px-5 pt-4"><div className="flex items-center gap-2 font-medium"><Network size={17} />{t("ts.title")}</div><TailnetMenu disabled={busy || panel || !configurable} items={[
      { label: t(current === "external" ? "ts.chooseBuiltin" : "ts.chooseExternal"), icon: <ExternalLink size={16} />, onClick: () => choose(current === "external" ? "builtin" : "external") },
      // Off is reachable from both modes: in external mode it also stops
      // preserving the external client (the old Settings switch is gone).
      ...(current !== "off" ? [{ label: t(current === "external" ? "ts.stopPreserving" : "ts.disable"), icon: <Power size={16} />, onClick: () => choose("off") }] : []),
    ]} /></div>
    <div className="flex flex-wrap items-center justify-between gap-3 px-5 pb-4 pt-3">
      {!data ? <PageLoad error={error} onRetry={reload} /> : <div className="flex min-w-0 items-center gap-2 text-[12px]"><span className={`h-2 w-2 shrink-0 rounded-full ${live ? "bg-good" : unavailable ? "bg-warn" : "bg-muted/60"}`} /><span className="truncate" data-tailscale-summary>{unavailable ? t("ts.statusError") : tailnetState(data, !!status?.running, preserve, t)}{live && data.self?.owner ? ` · ${data.self.owner}` : ""}</span></div>}
      <button className="btn-primary shrink-0" disabled={busy || panel || !data || loadFailed || !revision} onClick={open} data-tailscale-open ref={openButton}>{t(current === "external" ? "ts.chooseBuiltin" : live || data?.joined || data?.state === "NeedsMachineAuth" ? "ts.open" : "ts.openAuth")}<ChevronRight size={14} /></button>
      {data && unavailable && <button className="btn-ghost" disabled={busy} onClick={reload}>{t("ts.refresh")}</button>}
    </div>
    {status?.helper && status.helper !== "ready" && <div className="px-5 pb-4"><HelperSetup disabled={busy || panel} onBusyChange={setHelperBusy} /></div>}
    {panel && !mode && <TailscalePanel data={data} error={error} preserve={preserve} reload={reload} onChanged={changed} requestLogin={loginAfterMode} onLoginHandled={() => setLoginAfterMode(false)} onClose={() => { setPanel(false); requestAnimationFrame(() => openButton.current?.focus()); }} onMode={() => choose("builtin")} />}
    {mode && <ModeChange mode={mode.mode} from={current} request={mode.request} block={block} side={panel} onClose={() => setMode(undefined)} onConflict={changed} onSaved={() => { toast.ok(t("ts.modeChanged")); if (mode.mode === "builtin") { setLoginAfterMode(true); setPanel(true); } else setPanel(false); setMode(undefined); changed(); }} />}
  </section>;
}
