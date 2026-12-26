import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { Filter, Search, X } from "lucide-react";
import { type Delay } from "../api";
import { useT } from "../i18n";
import { delayFailure } from "../errors";
import { ago, delayStale } from "./ui";

// Shared by the list pages (Lines, Requests, Policy groups): the same
// search, filter chips, summary, current-item marking and latency cell.

// useStored is state remembered on this device (localStorage). ok rejects
// values that are no longer valid.
export function useStored(key: string, fallback: string, ok: (v: string) => boolean = () => true): [string, (v: string) => void] {
  const [v, setV] = useState(() => {
    try {
      const s = localStorage.getItem(key);
      return s !== null && ok(s) ? s : fallback;
    } catch {
      return fallback;
    }
  });
  const set = (next: string) => {
    setV(next);
    try {
      localStorage.setItem(key, next);
    } catch {
      /* fine without it */
    }
  };
  return [v, set];
}

// useDismissed is a notice about names (lines, say) that the person can
// close: it stays closed, on this device, while every name was in it when
// they closed it, and comes back for a new one. every: all the names there
// are, where names is only those the page's filters leave; closing counts
// them too, so a changed filter does not bring the notice back.
export function useDismissed(key: string, names: string[], every = () => names): [boolean, () => void] {
  const [seenS, setSeen] = useStored(key, "[]");
  const seen = useMemo(() => {
    try {
      return new Set(JSON.parse(seenS) as string[]);
    } catch {
      return new Set<string>();
    }
  }, [seenS]);
  return [names.every((n) => seen.has(n)), () => setSeen(JSON.stringify([...new Set([...seen, ...names, ...every()])]))];
}

// DismissButton is the × at the end of such a notice.
export function DismissButton({ onClick, className = "" }: { onClick: () => void; className?: string }) {
  const { t } = useT();
  return (
    <button className={`btn-icon shrink-0 ${className}`} aria-label={t("common.close")} title={t("common.close")} onClick={onClick} data-dismiss>
      <X size={14} />
    </button>
  );
}

// useDebounced follows value after ms of quiet, so typing does not filter
// hundreds of rows on every key.
export function useDebounced<T>(value: T, ms = 150): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms);
    return () => clearTimeout(id);
  }, [value, ms]);
  return v;
}

// count tallies list by key.
export function count<T>(list: T[], key: (x: T) => string): Map<string, number> {
  const m = new Map<string, number>();
  for (const x of list) m.set(key(x), (m.get(key(x)) ?? 0) + 1);
  return m;
}

export interface ChipOption {
  key: string;
  label: ReactNode;
  title?: string;
  count?: number;
}

// FilterChips is one row of filter choices with "All" first; clicking the
// chosen one again goes back to all. Past max, the rest fold under "more"
// (the chosen one always shows): inline, or with fit in a popover, the
// row then keeping to one line and showing only the chips that fit.
export function FilterChips({
  label,
  value,
  options,
  onChange,
  max = 8,
  compact,
  fit,
}: {
  label: string;
  value: string;
  options: ChipOption[];
  onChange: (v: string) => void;
  max?: number;
  compact?: boolean;
  fit?: boolean;
}) {
  if (fit) return <FitChips label={label} value={value} options={options} onChange={onChange} max={max} />;
  return <WrapChips label={label} value={value} options={options} onChange={onChange} max={max} compact={compact} />;
}

function WrapChips({
  label,
  value,
  options,
  onChange,
  max,
  compact,
}: {
  label: string;
  value: string;
  options: ChipOption[];
  onChange: (v: string) => void;
  max: number;
  compact?: boolean;
}) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const shown = open ? options : options.slice(0, max);
  if (!open && value !== "all" && !shown.some((o) => o.key === value)) {
    const o = options.find((x) => x.key === value);
    if (o) shown.push(o);
  }
  return (
    <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label={label}>
      {!compact && <span className="w-11 shrink-0 text-[12px] text-muted">{label}</span>}
      <Chip on={value === "all"} onClick={() => onChange("all")}>
        {t("loc.all")}
      </Chip>
      {shown.map((o) => (
        <Chip key={o.key} on={value === o.key} title={o.title} count={o.count} onClick={() => onChange(value === o.key ? "all" : o.key)}>
          {o.label}
        </Chip>
      ))}
      {options.length > max && (
        <button className="h-7 px-2 text-[12.5px] text-accent2 hover:underline" onClick={() => setOpen((v) => !v)}>
          {open ? t("loc.fewer") : t("loc.moreRegions", { n: options.length - max })}
        </button>
      )}
    </div>
  );
}

