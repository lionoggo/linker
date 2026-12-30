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
  return <span className="mt-1 block" data-helper-needed>{t(status.helper === "outdated" ? "ts.helperOutdated" : "ts.helperMissing")} <HelperLink server={server} /></span>;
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
  const [open, setOpen] = useState<"mouse" | "keyboard">();
  const box = useRef<HTMLDivElement>(null);
  const more = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  // The mouse went down on More, with the menu open or not: in Safari that
  // already takes the focus out of an open menu and closes it, and the click
  // must not open it again. A click from the keyboard has no press before it.
  const press = useRef<{ open: boolean }>();
  const toggle = () => {
    const by = press.current;
    press.current = undefined;
    setOpen((by ? by.open : open) ? undefined : by ? "mouse" : "keyboard");
  };
  // Safari does not focus a button that is clicked, and Escape outside the
  // menu closes the whole panel: the open menu takes the focus itself. A press
  // on an item then leaves it there, on Safari too, so the click still counts.
  useLayoutEffect(() => { if (open) menu.current?.focus({ preventScroll: true }); }, [open]);
  return <div className="relative shrink-0" ref={box} onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOpen(undefined); }} onKeyDown={(e) => {
    if (e.key === "Escape" && open) { e.stopPropagation(); setOpen(undefined); more.current?.focus(); }
    // The menu itself is no tab stop: Shift+Tab goes on from the button.
    if (e.key === "Tab" && e.shiftKey && e.target === menu.current) more.current?.focus();
    if (["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key) && open) {
      const buttons = [...(box.current?.querySelectorAll<HTMLButtonElement>("[role=menuitem]:not(:disabled)") ?? [])];
      if (!buttons.length) return;
      e.preventDefault(); const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
      buttons[e.key === "Home" ? 0 : e.key === "End" ? buttons.length - 1 : (at + (e.key === "ArrowUp" ? -1 : 1) + buttons.length) % buttons.length]?.focus();
    }
  }}>
    <button className="btn-icon" aria-label={t("ts.more")} aria-expanded={!!open} aria-haspopup="menu" disabled={disabled} ref={more} onMouseDown={() => { press.current = { open: !!open }; }} onKeyDown={() => { press.current = undefined; }} onClick={toggle}><MoreHorizontal size={18} /></button>
    {open && <div role="menu" aria-label={t("ts.more")} ref={menu} tabIndex={-1} className={`absolute right-0 top-full z-10 mt-1 min-w-56 rounded-xl border border-line bg-panel p-1 shadow-lg ${open === "mouse" ? "focus-visible:outline-none" : ""}`}>
      {items.map((item) => <button key={item.label} role="menuitem" disabled={item.disabled} className={`flex min-h-11 w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-[13px] hover:bg-fg/[0.04] disabled:opacity-50 ${item.danger ? "text-bad" : "text-fg"}`} onClick={() => { setOpen(undefined); item.onClick(); }}>{item.icon}{item.label}</button>)}
    </div>}
  </div>;
}
