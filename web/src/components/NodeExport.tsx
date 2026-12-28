import { useEffect, useState } from "react";
import { AlertTriangle, Check, Copy, Download } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { api, LinkerError, type NodeExport, type NodeShare } from "../api";
import { useT } from "../i18n";
import { Modal, Segmented, Switch, useToast } from "./ui";
import { useSaveFile } from "./useSaveFile";

// SecretsSwitch turns secrets on only after a second, explicit step: the
// switch opens a warning with its own confirm button.
function SecretsSwitch({ on, onChange, warning }: { on: boolean; onChange: (v: boolean) => void; warning: string }) {
  const { t } = useT();
  const [asking, setAsking] = useState(false);
  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between gap-4">
        <div>
          <div className="font-medium">{t("share.secrets")}</div>
          <div className="text-[12px] text-muted">{on ? t("share.secretsOn") : t("share.secretsOff")}</div>
        </div>
        <Switch label={t("share.secrets")} on={on || asking} onChange={(v) => (v ? setAsking(true) : (setAsking(false), onChange(false)))} />
      </div>
      {asking && !on && (
        <div role="alertdialog" aria-label={t("share.secrets")} className="rounded-lg border border-warn/40 bg-warn/10 p-3 text-[12px]">
          <div className="flex gap-2">
            <AlertTriangle size={15} className="mt-0.5 shrink-0 text-warn" />
            <p>{warning}</p>
          </div>
          <div className="mt-2.5 flex justify-end gap-2">
            <button className="btn-ghost h-7 px-3 text-[12px]" onClick={() => setAsking(false)}>
              {t("share.cancel")}
            </button>
            <button
              className="btn-primary h-7 px-3 text-[12px]"
              onClick={() => {
                setAsking(false);
                onChange(true);
              }}
            >
              {t("share.confirm")}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}

function useCopy() {
  const { t } = useT();
  const toast = useToast();
  const [copied, setCopied] = useState(false);
  const copy = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      toast.ok(t("share.copied"));
      setTimeout(() => setCopied(false), 1800);
    } catch {
      toast.fail(t("share.copyFailed"));
    }
  };
  return { copied, copy };
}

function Notes({ items, tone = "muted" }: { items: string[]; tone?: "muted" | "warn" }) {
  if (!items.length) return null;
  return (
    <ul className={`space-y-1 text-[12px] ${tone === "warn" ? "text-warn" : "text-muted"}`}>
      {items.map((x) => (
        <li key={x}>· {x}</li>
      ))}
    </ul>
  );
}

// ShareDialog shows one node's share link, with a QR code once the link
// carries its secrets (a link with placeholders cannot be imported).
export function ShareDialog({ name, onClose }: { name: string; onClose: () => void }) {
  const { t } = useT();
  const [secrets, setSecrets] = useState(false);
  const [res, setRes] = useState<NodeShare>();
  const [err, setErr] = useState<string>();
  const { copied, copy } = useCopy();
  useEffect(() => {
    setRes(undefined);
    setErr(undefined);
    api.nodeShare(name, secrets).then(setRes, (e) => setErr(e instanceof LinkerError ? `${e.body.message}${e.body.suggestion ? ` (${e.body.suggestion})` : ""}` : String(e)));
  }, [name, secrets]);
  const fromSub = res?.source.startsWith("subscription");
  return (
    <Modal title={t("share.title", { name })} onClose={onClose}>
      {err ? (
        <p className="text-[13px] text-bad" role="alert">
          {err}
        </p>
      ) : (
        <div className="space-y-4">
          <div className="flex gap-4">
            <div className="min-w-0 flex-1 space-y-2">
              <textarea
                readOnly
                className="field h-28 w-full resize-none py-2 font-mono text-[11px] leading-relaxed"
                value={res?.uri ?? ""}
                aria-label={t("share.link")}
                onFocus={(e) => e.target.select()}
              />
              <button className="btn-ghost" disabled={!res} onClick={() => res && copy(res.uri)}>
                {copied ? <Check size={14} /> : <Copy size={14} />}
                {t("share.copy")}
              </button>
            </div>
            <div className="w-[132px] shrink-0">
              {res?.secrets ? (
                <QRCodeSVG value={res.uri} size={132} marginSize={4} title={name} className="rounded-lg bg-white" />
              ) : (
                <div className="flex h-[132px] items-center justify-center rounded-lg border border-dashed border-line p-3 text-center text-[11px] leading-relaxed text-muted">
                  {t("share.qrNeedsSecrets")}
                </div>
              )}
            </div>
          </div>
          <SecretsSwitch on={secrets} onChange={setSecrets} warning={t("share.warnLink")} />
          {fromSub && <Notes tone="warn" items={[t("share.fromSub", { sub: res!.source.replace(/^subscription:?/, "") })]} />}
          <Notes items={(res?.warnings ?? []).filter((w) => !w.startsWith("from subscription"))} />
        </div>
      )}
    </Modal>
  );
}

const formats = ["clash", "singbox", "links"] as const;
type Format = (typeof formats)[number];

// ExportDialog exports every node as Clash YAML, sing-box outbounds or a
// base64 share-link list, to copy or download.
export function ExportDialog({ onClose }: { onClose: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const [format, setFormat] = useState<Format>("clash");
  const [secrets, setSecrets] = useState(false);
  const [res, setRes] = useState<NodeExport>();
  const { copied, copy } = useCopy();
  useEffect(() => {
    setRes(undefined);
    api.exportNodes(format, secrets).then(setRes, toast.fail);
  }, [format, secrets]); // eslint-disable-line react-hooks/exhaustive-deps
  const saveFile = useSaveFile();
  const download = () => {
    if (!res) return;
    saveFile(res.filename, new Blob([res.content], { type: format === "singbox" ? "application/json" : "text/plain" })).catch(toast.fail);
  };
  const subs = res?.from_subscription ?? [];
  return (
    <Modal
      title={t("export.title")}
      onClose={onClose}
      footer={
        <>
          <button className="btn-ghost" disabled={!res} onClick={() => res && copy(res.content)}>
            {copied ? <Check size={14} /> : <Copy size={14} />}
            {t("share.copy")}
          </button>
          <button className="btn-primary" disabled={!res} onClick={download}>
            <Download size={14} />
            {t("export.download")}
          </button>
        </>
      }
    >
      <div className="space-y-4">
        <Segmented<Format>
          value={format}
          options={[
            { value: "clash", label: "Clash" },
            { value: "singbox", label: "sing-box" },
            { value: "links", label: t("export.links") },
          ]}
          onChange={setFormat}
        />
        <textarea
          readOnly
          className="field h-40 w-full resize-none py-2 font-mono text-[11px] leading-relaxed"
          value={res?.content ?? ""}
          aria-label={t("export.title")}
        />
        <div className="text-[12px] text-muted">{res ? t("export.count", { n: res.nodes.length }) : "…"}</div>
        <SecretsSwitch on={secrets} onChange={setSecrets} warning={t("export.warn")} />
        {subs.length > 0 && <Notes tone="warn" items={[t("export.fromSub", { list: subs.map((s) => s.name).join(", ") })]} />}
        <Notes items={(res?.skipped ?? []).map((s) => t("export.skipped", { name: s.name, reason: s.code === "no-link" ? t("export.noLink") : s.reason }))} />
        <Notes items={res?.warnings ?? []} />
      </div>
    </Modal>
  );
}
