import { useEffect, useRef, useState } from "react";
import { Loader2, SlidersHorizontal } from "lucide-react";
import { api } from "../../api";
import { goTo, useApp } from "../../state";
import { useT } from "../../i18n";
import { Segmented, useToast } from "../../components/ui";
import { EnhancedSwitch, needsManualHelper } from "../../components/Enhanced";
import { CardTitle, useHomeEnv } from "../kit";
import type { CardProps, HomeCardDef } from "../types";

// Mode: rule, global or direct, and enhanced mode where it exists.
function Mode(_: CardProps) {
  const { status, refresh } = useApp();
  const { server } = useHomeEnv();
  const { t } = useT();
  const toast = useToast();
  // The mode being changed to: shown at once and until the status has it,
  // since the answer comes before the next status and the old mode would
  // flash in between.
  const [want, setWant] = useState<string>();
  const [answered, setAnswered] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>();
  const live = status?.mode;
  useEffect(() => {
    if (want && answered && live === want) setWant(undefined);
  }, [live, want, answered]);
  useEffect(() => () => clearTimeout(timer.current), []);
  if (!status) return null;
  // One change at a time: Linker reloads for each (seconds in enhanced
  // mode), so the control waits; the mode in effect is not sent again.
  const setMode = async (m: string) => {
    if (want || m === status.mode) return;
    clearTimeout(timer.current);
    setAnswered(false);
    setWant(m);
    try {
      await api.setMode(m);
      setAnswered(true);
      refresh();
      // Should the status never show it (a network policy sets the mode,
      // say), the control is given back after a few seconds.
      timer.current = setTimeout(() => setWant(undefined), 3000);
    } catch (e) {
      setWant(undefined);
      toast.fail(e);
    }
  };
  const modes = [
    { value: "rule", label: t("home.mode.smart"), body: t("home.modeLine.rule") },
    { value: "global", label: t("home.mode.allShort"), body: t("home.modeLine.global") },
    { value: "direct", label: t("home.mode.pause"), body: t("home.modeLine.direct") },
  ];
  const mode = modes.find((m) => m.value === (want ?? status.mode)) ?? modes[0];
  return (
    <>
      <CardTitle icon={<SlidersHorizontal size={13} />}>
        {t("ov.mode")}
        {want && <Loader2 size={13} className="shrink-0 animate-spin text-muted" aria-label={t("home.modeChanging")} data-mode-busy />}
      </CardTitle>
      {/* Tighter in a narrow window, where three English names barely fit a third. */}
      <div className="max-w-full overflow-hidden [&_button]:!px-1.5 min-[980px]:[&_button]:!px-2.5" data-mode-control>
        <Segmented compact label={t("ov.mode")} value={mode.value} options={modes} onChange={setMode} disabled={!!want} />
      </div>
      <p className="mt-1.5 text-[11px] leading-snug text-muted">{mode.body}</p>
      {status.network_policy && (
        <button className="mt-1 text-left text-[11px] leading-snug text-accent2 hover:underline" onClick={() => goTo("settings")}>
          {t("home.byNetwork", { name: status.network_policy })}
        </button>
      )}
      {!server && !!status.helper && (
        <div className="mt-2 flex items-center justify-between gap-2 border-t border-line pt-2" title={t(status.helper_setup ? "tun.hintManual" : "tun.hint")}>
          <div className="min-w-0">
            <div className="text-[12px] font-medium">{t("tun.title")}</div>
            {needsManualHelper(status) && (
              <button className="block max-w-full text-left text-[11px] leading-snug text-accent2 hover:underline" onClick={() => goTo("settings")}>
                {t("tun.manualShort")}
              </button>
            )}
          </div>
          <EnhancedSwitch />
        </div>
      )}
    </>
  );
}

export const modeCard: HomeCardDef = {
  id: "mode",
  title: "homecard.mode",
  summary: "homecard.mode.summary",
  icon: SlidersHorizontal,
  sizes: ["third", "twoThirds", "full"],
  frameClass: "px-3.5 py-3",
  Component: Mode,
};
