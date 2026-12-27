import { useCallback, useEffect, useMemo, useState } from "react";
import { LayoutDashboard, Plus, RotateCcw } from "lucide-react";
import { api } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { Modal } from "../components/ui";
import { CardSlot, type DropMark } from "./CardSlot";
import { HomeEnvCtx, type HomeEnv } from "./kit";
import { add, moveBy, pack, place, remove, resize, same, unused, visible, type Layout } from "./layout";
import { CARDS, DEFAULT_LAYOUT, cardById } from "./registry";
import { Notices } from "./Notices";
import { useHomeLayout } from "./useHomeLayout";
import type { CardContext, HomeCardDef } from "./types";

// useColumns: three columns on a window wide enough, one on a phone (the
// LAN web UI).
function useColumns() {
  const query = "(min-width: 640px)";
  const [wide, setWide] = useState(() => window.matchMedia?.(query).matches ?? true);
  useEffect(() => {
    const m = window.matchMedia?.(query);
    if (!m) return;
    const on = () => setWide(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return wide ? 3 : 1;
}

// HomeGrid is the home page's cards: shown as arranged, or being arranged
// (add, remove, move, resize; saved on Done).
export function HomeGrid() {
  const { status } = useApp();
  const { t } = useT();
  const cols = useColumns();
  const [env, setEnv] = useState<HomeEnv>({ server: false });
  useEffect(() => {
    api.appInfo().then((v) => setEnv({ server: !!v?.server }));
  }, []);
  const [draft, setDraft] = useState<Layout>();
  const editing = draft !== undefined;
  // saving: Done was pressed and Linker has not answered yet. The page
  // stays as arranged (and is not read again) until it has.
  const [saving, setSaving] = useState(false);
  const { layout, save } = useHomeLayout(editing || saving);
  const [empty, setEmpty] = useState<Set<string>>(new Set());
  const onEmpty = useCallback((id: string, e: boolean) => {
    setEmpty((cur) => {
      if (cur.has(id) === e) return cur;
      const next = new Set(cur);
      if (e) next.add(id);
      else next.delete(id);
      return next;
    });
  }, []);
  const [picker, setPicker] = useState(false);
  const [dragging, setDragging] = useState<string>();
  const [drop, setDrop] = useState<DropMark>();
  const ctx: CardContext = useMemo(() => ({ status, server: env.server }), [status, env.server]);

  // Escape leaves arranging without saving.
  useEffect(() => {
    if (!editing || saving) return;
    const k = (e: KeyboardEvent) => e.key === "Escape" && !document.querySelector('[role="dialog"]') && setDraft(undefined);
    window.addEventListener("keydown", k);
    return () => window.removeEventListener("keydown", k);
  }, [editing, saving]);

  if (!layout) return null;
  const current = draft ?? layout;
  const shown = visible(current, CARDS, ctx);
  // Cards with nothing to show stay mounted (to notice when they have
  // something) but out of the grid, except while arranging.
  const inGrid = editing ? shown : shown.filter((c) => !empty.has(c.id));
  const rows = pack(inGrid, cols);
  const shownIds = shown.map((c) => c.id);
  // One grid holds every card, each placed in its packed row, so a card
  // keeps its state (is not mounted again) when the rows change around
  // it or it leaves the grid for having nothing to show.
  const rowOf = new Map<string, number>();
  rows.forEach((row, i) => row.forEach((c) => rowOf.set(c.id, i + 1)));
  const fills = rows.map((row) => row.some((c) => cardById(c.id)?.fill));

  const done = async () => {
    if (draft && !same(draft, layout)) {
      setSaving(true);
      const ok = await save(draft);
      setSaving(false);
      if (!ok) return;
    }
    setDraft(undefined);
  };
  const finishDrag = () => {
    if (draft && dragging && drop) setDraft(place(draft, dragging, drop.id, drop.after));
    setDragging(undefined);
    setDrop(undefined);
  };
  const slot = (def: HomeCardDef, size: (typeof current)[number]["size"], i: number, row: number | undefined) => (
    <CardSlot
      key={def.id}
      def={def}
      size={size}
      cols={cols}
      editing={editing}
      empty={empty.has(def.id)}
      hidden={row === undefined}
      row={row}
      onEmpty={onEmpty}
      first={i === 0}
      last={i === shownIds.length - 1}
      drop={dragging && dragging !== def.id ? drop : undefined}
      onMove={(d) => setDraft((l) => l && moveBy(l, def.id, d, shownIds))}
      onResize={(s) => setDraft((l) => l && resize(l, def.id, s))}
      onRemove={() => setDraft((l) => l && remove(l, def.id))}
      onDragStart={setDragging}
      onDragOver={setDrop}
      onDrop={finishDrag}
      onDragEnd={() => (setDragging(undefined), setDrop(undefined))}
    />
  );

  return (
    <HomeEnvCtx.Provider value={env}>
      <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
        {/* The page's title, as on the other pages, with Customize beside it. */}
        <div className="drag shrink-0">
          <div className="mx-auto flex w-full max-w-[1040px] items-end justify-between gap-4 px-8 pb-5 pt-10">
            <h1 className="truncate text-[18px] font-semibold tracking-tight">{t("nav.overview")}</h1>
            {!editing && (
              <button className="no-drag flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-[12px] text-muted transition-colors hover:bg-fg/[0.05] hover:text-fg" onClick={() => setDraft(layout)}>
                <LayoutDashboard size={13} /> {t("homecard.edit.start")}
              </button>
            )}
          </div>
        </div>
        <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
          <div className="mx-auto flex w-full max-w-[1040px] flex-[1_0_auto] flex-col gap-3.5 px-8 pb-6">
            {editing && (
              <div className="card sticky top-0 z-30 flex shrink-0 flex-wrap items-center gap-2 px-4 py-2.5 shadow-sm">
                <div className="min-w-0 flex-1">
                  <div className="text-[13px] font-semibold">{t("homecard.edit.title")}</div>
                  <div className="text-[11.5px] text-muted">{t("homecard.edit.hint")}</div>
                </div>
                <button className="btn-ghost h-8 px-3 text-[12.5px]" onClick={() => setPicker(true)}>
                  <Plus size={14} /> {t("homecard.edit.add")}
                </button>
                <button className="btn-ghost h-8 px-3 text-[12.5px]" disabled={same(current, DEFAULT_LAYOUT)} onClick={() => setDraft(DEFAULT_LAYOUT)}>
                  <RotateCcw size={13} /> {t("homecard.edit.reset")}
                </button>
                <button className="btn-ghost h-8 px-3 text-[12.5px]" disabled={saving} onClick={() => setDraft(undefined)}>
                  {t("homecard.edit.cancel")}
                </button>
                <button className="btn-primary h-8 px-4 text-[12.5px]" disabled={saving} onClick={done}>
                  {t("homecard.edit.done")}
                </button>
              </div>
            )}
            <Notices />
            {shown.length === 0 && (
              <div className="card flex flex-1 flex-col items-center justify-center gap-3 p-10 text-center">
                <p className="text-[13px] text-muted">{t("homecard.none")}</p>
                <button className="btn-primary h-9 px-4 text-[13px]" onClick={() => (editing ? setPicker(true) : (setDraft(layout), setPicker(true)))}>
                  <Plus size={14} /> {t("homecard.edit.add")}
                </button>
              </div>
            )}
            {shown.length > 0 && (
              <div
                className={`home-grid grid gap-2.5 ${cols === 3 ? "grid-cols-3" : "grid-cols-1"} ${fills.some(Boolean) ? "flex-1" : "shrink-0"}`}
                // A row with a card that fills takes the height left over.
                style={{ gridTemplateRows: fills.map((f) => (f ? "minmax(220px, 1fr)" : "auto")).join(" ") }}
              >
                {shown.map((c, i) => slot(cardById(c.id)!, c.size, i, rowOf.get(c.id)))}
              </div>
            )}
          </div>
        </div>
      </div>
      {picker && (
        <AddCardDialog
          cards={unused(current, CARDS, ctx)}
          onAdd={(def) => setDraft((l) => add(l ?? layout, def))}
          onClose={() => setPicker(false)}
        />
      )}
    </HomeEnvCtx.Provider>
  );
}

function AddCardDialog({ cards, onAdd, onClose }: { cards: HomeCardDef[]; onAdd: (def: HomeCardDef) => void; onClose: () => void }) {
  const { t } = useT();
  return (
    <Modal title={t("homecard.picker.title")} onClose={onClose}>
      {cards.length === 0 ? (
        <p className="py-4 text-center text-[13px] text-muted">{t("homecard.picker.all")}</p>
      ) : (
        <ul className="space-y-1.5">
          {cards.map((def) => {
            const Icon = def.icon;
            return (
              <li key={def.id} data-card-option={def.id} className="flex items-center gap-3 rounded-lg px-2 py-2 hover:bg-fg/[0.03]">
                <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-fg/[0.05] text-muted">
                  <Icon size={15} />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="text-[13px] font-medium">{t(def.title)}</div>
                  <div className="text-[11.5px] leading-snug text-muted">{t(def.summary)}</div>
                </div>
                <button className="btn-ghost h-7 shrink-0 px-2.5 text-[12px]" onClick={() => onAdd(def)}>
                  <Plus size={13} /> {t("homecard.picker.add")}
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </Modal>
  );
}
