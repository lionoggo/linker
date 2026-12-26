import { useState } from "react";
import { AlertCircle, ArrowDownToLine, ChevronDown, ChevronRight, Loader2, Package, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api, type ModuleInfo, type ModulePreview, type ModuleSkip } from "../api";
import { changeText } from "../errors";
import { useT, type Key, type T } from "../i18n";
import { Modal, Segmented, Switch, usePoll, useToast } from "./ui";

// skipText says where a skipped part was and why.
function skipText(s: ModuleSkip, t: T): string {
  const where = s.line ? t("mod.skip.line", { section: s.section, line: s.line }) : s.lines ? t("mod.skip.lines", { section: s.section, n: s.lines }) : `[${s.section}]`;
  const key = `mod.reason.${s.code}`;
  const why = t(key as Key, { key: s.key ?? "" });
  return `${where}: ${why === key ? s.reason : why}`;
}

function Chips({ items, more }: { items: string[]; more?: number }) {
  const { t } = useT();
  return (
    <div className="mt-1 flex flex-wrap gap-1">
      {items.map((s) => (
        <span key={s} className="selectable rounded bg-fg/[0.07] px-1.5 py-px font-mono text-[11px]">
          {s}
        </span>
      ))}
      {more ? <span className="px-1 text-[11px] text-muted">{t("mod.more", { n: more })}</span> : null}
    </div>
  );
}

// PreviewBody shows what adding or updating a module would do.
function PreviewBody({ pv }: { pv: ModulePreview }) {
  const { t } = useT();
  const lines = (label: string, items: string[] | undefined, sign: string, tone: string) =>
    items && items.length > 0 ? (
      <div>
        <div className="label">{label}</div>
        <div className="mt-1 max-h-40 overflow-y-auto rounded-lg bg-fg/[0.03] px-2.5 py-1.5 font-mono text-[11.5px]">
          {items.map((r) => (
            <div key={r} className={`selectable break-all ${tone}`}>
              {sign} {r}
            </div>
          ))}
        </div>
      </div>
    ) : null;
  return (
    <div className="space-y-3 text-[13px]">
      <div>
        <div className="font-medium">{pv.name}</div>
        {pv.description && <div className="text-[12px] text-muted">{pv.description}</div>}
        <div className="mt-1 text-[12px] text-muted">{t("mod.counts", { rules: pv.rules, hosts: pv.hosts, dns: pv.dns_policy })}</div>
      </div>
      {pv.sites.length > 0 && (
        <div>
          <div className="label">{t("mod.sites")}</div>
          <Chips items={pv.sites} more={pv.sites_more} />
        </div>
      )}
      {pv.overrides && pv.overrides.length > 0 && (
        <div className="rounded-lg bg-warn/10 px-3 py-2 text-[12px]">
          <div className="flex items-center gap-1.5 font-medium text-warn">
            <AlertCircle size={13} /> {t("mod.overrides")}
          </div>
          <Chips items={pv.overrides} />
        </div>
      )}
      {lines(t("mod.added"), pv.rules_added, "+", "text-good")}
      {lines(t("mod.removed"), pv.rules_removed, "−", "text-bad")}
      {pv.hosts_changed && pv.hosts_changed.length > 0 && (
        <div>
          <div className="label">{t("mod.hostsChanged")}</div>
          <Chips items={pv.hosts_changed} />
        </div>
      )}
      {pv.dns_changed && pv.dns_changed.length > 0 && (
        <div>
          <div className="label">{t("mod.dnsChanged")}</div>
          <Chips items={pv.dns_changed} />
        </div>
      )}
      {pv.skipped && pv.skipped.length > 0 && (
        <div>
          <div className="label">{t("mod.skipped")}</div>
          <ul className="mt-1 space-y-0.5 text-[12px] text-muted">
            {pv.skipped.map((s, i) => (
              <li key={i}>{skipText(s, t)}</li>
            ))}
          </ul>
          <div className="mt-1 text-[11px] text-muted">{t("mod.neverRun")}</div>
        </div>
      )}
    </div>
  );
}

