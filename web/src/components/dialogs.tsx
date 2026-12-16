import { useRef, useState } from "react";
import { Loader2, Rss } from "lucide-react";
import { api, type ImportResult, type ProfileImportResult, type Status } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { Modal, useToast } from "./ui";
import { ProfileImportPreview } from "./ProfileImportPreview";
import { isAutoGroup } from "../simple";

// A single http(s) address pasted into the link box is almost always a
// subscription, not a node: offer to add it as one.
export function subscriptionURL(text: string): string | undefined {
  const s = text.trim();
  return /^https?:\/\/\S+$/i.test(s) && !/^https?:\/\/[^/@\s]+:[^/@\s]+@/i.test(s) ? s : undefined;
}

// A short name for a subscription from its address: the host without www.
export function subscriptionName(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, "");
  } catch {
    return "";
  }
}

// lineName names the line a change picked: "Fastest" for an automatic
// group, else the line's nickname or name.
export function lineName(status: Status | undefined, member: string, auto: string): string {
  if (isAutoGroup(status, member)) return auto;
  return status?.nicknames?.[member] || member;
}

const formats: Record<string, string> = { "uri-list": "imp.fmt.links", base64: "imp.fmt.base64", clash: "imp.fmt.clash", surge: "imp.fmt.surge" };

