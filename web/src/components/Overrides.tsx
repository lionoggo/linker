import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { AlertTriangle, ArrowDown, ArrowRight, ArrowUp, Layers, Loader2, Pencil, Plus, ShieldAlert, Trash2, X } from "lucide-react";
import {
  api,
  LinkerError,
  type Change,
  type CVRKind,
  type GroupDef,
  type MemberOps,
  type NodeInfo,
  type NodePatch,
  type Override,
  type OverrideCVRResult,
  type OverrideChange,
  type OverrideDiff,
  type OverrideInfo,
  type OverrideWarning,
  type ProxyEntry,
  type Rule,
  type RuleTypes,
} from "../api";
import { changeText } from "../errors";
import { dateLocale, useT, type Key, type T } from "../i18n";
import { useApp } from "../state";
import { toYAML } from "../yaml";
import { RuleForm, type RuleCheck } from "./RuleEditor";
import { Modal, Segmented, Switch, useToast } from "./ui";

// Overrides (docs/profile.md, "Overrides"): the person's own changes to a
// subscription's lines, or to every subscription's, kept apart so they
// survive updates and imports. The Subscriptions page lists them by scope;
// the editor changes one, always previewing the daemon's diff first.

export const SCOPE_ALL = "all";
export const subScope = (name: string) => `subscription:${name}`;

const on = (o: Override) => o.enabled !== false;

// OverridesLink is what a scope shows on the Subscriptions page: a quiet
// "Overrides" link while it has none, else how many (and how many off),
// with a mark when one has warnings.
export function OverridesLink({ items, label, onOpen }: { items: OverrideInfo[]; label: string; onOpen: () => void }) {
  const { t } = useT();
  const off = items.filter((o) => !on(o)).length;
  const warned = items.some((o) => o.warnings?.length);
  if (!items.length)
    return (
      <button type="button" className="text-[12px] text-muted hover:text-fg hover:underline" onClick={onOpen} data-overrides-link>
        {label}
      </button>
    );
  return (
    <button type="button" className="inline-flex min-w-0 items-center gap-1.5 text-[12px] text-accent2 hover:underline" onClick={onOpen} data-overrides-link>
      <span className="truncate">{off ? t("ovr.countOff", { n: items.length, off }) : t("ovr.count", { n: items.length })}</span>
      {warned && <AlertTriangle size={12} className="shrink-0 text-warn" aria-label={t("ovr.hasWarnings")} />}
    </button>
  );
}

// ---- Undo: the recovery point a change saved ----

// useUndoToast says what a change did, with an Undo that restores the
// recovery point the change saved first (backup_id in the change; Settings ›
// Backup & restore keeps them all), named by its time so the person knows
// what Undo goes back to. words replace the hint and what is said when the
// point cannot be restored now.
export function useUndoToast(after: () => void, words?: { hint: string; failed: string }) {
  const { t, lang } = useT();
  const toast = useToast();
  const { refresh } = useApp();
  return async (ch: Change) => {
    const text = changeText(ch, t);
    const point = ch.backup_id && ch.backup_at ? { id: ch.backup_id, created_at: ch.backup_at } : undefined;
    if (!point) {
      toast.ok(text);
      return;
    }
    const time = new Date(point.created_at).toLocaleTimeString(dateLocale(lang));
    const id = point.id;
    toast.ok(text, {
      hint: words?.hint ?? t("ovr.undoHint", { time, change: text }),
      action: {
        label: t("ovr.undo"),
        run: async () => {
          try {
            // Only while nothing changed since: an Undo of this change must
            // not also undo later ones (Backup & restore shows those).
            const pv = await api.previewRestore({ backup_id: id, expect_revision: ch.revision });
            if (!pv.can_apply) throw new Error(words?.failed ?? (pv.issues.join("; ") || t("ovr.undoFailed")));
            await api.restoreBackup(pv.preview_id);
            toast.ok(t("ovr.undone", { time }));
          } catch (e) {
            toast.fail(e instanceof LinkerError && e.body.error === "conflict" ? new Error(t("ovr.undoChanged")) : e);
          } finally {
            refresh();
            after();
          }
        },
      },
    });
  };
}

// ---- Diff ----

const warnTone = (code: string) => (code === "override.insecure" || code === "override.via_plaintext" ? "text-bad" : "text-warn");

function warnLabel(w: OverrideWarning, t: T): string {
  const key = `ovr.warn.${w.code.replace(/^override\./, "")}` as Key;
  const s = t(key, { node: w.node ?? "" });
  return s === key ? w.code : s;
}

export function WarningLine({ w }: { w: OverrideWarning }) {
  const { t } = useT();
  return (
    <li className={`flex items-start gap-1.5 ${warnTone(w.code)}`} data-warning={w.code}>
      {w.code === "override.insecure" || w.code === "override.via_plaintext" ? <ShieldAlert size={12} className="mt-0.5 shrink-0" /> : <AlertTriangle size={12} className="mt-0.5 shrink-0" />}
      <span className="min-w-0 break-words">
        {warnLabel(w, t)}
        {w.node && w.code !== "override.insecure" ? ` (${w.node})` : ""}
        <span className="ms-1 font-mono text-[11px] text-muted">{w.text}</span>
      </span>
    </li>
  );
}

function DiffSection({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="space-y-1">
      <div className="label">{title}</div>
      <ul className="space-y-0.5 text-[12px]">{children}</ul>
    </div>
  );
}

const Mono = ({ children, className = "" }: { children: ReactNode; className?: string }) => <span className={`selectable break-all font-mono text-[11.5px] ${className}`}>{children}</span>;

// securityChange: the change turns certificate checks off or sends
// credentials unencrypted through another node.
function securityChange(d: OverrideDiff): boolean {
  return !!d.insecure?.length || !!d.warnings?.some((w) => w.code === "override.via_plaintext");
}

