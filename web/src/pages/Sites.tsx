import { GoneBadge } from "../components/GoneLine";
import { RouteCheckCard } from "../components/RouteCheck";
import { TempTag, useTempRules } from "../components/Duration";
import { useState, type ReactNode } from "react";
import {
  Apple,
  Ban,
  Code2,
  Film,
  Gamepad2,
  Globe2,
  Landmark,
  LayoutGrid,
  ListPlus,
  Loader2,
  MessageCircle,
  RefreshCw,
  Search,
  Send,
  Sparkles,
  Trash2,
} from "lucide-react";
import { api, type Change, type SiteRoute, type Temporary } from "../api";
import { changeText } from "../errors";
import { useApp } from "../state";
import { useT } from "../i18n";
import { ago, PageHeader, PageLoad, usePoll, useToast } from "../components/ui";
import { checksFor, useUnlock, type LineChecks } from "../components/Unlock";
import { RouteControl, useRouteChoices, type RouteSeg } from "./Apps";

const icons: Record<string, ReactNode> = {
  ai: <Sparkles size={17} />,
  google: <Search size={17} />,
  streaming: <Film size={17} />,
  social: <MessageCircle size={17} />,
  telegram: <Send size={17} />,
  github: <Code2 size={17} />,
  microsoft: <LayoutGrid size={17} />,
  apple: <Apple size={17} />,
  games: <Gamepad2 size={17} />,
  ads: <Ban size={17} />,
  cn: <Landmark size={17} />,
  ru: <Landmark size={17} />,
  ir: <Landmark size={17} />,
};

function Tile({ children }: { children: ReactNode }) {
  return <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-[28%] bg-fg/[0.06] text-fg/70">{children}</span>;
}

function Section({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="space-y-2">
      <div className="px-1">
        <h2 className="text-[13px] font-semibold">{title}</h2>
        {hint && <p className="text-[12px] leading-relaxed text-muted">{hint}</p>}
      </div>
      {children}
    </section>
  );
}

// CHANGE as run's ok message: show the change's own summary.
const CHANGE = "\u0000change";

