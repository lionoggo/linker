import type { ReactNode } from "react";
import { MoreHorizontal } from "lucide-react";
import { popoverClass, usePopover } from "../../components/filters";

// MenuButton is a "…" button with a menu of actions. It sits inside
// clickable cards, so clicks and keys stay in it. Arrow keys move between
// the items; Esc closes and returns to the button.
export function MenuButton({
  label,
  children,
  className = "btn-icon",
  size = 14,
  icon,
}: {
  label: string;
  children: (close: () => void) => ReactNode;
  className?: string;
  size?: number;
  icon?: ReactNode;
}) {
  const p = usePopover();
  const move = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return p.onKeyDown(e);
    e.preventDefault();
    const items = [...e.currentTarget.querySelectorAll<HTMLElement>('[role="menuitem"]:not(:disabled)')];
    const i = items.indexOf(document.activeElement as HTMLElement);
    items[(i + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length]?.focus();
  };
  return (
    <div className="relative" ref={p.wrapRef} onBlur={p.onBlur} onPointerDown={p.onPointerDown} onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
      <button ref={p.buttonRef} type="button" className={className} aria-haspopup="menu" aria-expanded={p.open} aria-label={label} title={label} onClick={p.toggle}>
        {icon ?? <MoreHorizontal size={size} />}
      </button>
      {p.open && (
        <div ref={p.panelRef} role="menu" aria-label={label} onKeyDown={move} className={`${popoverClass} w-[15rem] space-y-0.5 p-1.5`} style={p.pos}>
          {children(() => p.close(true))}
        </div>
      )}
    </div>
  );
}

export function MenuItem({ onClick, icon, danger, disabled, children }: { onClick: () => void; icon?: ReactNode; danger?: boolean; disabled?: boolean; children: ReactNode }) {
  return (
    <button
      type="button"
      role="menuitem"
      disabled={disabled}
      onClick={onClick}
      className={`flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-[13px] hover:bg-fg/[0.05] focus:bg-fg/[0.05] focus:outline-none disabled:opacity-50 ${danger ? "text-bad" : ""}`}
    >
      {icon && <span className="flex w-4 shrink-0 justify-center text-muted">{icon}</span>}
      <span className="min-w-0 flex-1 truncate">{children}</span>
    </button>
  );
}

export const menuSep = <div className="my-1 h-px bg-line" role="separator" />;