export function ImportDialog({ onClose, onDone, onSubscribe }: { onClose: () => void; onDone: () => void; onSubscribe?: (url: string) => void }) {
  const toast = useToast();
  const { t } = useT();
  const { status, refresh } = useApp();
  const [text, setText] = useState("");
  const [preview, setPreview] = useState<ImportResult>();
  const [counts, setCounts] = useState<ProfileImportResult>();
  const file = useRef<HTMLInputElement>(null);
  const format = /^\s*\[\s*(proxy|proxy group|general|rule|host)\s*\]\s*(?:(?:#|;|\/\/).*)?$/im.test(text.replace(/^\uFEFF/, "")) ? "Surge" : /^\s*(proxy-groups|rules):/m.test(text) ? "Clash" : "nodes";
  const configuration = format !== "nodes";
  const [override, setOverride] = useState<string[]>([]);
  const changeText = (value:string) => {setText(value);setPreview(undefined);setCounts(undefined);setOverride([]);};
  const [busy, setBusy] = useState(false);
  const sub = subscriptionURL(text);
  const run = async (dry: boolean) => {
    setBusy(true);
    try {
      const result = format === "Surge" ? await api.importSurge(text,dry,override) : format === "Clash" ? await api.importClash(text,dry,override) : await api.importNodes(text,dry);
      const r: ImportResult = "proxies" in result ? {...result,format,imported:[],skipped:result.dropped} : result;
      if (dry) {setPreview(r);if ("proxies" in result) setCounts(result);}
      else {
        await refresh();
        const line = result.selected ? lineName(status, result.selected.member, t("home.auto")) : "";
        toast.ok(
          "proxies" in result
            ? line ? t("imp.configDoneSelected", { format, line }) : t("imp.configDone", { format })
            : line ? t("imp.doneSelected", { n: r.imported.length, line }) : t("imp.done", { n: r.imported.length }),
        );
        onDone();
      }
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      title={t("imp.title")}
      onClose={onClose}
      footer={
        <>
          <button className="btn-ghost" disabled={!text.trim() || busy} onClick={() => run(true)}>
            {t("imp.preview")}
          </button>
          <button className="btn-primary" disabled={!text.trim() || busy || (configuration && !preview)} onClick={() => run(false)}>
            {busy && <Loader2 size={13} className="animate-spin" />} {t("imp.import")}
          </button>
        </>
      }
    >
      <p className="mb-2 text-[12px] text-muted">{t("imp.body")}</p>
      <button className="btn-ghost mb-2" disabled={busy} onClick={() => file.current?.click()}>{t("imp.file")}</button>
      <input ref={file} type="file" accept=".conf,.yaml,.yml,.txt" className="hidden" aria-label={t("imp.file")} onChange={async e => {const selected=e.target.files?.[0];if(selected){if(selected.size>8*1024*1024){toast.fail(t("backup.tooLarge"));}else{try{changeText(await selected.text());}catch{toast.fail(t("backup.readFailed"));}}}e.target.value="";}}/>
      {configuration && <p className="mb-2 text-[12px] text-warn" role="status">{t("imp.replace",{format})}</p>}
      <textarea
        autoFocus
        disabled={busy}
        className="field h-40 w-full resize-none py-2 font-mono text-[12px]"
        placeholder={"vless://…#US\ntrojan://…#HK"}
        value={text}
        onChange={(e) => {
          changeText(e.target.value);
        }}
      />
      {sub && (
        <div className="mt-3 flex items-start gap-2.5 rounded-lg bg-accent/[0.08] p-3 text-[12px]" role="status">
          <Rss size={14} className="mt-0.5 shrink-0 text-accent2" />
          <div className="min-w-0 flex-1">
            <div className="font-medium">{t("imp.looksLikeSub")}</div>
            <div className="mt-0.5 text-muted">{t("imp.looksLikeSubHint")}</div>
          </div>
          {onSubscribe && (
            <button className="btn-primary h-7 shrink-0 px-2.5 text-[12px]" onClick={() => onSubscribe(sub)}>
              {t("imp.addAsSub")}
            </button>
          )}
        </div>
      )}
      {counts ? (
        <ProfileImportPreview result={counts} override={override} onOverride={setOverride} />
      ) : (
        preview && (
          <div className="mt-3 rounded-lg bg-fg/[0.03] p-3 text-[12px]">
            <div className="font-medium">{t("imp.found", { n: preview.imported.length, format: formats[preview.format] ? t(formats[preview.format] as "imp.fmt.links") : preview.format })}</div>
            <div className="mt-1 text-muted">{preview.imported.join(", ")}</div>
            {preview.skipped?.map((s, i) => (
              <div key={`${s.item}-${i}`} className="mt-1 text-bad">
                {t("imp.skipped", { item: s.item, reason: s.reason })}
              </div>
            ))}
          </div>
        )
      )}
    </Modal>
  );
}

export function AddSubscriptionDialog({ onClose, onDone, initialURL = "" }: { onClose: () => void; onDone: () => void; initialURL?: string }) {
  const toast = useToast();
  const { t } = useT();
  const { status, refresh } = useApp();
  const [name, setName] = useState("");
  const [url, setURL] = useState(initialURL);
  // The name is optional: by default the subscription is named after its host.
  const fallback = subscriptionName(url.trim()) || t("sub.defaultName");
  // New nodes join the group a beginner's location choice controls.
  const group = status?.groups?.find((g) => g.type === "select")?.name ?? "Proxy";
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    setBusy(true);
    try {
      const n = name.trim() || fallback;
      const ch = await api.addSubscription({ name: n, url: url.trim(), group, interval: "12h" });
      await refresh();
      toast.ok(ch.selected ? t("sub.addedSelected", { name: n, line: lineName(status, ch.selected.member, t("home.auto")) }) : t("sub.addedToast", { name: n }));
      onDone();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      title={t("sub.addTitle")}
      onClose={onClose}
      footer={
        <button className="btn-primary" disabled={busy || !url.trim()} onClick={submit}>
          {busy && <Loader2 size={13} className="animate-spin" />} {t("sub.addUpdate")}
        </button>
      }
    >
      <div className="space-y-3">
        <label className="block">
          <span className="label">{t("sub.url")}</span>
          <input autoFocus className="field mt-1 w-full font-mono text-[12px]" placeholder="https://…" value={url} onChange={(e) => setURL(e.target.value)} />
          <span className="mt-1 block text-[11px] text-muted">{t("sub.urlHint")}</span>
        </label>
        <label className="block">
          <span className="label">{t("sub.name")}</span>
          <input className="field mt-1 w-full" placeholder={url.trim() ? fallback : t("sub.namePlaceholder")} value={name} onChange={(e) => setName(e.target.value)} />
          <span className="mt-1 block text-[11px] text-muted">{t("sub.nameOptional")}</span>
        </label>
      </div>
    </Modal>
  );
}
