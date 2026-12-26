import { SlidersHorizontal } from "lucide-react";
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
  if (!status) return null;
  const setMode = async (m: string) => {
    try {
      await api.setMode(m);
      refresh();
    } catch (e) {
      toast.fail(e);
    }
  };
  const modes = [
    { value: "rule", label: t("home.mode.smart"), body: t("home.modeLine.rule") },
    { value: "global", label: t("home.mode.allShort"), body: t("home.modeLine.global") },
    { value: "direct", label: t("home.mode.pause"), body: t("home.modeLine.direct") },
  ];
  const mode = modes.find((m) => m.value === status.mode) ?? modes[0];
  return (
    <>
      <CardTitle icon={<SlidersHorizontal size={13} />}>{t("ov.mode")}</CardTitle>
      {/* Tighter in a narrow window, where three English names barely fit a third. */}
      <div className="max-w-full overflow-hidden [&_button]:!px-1.5 min-[980px]:[&_button]:!px-2.5">
        <Segmented compact label={t("ov.mode")} value={mode.value} options={modes} onChange={setMode} />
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
