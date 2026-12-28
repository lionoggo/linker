import { useEffect, useState } from "react";
import { CloudDownload, CloudUpload, Loader2, PlugZap, TriangleAlert } from "lucide-react";
import { api, type RestoreSource, type WebDAVFile, type WebDAVPatch } from "../api";
import { dateLocale, useT, type Key } from "../i18n";
import { Checkbox, Switch, usePoll, useToast } from "./ui";

// isHTTP: an http address, so the plain-text warning shows while
// typing (the daemon decides which http addresses it accepts).
const isHTTP = (url: string) => /^http:\/\//i.test(url.trim());

const STORE_NOTES = ["root", "no_tool", "no_keychain"];

// WebDAVCard sets up uploading backups to a WebDAV folder. The password
// and passphrase are write-only: the fields stay empty and say whether
// one is saved.
export function WebDAVCard({ onRestore }: { onRestore: (req: RestoreSource, label: string) => void }) {
  const { t, lang } = useT();
  const toast = useToast();
  const { data, error, reload } = usePoll(api.webdav, 15000, false, null);
  const [busy, setBusy] = useState<"" | "save" | "test" | "upload">("");
  const [url, setURL] = useState("");
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const [passphrase, setPassphrase] = useState("");
  const [device, setDevice] = useState("");
  const [loaded, setLoaded] = useState(false);
  // Not set up yet: only the header and a Set up button, the form folded.
  const [open, setOpen] = useState(false);
  // Restore: the folder's backups, and the passphrase typed for one.
  const [files, setFiles] = useState<WebDAVFile[]>();
  const [listing, setListing] = useState(false);
  const [openPass, setOpenPass] = useState<Record<string, string>>({});
  useEffect(() => {
    if (data && !loaded) {
      setURL(data.url ?? "");
      setUser(data.username ?? "");
      setDevice(data.device ?? "");
      setLoaded(true);
    }
  }, [data, loaded]);
  if (error || !data || !data.supported) return null;
  const d = data;
  const when = (iso?: string) =>
    iso ? new Date(iso).toLocaleString(dateLocale(lang), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }) : "—";
  const dirty =
    url.trim() !== (d.url ?? "") || user.trim() !== (d.username ?? "") || device.trim() !== (d.device ?? "") || password !== "" || passphrase !== "";

  const apply = async (p: WebDAVPatch, what: "save" | "" = "") => {
    setBusy(what || "save");
    try {
      const next = await api.setWebDAV(p);
      setPassword("");
      setPassphrase("");
      setURL(next.url ?? "");
      setUser(next.username ?? "");
      setDevice(next.device ?? "");
      reload();
      if (what === "save") toast.ok(t("webdav.saved"));
      return next;
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy("");
    }
  };
  const save = () => {
    const p: WebDAVPatch = { url: url.trim(), username: user.trim() };
    if (device.trim() !== (d.device ?? "")) p.device = device.trim();
    if (password) p.password = password;
    if (passphrase) p.passphrase = passphrase;
    return apply(p, "save");
  };
  const test = async () => {
    setBusy("test");
    try {
      const r = await api.testWebDAV();
      toast.ok(t("webdav.testOK", { n: r.files }));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy("");
    }
  };
  const upload = async () => {
    setBusy("upload");
    try {
      const r = await api.uploadWebDAV();
      toast.ok(t("webdav.uploaded", { file: r.file }));
      reload();
    } catch (e) {
      toast.fail(e);
      reload();
    } finally {
      setBusy("");
    }
  };

  const list = async () => {
    setListing(true);
    try {
      setFiles((await api.webdavFiles()).files);
    } catch (e) {
      toast.fail(e);
    } finally {
      setListing(false);
    }
  };
  const restore = (f: WebDAVFile) => {
    const pass = openPass[f.name];
    onRestore({ webdav_file: f.name, ...(pass ? { passphrase: pass } : {}) }, `WebDAV · ${f.device} · ${when(f.created_at)}`);
  };

  const configured = !!d.url;
  return (
    <section className="card space-y-4 p-5" data-webdav>
      <div className="flex items-start gap-3">
        <CloudUpload size={19} className="mt-0.5 shrink-0 text-muted" />
        <div className="min-w-0 flex-1">
          <h2 className="font-semibold">{t("webdav.title")}</h2>
          <p className="mt-1 text-[12px] leading-relaxed text-muted">{t("webdav.hint")}</p>
        </div>
        {configured || open ? (
          <Switch label={t("webdav.title")} on={d.enabled} disabled={!!busy || !configured} onChange={(v) => apply({ enabled: v })} />
        ) : (
          <button className="btn-ghost shrink-0" onClick={() => setOpen(true)} data-webdav-setup>
            {t("webdav.setup")}
          </button>
        )}
      </div>
      {(configured || open) && (
      <>
      <div className="grid gap-3 text-[12.5px] sm:grid-cols-2">
        <label className="space-y-1 sm:col-span-2">
          <span className="text-muted">{t("webdav.url")}</span>
          <input className="field w-full" value={url} placeholder="https://dav.example.com/linker" onChange={(e) => setURL(e.target.value)} spellCheck={false} autoComplete="off" data-webdav-url />
          <span className="block text-[11.5px] leading-relaxed text-muted" data-webdav-url-hint>{t("webdav.urlHint")}</span>
        </label>
        <label className="space-y-1">
          <span className="text-muted">{t("webdav.user")}</span>
          <input className="field w-full" value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" data-webdav-user />
        </label>
        <label className="space-y-1">
          <span className="flex items-center justify-between text-muted">
            {t("webdav.password")}
            {d.password_set && (
              <button type="button" className="text-[11.5px] text-accent hover:underline disabled:opacity-50" disabled={!!busy} onClick={() => apply({ clear_password: true })} data-webdav-forget-password>
                {t("webdav.forget")}
              </button>
            )}
          </span>
          <input
            className="field w-full"
            type="password"
            value={password}
            placeholder={d.password_set ? t("webdav.saved.placeholder") : ""}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="new-password"
            data-webdav-password
          />
        </label>
      </div>
      {isHTTP(url) && (
        <p className="flex items-start gap-2 rounded-lg bg-warn/10 px-3 py-2 text-[12px] text-warn" role="alert" data-webdav-http>
          <TriangleAlert size={14} className="mt-0.5 shrink-0" />
          {t("webdav.plainHTTP")}
        </p>
      )}
      <div className="space-y-2">
        <label className="flex cursor-pointer items-start gap-2.5 text-[12px]">
          <Checkbox className="mt-0.5" checked={d.include_secrets} disabled={!!busy || (!d.passphrase_set && !passphrase)} onChange={(e) => apply({ include_secrets: e.target.checked, ...(passphrase ? { passphrase } : {}) })} data-webdav-secrets />
          <span>
            <span className="font-medium">{t("webdav.includeSecrets")}</span>
            <span className="block text-muted">{t("webdav.includeSecretsHint")}</span>
          </span>
        </label>
        <input
          className="field ms-6 w-[calc(100%-1.5rem)] max-w-sm text-[12.5px]"
          type="password"
          value={passphrase}
          placeholder={d.passphrase_set ? t("webdav.saved.placeholder") : t("webdav.passphrase")}
          onChange={(e) => setPassphrase(e.target.value)}
          autoComplete="new-password"
          aria-label={t("webdav.passphrase")}
          data-webdav-passphrase
        />
        {d.passphrase_set && (
          <button
            type="button"
            className="ms-2 text-[11.5px] text-accent hover:underline disabled:opacity-50"
            disabled={!!busy || d.include_secrets}
            title={d.include_secrets ? t("webdav.forgetPassphraseHint") : undefined}
            onClick={() => apply({ clear_passphrase: true })}
            data-webdav-forget-passphrase
          >
            {t("webdav.forget")}
          </button>
        )}
      </div>
      <div className="grid gap-3 text-[12.5px] sm:grid-cols-2">
        <label className="flex items-center justify-between gap-3">
          <span className="text-muted">{t("webdav.keep")}</span>
          <select className="field h-8 w-40 py-0" value={d.keep} disabled={!!busy} onChange={(e) => apply({ keep: Number(e.target.value) })}>
            {[...new Set([10, 30, 60, 100, d.keep])]
              .sort((a, b) => a - b)
              .map((n) => (
                <option key={n} value={n}>
                  {t("autobackup.keepN", { n })}
                </option>
              ))}
          </select>
        </label>
        <label className="flex items-center justify-between gap-3">
          <span className="text-muted">{t("webdav.deviceName")}</span>
          <input className="field h-8 w-40" value={device} maxLength={32} onChange={(e) => setDevice(e.target.value)} spellCheck={false} autoComplete="off" data-webdav-device />
        </label>
        <label className="flex cursor-pointer items-center gap-2.5 text-[12px]">
          <Checkbox checked={d.via_proxy} disabled={!!busy} onChange={(e) => apply({ via_proxy: e.target.checked })} />
          <span>{t("webdav.viaProxy")}</span>
        </label>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-3 border-t border-line pt-3 text-[12px] text-muted">
        <span>
          {t("webdav.last", { when: when(d.last_upload) })} · {t("webdav.device", { name: d.device })} · {t(`webdav.store.${d.secret_store.kind === "keychain" ? "keychain" : d.secret_store.kind === "dpapi" ? "dpapi" : "file"}`)}
        </span>
        <span className="flex flex-wrap gap-2">
          <button className="btn-ghost" disabled={!!busy || !configured || dirty} onClick={test} data-webdav-test>
            {busy === "test" ? <Loader2 size={13} className="animate-spin" /> : <PlugZap size={13} />}
            {t("webdav.test")}
          </button>
          <button className="btn-ghost" disabled={!!busy || !configured || dirty} onClick={upload} data-webdav-upload>
            {busy === "upload" ? <Loader2 size={13} className="animate-spin" /> : <CloudUpload size={13} />}
            {t("webdav.upload")}
          </button>
          <button className="btn-primary" disabled={!!busy || !dirty} onClick={save} data-webdav-save>
            {busy === "save" && <Loader2 size={13} className="animate-spin" />}
            {t("webdav.save")}
          </button>
        </span>
      </div>
      {configured && (
        <div className="border-t border-line pt-3" data-webdav-restore>
          <button className="btn-ghost" disabled={listing || dirty} onClick={list} data-webdav-list>
            {listing ? <Loader2 size={13} className="animate-spin" /> : <CloudDownload size={13} />}
            {t("webdav.restoreFrom")}
          </button>
          {files && files.length === 0 && <p className="mt-2 text-[12px] text-muted">{t("webdav.noFiles")}</p>}
          {files && files.length > 0 && (
            <div className="mt-3 divide-y divide-line rounded-lg border border-line">
              {files.map((f) => (
                <div key={f.name} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-[12px]" data-webdav-file={f.name}>
                  <span className="min-w-0">
                    <span className="font-medium">{when(f.created_at)}</span>
                    <span className="text-muted">
                      {" · "}
                      {f.this_device ? t("webdav.thisDevice") : f.device}
                      {" · "}
                      {f.encrypted ? t("webdav.kindEncrypted") : t("webdav.kindPublic")}
                    </span>
                  </span>
                  <span className="flex items-center gap-2">
                    {f.encrypted && !d.passphrase_set && (
                      <input
                        className="field h-7 w-40 text-[12px]"
                        type="password"
                        placeholder={t("webdav.passphrase")}
                        aria-label={t("webdav.passphrase")}
                        value={openPass[f.name] ?? ""}
                        onChange={(e) => setOpenPass({ ...openPass, [f.name]: e.target.value })}
                        autoComplete="off"
                      />
                    )}
                    <button className="btn-ghost h-7 px-2" disabled={f.encrypted && !d.passphrase_set && !openPass[f.name]} onClick={() => restore(f)}>
                      {t("webdav.preview")}
                    </button>
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
      {d.secret_store.note && (
        <p className="text-[11.5px] text-muted">
          {STORE_NOTES.includes(d.secret_store.note_code ?? "") ? t(`webdav.storeNote.${d.secret_store.note_code}` as Key) : d.secret_store.note}
        </p>
      )}
      {d.last_error && (
        <p className="rounded-lg bg-bad/10 px-3 py-2 text-[12px] text-bad" role="alert">
          {t("webdav.failed", { n: d.failures ?? 1 })} {d.last_error}
        </p>
      )}
      </>
      )}
    </section>
  );
}
