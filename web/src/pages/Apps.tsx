import { GoneBadge } from "../components/GoneLine";
import { useEffect, useMemo, useState } from "react";
import { AppWindow, Check, ChevronDown, Layers, Search } from "lucide-react";
import { api, type AppInfo, type Temporary } from "../api";
import { useApp } from "../state";
import { useT } from "../i18n";
import { placeOf } from "../region";
import { mainGroup } from "../simple";
import { Empty, PageHeader, PageLoad, usePoll, useToast } from "../components/ui";
import { MagpieCard } from "../components/Magpie";
import { HelperStaleNote } from "../components/Enhanced";
import { Flag } from "../components/Flag";
import { DurationChoice, TempTag, temporaryFor, useTempRules, type Duration } from "../components/Duration";
import { panelClass, usePopover } from "../components/filters";
import { bestFirst, LineCheckOffer, LineCheckTags, type LineChecks } from "../components/Unlock";
import { changeText } from "../errors";
import { AppBlockButton, AppBlockNotice } from "../components/AppBlock";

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
  sub?: string; // the subscription it comes from
}

export interface RouteSeg {
  value: string;
  label: string;
  active?: (route: string) => boolean;
  disabled?: boolean;
}

// RouteControl: a row of choices (by default: follow the home page /
// fastest / one country or line / direct). The country button opens a menu
// of the person's policy groups, countries, then lines, with a search box
// that matches group, place, line and subscription names (#311); extras go
// at the top of that menu. With
// onTemporary the menu starts with how long the choice lasts (for good by
// default, or temporarily) and lists every choice that can be temporary;
// the buttons in the row are always for good.
export function RouteControl({
  route,
  countries,
  lines,
  groups = [],
  onChange,
  onTemporary,
  noTemporary = [],
  before,
  after,
  extras = [],
  hideMenu,
  wrap,
  checks,
}: {
  route: string;
  countries: Country[];
  lines: Line[];
  // The person's own policy groups (Status.route_groups): chosen as
  // group:<name>, the rule names the group itself.
  groups?: string[];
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
  // checks: which services the last checks found working through each line;
  // the lines more of them work through come first.
  checks?: LineChecks;
}) {
  const { t } = useT();
  const p = usePopover();
  const [dur, setDur] = useState<Duration>("always");
  const [q, setQ] = useState("");
  // Every opening starts at "for good", with nothing searched.
  useEffect(() => {
    if (p.open) (setDur("always"), setQ(""));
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
  // A line no subscription has now (the entry shows "Line gone"): still
  // the person's choice, named as written.
  const goneLine = route.startsWith("node:") && !line ? route.slice(5) : undefined;
  const extra = extras.find((x) => x.value === route);
  const group = route.startsWith("group:") ? route.slice(6) : undefined;
  // The search matches group names, places, line names and nicknames, and
  // subscription names, as the group editor's filter does: a plain
  // substring, any case.
  const needle = q.trim().toLowerCase();
  const has = (...xs: (string | undefined)[]) => !needle || xs.some((x) => x?.toLowerCase().includes(needle));
  const shownGroups = groups.filter((g) => has(g));
  const shownCountries = countries.filter((c) => has(c.place, c.code));
  const shownLines = bestFirst(lines.filter((l) => has(l.label, l.name, l.sub)), checks);
  const searchable = groups.length + countries.length + lines.length >= 6;
  // Longer words sit closer in a narrow window, to stay in one row.
  const long = wrap && [...head, ...tail, { label: t("apps.country") }].reduce((n, s) => n + s.label.length, 0) > 55;
  const seg = (active: boolean) =>
    `flex h-7 items-center gap-1.5 whitespace-nowrap rounded-md px-3 text-[13px] ${long ? "max-[1060px]:px-2 max-[930px]:px-1.5 max-[930px]:text-[12px]" : ""} font-medium transition-all ${active ? "bg-panel text-fg shadow-sm" : "text-muted hover:text-fg"}`;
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
  const item = "flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-start text-[13px] hover:bg-fg/[0.05] focus:bg-fg/[0.05] focus:outline-none";
  const segItems = temp ? [...head, ...tail].filter((s) => !s.disabled && !noTemporary.includes(s.value)) : [];
  const extraItems = (temp ? extras.filter((x) => !noTemporary.includes(x.value)) : extras).filter((x) => has(x.label));
  return (
    <div ref={p.wrapRef} onBlur={p.onBlur} className={`relative inline-flex rounded-lg bg-fg/[0.06] p-0.5 ${wrap ? "max-w-full flex-wrap" : "shrink-0"}`}>
      {head.map(button)}
      {!hideMenu && (
        <button
          ref={p.buttonRef}
          className={seg(isCountry || !!line || !!goneLine || !!extra || !!group)}
          onClick={p.toggle}
          aria-haspopup="menu"
          aria-expanded={p.open}
          disabled={lines.length === 0 && groups.length === 0 && extras.length === 0 && !onTemporary}
        >
          {isCountry && <Flag code={route} size={14} />}
          {line && <Flag code={line.code} size={14} />}
          {group && <Layers size={13} className="shrink-0" aria-hidden />}
          <span className="max-w-[9rem] truncate">{extra ? extra.label : group ? group : line ? line.label : goneLine ? goneLine : isCountry ? picked?.place ?? route : t("apps.country")}</span>
          <ChevronDown size={12} />
        </button>
      )}
      {tail.map(button)}
      {p.open && (
        <div
          ref={p.panelRef}
          role="menu"
          className={`${panelClass} w-72 p-1 text-start`}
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
          {searchable && (
            <label className="mb-1 flex items-center gap-2 border-b border-line/70 px-3 pb-2 pt-1.5">
              <Search size={13} className="shrink-0 text-muted" aria-hidden />
              <input
                className="min-w-0 flex-1 bg-transparent text-[13px] placeholder:text-muted/70 focus:outline-none"
                placeholder={t("apps.searchRoute")}
                aria-label={t("apps.searchRoute")}
                value={q}
                onChange={(e) => setQ(e.target.value)}
                onKeyDown={(e) => {
                  // Enter takes the only match.
                  const only = [...shownGroups.map((g) => `group:${g}`), ...shownCountries.map((c) => c.code), ...shownLines.map((l) => `node:${l.name}`)];
                  if (e.key === "Enter" && needle && only.length === 1) pick(only[0]);
                }}
              />
            </label>
          )}
          {onTemporary && <DurationChoice value={dur} onChange={setDur} />}
          {checks && <LineCheckOffer c={checks} lines={lines.map((l) => l.name)} />}
          {temp && segItems.length > 0 && <div className="px-3 pb-1 pt-2 text-[12px] text-muted">{t("dur.pick")}</div>}
          {segItems.map((s) => (
            <button key={s.value} role="menuitem" onClick={() => pick(s.value)} className={item}>
              <span dir="auto" className="flex-1 truncate">{s.label}</span>
            </button>
          ))}
          {extraItems.map((x) => (
            <button key={x.value} role="menuitem" onClick={() => pick(x.value)} className={item}>
              <span dir="auto" className="flex-1 truncate">{x.label}</span>
              {on(x.value) && <Check size={13} className="text-accent" />}
            </button>
          ))}
          {shownGroups.length > 0 && (
            <div className={`px-3 pb-1 pt-2 text-[12px] text-muted ${extraItems.length || segItems.length ? "mt-1 border-t border-line/70 pt-2.5" : ""}`}>
              {temp ? t("apps.pickGroupFor") : t("apps.pickGroup")}
            </div>
          )}
          {shownGroups.map((g) => (
            <button key={g} role="menuitem" onClick={() => pick(`group:${g}`)} className={item} title={g}>
              <Layers size={15} className="shrink-0 text-muted" aria-hidden />
              <span className="flex-1 truncate">{g}</span>
              {on(`group:${g}`) && <Check size={13} className="text-accent" />}
            </button>
          ))}
          {shownCountries.length > 0 && (
            <div className={`px-3 pb-1 pt-2 text-[12px] text-muted ${extraItems.length || segItems.length || shownGroups.length ? "mt-1 border-t border-line/70 pt-2.5" : ""}`}>
              {temp ? t("apps.pickCountryFor") : t("apps.pickCountry")}
            </div>
          )}
          {shownCountries.map((c) => (
            <button key={c.code} role="menuitem" onClick={() => pick(c.code)} className={item}>
              <Flag code={c.code} size={16} />
              <span className="flex-1 truncate">{c.place}</span>
              <span className="text-[12px] text-muted">{t("apps.nodes", { n: c.nodes })}</span>
              {on(c.code) && <Check size={13} className="text-accent" />}
            </button>
          ))}
          {shownLines.length > 0 && (
            <div className="mt-1 border-t border-line/70 px-3 pb-1 pt-2.5 text-[12px] text-muted">{temp ? t("apps.pickLineFor") : t("apps.pickLine")}</div>
          )}
          {needle && !shownGroups.length && !shownCountries.length && !shownLines.length && !extraItems.length && (
            <p className="px-3 py-2 text-[13px] text-muted">{t("apps.searchNone")}</p>
          )}
          {shownLines.map((l) => (
            <button key={l.name} role="menuitem" onClick={() => pick(`node:${l.name}`)} className={item} title={l.sub ? `${l.name} · ${l.sub}` : l.name}>
              <Flag code={l.code} size={16} />
              <span className="min-w-0 flex-1">
                <span dir="auto" className="block truncate">{l.label}</span>
                {checks && <LineCheckTags c={checks} line={l.name} />}
              </span>
              {l.sub && <span className="max-w-[7rem] shrink-0 truncate text-[11px] text-muted">{l.sub}</span>}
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
// group, each line with its subscription, and the person's own policy
// groups, for RouteControl.
export function useRouteChoices() {
  const { status, regions, delays } = useApp();
  const { lang } = useT();
  const group = mainGroup(status);
  const nodes = usePoll(api.nodes, 60000).data?.nodes;
  const subOf = useMemo(
    () => new Map((nodes ?? []).filter((n) => n.source.startsWith("subscription:")).map((n) => [n.name, n.source.slice("subscription:".length)])),
    [nodes],
  );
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
          return { name: m, label: status?.nicknames?.[m] || p.label, code: p.code, ms: delays[m]?.ms, sub: subOf.get(m) };
        }),
    [group, status, regions, delays, lang, subOf],
  );
  const groups = status?.route_groups ?? [];
  return { countries, lines, groups };
}

export default function Apps() {
  const { status, regions, refresh } = useApp();
  // In Global or Direct mode the per-app choices (rules) do not apply.
  const setAside = !!status?.running && status.mode !== "rule";
  const { t, lang } = useT();
  const toast = useToast();
  const { data, error, reload } = usePoll(api.apps, 4000);
  // Block when Linker is off (Windows): the filters' state, for the lock
  // buttons and the "was updated" notice.
  const { data: block, reload: reloadBlock } = usePoll(api.appBlock, 15000);
  const blockChanged = () => (reload(), reloadBlock(), refresh());
  const all = data?.apps ?? [];
  const [showBackground, setShowBackground] = useState(false);
  const hidden = all.filter((a) => a.background).length;
  const apps = showBackground ? all : all.filter((a) => !a.background);

  const { countries, lines, groups } = useRouteChoices();

  // Where an app without a choice of its own goes: "Everything else" on
  // the Sites page (the final rule). Usually the Home line; when it is
  // Direct or another line, "Home choice" must name the Home line itself,
  // or it would quietly send the app wherever everything else goes (#314).
  const [finalRoute, setFinalRoute] = useState<{ route: string; policy?: string }>();
  useEffect(() => {
    api.sites().then((s) => setFinalRoute(s.final), () => setFinalRoute(undefined));
  }, [status?.revision]);
  const final = finalRoute?.route;
  const finalHome = !final || final === "proxy";
  const finalLabel = (r: string) =>
    r === "direct"
      ? t("apps.direct")
      : r === "auto"
        ? t("apps.fastest")
        : r.startsWith("node:")
          ? lines.find((l) => `node:${l.name}` === r)?.label ?? r.slice(5)
          : countries.find((c) => c.code === r)?.place ?? finalRoute?.policy ?? r;

  // Temporary routes in force, shown on their rows.
  const temps = useTempRules();

  // The choice an app's row shows: with everything else not on the Home
  // line, an app without a choice shows where it really goes.
  const shown = (a: AppInfo) => (!finalHome && (a.route ?? "follow") === "follow" ? final! : a.route ?? "follow");

  const set = async (a: AppInfo, via: string) => {
    if (via === shown(a)) return;
    try {
      await api.routeApp(a.name, via);
      const c = countries.find((x) => x.code === via);
      const l = lines.find((x) => `node:${x.name}` === via);
      toast.ok(
        via.startsWith("group:")
          ? t("apps.set.group", { app: a.name, group: via.slice(6) })
          : l
          ? t("apps.set.country", { app: a.name, place: l.label })
          : c
            ? t("apps.set.country", { app: a.name, place: c.place })
            : t(`apps.set.${via as "follow" | "proxy" | "auto" | "direct"}`, { app: a.name }),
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
        <HelperStaleNote />
        {setAside && (
          // Per-app choices are rules; Global and Direct set rules aside.
          <div className="card flex flex-wrap items-center gap-x-4 gap-y-2 border-s-2 border-warn px-5 py-3.5">
            <p className="min-w-[16rem] flex-1 text-[13px] leading-relaxed">{t(`apps.modeNotice.${status!.mode as "global" | "direct"}`)}</p>
            {status!.mode === "direct" && (
              // Direct for everything but the apps given a line: Rule mode
              // with everything else direct (#314).
              <button
                className="btn-ghost shrink-0"
                onClick={() =>
                  api
                    .routeSite({ final: true, via: "direct" })
                    .then(() => api.setMode("rule"))
                    .then(() => (refresh(), reload(), toast.ok(t("apps.onlyChosenDone"))), toast.fail)
                }
              >
                {t("apps.onlyChosen")}
              </button>
            )}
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
        <AppBlockNotice block={block} onChanged={blockChanged} />
        {data?.magpie && <MagpieCard magpie={data.magpie} lines={lines} groups={groups} onChanged={reload} />}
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
                    <div dir="auto" className="truncate text-[14px] font-medium">{a.name}</div>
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
                  <GoneBadge gone={a.gone} />
                  {temps.find(`app:${a.name}`) && <TempTag rule={temps.find(`app:${a.name}`)!} onChanged={() => (reload(), temps.reload())} />}
                  <RouteControl
                    route={shown(a)}
                    countries={countries}
                    lines={lines}
                    groups={groups}
                    onChange={(v) => set(a, v)}
                    onTemporary={(v, tmp) => setTemp(a, v, tmp)}
                    noTemporary={["follow"]}
                    before={
                      finalHome
                        ? undefined
                        : [
                            { value: "proxy", label: t("apps.follow") },
                            { value: "auto", label: t("apps.fastest"), disabled: countries.length === 0 },
                          ]
                    }
                  />
                  {block?.supported &&
                    (a.self ? (
                      // Linker can't block itself; the space keeps the rows' choices in line.
                      <span className="w-8 shrink-0" aria-hidden />
                    ) : (
                      <AppBlockButton app={a} block={block} direct={a.route === "direct"} enhanced={!!status?.tun} onChanged={blockChanged} />
                    ))}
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
        <p className="px-1 text-[12px] leading-relaxed text-muted">{finalHome ? t("apps.note") : t("apps.noteFinal", { final: finalLabel(final!) })}</p>
      </div>
    </>
  );
}
