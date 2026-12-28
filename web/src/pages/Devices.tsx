import { GoneBadge } from "../components/GoneLine";
import { useState } from "react";
import { Check, ChevronDown, Copy, Eye, EyeOff, MonitorSmartphone, Pencil, RefreshCw } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { api, type Device, type LAN, type GatewayPowerHold } from "../api";
import { goTo, useApp } from "../state";
import { chain, dateLocale, type Key, useT } from "../i18n";
import { bytes } from "../format";
import { PageHeader, PageLoad, Switch, usePoll, useToast } from "../components/ui";
import { RouteControl, useRouteChoices } from "./Apps";

const load = async () => {
  const [lan, clients] = await Promise.all([api.lan(), api.devices()]);
  return { lan, clients };
};

// subnet is a.b.c.d/prefix of an IPv4 address's network.
function subnet(ip: string, prefix: number) {
  const n = ip.split(".").reduce((v, p) => v * 256 + Number(p), 0);
  const net = prefix ? n - (n % 2 ** (32 - prefix)) : 0;
  return `${[24, 16, 8, 0].map(b => Math.floor(net / 2 ** b) % 256).join(".")}/${prefix}`;
}

const REASONS = ["unsupported", "router_mode", "offline", "public_network", "no_lan_address", "core_stopped", "helper_outdated", "forwarding_failed"];

// GatewayCard is gateway mode on this computer: devices that set it as
// their gateway and DNS go through enhanced mode (docs/lan-devices.md).
function GatewayCard({ g, busy, onSet, onTUN, onPower }: { g: NonNullable<LAN["desktop_gateway"]>; busy: boolean; onSet: (on: boolean) => void; onTUN: () => void; onPower: (key: "keep_awake" | "keep_lid_awake", on: boolean) => void }) {
  const { t } = useT();
  const toast = useToast();
  const [pick, setPick] = useState("");
  const addr = g.addresses?.find(a => a.ip === pick) ?? g.addresses?.[0];
  const copy = async (v: string) => {
    try { await navigator.clipboard.writeText(v); toast.ok(t("devices.copied")); } catch { toast.fail(t("devices.copyFailed")); }
  };
  const powerRow = (key: "keep_awake" | "keep_lid_awake", p?: GatewayPowerHold) => p && <div className="space-y-1 border-t border-line pt-3">
    <div className="flex items-center justify-between gap-4"><span className="text-[13px]">{t(`devices.g.${key}`)}</span><Switch label={t(`devices.g.${key}`)} on={p.enabled} disabled={busy || !p.supported} onChange={on => onPower(key, on)} /></div>
    <p className="text-[12px] text-muted" role="status">{t(`devices.g.power.${p.reason === "restore_failed" ? "failed" : p.held ? "held" : ["off", "gateway_inactive", "unsupported", "helper_outdated", "already_disabled", "failed", "recovery_unknown", "pending"].includes(p.reason ?? "") ? p.reason : "failed"}` as Key)}{p.detail && <span className="block select-text">{p.detail}</span>}</p>
    {key === "keep_lid_awake" && <p className="text-[12px] leading-relaxed text-warn">{t("devices.g.lidWarning")}</p>}
  </div>;
  const row = (label: string, value: string, hint?: string) => <div className="flex items-baseline justify-between gap-3 py-2">
    <span className="text-[12px] text-muted">{label}</span>
    <span className="min-w-0 text-end"><span className="select-text break-all font-mono text-[13px]">{value}</span>{hint && <span className="block text-[11px] text-muted">{hint}</span>}</span>
  </div>;
  return <section className="card overflow-hidden" data-testid="desktop-gateway">
    <div className="flex items-center justify-between gap-4 border-b border-line px-5 py-3.5">
      <h2 className="font-semibold">{t("devices.g.title")}</h2>
      <Switch label={t("devices.g.title")} on={g.enabled} disabled={busy || !g.supported} onChange={onSet} />
    </div>
    <div className="space-y-3 px-5 py-4">
      {!g.enabled ? <>
        <p className="text-muted">{t("devices.g.off")}</p>
        <p className="text-[12px] text-warn">{t("devices.g.trust")}</p>
        <button className="btn-primary" disabled={busy || !g.supported} onClick={() => onSet(true)}>{t("devices.g.enable")}</button>
      </> : g.reason === "needs_tun" ? <div className="space-y-2 rounded-xl bg-warn/10 px-3 py-2.5 text-[12px] text-warn" role="status">
        <p>{t("devices.g.needsTun")}</p>
        <button className="btn-primary h-8 text-[12px]" disabled={busy} onClick={onTUN}>{t("devices.g.tunOn")}</button>
      </div> : !g.active ? <p className="rounded-xl bg-warn/10 px-3 py-2 text-[12px] text-warn" role="status">
        {REASONS.includes(g.reason ?? "") ? t(`devices.g.why.${g.reason}` as Key, { detail: g.detail ?? "" }) : t("devices.g.why.core_stopped")}
      </p> : addr && <>
        <p>{t("devices.g.active")}</p>
        {(g.addresses?.length ?? 0) > 1 && <select className="field max-w-full font-mono text-[12px]" aria-label={t("devices.address")} value={addr.ip} onChange={e => setPick(e.target.value)}>
          {g.addresses!.map(a => <option key={a.ip} value={a.ip}>{a.ip} · {g.interface}</option>)}
        </select>}
        <div className="divide-y divide-line rounded-xl border border-line px-3">
          {row(t("devices.g.ip"), "", t("devices.g.ipHint", { subnet: subnet(addr.ip, addr.prefix) }))}
          {row(t("devices.g.mask"), addr.netmask)}
          {row(t("devices.g.router"), addr.ip)}
          {g.dns ? row(t("devices.g.dns"), addr.ip) : row(t("devices.g.dns"), "", t("devices.g.dnsOther"))}
        </div>
        <button className="btn-ghost" onClick={() => copy(addr.ip)}><Copy size={14} />{t("devices.g.copy")}</button>
        {g.dns_error && <p className="rounded-xl bg-warn/10 px-3 py-2 text-[12px] text-warn" role="status">{t("devices.g.dnsError", { error: g.dns_error })}</p>}
      </>}
      {powerRow("keep_awake", g.keep_awake)}
      {g.keep_lid_awake?.supported && powerRow("keep_lid_awake", g.keep_lid_awake)}
      {g.enabled && <>
        <p className="text-[12px] leading-relaxed text-muted">{t("devices.g.limits")}</p>
        <p className="text-[12px] leading-relaxed text-warn">{t("devices.g.trust")}</p>
      </>}
    </div>
  </section>;
}

