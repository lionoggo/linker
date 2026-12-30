import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ArrowLeft, Check, ChevronRight, Copy, ExternalLink, Laptop, Loader2, LogOut, Network, QrCode } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { api, type Change, type TailnetPeer, type TailscaleStatus } from "../api";
import { useT, type T } from "../i18n";
import { useApp } from "../state";
import { errorMessage, Modal, PageLoad, useToast } from "./ui";
import { TailnetEditor } from "./TailscaleEditor";
import { HelperHint, TailnetList, TailnetMenu } from "./TailscaleUI";

export function tailnetState(data: TailscaleStatus | undefined, coreRunning: boolean, preserve: boolean, t: T): string {
  if (preserve) return t("ts.externalMode");
  if (!data?.configured) return t("ts.notConfigured");
  if (data.error) return t("ts.statusError");
  if (!coreRunning || !data.running) return t("ts.stopped");
  if (data.state === "Running") return t("ts.connected");
  if (data.state === "NeedsLogin") return t("ts.loginRequired");
  if (data.state === "NeedsMachineAuth") return t("ts.needsApproval");
  return t("ts.starting");
}

function peerName(peer: TailnetPeer) { return peer.host_name || peer.dns_name || peer.ips?.[0] || peer.id; }
function httpURL(value?: string) { try { const u = new URL(value || ""); return ["https:", "http:"].includes(u.protocol) && !u.username && !u.password ? u.href : undefined; } catch { return undefined; } }
function Action({ icon, children, onClick, disabled, href, primary = false }: { icon: ReactNode; children: ReactNode; onClick?: () => void; disabled?: boolean; href?: string; primary?: boolean }) {
  const className = `flex min-h-11 w-full items-center justify-center gap-3 rounded-lg px-4 py-3 text-[13px] font-medium disabled:opacity-50 ${primary ? "btn-primary" : "border border-line bg-panel text-accent-ink hover:bg-fg/[0.025]"}`;
  return href && !disabled ? <a className={className} href={href} target="_blank" rel="noreferrer">{icon}{children}</a> : <button className={className} onClick={onClick} disabled={disabled}>{icon}{children}</button>;
}

