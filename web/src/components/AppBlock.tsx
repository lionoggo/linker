import { useState } from "react";
import { Lock, LockOpen } from "lucide-react";
import { api, type AppBlockStatus, type AppInfo } from "../api";
import { useT } from "../i18n";
import { changeText } from "../errors";
import { Switch, useToast } from "./ui";
import { popoverClass, usePopover } from "./filters";

// "Block when Linker is off" (docs/app-block.md): a lock button at the end
// of an app's row opens a small popover with the switch. Windows only; not
// offered for Linker itself.
export function AppBlockButton({
  app,
  block,
  direct,
  enhanced,
  onChanged,
}: {
  app: AppInfo;
  block: AppBlockStatus;
  direct: boolean; // the app's own route is Direct
  enhanced: boolean;
  onChanged: () => void;
}) {
  const { t } = useT();
  const toast = useToast();
  const p = usePopover();
  const [busy, setBusy] = useState(false);
  const on = !!app.blocked;
  const mine = block.apps.find((b) => b.name === app.name);
  const set = async (v: boolean) => {
    setBusy(true);
    try {
      toast.ok(changeText(await api.blockApp(app.name, v), t));
      onChanged();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const label = t("apps.block.label");
  return (
    <div className="relative shrink-0" ref={p.wrapRef} onBlur={p.onBlur}>
      <button
        ref={p.buttonRef}
        className={`flex h-8 w-8 items-center justify-center rounded-md transition-colors ${
          on ? "bg-accent/10 text-accent-ink hover:bg-accent/15" : "text-fg/30 hover:bg-fg/5 hover:text-fg/60"
        }`}
        aria-expanded={p.open}
        aria-haspopup="dialog"
        aria-label={`${label}: ${app.name}`}
        title={on ? t("apps.block.on") : label}
        onClick={p.toggle}
        data-app-block={app.name}
      >
        {on ? <Lock size={15} /> : <LockOpen size={15} />}
      </button>
      {p.open && (
        <div ref={p.panelRef} role="dialog" aria-label={label} onKeyDown={p.onKeyDown} className={`${popoverClass} w-80 space-y-2.5`} style={p.pos}>
          <div className="flex items-center gap-3">
            <div className="min-w-0 flex-1 text-[13px] font-medium">{label}</div>
            <Switch on={on} onChange={set} disabled={busy || (!on && direct)} label={`${label}: ${app.name}`} />
          </div>
          <p className="text-[12px] leading-relaxed text-muted">{t("apps.block.hint")}</p>
          {!on && direct && <p className="text-[12px] leading-relaxed text-warn">{t("apps.block.direct")}</p>}
          {on && !enhanced && <p className="text-[12px] leading-relaxed text-muted">{t("apps.block.proxyNote", { app: app.name })}</p>}
          {on && mine && mine.programs > 0 && (
            <p className="truncate text-[11.5px] text-fg/45" title={mine.folder}>
              {t("apps.block.covers", { n: mine.programs, folder: mine.folder })}
            </p>
          )}
          {busy ? (
            <p className="text-[11.5px] text-muted">{t("apps.block.waiting")}</p>
          ) : (
            block.needs_admin && <p className="text-[11.5px] text-fg/45">{t("apps.block.admin")}</p>
          )}
        </div>
      )}
    </div>
  );
}

// AppBlockNotice asks to confirm when an update changed a blocked app's
// programs, or when filters from an earlier setup are left (both: set the
// filters again, with administrator rights).
export function AppBlockNotice({ block, onChanged }: { block?: AppBlockStatus; onChanged: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  if (!block?.supported) return null;
  const stale = block.stale ?? [];
  const leftover = block.leftover ?? 0;
  if (stale.length === 0 && leftover === 0) return null;
  const text =
    stale.length === 1
      ? t("apps.block.updated", { app: stale[0] })
      : stale.length > 1
        ? t("apps.block.updatedMany", { n: stale.length })
        : t("apps.block.leftover", { n: leftover });
  const sync = async () => {
    setBusy(true);
    try {
      toast.ok(changeText(await api.syncAppBlock(), t));
      onChanged();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="card flex flex-wrap items-center gap-x-4 gap-y-2 border-s-2 border-warn px-5 py-3.5" data-app-block-notice>
      <Lock size={15} className="shrink-0 text-muted" />
      <p className="min-w-[16rem] flex-1 text-[13px] leading-relaxed">
        {text}
        {block.needs_admin && <span className="text-muted"> {t("apps.block.admin")}</span>}
      </p>
      <button className="btn-ghost shrink-0" disabled={busy} onClick={sync}>
        {busy ? t("apps.block.waiting") : stale.length > 0 ? t("apps.block.confirm") : t("apps.block.leftoverFix")}
      </button>
    </div>
  );
}
