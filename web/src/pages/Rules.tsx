import { changeText } from "../errors";
import { useEffect, useRef, useState } from "react";
import { AlertCircle, ArrowRight, ChevronDown, ChevronUp, FlaskConical, GripVertical, Layers, Loader2, Lock, Pencil, Plus, Trash2, X } from "lucide-react";
import { api, type Explanation, type OverrideRule, type Rule, type RuleSource, type RuleTypes } from "../api";
import { useApp } from "../state";
import { useT, type T } from "../i18n";
import { PageHeader, PageLoad, usePoll, useToast } from "../components/ui";
import { RuleEditor } from "../components/RuleEditor";
import { TemporaryRules } from "../components/TemporaryRules";
import { Modules } from "../components/Modules";
import { RuleSets } from "../components/RuleSets";
import { EditOverride, OverrideMark } from "../components/Overrides";

// Rule types read as quiet pills; a small dot tells the families apart.
const dot: Record<string, string> = {
  MATCH: "bg-fg/40",
  "PROCESS-NAME": "bg-accent2",
  "PROCESS-PATH": "bg-accent2",
  "IN-USER": "bg-accent2",
  GEOIP: "bg-good",
  GEOSITE: "bg-good",
  "RULE-SET": "bg-good",
  "IP-CIDR": "bg-warn",
  "SRC-IP-CIDR": "bg-warn",
  AND: "bg-fg/60",
  OR: "bg-fg/60",
  NOT: "bg-fg/60",
};

function SourceTag({ source, t }: { source?: RuleSource; t: T }) {
  if (!source || source === "manual" || source === "final") return null;
  return (
    <span className="ml-2 inline-flex shrink-0 items-center rounded border border-line px-1 py-px text-[10px] font-medium leading-none text-muted" title={t(`rules.srcHint.${source}`)}>
      {t(`rules.src.${source}`)}
    </span>
  );
}

// RuleTest asks the daemon which rule a website, IP, app or port would hit.
function RuleTest({ onResult }: { onResult: (ex?: Explanation) => void }) {
  const { t } = useT();
  const [host, setHost] = useState("");
  const [app, setApp] = useState("");
  const [port, setPort] = useState("");
  const [busy, setBusy] = useState(false);
  const [ex, setEx] = useState<Explanation>();
  const [err, setErr] = useState<string>();
  const run = async () => {
    const h = host.trim().replace(/^[a-z]+:\/\//i, "").split(/[/?#]/)[0];
    if (!h) return;
    setBusy(true);
    try {
      const r = await api.explain(h, app.trim(), Number(port) || undefined);
      setEx(r);
      setErr(undefined);
      onResult(r);
    } catch (e) {
      setEx(undefined);
      setErr(e instanceof Error ? e.message : String(e));
      onResult(undefined);
    } finally {
      setBusy(false);
    }
  };
  const clear = () => {
    setEx(undefined);
    setErr(undefined);
    onResult(undefined);
  };
  return (
    <div className="card mb-4 p-3">
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          run();
        }}
      >
        <FlaskConical size={15} className="shrink-0 text-muted" aria-hidden />
        <input className="field min-w-[150px] flex-[2]" placeholder={t("rules.test.host")} value={host} onChange={(e) => setHost(e.target.value)} aria-label={t("rules.test.host")} spellCheck={false} autoCapitalize="off" />
        <input className="field min-w-[100px] flex-1" placeholder={t("rules.test.app")} value={app} onChange={(e) => setApp(e.target.value)} aria-label={t("rules.test.app")} spellCheck={false} />
        <input className="field w-[76px]" placeholder={t("rules.test.port")} inputMode="numeric" value={port} onChange={(e) => setPort(e.target.value.replace(/\D/g, "").slice(0, 5))} aria-label={t("rules.test.port")} />
        <button className="btn-ghost" type="submit" disabled={busy || !host.trim()}>
          {busy ? <Loader2 size={13} className="animate-spin" /> : null} {t("rules.test.run")}
        </button>
      </form>
      {(ex || err) && (
        <div className="mt-2.5 flex items-start gap-2 rounded-lg bg-fg/[0.03] px-3 py-2 text-[12.5px]">
          <div className="min-w-0 flex-1">
            {err ? (
              <span className="text-bad">{err}</span>
            ) : ex ? (
              <>
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-muted">
                    {ex.rule_index !== undefined
                      ? t("rules.test.hit", { n: ex.rule_index })
                      : ex.layer?.startsWith("module:")
                        ? t("rules.test.module", { name: ex.layer.slice("module:".length) })
                        : ex.layer?.startsWith("override:")
                          ? t("ovr.mark.testHit", { name: ex.layer.slice("override:".length) })
                          : ex.layer
                            ? t("rules.test.temporary")
                            : t("rules.test.mode", { mode: ex.mode })}
                  </span>
                  {ex.rule && <span className="selectable break-all font-mono text-[11.5px]">{ex.rule}</span>}
                </div>
                <div className="mt-1 flex flex-wrap items-center gap-1">
                  {(ex.chain ?? [ex.policy]).map((c, i) => (
                    <span key={i} className="inline-flex items-center gap-1">
                      {i > 0 && <ArrowRight size={11} className="text-muted" />}
                      <span className={`rounded px-1.5 py-px ${i === (ex.chain?.length ?? 1) - 1 ? "bg-accent font-medium text-bg" : "bg-fg/[0.07]"}`}>{c}</span>
                    </span>
                  ))}
                </div>
                {ex.uncertain && ex.uncertain.length > 0 && (
                  <div className="mt-1.5 text-[11.5px] text-muted">
                    {t("rules.test.uncertain")} {ex.uncertain.map((u) => `#${u.index} ${u.rule}`).join(" · ")}
                  </div>
                )}
              </>
            ) : null}
          </div>
          <button className="btn-icon -mr-1 -mt-0.5 h-6 w-6" onClick={clear} aria-label={t("rules.test.clear")}>
            <X size={12} />
          </button>
        </div>
      )}
    </div>
  );
}

