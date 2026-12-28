import { useEffect, useState } from "react";
import { Loader2, RefreshCw } from "lucide-react";
import { api, type MigrationCandidate, type ProfileMigrationResult } from "../api";
import { dateLocale, type Key, useT } from "../i18n";
import { Modal, Radio, useToast } from "./ui";
import { ProfileImportPreview, takenByDefault } from "./ProfileImportPreview";

const reasonKeys: Record<string, Key> = {
  permission: "migration.reason.permission", cloud: "migration.reason.cloud", missing: "migration.reason.missing",
  large: "migration.reason.large", invalid: "migration.reason.invalid", unsupported: "migration.reason.unsupported",
};

export function MigrationDialog({ onClose, onDone }: { onClose: () => void; onDone: (result: ProfileMigrationResult) => void }) {
  const { t, lang } = useT();
  const toast = useToast();
  const [profiles, setProfiles] = useState<MigrationCandidate[]>([]);
  const [selected, setSelected] = useState("");
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [generation, setGeneration] = useState(0);
  const [preview, setPreview] = useState<ProfileMigrationResult>();
  const [override, setOverride] = useState<string[]>([]);

  useEffect(() => {
    let active = true;
    setLoading(true);
    setFailed(false);
    setPreview(undefined);
    api.detectProfiles().then(({ profiles: found }) => {
      if (!active) return;
      setProfiles(found);
      setSelected(previous => found.some(p => p.id === previous && p.available) ? previous : (found.find(p => p.available && p.current) ?? found.find(p => p.available))?.id ?? "");
    }).catch(error => { if (active) {setFailed(true);toast.fail(error);} })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [generation]);

  const run = async (dry: boolean) => {
    setBusy(true);
    try {
      const result = await api.migrateProfile(selected, dry, dry ? undefined : preview?.preview_id, dry ? undefined : override);
      if (dry) {setPreview(result);setOverride(takenByDefault(result.settings));}
      else { toast.ok(t(result.applied ? "migration.done" : "migration.unchanged")); onDone(result); }
    } catch (error) {
      setPreview(undefined);
      toast.fail(error);
    } finally { setBusy(false); }
  };

  return <Modal title={t("migration.title")} onClose={() => { if (!busy) onClose(); }} wide footer={<>
    <button className="btn-ghost" disabled={busy || loading} onClick={() => {setPreview(undefined);setLoading(true);setGeneration(n => n + 1);}}><RefreshCw size={13} />{t("migration.refresh")}</button>
    <button className="btn-ghost" disabled={!selected || busy || loading || failed} onClick={() => run(true)}>{t("imp.preview")}</button>
    <button className="btn-primary" disabled={!preview?.preview_id || preview.source.id !== selected || busy || loading || failed} onClick={() => run(false)}>
      {busy && <Loader2 size={13} className="animate-spin" />}{t("imp.import")}
    </button>
  </>}>
    <p className="mb-3 text-[12px] leading-relaxed text-muted">{t("migration.body")}</p>
    {loading ? <p className="flex items-center gap-2 text-[12px] text-muted" role="status"><Loader2 size={14} className="animate-spin" />{t("migration.loading")}</p>
      : failed ? <p className="text-[12px] text-bad" role="alert">{t("migration.loadFailed")}</p>
      : profiles.length === 0 ? <p className="rounded-lg bg-fg/[0.03] p-4 text-[12px] text-muted" role="status">{t("migration.empty")}</p>
        : <div className="max-h-56 divide-y divide-line overflow-y-auto rounded-lg border border-line" role="radiogroup" aria-label={t("migration.sources")}>
          {profiles.map(profile => <label key={profile.id} className={`flex items-start gap-3 p-3 ${profile.available ? "cursor-pointer" : "opacity-70"}`}>
            <Radio name="migration-source" className="mt-1" checked={selected === profile.id} disabled={!profile.available || busy} onChange={() => { setSelected(profile.id); setPreview(undefined); }} />
            <span className="min-w-0 flex-1 text-[12px]">
              <span className="flex flex-wrap items-center gap-x-2 gap-y-1 font-medium"><span className="break-all">{profile.name}</span>{profile.current && <span className="rounded bg-accent/10 px-1.5 text-[10px] text-accent2">{t("migration.current")}</span>}</span>
              <span className="mt-0.5 block text-[11px] text-muted">{profile.software}{new Date(profile.modified_at).getFullYear() > 1 && ` · ${new Date(profile.modified_at).toLocaleString(dateLocale(lang))}`}</span>
              <span className={`mt-1 block ${profile.available ? "text-muted" : "text-bad"}`}>{profile.available ? t("migration.counts", { nodes: profile.proxies, groups: profile.groups }) : t(reasonKeys[profile.reason_code ?? ""] ?? "migration.reason.unreadable")}</span>
            </span>
          </label>)}
        </div>}
    {preview && <>
      <p className="mt-3 text-[12px] leading-relaxed text-warn">{t("migration.replace")}</p>
      <ProfileImportPreview result={preview} override={override} onOverride={setOverride} />
    </>}
  </Modal>;
}
