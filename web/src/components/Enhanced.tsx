import { useState } from "react";
import { api, type NetworkAuditReport, type Status } from "../api";
import { goTo, useApp } from "../state";
import { useT } from "../i18n";
import { errorMessage, Modal, Switch, useToast } from "./ui";

// EnhancedSwitch turns enhanced mode (TUN) on and off. Turning it on the
// first time installs the Linker Helper, which makes macOS ask for the
// administrator password; the switch says so while it waits.
export function EnhancedSwitch() {
  const { status, refresh } = useApp();
  const { t } = useT();
  const toast = useToast();
  const [busy, setBusy] = useState<"check" | "on" | "off">();
  const [plan, setPlan] = useState<NetworkAuditReport>();
  // Where Linker cannot install the helper itself, it must be started by
  // hand first: until it answers, the switch cannot turn enhanced mode on.
  const blocked = needsManualHelper(status);
  const available = !!status?.helper && (!blocked || !!status?.tun);
  const apply = async (on: boolean) => {
    setBusy(on ? "on" : "off");
    try {
      await api.setTUN(on);
      toast.ok(t(on ? "tun.on" : "tun.off"));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(undefined);
      refresh();
    }
  };
  // Before turning it on, a quick read-only check: when another tunnel or
  // Tailscale could clash, say so first; otherwise just turn it on.
  const set = async (on: boolean) => {
    if (!on) return apply(false);
    setBusy("check");
    let r: NetworkAuditReport | undefined;
    try {
      r = await api.networkAudit([], true);
    } catch {
      toast.fail(t("audit.preflightUnavailable"));
    }
    setBusy(undefined);
    // Where the check does not exist (it is macOS only), say nothing: it
    // did not fail, there is just nothing to check.
    const warn = r?.findings?.some((f) => f.severity === "warning") || r?.known_software?.includes("tailscale");
    if (r && warn) setPlan(r);
    else apply(true);
  };
  return (
    <>
      <span className="flex shrink-0 items-center gap-2">
        {busy && (
          <span className="whitespace-nowrap text-[11.5px] text-muted" title={busy === "on" ? t("tun.installingHint") : undefined}>
            {t(busy === "check" ? "audit.scanning" : busy === "off" ? "tun.stopping" : "tun.installing")}
          </span>
        )}
        <Switch label={t("tun.title")} on={busy === "on" ? true : busy === "off" ? false : !!status?.tun} disabled={!available || !!busy || !!plan} onChange={set} />
      </span>
      {plan && (
        <Modal
          title={t("audit.planTitle")}
          onClose={() => setPlan(undefined)}
          footer={
            <>
              {status?.features?.network_audit !== false && (
                <button
                  className="btn-ghost mr-auto"
                  onClick={() => {
                    setPlan(undefined);
                    goTo("audit");
                  }}
                >
                  {t("audit.open")}
                </button>
              )}
              <button className="btn-ghost" autoFocus onClick={() => setPlan(undefined)}>
                {t("audit.cancel")}
              </button>
              <button
                className="btn-primary"
                onClick={() => {
                  setPlan(undefined);
                  apply(true);
                }}
              >
                {t("audit.continue")}
              </button>
            </>
          }
        >
          <p className="text-[13px] leading-relaxed text-muted">{t("audit.planBody")}</p>
          {plan.known_software?.includes("tailscale") && <p className="mt-3 text-[13px] text-warn">{t("audit.planLimits")}</p>}
        </Modal>
      )}
    </>
  );
}

// needsManualHelper: the helper is not ready and Linker cannot install it,
// so a person has to start it (status.helper_setup says how).
export function needsManualHelper(status?: Status) {
  return !!status?.helper_setup && !!status.helper && status.helper !== "ready";
}

