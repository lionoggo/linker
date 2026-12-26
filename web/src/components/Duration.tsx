import { useState } from "react";
import { Timer, X } from "lucide-react";
import { api, type Temporary, type TempRule } from "../api";
import { changeText, whenText } from "../errors";
import { useT } from "../i18n";
import { leftText } from "./TemporaryRules";
import { popoverClass, usePopover } from "./filters";
import { usePoll, useToast } from "./ui";

// How long a route chosen in a route menu lasts: for good, or temporarily
// (a temporary rule ends by itself and the route goes back to what it was;
// docs/api.md).
export type Duration = "always" | "1h" | "4h" | "tonight";

// tonight is 23:59 today on this computer.
export function tonight(now = new Date()): Date {
  const d = new Date(now);
  d.setHours(23, 59, 0, 0);
  return d;
}

// temporaryFor is what the API takes for d; {} for good.
export function temporaryFor(d: Duration): Temporary {
  switch (d) {
    case "1h":
    case "4h":
      return { for: d };
    case "tonight":
      return { until: tonight().toISOString() };
  }
  return {};
}

// endOf is when a route chosen now with d would end.
function endOf(d: Duration): Date | undefined {
  if (d === "1h") return new Date(Date.now() + 3600e3);
  if (d === "4h") return new Date(Date.now() + 4 * 3600e3);
  if (d === "tonight") return tonight();
  return undefined;
}

// DurationChoice is the secondary choice at the top of a route menu: for
// good (the default) or temporarily, for 1 hour, 4 hours or until tonight;
// it applies to the route picked next in the same menu.
export function DurationChoice({ value, onChange }: { value: Duration; onChange: (d: Duration) => void }) {
  const { t } = useT();
  const temp = value !== "always";
  // Too late tonight for "until tonight" to be a minute long: not offered.
  const late = tonight().getTime() - Date.now() < 2 * 60e3;
  const end = endOf(value);
  const pill = (on: boolean) =>
    `h-6 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors ${on ? "bg-panel text-fg shadow-sm" : "text-muted hover:text-fg"}`;
  return (
    <div className="space-y-1.5 border-b border-line/70 px-2 pb-2.5 pt-1.5" role="group" aria-label={t("dur.label")} data-duration>
      <div className="flex items-center gap-2">
        <span className="text-[12px] text-muted">{t("dur.label")}</span>
        <div className="inline-flex rounded-lg bg-fg/[0.06] p-0.5">
          <button type="button" className={pill(!temp)} aria-pressed={!temp} onClick={() => onChange("always")}>
            {t("dur.always")}
          </button>
          <button type="button" className={pill(temp)} aria-pressed={temp} onClick={() => !temp && onChange("1h")}>
            {t("dur.temporary")}
          </button>
        </div>
      </div>
      {temp && (
        <>
          <div className="flex flex-wrap gap-1.5">
            {(["1h", "4h", ...(late ? [] : ["tonight"])] as Duration[]).map((d) => (
              <button
                key={d}
                type="button"
                aria-pressed={value === d}
                onClick={() => onChange(d)}
                className={`h-6 rounded-md border px-2 text-[12px] ${value === d ? "border-accent bg-accent/10 text-fg" : "border-line text-muted hover:text-fg"}`}
              >
                {t(`dur.${d as "1h"}`)}
              </button>
            ))}
          </div>
          <p className="text-[11.5px] leading-snug text-muted">
            {t("dur.tempHint")}
            {end && ` ${t("dur.ends", { when: whenText(end.toISOString()) })}`}
          </p>
        </>
      )}
    </div>
  );
}

// useTempRules polls the temporary rules in force; byRow finds the one for
// a row's subject (site:<domain>, category:<id>, list:<name>, app:<name>).
export function useTempRules() {
  const { data, reload } = usePoll(api.temporary, 15000);
  const rules = data?.rules ?? [];
  return { rules, reload, find: (subject: string) => rules.find((r) => r.subject === subject) };
}

// TempTag sits on a row with a temporary route: how long is left; it
// opens a small popover with when it ends, +1 hour and End now.
export function TempTag({ rule, onChanged }: { rule: TempRule; onChanged: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const p = usePopover();
  const [busy, setBusy] = useState(false);
  const what = changeText({ summary: rule.text, summary_code: rule.code, summary_args: rule.args }, t);
  const act = async (f: () => ReturnType<typeof api.removeTemp>) => {
    setBusy(true);
    try {
      toast.ok(changeText(await f(), t));
      p.close(false);
      onChanged();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const left = t("temp.left", { left: leftText(rule.expires, t) });
  return (
    <div className="relative shrink-0" ref={p.wrapRef} onBlur={p.onBlur}>
      <button
        ref={p.buttonRef}
        className="flex h-6 items-center gap-1 whitespace-nowrap rounded-md bg-accent/10 px-2 text-[11.5px] font-medium text-accent-ink hover:bg-accent/15"
        aria-expanded={p.open}
        aria-haspopup="dialog"
        title={t("temp.ends", { when: whenText(rule.expires) })}
        onClick={p.toggle}
        data-temp-tag
      >
        <Timer size={12} /> {left}
      </button>
      {p.open && (
        <div
          ref={p.panelRef}
          role="dialog"
          aria-label={what}
          onKeyDown={p.onKeyDown}
          className={`${popoverClass} w-72 space-y-2.5`}
          style={p.pos}
        >
          <div>
            <div className="text-[13px] font-medium">{what}</div>
            <div className="mt-0.5 text-[12px] text-muted">
              {t("temp.ends", { when: whenText(rule.expires) })} · {left}
            </div>
            <div className="mt-1 text-[11.5px] leading-snug text-muted">{t("dur.tempHint")}</div>
          </div>
          <div className="flex items-center gap-2">
            <button
              className="btn-ghost h-8 px-3 text-[12px]"
              aria-label={t("temp.extendAria", { what })}
              disabled={busy}
              onClick={() => act(() => api.extendTemp(rule.id, { until: new Date(new Date(rule.expires).getTime() + 3600e3).toISOString() }))}
            >
              {t("temp.extend")}
            </button>
            <button className="btn-ghost h-8 px-3 text-[12px]" aria-label={t("temp.removeAria", { what })} disabled={busy} onClick={() => act(() => api.removeTemp(rule.id))}>
              <X size={13} /> {t("temp.remove")}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