// OverrideDiffView shows what a change does: security changes first (red),
// then nodes, groups and rules, then warnings.
export function OverrideDiffView({ diff, skipped }: { diff: OverrideDiff; skipped?: { item: string; reason: string }[] }) {
  const { t } = useT();
  const n = diff.nodes ?? {};
  const g = diff.groups ?? {};
  const r = diff.rules ?? {};
  const warnings = diff.warnings ?? [];
  const security = warnings.filter((w) => w.code === "override.via_plaintext");
  const other = warnings.filter((w) => w.code !== "override.via_plaintext" && w.code !== "override.insecure");
  const nothing =
    !n.added?.length && !n.removed?.length && !n.changed?.length && !g.added?.length && !g.removed?.length && !g.members?.length && !r.added?.length && !r.removed?.length && !r.moved?.length;
  return (
    <div className="space-y-3" data-diff>
      {(!!diff.insecure?.length || security.length > 0) && (
        <div className="rounded-lg border border-bad/40 bg-bad/[0.06] p-3 text-[12px] text-bad" role="alert" data-security>
          <div className="flex items-center gap-1.5 font-medium">
            <ShieldAlert size={13} /> {t("ovr.security")}
          </div>
          {!!diff.insecure?.length && <div className="mt-1 break-words">{t("ovr.insecure", { nodes: diff.insecure.join(", ") })}</div>}
          {security.map((w, i) => (
            <div key={i} className="mt-1 break-words">
              {warnLabel(w, t)}
              {w.node ? ` (${w.node})` : ""} <span className="font-mono text-[11px] opacity-80">{w.text}</span>
            </div>
          ))}
        </div>
      )}
      {nothing && <div className="text-[12px] text-muted">{t("ovr.noChange")}</div>}
      {(!!n.added?.length || !!n.removed?.length || !!n.changed?.length) && (
        <DiffSection title={t("ovr.diff.nodes")}>
          {n.added?.map((x) => (
            <li key={`a${x}`} className="text-good">
              + {x}
            </li>
          ))}
          {n.removed?.map((x) => (
            <li key={`r${x}`} className="text-muted line-through decoration-muted/60">
              {x}
            </li>
          ))}
          {n.changed?.map((c, i) => (
            <li key={`c${i}`} className="flex min-w-0 flex-wrap items-center gap-x-1.5">
              <span className="font-medium">{c.name}</span>
              <Mono className="text-muted">{c.field}</Mono>
              <Mono className="text-muted line-through decoration-muted/60">{c.from || "—"}</Mono>
              <ArrowRight size={11} className="shrink-0 text-muted" />
              <Mono className={c.field === "tls.insecure" && c.to === "true" ? "text-bad" : ""}>{c.to || "—"}</Mono>
            </li>
          ))}
        </DiffSection>
      )}
      {(!!g.added?.length || !!g.removed?.length || !!g.members?.length) && (
        <DiffSection title={t("ovr.diff.groups")}>
          {g.added?.map((x) => (
            <li key={`a${x}`} className="text-good">
              + {x}
            </li>
          ))}
          {g.removed?.map((x) => (
            <li key={`r${x}`} className="text-muted line-through decoration-muted/60">
              {x}
            </li>
          ))}
          {g.members?.map((m) => (
            <li key={`m${m.group}`} className="min-w-0">
              <span className="font-medium">{m.group}</span>
              {!!m.added?.length && <span className="text-good"> + {m.added.join(", ")}</span>}
              {!!m.removed?.length && <span className="text-muted line-through decoration-muted/60"> {m.removed.join(", ")}</span>}
              {!!m.order_to?.length && (
                <div className="break-words text-muted">
                  {t("ovr.diff.order")}: <span className="line-through decoration-muted/60">{(m.order_from ?? []).join(", ")}</span> → <span className="text-fg">{m.order_to.join(", ")}</span>
                </div>
              )}
            </li>
          ))}
        </DiffSection>
      )}
      {(!!r.added?.length || !!r.removed?.length || !!r.moved?.length) && (
        <DiffSection title={t("ovr.diff.rules")}>
          {r.added?.map((x, i) => (
            <li key={`a${i}`} className="flex min-w-0 items-baseline gap-2">
              <span className="w-10 shrink-0 text-end font-mono text-[11px] tabular-nums text-muted">#{x.at}</span>
              <Mono className="text-good">+ {x.line}</Mono>
            </li>
          ))}
          {r.removed?.map((x, i) => (
            <li key={`r${i}`} className="flex min-w-0 items-baseline gap-2">
              <span className="w-10 shrink-0" />
              <Mono className="text-muted line-through decoration-muted/60">{x}</Mono>
            </li>
          ))}
          {r.moved?.map((x, i) => (
            <li key={`m${i}`} className="flex min-w-0 items-baseline gap-2">
              <span className="w-10 shrink-0 text-end font-mono text-[11px] tabular-nums text-muted">#{x.to}</span>
              <Mono>{x.line}</Mono>
              <span className="shrink-0 text-[11px] text-muted">{t("ovr.diff.moved", { from: x.from, to: x.to })}</span>
            </li>
          ))}
        </DiffSection>
      )}
      {other.length > 0 && (
        <DiffSection title={t("ovr.diff.warnings")}>
          {other.map((w, i) => (
            <WarningLine key={i} w={w} />
          ))}
        </DiffSection>
      )}
      {!!skipped?.length && (
        <DiffSection title={t("ovr.cvr.skipped")}>
          {skipped.map((s, i) => (
            <li key={i} className="break-words text-warn">
              {t("imp.skipped", s)}
            </li>
          ))}
        </DiffSection>
      )}
    </div>
  );
}

// ---- Small editors ----

// NameList edits a list of names (members, groups) as tags; options are
// the names to pick from (others can be typed into the list's own field).
function NameList({ label, values, options, onChange }: { label: string; values: string[]; options: string[]; onChange: (v: string[]) => void }) {
  const { t } = useT();
  const left = options.filter((o) => !values.includes(o));
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
      <span className="w-24 shrink-0 text-[12px] text-muted">{label}</span>
      {values.map((v) => (
        <button
          key={v}
          type="button"
          className="flex h-6 max-w-[14rem] items-center gap-1 rounded-full bg-accent/[0.12] ps-2.5 pe-1.5 text-[12px] hover:bg-accent/20"
          onClick={() => onChange(values.filter((x) => x !== v))}
          title={v}
          aria-label={t("ovr.removeName", { name: v })}
        >
          <span className="truncate">{v}</span>
          <X size={12} className="shrink-0 text-muted" />
        </button>
      ))}
      <select
        className="field h-7 w-36 px-2 text-[12px]"
        value=""
        aria-label={t("ovr.addTo", { list: label })}
        onChange={(e) => e.target.value && onChange([...values, e.target.value])}
      >
        <option value="">{t("ovr.add")}</option>
        {left.map((o) => (
          <option key={o}>{o}</option>
        ))}
      </select>
    </div>
  );
}

function Section({ title, hint, children, action }: { title: string; hint?: string; children: ReactNode; action?: ReactNode }) {
  return (
    <section className="space-y-2">
      <div className="flex items-end justify-between gap-3">
        <div className="min-w-0">
          <div className="text-[13px] font-medium">{title}</div>
          {hint && <div className="text-[12px] text-muted">{hint}</div>}
        </div>
        {action}
      </div>
      {children}
    </section>
  );
}

const addButton = (label: string, onClick: () => void, disabled?: boolean) => (
  <button type="button" className="btn-ghost h-7 shrink-0 px-2.5 text-[12px]" onClick={onClick} disabled={disabled}>
    <Plus size={12} /> {label}
  </button>
);

// jsRegex reads a Go regular expression well enough to count matches
// here; the daemon checks it for real.
function jsRegex(p: string): RegExp | undefined {
  let flags = "";
  let src = p;
  if (src.startsWith("(?i)")) (flags = "i"), (src = src.slice(4));
  try {
    return new RegExp(src, flags);
  } catch {
    return undefined;
  }
}

function MatchCount({ pattern, names }: { pattern: string; names: string[] }) {
  const { t } = useT();
  if (!pattern) return null;
  const re = jsRegex(pattern);
  if (!re) return <span className="shrink-0 text-[12px] text-bad">{t("ovr.badPattern")}</span>;
  const n = names.filter((x) => re.test(x)).length;
  return (
    <span className={`shrink-0 text-[12px] tabular-nums ${n ? "text-muted" : "text-warn"}`} data-matches={n}>
      {t("ovr.matches", { n })}
    </span>
  );
}

// ---- The override as edited ----

const list = <X,>(xs?: X[]) => (xs && xs.length ? xs : undefined);
const dict = <X,>(m?: Record<string, X>) => (m && Object.keys(m).length ? m : undefined);

