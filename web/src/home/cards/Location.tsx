import { useRef, useState } from "react";
import { ChevronDown, Eye, EyeOff, Loader2, MapPin } from "lucide-react";
import { api } from "../../api";
import { goTo, useApp } from "../../state";
import { useT } from "../../i18n";
import { placeOf, qualityOf } from "../../region";
import { autoMember, currentNode, mainGroup } from "../../simple";
import { ago, useToast } from "../../components/ui";
import { Flag } from "../../components/Flag";
import { serviceNotes, spentPlan, suggestLines } from "../health";
import { CardTitle, useNodes, useSubscriptions, useUnlock } from "../kit";
import { Popover } from "../Popover";
import { maskIP } from "../text";
import { useHealth } from "../useHealth";
import type { CardProps, HomeCardDef } from "../types";

const SERVICE = { available: "home.svc.ok", partial: "home.svc.limited", blocked: "home.svc.blocked" } as const;

const HIDE_KEY = "linker.hideExitIP";

function storedHidden() {
  try {
    return localStorage.getItem(HIDE_KEY) === "1";
  } catch {
    return false;
  }
}

// ExitIP: where the line's traffic leaves for the internet (its exit
// location check), with a button that masks it for screenshots. The choice
// is kept on this device.
function ExitIP({ ip }: { ip?: string }) {
  const { t } = useT();
  const [hidden, setHidden] = useState(storedHidden);
  const toggle = () => {
    setHidden(!hidden);
    try {
      localStorage.setItem(HIDE_KEY, hidden ? "0" : "1");
    } catch {
      /* fine without it: the choice lasts until the page closes */
    }
  };
  const label = t(hidden ? "home.exitIPShow" : "home.exitIPHide");
  return (
    <div className="flex justify-between gap-2" data-exit-ip>
      <dt className="shrink-0 text-muted">{t("home.exitIP")}</dt>
      <dd className="flex min-w-0 items-center gap-0.5">
        <span className={`min-w-0 break-all text-right ${ip ? "tabular-nums" : "text-muted"}`} data-exit-ip-value>
          {ip ? (hidden ? maskIP(ip) : ip) : t("home.exitIPUnknown")}
        </span>
        {ip && (
          <button className="btn-icon -my-1 -mr-1 h-6 w-6 shrink-0" onClick={toggle} title={label} aria-label={label} aria-pressed={hidden} data-exit-ip-toggle>
            {hidden ? <EyeOff size={13} /> : <Eye size={13} />}
          </button>
        )}
      </dd>
    </div>
  );
}