// FitChips keeps to one line: the first max choices (the chosen one moved
// up if it is further down) as far as they fit; "More N" lists the rest.
// A hidden copy of the row measures the chips.
function FitChips({
  label,
  value,
  options,
  onChange,
  max,
}: {
  label: string;
  value: string;
  options: ChipOption[];
  onChange: (v: string) => void;
  max: number;
}) {
  const { t } = useT();
  const chosen = options.find((o) => o.key === value);
  const head = options.slice(0, max);
  if (chosen && !head.includes(chosen)) head.splice(head.length - 1, 1, chosen);
  const boxRef = useRef<HTMLDivElement>(null);
  const measureRef = useRef<HTMLDivElement>(null);
  const [fits, setFits] = useState(head.length);
  const keys = head.map((o) => `${o.key}:${o.count}`).join("\n");
  useLayoutEffect(() => {
    const box = boxRef.current;
    const m = measureRef.current;
    if (!box || !m) return;
    const measure = () => {
      const w = [...m.children].map((c) => (c as HTMLElement).offsetWidth);
      const gap = 6;
      const all = w[0]; // "All"
      const more = w[w.length - 1];
      const chips = w.slice(1, -1);
      let used = all;
      let n = 0;
      for (let i = 0; i < chips.length; i++) {
        const needMore = i < chips.length - 1 || options.length > chips.length;
        if (used + gap + chips[i] + (needMore ? gap + more : 0) > box.clientWidth) break;
        used += gap + chips[i];
        n++;
      }
      setFits(n);
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(box);
    return () => ro.disconnect();
  }, [keys, options.length]);
  const shown = head.slice(0, fits);
  const rest = options.filter((o) => !shown.includes(o));
  const more = usePopover("start");
  return (
    <div ref={boxRef} className="relative flex min-w-0 flex-1 items-center gap-1.5" role="group" aria-label={label}>
      <div aria-hidden className="pointer-events-none invisible absolute inset-0 overflow-hidden">
        <div ref={measureRef} className="flex w-max gap-1.5">
          <span className={chipClass(false)}>{t("loc.all")}</span>
          {head.map((o) => (
            <span key={o.key} className={chipClass(false)}>
              <span dir="auto" className="flex min-w-0 items-center gap-1.5 truncate">{o.label}</span>
              {o.count !== undefined && <span className="shrink-0 text-[11.5px] tabular-nums">{o.count}</span>}
            </span>
          ))}
          <span className="h-7 whitespace-nowrap px-2 text-[12.5px]">{t("loc.moreRegions", { n: 99 })}</span>
        </div>
      </div>
      <Chip on={value === "all"} onClick={() => onChange("all")}>
        {t("loc.all")}
      </Chip>
      {shown.map((o) => (
        <Chip key={o.key} on={value === o.key} title={o.title} count={o.count} onClick={() => onChange(value === o.key ? "all" : o.key)}>
          {o.label}
        </Chip>
      ))}
      {rest.length > 0 && (
        <div className="relative shrink-0" ref={more.wrapRef} onBlur={more.onBlur}>
          <button
            ref={more.buttonRef}
            className={`h-7 whitespace-nowrap rounded-full px-2 text-[12.5px] ${chosen && rest.includes(chosen) ? "bg-accent/[0.12] font-medium text-fg" : "text-accent2 hover:underline"}`}
            title={chosen && rest.includes(chosen) ? chosen.title : undefined}
            aria-expanded={more.open}
            aria-haspopup="dialog"
            onClick={more.toggle}
            data-more
          >
            {t("loc.moreRegions", { n: rest.length })}
          </button>
          {more.open && (
            <div ref={more.panelRef} role="dialog" aria-label={label} onKeyDown={more.onKeyDown} className={`${popoverClass} w-[26rem]`} style={more.pos}>
              <div className="flex flex-wrap gap-1.5">
                {rest.map((o) => (
                  <Chip
                    key={o.key}
                    on={value === o.key}
                    title={o.title}
                    count={o.count}
                    onClick={() => {
                      onChange(value === o.key ? "all" : o.key);
                      more.close(true);
                    }}
                  >
                    {o.label}
                  </Chip>
                ))}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

const chipClass = (on: boolean) =>
  `flex h-7 min-w-0 max-w-[16rem] shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full border px-3 text-[12.5px] transition-colors ${
    on ? "border-accent bg-accent/[0.12] font-medium text-fg" : "border-line text-muted hover:border-fg/20 hover:text-fg"
  }`;

export function Chip({ on, onClick, count, title, children }: { on: boolean; onClick: () => void; count?: number; title?: string; children: ReactNode }) {
  return (
    <button type="button" aria-pressed={on} title={title} onClick={onClick} className={chipClass(on)}>
      <span className="flex min-w-0 items-center gap-1.5 truncate">{children}</span>
      {count !== undefined && <span className="shrink-0 tabular-nums text-[11.5px] opacity-70">{count}</span>}
    </button>
  );
}

// FilterSummary: "N of M" and "Clear filters", only while something
// (a search, a filter) is on.
export function FilterSummary({ active, onClear, text }: { active: boolean; onClear: () => void; text: string }) {
  const { t } = useT();
  if (!active) return null;
  return (
    <div className="flex items-center gap-3 text-[12px] text-muted" data-shown>
      <span className="tabular-nums">{text}</span>
      <button className="text-accent2 hover:underline" onClick={onClear}>
        {t("loc.clear")}
      </button>
    </div>
  );
}

// CurrentTag marks the item in use (the line, a group's member).
export function CurrentTag({ children }: { children: ReactNode }) {
  return <span className="shrink-0 rounded-full bg-accent px-2 py-px text-[11px] font-medium text-bg">{children}</span>;
}

// currentRow: the accent bar and tint of the item in use; add `relative`.
export const currentBar = <span className="absolute inset-y-0 start-0 w-[3px] bg-accent" aria-hidden />;
export const currentTint = "bg-accent/[0.08]";

// DelayCell is a latency (or why the test failed) with when it was
// measured; a day or older is greyed out, still shown.
export function DelayCell({ d, className = "", empty, inline }: { d?: Delay; className?: string; empty?: ReactNode; inline?: boolean }) {
  const { t } = useT();
  const stale = delayStale(d?.at);
  const fail = delayFailure(d, t);
  const measured = !!(d && (d.ms || d.error));
  return (
    <span
      className={`text-end text-[12px] tabular-nums ${stale ? "text-muted/60" : fail ? "text-bad" : "text-muted"} ${className}`}
      title={
        d?.at
          ? `${new Date(d.at).toLocaleString()}${stale ? ` · ${t("loc.stale")}` : ""}${fail ? ` · ${fail.cause ? `${fail.cause} — ${fail.raw}` : fail.raw}` : ""}`
          : undefined
      }
      data-stale={stale || undefined}
    >
      {fail ? fail.label : d?.ms ? `${d.ms} ms` : measured ? "" : empty}
      {measured && d?.at && (
        <span className={`whitespace-nowrap text-muted/70 ${inline ? "ms-1.5 text-[11px]" : "block text-[10px] leading-tight"}`}>
          {inline ? `· ${ago(d.at, t)}` : ago(d.at, t)}
        </span>
      )}
    </span>
  );
}

// The popovers (Filters, More): below their button, kept inside the
// window (placed against the viewport, so they never widen the page;
// above the button when there is no room below), following the button
// when the page scrolls; closed by Esc (focus back on the button), a click
// outside, Tab past the end or the button leaving the window; opening
// moves focus to the first control inside. panelClass is any panel placed
// by usePopover (menus too); popoverClass adds the usual padding.
export const panelClass = "floating fixed z-40 overflow-y-auto";
export const popoverClass = `${panelClass} p-3`;

const EDGE = 8;
// Where a panel waits while it is measured: off screen rather than
// invisible, since visibility would also be animated by controls inside
// that transition all properties, and keep them from taking focus.
const OFFSTAGE: React.CSSProperties = { top: 0, left: -10000 };

export function usePopover(align: "start" | "end" = "end") {
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<React.CSSProperties>(OFFSTAGE);
  const wrapRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const pressing = useRef(false);
  const close = useCallback((refocus: boolean) => {
    setOpen(false);
    if (refocus) buttonRef.current?.focus();
  }, []);
  // place puts the panel by its button, inside the window; false when the
  // button is out of sight.
  const place = useCallback((): boolean => {
    const b = buttonRef.current?.getBoundingClientRect();
    const panel = panelRef.current;
    if (!b || !panel) return false;
    const vw = document.documentElement.clientWidth;
    const vh = window.innerHeight;
    if (b.bottom < 0 || b.top > vh) return false;
    const w = Math.min(panel.offsetWidth, vw - 2 * EDGE);
    const left = Math.max(EDGE, Math.min(align === "end" ? b.right - w : b.left, vw - w - EDGE));
    const below = vh - b.bottom - EDGE - 8;
    const above = b.top - EDGE - 8;
    const up = panel.scrollHeight > below && above > below;
    setPos({ left, width: w, maxHeight: Math.max(120, up ? above : below), ...(up ? { bottom: vh - b.top + 8 } : { top: b.bottom + 8 }) });
    return true;
  }, [align]);
  useLayoutEffect(() => {
    if (!open) setPos(OFFSTAGE);
    else place();
  }, [open, place]);
  // Focus moves in as soon as the panel is placed: in the same layout pass,
  // before the browser paints, so a key pressed right after opening already
  // lands inside.
  const placed = open && pos !== OFFSTAGE;
  useLayoutEffect(() => {
    if (placed) panelRef.current?.querySelector<HTMLElement>("button:not([disabled]), input, select")?.focus();
  }, [placed]);
  useEffect(() => {
    if (!open) return;
    const outside = (e: MouseEvent) => !wrapRef.current?.contains(e.target as Node) && setOpen(false);
    // Scrolling or resizing moves the panel with its button; once the
    // button is out of sight the panel closes.
    let frame = 0;
    const away = (e: Event) => {
      if (panelRef.current?.contains(e.target as Node)) return;
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => !place() && setOpen(false));
    };
    document.addEventListener("mousedown", outside);
    window.addEventListener("scroll", away, true);
    window.addEventListener("resize", away);
    return () => {
      document.removeEventListener("mousedown", outside);
      window.removeEventListener("scroll", away, true);
      window.removeEventListener("resize", away);
      cancelAnimationFrame(frame);
    };
  }, [open, place]);
  return {
    open,
    pos,
    wrapRef,
    buttonRef,
    panelRef,
    close,
    toggle: () => setOpen((v) => !v),
    onKeyDown: (e: React.KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        close(true);
      }
    },
    // Focus leaving the button and its panel (Tab past the end) closes it.
    // WebKit does not focus a button that is clicked: focus goes to the
    // nearest focusable ancestor (a clickable card the menu sits in). A
    // press inside is not leaving; Shift+Tab to that card is.
    onBlur: (e: React.FocusEvent) => {
      if (pressing.current) return;
      if (e.relatedTarget && !wrapRef.current?.contains(e.relatedTarget as Node)) setOpen(false);
    },
    onPointerDown: () => {
      pressing.current = true;
      const up = () => {
        pressing.current = false;
        window.removeEventListener("pointerup", up, true);
      };
      window.addEventListener("pointerup", up, true);
    },
  };
}

// FilterPopover is the "Filters" button (with how many filters are on)
// and its popover of the less used filters and view options.
export function FilterPopover({ count: n, children }: { count: number; children: ReactNode }) {
  const { t } = useT();
  const p = usePopover();
  return (
    <div className="relative shrink-0" ref={p.wrapRef} onBlur={p.onBlur}>
      <button
        ref={p.buttonRef}
        className={`btn-ghost h-8 whitespace-nowrap px-2.5 text-[12.5px] ${n ? "border-accent text-fg" : ""}`}
        aria-expanded={p.open}
        aria-haspopup="dialog"
        onClick={p.toggle}
        data-filters-button
      >
        <Filter size={13} />
        {n ? t("req.filtersN", { n }) : t("req.filters")}
      </button>
      {p.open && (
        <div
          ref={p.panelRef}
          role="dialog"
          aria-label={t("req.filters")}
          onKeyDown={p.onKeyDown}
          className={`${popoverClass} w-[30rem] space-y-3`}
          style={p.pos}
        >
          {children}
        </div>
      )}
    </div>
  );
}

// FilterSection is one labelled part of a popover.
export function FilterSection({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <div className="text-[12px] font-medium text-muted">{label}</div>
      {children}
    </div>
  );
}

// SearchToggle is a search icon that opens into a field: by click, by "/"
// (when not typing elsewhere) or by Cmd/Ctrl+F with hotkey. Esc clears and
// closes it; with text in it, it stays open.
export function SearchToggle({
  value,
  onChange,
  placeholder,
  hotkey,
  className = "",
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
  hotkey?: boolean;
  className?: string;
}) {
  const { t } = useT();
  const [opened, setOpened] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const open = opened || value !== "";
  const show = () => {
    setOpened(true);
    setTimeout(() => input.current?.focus(), 0);
  };
  useSearchHotkey(hotkey ? show : undefined, input);
  if (!open) {
    return (
      <button
        ref={button}
        className={`btn-ghost h-8 w-8 shrink-0 justify-center px-0 ${className}`}
        onClick={show}
        aria-label={placeholder}
        title={`${placeholder} (/)`}
        data-search-toggle
      >
        <Search size={14} />
      </button>
    );
  }
  return (
    <div className={`relative w-56 min-w-0 shrink ${className}`}>
      <Search size={13} className="pointer-events-none absolute start-2.5 top-1/2 -translate-y-1/2 text-muted" />
      <input
        ref={input}
        className="field h-8 w-full ps-8 pe-8 text-[13px]"
        placeholder={placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Escape") return;
          e.stopPropagation();
          onChange("");
          setOpened(false);
          setTimeout(() => button.current?.focus(), 0);
        }}
        onBlur={() => value === "" && setOpened(false)}
        aria-label={placeholder}
        data-search
      />
      {value && (
        <button
          className="absolute end-1.5 top-1/2 -translate-y-1/2 rounded p-1 text-muted hover:text-fg"
          onClick={() => {
            onChange("");
            input.current?.focus();
          }}
          aria-label={t("loc.clearSearch")}
        >
          <X size={13} />
        </button>
      )}
    </div>
  );
}

function typing(el: EventTarget | null) {
  const e = el as HTMLElement | null;
  return !!e && (e.tagName === "INPUT" || e.tagName === "TEXTAREA" || e.tagName === "SELECT" || e.isContentEditable);
}

// useSearchHotkey: "/" (when not typing in a field) and Cmd/Ctrl+F open the
// page's search instead of the browser's find.
function useSearchHotkey(open: (() => void) | undefined, input: RefObject<HTMLInputElement | null>) {
  const ref = useRef(open);
  ref.current = open;
  const on = !!open;
  useEffect(() => {
    if (!on) return;
    const key = (e: KeyboardEvent) => {
      const find = (e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "f";
      const slash = e.key === "/" && !e.metaKey && !e.ctrlKey && !e.altKey && !typing(e.target);
      if (!find && !slash) return;
      if (document.querySelector("[role=dialog][aria-modal=true]")) return; // a dialog is open
      e.preventDefault();
      if (document.activeElement === input.current) input.current?.select();
      else ref.current?.();
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [on, input]);
}

// ActiveFilters are the popover's filters that are on, as tags that remove
// them, so a folded popover still says why lines are missing.
export function ActiveFilters({ items }: { items: { key: string; label: string; clear: () => void }[] }) {
  const { t } = useT();
  if (!items.length) return null;
  return (
    <div className="flex flex-wrap items-center gap-1.5" aria-label={t("req.filters")}>
      {items.map((f) => (
        <button
          key={f.key}
          className="flex h-6 max-w-[18rem] items-center gap-1 rounded-full bg-accent/[0.12] ps-2.5 pe-1.5 text-[12px] hover:bg-accent/20"
          onClick={f.clear}
          title={f.label}
          aria-label={t("req.removeFilter", { name: f.label })}
        >
          <span dir="auto" className="truncate">{f.label}</span>
          <X size={12} className="shrink-0 text-muted" />
        </button>
      ))}
    </div>
  );
}
