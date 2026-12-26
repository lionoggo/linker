// A small detail panel under the thing that opens it. It closes on Escape,
// on a click outside and when focus leaves it, and gives focus back to
// its button.
import { useEffect, useRef, type ReactNode, type RefObject } from "react";

export function Popover({ label, trigger, onClose, className = "", children }: { label: string; trigger: RefObject<HTMLElement>; onClose: () => void; className?: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    box.current?.focus({ preventScroll: true });
    const inside = (n: EventTarget | null) => n instanceof Node && (!!box.current?.contains(n) || !!trigger.current?.contains(n));
    const key = (e: KeyboardEvent) => {
      // A dialog over the page takes its own Escape.
      if (e.key !== "Escape" || document.querySelector('[role="dialog"][aria-modal="true"]')) return;
      e.preventDefault();
      close.current();
      trigger.current?.focus();
    };
    const down = (e: MouseEvent) => {
      if (inside(e.target)) return;
      close.current();
      // Focus goes back to the button unless the click put it somewhere.
      setTimeout(() => {
        if (document.activeElement === document.body) trigger.current?.focus({ preventScroll: true });
      });
    };
    const focus = (e: FocusEvent) => !inside(e.target) && close.current();
    window.addEventListener("keydown", key);
    document.addEventListener("mousedown", down);
    document.addEventListener("focusin", focus);
    return () => {
      window.removeEventListener("keydown", key);
      document.removeEventListener("mousedown", down);
      document.removeEventListener("focusin", focus);
    };
  }, [trigger]);
  return (
    <div ref={box} role="dialog" aria-label={label} tabIndex={-1} data-pop className={`absolute top-full z-20 mt-1 cursor-auto rounded-[10px] border border-line bg-panel p-3 text-left text-[12px] font-normal tracking-normal text-fg shadow-lg ${className}`}>
      {children}
    </div>
  );
}