export default function Rules() {
  const { refresh } = useApp();
  const toast = useToast();
  const { t } = useT();
  const { data, error, reload } = usePoll(api.rules, 10000);
  const [types, setTypes] = useState<RuleTypes>();
  const [editing, setEditing] = useState<{ rule?: Rule; index?: number }>();
  const [drag, setDrag] = useState<number>();
  const [over, setOver] = useState<number>();
  const [hit, setHit] = useState<number>();
  // An override's rule the test matched (its index in overrides).
  const [ovrHit, setOvrHit] = useState<number>();
  const [override, setOverride] = useState<string>();
  const rowRefs = useRef<Record<string, HTMLTableRowElement | null>>({});

  const rules = data?.rules ?? [];
  // Rules overrides add are shown in their place, read only: they are
  // edited in their override (Subscriptions › Overrides).
  const ovr = data?.overrides ?? [];
  const ovrBefore = (i: number) => ovr.map((r, k) => [r, k] as const).filter(([r]) => r.before === i);
  const devices = (() => {
    let n = 0;
    while (n < rules.length && rules[n].source === "device") n++;
    return n;
  })();
  const movable = rules.filter((r) => r.type !== "MATCH").length;
  // Device rules move among themselves; other rules stay below them.
  const range = (i: number): [number, number] => (i < devices ? [0, devices - 1] : [devices, movable - 1]);

  const openEditor = async (e: { rule?: Rule; index?: number }) => {
    try {
      setTypes(await api.ruleTypes());
      setEditing(e);
    } catch (err) {
      toast.fail(err);
    }
  };

  useEffect(() => {
    if (hit !== undefined) rowRefs.current[hit]?.scrollIntoView({ block: "nearest", behavior: "smooth" });
  }, [hit]);
  useEffect(() => {
    if (ovrHit !== undefined) rowRefs.current[`o${ovrHit}`]?.scrollIntoView({ block: "nearest", behavior: "smooth" });
  }, [ovrHit]);
  const onTest = (ex?: Explanation) => {
    setHit(ex?.rule_index);
    const name = ex?.layer?.startsWith("override:") ? ex.layer.slice("override:".length) : undefined;
    const k = name === undefined ? -1 : ovr.findIndex((r) => r.override === name && r.line === ex?.rule);
    setOvrHit(k >= 0 ? k : undefined);
  };

  const typePill = (r: Rule) =>
    r.error ? (
      <span className="inline-flex items-center gap-1 text-[11px] font-medium text-bad">
        <AlertCircle size={12} /> {t("rules.unreadable")}
      </span>
    ) : (
      <span className="inline-flex items-center gap-1.5 rounded-md bg-fg/[0.05] px-1.5 py-0.5 font-mono text-[10.5px] font-medium tracking-tight text-fg/75">
        <span className={`h-1.5 w-1.5 rounded-full ${dot[r.type] ?? "bg-accent"}`} />
        {r.type}
      </span>
    );

  // An override's rule: no number (the endpoints count only your rules),
  // no drag, edit or remove; Edit opens its override.
  const overrideRow = (r: OverrideRule, k: number) => (
    <tr
      key={`o${k}-${r.line}`}
      ref={(el) => (rowRefs.current[`o${k}`] = el)}
      data-override-rule={r.override}
      className={`border-b border-line/60 last:border-0 ${ovrHit === k ? "bg-accent/[0.12] shadow-[inset_3px_0_0_rgb(var(--accent))]" : "bg-fg/[0.015]"}`}
    >
      <td className="w-12 px-4 py-1.5 text-muted">
        <Layers size={11} className="text-muted/60" aria-label={t("ovr.mark.readOnly", { name: r.override })} />
      </td>
      <td className="whitespace-nowrap px-2 py-1.5">{typePill(r)}</td>
      <td className="max-w-0 px-2 py-1.5">
        <div className="flex min-w-0 items-center gap-2">
          <span className="selectable max-w-[60%] shrink-0 truncate font-mono text-[12px]" title={r.error ? `${r.line}\n${r.error}` : (r.value ?? r.line)}>
            {r.error ? r.line : (r.value ?? "")}
          </span>
          {r.no_resolve && <span className="shrink-0 text-[10px] text-muted">no-resolve</span>}
          <OverrideMark text={t("ovr.mark.from", { name: r.override })} title={t("ovr.mark.readOnly", { name: r.override })} />
        </div>
      </td>
      <td className="truncate whitespace-nowrap px-2 py-1.5 font-medium" title={r.policy}>{r.policy}</td>
      <td className="whitespace-nowrap px-2 py-1.5 text-right">
        <button
          className="rounded px-1.5 py-0.5 text-[12px] text-accent2 hover:underline"
          aria-label={t("ovr.mark.open", { name: r.override })}
          title={t("ovr.mark.open", { name: r.override })}
          onClick={() => setOverride(r.override)}
          data-override-edit
        >
          {t("ovr.mark.edit")}
        </button>
      </td>
    </tr>
  );
  const withOverrides = (r: Rule, i: number) => [...ovrBefore(i).map(([o, k]) => overrideRow(o, k)), row(r, i)];

  const move = async (from: number, to: number) => {
    const [lo, hi] = range(from);
    if (from === to || to < lo || to > hi) return;
    try {
      await api.moveRule(from, to);
      toast.ok(t("rules.moved", { n: to }));
      setHit(undefined);
      reload();
    } catch (e) {
      toast.fail(e);
    }
  };

  const remove = async (i: number) => {
    try {
      toast.ok(changeText(await api.removeRule(i), t));
      setHit(undefined);
      reload();
      refresh();
    } catch (e) {
      toast.fail(e);
    }
  };

  const row = (r: Rule, i: number) => {
    const fixed = r.type === "MATCH";
    const [lo, hi] = range(i);
    return (
      <tr
        key={`${i}-${r.line}`}
        ref={(el) => (rowRefs.current[i] = el)}
        draggable={!fixed}
        onDragStart={(e) => {
          setDrag(i);
          e.dataTransfer.effectAllowed = "move";
        }}
        onDragOver={(e) => {
          if (drag === undefined || fixed) return;
          const [dlo, dhi] = range(drag);
          if (i < dlo || i > dhi) return;
          e.preventDefault();
          setOver(i);
        }}
        onDragEnd={() => (setDrag(undefined), setOver(undefined))}
        onDrop={(e) => {
          e.preventDefault();
          if (drag !== undefined) move(drag, i);
          setDrag(undefined);
          setOver(undefined);
        }}
        onDoubleClick={() => openEditor({ rule: r, index: i })}
        data-removed-by={r.removed_by}
        className={`group border-b border-line/60 last:border-0 ${hit === i ? "bg-accent/[0.12] shadow-[inset_3px_0_0_rgb(var(--accent))]" : r.error ? "bg-bad/[0.06]" : "hover:bg-fg/[0.02]"} ${
          drag === i ? "opacity-40" : ""
        } ${over === i && drag !== i ? (drag !== undefined && drag > i ? "shadow-[inset_0_2px_0_rgb(var(--accent))]" : "shadow-[inset_0_-2px_0_rgb(var(--accent))]") : ""}`}
      >
        <td className="w-12 px-4 py-1.5 font-mono text-[11px] text-muted">
          <span className="flex items-center gap-1">
            {fixed ? <Lock size={11} className="text-muted/50" aria-label={t("rules.finalFixed")} /> : <GripVertical size={12} className="cursor-grab text-muted/40 group-hover:text-muted" aria-hidden />}
            {i}
          </span>
        </td>
        <td className={`whitespace-nowrap px-2 py-1.5 ${r.removed_by ? "opacity-50" : ""}`}>{typePill(r)}</td>
        <td className="max-w-0 px-2 py-1.5">
          <div className="flex min-w-0 items-center">
            <span className={`selectable truncate font-mono text-[12px] ${r.removed_by ? "max-w-[60%] shrink-0" : ""} ${r.removed_by ? "text-muted line-through" : ""}`} title={r.error ? `${r.line}\n${r.error}` : (r.value ?? r.line)}>
              {r.error ? r.line : fixed ? <span className="font-sans text-muted">{t("rules.everythingElse")}</span> : (r.value ?? "")}
            </span>
            {r.no_resolve && <span className="ml-1.5 shrink-0 text-[10px] text-muted">no-resolve</span>}
            <SourceTag source={r.source} t={t} />
            {r.removed_by && (
              <span className="ml-2 inline-flex min-w-[3.5rem] shrink-[4]">
                <OverrideMark text={t("ovr.mark.removed", { name: r.removed_by })} title={t("ovr.mark.open", { name: r.removed_by })} onOpen={() => setOverride(r.removed_by)} />
              </span>
            )}
          </div>
          {r.error && <div className="truncate text-[11px] text-bad">{r.error}</div>}
        </td>
        <td className={`truncate whitespace-nowrap px-2 py-1.5 font-medium ${r.removed_by ? "text-muted line-through" : ""}`} title={r.policy}>{r.policy}</td>
        <td className="whitespace-nowrap px-2 py-1.5 text-right">
          <button className="btn-icon opacity-0 focus:opacity-100 group-hover:opacity-100" aria-label={`${t("rules.editBtn")} ${i}`} title={t("rules.editBtn")} onClick={() => openEditor({ rule: r, index: i })}>
            <Pencil size={12} />
          </button>
          {!fixed && (
            <>
              <button className="btn-icon hidden opacity-0 focus:opacity-100 group-hover:opacity-100 disabled:invisible lg:inline-flex" disabled={i <= lo} aria-label={t("rules.up")} title={t("rules.up")} onClick={() => move(i, i - 1)}>
                <ChevronUp size={13} />
              </button>
              <button className="btn-icon hidden opacity-0 focus:opacity-100 group-hover:opacity-100 disabled:invisible lg:inline-flex" disabled={i >= hi} aria-label={t("rules.down")} title={t("rules.down")} onClick={() => move(i, i + 1)}>
                <ChevronDown size={13} />
              </button>
              <button className="btn-icon opacity-0 focus:opacity-100 group-hover:opacity-100" aria-label={`${t("rules.remove")} ${r.line}`} title={t("rules.remove")} onClick={() => remove(i)}>
                <Trash2 size={13} />
              </button>
            </>
          )}
        </td>
      </tr>
    );
  };

  const section = (label: string, hint: string) => (
    <tr className="border-b border-line/60 bg-fg/[0.025]">
      <td colSpan={5} className="px-4 py-1.5">
        <span className="label">{label}</span>
        <span className="ml-2 text-[11.5px] text-muted">{hint}</span>
      </td>
    </tr>
  );

  return (
    <>
      <PageHeader title={t("rules.title")} subtitle={t("rules.subtitle")}>
        <button className="btn-primary" onClick={() => openEditor({})}>
          <Plus size={14} /> {t("rules.new")}
        </button>
      </PageHeader>
      <div className="flex-1 overflow-y-auto px-10 pb-10">
        <RuleTest onResult={onTest} />
        <TemporaryRules onChanged={reload} />
        <Modules onChanged={reload} />

        {!data ? (
          <PageLoad error={error} onRetry={reload} />
        ) : (
          <div className="card overflow-hidden">
            <table className="w-full table-fixed text-[13px]">
              <colgroup>
                <col className="w-14" />
                <col className="w-[128px]" />
                <col />
                <col className="w-[96px] lg:w-[120px]" />
                <col className="w-[76px] lg:w-[132px]" />
              </colgroup>
              <thead>
                <tr className="border-b border-line text-left">
                  <th className="label px-4 py-2">#</th>
                  <th className="label px-2 py-2">{t("rules.type")}</th>
                  <th className="label px-2 py-2">{t("rules.value")}</th>
                  <th className="label px-2 py-2">{t("rules.policy")}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {devices > 0 && section(t("rules.sec.devices"), t("rules.sec.devicesHint"))}
                {rules.slice(0, devices).map((r, i) => withOverrides(r, i))}
                {devices > 0 && (rules.length > devices || ovr.some((o) => o.before >= devices)) && section(t("rules.sec.rules"), t("rules.sec.rulesHint"))}
                {rules.slice(devices).map((r, i) => withOverrides(r, i + devices))}
                {ovrBefore(rules.length).map(([o, k]) => overrideRow(o, k))}
              </tbody>
            </table>
          </div>
        )}
        <p className="mt-3 text-[12px] text-muted">{t("rules.footHint")}</p>
        <RuleSets onChanged={reload} />
      </div>
      {override && <EditOverride name={override} onClose={() => setOverride(undefined)} onSaved={() => (reload(), refresh())} />}
      {editing && types && (
        <RuleEditor
          rule={editing.rule}
          index={editing.index}
          types={types}
          onClose={() => setEditing(undefined)}
          onSaved={(summary) => {
            toast.ok(summary);
            setEditing(undefined);
            setHit(undefined);
            reload();
            refresh();
          }}
        />
      )}
    </>
  );
}
