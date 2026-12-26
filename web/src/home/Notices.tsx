import { useState } from "react";
import { Loader2 } from "lucide-react";
import { api } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { useToast } from "../components/ui";
import { ElevateBanner, HelperRecoveryNotice, HelperStaleBanner } from "../components/Enhanced";

// Notices are what needs a look now, above the home page's cards: they are
// not cards, so nobody can arrange them away.
export function Notices() {
  return (
    <>
      <HelperStaleBanner />
      <HelperRecoveryNotice />
      <ElevateBanner />
      <CaptureNotice />
    </>
  );
}

// CaptureNotice: Linker is on, but neither the system proxy nor enhanced
// mode sends traffic to it, so browsers and most apps go around it (a
// system proxy turned off outside Linker, or one that never came back on).
// One click turns the system proxy on. Where the system has no proxy
// setting Linker can use (status.system_proxy absent), Diagnostics
// already says so, and there is nothing to turn on here.
function CaptureNotice() {
  const { status, refresh } = useApp();
  const { t } = useT();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  if (!status || status.capture !== "none" || !status.system_proxy) return null;
  const fix = async () => {
    setBusy(true);
    try {
      await api.systemProxy(true);
      toast.ok(t("home.capture.fixed"));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };
  return (
    <div className="card flex shrink-0 items-center gap-4 border-s-[3px] border-warn px-5 py-3.5" role="status" data-capture-notice>
      <div className="min-w-0 flex-1">
        <p className="text-[13px] font-medium">{t("home.capture.title")}</p>
        <p className="mt-0.5 text-[12px] leading-relaxed text-muted">{t("home.capture.body", { addr: status.listen })}</p>
      </div>
      <button className="btn-primary shrink-0" onClick={fix} disabled={busy} data-capture-fix>
        {busy && <Loader2 size={13} className="animate-spin" />} {t("home.capture.fix")}
      </button>
    </div>
  );
}
