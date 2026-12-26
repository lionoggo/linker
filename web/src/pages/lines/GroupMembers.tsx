import { Fragment } from "react";
import { ChevronDown, Loader2 } from "lucide-react";
import type { GroupState, NodeInfo } from "../../api";
import { useApp } from "../../state";
import { useT, type T } from "../../i18n";
import { CurrentTag, currentBar, currentTint, DelayCell, useStored } from "../../components/filters";
import { Flag } from "../../components/Flag";
import { MiddleCut } from "../../components/MiddleCut";
import { ServiceTags, type Unlock } from "../../components/Unlock";
import { placeOf } from "../../region";
import type { Step } from "./GroupModel";
import { MoreButton, usePaged } from "./GroupMore";

export const groupLabel = (type: string) =>
  type === "url-test" ? "group.url-test" : type === "fallback" ? "group.fallback" : type === "load-balance" ? "group.load-balance" : type === "smart" ? "group.smart" : "group.select";

// GroupTree is what the member grids need to open groups inside groups.
export type GroupTree = {
  groupByName: Map<string, GroupState>;
  nodeByName: Map<string, NodeInfo>;
  pick: (path: Step[]) => void;
  unlock?: Unlock;
};

// A member's score, said plainly: why it is down first; no percentage
// from too few results; no average time when nothing worked.
const scoreDetail = (g: GroupState, m: string, t: T) => {
  const sc = g.scores?.[m];
  if (!sc || sc.samples === 0) return t("pol.scoreDetailNone");
  const lines: string[] = [];
  if (sc.down && sc.down_reason === "failures") lines.push(t("pol.detailDownFailures", { n: sc.failures ?? 0 }));
  else if (sc.down && sc.down_reason === "check") lines.push(t("pol.detailDownCheck"));
  lines.push(t("pol.detailScore", { score: sc.score }));
  lines.push(sc.few ? t("pol.detailFew") : t("pol.detailRate", { rate: Math.round(sc.success_rate * 100) }));
  lines.push(sc.latency_ms ? t("pol.detailMs", { ms: sc.latency_ms }) : t("pol.detailNoMs"));
  lines.push(t("pol.detailResults", { n: sc.samples }));
  return lines.join("\n");
};

const scoreBadge = (g: GroupState, m: string, t: T) => {
  const sc = g.scores?.[m];
  if (!sc || sc.samples === 0) return t("pol.scoreUntested");
  if (sc.down && sc.down_reason === "failures") return t("pol.scoreDownFailures", { n: sc.failures ?? 0 });
  if (sc.down && sc.down_reason === "check") return t("pol.scoreDownCheck");
  if (sc.down) return t("pol.scoreDown");
  if (sc.few) return t("pol.scoreFew");
  return t("pol.score", { n: sc.score });
};