// clean drops empty parts, so the override is sent (and shown) as written.
export function clean(o: Override): Override {
  const n = o.nodes;
  const g = o.groups;
  const r = o.rules;
  const members = g?.members
    ? Object.fromEntries(
        Object.entries(g.members)
          .map(([k, m]) => [k, { prepend: list(m.prepend), append: list(m.append), delete: list(m.delete) }] as [string, MemberOps])
          .filter(([, m]) => m.prepend || m.append || m.delete),
      )
    : undefined;
  const nodes = n && { remove: list(n.remove?.filter(Boolean)), patch: list(n.patch), add: list(n.add), via: dict(Object.fromEntries(Object.entries(n.via ?? {}).filter(([, v]) => v))) };
  const groups = g && { prepend: list(g.prepend), append: list(g.append), delete: list(g.delete), members: dict(members) };
  const rules = r && { prepend: list(r.prepend), append: list(r.append), delete: list(r.delete) };
  const some = (x?: object) => (x && Object.values(x).some((v) => v !== undefined) ? x : undefined);
  return {
    name: o.name.trim(),
    scope: o.scope,
    ...(o.enabled === false ? { enabled: false } : {}),
    ...(some(nodes) ? { nodes } : {}),
    ...(some(groups) ? { groups } : {}),
    ...(some(rules) ? { rules } : {}),
  } as Override;
}

// entryName is the name of a node an override adds: its name, or the
// share link's #fragment.
function entryName(e: ProxyEntry): string {
  if (e.name) return e.name;
  const i = e.uri?.indexOf("#") ?? -1;
  if (!e.uri || i < 0) return "";
  try {
    return decodeURIComponent(e.uri.slice(i + 1));
  } catch {
    return e.uri.slice(i + 1);
  }
}

const boolFields = ["tls.insecure", "zero_rtt"];
const intFields = ["up_mbps", "down_mbps", "min_idle_session"];
const listFields = ["tls.alpn", "ports"];

function FieldInput({ field, value, onChange }: { field: string; value: unknown; onChange: (v: unknown) => void }) {
  const { t } = useT();
  if (boolFields.includes(field)) return <Switch label={field} on={value === true} onChange={onChange} />;
  if (intFields.includes(field))
    return <input type="number" min={0} className="field w-32" aria-label={field} value={typeof value === "number" ? value : ""} onChange={(e) => onChange(e.target.value === "" ? 0 : Number(e.target.value))} />;
  if (listFields.includes(field))
    return (
      <input
        className="field min-w-0 flex-1 font-mono text-[12px]"
        aria-label={field}
        placeholder={t("ovr.commaList")}
        value={Array.isArray(value) ? value.join(", ") : ""}
        onChange={(e) => onChange(e.target.value.split(",").map((s) => s.trim()).filter(Boolean))}
      />
    );
  if (field === "transport.headers") {
    const m = (value && typeof value === "object" ? value : {}) as Record<string, string>;
    return (
      <textarea
        className="field h-16 min-w-0 flex-1 resize-none py-1.5 font-mono text-[12px]"
        aria-label={field}
        placeholder="Header: value"
        defaultValue={Object.entries(m)
          .map(([k, v]) => `${k}: ${v}`)
          .join("\n")}
        onChange={(e) =>
          onChange(
            Object.fromEntries(
              e.target.value
                .split("\n")
                .map((l) => l.split(/:(.*)/s).map((s) => s.trim()))
                .filter(([k]) => k),
            ),
          )
        }
      />
    );
  }
  return <input className="field min-w-0 flex-1 font-mono text-[12px]" aria-label={field} value={typeof value === "string" ? value : ""} onChange={(e) => onChange(e.target.value)} />;
}

// ---- Tabs ----

type Tab = "rules" | "nodes" | "groups" | "yaml";

function RulesTab({ draft, set, types, rules }: { draft: Override; set: (o: Override) => void; types: RuleTypes; rules: Rule[] }) {
  const { t } = useT();
  const r = draft.rules ?? {};
  const [adding, setAdding] = useState<"prepend" | "append">();
  const [check, setCheck] = useState<RuleCheck>({ line: "" });
  const put = (k: "prepend" | "append" | "delete", v: string[]) => set({ ...draft, rules: { ...r, [k]: v } });
  const own = rules.filter((x) => x.type !== "MATCH" && !x.error && x.source !== "device").map((x) => x.line);
  const lines = (k: "prepend" | "append" | "delete") => (
    <ul className="space-y-1">
      {(r[k] ?? []).map((line, i) => (
        <li key={`${i}${line}`} className="flex min-w-0 items-center gap-2 rounded-lg bg-fg/[0.03] px-2.5 py-1.5" data-rule={k}>
          <Mono className={`min-w-0 flex-1 ${k === "delete" ? "text-muted line-through decoration-muted/60" : ""}`}>{line}</Mono>
          <button type="button" className="btn-icon h-6 w-6 shrink-0" aria-label={t("ovr.removeLine", { line })} onClick={() => put(k, (r[k] ?? []).filter((_, j) => j !== i))}>
            <X size={12} />
          </button>
        </li>
      ))}
    </ul>
  );
  const form = (k: "prepend" | "append") =>
    adding === k && (
      <div className="rounded-lg border border-line p-3">
        <RuleForm types={types} adding onCheck={setCheck} onSubmit={() => check.ok && (put(k, [...(r[k] ?? []), check.line]), setAdding(undefined))} />
        <div className="mt-3 flex justify-end gap-2">
          <button type="button" className="btn-ghost" onClick={() => setAdding(undefined)}>
            {t("route.cancel")}
          </button>
          <button
            type="button"
            className="btn-primary"
            disabled={!check.ok}
            onClick={() => {
              put(k, [...(r[k] ?? []), check.line]);
              setAdding(undefined);
            }}
          >
            {t("rules.addBtn")}
          </button>
        </div>
      </div>
    );
  return (
    <div className="space-y-5">
      <Section title={t("ovr.rules.prepend")} hint={t("ovr.rules.prependHint")} action={!adding && addButton(t("rules.addBtn"), () => setAdding("prepend"))}>
        {lines("prepend")}
        {form("prepend")}
      </Section>
      <Section title={t("ovr.rules.append")} hint={t("ovr.rules.appendHint")} action={!adding && addButton(t("rules.addBtn"), () => setAdding("append"))}>
        {lines("append")}
        {form("append")}
      </Section>
      <Section title={t("ovr.rules.delete")} hint={t("ovr.rules.deleteHint")}>
        {lines("delete")}
        <select className="field w-full font-mono text-[12px]" value="" aria-label={t("ovr.rules.deletePick")} onChange={(e) => e.target.value && put("delete", [...(r.delete ?? []), e.target.value])}>
          <option value="">{t("ovr.rules.deletePick")}</option>
          {own
            .filter((l) => !(r.delete ?? []).includes(l))
            .map((l) => (
              <option key={l}>{l}</option>
            ))}
        </select>
      </Section>
    </div>
  );
}

