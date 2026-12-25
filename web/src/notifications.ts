import { useEffect, useRef } from "react";
import { api } from "./api";
import { useToast } from "./components/ui";
import { noteText } from "./errors";
import { useT } from "./i18n";

// useNotificationToasts shows Linker's new notifications as toasts while
// this window is in front. The app shows them as system notifications
// when it is not (cmd/linker-app), so one never shows both. A hidden page
// does not ask: once it shows again it catches up first without toasting
// what came meanwhile.
export function useNotificationToasts() {
  const toast = useToast();
  const { t } = useT();
  const since = useRef<number | null>(null); // null: not looked yet
  useEffect(() => {
    let stop = false;
    let busy = false; // one look at a time: two would toast the same ones
    let missed = false; // the page was hidden: what is new is old news
    const look = async () => {
      if (document.visibilityState === "hidden") {
        missed = true;
        return;
      }
      if (busy) return;
      busy = true;
      const quiet = missed;
      missed = false;
      try {
        const n = await api.notifications(since.current ?? 0);
        if (stop) return;
        const first = since.current === null;
        for (const x of n.recent) {
          since.current = Math.max(since.current ?? 0, x.id);
          // Only those that come while the page is open, and in front.
          if (!first && !quiet && document.hasFocus()) {
            const { title, body } = noteText(x, t);
            toast.info(title, body);
          }
        }
        if (first && since.current === null) since.current = 0;
      } catch {
        missed = missed || quiet; // offline: the next look tries again
      } finally {
        busy = false;
      }
    };
    look();
    const id = setInterval(look, 5000);
    const onShow = () => document.visibilityState === "visible" && look();
    document.addEventListener("visibilitychange", onShow);
    return () => {
      stop = true;
      clearInterval(id);
      document.removeEventListener("visibilitychange", onShow);
    };
  }, [toast, t]);
}