// MemberGrid is a group's members. A member that is a group itself opens
// in place, below its row, as deep as groups go; choosing a member there
// switches the groups above it too (GroupTree.pick), so traffic really
// takes it. listKey names what is shown, for paging.
export function MemberGrid({ g, shown, path, tree, listKey = "" }: { g: GroupState; shown: string[]; path: Step[]; tree: GroupTree; listKey?: string }) {
  const { status, delays, testing, regions } = useApp();
  const { t, lang } = useT();
  const nicks = status?.nicknames ?? {};
  // The one member group open here, remembered for each place in the tree.
  const [open, setOpen] = useStored(`linker.pol.open.${[...path.map((s) => s.g.name), g.name].join("/")}`, "");
  const paged = usePaged(shown.length, listKey);
  return (
    // dense: members after an opened one fill its row, above the panel.
    <div className="grid grid-flow-row-dense gap-2 [grid-template-columns:repeat(auto-fill,minmax(13rem,1fr))]">
      {shown.slice(0, paged.n).map((m) => {
        const n = tree.nodeByName.get(m);
        const sub = tree.groupByName.get(m);
        const isOpen = !!sub && open === m;
        // A load balancer has no one choice: each connection picks.
        const on = g.type !== "load-balance" && m === g.selected;
        const sc = g.scores?.[m];
        const here = [...path, { g, m }];
        const subNow = sub && sub.type !== "load-balance" ? sub.now || sub.selected : "";
        const code = n && placeOf(m, lang, regions[m]?.country, regions[m]?.city).code;
        const name = nicks[m] || m;
        return (
          <Fragment key={m}>
            <div className="relative min-w-0">
              <button
                data-member={m}
                aria-current={on || undefined}
                onClick={() => {
                  if (sub) setOpen(m);
                  tree.pick(here);
                }}
                disabled={g.type !== "select"}
                title={g.scores ? scoreDetail(g, m, t) : m}
                className={`relative flex h-full w-full min-w-0 items-center gap-2.5 overflow-hidden rounded-lg border py-2 pl-3 text-left transition-colors disabled:cursor-default ${sub ? "pr-10" : "pr-3"} ${
                  on ? `border-accent shadow-[0_0_0_0.5px_rgb(var(--accent))] ${currentTint}` : "border-line hover:border-fg/20 hover:bg-fg/[0.02]"
                }`}
              >
                {on && currentBar}
                {code && <Flag code={code} size={14} />}
                <div className="min-w-0 flex-1">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <MiddleCut lazy text={name} className="min-w-0 flex-1 text-[13px] font-medium" />
                    {g.scores && (
                      <span
                        className={`ml-auto shrink-0 rounded px-1.5 py-px text-[10px] font-medium tabular-nums ${
                          sc?.down ? "bg-bad/15 text-bad" : !sc || sc.samples === 0 || sc.few ? "bg-fg/5 text-muted" : "bg-accent/10 text-accent-ink"
                        }`}
                        data-score
                      >
                        {scoreBadge(g, m, t)}
                      </span>
                    )}
                  </div>
                  <div className="flex min-w-0 items-center gap-1.5 text-[11px] text-muted">
                    {on && <CurrentTag>{t("loc.current")}</CurrentTag>}
                    {subNow ? (
                      <MiddleCut lazy text={`→ ${nicks[subNow] || subNow}`} className="min-w-0 flex-1" />
                    ) : (
                      <span className="truncate">
                        {n ? `${n.type}${n.transport ? ` · ${n.transport.type}` : ""}${n.tls?.reality ? " · reality" : ""}` : sub ? t("pol.group") : t("pol.builtin")}
                      </span>
                    )}
                  </div>
                  {n && tree.unlock && <ServiceTags results={tree.unlock.data?.results?.[m]} targets={tree.unlock.data?.targets ?? []} />}
                </div>
                {testing.has(m) ? <Loader2 size={12} className="animate-spin text-muted" /> : <DelayCell d={delays[m]} className="text-[11px]" />}
              </button>
              {sub && (
                <button
                  className="btn-icon absolute right-1.5 top-1/2 -translate-y-1/2"
                  aria-expanded={isOpen}
                  aria-label={t(isOpen ? "pol.closeGroup" : "pol.openGroup", { name })}
                  title={t(isOpen ? "pol.closeGroup" : "pol.openGroup", { name })}
                  onClick={() => setOpen(isOpen ? "" : m)}
                  data-open-group={m}
                >
                  <ChevronDown size={15} className={`transition-transform ${isOpen ? "rotate-180" : ""}`} />
                </button>
              )}
            </div>
            {isOpen && (
              <div className="col-span-full rounded-lg border border-line bg-fg/[0.02] p-3" data-nested={m}>
                <p className="mb-2 truncate text-[12px] text-muted">
                  <span className="font-medium text-fg">{here.map((s) => s.m).join(" › ")}</span>
                  {" · "}
                  {t(groupLabel(sub.type))}
                  {" · "}
                  {t("pol.members", { n: sub.members.length })}
                </p>
                <MemberGrid g={sub} shown={sub.members} path={here} tree={tree} />
              </div>
            )}
          </Fragment>
        );
      })}
      <MoreButton left={paged.left} more={paged.more} />
    </div>
  );
}
