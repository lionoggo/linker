import { useState } from "react";
import { Loader2 } from "lucide-react";
import { api, LinkerError, type NetworkAuditReport, type Status } from "../api";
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
      // Windows: turning it on launched an elevated Linker and this one is
      // quitting; that is progress, not a failure.
      if (e instanceof LinkerError && e.body.reason_code === "admin.restarting") toast.ok(t("tun.restarting"));
      else toast.fail(e);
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
                  className="btn-ghost me-auto"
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
  if (status?.tun_needs_admin) return <span>{t("tun.needsAdminState")}</span>;
  if (status?.admin) return <span>{t("tun.adminReady")}</span>;
  if (status?.admin_supported) return <span>{t("tun.needsAdminState")}</span>;
  if (!status?.helper) return <span>{t("tun.na")}</span>;
  if (status.helper_registration === "requires_approval" && status.helper !== "ready") return <HelperApproval />;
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

// HelperApproval (macOS 13+): the Linker Helper in the app is registered
// but waits for the person to allow it in System Settings, once.
function HelperApproval() {
  const { refresh } = useApp();
  const { t } = useT();
  const toast = useToast();
  const open = async () => {
    try {
      await api.approveHelper();
      refresh();
    } catch (e) {
      toast.fail(e);
    }
  };
  return (
    <span className="block" data-testid="helper-approval">
      <span className="block">{t("tun.approval")}</span>
      <button type="button" className="btn-ghost mt-1.5 h-7 px-2.5 text-[12px]" onClick={open}>{t("tun.approvalOpen")}</button>
    </span>
  );
}

// ElevateBanner: on Windows, enhanced mode was saved but Linker is not
// elevated (for example, started at login), so the core runs in normal mode.
// A slim notice above the status card: one line of title, one short line
// and the one UAC restart button; the longer why sits in the tooltip
// (tun.needsAdminBody) and in Settings' enhanced mode row. Home has no
// room for a paragraph: everything under it would be squeezed out (#292
// window; same Home-fits rule as the Helper notice).
export function ElevateBanner() {
  const { status, refresh } = useApp();
  const { t } = useT();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  if (!status?.tun_needs_admin) return null;
  const restart = async () => {
    setBusy(true);
    try {
      await api.restartAsAdmin();
      toast.ok(t("tun.restarting"));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };
  return (
    <div className="card flex shrink-0 items-center gap-4 border-s-[3px] border-warn px-5 py-2.5" data-testid="tun-needs-admin" title={t("tun.needsAdminBody")}>
      <div className="min-w-0 flex-1">
        <p className="truncate text-[13px] font-medium">{t("tun.needsAdminTitle")}</p>
        <p className="truncate text-[12px] text-muted">{t("tun.needsAdminShort")}</p>
      </div>
      <button className="btn-primary shrink-0" onClick={restart} disabled={busy} title={t("tun.needsAdminBody")}>
        {busy ? t("tun.restarting") : t("tun.restartAsAdmin")}
      </button>
    </div>
  );
}

// Dismissed until the app starts again: it comes back on the next start.
let staleDismissed = false;

// HelperStaleBanner: enhanced mode is on and the core runs in an outdated
// Linker Helper (another Helper revision), so this version's changes to it
// are not active. Updating asks for the administrator password, then
// connects again in the new Helper.
export function HelperStaleBanner() {
  const { status, refresh } = useApp();
  const { t } = useT();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [hidden, setHidden] = useState(staleDismissed);
  if (!status?.helper_stale || hidden) return null;
  const update = async () => {
    setBusy(true);
    try {
      await api.installHelper();
      toast.ok(t("helper.updated"));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };
  return (
    <div className="card flex shrink-0 items-center gap-4 border-s-2 border-warn px-5 py-3.5" data-testid="helper-stale">
      <div className="min-w-0 flex-1">
        <p className="text-[13px] font-medium">{t("helper.staleTitle")}</p>
        <p className="mt-0.5 text-[12px] leading-relaxed text-muted">{t("helper.staleBody")}</p>
      </div>
      <button className="btn-primary shrink-0" onClick={update} disabled={busy}>
        {busy ? t("helper.updating") : t("helper.update")}
      </button>
      <button
        className="btn-ghost shrink-0"
        onClick={() => {
          staleDismissed = true;
          setHidden(true);
        }}
        disabled={busy}
      >
        {t("helper.later")}
      </button>
    </div>
  );
}

// HelperStaleNote is the short form, where the outdated Helper changes
// what a page shows (Automatic, the lines a group uses).
export function HelperStaleNote() {
  const { status } = useApp();
  const { t } = useT();
  if (!status?.helper_stale) return null;
  return (
    <button className="text-start text-[12px] text-warn hover:underline" onClick={() => goTo("home")} data-testid="helper-stale-note">
      {t("helper.staleNote")}
    </button>
  );
}

// HelperRecoveryNotice: the Linker Helper restarted unexpectedly (after
// sleep, say) and Linker is connecting again by itself, or gave up (Home's
// Turn on starts it again).
export function HelperRecoveryNotice() {
  const { status } = useApp();
  const { t } = useT();
  const r = status?.helper_recovery;
  if (!r) return null;
  const failed = r.state === "failed";
  return (
    <div
      className={`card flex shrink-0 items-center gap-4 border-s-2 px-5 py-3.5 ${failed ? "border-bad" : "border-warn"}`}
      role="status"
      data-testid="helper-recovery"
      data-state={r.state}
    >
      {!failed && <Loader2 size={15} className="shrink-0 animate-spin text-warn" />}
      <div className="min-w-0 flex-1">
        <p className="text-[13px] font-medium">{t(failed ? "helper.recoverFailed.title" : "helper.recovering.title")}</p>
        <p className="mt-0.5 text-[12px] leading-relaxed text-muted">
          {failed ? t("helper.recoverFailed.body", { error: r.error ?? "" }) : t("helper.recovering.body")}
        </p>
      </div>
    </div>
  );
}