// EnhancedState is one line about the helper under the switch; where the
// helper must be started by hand, the command to run.
export function EnhancedState({ busy }: { busy?: boolean }) {
  const { status } = useApp();
  const { t } = useT();
  if (busy) return <span>{t("tun.installing")}</span>;
  if (!status?.helper) return <span>{t("tun.na")}</span>;
  if (needsManualHelper(status) && status.helper_setup) {
    const setup = status.helper_setup;
    return (
      <span className="block">
        <span className="block">{t(status.helper === "outdated" ? "tun.manualOutdated" : "tun.manualMissing")}</span>
        <code className="selectable mt-1 inline-block rounded-md bg-fg/[0.06] px-1.5 py-0.5 font-mono text-[11.5px] text-fg">{setup.command}</code>
        <span className="mt-1 block">{t(setup.mode === "run" ? "tun.manualRun" : "tun.manualInstall")}</span>
      </span>
    );
  }
  const key = status.helper === "ready" ? (status.helper_update ? "tun.helperUpdateAvailable" : "tun.helperReady") : status.helper === "outdated" ? "tun.helperOutdated" : "tun.helperMissing";
  return <span>{t(key)}</span>;
}

// The existing installer can update an already active Helper without
// asking the person to toggle enhanced mode. Manual daemons show their
// own setup command instead of invoking an unavailable installer.
// useHelperInstall installs or upgrades the Linker Helper. Installing it
// restarts the Helper, which also stops a core running inside it: what was
// running before comes back once the Helper reports the core gone.
function useHelperInstall(disabled: boolean | undefined, onBusyChange: (busy: boolean) => void) {
  const { status, refresh } = useApp();
  const { t } = useT();
  const toast = useToast();
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const install = async () => {
    if (busy || disabled) return;
    const wasRunning = !!status?.running;
    // Only a proxy Linker set: never take over another app's.
    const systemProxy = !!status?.system_proxy?.owned;
    setBusy(true); onBusyChange(true); setFailure(undefined);
    try {
      const installed = await api.installHelper();
      if (wasRunning && !installed.running) await api.start(systemProxy);
      setConfirm(false); toast.ok(t("tun.helperReady"));
    } catch (e) { setFailure(errorMessage(e, t)); toast.fail(e); }
    finally { setBusy(false); onBusyChange(false); refresh(); }
  };
  const dialog = (label: string) => confirm && <Modal title={label} onClose={() => { if (!busy) setConfirm(false); }} footer={<>
    <button className="btn-ghost" disabled={busy} onClick={() => setConfirm(false)}>{t("route.cancel")}</button>
    <button className="btn-primary" disabled={busy || disabled} onClick={install}>{t(busy ? "tun.helperInstalling" : "tun.confirmHelper")}</button>
  </>}><p className="text-[12px] leading-relaxed">{t("tun.helperInstallHint")}</p>{failure && <p role="alert" className="mt-3 text-[12px] text-bad">{failure}</p>}</Modal>;
  return { busy, open: () => setConfirm(true), dialog };
}

export function HelperSetup({ disabled, onBusyChange }: { disabled?: boolean; onBusyChange: (busy: boolean) => void }) {
  const { status } = useApp();
  const { t } = useT();
  const { busy, open, dialog } = useHelperInstall(disabled, onBusyChange);
  if (!status?.helper || status.helper === "ready") return null;
  const manual = needsManualHelper(status);
  const label = t(status.helper === "outdated" ? "tun.upgradeHelper" : "tun.installHelper");
  return <div className="space-y-2 rounded-lg border border-line p-3 text-[12px]" data-helper-setup>
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="min-w-0 flex-1">{manual ? <EnhancedState /> : <><p className="font-medium">Linker Helper</p><p className="mt-1 text-[11px] text-muted">{t(status.helper === "outdated" ? "tun.helperNeedsUpdate" : "tun.helperNeedsInstall")}</p><p className="mt-1 text-[11px] text-muted">{t("tun.helperInstallHint")}</p></>}</div>
      {!manual && <button className="btn-ghost" disabled={disabled || busy} onClick={open}>{label}</button>}
    </div>
    {dialog(label)}
  </div>;
}

// HelperUpdate offers to update a working Helper from another Linker
// release (status.helper_update). Nothing is required: it keeps working,
// and turning enhanced mode on updates it anyway.
export function HelperUpdate({ disabled }: { disabled?: boolean }) {
  const { status } = useApp();
  const { t } = useT();
  const { busy, open, dialog } = useHelperInstall(disabled, () => {});
  if (status?.helper !== "ready" || !status.helper_update || needsManualHelper(status)) return null;
  const label = t("tun.updateHelper");
  return <>
    <button className="btn-ghost" disabled={disabled || busy} onClick={open} data-helper-update>{label}</button>
    {dialog(label)}
  </>;
}