export function TailscalePanel({ server, data, error, preserve, reload, onChanged, onMode, onClose, requestLogin = false, onLoginHandled }: { server: boolean; data?: TailscaleStatus; error?: unknown; preserve: boolean; reload: () => void; onChanged: (change?: Change) => void; onMode: () => void; onClose: () => void; requestLogin?: boolean; onLoginHandled?: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const { status, refresh } = useApp();
  const [view, setView] = useState<"home" | "peer" | "settings" | "qr" | "logout">("home");
  const [selection, setSelection] = useState<{ self: boolean; id?: string }>();
  const [editor, setEditor] = useState<{ data: TailscaleStatus; revision: string }>();
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string>();
  const [failure, setFailure] = useState<string>();
  const [copied, setCopied] = useState<string>();
  const [appInfo, setAppInfo] = useState<Awaited<ReturnType<typeof api.appInfo>>>();
  const [auth, setAuth] = useState<{ url: string; revision: string; policy?: string }>();
  const active = useRef(true);
  const inFlight = useRef(false);
  const autoStarted = useRef(false);
  const body = useRef<HTMLDivElement>(null);
  const homeScroll = useRef(0);
  const revision = data?.profile_revision || status?.revision || "";
  const previousRevision = useRef(revision);
  const unavailable = !!error || !!data?.error;
  const connected = !!status?.running && !!data?.configured && !!data.running && data.state === "Running" && !unavailable && !preserve;
  const needsApproval = data?.state === "NeedsMachineAuth";
  const canLogout = !!data?.configured && (!!data.joined || !!data.key_saved);
  const showDevices = !preserve && !!data?.configured && (connected || (!!data.joined && !!data.self && !["NeedsLogin", "NeedsMachineAuth"].includes(data.state || "")));
  const helperBlocked = !!status?.tun && (status.helper === "missing" || status.helper === "outdated");
  const block = preserve ? t("ts.preserveHint") : helperBlocked ? t("ts.helperHint") : status?.tun && data?.external_client ? t("ts.externalHint") : undefined;
  const loginURL = !connected && data?.configured && !preserve && !needsApproval ? httpURL(data.auth_url) || (auth?.revision === revision && auth.policy === data.policy ? auth.url : undefined) : undefined;
  const peer = selection?.self ? data?.self : data?.peers?.find((p) => p.id === selection?.id);
  useEffect(() => { active.current = true; api.appInfo().then(setAppInfo); return () => { active.current = false; }; }, []);
  useEffect(() => { if (!copied) return; const id = setTimeout(() => setCopied(undefined), 2000); return () => clearTimeout(id); }, [copied]);
  useLayoutEffect(() => { if (body.current) body.current.scrollTop = view === "home" ? homeScroll.current : 0; }, [view]);
  useEffect(() => {
    if (previousRevision.current !== revision) { setAuth(undefined); setNotice(undefined); if (view !== "settings") { setView("home"); setSelection(undefined); } homeScroll.current = 0; }
    previousRevision.current = revision;
  }, [revision, view]);
  useEffect(() => {
    if (connected) { setNotice(undefined); setAuth(undefined); if (view === "qr") setView("home"); }
    if (needsApproval && view === "qr") setView("home");
    if (data?.state === "NeedsLogin" && (view === "peer" || view === "logout")) setView("home");
  }, [connected, needsApproval, data?.state, view]);
  const go = (next: typeof view) => { if (!busy) { if (view === "home") homeScroll.current = body.current?.scrollTop ?? 0; setFailure(undefined); setView(next); } };
  const back = () => { if (!busy) { go("home"); setEditor(undefined); requestAnimationFrame(() => document.querySelector<HTMLElement>("[data-tailnet-state]")?.focus()); } };
  const close = () => { if (!busy) onClose(); };
  const copy = async (value: string) => { try { await navigator.clipboard.writeText(value); if (active.current) setCopied(value); } catch (e) { if (active.current) setFailure(errorMessage(e, t)); } };
  const act = async (op: "login" | "qr" | "copy" | "logout") => {
    const blocked = op === "logout" ? !canLogout : unavailable || !data?.configured || needsApproval || (helperBlocked && !loginURL);
    if (inFlight.current || blocked) return;
    inFlight.current = true; setBusy(true); setFailure(undefined); setNotice(t(op === "logout" ? "ts.loggingOut" : op === "login" ? "ts.openingLogin" : "ts.gettingLogin"));
    try {
      if (op === "logout") {
        const result = await api.tailscaleLogout(); if (!active.current) return;
        toast.ok(t("ts.loggedOut")); setAuth(undefined); setNotice(undefined); setView("home"); onChanged(result);
      } else {
        if (connected) { setNotice(undefined); onLoginHandled?.(); return; }
        if (!status?.running) await api.start(false);
        let url = loginURL;
        if (!url) {
          const result = await api.tailscaleLogin();
          if (result.state === "Running" || result.state === "NeedsMachineAuth") { reload(); refresh(); setNotice(undefined); onLoginHandled?.(); return; }
          url = httpURL(result.auth_url);
          if (!url) throw new Error(t("ts.authNotReady"));
        }
        if (!active.current) return;
        setAuth({ url, revision, policy: data?.policy });
        if (op === "qr") { if (view === "home") homeScroll.current = body.current?.scrollTop ?? 0; setView("qr"); setNotice(undefined); }
        else if (op === "copy") { await copy(url); setNotice(t("ts.copied")); }
        else {
          const info = appInfo ?? await api.appInfo();
          if (info?.app) { if (!info.open_url) throw new Error(t("ts.browserUnsupported")); const result = await api.openBrowser(url); if (!result.opened) throw new Error(t("reason.app.open_url_failed")); setNotice(t("ts.browserOpened")); }
          else if (info?.app === false) setNotice(t("ts.webLoginReady"));
          else throw new Error(t("page.unreachable"));
        }
        onLoginHandled?.(); reload(); refresh();
      }
    } catch (e) { if (active.current) { setNotice(undefined); setFailure(errorMessage(e, t)); onLoginHandled?.(); } }
    finally { inFlight.current = false; if (active.current) setBusy(false); }
  };
  useEffect(() => { if (!requestLogin) autoStarted.current = false; if (requestLogin && data?.configured && !preserve && !autoStarted.current && !unavailable && !needsApproval && (!helperBlocked || !!loginURL)) { autoStarted.current = true; void act("login"); } }, [requestLogin, data?.configured, preserve, unavailable, needsApproval, helperBlocked, loginURL]); // eslint-disable-line react-hooks/exhaustive-deps
  const disabled = busy || unavailable;
  const logoutBlocked = busy || !canLogout;
  const loginBlocked = disabled || (helperBlocked && !loginURL);
  const openSettings = () => { if (data && revision) { setEditor({ data, revision }); go("settings"); } };
  const openConsole = async () => { try { const result = await api.openBrowser("https://login.tailscale.com/admin/machines"); if (!result.opened) throw new Error(t("reason.app.open_url_failed")); } catch (e) { setFailure(errorMessage(e, t)); } };
  const detailRow = (label: string, value?: string, canCopy = true) => value ? <div className="flex min-h-16 items-center gap-3 border-t border-line/70 px-4 py-3 first:border-0"><div className="min-w-0 flex-1"><p className="text-[12px] text-muted">{label}{canCopy && copied === value ? ` · ${t("ts.copied")}` : ""}</p><p className="selectable mt-1 break-all text-[13px] font-medium">{value}</p></div>{canCopy && <button className="btn-icon shrink-0" onClick={() => copy(value)} aria-label={t("ts.copyValue", { name: label })}>{copied === value ? <Check size={16} className="text-good" /> : <Copy size={16} />}</button>}</div> : null;
  const selfRow = data?.self ? <button className="flex min-h-16 w-full items-center gap-3 border-t border-line/70 px-4 py-3 text-left hover:bg-fg/[0.025]" disabled={busy} aria-label={`${t("ts.thisDevice")} ${peerName(data.self)}`} onClick={() => { setSelection({ self: true }); go("peer"); }}><Laptop size={19} className="shrink-0 text-accent-ink" /><span className="min-w-0 flex-1"><span className="block truncate text-[13px] font-medium">{peerName(data.self)} · {t("ts.thisDevice")}</span><span className="mt-1 block truncate text-[12px] text-muted">{data.self.ips?.find((ip) => !ip.includes(":"))}</span></span><ChevronRight size={16} className="text-muted" /></button> : null;
  if (view === "settings" && editor) return <TailnetEditor initial={editor.data} live={data} revision={editor.revision} block={block} onClose={close} onBack={back} onChanged={() => { reload(); refresh(); }} onSaved={(change) => { back(); onChanged(change); }} />;
  const leading = view !== "home" ? <button className="btn-icon" disabled={busy} onClick={back} aria-label={t("ts.back")}><ArrowLeft size={16} /></button> : undefined;
  const title = view === "peer" && peer ? peerName(peer) : view === "qr" ? t("ts.authQR") : view === "logout" ? t("ts.logout") : t("ts.title");
  const trailing = view === "peer" && selection?.self ? <TailnetMenu disabled={busy} items={[
    { label: t("ts.networkOptions"), icon: <Network size={16} />, onClick: openSettings, disabled: disabled || !connected },
    { label: t("ts.logout"), icon: <LogOut size={16} />, onClick: () => go("logout"), disabled: logoutBlocked, danger: true },
  ]} /> : undefined;
  return <Modal title={title} side bodyClassName="bg-bg !p-5" bodyRef={body} onClose={close} leading={leading} trailing={trailing} footer={view === "logout" ? <><button className="btn-ghost" disabled={busy} onClick={() => go("peer")}>{t("route.cancel")}</button><button className="btn-primary" disabled={logoutBlocked} onClick={() => act("logout")}>{busy && <Loader2 size={13} className="animate-spin" />}{t("ts.confirmLogout")}</button></> : undefined}>
    <div className="space-y-6" data-tailscale-panel data-tailnet-view={view}>
      {notice && <p role="status" className="text-[12px] text-accent-ink" data-tailnet-notice>{notice}</p>}
      {failure && <p role="alert" className="text-[12px] text-bad">{failure}</p>}
      {unavailable && data && <div role="alert" className="space-y-2 text-[12px]"><p className="text-warn">{t("ts.statusError")}</p><button className="btn-ghost" disabled={busy} onClick={reload}>{t("ts.refresh")}</button></div>}
      {!data ? <PageLoad error={error} onRetry={reload} /> : view === "logout" ? <p className="text-[13px] leading-relaxed">{t("ts.logoutHint")}</p> : view === "qr" ? loginURL ? <div className="space-y-4 text-center"><QRCodeSVG value={loginURL} size={240} marginSize={4} className="mx-auto max-w-full rounded-xl bg-white" title={t("ts.authQR")} /><p className="text-[12px] text-muted">{t("ts.qrHint")}</p><Action icon={<ExternalLink size={16} />} href={appInfo?.app === false ? loginURL : undefined} disabled={busy} onClick={() => act("login")}>{t("ts.reopenLogin")}</Action><button className="btn-ghost" disabled={busy} onClick={() => act("copy")}>{t("ts.copyLogin")}</button></div> : <p className="text-[12px] text-muted">{t("ts.authWaiting")}</p> : view === "peer" ? peer ? <>
        {!selection?.self && <TailnetList><div className="flex min-h-12 items-center gap-2 px-4"><span className={`h-2 w-2 rounded-full ${peer.online ? "bg-good" : "bg-muted/60"}`} /><span className="text-[13px]">{t(peer.online ? "ts.online" : "ts.offline")}</span></div></TailnetList>}
        <section className="space-y-2"><h3 className="label">{t("ts.addresses")}</h3><TailnetList>{(peer.ips ?? []).filter((ip) => !ip.includes(":")).map((ip) => <div key={ip}>{detailRow("IPv4", ip)}</div>)}{detailRow(t("ts.deviceDNS"), peer.dns_name)}{!!peer.ips?.some((ip) => ip.includes(":")) && <details className="border-t border-line/70"><summary className="cursor-pointer px-4 py-3 text-[12px] text-accent-ink">{t("ts.moreAddresses")}</summary>{peer.ips.filter((ip) => ip.includes(":")).map((ip) => <div key={ip}>{detailRow("IPv6", ip)}</div>)}</details>}</TailnetList></section>
        {selection?.self && <section className="space-y-2"><h3 className="label">{t("ts.details")}</h3><TailnetList>{detailRow(t("ts.hostname"), peer.host_name, false)}{detailRow(t("ts.account"), peer.owner, false)}{!peer.owner && detailRow(t("ts.network"), data.tailnet, false)}</TailnetList></section>}
        <p className="text-[12px] leading-relaxed text-muted">{t(selection?.self ? "ts.localAddressHint" : "ts.peerAddressHint")}</p>
      </> : <p className="text-[12px] text-muted">{t("ts.peerGone")}</p> : showDevices ? <>
        <TailnetList><div className="flex min-h-16 items-center gap-3 px-4 py-3" data-tailnet-state tabIndex={-1}><span className={`h-2 w-2 shrink-0 rounded-full ${connected ? "bg-good" : "bg-warn"}`} /><div className="min-w-0"><p className="text-[13px] font-medium">{unavailable ? t("ts.statusError") : tailnetState(data, !!status?.running, preserve, t)}</p>{(data.self?.owner || data.tailnet) && <p className="mt-1 truncate text-[12px] text-muted">{data.self?.owner || data.tailnet}</p>}</div></div>
          {selfRow}
        </TailnetList>
        <section className="space-y-2"><div className="flex items-center justify-between gap-3 text-[12px] text-muted"><h3>{t("ts.otherDevices")}</h3><span>{t("ts.deviceCount", { online: String(data.peers?.filter((p) => p.online).length ?? 0), total: String(data.peers?.length ?? 0) })}</span></div>{data.peers?.length ? <TailnetList>{data.peers.map((p) => <button key={p.id} data-tailnet-peer={p.id} className="flex min-h-[70px] w-full items-center gap-3 border-t border-line/70 px-4 py-3 text-left first:border-0 hover:bg-fg/[0.025]" disabled={busy} onClick={() => { setSelection({ self: false, id: p.id }); go("peer"); }} aria-label={t("ts.viewDevice", { name: peerName(p) })}><span className={`h-2 w-2 shrink-0 rounded-full ${p.online ? "bg-good" : "bg-muted/60"}`} /><span className="min-w-0 flex-1"><span className="block truncate text-[13px] font-medium">{peerName(p)}</span><span className="mt-1 block truncate text-[12px] text-muted">{p.ips?.find((ip) => !ip.includes(":")) || p.ips?.[0]}</span></span><span className={`shrink-0 text-[11px] ${p.online ? "text-good" : "text-muted"}`}>{t(p.online ? "ts.online" : "ts.offline")}</span><ChevronRight size={16} className="shrink-0 text-muted" /></button>)}</TailnetList> : <p className="py-3 text-[13px] leading-relaxed text-muted">{t("ts.noPeers")}</p>}</section>
        <p className="text-[12px] text-muted">{t("ts.deviceListHint")}</p>
      </> : <>
        <section className="space-y-2"><h3 className="text-[18px] font-semibold">{t(needsApproval ? "ts.needsApproval" : "ts.loginTitle")}</h3><p className="text-[13px] leading-relaxed text-muted">{t(needsApproval ? "ts.approvalHint" : "ts.loginHint")}</p></section>
        <TailnetList><div className="flex min-h-14 items-center gap-3 px-4" data-tailnet-state tabIndex={-1}><span className="h-2 w-2 shrink-0 rounded-full bg-warn" /><span className="text-[13px]">{unavailable ? t("ts.statusError") : tailnetState(data, !!status?.running, preserve, t)}</span></div>{needsApproval && selfRow}</TailnetList>
        {needsApproval ? !data.config?.control_url && <Action icon={<ExternalLink size={18} />} disabled={disabled} href={appInfo?.app === false ? "https://login.tailscale.com/admin/machines" : undefined} onClick={openConsole}>{t("ts.openConsole")}</Action> : !data.configured || preserve ? <Action icon={<Network size={18} />} disabled={disabled} onClick={onMode} primary>{t("ts.enableAndLogin")}</Action> : <section className="space-y-2">
          <Action icon={busy ? <Loader2 size={18} className="animate-spin" /> : <ExternalLink size={18} />} disabled={loginBlocked} href={appInfo?.app === false ? loginURL : undefined} onClick={() => act("login")} primary>{t(failure ? "ts.retryLogin" : notice && loginURL ? "ts.reopenLogin" : "ts.openAuth")}</Action>
          <Action icon={<QrCode size={18} />} disabled={loginBlocked} onClick={() => act("qr")}>{t("ts.authQR")}</Action>
          {loginURL && <button className="btn-ghost" disabled={busy} onClick={() => act("copy")}>{t("ts.copyLogin")}</button>}
          <p className="text-[12px] leading-relaxed text-muted">{t("ts.loginBrowserHint")}</p>
        </section>}
        {helperBlocked && !loginURL && <p className="text-[12px] text-warn"><HelperHint server={server} onLeave={onClose} /></p>}
      </>}
    </div>
  </Modal>;
}