// Line: the line in use and how good it is, the services it cannot fully
// reach, and up to two faster lines to switch to with one click.
function Location({ editing }: CardProps) {
  const { status, regions, delays, refresh } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const health = useHealth();
  const nodes = useNodes();
  const subs = useSubscriptions();
  const unlock = useUnlock();
  const [open, setOpen] = useState(false);
  const [switching, setSwitching] = useState<string>();
  const trigger = useRef<HTMLButtonElement>(null);
  if (!status) return null;
  const node = currentNode(status);
  const group = mainGroup(status);
  const isAuto = group && autoMember(status) === group.selected;
  const direct = node === "DIRECT";
  const place = node && !direct ? placeOf(node, lang, regions[node]?.country, regions[node]?.city) : undefined;
  const delay = node ? delays[node] : undefined;
  const quality = qualityOf(delay?.ms, delay?.error);
  // Not said again when the headline already says the line is gone.
  const measured = health.kind !== "down" && health.kind !== "offline" && (quality === "great" || quality === "ok" || quality === "slow");
  const info = nodes?.nodes?.find((n) => n.name === node);
  const source = !info ? undefined : info.source === "profile" ? t("loc.manual") : info.source.replace(/^subscription:/, "");
  const results = node ? unlock?.results?.[node] : undefined;
  const services = (unlock?.targets ?? []).flatMap((target) => (results?.[target.id] ? [{ target, r: results[target.id] }] : []));
  const notes = serviceNotes(health.kind, services.map(({ target, r }) => ({ name: target.name, status: r.status })));
  const limited = notes.limited.join(t("home.listSep"));
  const blocked = notes.blocked.join(t("home.listSep"));
  // Switching does not help when the trouble is the link to the router.
  // Nor do lines of a used-up or expired subscription. Until both lists
  // are read, which those are is not known.
  const others = health.kind === "local" || !nodes || !subs ? [] : suggestLines(status, delays, regions, lang, (n) => !spentPlan(n, nodes.nodes, subs));
  const use = async (name: string) => {
    if (!group) return;
    setSwitching(name);
    try {
      await api.select(group.name, name);
    } catch (e) {
      toast.fail(e);
    } finally {
      setSwitching(undefined);
      refresh();
    }
  };
  const label = (node && status.nicknames?.[node]) || place?.label;

  return (
    <>
      <CardTitle icon={<MapPin size={13} />} action={t("home.change")} onAction={() => goTo("locations")}>
        {t("home.location")}
      </CardTitle>
      {direct || !place ? (
        <p className="text-[12px] text-muted">{direct ? t("home.noLineHint") : isAuto ? t("home.auto") : "—"}</p>
      ) : (
        <div className="relative">
          <button ref={trigger} className="block w-full rounded-md text-left" aria-expanded={open} aria-haspopup="dialog" onClick={() => setOpen(!open)} data-current>
            <span className="flex items-center gap-2">
              <Flag code={place.code} size={24} />
              <span className="min-w-0 flex-1 break-words text-[13px] font-semibold leading-tight">
                {isAuto ? `${t("home.auto")} · ` : ""}
                {label}
              </span>
              <ChevronDown size={12} className={`shrink-0 text-muted ${open ? "rotate-180" : ""}`} aria-hidden />
            </span>
            {measured && (
              <span className={`mt-1 flex items-baseline gap-x-2 ${quality === "slow" ? "text-warn" : ""}`} data-latency>
                <span className="text-[18px] font-semibold tabular-nums">{delay!.ms} ms</span>
                <span className="text-[12px]">{t(`home.line.${quality as "great" | "ok" | "slow"}`)}</span>
              </span>
            )}
            {limited && <span className="block text-[11px] text-warn">{t("home.svc.limitedList", { names: limited })}</span>}
            {blocked && <span className="block text-[11px] text-bad">{t("home.svc.blockedList", { names: blocked })}</span>}
          </button>
          {open && !editing && (
            <Popover label={t("home.lineDetails")} trigger={trigger} onClose={() => setOpen(false)} className="right-0 w-[250px]">
              <dl className="leading-[20px]">
                {[
                  [t("home.source"), source ?? "—"],
                  [t("home.protocol"), info?.type ?? "—"],
                  [t("home.tested"), delay?.at ? ago(delay.at, t) : "—"],
                ].map(([k, v]) => (
                  <div key={k} className="flex justify-between gap-2">
                    <dt className="text-muted">{k}</dt>
                    <dd className="min-w-0 break-words text-right">{v}</dd>
                  </div>
                ))}
                {/* Paused, no traffic leaves through the line. */}
                {status.running && status.mode !== "direct" && <ExitIP ip={regions[node!]?.ip} />}
                {services.map(({ target, r }) => (
                  <div key={target.id} className="flex justify-between gap-2">
                    <dt className="min-w-0 text-muted">{target.name}</dt>
                    <dd className={`shrink-0 ${r.status === "blocked" ? "text-bad" : r.status === "available" ? "" : "text-warn"}`}>
                      {t(SERVICE[r.status as keyof typeof SERVICE] ?? "home.svc.unknown")}
                      {r.region ? ` · ${r.region}` : ""}
                    </dd>
                  </div>
                ))}
              </dl>
            </Popover>
          )}
        </div>
      )}
      {others.length > 0 && (
        <div className="mt-auto pt-2">
          <div className="border-t border-line pt-1.5 text-[11px] text-muted">{t("home.clickToSwitch")}</div>
          {others.map((o) => (
            <button key={o.name} data-suggestion={o.name} disabled={!!switching} aria-busy={switching === o.name} className="mt-1 flex min-h-[28px] w-full items-center gap-1.5 rounded-md bg-fg/[0.04] px-1.5 text-left hover:bg-fg/[0.08] disabled:opacity-60" onClick={() => use(o.name)}>
              <Flag code={o.code} size={16} />
              <span className="min-w-0 flex-1 break-words text-[12px] leading-tight">{o.label}</span>
              {switching === o.name ? <Loader2 size={12} className="shrink-0 animate-spin" /> : <span className="shrink-0 font-mono text-[11px] tabular-nums">{o.ms} ms</span>}
            </button>
          ))}
        </div>
      )}
    </>
  );
}

export const locationCard: HomeCardDef = {
  id: "location",
  title: "homecard.location",
  summary: "homecard.location.summary",
  icon: MapPin,
  sizes: ["third", "twoThirds", "full"],
  frameClass: "px-3.5 py-3",
  Component: Location,
};
