import { useEffect, useMemo, useState } from "react";
import { AppWindow, Check, ChevronDown } from "lucide-react";
import { api, type AppInfo, type Temporary } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { placeOf } from "../region";
import { mainGroup } from "../simple";
import { Empty, PageHeader, PageLoad, usePoll, useToast } from "../components/ui";
import { Flag } from "../components/Flag";
import { DurationChoice, TempTag, temporaryFor, useTempRules, type Duration } from "../components/Duration";
import { usePopover } from "../components/filters";
import { changeText } from "../errors";

function hue(s: string) {
  let h = 0;
  for (const c of s) h = (h * 31 + c.charCodeAt(0)) % 360;
  return h;
}

// AppIcon shows the app's own icon (read by Linker from the app bundle or
// .exe), or a letter tile for programs without one.
export function AppIcon({ app, size = 36 }: { app: AppInfo; size?: number }) {
  const [failed, setFailed] = useState(false);
  if (!failed)
    return (
      <img
        src={`/v1/apps/icon?path=${encodeURIComponent(app.path)}`}
        alt=""
        draggable={false}
        onError={() => setFailed(true)}
        className="shrink-0 object-contain"
        style={{ width: size, height: size }}
      />
    );
  return (
    <span
      className="flex shrink-0 items-center justify-center rounded-[28%] font-semibold text-bg"
      style={{ width: size, height: size, fontSize: size * 0.4, background: `hsl(${hue(app.name)} 12% 46%)` }}
    >
      {app.name[0]?.toUpperCase()}
    </span>
  );
}

export interface Country {
  code: string;
  place: string;
  nodes: number;
}

export interface Line {
  name: string;
  label: string; // nickname or name
  code: string;
  ms?: number;
}

export interface RouteSeg {
  value: string;
  label: string;
  active?: (route: string) => boolean;
  disabled?: boolean;
}

