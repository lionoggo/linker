import { useEffect, useRef, useState } from "react";
import { api, type Hotkeys } from "../api";
import { useT } from "../i18n";

export const hotkeyActions = ["mode_rule", "mode_global", "mode_direct", "system_proxy", "tun", "window"] as const;

function Binding({ action, view, busy, save }: { action: (typeof hotkeyActions)[number]; view: Hotkeys; busy: boolean; save: (action: string, key: string) => Promise<string | undefined> }) {
  const { t } = useT();
  const value = view.bindings[action] || "";
  const [draft, setDraft] = useState(value);
  const [error, setError] = useState<string>();
  useEffect(() => setDraft(value), [value]);
  const commit = async (key: string) => {
    setError(undefined);
    const error = await save(action, key);
    setError(error);
    if (!error) setDraft(key.trim());
  };
  const problem = error || view.errors[action];
  const actionProblem = view.action_errors?.[action];
  const notices = view.warnings?.[action] ?? [];
  const label = t(`hotkey.${action}`);
  return (
    <div className="border-b border-line/60 px-5 py-3 last:border-0" data-hotkey={action}>
      <div className="flex flex-wrap items-center justify-between gap-x-5 gap-y-2">
        <label className="font-medium" htmlFor={`hotkey-${action}`}>{label}</label>
        <div className="flex items-center gap-2">
          <input id={`hotkey-${action}`} className="field w-44 font-mono text-[12px]" value={draft} disabled={busy || !view.ready}
            placeholder={t("hotkey.unbound")} aria-label={t("hotkey.input", { action: label })} aria-invalid={!!problem}
            aria-describedby={problem ? `hotkey-error-${action}` : undefined}
            onChange={(e) => { setDraft(e.target.value); setError(undefined); }}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !busy) { e.preventDefault(); void commit(draft); }
              if (e.key === "Escape") { setDraft(value); setError(undefined); }
            }} spellCheck={false} autoComplete="off" />
          <button className="btn-ghost text-[12px]" disabled={busy || !view.ready || (draft === value && !!view.active[action]) || (!draft && !value)}
            onClick={() => void commit(draft)}>{t("hotkey.save")}</button>
          <button className="btn-ghost text-[12px]" disabled={busy || !view.ready || (!value && !draft)}
            onClick={() => { setDraft(""); void commit(""); }} aria-label={t("hotkey.clearAction", { action: label })}>{t("hotkey.clear")}</button>
        </div>
      </div>
      {problem && <div id={`hotkey-error-${action}`} className="mt-2 max-w-full break-words text-[12px] text-bad" role="alert">{t("hotkey.failed")} {problem}</div>}
      {actionProblem && <div className="mt-2 max-w-full break-words text-[12px] text-bad" role="alert">{t("hotkey.actionFailed")} {actionProblem}</div>}
      {notices.length > 0 && <div className="mt-2 max-w-full break-words text-[12px] text-warn" role="status">
        {t("hotkey.notice")}
        <ul className="mt-1 space-y-1">{notices.map((notice, i) => <li key={i}>{notice}</li>)}</ul>
      </div>}
      {!problem && value && view.active[action] && <div className="mt-1 text-[12px] text-muted">{t("hotkey.active")}</div>}
    </div>
  );
}

// This route exists only in the desktop app; unsupported sessions and browser
// clients have no settings section. Saved preferences never enter the profile.
export function HotkeySettings() {
  const { t } = useT();
  const [view, setView] = useState<Hotkeys>();
  const generation = useRef(0);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    const load = () => {
      const current = generation.current;
      return api.hotkeys().then((v) => { if (live && current === generation.current) setView(v); }, () => {});
    };
    let timer: ReturnType<typeof setInterval> | undefined;
    api.appInfo().then((info) => {
      if (!live || !info?.hotkeys) return;
      void load();
      timer = setInterval(() => document.visibilityState !== "hidden" && void load(), 3000);
    });
    return () => { live = false; if (timer) clearInterval(timer); };
  }, []);
  if (!view?.supported) return null;
  const save = async (action: string, key: string) => {
    setBusy(true);
    generation.current++;
    try {
      setView(await api.setHotkey(action, key));
      return undefined;
    } catch (e) {
      return e instanceof Error ? e.message : String(e);
    } finally {
      generation.current++;
      setBusy(false);
    }
  };
  return (
    <section aria-label={t("hotkey.title")}>
      <h2 className="label px-1 pb-1.5">{t("hotkey.title")}</h2>
      <div className="card overflow-hidden">
      <div className="border-b border-line px-5 py-3">
        <div className="text-[12px] text-muted">{t("hotkey.hint")}</div>
        <div className="mt-1 text-[12px] text-muted">{t("hotkey.example")}</div>
        {!view.ready && <div className="mt-1 text-[12px] text-muted">{t("hotkey.starting")}</div>}
      </div>
      {hotkeyActions.map((action) => <Binding key={action} action={action} view={view} busy={busy} save={save} />)}
      </div>
    </section>
  );
}
