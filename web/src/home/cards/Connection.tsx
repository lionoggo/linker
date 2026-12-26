import { useState } from "react";
import { Activity, ArrowDown, ArrowUp, ChevronRight, Loader2, Power } from "lucide-react";
import { api, proxyFailure } from "../../api";
import { goTo, useApp } from "../../state";
import { useT } from "../../i18n";
import { bytes, speed } from "../../format";
import { placeOf, qualityOf } from "../../region";
import { autoMember, currentNode, mainGroup } from "../../simple";
import { useToast } from "../../components/ui";
import { reasonText } from "../../errors";
import { Spark } from "../../components/Spark";
import { Flag } from "../../components/Flag";
import { lastMode } from "../lastMode";
import { StatusChips } from "../StatusChips";
import type { CardProps, HomeCardDef } from "../types";

// Connection: on or off, through which place, how good the line is, the
// live speed and its curve. Its button turns Linker on; pausing is the
// mode card's Direct, turning off is in the menu bar.
function Connection({ size }: CardProps) {
  const { status, refresh, traffic, delays, regions } = useApp();
  const { t, lang } = useT();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  if (!status) return null;
  const on = status.running;
  const paused = on && status.mode === "direct";
  const active = on && !paused;
  const node = currentNode(status);
  const group = mainGroup(status);
  const isAuto = group && autoMember(status) === group.selected;
  // DIRECT is no line at all: say so instead of naming a place.
  const direct = node === "DIRECT";
  const place = node && !direct ? placeOf(node, lang, regions[node]?.country, regions[node]?.city) : undefined;
  // A busy port with a free one next to it: one click moves Linker there.
  const issue = status.start_issue;
  const movable = issue?.setting === "listen" || issue?.setting === "socks_listen" || issue?.setting === "http_listen";
  const freeListen = !status.running && issue?.reason === "port_in_use" && movable ? issue.free_listen : undefined;
  const useFreePort = async () => {
    if (!freeListen || !issue) return;
    setBusy(true);
    try {
      await api.patchSettings({ [issue.setting]: freeListen });
      const why = proxyFailure(await api.start(true));
      toast.ok(t("home.movedPort", { addr: freeListen }));
      if (why) toast.fail(why);
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };
  const startError = !status.running && status.last_error ? reasonText(status.last_error_code, status.last_error_args, status.last_error, t) ?? { text: status.last_error, raw: status.last_error, hint: undefined } : undefined;
  const d = node ? delays[node] : undefined;
  const q = qualityOf(d?.ms, d?.error);
  const qualityText = { great: t("q.great"), ok: t("q.ok"), slow: t("q.slow"), down: t("q.down"), unknown: t("q.unknown") }[q];
  const qualityTone = { great: "text-good", ok: "text-warn", slow: "text-bad", down: "text-bad", unknown: "text-muted" }[q];

  // The big button pauses and resumes: Linker stays on (its port keeps
  // answering, so apps set to use it keep working), and only stops using
  // locations. Turning Linker off entirely is in the menu bar.
  const toggle = async () => {
    setBusy(true);
    try {
      if (active) {
        await api.setMode("direct");
        toast.ok(t("home.pausedToast"));
      } else if (paused) {
        await api.setMode(lastMode());
        toast.ok(t("home.resumedToast"));
      } else {
        const ch = await api.start(true);
        if (status.mode === "direct") await api.setMode(lastMode());
        const proxied = !ch.warnings?.some((w) => w.startsWith("system proxy"));
        toast.ok(proxied ? t("home.onToast") : t("ov.startedNoProxy", { addr: status.listen }));
        const why = proxyFailure(ch);
        if (why) toast.fail(why);
      }
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      refresh();
    }
  };
  // A narrow card puts the speeds under the state instead of beside it.
  const narrow = size === "third";

  return (
    <>
      <div className={narrow ? "flex flex-col gap-3" : "flex items-center gap-5"}>
        <div className="min-w-0 flex-1">
          <h2 className="flex items-center gap-3 text-[22px] font-semibold tracking-tight">
            <span className="relative flex h-2.5 w-2.5 shrink-0" aria-hidden>
              {active && <span className="absolute inset-0 animate-ping rounded-full bg-good/40" />}
              <span className={`relative h-2.5 w-2.5 rounded-full ${active ? "bg-good" : paused ? "bg-warn" : "bg-fg/25"}`} />
            </span>
            {paused ? t("home.paused") : on ? t("home.connected") : t("home.notConnected")}
            {!on && (
              <button className="btn-primary h-8 px-3.5 text-[13px] font-medium tracking-normal" onClick={toggle} disabled={busy}>
                {busy ? <Loader2 size={13} className="animate-spin" /> : <Power size={13} />} {t("home.turnOn")}
              </button>
            )}
          </h2>
          <p className={`mt-0.5 flex items-center text-[13px] text-muted ${narrow || !on ? "flex-wrap gap-x-1.5" : "gap-1.5"}`}>
            {active && place && <Flag code={place.code} size={15} />}
            {(on || !startError) && (
              <span className="truncate">
                {paused
                  ? t("home.pausedBodyMode")
                  : on
                  ? direct
                    ? t("home.usingDirect")
                    : place
                    ? t("home.using", { place: isAuto ? t("home.autoPlace", { place: place.place }) : place.place })
                    : t("home.usingUnknown")
                  : t("home.tapToConnect")}
              </span>
            )}
            {active && !direct && (
              <span className={`shrink-0 font-medium ${qualityTone}`}>
                · {qualityText}
                {d?.ms ? ` ${d.ms} ms` : ""}
              </span>
            )}
            {active && (direct || q === "down") && (
              <button className="shrink-0 font-medium text-accent2 hover:underline" onClick={() => goTo("locations")}>
                · {t(direct ? "home.pickLine" : "home.switchLine")}
              </button>
            )}
            {!on && startError && (
              <span className="min-w-0 text-bad" title={startError.raw}>
                {startError.text}
                {startError.hint && !freeListen && <span className="ml-1 text-muted">{startError.hint}</span>}
              </span>
            )}
            {!on && issue?.reason === "port_in_use" && issue.holder_pid ? (
              <span className="min-w-0" data-port-holder>
                ·{" "}
                {issue.holder_linker
                  ? t("home.portHolderLinker", { pid: issue.holder_pid })
                  : t("home.portHolder", { name: issue.holder_name || "?", pid: issue.holder_pid })}
              </span>
            ) : null}
            {!on && freeListen && (
              <button className="btn-ghost ml-1 h-7 shrink-0 px-2.5 text-[12px]" disabled={busy} onClick={useFreePort}>
                {t("home.useFreePort", { port: freeListen.split(":").pop() ?? freeListen })}
              </button>
            )}
          </p>
        </div>
        <div className={`flex shrink-0 gap-6 ${narrow ? "justify-between" : ""}`}>
          {[
            { icon: <ArrowUp size={12} />, label: t("ov.upload"), v: traffic?.up_bps, total: traffic?.up_total },
            { icon: <ArrowDown size={12} />, label: t("ov.download"), v: traffic?.down_bps, total: traffic?.down_total },
          ].map((x) => (
            <div key={x.label} className={narrow ? "" : "text-right"}>
              <div className={`flex items-center gap-1 text-[11px] text-muted ${narrow ? "" : "justify-end"}`}>
                {x.icon} {x.label}
              </div>
              <div className="font-mono text-[18px] font-semibold tabular-nums">{on && traffic ? speed(x.v ?? 0) : "—"}</div>
              <div className="font-mono text-[10.5px] tabular-nums text-muted">{traffic ? bytes(x.total ?? 0) : ""}</div>
            </div>
          ))}
        </div>
      </div>
      <div className="mt-3">
        <Spark history={on ? traffic?.history ?? [] : []} height={56} id="home-spark" />
        <div className={`mt-1.5 flex justify-between gap-x-3 gap-y-1.5 text-[10.5px] text-muted ${narrow ? "flex-col" : "items-start"}`}>
          <StatusChips />
          <div className="ml-auto flex shrink-0 items-center gap-3 pt-0.5">
            {on && traffic ? <span>{t("home.conns", { n: traffic.connections })}</span> : null}
            <button className="flex items-center text-accent2 hover:underline" onClick={() => goTo("stats")}>
              {t("home.usage")} <ChevronRight size={12} />
            </button>
          </div>
        </div>
      </div>
    </>
  );
}

export const connectionCard: HomeCardDef = {
  id: "connection",
  title: "homecard.connection",
  summary: "homecard.connection.summary",
  icon: Activity,
  sizes: ["full", "twoThirds", "third"],
  frameClass: "px-5 pb-3 pt-5",
  Component: Connection,
};