function NodesTab({ draft, set, names, patchFields, policies }: { draft: Override; set: (o: Override) => void; names: string[]; patchFields: string[]; policies: string[] }) {
  const { t } = useT();
  const n = draft.nodes ?? {};
  const put = (x: Partial<NonNullable<Override["nodes"]>>) => set({ ...draft, nodes: { ...n, ...x } });
  const patches = n.patch ?? [];
  const setPatch = (i: number, p: NodePatch) => put({ patch: patches.map((x, j) => (j === i ? p : x)) });
  const [links, setLinks] = useState("");
  const add = n.add ?? [];
  const via = n.via ?? {};
  return (
    <div className="space-y-5">
      <datalist id="ovr-policies">
        {policies.map((p) => (
          <option key={p} value={p} />
        ))}
      </datalist>
      <Section title={t("ovr.nodes.remove")} hint={t("ovr.nodes.removeHint")} action={addButton(t("ovr.nodes.addPattern"), () => put({ remove: [...(n.remove ?? []), ""] }))}>
        <ul className="space-y-1.5">
          {(n.remove ?? []).map((p, i) => (
            <li key={i} className="flex min-w-0 items-center gap-2">
              <input
                className="field min-w-0 flex-1 font-mono text-[12px]"
                aria-label={t("ovr.nodes.pattern")}
                placeholder="^Expire|Traffic"
                value={p}
                onChange={(e) => put({ remove: (n.remove ?? []).map((x, j) => (j === i ? e.target.value : x)) })}
              />
              <MatchCount pattern={p} names={names} />
              <button type="button" className="btn-icon shrink-0" aria-label={t("ovr.remove")} onClick={() => put({ remove: (n.remove ?? []).filter((_, j) => j !== i) })}>
                <X size={13} />
              </button>
            </li>
          ))}
        </ul>
      </Section>
      <Section title={t("ovr.nodes.patch")} hint={t("ovr.nodes.patchHint")} action={addButton(t("ovr.nodes.addPatch"), () => put({ patch: [...patches, { match: "", set: {} }] }))}>
        {patches.map((p, i) => {
          const set_ = p.set ?? {};
          const unused = patchFields.filter((f) => !(f in set_));
          return (
            <div key={i} className="space-y-2 rounded-lg border border-line p-3" data-patch>
              <div className="flex min-w-0 items-center gap-2">
                <span className="w-28 shrink-0 text-[12px] text-muted">{t("ovr.nodes.match")}</span>
                <input className="field min-w-0 flex-1 font-mono text-[12px]" aria-label={t("ovr.nodes.match")} placeholder="HK|JP" value={p.match} onChange={(e) => setPatch(i, { ...p, match: e.target.value })} />
                <MatchCount pattern={p.match} names={names} />
                <button type="button" className="btn-icon shrink-0" aria-label={t("ovr.remove")} onClick={() => put({ patch: patches.filter((_, j) => j !== i) })}>
                  <Trash2 size={13} />
                </button>
              </div>
              {Object.entries(set_).map(([f, v]) => (
                <div key={f} className="flex min-w-0 items-center gap-2">
                  <span className={`w-28 shrink-0 truncate font-mono text-[11.5px] ${f === "tls.insecure" && v === true ? "text-bad" : "text-muted"}`} title={f}>
                    {f}
                  </span>
                  <FieldInput field={f} value={v} onChange={(x) => setPatch(i, { ...p, set: { ...set_, [f]: x } })} />
                  {f === "tls.insecure" && v === true && <span className="text-[12px] text-bad">{t("ovr.insecureField")}</span>}
                  <span className="flex-1" />
                  <button
                    type="button"
                    className="btn-icon shrink-0"
                    aria-label={t("ovr.remove")}
                    onClick={() => setPatch(i, { ...p, set: Object.fromEntries(Object.entries(set_).filter(([k]) => k !== f)) })}
                  >
                    <X size={13} />
                  </button>
                </div>
              ))}
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="w-28 shrink-0 text-[12px] text-muted">{t("ovr.nodes.via")}</span>
                <input className="field min-w-0 flex-1" list="ovr-policies" aria-label={t("ovr.nodes.via")} placeholder={t("ovr.none")} value={p.via ?? ""} onChange={(e) => setPatch(i, { ...p, via: e.target.value || undefined })} />
                {unused.length > 0 && (
                  <select
                    className="field h-8 w-40 text-[12px]"
                    value=""
                    aria-label={t("ovr.nodes.addField")}
                    onChange={(e) => e.target.value && setPatch(i, { ...p, set: { ...set_, [e.target.value]: boolFields.includes(e.target.value) ? true : intFields.includes(e.target.value) ? 0 : listFields.includes(e.target.value) ? [] : e.target.value === "transport.headers" ? {} : "" } })}
                  >
                    <option value="">{t("ovr.nodes.addField")}</option>
                    {unused.map((f) => (
                      <option key={f}>{f}</option>
                    ))}
                  </select>
                )}
              </div>
            </div>
          );
        })}
      </Section>
      <Section title={t("ovr.nodes.add")} hint={t("ovr.nodes.addHint")}>
        <ul className="space-y-1.5">
          {add.map((e, i) => {
            const name = entryName(e);
            return (
              <li key={i} className="flex min-w-0 flex-wrap items-center gap-2 rounded-lg bg-fg/[0.03] px-2.5 py-1.5" data-added={name}>
                <span dir="auto" className="min-w-0 flex-1 truncate font-medium">{name || "—"}</span>
                <span className="shrink-0 font-mono text-[11px] text-muted">{e.uri ? e.uri.split("://")[0] : e.type}</span>
                <input
                  className="field h-7 w-40 text-[12px]"
                  list="ovr-policies"
                  aria-label={t("ovr.nodes.viaFor", { name })}
                  placeholder={t("ovr.nodes.via")}
                  value={via[name] ?? ""}
                  onChange={(ev) => put({ via: { ...via, [name]: ev.target.value } })}
                />
                <button
                  type="button"
                  className="btn-icon h-6 w-6 shrink-0"
                  aria-label={t("ovr.remove")}
                  onClick={() => put({ add: add.filter((_, j) => j !== i), via: Object.fromEntries(Object.entries(via).filter(([k]) => k !== name)) })}
                >
                  <X size={12} />
                </button>
              </li>
            );
          })}
        </ul>
        <textarea className="field h-20 w-full resize-none py-2 font-mono text-[12px]" placeholder={"vless://…#US\ntrojan://…#HK"} aria-label={t("ovr.nodes.links")} value={links} onChange={(e) => setLinks(e.target.value)} />
        <div className="flex justify-end">
          {addButton(
            t("ovr.nodes.addLinks"),
            () => {
              const uris = links
                .split(/\s+/)
                .map((s) => s.trim())
                .filter((s) => /^[a-z][a-z0-9+.-]*:\/\//i.test(s));
              put({ add: [...add, ...uris.map((uri) => ({ uri }))] });
              setLinks("");
            },
            !links.trim(),
          )}
        </div>
      </Section>
    </div>
  );
}

const groupTypes = ["select", "url-test", "fallback", "load-balance"];

function GroupsTab({ draft, set, types, subs }: { draft: Override; set: (o: Override) => void; types: RuleTypes; subs: string[] }) {
  const { t } = useT();
  const g = draft.groups ?? {};
  const put = (x: Partial<NonNullable<Override["groups"]>>) => set({ ...draft, groups: { ...g, ...x } });
  const members = g.members ?? {};
  const added: { at: "prepend" | "append"; i: number; g: GroupDef }[] = [
    ...(g.prepend ?? []).map((x, i) => ({ at: "prepend" as const, i, g: x })),
    ...(g.append ?? []).map((x, i) => ({ at: "append" as const, i, g: x })),
  ];
  const memberChoices = ["DIRECT", "REJECT", ...types.policies.filter((p) => p !== "DIRECT" && p !== "REJECT"), ...added.map((a) => a.g.name).filter(Boolean)];
  const setAdded = (at: "prepend" | "append", i: number, x: GroupDef | undefined, moveTo?: "prepend" | "append") => {
    const from = [...(g[at] ?? [])];
    if (x && (!moveTo || moveTo === at)) {
      from[i] = x;
      put({ [at]: from });
      return;
    }
    from.splice(i, 1);
    if (x && moveTo) put({ [at]: from, [moveTo]: [...(g[moveTo] ?? []), x] });
    else put({ [at]: from });
  };
  return (
    <div className="space-y-5">
      <Section title={t("ovr.groups.members")} hint={t("ovr.groups.membersHint")}>
        {Object.entries(members).map(([name, m]) => (
          <div key={name} className="space-y-1.5 rounded-lg border border-line p-3" data-members={name}>
            <div className="flex items-center justify-between gap-2">
              <span dir="auto" className="truncate font-medium">{name}</span>
              <button type="button" className="btn-icon shrink-0" aria-label={t("ovr.remove")} onClick={() => put({ members: Object.fromEntries(Object.entries(members).filter(([k]) => k !== name)) })}>
                <Trash2 size={13} />
              </button>
            </div>
            {(["prepend", "append", "delete"] as const).map((k) => (
              <NameList
                key={k}
                label={t(`ovr.groups.${k}` as Key)}
                values={m[k] ?? []}
                options={k === "delete" ? memberChoices : memberChoices.filter((x) => x !== name)}
                onChange={(v) => put({ members: { ...members, [name]: { ...m, [k]: v } } })}
              />
            ))}
          </div>
        ))}
        <select className="field w-full" value="" aria-label={t("ovr.groups.pickGroup")} onChange={(e) => e.target.value && put({ members: { ...members, [e.target.value]: {} } })}>
          <option value="">{t("ovr.groups.pickGroup")}</option>
          {types.groups
            .filter((x) => !(x in members))
            .map((x) => (
              <option key={x}>{x}</option>
            ))}
        </select>
      </Section>
      <Section title={t("ovr.groups.add")} hint={t("ovr.groups.addHint")} action={addButton(t("ovr.groups.addGroup"), () => put({ append: [...(g.append ?? []), { name: "", type: "select", proxies: [] }] }))}>
        {added.map(({ at, i, g: x }) => (
          <div key={`${at}${i}`} className="space-y-1.5 rounded-lg border border-line p-3" data-added-group>
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <input className="field min-w-0 flex-1" aria-label={t("ovr.groups.name")} placeholder={t("ovr.groups.name")} value={x.name} onChange={(e) => setAdded(at, i, { ...x, name: e.target.value })} />
              <select className="field w-32" aria-label={t("ovr.groups.type")} value={x.type} onChange={(e) => setAdded(at, i, { ...x, type: e.target.value })}>
                {(groupTypes.includes(x.type) ? groupTypes : [...groupTypes, x.type]).map((ty) => (
                  <option key={ty}>{ty}</option>
                ))}
              </select>
              <select className="field w-44" aria-label={t("ovr.groups.where")} value={at} onChange={(e) => setAdded(at, i, x, e.target.value as "prepend" | "append")}>
                <option value="prepend">{t("ovr.groups.wherePrepend")}</option>
                <option value="append">{t("ovr.groups.whereAppend")}</option>
              </select>
              <button type="button" className="btn-icon shrink-0" aria-label={t("ovr.remove")} onClick={() => setAdded(at, i, undefined)}>
                <Trash2 size={13} />
              </button>
            </div>
            <NameList label={t("ovr.groups.proxies")} values={x.proxies ?? []} options={memberChoices.filter((m) => m !== x.name)} onChange={(v) => setAdded(at, i, { ...x, proxies: v })} />
            {subs.length > 0 && <NameList label={t("ovr.groups.use")} values={x.use ?? []} options={subs} onChange={(v) => setAdded(at, i, { ...x, use: v })} />}
            {!!x.use?.length && (
              <div className="flex min-w-0 items-center gap-1.5">
                <span className="w-20 shrink-0 text-[12px] text-muted">{t("subEdit.filter")}</span>
                <input className="field min-w-0 flex-1 font-mono text-[12px]" aria-label={t("subEdit.filter")} value={x.filter ?? ""} onChange={(e) => setAdded(at, i, { ...x, filter: e.target.value || undefined })} />
              </div>
            )}
          </div>
        ))}
      </Section>
      <Section title={t("ovr.groups.deleteTitle")} hint={t("ovr.groups.deleteHint")}>
        <NameList label={t("ovr.groups.deleteLabel")} values={g.delete ?? []} options={types.groups} onChange={(v) => put({ delete: v })} />
      </Section>
    </div>
  );
}

// ---- Editor ----

// OverrideEditor edits one override: Rules, Nodes, Groups, or all of it as
// YAML (Advanced). Save comes after a preview of exactly what is saved.
export function OverrideEditor({
  initial,
  isNew,
  fixedScope,
  subs,
  patchFields,
  onClose,
  onSaved,
}: {
  initial: Override;
  isNew: boolean;
  fixedScope: boolean;
  subs: string[];
  patchFields: string[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useT();
  const toast = useToast();
  const { refresh } = useApp();
  const undo = useUndoToast(onSaved);
  const [draft, setDraft] = useState<Override>(initial);
  const [tab, setTab] = useState<Tab>("rules");
  const [yaml, setYaml] = useState("");
  const [yamlDirty, setYamlDirty] = useState(false);
  const [types, setTypes] = useState<RuleTypes>();
  const [rules, setRules] = useState<Rule[]>([]);
  // Node names by source ("profile", "subscription:<name>") as overrides
  // see them: a subscription's after its filter and renames, before any
  // override (so "matches N" counts nodes an override already removes).
  const [bySource, setBySource] = useState<Record<string, string[]>>({});
  const [preview, setPreview] = useState<{ key: string; res: OverrideChange }>();
  const [phase, setPhase] = useState<"edit" | "preview">("edit");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    api.ruleTypes().then(setTypes, toast.fail);
    api.rules().then((r) => setRules(r.rules), () => {});
    api.nodes().then(
      (r) => setBySource((m) => ({ ...m, profile: r.nodes.filter((x: NodeInfo) => x.source === "profile").map((x) => x.name) })),
      () => {},
    );
    for (const s of subs)
      api.previewSubscription({ name: s }).then(
        (p) => setBySource((m) => ({ ...m, [subScope(s)]: p.nodes.filter((x) => x.kept).map((x) => x.name) })),
        () => {},
      );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const names = useMemo(() => (draft.scope === SCOPE_ALL ? Object.values(bySource).flat() : (bySource[draft.scope] ?? [])), [bySource, draft.scope]);
  const request = () => (tab === "yaml" && yamlDirty ? { yaml } : { override: clean(draft) });
  const key = JSON.stringify(request());
  const fresh = preview?.key === key ? preview.res : undefined;

  // Saving sends the revision the preview was of: if the profile changed
  // since, the daemon refuses and the person previews again.
  const send = (dry: boolean) => {
    const r = request();
    const expect = dry ? undefined : fresh?.revision;
    return r.yaml !== undefined ? api.setOverrideYAML(r.yaml, dry, expect) : api.setOverride(r.override!, dry, expect);
  };

  const switchTab = async (next: Tab) => {
    if (next === tab) return;
    if (tab === "yaml" && yamlDirty) {
      // YAML edits come back as fields only once the daemon has read them.
      setBusy(true);
      try {
        const res = await api.setOverrideYAML(yaml, true);
        if (res.override) setDraft(res.override);
        setYamlDirty(false);
      } catch (e) {
        toast.fail(e);
        return;
      } finally {
        setBusy(false);
      }
    }
    if (next === "yaml") {
      setYaml(toYAML(clean(draft)));
      setYamlDirty(false);
    }
    setTab(next);
  };

  const runPreview = async () => {
    setBusy(true);
    try {
      const res = await send(true);
      setPreview({ key, res });
      setPhase("preview");
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };

  const save = async () => {
    if (!fresh) return;
    setBusy(true);
    try {
      const ch = await send(false);
      refresh();
      onSaved();
      await undo(ch);
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };

  const scopeLabel = (s: string) => (s === SCOPE_ALL ? t("ovr.scopeAll") : s.replace(/^subscription:/, ""));
  const scopes = [SCOPE_ALL, ...subs.map(subScope)];
  if (!scopes.includes(draft.scope)) scopes.push(draft.scope);
  const policies = types ? types.policies : [];

  return (
    <Modal
      wide
      title={isNew ? t("ovr.newTitle") : t("ovr.editTitle", { name: initial.name })}
      onClose={onClose}
      footer={
        phase === "edit" ? (
          <>
            <span className="me-auto self-center text-[12px] text-muted">{t("ovr.previewFirst")}</span>
            <button className="btn-ghost" onClick={onClose}>
              {t("route.cancel")}
            </button>
            <button className="btn-primary" disabled={busy || !draft.name.trim() && !(tab === "yaml" && yamlDirty)} onClick={runPreview}>
              {busy && <Loader2 size={13} className="animate-spin" />} {t("ovr.preview")}
            </button>
          </>
        ) : (
          <>
            <span className="me-auto self-center text-[12px] text-muted">{t("ovr.savesPoint")}</span>
            <button className="btn-ghost" onClick={() => setPhase("edit")}>
              {t("ovr.back")}
            </button>
            <button className="btn-primary" disabled={busy || !fresh} onClick={save}>
              {busy && <Loader2 size={13} className="animate-spin" />} {t("ovr.save")}
            </button>
          </>
        )
      }
    >
      {phase === "preview" && fresh ? (
        <div className="space-y-3" data-preview>
          <div className="text-[13px] font-medium">{t("ovr.previewTitle", { name: (fresh.override ?? clean(draft)).name })}</div>
          <OverrideDiffView diff={fresh.diff} />
        </div>
      ) : (
        <div className="space-y-4 text-[13px]">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <label className="flex min-w-[14rem] flex-1 items-center gap-2">
              <span className="shrink-0 text-muted">{t("ovr.name")}</span>
              <input
                autoFocus={isNew}
                className="field min-w-0 flex-1"
                value={draft.name}
                disabled={!isNew || (tab === "yaml" && yamlDirty)}
                placeholder={t("ovr.namePlaceholder")}
                onChange={(e) => setDraft({ ...draft, name: e.target.value })}
              />
            </label>
            <label className="flex items-center gap-2">
              <span className="shrink-0 text-muted">{t("ovr.scope")}</span>
              {fixedScope ? (
                <span className="max-w-[12rem] truncate font-medium" data-scope={draft.scope}>
                  {scopeLabel(draft.scope)}
                </span>
              ) : (
                <select className="field w-48" value={draft.scope} onChange={(e) => setDraft({ ...draft, scope: e.target.value })} disabled={tab === "yaml" && yamlDirty}>
                  {scopes.map((s) => (
                    <option key={s} value={s}>
                      {scopeLabel(s)}
                    </option>
                  ))}
                </select>
              )}
            </label>
            <div className="flex items-center gap-2">
              <span className="text-muted">{on(draft) ? t("ovr.on") : t("ovr.off")}</span>
              <Switch label={t("ovr.switch", { name: draft.name })} on={on(draft)} disabled={tab === "yaml" && yamlDirty} onChange={(v) => setDraft({ ...draft, enabled: v ? undefined : false })} />
            </div>
          </div>
          <Segmented
            value={tab}
            onChange={switchTab}
            options={[
              { value: "rules", label: t("ovr.tab.rules") },
              { value: "nodes", label: t("ovr.tab.nodes") },
              { value: "groups", label: t("ovr.tab.groups") },
              { value: "yaml", label: t("ovr.tab.yaml") },
            ]}
          />
          {!types ? (
            <p className="text-muted" role="status">
              {t("page.loading")}
            </p>
          ) : tab === "rules" ? (
            <RulesTab draft={draft} set={setDraft} types={types} rules={rules} />
          ) : tab === "nodes" ? (
            <NodesTab draft={draft} set={setDraft} names={names} patchFields={patchFields} policies={policies} />
          ) : tab === "groups" ? (
            <GroupsTab draft={draft} set={setDraft} types={types} subs={subs} />
          ) : (
            <div className="space-y-2">
              <p className="text-[12px] text-muted">{t("ovr.yamlHint")}</p>
              <textarea
                className="field h-72 w-full resize-y py-2 font-mono text-[12px] leading-relaxed"
                aria-label={t("ovr.tab.yaml")}
                spellCheck={false}
                autoCapitalize="off"
                value={yaml}
                onChange={(e) => {
                  setYaml(e.target.value);
                  setYamlDirty(true);
                }}
              />
            </div>
          )}
        </div>
      )}
    </Modal>
  );
}

// ---- Clash Verge Rev import ----

const cvrKinds: CVRKind[] = ["", "rules", "proxies", "groups", "merge"];

export function CVRImport({ scope, onClose, onSaved }: { scope: string; onClose: () => void; onSaved: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const { refresh } = useApp();
  const undo = useUndoToast(onSaved);
  const file = useRef<HTMLInputElement>(null);
  const [text, setText] = useState("");
  const [kind, setKind] = useState<CVRKind>("");
  const [name, setName] = useState("");
  const [fileName, setFileName] = useState("");
  const [preview, setPreview] = useState<{ key: string; res: OverrideCVRResult }>();
  const [busy, setBusy] = useState(false);
  const req = { yaml: text, kind, name: name.trim() || fileName || undefined, scope };
  const key = JSON.stringify(req);
  const fresh = preview?.key === key ? preview.res : undefined;
  const run = async (dry: boolean) => {
    setBusy(true);
    try {
      const res = await api.importCVR({ ...req, dry_run: dry, expect_revision: dry ? undefined : fresh?.revision });
      if (dry) setPreview({ key, res });
      else {
        refresh();
        onSaved();
        await undo(res);
      }
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      wide
      title={t("ovr.cvr.title")}
      onClose={onClose}
      footer={
        <>
          <button className="btn-ghost" disabled={!text.trim() || busy} onClick={() => run(true)}>
            {t("imp.preview")}
          </button>
          <button className="btn-primary" disabled={!fresh || busy} onClick={() => run(false)}>
            {busy && <Loader2 size={13} className="animate-spin" />} {t("ovr.save")}
          </button>
        </>
      }
    >
      <div className="space-y-3 text-[13px]">
        <p className="text-[12px] text-muted">{t("ovr.cvr.body")}</p>
        <div className="flex flex-wrap items-center gap-2">
          <button className="btn-ghost" disabled={busy} onClick={() => file.current?.click()}>
            {t("ovr.cvr.file")}
          </button>
          {fileName && <span className="truncate text-[12px] text-muted">{fileName}</span>}
        </div>
        <input
          ref={file}
          type="file"
          accept=".yaml,.yml,.txt"
          className="hidden"
          aria-label={t("ovr.cvr.file")}
          onChange={async (e) => {
            const f = e.target.files?.[0];
            if (f) {
              if (f.size > 1024 * 1024) toast.fail(t("ovr.cvr.tooLarge"));
              else {
                try {
                  setText(await f.text());
                  setFileName(f.name.replace(/\.(ya?ml|txt)$/i, "").slice(0, 64));
                } catch {
                  toast.fail(t("backup.readFailed"));
                }
              }
            }
            e.target.value = "";
          }}
        />
        <textarea
          className="field h-36 w-full resize-none py-2 font-mono text-[12px]"
          aria-label={t("ovr.cvr.text")}
          placeholder={"prepend:\n  - DOMAIN-SUFFIX,example.com,DIRECT"}
          spellCheck={false}
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <div className="flex items-center gap-2">
            <span className="text-muted">{t("ovr.cvr.kind")}</span>
            <Segmented compact value={kind} onChange={setKind} options={cvrKinds.map((k) => ({ value: k, label: t(`ovr.cvr.kind.${k || "auto"}` as Key) }))} />
          </div>
          <label className="flex min-w-[12rem] flex-1 items-center gap-2">
            <span className="shrink-0 text-muted">{t("ovr.name")}</span>
            <input className="field min-w-0 flex-1" placeholder={fileName || "cvr"} value={name} onChange={(e) => setName(e.target.value)} />
          </label>
        </div>
        {fresh && (
          <div className="rounded-lg bg-fg/[0.03] p-3" role="status" data-cvr-preview>
            <div className="mb-2 font-medium">{t("ovr.previewTitle", { name: fresh.override.name })}</div>
            <OverrideDiffView diff={fresh.diff} skipped={fresh.skipped} />
            {!!fresh.rule_sets?.length && <div className="mt-2 text-[12px] text-muted">{t("ovr.cvr.ruleSets", { names: fresh.rule_sets.map((r) => r.name).join(", ") })}</div>}
            {!!fresh.user_agent_set?.length && <div className="mt-2 text-[12px] text-muted">{t("ovr.cvr.userAgent", { names: fresh.user_agent_set.join(", ") })}</div>}
          </div>
        )}
      </div>
    </Modal>
  );
}

// ---- One scope's overrides ----

function opsSummary(o: Override, t: T): string {
  const rules = (o.rules?.prepend?.length ?? 0) + (o.rules?.append?.length ?? 0) + (o.rules?.delete?.length ?? 0);
  const nodes = (o.nodes?.remove?.length ?? 0) + (o.nodes?.patch?.length ?? 0) + (o.nodes?.add?.length ?? 0);
  const groups = (o.groups?.prepend?.length ?? 0) + (o.groups?.append?.length ?? 0) + (o.groups?.delete?.length ?? 0) + Object.keys(o.groups?.members ?? {}).length;
  const parts = [rules && t("ovr.ops.rules", { n: rules }), nodes && t("ovr.ops.nodes", { n: nodes }), groups && t("ovr.ops.groups", { n: groups })].filter(Boolean);
  return parts.length ? parts.join(" · ") : t("ovr.ops.none");
}

type View = { kind: "list" } | { kind: "edit"; o: Override; isNew: boolean } | { kind: "cvr" };

// OverridesDialog lists one scope's overrides (switch, order, edit,
// remove) and opens the editor and the Clash Verge Rev import. all is
// every override, in order: moving uses positions in it.
export function OverridesDialog({
  scope,
  title,
  all,
  patchFields,
  subs,
  onClose,
  onChanged,
}: {
  scope: string;
  title: string;
  all: OverrideInfo[];
  patchFields: string[];
  subs: string[];
  onClose: () => void;
  onChanged: () => void;
}) {
  const { t } = useT();
  const toast = useToast();
  const { refresh } = useApp();
  const undo = useUndoToast(onChanged);
  const [view, setView] = useState<View>({ kind: "list" });
  const [busy, setBusy] = useState<string>();
  const [removing, setRemoving] = useState<{ name: string; res: OverrideChange }>();
  const [enabling, setEnabling] = useState<{ name: string; res: OverrideChange }>();
  const items = all.filter((o) => o.scope === scope);
  const fixed = scope !== SCOPE_ALL;

  const act = async (name: string, f: () => Promise<Change | undefined>) => {
    setBusy(name);
    try {
      const ch = await f();
      if (ch) {
        refresh();
        onChanged();
        await undo(ch);
      }
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(undefined);
    }
  };
  const move = (o: OverrideInfo, dir: -1 | 1) => {
    const i = items.indexOf(o);
    const other = items[i + dir];
    if (!other) return;
    act(o.name, () => api.moveOverride(o.name, all.indexOf(other)));
  };
  // Switching on previews first: an override that turns certificate
  // checks off or sends credentials in the clear is confirmed with its
  // security change shown, as saving it is. Switching off is one click.
  const toggle = async (o: OverrideInfo, v: boolean) => {
    if (!v) return act(o.name, () => api.enableOverride(o.name, false));
    setBusy(o.name);
    let res: OverrideChange;
    try {
      res = await api.enableOverride(o.name, true, true);
    } catch (e) {
      toast.fail(e);
      setBusy(undefined);
      return;
    }
    setBusy(undefined);
    if (securityChange(res.diff)) setEnabling({ name: o.name, res });
    else act(o.name, () => api.enableOverride(o.name, true, false, res.revision));
  };
  const askRemove = async (o: OverrideInfo) => {
    setBusy(o.name);
    try {
      setRemoving({ name: o.name, res: await api.removeOverride(o.name, true) });
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(undefined);
    }
  };

  if (view.kind === "edit")
    return (
      <OverrideEditor
        initial={view.o}
        isNew={view.isNew}
        fixedScope={fixed}
        subs={subs}
        patchFields={patchFields}
        onClose={() => setView({ kind: "list" })}
        onSaved={() => {
          setView({ kind: "list" });
          onChanged();
        }}
      />
    );
  if (view.kind === "cvr")
    return (
      <CVRImport
        scope={scope}
        onClose={() => setView({ kind: "list" })}
        onSaved={() => {
          setView({ kind: "list" });
          onChanged();
        }}
      />
    );
  return (
    <Modal
      wide
      title={title}
      onClose={onClose}
      footer={
        <>
          <button className="btn-ghost me-auto" onClick={() => setView({ kind: "cvr" })}>
            {t("ovr.cvr.open")}
          </button>
          <button className="btn-primary" onClick={() => setView({ kind: "edit", o: { name: "", scope }, isNew: true })}>
            <Plus size={14} /> {t("ovr.new")}
          </button>
        </>
      }
    >
      <p className="mb-3 text-[12px] text-muted">{scope === SCOPE_ALL ? t("ovr.bodyAll") : t("ovr.bodySub")}</p>
      {!items.length && <p className="rounded-lg bg-fg/[0.03] p-3 text-[13px] text-muted">{t("ovr.empty")}</p>}
      <ul className="space-y-2">
        {items.map((o, i) => (
          <li key={o.name} className="rounded-lg border border-line px-3 py-2.5" data-override={o.name}>
            <div className="flex min-w-0 items-center gap-3">
              <Switch label={t("ovr.switch", { name: o.name })} on={on(o)} disabled={!!busy} onChange={(v) => toggle(o, v)} />
              <div className="min-w-0 flex-1">
                <div dir="auto" className="truncate font-medium">{o.name}</div>
                <div className="truncate text-[12px] text-muted">
                  {on(o) ? (o.active ? opsSummary(o, t) : t("ovr.inactive")) : t("ovr.offHint")}
                </div>
              </div>
              {busy === o.name && <Loader2 size={13} className="shrink-0 animate-spin text-muted" />}
              <button className="btn-icon shrink-0 disabled:opacity-40" aria-label={t("ovr.moveUp", { name: o.name })} title={t("ovr.moveUp", { name: o.name })} disabled={!!busy || i === 0} onClick={() => move(o, -1)}>
                <ArrowUp size={14} />
              </button>
              <button className="btn-icon shrink-0 disabled:opacity-40" aria-label={t("ovr.moveDown", { name: o.name })} title={t("ovr.moveDown", { name: o.name })} disabled={!!busy || i === items.length - 1} onClick={() => move(o, 1)}>
                <ArrowDown size={14} />
              </button>
              <button className="btn-icon shrink-0" aria-label={t("ovr.edit", { name: o.name })} title={t("ovr.edit", { name: o.name })} onClick={() => setView({ kind: "edit", o: overrideOf(o), isNew: false })}>
                <Pencil size={14} />
              </button>
              <button className="btn-icon shrink-0 disabled:opacity-40" aria-label={t("ovr.delete", { name: o.name })} title={t("ovr.delete", { name: o.name })} disabled={!!busy} onClick={() => askRemove(o)}>
                <Trash2 size={14} />
              </button>
            </div>
            {!!o.warnings?.length && (
              <ul className="mt-1.5 space-y-0.5 text-[12px]">
                {o.warnings.map((w, j) => (
                  <WarningLine key={j} w={w} />
                ))}
              </ul>
            )}
            {enabling?.name === o.name && (
              <div className="mt-2 rounded-lg bg-fg/[0.03] p-3" role="status" data-enable-preview>
                <div className="mb-2 text-[13px] font-medium">{t("ovr.enableAsk", { name: o.name })}</div>
                <OverrideDiffView diff={enabling.res.diff} />
                <div className="mt-3 flex justify-end gap-2">
                  <button className="btn-ghost" onClick={() => setEnabling(undefined)}>
                    {t("route.cancel")}
                  </button>
                  <button
                    className="btn-primary"
                    disabled={!!busy}
                    onClick={() => {
                      setEnabling(undefined);
                      act(o.name, () => api.enableOverride(o.name, true, false, enabling.res.revision));
                    }}
                  >
                    {t("ovr.enableConfirm")}
                  </button>
                </div>
              </div>
            )}
            {removing?.name === o.name && (
              <div className="mt-2 rounded-lg bg-fg/[0.03] p-3" role="status" data-remove-preview>
                <div className="mb-2 text-[13px] font-medium">{t("ovr.deleteAsk", { name: o.name })}</div>
                <OverrideDiffView diff={removing.res.diff} />
                <div className="mt-3 flex justify-end gap-2">
                  <button className="btn-ghost" onClick={() => setRemoving(undefined)}>
                    {t("route.cancel")}
                  </button>
                  <button
                    className="btn-primary"
                    disabled={!!busy}
                    onClick={() => {
                      setRemoving(undefined);
                      act(o.name, () => api.removeOverride(o.name, false, removing.res.revision));
                    }}
                  >
                    {t("ovr.deleteConfirm")}
                  </button>
                </div>
              </div>
            )}
          </li>
        ))}
      </ul>
    </Modal>
  );
}

// overrideOf is the override as written, without how it applies.
function overrideOf(o: OverrideInfo): Override {
  const { active: _a, warnings: _w, ...rest } = o;
  void _a;
  void _w;
  return rest;
}

// ---- Elsewhere: marks on other pages ----

// OverrideMark is the quiet tag the Lines, Policy groups and Rules pages
// put on what an override added, changed or removed (styled like their
// source tags). With onOpen it is a button that opens the override.
// markShape is that quiet tag's look without its border colour, shared with
// the Lines page's service tags (Unlock.tsx), which need a border that
// stays visible on the current line's tint in dark mode.
export const markShape = "inline-flex items-center gap-1 rounded border px-1 py-px text-[10px] font-medium leading-none text-muted";
const markClass = `${markShape} border-line`;

export function OverrideMark({ text, title, onOpen, tone = "" }: { text: string; title?: string; onOpen?: () => void; tone?: string }) {
  const cls = `${markClass} min-w-[3.5rem] max-w-[20rem] shrink-[4] ${tone}`;
  const body = (
    <>
      <Layers size={9} className="shrink-0" aria-hidden />
      <span className="truncate">{text}</span>
    </>
  );
  if (!onOpen)
    return (
      <span className={cls} title={title ?? text} data-override-mark>
        {body}
      </span>
    );
  return (
    <button
      type="button"
      className={`${cls} hover:border-fg/25 hover:text-fg`}
      title={title ?? text}
      data-override-mark
      onClick={(e) => {
        e.stopPropagation();
        onOpen();
      }}
      onKeyDown={(e) => e.stopPropagation()}
    >
      {body}
    </button>
  );
}

// nodeMarks are the tags of a node an override added or changed: the
// title lists the fields each override changed (names, never values).
export function nodeMarks(n: NodeInfo | undefined, t: T): { name: string; text: string; title: string }[] {
  if (!n) return [];
  const out: { name: string; text: string; title: string }[] = [];
  if (n.added_by) out.push({ name: n.added_by, text: t("ovr.mark.added", { name: n.added_by }), title: t("ovr.mark.open", { name: n.added_by }) });
  const changed = n.changed_by ?? [];
  if (changed.length)
    out.push({
      name: changed[0].override,
      text: t("ovr.mark.changed", { names: changed.map((c) => c.override).join(", ") }),
      title: changed.map((c) => t("ovr.mark.changedFields", { name: c.override, fields: c.fields.join(", ") })).join("\n"),
    });
  return out;
}

// EditOverride opens override name's editor from another page: it loads
// what the editor needs (the override, its fields, the subscriptions).
export function EditOverride({ name, onClose, onSaved }: { name: string; onClose: () => void; onSaved?: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const [ctx, setCtx] = useState<{ o: OverrideInfo; patchFields: string[]; subs: string[] }>();
  useEffect(() => {
    let live = true;
    Promise.all([api.overrides(), api.subscriptions()]).then(
      ([list, subs]) => {
        if (!live) return;
        const o = list.overrides.find((x) => x.name === name);
        if (!o) {
          toast.fail(new Error(t("ovr.mark.notFound", { name })));
          onClose();
          return;
        }
        setCtx({ o, patchFields: list.patch_fields, subs: subs.map((s) => s.name) });
      },
      (e) => {
        if (!live) return;
        toast.fail(e);
        onClose();
      },
    );
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [name]);
  if (!ctx) return null;
  return (
    <OverrideEditor
      initial={overrideOf(ctx.o)}
      isNew={false}
      fixedScope={ctx.o.scope !== SCOPE_ALL}
      subs={ctx.subs}
      patchFields={ctx.patchFields}
      onClose={onClose}
      onSaved={() => {
        onClose();
        onSaved?.();
      }}
    />
  );
}
