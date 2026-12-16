import { useState } from "react";
import { Check, ChevronDown, Copy, MonitorSmartphone, RefreshCw } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { api, type Device } from "../api";
import { useApp } from "../state";
import { dateLocale, useT } from "../i18n";
import { bytes } from "../format";
import { PageHeader, Switch, usePoll, useToast } from "../components/ui";
import { RouteControl, useRouteChoices } from "./Apps";

const load = async () => {
  const [lan, clients] = await Promise.all([api.lan(), api.devices()]);
  return { lan, clients };
};

function endpoint(ip: string, port: number) {
  return `${ip.includes(":") ? `[${ip}]` : ip}:${port}`;
}

export default function Devices() {
  const { status, refresh } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const { data, error, reload } = usePoll(load, 4000);
  const { countries, lines } = useRouteChoices();
  const [selected, setSelected] = useState("");
  const [busy, setBusy] = useState<string>();
  const [expanded, setExpanded] = useState<string>();
  const [copied, setCopied] = useState(false);
  const lan = data?.lan;
  const address = lan?.addresses.find(a => a.ip === selected) ?? lan?.addresses[0];
  const connection = address && lan ? endpoint(address.ip, lan.port) : "";

  const enable = async (on: boolean) => {
    setBusy("lan");
    try {
      const settings = await api.settings();
      delete settings.launch_at_login;
      const ch = await api.putSettings({ ...settings, allow_lan: on });
      ch.warnings?.forEach(w => toast.fail(w));
      reload(); refresh();
    } catch (e) { toast.fail(e); } finally { setBusy(undefined); }
  };
  const route = async (device: Device, via: string) => {
    setBusy(device.ip);
    try {
      const ch = await api.routeDevice(device.ip, via);
      ch.warnings?.forEach(w => toast.fail(w));
      toast.ok(t("devices.ruleSaved")); reload(); refresh();
    } catch (e) { toast.fail(e); } finally { setBusy(undefined); }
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
  const hint = !lan?.allow_lan && lan?.listen && !lan.listen.startsWith("127.") && !lan.listen.startsWith("[::1]:") && !lan.listen.startsWith("localhost:");
  // Tailnet peers (the built-in tailnet, D8) come after the LAN devices,
  // whether or not LAN sharing is on: a route can be set before the peer
  // ever sends traffic through this computer.
  const lanDevices = data?.clients.devices.filter(d => d.source !== "tailnet") ?? [];
  const tailnetDevices = data?.clients.devices.filter(d => d.source === "tailnet") ?? [];
  const deviceRow = (d: Device) => <div key={d.ip} className="px-5 py-4" data-source={d.source ?? "lan"} data-online={d.tailnet ? String(d.tailnet.online) : undefined}>
    <div className="flex items-start justify-between gap-3">
      <div className="flex min-w-0 items-center gap-3">
        <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[28%] bg-fg/[0.06] text-muted"><MonitorSmartphone size={18} /></span>
        <div className="min-w-0"><p className="break-all font-medium">{d.name || d.ip}{d.source === "tailnet" && <span className="ml-2 rounded-full bg-fg/[0.08] px-2 py-0.5 align-middle text-[10px] font-normal text-muted">{t("devices.tailnet")}</span>}</p>{(d.name || d.mac || d.tailnet) && <p className="select-text font-mono text-[12px] text-muted">{d.tailnet ? d.tailnet.addresses.join(" · ") : `${d.name ? d.ip : ""}${d.name && d.mac ? " · " : ""}${d.mac}`}</p>}<p className="mt-0.5 text-[11px] text-muted">{d.tailnet && !d.tailnet.online ? t("devices.tailnetOffline") : d.active ? t("devices.active", { n: d.active }) : t("devices.idle")}</p></div>
      </div>
      <div className="shrink-0 text-right"><div className="text-[12px] tabular-nums">↑ {bytes(d.up)} <span className="ml-2">↓ {bytes(d.down)}</span></div><p className="mt-1 text-[10px] text-muted">{t("devices.retained")}</p></div>
    </div>
    <div className={`mt-3 ${busy ? "pointer-events-none opacity-60" : ""}`} aria-busy={busy === d.ip}>
      <RouteControl route={d.route} countries={countries} lines={lines} onChange={v => route(d, v)} wrap before={[{ value: "follow", label: t("devices.follow") }, { value: "proxy", label: t("devices.proxy") }, { value: "auto", label: t("apps.fastest"), disabled: countries.length === 0 }]} after={[{ value: "direct", label: t("apps.direct") }, { value: "reject", label: t("sites.r.reject") }]} />
    </div>
    {d.route === "custom" && <p className="mt-2 break-all text-[11px] text-muted">{t("devices.custom")}: {d.policy}</p>}
    {d.tailnet && !d.tailnet.uses_this_machine && <p className="mt-2 text-[11px] text-muted">{t("devices.tailnetHint")}</p>}
    <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted">
      <span>{t("devices.lastSeen")} · {seen(d.last_seen)}</span>
      {!!d.recent.length && <button className="flex items-center gap-1 hover:text-fg" aria-expanded={expanded === d.ip} onClick={() => setExpanded(expanded === d.ip ? undefined : d.ip)}>{t("devices.recent")}<ChevronDown size={13} className={expanded === d.ip ? "rotate-180" : ""} /></button>}
    </div>
    {expanded === d.ip && <div className="mt-3 space-y-2 border-t border-line pt-3">{d.recent.map(r => <div key={r.id} className="flex items-start justify-between gap-3 text-[11px]"><div className="min-w-0"><p className="break-all">{r.host || r.dest_ip}{r.dest_port ? `:${r.dest_port}` : ""}</p><p className="mt-0.5 break-all text-muted">{r.chain.join(" → ")} · {r.rule}</p></div><span className="shrink-0 text-muted">{seen(r.start)}</span></div>)}</div>}
  </div>;

  return <>
    <PageHeader title={t("devices.title")} subtitle={t(gw ? "devices.r.subtitle" : "devices.subtitle")}><button className="btn-ghost" onClick={reload} aria-label={t("audit.rescan")}><RefreshCw size={15} /></button></PageHeader>
    <div className="flex-1 space-y-6 overflow-y-auto px-10 pb-10">
      {error ? <div className="card space-y-2 p-5" role="alert"><p>{t("devices.loadError")}</p><button className="btn-ghost" onClick={reload}>{t("page.retry")}</button></div> : !data ? <p className="text-muted">{t("devices.loading")}</p> : null}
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
          <p className="mb-4 text-[12px] text-muted">{t("devices.trusted")}</p>
          {!lan.running && <p className="mb-4 rounded-xl bg-warn/10 px-3 py-2 text-[12px] text-warn" role="status">{t("devices.stopped")}</p>}
          {address ? <div className="flex flex-wrap items-start justify-between gap-5">
            <div className="min-w-0 flex-1 space-y-3">
              <div><label className="label mb-1 block" htmlFor="lan-address">{t("devices.address")}</label>
                <select id="lan-address" className="field max-w-full font-mono text-[12px]" value={address.ip} onChange={e => { setSelected(e.target.value); setCopied(false); }}>
                  {lan.addresses.map(a => <option key={`${a.interface}/${a.ip}`} value={a.ip}>{a.ip} · {a.interface}</option>)}
                </select>
              </div>
              <div><div className="label mb-1">{t("devices.port")}</div><span className="select-text font-mono text-[17px]">{lan.port}</span></div>
              <button className="btn-ghost" onClick={copy}>{copied ? <Check size={14} /> : <Copy size={14} />}{t("devices.copy")}</button>
            </div>
            <div className="w-[148px] shrink-0 space-y-2">
              <QRCodeSVG value={connection} size={132} marginSize={4} title={connection} className="rounded-lg bg-white" />
              <p className="text-[11px] leading-relaxed text-muted">{t("devices.qr")}</p>
            </div>
          </div> : <p className="text-muted">{t("devices.noAddress")}</p>}
          <p className="mt-4 text-[12px] leading-relaxed">{t("devices.steps")}</p>
          <p className="mt-2 text-[12px] leading-relaxed text-muted">{t("devices.limit")}</p>
        </div>}
      </section>}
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
