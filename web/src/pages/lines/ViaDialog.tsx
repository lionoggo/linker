import { useMemo, useState } from "react";
import { api, type NodeInfo } from "../../api";
import { useApp } from "../../state";
import { useT } from "../../i18n";
import { Modal, useToast } from "../../components/ui";
import { leadingTo } from "./nodes";

// How many choices are drawn at a time: with hundreds of lines, drawing
// them all froze the window whenever the dialog opened or refreshed.
const PAGE = 80;

// ViaDialog sets a line's proxy chain: the node or group it connects
// through. Choices that would lead back to it are left out (the daemon
// refuses loops too). More are drawn as the list is scrolled.
export function ViaDialog({ name, nodes, onClose, onDone }: { name: string; nodes: NodeInfo[]; onClose: () => void; onDone: () => void }) {
  const { status } = useApp();
  const { t } = useT();
  const toast = useToast();
  const [q, setQ] = useState("");
  const [shown, setShown] = useState(PAGE);
  const nicks = status?.nicknames ?? {};
  const cur = status?.via?.[name] ?? "";
  const { all, groupNames } = useMemo(() => {
    const groups = status?.groups ?? [];
    const loops = leadingTo(name, groups, status?.via ?? {});
    const names = [...nodes.map((n) => n.name), ...groups.map((g) => g.name)].filter((v) => !loops.has(v));
    return { all: names, groupNames: new Set(groups.map((g) => g.name)) };
  }, [name, nodes, status?.groups, status?.via]);
  const needle = q.trim().toLowerCase();
  const choices = all.filter((v) => !needle || `${v} ${nicks[v] ?? ""}`.toLowerCase().includes(needle));
  // The one in use comes first, so it shows without scrolling.
  if (choices.includes(cur)) choices.unshift(...choices.splice(choices.indexOf(cur), 1));
  const set = async (v: string) => {
    try {
      await api.setVia(name, v);
      toast.ok(v ? t("pol.viaSet", { name: nicks[name] || name, via: nicks[v] || v }) : t("pol.viaCleared", { name: nicks[name] || name }));
      onDone();
    } catch (e) {
      toast.fail(e);
    }
  };
  const item = (v: string, label: string) => (
    <button
      key={v || "direct"}
      role="radio"
      aria-checked={cur === v}
      onClick={() => set(v)}
      className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[13px] hover:bg-fg/[0.05] ${cur === v ? "font-medium" : ""}`}
    >
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {cur === v && <span className="text-[11px] text-accent">{t("loc.current")}</span>}
    </button>
  );
  return (
    <Modal title={t("ln.viaTitle", { name: nicks[name] || name })} onClose={onClose}>
      <p className="mb-3 text-[12.5px] text-muted">{t("pol.viaHint")}</p>
      <input
        className="field mb-2 h-8 w-full px-2.5 text-[13px]"
        value={q}
        onChange={(e) => (setQ(e.target.value), setShown(PAGE))}
        placeholder={t("ln.viaSearch")}
        aria-label={t("ln.viaSearch")}
      />
      <div
        className="max-h-[50vh] space-y-0.5 overflow-y-auto"
        role="radiogroup"
        aria-label={t("pol.via")}
        data-via-choices={choices.length}
        onScroll={(e) => {
          const el = e.currentTarget;
          if (shown < choices.length && el.scrollHeight - el.scrollTop - el.clientHeight < 400) setShown(shown + PAGE);
        }}
      >
        {!needle && item("", t("pol.viaDirect"))}
        {choices.slice(0, shown).map((v) => item(v, groupNames.has(v) ? `${v} · ${t("pol.group")}` : nicks[v] || v))}
      </div>
    </Modal>
  );
}
