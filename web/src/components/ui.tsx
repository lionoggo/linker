import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { X } from "lucide-react";
import { LinkerError } from "../api";
import { useT, type T } from "../i18n";
import { delayFailure, errorText } from "../errors";

export function Switch({ on, onChange, disabled, label }: { on: boolean; onChange: (v: boolean) => void; disabled?: boolean; label: string }) {
  return (
    <button
      role="switch"
      aria-checked={on}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!on)}
      className={`relative h-[22px] w-[38px] shrink-0 rounded-full transition-colors disabled:opacity-50 ${on ? "bg-accent2" : "bg-fg/15"}`}
    >
      <span className={`absolute top-[2px] h-[18px] w-[18px] rounded-full bg-white shadow transition-all ${on ? "left-[18px]" : "left-[2px]"}`} />
    </button>
  );
}

export function Segmented<T extends string>({ value, options, onChange, compact, full, label, tabs }: { value: T; options: { value: T; label: string }[]; onChange: (v: T) => void; compact?: boolean; full?: boolean; label?: string;
  // tabs: the options switch what the page shows. They are then a tab list
  // (arrows, Home and End; one tab stop), each marked data-<tabs>.
  tabs?: string }) {
  // Choosing a tab may rebuild the page around the list, so focus is put
  // on the new tab after it is drawn.
  const move = (e: React.KeyboardEvent, i: number) => {
    const n = options.length;
    const to = e.key === "ArrowRight" ? (i + 1) % n : e.key === "ArrowLeft" ? (i + n - 1) % n : e.key === "Home" ? 0 : e.key === "End" ? n - 1 : -1;
    if (to < 0) return;
    e.preventDefault();
    const next = options[to].value;
    onChange(next);
    requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-${tabs}="${next}"]`)?.focus());
  };
  return (
    <div className={`${full ? "flex w-full" : "inline-flex"} rounded-lg bg-fg/[0.06] p-0.5`} role={tabs ? "tablist" : "group"} aria-label={label}>
      {options.map((o, i) => (
        <button
          key={o.value}
          type="button"
          onClick={() => onChange(o.value)}
          aria-pressed={tabs ? undefined : value === o.value}
          {...(tabs ? { role: "tab", "aria-selected": value === o.value, tabIndex: value === o.value ? 0 : -1, [`data-${tabs}`]: o.value, onKeyDown: (e: React.KeyboardEvent) => move(e, i) } : {})}
          className={`h-7 whitespace-nowrap rounded-md ${compact ? "px-2.5" : "px-3.5"} ${full ? "min-w-0 flex-1" : ""} text-[13px] font-medium transition-all ${
            value === o.value ? "bg-panel text-fg shadow-sm" : "text-muted hover:text-fg"
          }`}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

export function latencyTone(ms?: number, error?: string) {
  if (error) return "text-bad";
  if (ms === undefined) return "text-muted";
  if (ms < 200) return "text-good";
  if (ms < 500) return "text-warn";
  return "text-bad";
}

// Latency is a measured delay, or why the test failed ("Timed out", "Not
// reachable · Connection refused"); detail shows the cause, otherwise it
// is in the tooltip with the core's own message.
export function Latency({ ms, error, code, detail, stale }: { ms?: number; error?: string; code?: string; detail?: boolean; stale?: boolean }) {
  const { t } = useT();
  const f = delayFailure({ error, error_code: code }, t);
  if (f) {
    const tip = f.cause ? `${f.cause} — ${f.raw}` : f.raw;
    return (
      <span className={`whitespace-nowrap text-[11px] ${stale ? "text-muted/70" : "text-bad"}`} title={tip}>
        {f.label}
        {detail && f.cause && <span className={stale ? "" : "text-bad/80"}> · {f.cause}</span>}
      </span>
    );
  }
  if (ms === undefined) return <span className="font-mono text-[11px] text-muted/60">—</span>;
  return <span className={`font-mono text-[11px] tabular-nums ${stale ? "text-muted/70" : latencyTone(ms)}`}>{ms} ms</span>;
}

// STALE_MS: a latency measured longer ago than this is shown greyed out,
// still there but no longer taken as how the line is now.
export const STALE_MS = 24 * 60 * 60 * 1000;
export const delayStale = (at?: string) => !!at && Date.now() - Date.parse(at) > STALE_MS;

// ago says how long ago an ISO time was: just now, minutes, hours or days.
// It is the one place the app words relative times; pages handle a missing
// time themselves ("never", nothing, ...).
export function ago(at: string, t: T): string {
  const min = Math.max(0, Math.floor((Date.now() - Date.parse(at)) / 60000));
  if (min < 1) return t("delay.now");
  if (min < 60) return t("delay.min", { n: min });
  const h = Math.floor(min / 60);
  if (h < 48) return t("delay.hour", { n: h });
  return t("delay.day", { n: Math.floor(h / 24) });
}

export function PageHeader({ title, subtitle, children, full }: { title: string; subtitle?: string; children?: ReactNode;
  full?: boolean; // the subtitle takes the lines it needs instead of two
}) {
  return (
    <div className="drag flex shrink-0 flex-wrap items-end justify-between gap-x-4 gap-y-3 px-10 pb-6 pt-10">
      <div className="min-w-[12rem] flex-1">
        <h1 className="truncate text-[18px] font-semibold tracking-tight">{title}</h1>
        {subtitle && <p className={`mt-1 text-[13px] text-muted ${full ? "" : "line-clamp-2"}`}>{subtitle}</p>}
      </div>
      <div className="no-drag flex items-center gap-2">{children}</div>
    </div>
  );
}

export function Empty({ icon, title, children }: { icon: ReactNode; title: string; children?: ReactNode }) {
  return (
    <div className="card flex flex-col items-center gap-3 px-6 py-12 text-center">
      <div className="text-muted">{icon}</div>
      <div className="text-[14px] font-semibold">{title}</div>
      {children && <div className="max-w-md text-[13px] text-muted">{children}</div>}
    </div>
  );
}

export function Modal({ title, onClose, children, footer, wide, side, flush, leading, trailing, bodyRef, bodyClassName }: { title: string; onClose: () => void; children: ReactNode; footer?: ReactNode; wide?: boolean | "xl"; side?: boolean; flush?: boolean; leading?: ReactNode; trailing?: ReactNode; bodyRef?: React.RefObject<HTMLDivElement>; bodyClassName?: string }) {
  const { t } = useT();
  const box = useRef<HTMLDivElement>(null);
  const foot = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const k = (e: KeyboardEvent) => {
      const dialogs = document.querySelectorAll('[role="dialog"]');
      if (e.key === "Escape" && dialogs[dialogs.length - 1] === box.current) onClose();
    };
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  }, [onClose]);
  // Focus moves into the dialog when it opens and back where it was when
  // it closes, so keyboard users stay in place.
  // Taken while rendering: by the time effects run, autoFocus has moved it.
  const [before] = useState(() => document.activeElement as HTMLElement | null);
  useEffect(() => {
    const first = box.current?.querySelector<HTMLElement>("[autofocus], input:not([type=hidden]):not(:disabled), textarea:not(:disabled), select:not(:disabled)");
    (first ?? box.current)?.focus();
    return () => before?.focus?.();
  }, [before]);
  const focusables = () =>
    [...(box.current?.querySelectorAll<HTMLElement>("a[href], button:not(:disabled), input:not(:disabled):not([type=hidden]), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex='-1'])") ?? [])].filter((el) => el.offsetParent !== null);
  const onKeyDown = (e: React.KeyboardEvent) => {
    // Tab stays inside the dialog.
    if (e.key === "Tab") {
      const els = focusables();
      if (!els.length) return;
      const i = els.indexOf(document.activeElement as HTMLElement);
      if (e.shiftKey && i <= 0) (e.preventDefault(), els[els.length - 1].focus());
      else if (!e.shiftKey && i === els.length - 1) (e.preventDefault(), els[0].focus());
    }
    // Enter in a one-line field presses the dialog's main button, as in a
    // form; forms handle Enter themselves.
    const el = e.target as HTMLElement;
    if (e.key === "Enter" && !e.nativeEvent.isComposing && el.tagName === "INPUT" && !["checkbox", "radio", "button", "submit"].includes((el as HTMLInputElement).type) && !el.closest("form")) {
      const primary = [...(foot.current?.querySelectorAll<HTMLButtonElement>(".btn-primary") ?? [])].pop();
      if (primary && !primary.disabled) (e.preventDefault(), primary.click());
    }
  };
  // Rendered into <body> so a dialog never inherits the page's layout
  // (a centred welcome screen made every line in it centred).
  return createPortal(
    <div className={`fixed inset-0 z-[60] flex items-center bg-black/30 text-left ${side ? "justify-end" : "justify-center p-6"}`} onMouseDown={onClose}>
      <div
        ref={box}
        role="dialog"
        aria-modal="true"
        data-side={side ? "" : undefined}
        aria-label={title}
        tabIndex={-1}
        className={`card flex max-h-full w-full flex-col shadow-2xl outline-none ${side ? "h-full max-w-[540px] rounded-none" : wide === "xl" ? "max-w-[880px]" : wide ? "max-w-2xl" : "max-w-lg"}`}
        onMouseDown={(e) => e.stopPropagation()}
        onKeyDown={onKeyDown}
      >
        <div className="flex items-center justify-between border-b border-line px-4 py-3">
          <div className="flex min-w-0 items-center gap-2">{leading}<div className="truncate text-[14px] font-semibold">{title}</div></div>
          <div className="flex items-center gap-1">{trailing}<button className="btn-icon" onClick={onClose} aria-label={t("common.close")}>
            <X size={15} />
          </button></div>
        </div>
        <div ref={bodyRef} className={`min-h-0 overflow-y-auto ${flush ? "" : "p-4"} ${side ? "flex-1" : ""} ${bodyClassName ?? ""}`}>{children}</div>
        {footer && (
          <div ref={foot} className="flex justify-end gap-2 border-t border-line px-4 py-3">
            {footer}
          </div>
        )}
      </div>
    </div>,
    document.body,
  );
}

// Toasts: short confirmations and structured API errors (message + hint).
interface Toast {
  id: number;
  kind: "ok" | "error" | "info";
  text: string;
  hint?: string;
  raw?: string; // the daemon's own message, on hover, when it was reworded
  action?: ToastAction;
}
// ToastAction is a button in a toast (Undo): the toast stays longer and
// goes away once it is pressed.
export interface ToastAction {
  label: string;
  run: () => void;
}
// info is a notification from Linker (a title and a line), shown a little
// longer than ok. ok with an action (Undo) also says what it does (hint).
const ToastCtx = createContext<{ ok: (t: string, more?: { hint?: string; action?: ToastAction }) => void; fail: (e: unknown) => void; info: (title: string, body?: string, more?: { action?: ToastAction }) => void }>({
  ok: () => {},
  fail: () => {},
  info: () => {},
});

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<Toast[]>([]);
  const seq = useRef(0);
  const push = useCallback((t: Omit<Toast, "id">) => {
    const id = ++seq.current;
    setItems((xs) => [...xs, { ...t, id }]);
    setTimeout(() => setItems((xs) => xs.filter((x) => x.id !== id)), t.action ? 12000 : t.kind === "ok" ? 2500 : 6000);
  }, []);
  const { t } = useT();
  const ok = useCallback((text: string, more?: { hint?: string; action?: ToastAction }) => push({ kind: "ok", text, ...more }), [push]);
  const info = useCallback((title: string, body?: string, more?: { action?: ToastAction }) => push({ kind: "info", text: title, hint: body, ...more }), [push]);
  const fail = useCallback(
    (e: unknown) => {
      if (e instanceof LinkerError) {
        const h = errorText(e.body, t);
        push({ kind: "error", text: h.text, hint: h.hint, raw: h.raw === h.text ? undefined : h.raw });
        return;
      }
      push({ kind: "error", text: errorMessage(e, t) });
    },
    [push, t],
  );
  return (
    <ToastCtx.Provider value={{ ok, fail, info }}>
      {children}
      <div className="toast-stack pointer-events-none fixed bottom-4 right-4 z-[70] flex w-80 flex-col gap-2">
        {items.map((t) => (
          <div
            key={t.id}
            className={`card pointer-events-auto px-3.5 py-2.5 text-[13px] shadow-lg ${t.kind === "error" ? "border-l-[3px] border-bad" : ""}`}
            title={t.raw}
          >
            <div className={t.kind === "error" ? "font-medium text-bad" : t.kind === "info" ? "font-medium" : ""}>{t.text}</div>
            {t.hint && <div className="mt-0.5 text-[12px] text-muted">{t.hint}</div>}
            {t.action && (
              <button
                className="btn-ghost mt-2 h-7 px-2.5 text-[12px]"
                onClick={() => {
                  setItems((xs) => xs.filter((x) => x.id !== t.id));
                  t.action?.run();
                }}
              >
                {t.action.label}
              </button>
            )}
          </div>
        ))}
      </div>
    </ToastCtx.Provider>
  );
}

export const useToast = () => useContext(ToastCtx);

// errorMessage is one line for any failure: the daemon's reworded error, or
// "cannot reach Linker" for the browser's own network error (whose text,
// such as "Failed to fetch", is English whatever the app's language).
export function errorMessage(e: unknown, t: ReturnType<typeof useT>["t"]): string {
  if (e instanceof LinkerError) return errorText(e.body, t).text;
  if (e instanceof TypeError) return t("page.unreachable");
  return typeof e === "string" ? e : String(e instanceof Error ? e.message : e);
}

// PageLoad stands in for a page's content until its first data arrives:
// a loading line, or why loading failed and a way to try again. Pages show
// their empty state only once data says there is nothing.
export function PageLoad({ error, onRetry }: { error?: unknown; onRetry: () => void }) {
  const { t } = useT();
  if (!error)
    return (
      <p className="text-[13px] text-muted" role="status">
        {t("page.loading")}
      </p>
    );
  return (
    <div className="card space-y-2 p-5" role="alert">
      <p className="text-[13px]">{t("page.loadFailed", { reason: errorMessage(error, t) })}</p>
      <button className="btn-ghost" onClick={onRetry}>
        {t("page.retry")}
      </button>
    </div>
  );
}

// usePoll calls fn now and every ms milliseconds while mounted and visible:
// with the window hidden (closed to the menu bar) it stops, so Linker does
// no work for a page nobody sees, and catches up as soon as it shows.
export function usePoll<T>(fn: () => Promise<T>, ms: number): { data?: T; error?: unknown; reload: () => void } {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<unknown>();
  const fnRef = useRef(fn);
  fnRef.current = fn;
  const reload = useCallback(() => {
    fnRef.current().then(
      (d) => {
        setData(d);
        setError(undefined);
      },
      (e) => setError(e),
    );
  }, []);
  useEffect(() => {
    reload();
    const t = setInterval(() => document.visibilityState !== "hidden" && reload(), ms);
    const onShow = () => document.visibilityState === "visible" && reload();
    document.addEventListener("visibilitychange", onShow);
    return () => {
      clearInterval(t);
      document.removeEventListener("visibilitychange", onShow);
    };
  }, [reload, ms]);
  return { data, error, reload };
}
