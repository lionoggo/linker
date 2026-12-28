import { Component, useCallback, useEffect, useRef, type DragEvent, type ReactNode } from "react";
import { ChevronDown, ChevronUp, GripVertical, X } from "lucide-react";
import { useT } from "../i18n";
import { EmptyCtx } from "./kit";
import { span } from "./layout";
import type { CardSize, HomeCardDef } from "./types";

// Every card's padding.
const FRAME = "px-3.5 py-3";

const SPAN_CLASS: Record<number, string> = { 1: "col-span-1", 2: "col-span-2", 3: "col-span-3" };

// One card failing while it draws shows a short note in its place; the
// rest of the page stays.
class CardBoundary extends Component<{ children: ReactNode; text: string; retry: string }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    if (!this.state.failed) return this.props.children;
    return (
      <div role="alert" data-card-failed className="flex flex-1 flex-col items-start gap-2 text-[12px] text-muted">
        {this.props.text}
        <button className="text-accent2 hover:underline" onClick={() => this.setState({ failed: false })}>
          {this.props.retry}
        </button>
      </div>
    );
  }
}

export interface DropMark {
  id: string;
  after: boolean;
}

interface Props {
  def: HomeCardDef;
  size: CardSize;
  cols: number;
  editing: boolean;
  empty: boolean; // the card said it has nothing to show right now
  hidden?: boolean; // kept mounted, out of sight (empty, not arranging)
  row?: number; // the grid row it is in, from 1
  onEmpty: (id: string, empty: boolean) => void;
  // Arranging only.
  first?: boolean;
  last?: boolean;
  drop?: DropMark;
  onMove?: (delta: number) => void;
  onResize?: (size: CardSize) => void;
  onRemove?: () => void;
  onDragStart?: (id: string) => void;
  onDragOver?: (mark: DropMark) => void;
  onDrop?: () => void;
  onDragEnd?: () => void;
}

// CardSlot is the frame every card gets: the card look, its width in the
// grid, error handling, and while arranging an edit bar (move, resize,
// remove) above the content, which then takes no clicks.
export function CardSlot(p: Props) {
  const { t } = useT();
  const { def, editing } = p;
  const content = useRef<HTMLDivElement>(null);
  // inert: nothing inside a card reacts while the page is being arranged.
  useEffect(() => {
    content.current?.toggleAttribute("inert", editing);
  }, [editing]);
  const id = def.id;
  const onEmpty = p.onEmpty;
  const report = useCallback((empty: boolean) => onEmpty(id, empty), [onEmpty, id]);
  const w = span(p.size, p.cols);
  const dragOver = (e: DragEvent<HTMLElement>) => {
    if (!editing || !p.onDragOver) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    const r = e.currentTarget.getBoundingClientRect();
    // Beside a card that shares its row, above or below a full-width one.
    const after = w < p.cols ? e.clientX > r.left + r.width / 2 : e.clientY > r.top + r.height / 2;
    if (p.drop?.id !== id || p.drop.after !== after) p.onDragOver({ id, after });
  };
  const mark = p.drop?.id === id ? p.drop : undefined;
  const sideways = w < p.cols;
  const Icon = def.icon;
  const Title = t(def.title);
  const stacked = editing && w === 1 && p.cols > 1;
  const controls = (
    <>
      {def.sizes.length > 1 && p.cols > 1 && (
        <div role="radiogroup" aria-label={t("homecard.edit.size")} className="flex shrink-0 rounded-md bg-fg/[0.05] p-0.5">
          {(["third", "twoThirds", "full"] as const)
            .filter((s) => def.sizes.includes(s))
            .map((s) => (
              <button
                key={s}
                role="radio"
                aria-checked={p.size === s}
                title={t(`homecard.size.${s}`)}
                className={`h-5 rounded px-1.5 text-[11px] tabular-nums ${p.size === s ? "bg-card font-medium shadow-sm" : "text-muted hover:text-fg"}`}
                onClick={() => p.onResize?.(s)}
              >
                {t(`homecard.size.${s}.short`)}
              </button>
            ))}
        </div>
      )}
      <div className="flex shrink-0 items-center gap-1.5">
        <button className="btn-icon h-6 w-6 shrink-0" disabled={p.first} aria-label={t("homecard.edit.earlier", { name: Title })} title={t("homecard.edit.earlier", { name: Title })} onClick={() => p.onMove?.(-1)}>
          <ChevronUp size={14} />
        </button>
        <button className="btn-icon h-6 w-6 shrink-0" disabled={p.last} aria-label={t("homecard.edit.later", { name: Title })} title={t("homecard.edit.later", { name: Title })} onClick={() => p.onMove?.(1)}>
          <ChevronDown size={14} />
        </button>
        <button className="btn-icon h-6 w-6 shrink-0 hover:text-bad" aria-label={t("homecard.edit.remove", { name: Title })} title={t("homecard.edit.remove", { name: Title })} onClick={() => p.onRemove?.()}>
          <X size={14} />
        </button>
      </div>
    </>
  );
  return (
    <section
      data-card={id}
      aria-label={Title}
      hidden={p.hidden}
      // display: the class's flex would show it despite hidden.
      style={{ gridRow: p.row, display: p.hidden ? "none" : undefined }}
      draggable={editing}
      onDragStart={(e) => {
        if (!editing) return;
        e.dataTransfer.effectAllowed = "move";
        e.dataTransfer.setData("text/plain", id);
        p.onDragStart?.(id);
      }}
      onDragOver={dragOver}
      onDrop={(e) => {
        if (!editing) return;
        e.preventDefault();
        p.onDrop?.();
      }}
      onDragEnd={() => p.onDragEnd?.()}
      className={`card relative flex min-h-0 min-w-0 flex-col ${SPAN_CLASS[w]} ${editing ? "outline-dashed outline-1 outline-offset-2 outline-line" : ""} ${editing ? "p-0" : def.frameClass ?? FRAME}`}
    >
      {mark && (
        <div
          aria-hidden
          className={`pointer-events-none absolute z-20 rounded-full bg-accent ${
            sideways ? `inset-y-1 w-1 ${mark.after ? "-right-[9px]" : "-left-[9px]"}` : `inset-x-1 h-1 ${mark.after ? "-bottom-[9px]" : "-top-[9px]"}`
          }`}
        />
      )}
      {editing && (
        // A one-column card has no room for its name beside the controls:
        // the name gets its own line, the controls the next.
        <div className="shrink-0 cursor-grab border-b border-line/70 px-2.5 py-1.5 text-[12px] active:cursor-grabbing">
          <div className="flex items-center gap-1.5">
            <GripVertical size={14} className="shrink-0 text-muted" aria-hidden />
            <Icon size={13} className="shrink-0 text-muted" aria-hidden />
            <span data-card-title className="min-w-0 flex-1 truncate font-medium" title={Title}>
              {Title}
            </span>
            {!stacked && controls}
          </div>
          {stacked && <div className="mt-1 flex items-center justify-between gap-1.5">{controls}</div>}
        </div>
      )}
      <div ref={content} className={`relative flex min-h-0 flex-1 flex-col ${editing ? `pointer-events-none select-none ${def.frameClass ?? FRAME}` : ""}`}>
        <CardBoundary text={t("homecard.failed")} retry={t("page.retry")}>
          <EmptyCtx.Provider value={report}>
            <def.Component size={p.size} editing={editing} />
          </EmptyCtx.Provider>
        </CardBoundary>
        {editing && p.empty && <p className="text-[12px] text-muted">{t("homecard.emptyNow")}</p>}
      </div>
    </section>
  );
}