// RouteControl: a row of choices (by default: follow the home page /
// fastest / one country or line / direct). The country button opens a menu
// of countries, then lines; extras go at the top of that menu. With
// onTemporary the menu starts with how long the choice lasts (for good by
// default, or temporarily) and lists every choice that can be temporary;
// the buttons in the row are always for good.
export function RouteControl({
  route,
  countries,
  lines,
  onChange,
  onTemporary,
  noTemporary = [],
  before,
  after,
  extras = [],
  hideMenu,
  wrap,
}: {
  route: string;
  countries: Country[];
  lines: Line[];
  onChange: (via: string) => void;
  // onTemporary takes a choice made with a temporary duration.
  onTemporary?: (via: string, tmp: Temporary) => void;
  // Choices that cannot be temporary ("off", "follow"): left out of the
  // menu while a temporary duration is picked.
  noTemporary?: string[];
  before?: RouteSeg[];
  after?: RouteSeg[];
  extras?: { value: string; label: string }[];
  hideMenu?: boolean;
  // wrap lets the choices flow onto a second row in a narrow panel.
  wrap?: boolean;
}) {
  const { t } = useT();
  const p = usePopover();
  const [dur, setDur] = useState<Duration>("always");
  // Every opening starts at "for good".
  useEffect(() => {
    if (p.open) setDur("always");
  }, [p.open]);
  const temp = dur !== "always" && !!onTemporary;
  const head = before ?? [
    { value: "follow", label: t("apps.follow"), active: (r: string) => r === "follow" || r === "proxy" },
    { value: "auto", label: t("apps.fastest"), disabled: countries.length === 0 },
  ];
  const tail = after ?? [{ value: "direct", label: t("apps.direct") }];
  const isCountry = /^[A-Z]{2}$/.test(route);
  const picked = countries.find((c) => c.code === route);
  const line = route.startsWith("node:") ? lines.find((l) => `node:${l.name}` === route) : undefined;
  const extra = extras.find((x) => x.value === route);
  const seg = (active: boolean) =>
    `flex h-7 items-center gap-1.5 whitespace-nowrap rounded-md px-3 text-[13px] font-medium transition-all ${active ? "bg-panel text-fg shadow-sm" : "text-muted hover:text-fg"}`;
  const button = (s: RouteSeg) => (
    <button key={s.value} className={seg(s.active ? s.active(route) : route === s.value)} onClick={() => onChange(s.value)} disabled={s.disabled}>
      {s.label}
    </button>
  );
  const pick = (via: string) => {
    p.close(false);
    if (temp) onTemporary!(via, temporaryFor(dur));
    else onChange(via);
  };
  // With a temporary duration a choice that is already in force is still
  // a change (it becomes temporary), so no check marks then.
  const on = (via: string) => !temp && route === via;
  const item = "flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-left text-[13px] hover:bg-fg/[0.05] focus:bg-fg/[0.05] focus:outline-none";
  const segItems = temp ? [...head, ...tail].filter((s) => !s.disabled && !noTemporary.includes(s.value)) : [];
  const extraItems = temp ? extras.filter((x) => !noTemporary.includes(x.value)) : extras;
  return (
    <div ref={p.wrapRef} onBlur={p.onBlur} className={`relative inline-flex rounded-lg bg-fg/[0.06] p-0.5 ${wrap ? "max-w-full flex-wrap" : "shrink-0"}`}>
      {head.map(button)}
      {!hideMenu && (
        <button
          ref={p.buttonRef}
          className={seg(isCountry || !!line || !!extra)}
          onClick={p.toggle}
          aria-haspopup="menu"
          aria-expanded={p.open}
          disabled={lines.length === 0 && extras.length === 0 && !onTemporary}
        >
          {isCountry && <Flag code={route} size={14} />}
          {line && <Flag code={line.code} size={14} />}
          <span className="max-w-[9rem] truncate">{extra ? extra.label : line ? line.label : isCountry ? picked?.place ?? route : t("apps.country")}</span>
          <ChevronDown size={12} />
        </button>
      )}
      {tail.map(button)}
      {p.open && (
        <div
          ref={p.panelRef}
          role="menu"
          className="card fixed z-40 w-72 overflow-y-auto p-1 text-left shadow-lg"
          style={p.pos}
          onKeyDown={(e) => {
            p.onKeyDown(e);
            if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
            e.preventDefault();
            const items = [...(p.panelRef.current?.querySelectorAll<HTMLElement>("[role=menuitem]") ?? [])];
            const i = items.indexOf(document.activeElement as HTMLElement);
            items[(i + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length]?.focus();
          }}
        >
          {onTemporary && <DurationChoice value={dur} onChange={setDur} />}
          {temp && segItems.length > 0 && <div className="px-3 pb-1 pt-2 text-[12px] text-muted">{t("dur.pick")}</div>}
          {segItems.map((s) => (
            <button key={s.value} role="menuitem" onClick={() => pick(s.value)} className={item}>
              <span className="flex-1 truncate">{s.label}</span>
            </button>
          ))}
          {extraItems.map((x) => (
            <button key={x.value} role="menuitem" onClick={() => pick(x.value)} className={item}>
              <span className="flex-1 truncate">{x.label}</span>
              {on(x.value) && <Check size={13} className="text-accent" />}
            </button>
          ))}
          {countries.length > 0 && (
            <div className={`px-3 pb-1 pt-2 text-[12px] text-muted ${extraItems.length || segItems.length ? "mt-1 border-t border-line/70 pt-2.5" : ""}`}>
              {temp ? t("apps.pickCountryFor") : t("apps.pickCountry")}
            </div>
          )}
          {countries.map((c) => (
            <button key={c.code} role="menuitem" onClick={() => pick(c.code)} className={item}>
              <Flag code={c.code} size={16} />
              <span className="flex-1 truncate">{c.place}</span>
              <span className="text-[12px] text-muted">{t("apps.nodes", { n: c.nodes })}</span>
              {on(c.code) && <Check size={13} className="text-accent" />}
            </button>
          ))}
          {lines.length > 0 && (
            <div className="mt-1 border-t border-line/70 px-3 pb-1 pt-2.5 text-[12px] text-muted">{temp ? t("apps.pickLineFor") : t("apps.pickLine")}</div>
          )}
          {lines.map((l) => (
            <button key={l.name} role="menuitem" onClick={() => pick(`node:${l.name}`)} className={item} title={l.name}>
              <Flag code={l.code} size={16} />
              <span className="flex-1 truncate">{l.label}</span>
              {l.ms ? <span className="text-[12px] tabular-nums text-muted">{l.ms} ms</span> : null}
              {on(`node:${l.name}`) && <Check size={13} className="text-accent" />}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

// useRouteChoices: the countries (measured exit) and lines of the main
// group, for RouteControl.
export function useRouteChoices() {
  const { status, regions, delays } = useApp();
  const { lang } = useT();
  const group = mainGroup(status);
  const countries = useMemo(() => {
    const n = new Map<string, number>();
    for (const m of group?.members ?? []) {
      const c = regions[m]?.country?.toUpperCase();
      if (c) n.set(c, (n.get(c) ?? 0) + 1);
    }
    return [...n.entries()]
      .map(([code, nodes]) => ({ code, nodes, place: placeOf(code, lang, code).place }))
      .sort((a, b) => b.nodes - a.nodes);
  }, [group, regions, lang]);
  const lines = useMemo(
    () =>
      (group?.members ?? [])
        .filter((m) => m !== "DIRECT" && m !== "REJECT" && !status?.groups?.some((g) => g.name === m))
        .map((m) => {
          const p = placeOf(m, lang, regions[m]?.country, regions[m]?.city);
          return { name: m, label: status?.nicknames?.[m] || p.label, code: p.code, ms: delays[m]?.ms };
        }),
    [group, status, regions, delays, lang],
  );
  return { countries, lines };
}

export default function Apps() {
  const { status, regions, refresh } = useApp();
  // In Global or Direct mode the per-app choices (rules) do not apply.
  const setAside = !!status?.running && status.mode !== "rule";
  const { t, lang } = useT();
  const toast = useToast();
  const { data, error, reload } = usePoll(api.apps, 4000);
  const all = data?.apps ?? [];
  const [showBackground, setShowBackground] = useState(false);
  const hidden = all.filter((a) => a.background).length;
  const apps = showBackground ? all : all.filter((a) => !a.background);

  const { countries, lines } = useRouteChoices();

  // Temporary routes in force, shown on their rows.
  const temps = useTempRules();

  const set = async (a: AppInfo, via: string) => {
    if (via === a.route) return;
    try {
      await api.routeApp(a.name, via);
      const c = countries.find((x) => x.code === via);
      const l = lines.find((x) => `node:${x.name}` === via);
      toast.ok(
        l
          ? t("apps.set.country", { app: a.name, place: l.label })
          : c
            ? t("apps.set.country", { app: a.name, place: c.place })
            : t(`apps.set.${via as "follow" | "auto" | "direct"}`, { app: a.name }),
      );
      reload();
      temps.reload();
    } catch (e) {
      toast.fail(e);
    }
  };
  // A temporary route (chosen in the route menu) says when it ends.
  const setTemp = async (a: AppInfo, via: string, tmp: Temporary) => {
    try {
      toast.ok(changeText(await api.routeApp(a.name, via, tmp), t));
      reload();
      temps.reload();
    } catch (e) {
      toast.fail(e);
    }
  };

  return (
    <>
      <PageHeader title={t("apps.title")} subtitle={t("apps.subtitle")} />
      <div className="flex-1 space-y-4 overflow-y-auto px-10 pb-10">
        {setAside && (
          // Per-app choices are rules; Global and Direct set rules aside.
          <div className="card flex items-center gap-4 border-l-2 border-warn px-5 py-3.5">
            <p className="flex-1 text-[13px] leading-relaxed">{t(`apps.modeNotice.${status!.mode as "global" | "direct"}`)}</p>
            <button
              className="btn-ghost shrink-0"
              onClick={() =>
                api.setMode("rule").then(
                  () => (refresh(), toast.ok(t("apps.backToRuleDone"))),
                  toast.fail,
                )
              }
            >
              {t("apps.backToRule")}
            </button>
          </div>
        )}
        {!data ? (
          <PageLoad error={error} onRetry={reload} />
        ) : apps.length === 0 && hidden === 0 ? (
          <Empty icon={<AppWindow size={28} />} title={t("apps.empty")}>
            {status?.running ? t("apps.emptyOn") : t("apps.emptyOff")}
          </Empty>
        ) : apps.length > 0 ? (
          <div className={`card divide-y divide-line/70 transition-opacity ${setAside ? "opacity-55" : ""}`}>
            {apps.map((a) => {
              const p = a.via && a.via !== "DIRECT" ? placeOf(a.via, lang, regions[a.via]?.country, regions[a.via]?.city) : undefined;
              const via = a.via ? (p ? p.place : t("apps.viaDirect")) : "";
              return (
                <div key={a.path} className="flex items-center gap-4 px-5 py-3.5">
                  <AppIcon key={a.path} app={a} />
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-[14px] font-medium">{a.name}</div>
                    {a.routes?.length ? (
                      // Where its open connections go now, by route: one app often
                      // talks to its server through a line and to a mainland
                      // service directly.
                      <div className="flex items-center gap-1.5 truncate text-[12px] text-muted">
                        {t("apps.now")}
                        {a.routes.map((r, i) => {
                          const hosts = r.hosts ?? [];
                          const rp = r.via !== "DIRECT" ? placeOf(r.via, lang, regions[r.via]?.country, regions[r.via]?.city) : undefined;
                          return (
                            <span key={r.via} className="flex shrink-0 items-center gap-1" title={hosts.join(", ")}>
                              {i > 0 && <span className="text-fg/25">·</span>}
                              {rp && <Flag code={rp.code} size={13} />}
                              {rp ? rp.place : t("apps.viaDirect")}
                              <span className="tabular-nums text-fg/40">{r.count}</span>
                              {!rp && hosts[0] && <span className="text-fg/40">({hosts[0]})</span>}
                            </span>
                          );
                        })}
                      </div>
                    ) : (
                      <div className="flex items-center gap-1 truncate text-[12px] text-muted">
                        {via && t("apps.now")}
                        {p && <Flag code={p.code} size={13} />}
                        {via && ` ${via}`}
                        {a.last_host && ` · ${a.last_host}`}
                      </div>
                    )}
                  </div>
                  {temps.find(`app:${a.name}`) && <TempTag rule={temps.find(`app:${a.name}`)!} onChanged={() => (reload(), temps.reload())} />}
                  <RouteControl
                    route={a.route ?? "follow"}
                    countries={countries}
                    lines={lines}
                    onChange={(v) => set(a, v)}
                    onTemporary={(v, tmp) => setTemp(a, v, tmp)}
                    noTemporary={["follow"]}
                  />
                </div>
              );
            })}
          </div>
        ) : null}
        {hidden > 0 && (
          <button className="px-1 text-[13px] text-accent2 hover:underline" onClick={() => setShowBackground((v) => !v)}>
            {showBackground ? t("apps.hideBackground") : t("apps.showBackground", { n: hidden })}
          </button>
        )}
        <p className="px-1 text-[12px] leading-relaxed text-muted">{t("apps.note")}</p>
      </div>
    </>
  );
}