function endpoint(ip: string, port: number) {
  return `${ip.includes(":") ? `[${ip}]` : ip}:${port}`;
}

export default function Devices() {
  const { status, refresh } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const { data, error, reload } = usePoll(load, 4000);
  const { countries, lines, groups } = useRouteChoices();
  const [selected, setSelected] = useState("");
  const [busy, setBusy] = useState<string>();
  const [expanded, setExpanded] = useState<string>();
  const [copied, setCopied] = useState(false);
  const [editing, setEditing] = useState<string>();
  const [deviceName, setDeviceName] = useState("");
  const lan = data?.lan;
  const address = lan?.addresses.find(a => a.ip === selected) ?? lan?.addresses[0];
  const connection = address && lan ? endpoint(address.ip, lan.port) : "";
  // With a LAN password: its username, and the password only once shown
  // (fetched then with secrets, never polled). The QR carries both, so it
  // waits too.
  const auth = lan?.auth;
  const [shown, setShown] = useState<{ user: string; password: string }>();
  const password = shown && auth && shown.user === auth.username ? shown.password : undefined;
  const qr = auth ? (password !== undefined ? `http://${encodeURIComponent(auth.username)}:${encodeURIComponent(password)}@${connection}` : "") : connection;
  const reveal = async () => {
    if (password !== undefined) return setShown(undefined);
    try {
      const a = (await api.lan(true)).auth;
      if (a) setShown({ user: a.username, password: a.password });
    } catch (e) { toast.fail(e); }
  };

  const enable = async (on: boolean) => {
    setBusy("lan");
    try {
      const ch = await api.patchSettings({ allow_lan: on });
      ch.warnings?.forEach(w => toast.fail(w));
      reload(); refresh();
    } catch (e) { toast.fail(e); } finally { setBusy(undefined); }
  };
  const route = async (device: Device, via: string) => {
    setBusy(device.id ?? device.ip);
    try {
      const ch = await api.routeDevice(device.ip, via, device.mac);
      ch.warnings?.forEach(w => toast.fail(w));
      toast.ok(t("devices.ruleSaved")); reload(); refresh();
    } catch (e) { toast.fail(e); } finally { setBusy(undefined); }
  };
  const saveName = async (d: Device) => {
    setBusy(d.id ?? d.ip);
    try { await api.nameDevice(d.ip, deviceName, d.mac); setEditing(undefined); reload(); }
    catch(e) { toast.fail(e); } finally { setBusy(undefined); }
  };
  const bind = async (d: Device, ip = d.address_rule || d.ip) => {
    setBusy(d.id ?? d.ip);
    try { await api.routeDevice(ip, "", d.mac || d.bind_mac, true); reload(); refresh(); toast.ok(t("devices.ruleSaved")); }
    catch(e) { toast.fail(e); } finally { setBusy(undefined); }
  };
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(connection);
      setCopied(true); toast.ok(t("devices.copied"));
      setTimeout(() => setCopied(false), 1800);
    } catch { toast.fail(t("devices.copyFailed")); }
  };
  const seen = (iso?: string) => iso ? new Date(iso).toLocaleString(dateLocale(lang), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }) : t("devices.notRecent");
  const gw = lan?.gateway?.supported || lan?.gateway?.enabled ? lan.gateway : undefined; // a router
  const ifaces = gw?.interfaces.join(", ") ?? "";
  const setGateway = async (on: boolean) => {
    setBusy("gateway");
    try {
      const ch = await api.setGateway(on);
      ch.warnings?.forEach(w => toast.fail(w));
      reload(); refresh();
    } catch (e) { toast.fail(e); } finally { setBusy(undefined); }
  };
  const dgw = !gw && lan?.desktop_gateway?.supported ? lan.desktop_gateway : undefined;
  const setDesktopGateway = async (on: boolean) => {
    setBusy("desktop-gateway");
    try {
      const ch = await api.setLANGateway(on);
      ch.warnings?.forEach(w => toast.fail(w));
      reload(); refresh();
    } catch (e) { toast.fail(e); } finally { setBusy(undefined); }
  };
  const setGatewayPower = async (key: "keep_awake" | "keep_lid_awake", on: boolean) => {
    setBusy("gateway-power");
    try { await api.setGatewayPower({ [key]: on }); reload(); refresh(); }
    catch (e) { toast.fail(e); } finally { setBusy(undefined); }
  };
  const tunOn = async () => {
    setBusy("tun");
    try {
      const ch = await api.setTUN(true);
      ch.warnings?.forEach(w => toast.fail(w));
      reload(); refresh();
    } catch (e) { toast.fail(e); } finally { setBusy(undefined); }
  };
  const hint = !lan?.allow_lan && lan?.listen && !lan.listen.startsWith("127.") && !lan.listen.startsWith("[::1]:") && !lan.listen.startsWith("localhost:");
  // Tailnet peers (the built-in tailnet, D8) come after the LAN devices,
  // whether or not LAN sharing is on: a route can be set before the peer
  // ever sends traffic through this computer.
  const lanDevices = data?.clients.devices.filter(d => d.source !== "tailnet") ?? [];
  const tailnetDevices = data?.clients.devices.filter(d => d.source === "tailnet") ?? [];
  const deviceRow = (d: Device) => { const id = d.id ?? d.ip; return <div key={id} className="px-5 py-4" data-source={d.source ?? "lan"} data-online={d.tailnet ? String(d.tailnet.online) : undefined}>
    <div className="flex items-start justify-between gap-3">
      <div className="flex min-w-0 items-center gap-3">
        <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[28%] bg-fg/[0.06] text-muted"><MonitorSmartphone size={18} /></span>
        <div className="min-w-0"><p className="flex flex-wrap items-center gap-1.5 font-medium"><span className="break-all">{d.name || d.ip || d.mac}</span>{!d.tailnet && <button className="shrink-0 rounded p-0.5 text-muted hover:text-fg" aria-label={t("devices.name")} title={t("devices.name")} onClick={() => { setEditing(id); setDeviceName(d.custom_name ? d.name ?? "" : ""); }}><Pencil size={12} /></button>}{d.source === "tailnet" && <span className="rounded-full bg-fg/[0.08] px-2 py-0.5 align-middle text-[10px] font-normal text-muted">{t("devices.tailnet")}</span>}</p>{(d.name || d.mac || d.tailnet) && <p className="select-text font-mono text-[12px] text-muted">{d.tailnet ? d.tailnet.addresses.join(" · ") : `${d.name ? d.ip : ""}${d.name && d.mac ? " · " : ""}${d.mac}`}</p>}<p className="mt-0.5 text-[11px] text-muted">{d.tailnet && !d.tailnet.online ? t("devices.tailnetOffline") : d.active ? t("devices.active", { n: d.active }) : t("devices.idle")}</p></div>
      </div>
      <div className="shrink-0 text-end"><div className="text-[12px] tabular-nums">↑ {bytes(d.up)} <span className="ms-2">↓ {bytes(d.down)}</span></div><p className="mt-1 text-[10px] text-muted">{t("devices.retained")}</p></div>
    </div>
    <div className={`mt-3 ${busy ? "pointer-events-none opacity-60" : ""}`} aria-busy={busy === id}>
      {!d.mac && d.bind_mac ? <p className="text-[12px] text-muted">{t("devices.legacyIP")}{d.policy ? ` · ${d.policy}` : ""}</p> : <RouteControl route={d.route} countries={countries} lines={lines} groups={groups} onChange={v => route(d, v)} wrap before={[{ value: "follow", label: t("devices.follow") }, { value: "proxy", label: t("devices.proxy") }, { value: "auto", label: t("apps.fastest"), disabled: countries.length === 0 }]} after={[{ value: "direct", label: t("apps.direct") }, { value: "reject", label: t("sites.r.reject") }]} />}
    </div>
    {d.mac && <p className="mt-2 select-text break-all font-mono text-[11px] text-muted">{d.addresses?.join(" · ") || t("devices.noCurrentAddress")}</p>}
    {d.mac && d.address_rules?.map(r => <div key={r.ip} className="mt-2 text-[12px] text-muted"><p>{t("devices.addressRule", {ip:r.ip, policy:r.policy})}</p>{r.gone && r.gone.line !== d.gone?.line && <GoneBadge gone={r.gone}/>}<button className="btn-ghost mt-1" disabled={!!busy} onClick={() => bind(d,r.ip)}>{t("devices.bindMAC", {mac:d.mac!})}</button></div>)}
    {!d.mac && d.bind_mac && d.policy && <button className="btn-ghost mt-2" disabled={!!busy} onClick={() => bind(d)}>{t("devices.bindMAC", {mac:d.bind_mac})}</button>}
    {editing === id ? <form className="mt-2 flex gap-2" onSubmit={e => {e.preventDefault(); void saveName(d);}}>
      <input className="field min-w-0 flex-1" aria-label={t("devices.name")} maxLength={80} value={deviceName} onChange={e=>setDeviceName(e.target.value)} />
      <button className="btn-primary" disabled={!!busy}>{t("devices.saveName")}</button>
      <button type="button" className="btn-ghost" onClick={()=>setEditing(undefined)}>{t("devices.cancelName")}</button>
    </form> : null}
    {d.route === "custom" && d.policy && <p className="mt-2 break-all text-[11px] text-muted">{t("devices.custom")}: {d.policy}</p>}
    {d.gone && <div className="mt-2"><GoneBadge gone={d.gone} /></div>}
    {d.tailnet && !d.tailnet.uses_this_machine && <p className="mt-2 text-[11px] text-muted">{t("devices.tailnetHint")}</p>}
    <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted">
      <span>{t("devices.lastSeen")} · {seen(d.last_seen)}</span>
      {!!d.recent.length && <button className="flex items-center gap-1 hover:text-fg" aria-expanded={expanded === id} onClick={() => setExpanded(expanded === id ? undefined : id)}>{t("devices.recent")}<ChevronDown size={13} className={expanded === id ? "rotate-180" : ""} /></button>}
    </div>
    {expanded === id && <div className="mt-3 space-y-2 border-t border-line pt-3">{d.recent.map(r => <div key={r.id} className="flex items-start justify-between gap-3 text-[11px]"><div className="min-w-0"><p className="break-all">{r.host || r.dest_ip}{r.dest_port ? `:${r.dest_port}` : ""}</p><p className="mt-0.5 break-all text-muted">{chain(r.chain)} · {r.rule}</p></div><span className="shrink-0 text-muted">{seen(r.start)}</span></div>)}</div>}
  </div>; };

  return <>
    <PageHeader title={t("devices.title")} subtitle={t(gw ? "devices.r.subtitle" : "devices.subtitle")}><button className="btn-ghost" onClick={reload} aria-label={t("audit.rescan")}><RefreshCw size={15} /></button></PageHeader>
    <div className="flex-1 space-y-6 overflow-y-auto px-10 pb-10">
      {error ? <div className="card space-y-2 p-5" role="alert"><p>{t("devices.loadError")}</p><button className="btn-ghost" onClick={reload}>{t("page.retry")}</button></div> : !data ? <PageLoad onRetry={reload} /> : null}
      {gw && !error && <section className="card overflow-hidden">
        <div className="flex items-center justify-between gap-4 border-b border-line px-5 py-3.5">
          <h2 className="font-semibold">{t("devices.r.title")}</h2>
          <Switch label={t("devices.r.title")} on={gw.enabled} disabled={!!busy || !gw.supported} onChange={setGateway} />
        </div>
        <div className="space-y-3 px-5 py-4">
          <p className={gw.enabled ? "" : "text-muted"}>{t(gw.enabled ? "devices.r.on" : "devices.r.off", { ifaces })}</p>
          {gw.enabled && !lan?.running && <p className="rounded-xl bg-warn/10 px-3 py-2 text-[12px] text-warn" role="status">{t("devices.r.stopped")}</p>}
          {gw.enabled && !gw.lan_dns && <div className="rounded-xl bg-warn/10 px-3 py-2 text-[12px] text-warn" role="status">
            <p>{t("devices.r.dns")}</p>
            <code className="selectable mt-1.5 block break-all font-mono text-[11px] text-fg">uci set linker.main.lan_dns=1; uci commit linker; /etc/init.d/linker restart</code>
          </div>}
          {!gw.enabled && <button className="btn-primary" disabled={!!busy || !gw.supported} onClick={() => setGateway(true)}>{t("devices.r.enable")}</button>}
        </div>
      </section>}
      {lan && !gw && !error && <section className="card overflow-hidden">
        <div className="flex items-center justify-between gap-4 border-b border-line px-5 py-3.5">
          <h2 className="font-semibold">{t("devices.connect")}</h2>
          <Switch label={t("set.lan")} on={lan.allow_lan} disabled={!!busy} onChange={enable} />
        </div>
        {!lan.allow_lan ? <div className="space-y-3 px-5 py-4">
          <p className="text-muted">{t("devices.off")}</p>
          <p className="text-[12px] text-muted">{t("devices.trusted")}</p>
          {hint && <p className="text-[12px] text-warn">{t("devices.wildcard")}</p>}
          <button className="btn-primary" disabled={!!busy} onClick={() => enable(true)}>{t("devices.enable")}</button>
        </div> : <div className="px-5 py-4">
          <p className="mb-4 text-[12px] text-muted">{t(auth ? "devices.trustedAuth" : "devices.trusted")}</p>
          {auth && !auth.password_set && <p className="mb-4 rounded-xl bg-warn/10 px-3 py-2 text-[12px] text-warn" role="status" data-lan-auth-missing>{t("devices.authMissing")} <button className="underline" onClick={() => goTo("settings", "lan")}>{t("devices.authSet")}</button></p>}
          {!lan.running && <p className="mb-4 rounded-xl bg-warn/10 px-3 py-2 text-[12px] text-warn" role="status">{t("devices.stopped")}</p>}
          {address ? <div className="flex flex-wrap items-start justify-between gap-5">
            <div className="min-w-0 flex-1 space-y-3">
              <div><label className="label mb-1 block" htmlFor="lan-address">{t("devices.address")}</label>
                <select id="lan-address" className="field max-w-full font-mono text-[12px]" value={address.ip} onChange={e => { setSelected(e.target.value); setCopied(false); }}>
                  {lan.addresses.map(a => <option key={`${a.interface}/${a.ip}`} value={a.ip}>{a.ip} · {a.interface}</option>)}
                </select>
              </div>
              <div><div className="label mb-1">{t("devices.port")}</div><span className="select-text font-mono text-[17px]">{lan.port}</span></div>
              {auth && <div className="flex flex-wrap gap-x-8 gap-y-3" data-lan-auth>
                <div><div className="label mb-1">{t("devices.user")}</div><span className="select-text font-mono text-[15px]">{auth.username}</span></div>
                {auth.password_set && <div><div className="label mb-1">{t("devices.password")}</div><span className="flex items-center gap-2"><span className={`font-mono text-[15px] ${password !== undefined ? "select-text" : "tracking-widest text-muted"}`} data-lan-password-shown={password !== undefined || undefined}>{password ?? "••••••••"}</span>
                  <button className="rounded p-1 text-muted hover:text-fg" onClick={reveal} aria-label={t(password !== undefined ? "devices.hidePassword" : "devices.showPassword")} title={t(password !== undefined ? "devices.hidePassword" : "devices.showPassword")} data-lan-reveal>{password !== undefined ? <EyeOff size={14} /> : <Eye size={14} />}</button></span></div>}
              </div>}
              <button className="btn-ghost" onClick={copy}>{copied ? <Check size={14} /> : <Copy size={14} />}{t("devices.copy")}</button>
            </div>
            <div className="w-[148px] shrink-0 space-y-2">
              {qr ? <QRCodeSVG value={qr} size={132} marginSize={4} title={auth ? undefined : connection} className="rounded-lg bg-white" data-lan-qr={auth ? "auth" : "plain"} />
                : <button className="flex h-[132px] w-[132px] flex-col items-center justify-center gap-1.5 rounded-lg border border-dashed border-line text-[11px] text-muted hover:text-fg disabled:opacity-50" disabled={!auth?.password_set} onClick={reveal} data-lan-qr-hidden><Eye size={16} />{t("devices.qrShow")}</button>}
              <p className="text-[11px] leading-relaxed text-muted [overflow-wrap:anywhere]">{t(auth ? "devices.qrAuth" : "devices.qr")}</p>
            </div>
          </div> : <p className="text-muted">{t("devices.noAddress")}</p>}
          <p className="mt-4 text-[12px] leading-relaxed">{t(auth ? "devices.stepsAuth" : "devices.steps")}</p>
          {auth && <p className="mt-2 text-[12px] leading-relaxed text-muted" data-lan-auth-scope>{t("devices.authScope")}</p>}
          <p className="mt-2 text-[12px] leading-relaxed text-muted">{t("devices.limit")}</p>
        </div>}
      </section>}
      {dgw && !error && <GatewayCard g={dgw} busy={!!busy} onSet={setDesktopGateway} onTUN={tunOn} onPower={setGatewayPower} />}
      {data && <section className="space-y-3">
        <div className="px-1"><h2 className="font-semibold">{t(gw ? "devices.r.clients" : "devices.clients")} <span className="ml-1 text-muted">{lanDevices.length}</span></h2><p className="mt-1 text-[12px] leading-relaxed text-muted">{t(gw ? "devices.r.scope" : "devices.scope")}</p></div>
        {status?.running && status.mode !== "rule" && <p className="px-1 text-[12px] text-warn">{t("devices.mode")}</p>}
        {!lanDevices.length ? <div className="card flex items-start gap-3 p-5"><MonitorSmartphone size={22} className="shrink-0 text-muted" /><div><p className="font-medium">{t(gw ? "devices.r.empty" : "devices.empty")}</p><p className="mt-1 text-[12px] text-muted">{t(gw ? "devices.r.emptyHint" : "devices.emptyHint")}</p></div></div> : <div className="card divide-y divide-line overflow-hidden">
          {lanDevices.map(deviceRow)}
        </div>}
        <p className="px-1 text-[11px] leading-relaxed text-muted">{t("devices.precedence")}</p>
      </section>}
      {data && !!tailnetDevices.length && <section className="space-y-3">
        <div className="px-1"><h2 className="font-semibold">{t("devices.tailnet")} <span className="ml-1 text-muted">{tailnetDevices.length}</span></h2></div>
        <div className="card divide-y divide-line overflow-hidden">
          {tailnetDevices.map(deviceRow)}
        </div>
      </section>}
    </div>
  </>;
}
