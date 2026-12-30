import { useRef, useState, type ReactNode } from "react";
import { MoreHorizontal } from "lucide-react";
import { useT } from "../i18n";
import { goTo, useApp } from "../state";
import { needsManualHelper } from "./Enhanced";

// HelperLink goes to where Settings installs or upgrades the Linker Helper:
// its own row, or enhanced mode's where a person starts it by hand (a server
// has no enhanced mode). onLeave closes the dialog the link is in.
function HelperLink({ server, onLeave }: { server: boolean; onLeave?: () => void }) {
  const { t } = useT();
  const { status } = useApp();
  return <button className="text-accent2 hover:underline" onClick={() => { onLeave?.(); goTo("settings", needsManualHelper(status) && !server ? "enhanced" : "helper"); }} data-helper-link>{t("ts.helperOpen")}</button>;
}

// HelperHint: enhanced mode is on without a Helper that fits, so the
// built-in tailnet cannot be turned on yet.
export function HelperHint({ server, onLeave }: { server: boolean; onLeave: () => void }) {
  const { t } = useT();
  return <>{t("ts.helperHint")} <HelperLink server={server} onLeave={onLeave} /></>;
}

// HelperNeeded says in the Tailscale card that the Helper is not there yet.
export function HelperNeeded({ server }: { server: boolean }) {
  const { t } = useT();
  const { status } = useApp();
  if (!status?.helper || status.helper === "ready") return null;
  return <p className="px-5 pb-4 text-[12px] text-muted" data-helper-needed>{t(status.helper === "outdated" ? "ts.helperOutdated" : "ts.helperMissing")} <HelperLink server={server} /></p>;
}

export function TailnetList({ children }: { children: ReactNode }) {
  return <div className="overflow-hidden rounded-xl border border-line/60 bg-panel">{children}</div>;
}

export function TailnetMenu({ items, disabled }: { items: { label: string; icon: ReactNode; onClick: () => void; disabled?: boolean; danger?: boolean }[]; disabled?: boolean }) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  return <div className="relative shrink-0" ref={box} onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOpen(false); }} onKeyDown={(e) => {
    if (e.key === "Escape" && open) { e.stopPropagation(); setOpen(false); box.current?.querySelector<HTMLButtonElement>("button")?.focus(); }
    if (["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key) && open) {
      const buttons = [...(box.current?.querySelectorAll<HTMLButtonElement>("[role=menuitem]:not(:disabled)") ?? [])];
      if (!buttons.length) return;
      e.preventDefault(); const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
      buttons[e.key === "Home" ? 0 : e.key === "End" ? buttons.length - 1 : (at + (e.key === "ArrowUp" ? -1 : 1) + buttons.length) % buttons.length]?.focus();
    }
  }}>
    <button className="btn-icon" aria-label={t("ts.more")} aria-expanded={open} aria-haspopup="menu" disabled={disabled} onClick={() => setOpen(!open)}><MoreHorizontal size={18} /></button>
    {open && <div role="menu" aria-label={t("ts.more")} className="absolute right-0 top-full z-10 mt-1 min-w-56 rounded-xl border border-line bg-panel p-1 shadow-lg">
      {items.map((item) => <button key={item.label} role="menuitem" disabled={item.disabled} className={`flex min-h-11 w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-[13px] hover:bg-fg/[0.04] disabled:opacity-50 ${item.danger ? "text-bad" : "text-fg"}`} onClick={() => { setOpen(false); item.onClick(); }}>{item.icon}{item.label}</button>)}
    </div>}
  </div>;
}
