import { Fragment, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ArrowUp, Check, ChevronRight, History, KeyRound, Lock, MessageSquarePlus, Settings2, Sparkles, Square, Trash2, TriangleAlert } from "lucide-react";
import { api, LinkerError, type AssistantEvent, type AssistantInfo, type AssistantProposal, type AssistantConversationInfo, type Change } from "../api";
import { useT, dateLocale, type Key, type T } from "../i18n";
import { changeText, errorText, proposedText, reasonText } from "../errors";
import { Modal, PageLoad, Segmented, useToast } from "./ui";
import { useApp } from "../state";

// The built-in AI assistant (docs/assistant.md): a chat that reads Linker
// with the same tools as MCP and turns every change into a card the person
// applies. Nothing here applies a change without a click.

const convKey = "linker.assistant.conversation";
const readConv = () => {
  try {
    return localStorage.getItem(convKey) ?? "";
  } catch {
    return "";
  }
};
const saveConv = (id: string) => {
  try {
    if (id) localStorage.setItem(convKey, id);
    else localStorage.removeItem(convKey);
  } catch {
    // a private window: the chat just starts fresh next time
  }
};

// askAssistant opens the assistant with a question filled in (not sent):
// other pages offer "Ask the assistant" with what they show.
let pendingPrefill = "";
export function askAssistant(text: string) {
  pendingPrefill = text;
  // The page remembers its tab (pages/Agents.tsx): this is for the chat.
  try {
    localStorage.setItem("linker.assistant.tab", "chat");
  } catch {
    // without storage the page opens on the chat anyway
  }
  window.dispatchEvent(new CustomEvent("linker-go", { detail: "agents" }));
  window.dispatchEvent(new CustomEvent("linker-assistant-prefill"));
}

const known = (t: T, key: string, args?: Record<string, string | number>) => {
  const s = t(key as Key, args);
  return s === key ? undefined : s;
};

const money = (n?: number) => (n === undefined ? "" : n < 0.01 ? n.toFixed(3) : n.toFixed(2));

// ---- Minimal Markdown: paragraphs, lists, `code` and **bold**, as React
// elements (never HTML from the model). ----

function inline(s: string): ReactNode[] {
  const out: ReactNode[] = [];
  const re = /(`[^`]+`|\*\*[^*]+\*\*)/g;
  let last = 0;
  let m: RegExpExecArray | null;
  let i = 0;
  while ((m = re.exec(s))) {
    if (m.index > last) out.push(s.slice(last, m.index));
    const tok = m[0];
    if (tok.startsWith("`")) out.push(<code key={i++} className="selectable rounded bg-fg/[0.06] px-1 font-mono text-[12px]">{tok.slice(1, -1)}</code>);
    else out.push(<strong key={i++} className="font-semibold">{tok.slice(2, -2)}</strong>);
    last = m.index + tok.length;
  }
  if (last < s.length) out.push(s.slice(last));
  return out;
}

