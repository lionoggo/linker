import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ChevronRight, MoreHorizontal } from "lucide-react";
import type { TailnetPeer } from "../api";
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

export function peerName(peer: TailnetPeer) { return peer.host_name || peer.dns_name || peer.ips?.[0] || peer.id; }

// onlineFirst is the order of the other devices, in the card and the panel.
export function onlineFirst(peers: TailnetPeer[] = []): TailnetPeer[] {
  return [...peers.filter((p) => p.online), ...peers.filter((p) => !p.online)];
}

// DeviceRow is one device of the tailnet; it opens the device's details.
// online: its state, in words and a dot. icon takes the dot's place where
// the state is said elsewhere.
export function DeviceRow({ peer, self, online, icon, disabled, onOpen }: { peer: TailnetPeer; self?: boolean; online?: boolean; icon?: ReactNode; disabled?: boolean; onOpen: (opener: HTMLButtonElement) => void }) {
  const { t } = useT();
  const name = peerName(peer);
  const state = online === undefined ? undefined : t(online ? "ts.online" : "ts.offline");
  return <button className="flex min-h-16 w-full items-center gap-3 border-t border-line/70 px-4 py-3 text-left first:border-0 hover:bg-fg/[0.025]" disabled={disabled} title={name} aria-label={self ? `${t("ts.thisDevice")} ${name}` : t("ts.viewDevice", { name })} aria-description={state} onClick={(e) => onOpen(e.currentTarget)} data-tailnet-self={self || undefined} data-tailnet-peer={self ? undefined : peer.id}>
    {icon ?? <span className={`h-2 w-2 shrink-0 rounded-full ${online ? "bg-good" : "bg-muted/60"}`} />}
    <span className="min-w-0 flex-1"><span className="flex text-[13px] font-medium"><span className="truncate">{name}</span>{self && <span className="shrink-0 whitespace-pre"> · {t("ts.thisDevice")}</span>}</span><span className="mt-1 block truncate text-[12px] text-muted">{peer.ips?.find((ip) => !ip.includes(":")) || peer.ips?.[0]}</span></span>
    {state && <span className={`shrink-0 text-[11px] ${online ? "text-good" : "text-muted"}`}>{state}</span>}
    <ChevronRight size={16} className="shrink-0 text-muted" />
  </button>;
}

export function TailnetList({ children }: { children: ReactNode }) {
  return <div className="overflow-hidden rounded-xl border border-line/60 bg-panel">{children}</div>;
}

export function TailnetMenu({ items, disabled }: { items: { label: string; icon: ReactNode; onClick: () => void; disabled?: boolean; danger?: boolean }[]; disabled?: boolean }) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  // The card is the last on its page: bring a menu below the fold into view.
  useLayoutEffect(() => { if (open) box.current?.querySelector("[role=menu]")?.scrollIntoView({ block: "nearest" }); }, [open]);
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