// AddModuleDialog reads a module from an address or pasted text, shows the
// preview, and adds it only when confirmed.
function AddModuleDialog({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const [from, setFrom] = useState<"url" | "text">("url");
  const [url, setURL] = useState("");
  const [text, setText] = useState("");
  const [name, setName] = useState("");
  const [via, setVia] = useState("proxy");
  const [pv, setPV] = useState<ModulePreview>();
  const [busy, setBusy] = useState(false);
  const ready = from === "url" ? url.trim() !== "" : text.trim() !== "";
  const preview = async () => {
    setBusy(true);
    try {
      setPV(await api.previewModule({ ...(from === "url" ? { url: url.trim() } : { text }), name: name.trim() || undefined, via }));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const apply = async () => {
    if (!pv?.preview_id) return;
    setBusy(true);
    try {
      toast.ok(changeText(await api.applyModule(pv.preview_id), t));
      onDone();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      title={t("mod.addTitle")}
      onClose={onClose}
      wide={!!pv}
      footer={
        pv ? (
          <>
            <button className="btn-ghost" disabled={busy} onClick={() => setPV(undefined)}>
              {t("mod.back")}
            </button>
            <button className="btn-primary" disabled={busy} onClick={apply}>
              {busy && <Loader2 size={13} className="animate-spin" />} {t("mod.addConfirm")}
            </button>
          </>
        ) : (
          <button className="btn-primary" disabled={busy || !ready} onClick={preview}>
            {busy && <Loader2 size={13} className="animate-spin" />} {t("mod.preview")}
          </button>
        )
      }
    >
      {pv ? (
        <PreviewBody pv={pv} />
      ) : (
        <div className="space-y-3">
          <Segmented
            value={from}
            onChange={setFrom}
            options={[
              { value: "url", label: t("mod.fromURL") },
              { value: "text", label: t("mod.fromText") },
            ]}
          />
          {from === "url" ? (
            <label className="block">
              <span className="label">{t("mod.url")}</span>
              <input autoFocus className="field mt-1 w-full font-mono text-[12px]" placeholder="https://…/x.sgmodule" value={url} onChange={(e) => setURL(e.target.value)} spellCheck={false} />
              <span className="mt-1 block text-[11px] text-muted">{t("mod.urlHint")}</span>
            </label>
          ) : (
            <label className="block">
              <span className="label">{t("mod.text")}</span>
              <textarea
                autoFocus
                className="field mt-1 h-40 w-full resize-y py-2 font-mono text-[11.5px]"
                placeholder={"#!name=…\n[Rule]\nDOMAIN-SUFFIX,example.com,REJECT"}
                value={text}
                onChange={(e) => setText(e.target.value)}
                spellCheck={false}
              />
            </label>
          )}
          <label className="block">
            <span className="label">{t("mod.name")}</span>
            <input className="field mt-1 w-full" placeholder={t("mod.namePlaceholder")} value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <div>
            <span className="label">{t("mod.via")}</span>
            <div className="mt-1">
              <Segmented
                compact
                value={via}
                onChange={setVia}
                options={[
                  { value: "proxy", label: t("mod.via.proxy") },
                  { value: "auto", label: t("mod.via.auto") },
                  { value: "direct", label: t("mod.via.direct") },
                ]}
              />
            </div>
            <span className="mt-1 block text-[11px] text-muted">{t("mod.viaHint")}</span>
          </div>
        </div>
      )}
    </Modal>
  );
}

// UpdateDialog shows what a module's newer version changes; it is used
// only when confirmed.
function UpdateDialog({ pv, onClose, onDone }: { pv: ModulePreview; onClose: () => void; onDone: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const apply = async () => {
    if (!pv.preview_id) return;
    setBusy(true);
    try {
      toast.ok(changeText(await api.applyModule(pv.preview_id), t));
      onDone();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      title={t("mod.updateTitle", { name: pv.name })}
      onClose={onClose}
      wide
      footer={
        <button className="btn-primary" disabled={busy || !pv.preview_id} onClick={apply}>
          {busy && <Loader2 size={13} className="animate-spin" />} {t("mod.updateConfirm")}
        </button>
      }
    >
      <PreviewBody pv={pv} />
    </Modal>
  );
}

// Modules lists the modules on the Rules page: a switch each, the rules
// they add, what was skipped, a waiting update, and adding a new one.
export function Modules({ onChanged }: { onChanged?: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const { data, reload } = usePoll(api.modules, 30000);
  const [adding, setAdding] = useState(false);
  const [update, setUpdate] = useState<ModulePreview>();
  const [open, setOpen] = useState<string>();
  const [busy, setBusy] = useState<string>();
  const mods = data?.modules ?? [];
  const done = () => {
    setAdding(false);
    setUpdate(undefined);
    reload();
    onChanged?.();
  };
  const act = async (m: ModuleInfo, f: () => Promise<Parameters<typeof changeText>[0]>) => {
    setBusy(m.name);
    try {
      toast.ok(changeText(await f(), t));
      reload();
      onChanged?.();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(undefined);
    }
  };
  const check = async (m: ModuleInfo) => {
    setBusy(m.name);
    try {
      const pv = await api.checkModule(m.name);
      if (pv.unchanged || !pv.preview_id) toast.ok(t("mod.upToDate", { name: m.name }));
      else setUpdate(pv);
      reload();
    } catch (e) {
      toast.fail(e);
      reload();
    } finally {
      setBusy(undefined);
    }
  };
  return (
    <section className="card mb-4 overflow-hidden" aria-label={t("mod.title")}>
      <div className="flex items-center gap-3 border-b border-line px-5 py-2.5">
        <div className="min-w-0 flex-1">
          <div className="label flex items-center gap-1.5">
            <Package size={13} /> {t("mod.title")}
          </div>
          <div className="mt-0.5 text-[12px] text-muted">{t("mod.hint")}</div>
        </div>
        <button className="btn-ghost h-8 shrink-0 px-3 text-[12px]" onClick={() => setAdding(true)}>
          <Plus size={13} /> {t("mod.add")}
        </button>
      </div>
      {mods.length === 0 && <div className="px-5 py-3 text-[12px] text-muted">{t("mod.none")}</div>}
      {mods.map((m) => {
        const expanded = open === m.name;
        return (
          <div key={m.name} className="border-b border-line/60 last:border-0">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3">
              <button className="btn-icon -ms-1.5 h-6 w-6 shrink-0" aria-expanded={expanded} aria-label={t("mod.showRules", { name: m.name })} onClick={() => setOpen(expanded ? undefined : m.name)}>
                {expanded ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
              </button>
              <div className="min-w-[12rem] flex-1">
                <div className={`font-medium ${m.enabled ? "" : "text-muted"}`}>{m.name}</div>
                <div className="mt-0.5 text-[12px] text-muted">
                  {t("mod.counts", { rules: m.rules.length, hosts: m.hosts, dns: m.dns_policy })}
                  {" · "}
                  <span className="break-all">{m.remote ? m.source : t("mod.pasted")}</span>
                  {m.left_out && m.left_out.length > 0 && <span className="text-warn"> · {t("mod.leftOut", { n: m.left_out.length })}</span>}
                </div>
                {m.last_error && <div className="mt-0.5 text-[12px] text-bad">{m.last_error}</div>}
              </div>
              <div className="flex shrink-0 items-center gap-2">
                {m.update && (
                  <button className="btn-primary h-8 px-3 text-[12px]" onClick={() => setUpdate(m.update)}>
                    <ArrowDownToLine size={13} /> {t("mod.updateAvailable")}
                  </button>
                )}
                {m.remote && !m.update && (
                  <button className="btn-icon" aria-label={t("mod.check", { name: m.name })} title={t("mod.check", { name: m.name })} disabled={busy === m.name} onClick={() => check(m)}>
                    {busy === m.name ? <Loader2 size={14} className="animate-spin" /> : <RefreshCw size={14} />}
                  </button>
                )}
                <button className="btn-icon" aria-label={t("mod.remove", { name: m.name })} title={t("mod.remove", { name: m.name })} disabled={busy === m.name} onClick={() => act(m, () => api.removeModule(m.name))}>
                  <Trash2 size={14} />
                </button>
                <Switch on={m.enabled} disabled={busy === m.name} label={t("mod.switch", { name: m.name })} onChange={(on) => act(m, () => api.setModuleEnabled(m.name, on))} />
              </div>
            </div>
            {expanded && (
              <div className="space-y-2 px-5 pb-3 ps-12 text-[12px]">
                {m.description && <div className="text-muted">{m.description}</div>}
                <div className="max-h-48 overflow-y-auto rounded-lg bg-fg/[0.03] px-2.5 py-1.5 font-mono text-[11.5px]">
                  {m.rules.map((r, i) => (
                    <div key={i} className="selectable break-all">
                      {r}
                    </div>
                  ))}
                  {m.left_out?.map((r, i) => (
                    <div key={"x" + i} className="selectable break-all text-muted line-through" title={t("mod.leftOutHint")}>
                      {r}
                    </div>
                  ))}
                </div>
                {m.skipped && m.skipped.length > 0 && (
                  <div className="text-muted">
                    <span className="label">{t("mod.skipped")}</span>
                    <ul className="mt-0.5 space-y-0.5">
                      {m.skipped.map((s, i) => (
                        <li key={i}>{skipText(s, t)}</li>
                      ))}
                    </ul>
                  </div>
                )}
              </div>
            )}
          </div>
        );
      })}
      {adding && <AddModuleDialog onClose={() => setAdding(false)} onDone={done} />}
      {update && <UpdateDialog pv={update} onClose={() => setUpdate(undefined)} onDone={done} />}
    </section>
  );
}