export default function Sites() {
  const { status, refresh } = useApp();
  const { t } = useT();
  const toast = useToast();
  const { data, error, reload } = usePoll(api.sites, 8000);
  const { countries, lines, groups } = useRouteChoices();
  const [domain, setDomain] = useState("");
  const [listURL, setListURL] = useState("");
  const [busy, setBusy] = useState<string>();
  // The AI tools row's menu shows which lines work with the AI services.
  const unl = useUnlock(!!status?.features?.unlock, !!status?.running);
  const aiChecks = checksFor(unl, "ai", !!status?.running);
  // Like per-app choices, these are rules: Global and Direct set them aside.
  const setAside = !!status?.running && status.mode !== "rule";

  // ok is the message on success; CHANGE shows the change's own summary
  // (a temporary route's says when it ends).
  const run = async (key: string, f: () => Promise<{ summary?: string } | unknown>, ok?: string) => {
    setBusy(key);
    try {
      const r = await f();
      if (ok === CHANGE) toast.ok(changeText(r as Change, t));
      else if (ok) toast.ok(ok);
      reload();
      refresh();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(undefined);
    }
  };

  // Temporary routes in force, shown on their rows.
  const temps = useTempRules();
  const runTemp = (key: string, f: () => Promise<unknown>) => run(key, async () => {
    const r = await f();
    temps.reload();
    return r;
  }, CHANGE);
  const tempTag = (subject: string) => {
    const r = temps.find(subject);
    return r && <TempTag rule={r} onChanged={() => (reload(), temps.reload())} />;
  };

  const routeLabel = (via: string) => {
    if (via === "off") return t("sites.r.off");
    if (via === "proxy") return t("apps.follow");
    if (via === "auto") return t("apps.fastest");
    if (via === "direct") return t("apps.direct");
    if (via === "reject") return t("sites.r.reject");
    if (via.startsWith("node:")) return lines.find((l) => `node:${l.name}` === via)?.label ?? via.slice(5);
    if (via.startsWith("group:")) return via.slice(6);
    return countries.find((c) => c.code === via)?.place ?? via;
  };

  const seg = (value: string, label: string): RouteSeg => ({ value, label });
  const proxySegs = [seg("proxy", t("apps.follow")), { ...seg("auto", t("apps.fastest")), disabled: countries.length === 0 }];
  const offSeg = seg("off", t("sites.r.off"));
  const rejectExtra = [{ value: "reject", label: t("sites.r.rejectLong") }];

  const control = (r: SiteRoute, set: (via: string) => void, kind: "category" | "site" | "list" | "final" | "ads", setTemp?: (via: string, tmp: Temporary) => void, checks?: LineChecks) => {
    const change = (via: string) => via !== r.route && set(via);
    if (kind === "ads")
      return (
        <RouteControl
          wrap
          route={r.route}
          countries={[]}
          lines={[]}
          onChange={change}
          before={[seg("off", t("sites.r.allow")), seg("reject", t("sites.r.reject"))]}
          after={[]}
          extras={[]}
          hideMenu
        />
      );
    return (
      <RouteControl
        wrap
        route={r.route}
        countries={countries}
        lines={lines}
        groups={groups}
        onChange={change}
        onTemporary={setTemp}
        noTemporary={["off"]}
        before={kind === "final" || kind === "site" ? proxySegs : [offSeg, ...proxySegs]}
        after={[seg("direct", t("apps.direct"))]}
        extras={kind === "final" ? [] : rejectExtra}
        checks={checks}
      />
    );
  };

  const custom = (r: SiteRoute) => (
    <>
      {r.overridden_by && (
        <span className="me-1.5 rounded bg-accent/15 px-1.5 py-px text-[11px] text-accent-ink" title={t("sites.byModuleHint")}>
          {t("sites.byModule", { name: r.overridden_by })}
        </span>
      )}
      {r.route === "custom" && <span className="me-1.5 rounded bg-warn/15 px-1.5 py-px text-[11px] text-warn">{t("sites.custom")}</span>}
      <GoneBadge gone={r.gone} className="me-1.5" />
    </>
  );

  const addSite = () => {
    const d = domain.trim();
    if (!d) return;
    run("site", () => api.routeSite({ domain: d, via: "proxy" }), t("sites.siteAdded", { site: d }));
    setDomain("");
  };
  const addList = () => {
    const u = listURL.trim();
    if (!u) return;
    run(
      "list",
      async () => {
        await api.addRuleList(u);
        setListURL("");
      },
      t("sites.listAdded"),
    );
  };

  const cats = data?.categories ?? [];
  return (
    <>
      <PageHeader title={t("sites.title")} subtitle={t("sites.subtitle")} />
      <div className="flex-1 space-y-7 overflow-y-auto px-10 pb-10">
        {setAside && (
          <div className="card flex items-center gap-4 border-s-2 border-warn px-5 py-3.5">
            <p className="flex-1 text-[13px] leading-relaxed">{t(`sites.modeNotice.${status!.mode as "global" | "direct"}`)}</p>
            <button className="btn-ghost shrink-0" onClick={() => api.setMode("rule").then(() => (refresh(), toast.ok(t("apps.backToRuleDone"))), toast.fail)}>
              {t("apps.backToRule")}
            </button>
          </div>
        )}
        {!data && <PageLoad error={error} onRetry={reload} />}
        <div className={`space-y-7 transition-opacity ${setAside ? "opacity-55" : ""} ${data ? "" : "hidden"}`}>
          <Section title={t("sites.categories")} hint={t("sites.categoriesHint")}>
            <div className="card divide-y divide-line/70">
              {cats.map((c) => (
                <div key={c.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3">
                  <Tile>{icons[c.id] ?? <Globe2 size={17} />}</Tile>
                  {/* At least ~10rem for the name: in a narrow window the choices wrap below it. */}
                  <div className="min-w-[10rem] flex-1">
                    <div className="flex min-w-0 items-center text-[14px] font-medium">
                      <span className="truncate">{t(`sites.cat.${c.id}` as "sites.cat.ai")}</span>
                    </div>
                    <div className="truncate text-[12px] text-muted">
                      {custom(c)}
                      {t(`sites.catEx.${c.id}` as "sites.catEx.ai")}
                    </div>
                  </div>
                  {tempTag(`category:${c.id}`)}
                  {control(
                    c,
                    (via) =>
                      run(
                        c.id,
                        () => api.routeSite({ category: c.id, via }),
                        t("sites.set", {
                          what: t(`sites.cat.${c.id}` as "sites.cat.ai"),
                          how: routeLabel(via),
                        }),
                      ),
                    c.id === "ads" ? "ads" : "category",
                    (via, tmp) => runTemp(c.id, () => api.routeSite({ category: c.id, via, ...tmp })),
                    c.id === "ai" ? aiChecks : undefined,
                  )}
                </div>
              ))}
              {data && (
                <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3">
                  <Tile>
                    <Globe2 size={17} />
                  </Tile>
                  <div className="min-w-[10rem] flex-1">
                    <div className="flex min-w-0 items-center text-[14px] font-medium">
                      <span className="truncate">{t("sites.final")}</span>
                    </div>
                    <div className="truncate text-[12px] text-muted">
                      {custom(data.final)}
                      {t("sites.finalHint")}
                    </div>
                  </div>
                  {control(
                    data.final,
                    (via) =>
                      run(
                        "final",
                        () => api.routeSite({ final: true, via }),
                        t("sites.set", {
                          what: t("sites.final"),
                          how: routeLabel(via),
                        }),
                      ),
                    "final",
                  )}
                </div>
              )}
            </div>
          </Section>

          <Section title={t("sites.mine")} hint={t("sites.mineHint")}>
            <div className="card divide-y divide-line/70">
              <form
                className="flex items-center gap-3 px-5 py-3"
                onSubmit={(e) => {
                  e.preventDefault();
                  addSite();
                }}
              >
                <input
                  className="field flex-1"
                  value={domain}
                  onChange={(e) => setDomain(e.target.value)}
                  placeholder={t("sites.sitePlaceholder")}
                  spellCheck={false}
                />
                <button className="btn-primary" disabled={!domain.trim() || busy === "site"}>
                  {t("sites.addSite")}
                </button>
              </form>
              {(data?.sites ?? []).map((s, i) => (
                <div key={`${s.domain}:${i}`} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3">
                  <Tile>
                    <span className="text-[14px] font-semibold">{s.domain[0]?.toUpperCase()}</span>
                  </Tile>
                  <div className="min-w-[10rem] flex-1">
                    <div className="flex min-w-0 items-center text-[14px] font-medium">
                      <span dir="auto" className="truncate">{s.domain}</span>
                    </div>
                    <div className="truncate text-[12px] text-muted">
                      {custom(s)}
                      {s.exact ? t("sites.exact") : t("sites.withSub")}
                    </div>
                  </div>
                  {tempTag(`site:${s.domain}`)}
                  {control(
                    s,
                    (via) =>
                      run(
                        s.domain,
                        () => api.routeSite({ domain: s.domain, exact: s.exact, via }),
                        t("sites.set", {
                          what: s.domain,
                          how: routeLabel(via),
                        }),
                      ),
                    "site",
                    (via, tmp) => runTemp(s.domain, () => api.routeSite({ domain: s.domain, exact: s.exact, via, ...tmp })),
                  )}
                  <button
                    className="btn-icon"
                    aria-label={t("sites.remove", { what: s.domain })}
                    title={t("sites.remove", { what: s.domain })}
                    onClick={() =>
                      run(
                        s.domain,
                        () =>
                          api.routeSite({
                            domain: s.domain,
                            exact: s.exact,
                            via: "off",
                          }),
                        t("sites.removed", { what: s.domain }),
                      )
                    }
                  >
                    <Trash2 size={15} />
                  </button>
                </div>
              ))}
            </div>
          </Section>

          <Section title={t("sites.lists")} hint={t("sites.listsHint")}>
            <div className="card divide-y divide-line/70">
              <form
                className="flex items-center gap-3 px-5 py-3"
                onSubmit={(e) => {
                  e.preventDefault();
                  addList();
                }}
              >
                <input
                  className="field flex-1"
                  value={listURL}
                  onChange={(e) => setListURL(e.target.value)}
                  placeholder={t("sites.listPlaceholder")}
                  spellCheck={false}
                />
                <button className="btn-ghost flex items-center gap-1.5" disabled={!listURL.trim() || busy === "list"}>
                  {busy === "list" ? <Loader2 size={14} className="animate-spin" /> : <ListPlus size={14} />}
                  {t("sites.addList")}
                </button>
              </form>
              {(data?.lists ?? []).map((l) => (
                <div key={l.name} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3">
                  <Tile>
                    <ListPlus size={17} />
                  </Tile>
                  <div className="min-w-[10rem] flex-1">
                    <div className="flex min-w-0 items-center text-[14px] font-medium" title={l.url}>
                      <span dir="auto" className="truncate">{l.name}</span>
                    </div>
                    <div className={`truncate text-[12px] ${l.error ? "text-bad" : "text-muted"}`} title={l.url}>
                      {custom(l)}
                      {l.error
                        ? t("sites.listError", { error: l.error })
                        : l.updated_at
                          ? t("sites.listInfo", {
                              n: l.rules && l.rules > 0 ? l.rules : "—",
                              when: ago(l.updated_at, t),
                            })
                          : t("sites.listPending")}
                    </div>
                  </div>
                  {tempTag(`list:${l.name}`)}
                  {control(
                    l,
                    (via) => run(l.name, () => api.routeSite({ list: l.name, via }), t("sites.set", { what: l.name, how: routeLabel(via) })),
                    "list",
                    (via, tmp) => runTemp(l.name, () => api.routeSite({ list: l.name, via, ...tmp })),
                  )}
                  <button
                    className="btn-icon"
                    aria-label={t("sites.updateList", { what: l.name })}
                    title={t("sites.updateList", { what: l.name })}
                    disabled={busy === "u:" + l.name}
                    onClick={() =>
                      run(
                        "u:" + l.name,
                        async () => {
                          const [r] = await api.updateRuleLists([l.name]);
                          if (r?.error) throw new Error(r.error);
                        },
                        t("sites.listUpdated", { what: l.name }),
                      )
                    }
                  >
                    <RefreshCw size={15} className={busy === "u:" + l.name ? "animate-spin" : ""} />
                  </button>
                  <button
                    className="btn-icon"
                    aria-label={t("sites.remove", { what: l.name })}
                    title={t("sites.remove", { what: l.name })}
                    onClick={() => run(l.name, () => api.removeRuleList(l.name), t("sites.removed", { what: l.name }))}
                  >
                    <Trash2 size={15} />
                  </button>
                </div>
              ))}
            </div>
          </Section>
          <p className="px-1 text-[12px] leading-relaxed text-muted">{t("sites.note")}</p>
        </div>
        {data && (
          <Section title={t("rcheck.section")}>
            <RouteCheckCard running={!!status?.running} direct={data.categories.filter((c) => c.route === "direct").map((c) => c.id).join()} />
          </Section>
        )}
      </div>
    </>
  );
}