export function Markdownish({ text }: { text: string }) {
  const blocks = text.replace(/\r/g, "").split(/\n{2,}/);
  return (
    <div className="selectable space-y-2 text-[13px] leading-relaxed">
      {blocks.map((b, bi) => {
        const lines = b.split("\n").filter((l) => l.trim() !== "");
        const isList = lines.length > 0 && lines.every((l) => /^\s*([-*•]|\d+[.)])\s+/.test(l));
        if (isList) {
          const ordered = /^\s*\d/.test(lines[0]);
          const items = lines.map((l, li) => <li key={li}>{inline(l.replace(/^\s*([-*•]|\d+[.)])\s+/, ""))}</li>);
          return ordered ? (
            <ol key={bi} className="list-decimal space-y-0.5 ps-5">
              {items}
            </ol>
          ) : (
            <ul key={bi} className="list-disc space-y-0.5 ps-5">
              {items}
            </ul>
          );
        }
        const heading = lines.length === 1 && /^#{1,4}\s+/.test(lines[0]);
        if (heading) return <p key={bi} className="font-semibold">{inline(lines[0].replace(/^#{1,4}\s+/, ""))}</p>;
        return (
          <p key={bi}>
            {lines.map((l, li) => (
              <Fragment key={li}>
                {li > 0 && <br />}
                {inline(l)}
              </Fragment>
            ))}
          </p>
        );
      })}
    </div>
  );
}

// ---- Setup ----

function SetupCard({ info, onSaved, onClose }: { info: AssistantInfo; onSaved: () => void; onClose?: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const [provider, setProvider] = useState<string>(info.provider || "anthropic");
  const anthropicModels = info.models.filter((m) => m.provider === "anthropic");
  const [model, setModel] = useState(info.provider === provider ? info.model : "");
  const [baseURL, setBaseURL] = useState(info.base_url && info.base_url !== "https://api.openai.com/v1" ? info.base_url : "");
  const [key, setKey] = useState("");
  const [budget, setBudget] = useState(info.budget_usd_month ? String(info.budget_usd_month) : "");
  const [busy, setBusy] = useState(false);
  const keySet = !!info.key_sets?.[provider];
  const cc = provider === "claude-code";
  const claude = info.delegates?.find((d) => d.kind === "claude-code");
  const pickModel = provider === "anthropic" ? model || anthropicModels.find((m) => m.default)?.id || "" : cc ? model || "default" : model;

  const check = async () => {
    if (!key.trim()) return;
    setBusy(true);
    try {
      if (provider !== info.provider || (provider === "openai" && (pickModel !== info.model || baseURL !== (info.base_url ?? "")))) {
        await api.setAssistant({ provider, model: pickModel, base_url: provider === "openai" ? baseURL : undefined });
      }
      await api.setAssistantKey(provider, key.trim(), true);
      toast.ok(t("chg.assistant.key_ok"));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const save = async () => {
    setBusy(true);
    try {
      const b = budget.trim() === "" ? 0 : Number(budget);
      if (Number.isNaN(b) || b < 0) throw new Error(t("asst.budgetBad"));
      await api.setAssistant({ provider, model: pickModel, base_url: provider === "openai" ? baseURL.trim() : undefined, budget_usd_month: cc ? undefined : b, enabled: true });
      if (key.trim()) await api.setAssistantKey(provider, key.trim());
      setKey("");
      toast.ok(t("chg.assistant.saved"));
      onSaved();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const canSave = !busy && !!pickModel && (cc ? !!claude : keySet || !!key.trim() || (provider === "openai" && !!baseURL.trim()));

  return (
    <section className="card p-5">
      <div className="flex items-center gap-2">
        <Sparkles size={16} className="text-accent" />
        <h2 className="text-[15px] font-semibold">{t("asst.setupTitle")}</h2>
      </div>
      {!cc && <p className="mt-1 text-[12px] text-muted">{t("asst.setupBody")}</p>}
      <div className="mt-4 space-y-3">
        <Segmented
          value={provider}
          options={[
            { value: "anthropic", label: t("asst.providerAnthropic") },
            { value: "openai", label: t("asst.providerOpenAI") },
            // Offered where Claude Code is found, or already chosen.
            ...(claude || info.provider === "claude-code" ? [{ value: "claude-code", label: t("asst.providerClaudeCode") }] : []),
          ]}
          onChange={(v) => {
            setProvider(v);
            setModel(info.provider === v ? info.model : "");
          }}
        />
        {cc && (
          <div className="text-[12px]">
            <p className="text-muted">{t("asst.cc.body")}</p>
            {claude ? (
              <p className="selectable mt-1 break-all font-mono text-[11px] text-muted">{t("asst.cc.found", { path: claude.path })}</p>
            ) : (
              <p className="mt-1 text-bad">{t("asst.cc.missing")}</p>
            )}
          </div>
        )}
        {provider === "openai" && (
          <label className="block">
            <span className="text-[12px] text-muted">{t("asst.baseURL")}</span>
            <input className="field mt-1 w-full font-mono text-[12px]" value={baseURL} onChange={(e) => setBaseURL(e.target.value)} placeholder="https://api.openai.com/v1" spellCheck={false} />
            <span className="mt-1 block text-[11px] text-muted">{t("asst.baseURLHint")}</span>
          </label>
        )}
        <label className="block">
          <span className="text-[12px] text-muted">{t("asst.model")}</span>
          {cc ? (
            <select className="field mt-1 w-full" value={pickModel} onChange={(e) => setModel(e.target.value)}>
              <option value="default">{t("asst.cc.modelDefault")}</option>
              <option value="sonnet">Sonnet</option>
              <option value="opus">Opus</option>
              <option value="haiku">Haiku</option>
            </select>
          ) : provider === "anthropic" ? (
            <select className="field mt-1 w-full" value={pickModel} onChange={(e) => setModel(e.target.value)}>
              {anthropicModels.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name} · ${m.input_usd_mtok} / ${m.output_usd_mtok} {t("asst.perMTok")}
                </option>
              ))}
            </select>
          ) : (
            <>
              <input className="field mt-1 w-full font-mono text-[12px]" value={model} onChange={(e) => setModel(e.target.value)} placeholder="deepseek-chat" spellCheck={false} />
              <span className="mt-1 block text-[11px] text-muted">{t("asst.modelHint")}</span>
            </>
          )}
        </label>
        {!cc && (
          <>
            <label className="block">
              <span className="text-[12px] text-muted">{t("asst.key")}</span>
              <input
                className="field mt-1 w-full font-mono text-[12px]"
                type="password"
                autoComplete="off"
                value={key}
                onChange={(e) => setKey(e.target.value)}
                placeholder={keySet ? t("asst.keySaved") : provider === "openai" ? t("asst.keyOptional") : t("asst.keyPlaceholder")}
              />
              <span className="mt-1 flex items-center gap-1 text-[11px] text-muted">
                <Lock size={11} /> {t("asst.keyStore")}
              </span>
            </label>
            <label className="block">
              <span className="text-[12px] text-muted">{t("asst.budget")}</span>
              <input className="field mt-1 w-40" inputMode="decimal" value={budget} onChange={(e) => setBudget(e.target.value)} placeholder="—" />
              <span className="mt-1 block text-[11px] text-muted">{t("asst.budgetHint")}</span>
            </label>
          </>
        )}
      </div>
      <p className="mt-4 border-s-[3px] border-s-accent ps-3 text-[12px] text-muted">{t(cc ? "asst.cc.privacy" : "asst.privacy")}</p>
      <div className="mt-4 flex flex-wrap items-center justify-end gap-2">
        {keySet && !cc && (
          <button
            className="btn-ghost me-auto"
            disabled={busy}
            onClick={async () => {
              try {
                await api.removeAssistantKey(provider);
                toast.ok(t("chg.assistant.key_removed"));
                onSaved();
              } catch (e) {
                toast.fail(e);
              }
            }}
          >
            <KeyRound size={13} /> {t("asst.removeKey")}
          </button>
        )}
        {onClose && (
          <button className="btn-ghost" onClick={onClose}>
            {t("asst.cancel")}
          </button>
        )}
        {!cc && (
          <button className="btn-ghost" disabled={busy || !key.trim()} onClick={check}>
            {t("asst.checkKey")}
          </button>
        )}
        <button className="btn-primary" disabled={!canSave} onClick={save}>
          {t("asst.save")}
        </button>
      </div>
    </section>
  );
}

// ---- Proposal card ----

function ProposalCard({ p, primary, onDone }: { p: AssistantProposal; primary: boolean; onDone: (p: AssistantProposal) => void }) {
  const { t, lang } = useT();
  const toast = useToast();
  const { refresh } = useApp();
  const [busy, setBusy] = useState(false);
  // Past tense only once applied; until then the card says what Apply will do.
  const titleChange = { summary: p.title, summary_code: p.title_code, summary_args: p.title_args };
  const title = p.status === "applied" ? (p.title_code ? changeText(titleChange, t) : p.title) : proposedText(titleChange, t);
  const destructive = p.class === "destructive";
  const changes = p.preview?.changes ?? [];
  const warnings = p.preview?.warnings ?? [];
  const actions: Record<string, string> = { add: t("asst.act.add"), remove: t("asst.act.remove"), update: t("asst.act.update"), move: t("asst.act.move") };

  const apply = async () => {
    setBusy(true);
    try {
      const r = await api.applyProposal(p.id);
      onDone(r.proposal);
      refresh();
      toast.ok(r.result ? changeText(r.result as Change, t) : t("asst.card.applied"));
    } catch (e) {
      // A fresh preview (settings changed meanwhile) arrives with the conversation.
      toast.fail(e);
      onDone(p);
    } finally {
      setBusy(false);
    }
  };
  const reject = async () => {
    setBusy(true);
    try {
      onDone(await api.rejectProposal(p.id));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const undo = async () => {
    if (!p.backup_id) return;
    setBusy(true);
    try {
      const pv = await api.previewRestore({ backup_id: p.backup_id, expect_revision: (p.result as Change | undefined)?.revision });
      if (!pv.can_apply) throw new Error(pv.issues.join("; ") || t("ovr.undoFailed"));
      await api.restoreBackup(pv.preview_id);
      toast.ok(t("asst.undone"));
      refresh();
    } catch (e) {
      toast.fail(e instanceof LinkerError && e.body.error === "conflict" ? new Error(t("ovr.undoChanged")) : e);
    } finally {
      setBusy(false);
    }
  };

  const edge = p.status === "pending" ? (destructive ? "border-s-bad" : "border-s-accent") : p.status === "failed" ? "border-s-bad" : "border-s-line";
  return (
    <div className={`card border-s-[3px] ${edge} p-4`} data-proposal={p.id}>
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <div className="text-[13px] font-semibold">{title}</div>
          {changes.length > 0 && (
            <ul className="mt-2 space-y-0.5 text-[12px]">
              {changes.slice(0, 8).map((c, i) => (
                <li key={i} className="flex gap-2">
                  <span className={`w-14 shrink-0 ${c.action === "remove" ? "text-bad" : c.action === "add" ? "text-good" : "text-muted"}`}>{actions[c.action] ?? c.action}</span>
                  <span className="selectable min-w-0 truncate font-mono text-[11px]">{c.name}</span>
                </li>
              ))}
              {changes.length > 8 && <li className="text-muted">{t("asst.card.more", { n: changes.length - 8 + (p.preview?.changes_more ?? 0) })}</li>}
            </ul>
          )}
          {!p.dry_run && (
            <div className="mt-2 text-[12px] text-muted">
              {t("asst.card.noPreview")}
              <code className="selectable mt-1 block whitespace-pre-wrap break-all rounded bg-fg/[0.04] px-2 py-1 font-mono text-[11px]">{JSON.stringify(p.args)}</code>
            </div>
          )}
          {warnings.map((w, i) => (
            <p key={i} className="mt-2 flex gap-1.5 text-[12px] text-warn">
              <TriangleAlert size={13} className="mt-0.5 shrink-0" /> {w}
            </p>
          ))}
          {p.untrusted && destructive && p.status === "pending" && <p className="mt-2 text-[12px] text-warn">{t("asst.card.untrusted")}</p>}
          {p.status === "failed" && p.error && <p className="mt-2 text-[12px] text-bad">{errorText(p.error, t).text}</p>}
        </div>
      </div>
      <div className="mt-3 flex flex-wrap items-center justify-end gap-2">
        {p.status === "pending" && (
          <>
            <button className="btn-ghost" disabled={busy} onClick={reject}>
              {t("asst.card.notNow")}
            </button>
            <button className={destructive ? "btn bg-bad text-white hover:bg-bad/90" : primary ? "btn-primary" : "btn-ghost"} disabled={busy} onClick={apply}>
              {destructive ? t("asst.card.applyDestructive") : t("asst.card.apply")}
            </button>
          </>
        )}
        {p.status === "applied" && (
          <>
            <span className="me-auto flex items-center gap-1 text-[12px] text-good">
              <Check size={13} /> {t("asst.card.applied")}
              {p.done_at && <span className="text-muted"> · {new Date(p.done_at).toLocaleTimeString(dateLocale(lang))}</span>}
            </span>
            {p.backup_id && (
              <button className="btn-ghost" disabled={busy} onClick={undo}>
                {t("ovr.undo")}
              </button>
            )}
          </>
        )}
        {(p.status === "rejected" || p.status === "expired") && <span className="me-auto text-[12px] text-muted">{t(p.status === "rejected" ? "asst.card.rejected" : "asst.card.expired")}</span>}
        {p.status === "failed" && <span className="me-auto text-[12px] text-bad">{t("asst.card.failed")}</span>}
      </div>
    </div>
  );
}

// ---- Tool steps ----

const toolPhrases = ["status", "explain_route", "list_requests", "list_connections", "get_delays", "test_latency", "list_groups", "list_nodes", "list_rules", "list_sites", "list_apps", "get_network", "list_subscriptions", "preview_subscription", "get_logs", "list_profile_backups", "find_tools"];

function toolLabel(name: string, t: T) {
  return (toolPhrases.includes(name) && known(t, `asst.tool.${name}`)) || t("asst.tool.other", { name });
}

function Steps({ events }: { events: AssistantEvent[] }) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  const running = events.some((e) => e.tool?.status === "running");
  const list = (
    <ul className="space-y-0.5">
      {events.map((e) => (
        <li key={e.id} className={`flex items-center gap-1.5 text-[12px] ${e.tool?.status === "error" ? "text-bad" : "text-muted"}`} title={e.tool?.error}>
          <span className={`h-1.5 w-1.5 rounded-full ${e.tool?.status === "running" ? "animate-pulse bg-accent" : e.tool?.status === "error" ? "bg-bad" : "bg-fg/25"}`} />
          {toolLabel(e.tool?.name ?? "", t)}
        </li>
      ))}
    </ul>
  );
  if (events.length <= 3) return list;
  return (
    <div>
      <button className="flex items-center gap-1 text-[12px] text-muted hover:text-fg" onClick={() => setOpen(!open)} aria-expanded={open}>
        <ChevronRight size={12} className={`transition-transform ${open ? "rotate-90" : ""}`} />
        {running ? t("asst.stepsRunning", { n: events.length }) : t("asst.steps", { n: events.length })}
      </button>
      {open && <div className="mt-1 ps-4">{list}</div>}
    </div>
  );
}

// ---- The chat ----

type Row = { kind: "event"; ev: AssistantEvent } | { kind: "steps"; evs: AssistantEvent[] };

function rows(events: AssistantEvent[]): Row[] {
  const out: Row[] = [];
  for (const ev of events) {
    if (ev.type === "usage" || ev.type === "done") continue;
    if (ev.type === "tool") {
      const last = out[out.length - 1];
      if (last?.kind === "steps") last.evs.push(ev);
      else out.push({ kind: "steps", evs: [ev] });
      continue;
    }
    out.push({ kind: "event", ev });
  }
  return out;
}

function LANOff() {
  const { t } = useT();
  return (
    <div className="card p-5 text-[13px] text-muted">
      {t("asst.lanOff")}
      <code className="selectable mt-2 block rounded-lg bg-fg/[0.04] px-3 py-2 font-mono text-[12px] text-fg">linker assistant set --lan-web</code>
    </div>
  );
}

function HistoryDialog({ current, onPick, onClose }: { current: string; onPick: (id: string) => void; onClose: () => void }) {
  const { t, lang } = useT();
  const toast = useToast();
  const [list, setList] = useState<AssistantConversationInfo[]>();
  const load = useCallback(() => api.assistantConversations().then(setList, toast.fail), [toast.fail]);
  useEffect(() => {
    load();
  }, [load]);
  return (
    <Modal
      title={t("asst.history")}
      onClose={onClose}
      footer={
        list && list.length > 0 ? (
          <button
            className="btn-ghost text-bad"
            onClick={async () => {
              await api.removeAssistantConversation("all").catch(toast.fail);
              onPick("");
              load();
            }}
          >
            <Trash2 size={13} /> {t("asst.deleteAll")}
          </button>
        ) : undefined
      }
    >
      {!list ? (
        <p className="text-[13px] text-muted">{t("page.loading")}</p>
      ) : list.length === 0 ? (
        <p className="text-[13px] text-muted">{t("asst.historyEmpty")}</p>
      ) : (
        <ul className="-mx-2 divide-y divide-line/60">
          {list.map((c) => (
            <li key={c.id} className="group flex items-center gap-2 px-2 py-2">
              <button className={`min-w-0 flex-1 text-start ${c.id === current ? "font-semibold" : ""}`} onClick={() => onPick(c.id)}>
                <span dir="auto" className="block truncate text-[13px]">{c.title || "—"}</span>
                <span className="text-[11px] text-muted">
                  {new Date(c.updated_at).toLocaleString(dateLocale(lang))}
                  {c.pending > 0 && <span className="text-accent"> · {t("asst.pending", { n: c.pending })}</span>}
                </span>
              </button>
              <button
                className="btn-icon opacity-0 group-hover:opacity-100"
                aria-label={t("asst.deleteChat")}
                onClick={async () => {
                  await api.removeAssistantConversation(c.id).catch(toast.fail);
                  if (c.id === current) onPick("");
                  load();
                }}
              >
                <Trash2 size={13} />
              </button>
            </li>
          ))}
        </ul>
      )}
    </Modal>
  );
}

export function AssistantChat({ web }: { web?: boolean }) {
  const { t, lang } = useT();
  const toast = useToast();
  const [info, setInfo] = useState<AssistantInfo>();
  const [infoErr, setInfoErr] = useState<unknown>();
  const [conv, setConv] = useState(readConv);
  const [events, setEvents] = useState<Map<number, AssistantEvent>>(new Map());
  const [running, setRunning] = useState(false);
  const [follow, setFollow] = useState(0); // bumped to start following again
  const [text, setText] = useState("");
  const [handles, setHandles] = useState(0);
  const [settings, setSettings] = useState(false);
  const [history, setHistory] = useState(false);
  const seqRef = useRef(0);
  const scroller = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);

  const loadInfo = useCallback(() => api.assistant().then((i) => (setInfo(i), setInfoErr(undefined)), setInfoErr), []);
  useEffect(() => {
    loadInfo();
  }, [loadInfo]);

  // Text from another page's "Ask the assistant".
  useEffect(() => {
    const take = () => {
      if (pendingPrefill) {
        setText(pendingPrefill);
        pendingPrefill = "";
        setTimeout(() => input.current?.focus(), 50);
      }
    };
    take();
    window.addEventListener("linker-assistant-prefill", take);
    return () => window.removeEventListener("linker-assistant-prefill", take);
  }, []);

  const merge = useCallback((evs: AssistantEvent[]) => {
    if (!evs.length) return;
    setEvents((m) => {
      const n = new Map(m);
      for (const e of evs) n.set(e.id, e);
      return n;
    });
  }, []);

  // Follow the conversation: load it, then long-poll while an answer runs.
  useEffect(() => {
    if (!conv) return;
    let stop = false;
    (async () => {
      let first = seqRef.current === 0;
      while (!stop) {
        try {
          const c = await api.assistantConversation(conv, seqRef.current, first ? 0 : 25);
          if (stop) return;
          first = false;
          merge(c.events);
          seqRef.current = Math.max(seqRef.current, c.seq);
          setRunning(c.running);
          if (!c.running) {
            loadInfo();
            return;
          }
        } catch (e) {
          if (stop) return;
          if (e instanceof LinkerError && e.body.error === "not_found") {
            saveConv("");
            setConv("");
            return;
          }
          await new Promise((r) => setTimeout(r, 2000));
        }
      }
    })();
    return () => {
      stop = true;
    };
  }, [conv, follow, merge, loadInfo]);

  const list = useMemo(() => [...events.values()].sort((a, b) => a.id - b.id), [events]);
  // Keep the newest in view while an answer streams.
  useEffect(() => {
    const el = scroller.current;
    if (el && el.scrollHeight - el.scrollTop - el.clientHeight < 240) el.scrollTop = el.scrollHeight;
  }, [list]);

  const newChat = () => {
    saveConv("");
    setConv("");
    setEvents(new Map());
    seqRef.current = 0;
    setRunning(false);
    setHandles(0);
    input.current?.focus();
  };
  const open = (id: string) => {
    setHistory(false);
    if (!id) return newChat();
    saveConv(id);
    setEvents(new Map());
    seqRef.current = 0;
    setConv(id);
  };

  const send = async (msg = text) => {
    const m = msg.trim();
    if (!m || running) return;
    try {
      const r = await api.askAssistant(m, lang, conv || undefined);
      setText("");
      setHandles(r.handles ?? 0);
      if (r.conversation !== conv) {
        saveConv(r.conversation);
        setEvents(new Map());
        seqRef.current = 0;
        setConv(r.conversation);
      }
      setRunning(true);
      setFollow((n) => n + 1);
    } catch (e) {
      if (e instanceof LinkerError && e.body.reason_code === "assistant.model_changed") {
        newChat();
        toast.fail(e);
        return;
      }
      toast.fail(e);
    }
  };

  const onProposal = (p: AssistantProposal) => {
    setEvents((m) => {
      const n = new Map(m);
      for (const [id, e] of n) if (e.proposal?.id === p.id) n.set(id, { ...e, proposal: p });
      return n;
    });
    setFollow((n) => n + 1); // the note and any fresh preview
  };

  if (!info) {
    if (infoErr instanceof LinkerError && infoErr.body.reason_code === "assistant.lan_off") return <LANOff />;
    return infoErr ? (
      <div className="card p-5 text-[13px]">
        {errorText((infoErr as LinkerError).body ?? { error: "internal", message: String(infoErr), retryable: true }, t).text}
      </div>
    ) : (
      <PageLoad shape="rows" onRetry={loadInfo} />
    );
  }
  if (web && !info.lan_web) return <LANOff />;
  if (!info.ready || settings)
    return (
      <SetupCard
        info={info}
        onSaved={() => {
          setSettings(false);
          loadInfo();
        }}
        onClose={info.ready ? () => setSettings(false) : undefined}
      />
    );

  const pendingIds = list.filter((e) => e.proposal?.status === "pending").map((e) => e.proposal!.id);
  const newestPending = pendingIds[pendingIds.length - 1];
  const examples = [t("asst.ex1"), t("asst.ex2"), t("asst.ex3"), t("asst.ex4")];
  const modelName =
    info.provider === "claude-code"
      ? `${t("asst.providerClaudeCode")} · ${info.model === "default" || !info.model ? t("asst.cc.modelDefault") : info.model}`
      : (info.models.find((m) => m.id === info.model)?.name ?? info.model);

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="mb-3 flex items-center justify-end gap-2">
        <button className="btn-ghost" onClick={() => setHistory(true)}>
          <History size={13} /> {t("asst.history")}
        </button>
        <button className="btn-ghost" onClick={newChat} disabled={!conv && list.length === 0}>
          <MessageSquarePlus size={13} /> {t("asst.newChat")}
        </button>
        <button className="btn-icon" aria-label={t("asst.settings")} title={t("asst.settings")} onClick={() => setSettings(true)}>
          <Settings2 size={15} />
        </button>
      </div>
      <div ref={scroller} className="min-h-0 flex-1 space-y-4 overflow-y-auto pb-4" aria-live="polite">
        {list.length === 0 ? (
          <div className="card flex flex-col items-center gap-3 px-6 py-10 text-center">
            <Sparkles size={28} className="text-muted" />
            <div className="text-[14px] font-semibold">{t("asst.empty")}</div>
            <div className="flex max-w-xl flex-wrap justify-center gap-2">
              {examples.map((x) => (
                <button key={x} className="btn-ghost h-auto py-1.5 text-[12px]" onClick={() => send(x)}>
                  {x}
                </button>
              ))}
            </div>
          </div>
        ) : (
          rows(list).map((r, i) => {
            if (r.kind === "steps") return <Steps key={`s${r.evs[0].id}`} events={r.evs} />;
            const ev = r.ev;
            switch (ev.type) {
              case "user":
                return (
                  <div key={ev.id} className="flex justify-end">
                    <div className="card selectable max-w-[80%] whitespace-pre-wrap px-3.5 py-2 text-[13px]">{ev.text}</div>
                  </div>
                );
              case "text":
                return <Markdownish key={ev.id} text={ev.text ?? ""} />;
              case "proposal":
                return ev.proposal ? <ProposalCard key={ev.id} p={ev.proposal} primary={ev.proposal.id === newestPending} onDone={onProposal} /> : null;
              case "note": {
                const key = ev.code === "assistant.applied" ? "asst.note.applied" : ev.code === "assistant.failed" ? "asst.note.failed" : "asst.note.rejected";
                return (
                  <p key={ev.id} className="text-center text-[11px] text-muted">
                    {t(key as Key)}
                  </p>
                );
              }
              case "error": {
                const h = reasonText(ev.code, ev.args, ev.message ?? "", t) ?? { text: ev.message ?? "", hint: undefined };
                return (
                  <div key={ev.id} className="card border-s-[3px] border-s-bad px-4 py-3" role="alert">
                    <div className="text-[13px] font-medium text-bad">{h.text}</div>
                    {h.hint && <div className="mt-0.5 text-[12px] text-muted">{h.hint}</div>}
                    {(ev.code === "assistant.key_invalid" || ev.code === "assistant.not_setup") && (
                      <button className="btn-ghost mt-2 h-7 text-[12px]" onClick={() => setSettings(true)}>
                        {t("asst.settings")}
                      </button>
                    )}
                  </div>
                );
              }
            }
            return <Fragment key={`x${i}`} />;
          })
        )}
        {running && !list.some((e) => e.type === "text" && e.id === Math.max(...list.map((x) => x.id))) && (
          <p className="flex items-center gap-1.5 text-[12px] text-muted" role="status">
            <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-accent" /> {t("asst.thinking")}
          </p>
        )}
      </div>
      <div className="shrink-0">
        {handles > 0 && (
          <p className="mb-1 flex items-center gap-1 text-[11px] text-muted">
            <Lock size={11} /> {t("asst.handles", { n: handles })}
          </p>
        )}
        <div className="card flex items-end gap-2 p-2 focus-within:ring-2 focus-within:ring-accent/30">
          <textarea
            ref={input}
            className="max-h-[7.5rem] min-h-[2rem] flex-1 resize-none bg-transparent px-2 py-1.5 text-[13px] outline-none focus:ring-0"
            rows={Math.min(5, Math.max(1, text.split("\n").length))}
            value={text}
            placeholder={t("asst.placeholder")}
            aria-label={t("asst.placeholder")}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                send();
              }
            }}
          />
          {running ? (
            <button className="btn-ghost h-8" onClick={() => conv && api.cancelAssistant(conv).catch(toast.fail)}>
              <Square size={12} /> {t("asst.stop")}
            </button>
          ) : (
            <button className="btn-primary h-8 w-8 justify-center px-0" disabled={!text.trim()} onClick={() => send()} aria-label={t("asst.send")} title={t("asst.send")}>
              <ArrowUp size={15} />
            </button>
          )}
        </div>
        <button className="mt-1.5 text-[11px] text-muted hover:text-fg" onClick={() => setSettings(true)}>
          {modelName}
          {info.usage.cost_estimate ? ` · ${t("asst.month", { cost: money(info.usage.cost_estimate) })}` : ""}
          {info.budget_usd_month ? ` · ${t("asst.budgetOf", { budget: money(info.budget_usd_month) })}` : ""}
        </button>
      </div>
      {history && <HistoryDialog current={conv} onPick={open} onClose={() => setHistory(false)} />}
    </div>
  );
}
