import { createContext, useCallback, useContext, useEffect, useId, useRef, useState, type ButtonHTMLAttributes, type CSSProperties, type InputHTMLAttributes, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { CircleAlert, X } from "lucide-react";
import { LinkerError } from "../api";
import { type T, useT } from "../i18n";
import { delayFailure, errorText } from "../errors";
import { groupWarnings, type WarningGroup, type WarningKind } from "../warnings";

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
      <span className={`absolute top-[2px] h-[18px] w-[18px] rounded-full bg-white shadow transition-all ${on ? "start-[18px]" : "start-[2px]"}`} />
    </button>
  );
}

type CheckProps = Omit<InputHTMLAttributes<HTMLInputElement>, "type">;

// Checkbox and Radio are the real inputs drawn in the house style (.check
// in index.css), so labels, the keyboard and screen readers work as they
// always do. Put them inside a <label>, or give them an aria-label.
export function Checkbox({ className = "", ...rest }: CheckProps) {
  return <input type="checkbox" className={`check ${className}`} {...rest} />;
}

export function Radio({ className = "", ...rest }: CheckProps) {
  return <input type="radio" className={`check ${className}`} {...rest} />;
}

export function Segmented<T extends string>({
  value,
  options,
  onChange,
  compact,
  oneRow,
  full,
  label,
  disabled,
  tabs,
}: {
  value: T;
  options: { value: T; label: string }[];
  onChange: (v: T) => void;
  compact?: boolean;
  oneRow?: boolean;
  full?: boolean; // as wide as its container, all buttons equally wide
  label?: string;
  disabled?: boolean;
  // tabs: the options switch what the page shows. They are then a tab list
  // (arrows, Home and End; one tab stop), each marked data-<tabs>.
  tabs?: string;
}) {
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
    // Longer words take a second row rather than being cut off. With oneRow
    // they stay in one: the space beside the words shrinks (a button gets
    // narrower and its word reaches into the padding).
    <div className={`${full ? "flex w-full" : "inline-flex min-w-0 max-w-full"} ${oneRow || full ? "" : "flex-wrap"} rounded-lg bg-fg/[0.06] p-0.5 ${disabled ? "opacity-70" : ""}`} role={tabs ? "tablist" : "group"} aria-label={label} aria-busy={disabled || undefined}>
      {options.map((o, i) => (
        <button
          key={o.value}
          type="button"
          disabled={disabled}
          aria-pressed={tabs ? undefined : value === o.value}
          {...(tabs ? { role: "tab", "aria-selected": value === o.value, tabIndex: value === o.value ? 0 : -1, [`data-${tabs}`]: o.value, onKeyDown: (e: React.KeyboardEvent) => move(e, i) } : {})}
          onClick={() => onChange(o.value)}
          className={`h-7 ${oneRow ? "flex min-w-0 items-center justify-center" : ""} whitespace-nowrap rounded-md ${compact ? "px-2.5" : "px-3.5"} ${full ? "min-w-0 flex-1" : ""} ${oneRow ? "text-[1em]" : "text-[13px]"} font-medium transition-all ${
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
      <div className="no-drag flex flex-wrap items-center gap-2">{children}</div>
    </div>
  );
}

// ReasonButton is a button that can say why it is off: with `off` it looks
// disabled and does nothing, but still takes the focus, and shows the reason
// in a note under it on hover, focus or tap (a disabled button can do none
// of these by keyboard or touch). `disabled` is for the obvious cases.
export function ReasonButton({ off, title, onClick, children, ...rest }: { off?: string } & ButtonHTMLAttributes<HTMLButtonElement>) {
  const id = useId();
  // The note starts at the button's left edge; where its widest form (16rem)
  // would pass the window's right edge there, it ends at the right one.
  const [end, setEnd] = useState(false);
  const place = (e: { currentTarget: HTMLElement }) => setEnd(e.currentTarget.getBoundingClientRect().left + 256 > window.innerWidth - 12);
  return (
    <span className="group/off relative inline-flex shrink-0" onPointerEnter={off ? place : undefined} onFocus={off ? place : undefined}>
      <button
        {...rest}
        title={off ? undefined : title}
        aria-disabled={off ? true : undefined}
        aria-describedby={off ? id : undefined}
        onClick={off ? (e) => e.currentTarget.focus() : onClick}
        onKeyDown={off ? (e) => e.key === "Escape" && e.currentTarget.blur() : undefined}
      >
        {children}
      </button>
      {off && (
        <span
          id={id}
          role="tooltip"
          className={`pointer-events-none absolute ${end ? "end-0" : "start-0"} top-full z-20 mt-1.5 floating hidden w-max max-w-[16rem] rounded-lg px-3 py-2 text-[12px] leading-relaxed text-fg group-focus-within/off:block group-hover/off:block`}
        >
          {off}
        </span>
      )}
    </span>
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
    <div className={`fixed inset-0 z-[60] flex items-center bg-black/30 text-start ${side ? "justify-end" : "justify-center p-6"}`} onMouseDown={onClose}>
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
// Warnings of one kind come as one toast ("12 override warnings") that
// opens to the list, and at most MAX_TOASTS show at once: the rest fold
// into a "N more" line (#293).
interface Toast {
  id: number;
  kind: "ok" | "error" | "info" | "warn";
  text: string;
  hint?: string;
  raw?: string; // the daemon's own message, on hover, when it was reworded
  action?: ToastAction;
  items?: string[]; // a warning group's lines, shown when opened
  about?: string; // a newer toast about the same thing takes its place
}
// ToastAction is a button in a toast (Undo): the toast stays longer and
// goes away once it is pressed.
export interface ToastAction {
  label: string;
  run: () => void;
}
const MAX_TOASTS = 4;
// info is a notification from Linker (a title and a line), shown a little
// longer than ok. ok with an action (Undo) also says what it does (hint);
// with about, it replaces the last toast about that, whose Undo is stale.
// warn takes a save's or check's warnings and groups them by kind.
const ToastCtx = createContext<{
  ok: (t: string, more?: { hint?: string; action?: ToastAction; about?: string }) => void;
  fail: (e: unknown) => void;
  info: (title: string, body?: string, more?: { action?: ToastAction }) => void;
  warn: (warnings?: readonly string[]) => void;
}>({
  ok: () => {},
  fail: () => {},
  info: () => {},
  warn: () => {},
});

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<Toast[]>([]);
  const [all, setAll] = useState(false);
  const [open, setOpen] = useState<Set<number>>(new Set());
  const seq = useRef(0);
  const timers = useRef(new Map<number, ReturnType<typeof setTimeout>>());
  const drop = useCallback((id: number) => {
    clearTimeout(timers.current.get(id));
    timers.current.delete(id);
    setItems((xs) => xs.filter((x) => x.id !== id));
  }, []);
  const push = useCallback(
    (t: Omit<Toast, "id">) => {
      const id = ++seq.current;
      setItems((xs) => [...xs.filter((x) => !t.about || x.about !== t.about), { ...t, id }]);
      timers.current.set(id, setTimeout(() => drop(id), t.action ? 12000 : t.kind === "ok" ? 2500 : t.kind === "warn" ? 8000 : 6000));
    },
    [drop],
  );
  // An opened warning list stays until it is closed.
  const toggle = (id: number) => {
    clearTimeout(timers.current.get(id));
    timers.current.delete(id);
    setOpen((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  };
  useEffect(() => {
    if (items.length <= MAX_TOASTS) setAll(false);
  }, [items.length]);
  const { t } = useT();
  const ok = useCallback((text: string, more?: { hint?: string; action?: ToastAction; about?: string }) => push({ kind: "ok", text, ...more }), [push]);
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
  const warn = useCallback(
    (ws?: readonly string[]) => {
      for (const g of groupWarnings(ws ?? [])) {
        if (g.items.length === 1) push({ kind: "warn", text: g.items[0] });
        else push({ kind: "warn", text: warningGroupTitle(g, t), items: g.items });
      }
    },
    [push, t],
  );
  const hidden = all ? 0 : Math.max(0, items.length - MAX_TOASTS);
  return (
    <ToastCtx.Provider value={{ ok, fail, info, warn }}>
      {children}
      {/* The padding is room for the toasts' shadows, which the scroller would cut off. */}
      <div className="toast-stack pointer-events-none fixed bottom-0 end-0 z-[70] flex max-h-screen w-[23rem] max-w-full flex-col gap-2.5 overflow-y-auto py-4 ps-8 pe-4" aria-live="polite">
        {hidden > 0 && (
          <button className="floating pointer-events-auto shrink-0 self-end px-3 py-1 text-[12px] text-muted" onClick={() => setAll(true)}>
            {t("toast.more", { n: hidden })}
          </button>
        )}
        {items.slice(hidden).map((m) => (
          <div
            key={m.id}
            className={`floating pointer-events-auto shrink-0 px-3.5 py-2.5 text-[13px] ${m.kind === "error" ? "border-s-[3px] border-bad" : m.kind === "warn" ? "border-s-[3px] border-warn" : ""}`}
            title={m.raw}
            data-toast={m.kind}
          >
            <div className="flex items-start gap-2">
              {m.kind === "error" && <CircleAlert size={14} className="mt-[3px] shrink-0 text-bad" aria-hidden />}
              <div className={`min-w-0 flex-1 break-words ${m.kind === "error" || m.kind === "info" ? "font-medium" : ""}`}>{m.text}</div>
              {(m.kind === "warn" || m.kind === "error") && <ToastClose onClick={() => drop(m.id)} />}
            </div>
            {m.hint && <div className="mt-0.5 text-[12px] text-muted">{m.hint}</div>}
            {m.items && (
              <>
                <button className="mt-1 text-[12px] text-accent hover:underline" aria-expanded={open.has(m.id)} onClick={() => toggle(m.id)}>
                  {open.has(m.id) ? t("toast.hide") : t("toast.show")}
                </button>
                {open.has(m.id) && <WarningList items={m.items} />}
              </>
            )}
            {m.action && (
              <button
                className="btn-ghost mt-2 h-7 px-2.5 text-[12px]"
                onClick={() => {
                  drop(m.id);
                  m.action?.run();
                }}
              >
                {m.action.label}
              </button>
            )}
          </div>
        ))}
      </div>
    </ToastCtx.Provider>
  );
}

function ToastClose({ onClick }: { onClick: () => void }) {
  const { t } = useT();
  return (
    <button className="-me-1 shrink-0 rounded p-0.5 text-muted hover:bg-fg/10" aria-label={t("toast.close")} onClick={onClick}>
      <X size={13} />
    </button>
  );
}

// warningGroupTitle is the one line for a group: "12 override warnings".
export function warningGroupTitle(g: WarningGroup, t: T): string {
  const n = g.items.length;
  switch (g.kind) {
    case "override":
      return t("warn.override", { n });
    case "unknownKey":
      return t("warn.unknownKey", { n });
    case "systemProxy":
      return t("warn.systemProxy", { n });
    default:
      return t("warn.other", { n });
  }
}

function WarningList({ items }: { items: string[] }) {
  return (
    <ul className="mt-1.5 max-h-48 list-disc space-y-0.5 overflow-y-auto ps-4 text-[12px] text-muted">
      {items.map((w, i) => (
        <li key={i} className="break-words">
          {w}
        </li>
      ))}
    </ul>
  );
}

// WarningGroups lists a result's warnings, a group for each kind; a group
// of more than one opens to its lines. For results shown in place (the
// Profile page) rather than as toasts.
export function WarningGroups({ warnings }: { warnings: readonly string[] }) {
  const { t } = useT();
  const [open, setOpen] = useState<Set<WarningKind>>(new Set());
  const groups = groupWarnings(warnings);
  return (
    <div className="space-y-1">
      {groups.map((g) =>
        g.items.length === 1 ? (
          <div key={g.kind} className="break-words text-warn">
            {g.items[0]}
          </div>
        ) : (
          <div key={g.kind}>
            <button
              className="text-warn hover:underline"
              aria-expanded={open.has(g.kind)}
              onClick={() =>
                setOpen((s) => {
                  const n = new Set(s);
                  if (n.has(g.kind)) n.delete(g.kind);
                  else n.add(g.kind);
                  return n;
                })
              }
            >
              {open.has(g.kind) ? "▾" : "▸"} {warningGroupTitle(g, t)}
            </button>
            {open.has(g.kind) && <WarningList items={g.items} />}
          </div>
        ),
      )}
    </div>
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

// SKELETON_AFTER is how long a page may take before its skeleton shows: a
// quick answer never shows one.
const SKELETON_AFTER = 250;

// Skeleton is the outline of a page while its first data is on the way:
// list (rows with an icon), rows (settings and text), tiles (numbers over
// a chart) or home, as tall as Home's own cards so nothing jumps. A soft
// light runs down it, row after row.
export type SkeletonShape = "list" | "rows" | "tiles" | "home";

function Bone({ className, i = 0 }: { className: string; i?: number }) {
  return <div className={`bone ${className}`} style={{ "--i": i } as CSSProperties} />;
}

const WIDTHS = ["w-40", "w-28", "w-48", "w-32", "w-44", "w-36"];

function Skeleton({ shape }: { shape: SkeletonShape }) {
  const row = (i: number, icon: boolean) => (
    <div key={i} className="flex items-center gap-4 px-5 py-3.5">
      {icon && <Bone className="h-[26px] w-[26px] shrink-0 !rounded-full" i={i} />}
      <div className="min-w-0 flex-1 space-y-2">
        <Bone className={`h-3 ${WIDTHS[i % WIDTHS.length]}`} i={i} />
        <Bone className="h-2.5 w-3/5 opacity-60" i={i} />
      </div>
      <Bone className={icon ? "h-3 w-12 shrink-0" : "h-[22px] w-[38px] shrink-0 !rounded-full"} i={i} />
    </div>
  );
  const rows = (n: number, icon: boolean) => <div className="card divide-y divide-line/70 overflow-hidden">{Array.from({ length: n }, (_, i) => row(i, icon))}</div>;
  const tile = (i: number, tall = false) => (
    <div key={i} className={`card space-y-3 p-4 ${tall ? "h-[187px]" : ""}`}>
      <Bone className="h-2.5 w-16 opacity-60" i={i} />
      <Bone className="h-5 w-28" i={i} />
      <Bone className="h-2.5 w-3/4 opacity-60" i={i} />
      {tall && <Bone className="!mt-8 h-8" i={i} />}
    </div>
  );
  if (shape === "tiles")
    return (
      <div className="space-y-4">
        <div className="grid grid-cols-3 gap-3.5">{[0, 1, 2].map((i) => tile(i))}</div>
        <div className="card p-5">
          <Bone className="h-56" i={3} />
        </div>
      </div>
    );
  if (shape === "home")
    return (
      <div className="flex min-h-0 flex-1 flex-col gap-3.5">
        <div className="card shrink-0 px-5 pb-4 pt-5">
          <div className="flex items-start justify-between gap-6">
            <div className="space-y-2.5">
              <Bone className="h-6 w-36" />
              <Bone className="h-3 w-56 opacity-60" />
            </div>
            <div className="flex gap-6">
              <Bone className="h-9 w-20" />
              <Bone className="h-9 w-20" />
            </div>
          </div>
          <Bone className="mt-5 h-[77px]" i={1} />
        </div>
        <div className="grid shrink-0 grid-cols-3 gap-3.5">{[2, 3, 4].map((i) => tile(i, true))}</div>
        <div className="card grid shrink-0 grid-cols-4 gap-3 p-4">
          {[0, 1, 2, 3].map((i) => (
            <Bone key={i} className="h-[50px] !rounded-lg opacity-60" i={5} />
          ))}
        </div>
        <div className="grid min-h-0 flex-1 grid-cols-2 gap-3.5">
          {[0, 1].map((c) => (
            <div key={c} className="card min-h-0 space-y-5 overflow-hidden p-4">
              <Bone className="h-2.5 w-16 opacity-60" i={6} />
              {/* The card shows as many as fit. */}
              {Array.from({ length: 10 }, (_, k) => k + 6).map((i) => (
                <div key={i} className="flex items-center gap-3">
                  <Bone className="h-[18px] w-[18px] shrink-0" i={i} />
                  <Bone className={`h-3 ${WIDTHS[(i + c) % WIDTHS.length]}`} i={i} />
                  <Bone className="ms-auto h-3 w-12 shrink-0" i={i} />
                </div>
              ))}
            </div>
          ))}
        </div>
      </div>
    );
  return rows(shape === "list" ? 7 : 6, shape === "list");
}

// PageLoad stands in for a page's content until its first data arrives:
// nothing at first, then a skeleton (shape), or why loading failed and a
// way to try again. Pages show their empty state only once data says there
// is nothing.
export function PageLoad({ error, onRetry, shape = "list" }: { error?: unknown; onRetry: () => void; shape?: SkeletonShape }) {
  const { t } = useT();
  const [late, setLate] = useState(false);
  useEffect(() => {
    const id = setTimeout(() => setLate(true), SKELETON_AFTER);
    return () => clearTimeout(id);
  }, []);
  if (!error)
    return late ? (
      <div className="page-in flex min-h-0 flex-1 flex-col" data-skeleton={shape}>
        <span className="sr-only" role="status">
          {t("page.loading")}
        </span>
        <div aria-hidden="true" className="flex min-h-0 flex-1 flex-col">
          <Skeleton shape={shape} />
        </div>
      </div>
    ) : null;
  return (
    <div className="card space-y-2 p-5" role="alert">
      <p className="text-[13px]">{t("page.loadFailed", { reason: errorMessage(error, t) })}</p>
      <button className="btn-ghost" onClick={onRetry}>
        {t("page.retry")}
      </button>
    </div>
  );
}

// kept is the last data each page read, by what reads it, so a page shown
// again starts with what it showed last instead of loading. In memory only.
const kept = new WeakMap<object, unknown>();

type Next<T> = T | ((was: T | undefined) => T | undefined);

// useKept is state that outlives the page: the next one with the same key
// (the function that reads it) starts from the last value, also when that
// came after the page was left. null keeps nothing.
export function useKept<T>(key: object | null): [T | undefined, (v: Next<T>) => void] {
  const [v, setV] = useState<T | undefined>(() => (key ? (kept.get(key) as T | undefined) : undefined));
  const set = useCallback(
    (next: Next<T>) => {
      const keep = (v: T | undefined) => {
        if (key) kept.set(key, v);
        return v;
      };
      if (typeof next === "function") setV((was) => keep((next as (was: T | undefined) => T | undefined)(was)));
      else setV(keep(next));
    },
    [key],
  );
  return [v, set];
}

const stalledAfter = 15000;

// usePoll calls fn now and every ms milliseconds while mounted and visible:
// with the window hidden (closed to the menu bar) it stops, so Linker does
// no work for a page nobody sees, and catches up as soon as it shows.
// paused stops the polling (the data stays as it was) until it is false
// again, which reads at once.
// A page shown again starts with the last data and reads anew (useKept).
// A tick is skipped while the last read is unanswered, for stalledAfter at
// most: a daemon that stalls (a Helper call may take 30 s) must not collect a
// request a second, and one lost answer must not end the polling.
// key names that data: fn itself, so an fn made on each render needs a key
// of its own to be kept, and null keeps nothing (a form filled from the
// first data must not start from old data).
export function usePoll<T>(fn: () => Promise<T>, ms: number, paused = false, key: object | null = fn): { data?: T; error?: unknown; reload: () => void } {
  const keyRef = useRef(key); // one hook reads one thing: the first key stays
  const [data, setData] = useKept<T>(keyRef.current);
  const [error, setError] = useState<unknown>();
  const fnRef = useRef(fn);
  fnRef.current = fn;
  const askedAt = useRef(0); // when the unanswered read started, else 0
  const reload = useCallback(() => {
    const asked = Date.now();
    askedAt.current = asked;
    const done = () => {
      if (askedAt.current === asked) askedAt.current = 0;
    };
    fnRef.current().then(
      (d) => {
        done();
        setData(d);
        setError(undefined);
      },
      (e) => {
        done();
        setError(e);
      },
    );
  }, [setData]);
  useEffect(() => {
    if (paused) return;
    reload();
    const t = setInterval(() => document.visibilityState !== "hidden" && Date.now() - askedAt.current >= stalledAfter && reload(), ms);
    const onShow = () => document.visibilityState === "visible" && reload();
    document.addEventListener("visibilitychange", onShow);
    return () => {
      clearInterval(t);
      document.removeEventListener("visibilitychange", onShow);
    };
  }, [reload, ms, paused]);
  return { data, error, reload };
}
