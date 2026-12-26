import { useState, type ReactNode } from "react";
import { Loader2 } from "lucide-react";
import { api, type Change, type NodeInfo, type Subscription } from "../../api";
import { useT } from "../../i18n";
import { Modal, useToast } from "../../components/ui";

// The Nodes tab asks before it removes anything. onDone gets the change,
// whose recovery point the page offers as Undo.

function Confirm({ title, action, run, onClose, onDone, children }: { title: string; action: string; run: () => Promise<Change>; onClose: () => void; onDone: (ch: Change) => void; children: ReactNode }) {
  const { t } = useT();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const remove = async () => {
    setBusy(true);
    try {
      onDone(await run());
    } catch (e) {
      toast.fail(e);
      setBusy(false);
    }
  };
  return (
    <Modal
      title={title}
      onClose={onClose}
      footer={
        <>
          <button className="btn-ghost" onClick={onClose}>
            {t("share.cancel")}
          </button>
          <button className="btn bg-bad text-white hover:bg-bad/90" disabled={busy} onClick={remove} data-delete-confirm>
            {busy && <Loader2 size={13} className="animate-spin" />} {action}
          </button>
        </>
      }
    >
      <div className="space-y-2 text-[13px]">{children}</div>
    </Modal>
  );
}

// DeleteLines asks before deleting lines added by hand. all: no line is
// left; offBack: only sources turned off are left, and come back.
export function DeleteLines({ names, label, all, offBack, onClose, onDone }: { names: string[]; label: (name: string) => string; all: boolean; offBack: boolean; onClose: () => void; onDone: (ch: Change) => void }) {
  const { t } = useT();
  return (
    <Confirm
      title={names.length === 1 ? t("loc.del.title1", { name: label(names[0]) }) : t("loc.del.title", { n: names.length })}
      action={t("loc.del.confirm")}
      run={() => api.removeNodes(names)}
      onClose={onClose}
      onDone={onDone}
    >
      <p>{t("loc.del.body")}</p>
      {offBack ? <p className="text-warn">{t("ln.offComesBack")}</p> : all && <p className="text-warn">{t("loc.del.all")}</p>}
      {names.length > 1 && (
        <ul className="max-h-64 list-disc space-y-0.5 overflow-y-auto ps-5 text-[12px]">
          {names.map((n) => (
            <li key={n} className="break-words">
              {label(n)}
            </li>
          ))}
        </ul>
      )}
    </Confirm>
  );
}

// DeleteSubscription asks first and says how many lines go with it.
export function DeleteSubscription({ sub, offBack, onClose, onDone }: { sub: Subscription; offBack: boolean; onClose: () => void; onDone: (ch: Change) => void }) {
  const { t } = useT();
  return (
    <Confirm title={t("subdel.title", { name: sub.name })} action={t("loc.del.confirm")} run={() => api.removeSubscription(sub.name)} onClose={onClose} onDone={onDone}>
      <p>{sub.nodes > 0 ? t("subdel.lines", { n: sub.nodes }) : t("subdel.none")}</p>
      {offBack && <p className="text-warn">{t("ln.offComesBack")}</p>}
    </Confirm>
  );
}

// DedupeLines asks before removing the hand-added copies of lines a
// subscription also serves. It names the lines listed: copies whose source
// is turned off are not among them and stay.
export function DedupeLines({ lines, onClose, onDone }: { lines: NodeInfo[]; onClose: () => void; onDone: (ch: Change) => void }) {
  const { t } = useT();
  return (
    <Confirm
      title={t("loc.dup.confirmTitle", { n: lines.length })}
      action={t("loc.dup.confirm")}
      run={() => api.removeDuplicateLines(lines.map((n) => n.name))}
      onClose={onClose}
      onDone={onDone}
    >
      <p>{t("loc.dup.body", { n: lines.length })}</p>
      <ul className="max-h-64 space-y-0.5 overflow-y-auto text-[12px]">
        {lines.map((n) => (
          <li key={n.name} className="flex gap-2">
            <span className="min-w-0 flex-1 truncate">{n.name}</span>
            <span className="shrink-0 text-muted">{n.same_as_subscription}</span>
          </li>
        ))}
      </ul>
    </Confirm>
  );
}
