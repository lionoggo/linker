import { useEffect, useState } from "react";
import { AlertTriangle, QrCode } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { api } from "../api";
import { useT } from "../i18n";
import { Modal } from "./ui";

// SubscriptionQR shows one subscription's address as a QR code, for a
// phone to scan. The address holds the subscription's access token: it is
// read when the dialog opens, drawn only after the person clicks past the
// warning, never shown as text, and gone when the dialog closes.
export function SubscriptionQR({ name, onClose }: { name: string; onClose: () => void }) {
  const { t } = useT();
  const [url, setURL] = useState<string>();
  const [err, setErr] = useState<string>();
  const [shown, setShown] = useState(false);
  useEffect(() => {
    let live = true;
    api.subscriptionURL(name).then(
      (u) => live && setURL(u),
      (e) => live && setErr(e instanceof Error ? e.message : String(e)),
    );
    return () => {
      live = false;
      setURL(undefined);
    };
  }, [name]);
  return (
    <Modal title={t("sub.qrTitle", { name })} onClose={onClose}>
      <div className="space-y-4" data-sub-qr>
        <p className="flex items-start gap-2 rounded-xl bg-warn/10 px-3 py-2 text-[12px] leading-relaxed text-warn" role="note">
          <AlertTriangle size={14} className="mt-0.5 shrink-0" />
          {t("sub.qrWarn")}
        </p>
        {err ? (
          <p className="text-[13px] text-bad" role="alert">
            {err}
          </p>
        ) : shown && url ? (
          <div className="flex flex-col items-center gap-2">
            <QRCodeSVG value={url} size={220} marginSize={4} title={t("sub.qrTitle", { name })} className="rounded-lg bg-white" />
            <p className="text-center text-[12px] text-muted">{t("sub.qrHint")}</p>
          </div>
        ) : (
          <button className="btn-primary" disabled={!url} onClick={() => setShown(true)}>
            <QrCode size={14} />
            {t("sub.qrShow")}
          </button>
        )}
      </div>
    </Modal>
  );
}
