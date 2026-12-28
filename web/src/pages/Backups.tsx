import { useEffect, useRef, useState } from "react";
import {
  Archive,
  Download,
  FileUp,
  Loader2,
  RefreshCw,
  RotateCcw,
  ShieldCheck,
} from "lucide-react";
import {
  api,
  LinkerError,
  type BackupDifference,
  type BackupMessage,
  type ProfileBackup,
  type RestorePreview,
  type RestoreSource,
} from "../api";
import { useApp } from "../state";
import { dateLocale, useT } from "../i18n";
import { bytes } from "../format";
import { Checkbox, PageHeader, PageLoad, usePoll, useToast } from "../components/ui";
import { MigrationDialog } from "../components/MigrationDialog";
import { AutoBackupCard } from "../components/AutoBackupCard";
import { WebDAVCard } from "../components/WebDAVCard";
import { useSaveFile } from "../components/useSaveFile";
import { changeText, errorText, plannedText } from "../errors";

// An encrypted backup file (backup.Encrypt): opened with a passphrase.
const isEncrypted = (text: string) => {
  try {
    return JSON.parse(text)?.format === "linker-backup-encrypted";
  } catch {
    return false;
  }
};

export default function Backups() {
  const { refresh } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const { data, error, reload } = usePoll(api.listBackups, 10000);
  const file = useRef<HTMLInputElement>(null);
  const [secrets, setSecrets] = useState(false);
  const [busy, setBusy] = useState(false);
  // What runs now (a download shows its spinner on the button pressed).
  const [act, setAct] = useState("");
  const saveFile = useSaveFile();
  const [preview, setPreview] = useState<RestorePreview>();
  const [source, setSource] = useState("");
  const [notice, setNotice] = useState("");
  const [migration, setMigration] = useState(false);
  const [request, setRequest] = useState<RestoreSource>();
  // Encrypting an export: a passphrase typed twice, or the saved one.
  const [encrypt, setEncrypt] = useState(false);
  const [pass, setPass] = useState("");
  const [pass2, setPass2] = useState("");
  const [useSaved, setUseSaved] = useState(false);
  const [savedSet, setSavedSet] = useState(false);
  // An encrypted file chosen for import, waiting for its passphrase.
  const [locked, setLocked] = useState<{ name: string; data: string; error?: string }>();
  const [openPass, setOpenPass] = useState("");
  useEffect(() => {
    api.webdav().then((w) => setSavedSet(!!w.passphrase_set), () => {});
  }, []);
  const passShort = encrypt && !useSaved && [...pass].length < 8;
  const passMismatch = encrypt && !useSaved && pass2 !== "" && pass !== pass2;
  const exportBlocked = encrypt && !useSaved && (passShort || pass !== pass2);
  const label = (name: string): string =>
    ({
      mode: t("backup.label.mode"),
      global: t("backup.label.global"),
      listen: t("backup.label.listen"),
      allow_lan: t("backup.label.allow_lan"),
      tun: t("backup.label.tun"),
      tun_preserve_tailscale: t("backup.label.tun_preserve_tailscale"),
      fake_ip: t("backup.label.fake_ip"),
      test_url: t("backup.label.test_url"),
      dns: t("backup.label.dns"),
      browser_listen: t("backup.label.browser_listen"),
      nicknames: t("backup.label.nicknames"),
      password: t("backup.label.password"),
      uuid: t("backup.label.uuid"),
      username: t("backup.label.username"),
      url: t("backup.label.url"),
      transport: t("backup.label.transport"),
      tls: t("backup.label.tls"),
      name: t("backup.label.name"),
      type: t("backup.label.type"),
      server: t("backup.label.server"),
      port: t("backup.label.port"),
      proxies: t("backup.label.proxies"),
      use: t("backup.label.use"),
      filter: t("backup.label.filter"),
      exclude: t("backup.label.exclude"),
      rename: t("backup.label.rename"),
      flag: t("backup.label.flag"),
      interval: t("backup.label.interval"),
    })[name] || name;
  const messageText = (message: BackupMessage): string => {
    let name = message.params?.name || "";
    const policy = /^dns\.policy\.(\d+)$/.exec(name);
    if (message.code === "setting") {
      name = policy
        ? t("backup.dnsPolicy", { n: Number(policy[1]) + 1 })
        : label(name);
    }
    switch (message.code) {
      case "node":
        return t("backup.msg.node", { name });
      case "subscription":
        return t("backup.msg.subscription", { name });
      case "rule_set":
        return t("backup.msg.rule_set", { name });
      case "setting":
        return t("backup.msg.setting", { name });
      case "subscription_unavailable":
        return t("backup.msg.subscription_unavailable", { name });
      case "subscription_empty":
        return t("backup.msg.subscription_empty", { name });
      case "validation":
        return t("backup.msg.validation", { name });
      case "subscription_hint":
        return t("backup.msg.subscription_hint", { name });
      case "cache_failed":
        return t("backup.msg.cache_failed", { name });
      case "proxy_failed":
        return t("backup.msg.proxy_failed", { name });
      case "helper":
        return t("backup.msg.helper");
      case "module_no_address":
        return t("backup.msg.module_no_address", { name });
      case "missing_credentials":
        return t("backup.msg.missing_credentials", { name });
      case "module_files_failed":
        return t("backup.msg.module_files_failed", { name });
      // The page already explains these conditions beside the controls.
      case "preserve":
      case "missing_hint":
      case "subscription_checked":
      case "reload_failed":
        return "";
      default:
        return t("backup.msg.validation");
    }
  };
  const differenceValue = (change: BackupDifference, value?: string) => {
    if (value === "[sensitive fields hidden]") return t("backup.hidden");
    if (change.section === "settings" && change.name === "mode") {
      return (
        {
          '"rule"': t("ov.mode.rule"),
          '"global"': t("ov.mode.global"),
          '"direct"': t("ov.mode.direct"),
        }[value || ""] || value
      );
    }
    return value || "—";
  };
  const time = (iso: string) =>
    new Date(iso).toLocaleString(dateLocale(lang));
  const run = async (f: () => Promise<void>) => {
    setBusy(true);
    try {
      await f();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const exportFile = (id?: string) =>
    run(async () => {
      setAct(id ?? "export");
      try {
        if (exportBlocked) return;
        const enc = !encrypt ? undefined : useSaved ? { use_saved_passphrase: true } : { passphrase: pass };
        const result = await api.exportBackup(secrets, id, enc);
        // Asked for encryption but got a plain file (an older Linker that
        // does not know the option): never save it.
        if (encrypt && !result.encrypted) throw new Error(t("backup.notEncrypted"));
        await saveFile(result.filename, result.data);
      } finally {
        setAct("");
      }
    });
  const inspect = (req: RestoreSource, label: string) =>
    run(async () => {
      setPreview(undefined);
      setNotice("");
      setSource(label);
      setRequest(req);
      setPreview(await api.previewRestore(req));
    });
  const chooseFile = async (chosen?: File) => {
    if (!chosen) return;
    // An encrypted backup is bigger than the backup inside it.
    if (chosen.size > 16 * 1024 * 1024) {
      toast.fail(t("backup.tooLarge"));
      return;
    }
    let text: string;
    try {
      text = await chosen.text();
    } catch {
      toast.fail(t("backup.readFailed"));
      return;
    } finally {
      if (file.current) file.current.value = "";
    }
    if (chosen.size > 8 * 1024 * 1024 && !isEncrypted(text)) {
      toast.fail(t("backup.tooLarge"));
      return;
    }
    setLocked(undefined);
    setOpenPass("");
    // An encrypted file: the saved passphrase may open it; else ask.
    if (isEncrypted(text) && !savedSet) {
      setLocked({ name: chosen.name, data: text });
      return;
    }
    await openFile(chosen.name, text);
  };
  // openFile previews a file; an encrypted one whose passphrase is
  // missing or wrong asks for it, with the reason.
  const openFile = (name: string, data: string, passphrase?: string) =>
    run(async () => {
      setPreview(undefined);
      setNotice("");
      setSource(name);
      const req: RestoreSource = { data, ...(passphrase ? { passphrase } : {}) };
      try {
        setPreview(await api.previewRestore(req));
        setRequest(req);
        setLocked(undefined);
        setOpenPass("");
      } catch (e) {
        const code = e instanceof LinkerError ? e.body.reason_code : undefined;
        if (e instanceof LinkerError && (code === "backup.encrypted" || code === "backup.passphrase")) {
          setLocked({ name, data, error: code === "backup.passphrase" ? errorText(e.body, t).text : undefined });
          return;
        }
        throw e;
      }
    });
  const apply = () =>
    run(async () => {
      if (!preview?.can_apply) return;
      const result = await api.restoreBackup(preview.preview_id);
      setPreview(undefined);
      setRequest(undefined);
      reload();
      refresh();
      if (result.reload_error) setNotice(t("backup.reloadFailed"));
      else if (!result.applied) setNotice(t("backup.unchanged"));
      else {
        setNotice(t("backup.applied"));
        toast.ok(t("backup.applied"));
      }
      result.warning_details
        ?.map(messageText)
        .filter(Boolean)
        .forEach((w) => toast.fail(w));
    });
  const reasons: Record<string, string> = {
    "before Surge import": t("backup.reason.surge"),
    "before Clash import": t("backup.reason.clash"),
    "before profile replacement": t("backup.reason.profile"),
    "before backup import": t("backup.reason.import"),
    "before rollback": t("backup.reason.rollback"),
    "before bulk rule change": t("backup.reason.rules"),
    "before rule edit": t("backup.reason.ruleEdit"),
    "before removing lines": t("backup.reason.lines"),
    "before removing duplicate lines": t("backup.reason.dupes"),
    "before removing a subscription": t("backup.reason.subs"),
    scheduled: t("backup.reason.scheduled"),
    "saved on request": t("backup.reason.request"),
  };
  // Other points are named by the change that came next (its English
  // summary): shown as that change in the page's language, from its code.
  const changeReason = (point: ProfileBackup) => {
    if (!point.change_code) return "";
    const change = changeText({ summary: "", summary_code: point.change_code, summary_args: point.change_args }, t);
    return change && t("backup.reason.override", { change });
  };
  // Points saved before Linker kept the code: overrides and policy groups
  // are told from the English text.
  const overrideReason = (reason: string) => {
    const m = /^override (.+) (saved|removed|switched on|switched off|moved to (\d+))$/.exec(reason);
    if (!m) return "";
    const code = { saved: "set", removed: "removed", "switched on": "enabled", "switched off": "disabled" }[m[2]] ?? "moved";
    return t("backup.reason.override", { change: t(`chg.override.${code}` as "chg.override.set", { name: m[1], to: m[3] ?? "" }) });
  };
  // The AI assistant's points name the change that came next by its code
  // (older ones only in English, after the same words).
  const assistantReason = (point: ProfileBackup) => {
    const m = /^before the assistant's change: (.+)$/s.exec(point.reason);
    if (!m) return "";
    const next = { summary: m[1], summary_code: point.change_code, summary_args: point.change_args };
    return t("backup.reason.assistant", { change: plannedText(next, t) ?? changeText(next, t) });
  };
  // A policy group change (set, renamed, removed, made automatic) likewise.
  const groupReason = (reason: string) => {
    const renamed = /^group (.+) renamed to (.+)$/.exec(reason);
    if (renamed) return t("backup.reason.override", { change: t("chg.group.renamed", { name: renamed[1], to: renamed[2] }) });
    const auto = /^automatic group (.+) added to (.+)$/.exec(reason);
    if (auto) return t("backup.reason.override", { change: t("chg.group.auto_added", { name: auto[1], group: auto[2] }) });
    const mainAuto = /^(.+) now picks its line automatically, with group (.+)$/.exec(reason);
    if (mainAuto) return t("backup.reason.override", { change: t("chg.group.main_auto", { group: mainAuto[1], name: mainAuto[2] }) });
    const m = /^group (.+) (set|removed)$/.exec(reason);
    if (!m) return "";
    return t("backup.reason.override", { change: t(m[2] === "set" ? "chg.group.set" : "chg.group.removed", { name: m[1] }) });
  };
  const sections: Record<string, string> = {
    nodes: t("backup.s.nodes"),
    subscriptions: t("backup.s.subs"),
    rule_sets: t("backup.s.lists"),
    groups: t("backup.s.groups"),
    network_policies: t("backup.s.network"),
    modules: t("backup.s.modules"),
    selected: t("backup.s.selected"),
    rules: t("backup.s.rules"),
    settings: t("backup.s.settings"),
  };
  const kinds: Record<string, string> = {
    added: t("backup.added"),
    removed: t("backup.removed"),
    modified: t("backup.modified"),
    reordered: t("backup.reordered"),
  };
  return (
    <>
      <PageHeader title={t("backup.title")} subtitle={t("backup.subtitle")}>
        <button
          className="btn-ghost"
          disabled={busy}
          onClick={reload}
          aria-label={t("backup.refresh")}
        >
          <RefreshCw size={14} />
        </button>
      </PageHeader>
      <div className="flex-1 space-y-5 overflow-y-auto px-10 pb-10">
        <section className="card space-y-4 p-5" data-backup-actions>
          <div className="flex items-start gap-3">
            <Archive size={19} className="mt-0.5 shrink-0 text-muted" />
            <div className="min-w-0">
              <h2 className="font-semibold">{t("backup.export")}</h2>
              <p className="mt-1 text-[12px] leading-relaxed text-muted">
                {t("backup.scope")}
              </p>
            </div>
          </div>
          <div className="flex flex-wrap gap-2">
            <button
              className="btn-primary"
              disabled={busy || exportBlocked}
              onClick={() => exportFile()}
              data-backup-download
            >
              {act === "export" ? <Loader2 size={14} className="animate-spin" /> : <Download size={14} />}
              {t("backup.download")}
            </button>
            <button
              className="btn-ghost"
              disabled={busy}
              onClick={() => file.current?.click()}
            >
              <FileUp size={14} />
              {t("backup.import")}
            </button>
            <input
              ref={file}
              type="file"
              accept=".json,.enc,application/json"
              className="hidden"
              aria-label={t("backup.import")}
              onChange={(e) => chooseFile(e.target.files?.[0])}
            />
            <button className="btn-ghost" disabled={busy} onClick={() => setMigration(true)}>{t("migration.entry")}</button>
          </div>
          <label className="flex cursor-pointer items-start gap-2.5 text-[12px]">
            <Checkbox
              checked={secrets}
              disabled={busy}
              onChange={(e) => {
                setSecrets(e.target.checked);
                // Credentials leave this computer encrypted unless turned off.
                if (e.target.checked) setEncrypt(true);
              }}
              className="mt-0.5"
            />
            <span>{t("backup.include")}</span>
          </label>
          <label className="flex cursor-pointer items-start gap-2.5 text-[12px]">
            <Checkbox
              checked={encrypt}
              disabled={busy}
              onChange={(e) => setEncrypt(e.target.checked)}
              className="mt-0.5"
              data-backup-encrypt
            />
            <span>
              {t("backup.encrypt")}
              <span className="block text-muted">{t("backup.encryptHint")}</span>
            </span>
          </label>
          {encrypt && (
            <div className="space-y-2 ps-6">
              {savedSet && (
                <label className="flex cursor-pointer items-center gap-2 text-[12px]">
                  <Checkbox checked={useSaved} disabled={busy} onChange={(e) => setUseSaved(e.target.checked)} />
                  {t("backup.useSaved")}
                </label>
              )}
              {!useSaved && (
                <div className="flex flex-wrap gap-2">
                  <input
                    type="password"
                    className="field h-8 w-60 text-[12.5px]"
                    autoComplete="new-password"
                    value={pass}
                    placeholder={t("webdav.passphrase")}
                    aria-label={t("webdav.passphrase")}
                    onChange={(e) => setPass(e.target.value)}
                    data-backup-passphrase
                  />
                  <input
                    type="password"
                    className="field h-8 w-60 text-[12.5px]"
                    autoComplete="new-password"
                    value={pass2}
                    placeholder={t("backup.passphraseAgain")}
                    aria-label={t("backup.passphraseAgain")}
                    onChange={(e) => setPass2(e.target.value)}
                    data-backup-passphrase-again
                  />
                </div>
              )}
              {passMismatch && <p className="text-[12px] text-bad" role="alert">{t("backup.passphraseMismatch")}</p>}
            </div>
          )}
          {(secrets || encrypt) && (
            <p
              className={`rounded-xl p-3 text-[12px] leading-relaxed ${encrypt ? "bg-fg/5" : "bg-warn/10 text-warn"}`}
              role="status"
            >
              {t(encrypt ? "backup.encryptedNote" : "backup.sensitive")}
            </p>
          )}
          <details className="text-[11px] leading-relaxed text-muted">
            <summary className="cursor-pointer select-none">{t("backup.more")}</summary>
            <p className="mt-1.5">{t("backup.preserve")}</p>
            <p className="mt-1">{t("backup.onlinePreview")}</p>
          </details>
        </section>
        {!!notice && (
          <p
            className="rounded-xl bg-fg/5 p-4 text-[12px] leading-relaxed"
            role="status"
          >
            {notice}
          </p>
        )}
        {locked && (
          <section className="card space-y-3 p-5" aria-label={t("backup.preview")} data-backup-locked>
            <p className="break-all text-[12px]">{t("backup.openEncrypted", { name: locked.name })}</p>
            <form
              className="flex flex-wrap items-center gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                if (openPass) openFile(locked.name, locked.data, openPass);
              }}
            >
              <input
                type="password"
                className="field h-8 w-60 text-[12.5px]"
                autoComplete="off"
                autoFocus
                value={openPass}
                placeholder={t("webdav.passphrase")}
                aria-label={t("webdav.passphrase")}
                onChange={(e) => setOpenPass(e.target.value)}
                data-backup-open-passphrase
              />
              <button className="btn-primary h-8" disabled={busy || !openPass} data-backup-open>
                {busy ? <Loader2 size={14} className="animate-spin" /> : null}
                {t("backup.unlock")}
              </button>
              <button type="button" className="btn-ghost h-8" disabled={busy} onClick={() => setLocked(undefined)}>
                {t("backup.cancel")}
              </button>
            </form>
            {locked.error && <p className="text-[12px] text-bad" role="alert">{locked.error}</p>}
          </section>
        )}
        {preview && (
          <section
            className="card overflow-hidden"
            aria-label={t("backup.preview")}
          >
            <div className="space-y-1 border-b border-line px-5 py-4">
              <h2 className="font-semibold">{t("backup.preview")}</h2>
              <p className="break-all text-[12px] text-muted">
                {source} · {t("backup.changes", { n: preview.changes.length })}
              </p>
            </div>
            <div className="space-y-4 p-5">
              {preview.includes_secrets && (
                <p className="text-[12px] text-warn">
                  {t(
                    request?.backup_id
                      ? "backup.pointSensitive"
                      : "backup.fileSensitive",
                  )}
                </p>
              )}
              {!!preview.issues.length && (
                <div
                  className="space-y-2 rounded-xl bg-warn/10 p-3 text-[12px]"
                  role="alert"
                >
                  <p className="font-medium">{t("backup.blocked")}</p>
                  <ul className="list-inside list-disc break-all">
                    {preview.issue_details.map((issue, i) => (
                      <li key={i}>{messageText(issue)}</li>
                    ))}
                  </ul>
                  <p className="leading-relaxed">{t("backup.missingHint")}</p>
                </div>
              )}
              {!preview.changes.length && (
                <p className="text-[12px] text-muted">
                  {t("backup.noChanges")}
                </p>
              )}
              <div className="max-h-[420px] space-y-2 overflow-y-auto">
                {preview.changes.map((change, i) => (
                  <details
                    key={i}
                    className="rounded-xl border border-line px-3 py-2.5"
                  >
                    <summary className="cursor-pointer break-all text-[12px]">
                      <span className="me-2 text-muted">
                        {kinds[change.kind] || change.kind}
                      </span>
                      <span>
                        {sections[change.section] || change.section} ·{" "}
                        {change.section === "rules"
                          ? t("backup.ruleLine", { n: change.line || 1 })
                          : change.name === "Order"
                            ? t("backup.order")
                            : change.section === "settings"
                              ? label(change.name)
                              : change.name}
                      </span>
                    </summary>
                    {!!change.fields?.length && (
                      <p className="mt-2 break-all text-[11px] text-muted">
                        {change.fields.map(label).join(" · ")}
                      </p>
                    )}
                    <div className="mt-3 grid min-w-0 gap-3 text-[11px] md:grid-cols-2">
                      <div className="min-w-0">
                        <p className="mb-1 font-medium text-muted">
                          {t("backup.before")}
                        </p>
                        <pre className="whitespace-pre-wrap break-all rounded-lg bg-fg/5 p-2">
                          {differenceValue(change, change.before)}
                        </pre>
                      </div>
                      <div className="min-w-0">
                        <p className="mb-1 font-medium text-muted">
                          {t("backup.after")}
                        </p>
                        <pre className="whitespace-pre-wrap break-all rounded-lg bg-fg/5 p-2">
                          {differenceValue(change, change.after)}
                        </pre>
                      </div>
                    </div>
                  </details>
                ))}
              </div>
              <p className="text-[12px] leading-relaxed text-muted">
                {t("backup.confirmHint")}
              </p>
              {preview.warning_details
                .map(messageText)
                .filter(Boolean)
                .map((warning, i) => (
                  <p className="text-[11px] leading-relaxed text-muted" key={i}>
                    {warning}
                  </p>
                ))}
              <div className="flex flex-wrap gap-2">
                <button
                  className="btn-primary"
                  disabled={
                    busy || !preview.can_apply || !preview.changes.length
                  }
                  onClick={apply}
                >
                  <ShieldCheck size={14} />
                  {t("backup.apply")}
                </button>
                <button
                  className="btn-ghost"
                  disabled={busy || !request}
                  onClick={() => request && inspect(request, source)}
                >
                  {t("backup.recheck")}
                </button>
                <button
                  className="btn-ghost"
                  disabled={busy}
                  onClick={() => {
                    setPreview(undefined);
                    setRequest(undefined);
                  }}
                >
                  {t("backup.cancel")}
                </button>
              </div>
            </div>
          </section>
        )}
        <section className="space-y-3">
          <div className="px-1">
            <h2 className="font-semibold">{t("backup.history")}</h2>
            <p className="mt-1 text-[12px] leading-relaxed text-muted">
              {t("backup.localHint")}
            </p>
            {!!data?.unreadable?.length && (
              <p className="mt-2 rounded-lg bg-warn/10 px-3 py-2 text-[12px] text-warn" role="status" data-backup-unreadable>
                {t("backup.unreadable", { n: data.unreadable.length })}
              </p>
            )}
          </div>
          {error ? (
            <div className="card p-5" role="alert">
              <p className="text-[12px]">{t("backup.loadFailed")}</p>
              <button className="btn-ghost mt-3" onClick={reload}>
                {t("page.retry")}
              </button>
            </div>
          ) : !data ? (
            <PageLoad shape="rows" onRetry={reload} />
          ) : !data.backups.length ? (
            <div className="card p-5 text-[12px] text-muted">
              {t("backup.empty")}
            </div>
          ) : (
            <div className="card divide-y divide-line overflow-hidden">
              {data.backups.map((point) => (
                <div
                  key={point.id}
                  className="flex flex-wrap items-center justify-between gap-3 px-5 py-4"
                >
                  <div className="min-w-0">
                    <p className="flex items-center gap-2 text-[13px] font-medium">
                      {time(point.created_at)}
                      {point.kind === "auto" && (
                        <span className="rounded bg-accent/15 px-1.5 text-[10.5px] font-normal text-accent-ink" data-backup-kind="auto">
                          {t("backup.kindAuto")}
                        </span>
                      )}
                    </p>
                    <p className="mt-1 break-all text-[11px] text-muted" title={point.reason}>
                      {reasons[point.reason] || assistantReason(point) || changeReason(point) || overrideReason(point.reason) || groupReason(point.reason) || (point.reason.startsWith("before rule edit: ") && t("backup.reason.ruleEdit")) || point.reason} ·{" "}
                      {bytes(point.size)}
                    </p>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <button
                      className="btn-ghost"
                      disabled={busy || exportBlocked}
                      onClick={() => exportFile(point.id)}
                      data-backup-point-download
                      aria-label={`${t("backup.download")} ${time(point.created_at)}`}
                    >
                      {act === point.id ? <Loader2 size={13} className="animate-spin" /> : <Download size={13} />}
                    </button>
                    <button
                      className="btn-ghost"
                      disabled={busy}
                      onClick={() =>
                        inspect({ backup_id: point.id }, time(point.created_at))
                      }
                    >
                      <RotateCcw size={13} />
                      {t("backup.rollback")}
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>
        <section className="space-y-3" data-backup-auto>
          <div className="px-1">
            <h2 className="font-semibold">{t("backup.auto")}</h2>
            <p className="mt-1 text-[12px] leading-relaxed text-muted">{t("backup.autoHint")}</p>
          </div>
          <AutoBackupCard onSaved={reload} />
          <WebDAVCard onRestore={inspect} />
        </section>
      </div>
      {migration && <MigrationDialog onClose={() => setMigration(false)} onDone={result => {setMigration(false);reload();refresh();setNotice(t(result.applied ? "migration.done" : "migration.unchanged"));}} />}
    </>
  );
}
