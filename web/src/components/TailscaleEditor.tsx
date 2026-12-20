import { useEffect, useState } from "react";
import { ArrowLeft, ChevronRight, Loader2 } from "lucide-react";
import { api, LinkerError, type Change, type TailscaleStatus } from "../api";
import { useT } from "../i18n";
import { errorMessage, Modal, Switch, useToast } from "./ui";
import { TailnetList } from "./TailscaleUI";

export function TailnetEditor({ initial, live, revision, block, onClose, onBack, onSaved, onChanged }: { initial: TailscaleStatus; live?: TailscaleStatus; revision: string; block?: string; onClose: () => void; onBack: () => void; onSaved: (change?: Change) => void; onChanged: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const config = initial.config ?? {};
  const [screen, setScreen] = useState<"network" | "sharing">("network");
  const [acceptRoutes, setAcceptRoutes] = useState(!!config.accept_routes);
  const [shareRoutes, setShareRoutes] = useState(!!config.advertise_routes?.length);
  const [routes, setRoutes] = useState(config.advertise_routes?.join("\n") ?? "");
  const [offerExit, setOfferExit] = useState(!!config.advertise_exit_node);
  const [clearLegacy, setClearLegacy] = useState(false);
  const [exit, setExit] = useState(initial.exit_node_want);
  const [source, setSource] = useState(initial.exit_node_from);
  const [exitBusy, setExitBusy] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const [stale, setStale] = useState(false);
  useEffect(() => { if (live) { setExit(live.exit_node_want); setSource(live.exit_node_from); } }, [live?.exit_node_want, live?.exit_node_from]); // eslint-disable-line react-hooks/exhaustive-deps
  const advertised = shareRoutes ? routes.split(/[,\s]+/).filter(Boolean) : [];
  const dirty = acceptRoutes !== !!config.accept_routes || shareRoutes !== !!config.advertise_routes?.length || offerExit !== !!config.advertise_exit_node || JSON.stringify(advertised) !== JSON.stringify(config.advertise_routes ?? []) || clearLegacy;
  const invalid = shareRoutes && !advertised.length ? t("ts.routeRequired") : offerExit && !!exit ? t("ts.exitConflict") : undefined;
  const disabled = busy || exitBusy;
  const blocked = block || invalid || (stale ? t("ts.staleSettings") : undefined);
  const back = () => { if (!disabled) { if (screen === "sharing") setScreen("network"); else onBack(); } };
  const save = async () => {
    if (!dirty || disabled || blocked) return;
    setBusy(true); setFailure(undefined);
    try {
      const change = await api.setTailscale({ config: { ...config, accept_routes: acceptRoutes, advertise_routes: advertised, advertise_exit_node: offerExit, ...(offerExit ? { exit_node: "" } : {}), ...(clearLegacy ? { allow_local_ports: [] } : {}) }, profile_revision: revision, dry_run: false });
      toast.ok(t("ts.settingsSaved")); onSaved(change);
    } catch (e) { setFailure(errorMessage(e, t)); if (e instanceof LinkerError && e.body.error === "conflict") setStale(true); }
    finally { setBusy(false); }
  };
  const changeExit = async (peer: string) => {
    if (disabled || peer === exit || block) return;
    setExitBusy(true); setFailure(undefined);
    try { await api.tailscaleExitNode(peer); setExit(peer); setSource("chosen"); toast.ok(t("ts.exitApplied")); onChanged(); }
    catch (e) { setFailure(errorMessage(e, t)); }
    finally { setExitBusy(false); }
  };
  const peers = (live?.peers ?? initial.peers ?? []).filter((p) => p.exit_node_option);
  const running = (live ?? initial).running && (live ?? initial).state === "Running";
  const toggle = (label: string, hint: string, value: boolean, change: (v: boolean) => void, locked = false) => <div className="flex min-h-20 items-center gap-4 px-4 py-4"><div className="min-w-0 flex-1"><p className="text-[13px] font-medium">{label}</p><p className="mt-1 text-[12px] leading-relaxed text-muted">{hint}</p></div><Switch label={label} on={value} disabled={disabled || !!block || locked} onChange={(v) => { change(v); setFailure(undefined); }} /></div>;
  return <Modal title={t(screen === "network" ? "ts.networkOptions" : "ts.shareNetwork")} side bodyClassName="bg-bg" onClose={() => { if (!disabled) onClose(); }} leading={<button className="btn-icon" disabled={disabled} onClick={back} aria-label={t("ts.back")}><ArrowLeft size={16} /></button>} footer={dirty ? <><button className="btn-ghost" disabled={disabled} onClick={onBack}>{t("route.cancel")}</button><button className="btn-primary" disabled={disabled || !!blocked} onClick={save} data-tailscale-save>{busy && <Loader2 size={13} className="animate-spin" />}{t("ts.applyNetwork")}</button></> : undefined}>
    <div className="space-y-6" data-tailscale-editor data-tailnet-options-view={screen}>
      {screen === "network" ? <>
        <p className="text-[13px] text-muted">{t("ts.optionalHint")}</p>
        <section className="space-y-2"><h3 className="text-[13px] font-medium">{t("ts.internetViaPeer")}</h3><TailnetList>
          {peers.length || exit ? <div className="space-y-2 px-4 py-3"><label className="block text-[12px] text-muted" htmlFor="tailnet-exit">{t("ts.exitDevice")}</label><select id="tailnet-exit" className="field w-full" aria-label={t("ts.exitDevice")} disabled={disabled || !running || !!block || offerExit} value={exit} onChange={(e) => void changeExit(e.target.value)}>
            <option value="">{t("ts.noExit")}</option>{exit && !peers.some((p) => (p.ips?.[0] || p.dns_name || p.host_name) === exit) && <option value={exit}>{exit}</option>}{peers.map((p) => <option key={p.id} value={p.ips?.[0] || p.dns_name || p.host_name || ""} disabled={!p.online}>{p.host_name || p.dns_name || p.ips?.[0]}{p.online ? "" : ` · ${t("ts.offline")}`}</option>)}
          </select>{exitBusy && <p className="text-[12px] text-muted" role="status">{t("ts.applyingExit")}</p>}</div> : <div className="px-4 py-4"><p className="text-[13px]">{t("ts.noExit")}</p><p className="mt-1 text-[12px] text-muted">{t("ts.noExitPeers")}</p></div>}
        </TailnetList><p className="text-[12px] leading-relaxed text-muted">{t("ts.exitScope")}</p>{source === "network_policy" && <p className="text-[12px] text-accent-ink">{t("ts.exitPolicy")}</p>}{(live ?? initial).exit_node_error && <p role="alert" className="text-[12px] text-warn">{t("ts.exitUnavailable")}</p>}{offerExit && <p className="text-[12px] text-muted">{t("ts.advertisingHint")}</p>}</section>
        <TailnetList>{toggle(t("ts.acceptRoutesSimple"), t("ts.acceptRoutesHint"), acceptRoutes, setAcceptRoutes)}</TailnetList>
        <section className="space-y-2"><TailnetList><button className="flex min-h-16 w-full items-center gap-3 px-4 py-3 text-left hover:bg-fg/[0.025]" disabled={disabled} onClick={() => setScreen("sharing")}><span className="min-w-0 flex-1"><span className="block text-[12px] text-muted">{t("ts.shareNetwork")}</span><span className="mt-1 block text-[13px] font-medium">{t(shareRoutes || offerExit ? "ts.sharingConfigured" : "ts.sharingOff")}</span></span><ChevronRight size={16} className="text-muted" /></button></TailnetList><p className="text-[12px] text-muted">{t("ts.shareHint")}</p></section>
        {!!config.allow_local_ports?.length && <section className="space-y-2 text-[12px]"><p className="text-muted">{t("ts.legacyAccess")}</p>{clearLegacy ? <p className="text-warn">{t("ts.defaultAccessHint")}</p> : <button className="btn-ghost" disabled={disabled || !!block} onClick={() => setClearLegacy(true)}>{t("ts.restoreAccess")}</button>}</section>}
      </> : <>
        <TailnetList>{toggle(t("ts.shareLAN"), t("ts.shareLANHint"), shareRoutes, setShareRoutes)}{shareRoutes && <label className="block border-t border-line/70 px-4 py-3 text-[12px] font-medium">{t("ts.localSubnets")}<textarea className="field mt-2 h-24 w-full resize-y font-mono text-[12px]" aria-label={t("ts.localSubnets")} value={routes} disabled={disabled || !!block} onChange={(e) => { setRoutes(e.target.value); setFailure(undefined); }} placeholder="192.168.50.0/24" spellCheck={false} /></label>}</TailnetList>
        <TailnetList>{toggle(t("ts.offerInternet"), t("ts.offerInternetHint"), offerExit, setOfferExit, !!exit && !offerExit)}</TailnetList>
        {!!exit && <p className="text-[12px] text-muted">{t("ts.exitConflictHint")}</p>}
        {(shareRoutes || offerExit) && <p className="text-[12px] leading-relaxed text-muted">{t("ts.approvalRequired")}</p>}
      </>}
      {dirty && <p className="text-[12px] leading-relaxed text-warn">{t("ts.networkApplyImpact")}</p>}
      {blocked && <p role="alert" className="text-[12px] text-warn">{blocked}</p>}{failure && <p role="alert" className="text-[12px] text-bad">{failure}</p>}
      {stale && <button className="btn-ghost" disabled={disabled} onClick={onBack}>{t("ts.reloadSettings")}</button>}
    </div>
  </Modal>;
}
