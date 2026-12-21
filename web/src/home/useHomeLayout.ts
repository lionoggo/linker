import { useCallback, useEffect, useRef, useState } from "react";
import { api, type HomeLayoutData } from "../api";
import { useToast } from "../components/ui";
import { normalize, same, toData, withUnknown, type Layout } from "./layout";
import { CARDS, DEFAULT_LAYOUT } from "./registry";

// The home page layout is Linker's (settings home_layout), shared by the
// app and the LAN web UI. This browser keeps a copy only to draw the
// right page at once, before Linker answers.
const CACHE = "linker.homeLayout";

// undefined: not known yet; null: the default.
type Saved = HomeLayoutData | null | undefined;

function readCache(): Saved {
  try {
    const v = localStorage.getItem(CACHE);
    if (v === null) return undefined;
    return v === "default" ? null : (JSON.parse(v) as HomeLayoutData);
  } catch {
    return undefined;
  }
}

function writeCache(v: HomeLayoutData | null) {
  try {
    localStorage.setItem(CACHE, v ? JSON.stringify(v) : "default");
  } catch {
    /* fine without it */
  }
}

export function useHomeLayout(paused: boolean) {
  const toast = useToast();
  const [saved, setSaved] = useState<Saved>(readCache);
  // Bumped by every save: an answer to a read sent before it may hold
  // the layout from before the save, and is dropped.
  const gen = useRef(0);
  const load = useCallback(() => {
    const g = gen.current;
    api
      .settings()
      .then((s) => {
        if (g !== gen.current) return;
        const v = s.home_layout ?? null;
        setSaved(v);
        writeCache(v);
      })
      // Linker not answering: the copy, else the default.
      .catch(() => setSaved((cur) => (cur === undefined ? null : cur)));
  }, []);
  // Read it again when the window comes back to the front: another
  // window (the app, the LAN web UI, an agent) may have changed it. Not
  // while it is being arranged here.
  useEffect(() => {
    if (paused) return;
    load();
    const onShow = () => document.visibilityState === "visible" && load();
    document.addEventListener("visibilitychange", onShow);
    window.addEventListener("focus", onShow);
    return () => {
      document.removeEventListener("visibilitychange", onShow);
      window.removeEventListener("focus", onShow);
    };
  }, [load, paused]);

  const layout: Layout | undefined = saved === undefined ? undefined : normalize(saved, CARDS, DEFAULT_LAYOUT);

  // save keeps the layout; the default one is saved as "no layout", so a
  // later Linker's default applies. Cards a newer Linker added, which
  // this UI does not show, are kept.
  const save = useCallback(
    async (next: Layout) => {
      // Cards of a newer Linker this UI skips stay in what is saved.
      const kept = withUnknown(next, saved, CARDS);
      const isDefault = !kept && same(next, DEFAULT_LAYOUT);
      const data = isDefault ? null : (kept ?? toData(next));
      const before = saved;
      gen.current++;
      setSaved(data);
      try {
        await api.patchSettings(isDefault ? { home_layout_reset: true } : { home_layout: data! });
        writeCache(data);
        return true;
      } catch (e) {
        setSaved(before);
        toast.fail(e);
        return false;
      }
    },
    [saved, toast],
  );

  return { layout, save };
}
