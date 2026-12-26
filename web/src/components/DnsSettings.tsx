import { useState } from "react";
import { ChevronDown, ChevronRight, Pencil, Plus, Search, X } from "lucide-react";
import { api, type DNSPolicy, type DNSServer, type DNSQueryResult, type Settings } from "../api";
import { useT, type Key, type T } from "../i18n";
import { Segmented, useToast } from "./ui";

type Save = (patch: Partial<Settings>) => Promise<boolean>;

// Collapsible is a settings row whose list opens below it: hosts and
// per-domain lists can be long, so they start closed and show a count.
function Collapsible({ title, hint, count, children }: { title: string; hint: React.ReactNode; count: number; children: React.ReactNode }) {
  const { t } = useT();
  const [open, setOpen] = useState(false);
  return (
    <div className="border-b border-line/60 last:border-0">
      <button
        className="flex w-full items-center justify-between gap-6 px-5 py-3.5 text-start hover:bg-fg/[0.02]"
        onClick={() => setOpen(!open)}
        aria-expanded={open}
      >
        <div className="min-w-0">
          <div className="font-medium">{title}</div>
          <div className="mt-0.5 text-[12px] text-muted">{hint}</div>
        </div>
        <div className="flex shrink-0 items-center gap-1.5 text-[12px] text-muted">
          {t("set.dns.count", { n: count })}
          {open ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
        </div>
      </button>
      {open && <div className="px-5 pb-4">{children}</div>}
    </div>
  );
}

// Pairs edits a list of two-column entries: existing ones with a remove
// button, and a row to add one.
function Pairs({
  rows,
  heads,
  placeholders,
  resolvers,
  busy,
  onRemove,
  onAdd,
}: {
  rows: [string, string][];
  heads: [string, string];
  placeholders: [string, string];
  resolvers?: DNSServer[];
  busy: boolean;
  onRemove: (i: number) => void;
  onAdd: (a: string, b: string, resolver: string) => Promise<boolean>;
}) {
  const { t } = useT();
  const [a, setA] = useState("");
  const [b, setB] = useState("");
  const [chosen, setChosen] = useState("");
  const ready = !!(a.trim() && (chosen || b.trim()));
  const add = async () => {
    if (busy || !ready) return;
    if (await onAdd(a.trim(), b.trim(), chosen)) {
      setA("");
      setB("");
      setChosen("");
    }
  };
  return (
    <div className="overflow-hidden rounded-lg border border-line">
      <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_2rem] gap-3 border-b border-line bg-fg/[0.03] px-3 py-1.5 text-[11px] font-medium uppercase tracking-wide text-muted">
        <div>{heads[0]}</div>
        <div>{heads[1]}</div>
        <div />
      </div>
      {rows.map(([x, y], i) => (
        <div key={x + i} className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_2rem] items-center gap-3 border-b border-line/60 px-3 py-1.5 font-mono text-[12px]">
          <div className="truncate" title={x}>{x}</div>
          <div className="truncate text-muted" title={y}>{y}</div>
          <button className="btn-icon h-7 w-7" disabled={busy} onClick={() => onRemove(i)} aria-label={t("set.dns.remove", { name: x })} title={t("set.dns.remove", { name: x })}>
            <X size={13} />
          </button>
        </div>
      ))}
      <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_2rem] items-center gap-3 px-3 py-2">
        <input className="field w-full font-mono text-[12px]" value={a} placeholder={placeholders[0]} aria-label={heads[0]} spellCheck={false}
          onChange={(e) => setA(e.target.value)} onKeyDown={(e) => e.key === "Enter" && add()} />
        <div className="grid min-w-0 gap-1">
          {!!resolvers?.length && (
            <select className="field w-full text-[12px]" value={chosen} aria-label={t("set.dns.resolver.choice")} onChange={(e) => setChosen(e.target.value)}>
              <option value="">{t("set.dns.resolver.address")}</option>
              {resolvers.map((r) => <option key={r.name} value={r.name}>{r.name} · {r.via}</option>)}
            </select>
          )}
          {!chosen && <input className="field w-full font-mono text-[12px]" value={b} placeholder={placeholders[1]} aria-label={heads[1]} spellCheck={false}
            onChange={(e) => setB(e.target.value)} onKeyDown={(e) => e.key === "Enter" && add()} />}
        </div>
        <button className="btn-icon h-7 w-7" disabled={busy || !ready} onClick={add} aria-label={t("set.dns.add")} title={t("set.dns.add")}>
          <Plus size={14} />
        </button>
      </div>
    </div>
  );
}

export function DnsHosts({ s, save, busy }: { s: Settings; save: Save; busy: boolean }) {
  const { t } = useT();
  const hosts = s.dns_hosts ?? {};
  const names = Object.keys(hosts).sort();
  const rows = names.map((n): [string, string] => [n, hosts[n].join(", ")]);
  return (
    <Collapsible title={t("set.dns.hosts")} hint={t("set.dns.hosts.hint")} count={names.length}>
      <Pairs
        rows={rows}
        heads={[t("set.dns.name"), t("set.dns.value")]}
        placeholders={["router.lan", "192.168.1.1"]}
        busy={busy}
        onRemove={(i) => {
          const next = { ...hosts };
          delete next[names[i]];
          save({ dns_hosts: next });
        }}
        onAdd={(name, value) => save({ dns_hosts: { ...hosts, [name.toLowerCase()]: value.split(/[,\s]+/).filter(Boolean) } })}
      />
    </Collapsible>
  );
}

export function DnsResolverList({ s, save, busy }: { s: Settings; save: Save; busy: boolean }) {
  const { t } = useT();
  const servers = s.dns_servers ?? [];
  const [edit, setEdit] = useState<DNSServer>();
  const [name, setName] = useState("");
  const [url, setURL] = useState("");
  const [via, setVia] = useState("");
  const reset = () => { setEdit(undefined); setName(""); setURL(""); setVia(""); };
  const target = via.trim();
  const ready = !!(name.trim() && target && (url.trim() || (edit && target === edit.via)));
  const submit = async () => {
    if (busy || !ready) return;
    const next = { name: name.trim(), via: target, url: url.trim() || edit!.url };
    if (await save({ dns_servers: edit ? servers.map((r) => r.name === edit.name ? next : r) : [...servers, next] })) reset();
  };
  return (
    <Collapsible title={t("set.dns.resolvers")} hint={t("set.dns.resolvers.hint")} count={servers.length}>
      <div className="divide-y divide-line/60 rounded-lg border border-line">
        {servers.map((r) => {
          const used = s.dns_policy?.some((p) => p.resolver === r.name);
          return (
            <div key={r.name} className="flex items-center gap-2 px-3 py-1.5">
              <div className="min-w-0 flex-1 truncate font-mono text-[12px]">
                {r.name} <span className="text-muted">{r.url} · {r.via}</span>
              </div>
              <button className="btn-icon h-7 w-7" disabled={busy} aria-label={t("set.dns.resolver.edit", { name: r.name })} onClick={() => {
                setEdit(r); setName(r.name); setURL(""); setVia(r.via);
              }}><Pencil size={13} /></button>
              <button className="btn-icon h-7 w-7" disabled={busy || used} title={t(used ? "set.dns.resolver.used" : "set.dns.remove", { name: r.name })}
                aria-label={t("set.dns.remove", { name: r.name })}
                onClick={async () => { if (await save({ dns_servers: servers.filter((item) => item.name !== r.name) }) && edit?.name === r.name) reset(); }}>
                <X size={13} />
              </button>
            </div>
          );
        })}
        <form className="grid grid-cols-1 gap-2 px-3 py-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_minmax(0,1fr)_auto]"
          onSubmit={(e) => { e.preventDefault(); void submit(); }}>
          <input className="field min-w-0 font-mono text-[12px]" aria-label={t("set.dns.resolver.choice")} value={name}
            readOnly={!!edit} placeholder="work-doh" spellCheck={false} onChange={(e) => setName(e.target.value)} />
          <input className="field min-w-0 font-mono text-[12px]" aria-label={t("set.dns.server")} value={url}
            placeholder={edit?.url ?? "https://1.1.1.1/dns-query"} spellCheck={false} autoComplete="off" onChange={(e) => setURL(e.target.value)} />
          <input className="field min-w-0 font-mono text-[12px]" aria-label={t("set.dns.resolver.outbound")} value={via}
            placeholder="DIRECT" spellCheck={false} onChange={(e) => setVia(e.target.value)} />
          <div className="flex items-center gap-1">
            {edit && <button type="button" className="btn-icon h-7 w-7" aria-label={t("route.cancel")} onClick={reset}><X size={13} /></button>}
            <button type="submit" className="btn-icon h-7 w-7" disabled={busy || !ready} aria-label={edit ? t("set.dns.resolver.edit", { name }) : t("set.dns.add")}>
              {edit ? <Pencil size={13} /> : <Plus size={14} />}
            </button>
          </div>
        </form>
      </div>
    </Collapsible>
  );
}

export function DnsPolicyList({ s, save, busy }: { s: Settings; save: Save; busy: boolean }) {
  const { t } = useT();
  const pol: DNSPolicy[] = s.dns_policy ?? [];
  return (
    <Collapsible title={t("set.dns.policy")} hint={t("set.dns.policy.hint")} count={pol.length}>
      <Pairs
        rows={pol.map((p): [string, string] => [p.match, p.resolver ?? p.server ?? ""])}
        heads={[t("set.dns.match"), t("set.dns.server")]}
        placeholders={["corp.example.com", "10.0.0.53"]}
        resolvers={s.dns_servers}
        busy={busy}
        onRemove={(i) => save({ dns_policy: pol.filter((_, j) => j !== i) })}
        onAdd={(input, server, resolver) => {
          const match = normalizeDNSMatch(input);
          const next: DNSPolicy = resolver ? { match, resolver } : { match, server };
          const index = pol.findIndex((p) => normalizeDNSMatch(p.match) === match);
          return save({ dns_policy: index < 0 ? [...pol, next] : pol.map((p, i) => i === index ? next : p) });
        }}
      />
    </Collapsible>
  );
}

function normalizeDNSMatch(input: string): string {
  const value = input.trim();
  const ref = /^(RULE-SET|RULESET|GEOSITE):(.*)$/i.exec(value);
  if (ref) {
    const category = ref[2].trim();
    return ref[1].toUpperCase() === "GEOSITE" ? `GEOSITE:${category.toLowerCase()}` : `RULE-SET:${category}`;
  }
  return value.toLowerCase().replace(/^(?:[+*])?\./, "").replace(/\.$/, "");
}

// dnsReason translates the explanation's reason code, falling back to
// the English text for codes this app does not know yet.
function dnsReason(t: T, res: DNSQueryResult): string {
  const key = `set.dns.reason.${res.reason_code}` as Key;
  const args: Record<string, string> = { ...res.reason_args };
  if (args.server === "direct" || args.server === "remote") args.server = t(`set.dns.server.${args.server}` as Key);
  const text = t(key, args);
  if (!res.reason_code || text === key) return res.reason; // the English text already notes an alias
  return res.alias && res.reason_code !== "alias" ? `${text} · ${t("set.dns.reason.aliasNote", { alias: res.alias })}` : text;
}

// DnsLookup asks Linker how it would resolve a name: which server, why,
// the answer, and whether it is a fake IP.
export function DnsLookup() {
  const { t } = useT();
  const toast = useToast();
  const [name, setName] = useState("");
  const [type, setType] = useState<"A" | "AAAA">("A");
  const [res, setRes] = useState<DNSQueryResult>();
  const [busy, setBusy] = useState(false);
  const run = async () => {
    if (!name.trim()) return;
    setBusy(true);
    try {
      setRes(await api.dnsQuery(name.trim(), type));
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const server = res ? [res.server, res.address && res.address !== res.server ? `(${res.address})` : "", res.via ? `${t("set.dns.via")} ${res.via}` : ""].filter(Boolean).join(" ") : "";
  const answers = res?.live ? res.answers?.map((a) => a.data) ?? [] : res?.hosts ?? [];
  return (
    <div className="px-5 py-3.5">
      <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
        <div className="min-w-0">
          <div className="font-medium">{t("set.dns.lookup")}</div>
          <div className="mt-0.5 text-[12px] text-muted">{t("set.dns.lookup.hint")}</div>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <input className="field w-56 font-mono text-[12px]" value={name} placeholder="example.com" aria-label={t("set.dns.lookup")} spellCheck={false}
            onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && run()} />
          <Segmented value={type} options={[{ value: "A", label: "A" }, { value: "AAAA", label: "AAAA" }]} onChange={setType} />
          <button className="btn-ghost" disabled={busy || !name.trim()} onClick={run}>
            <Search size={14} />
            {t("set.dns.query")}
          </button>
        </div>
      </div>
      {res && (
        <dl className="mt-3 grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 rounded-lg bg-fg/[0.04] px-4 py-3 text-[12px]">
          <dt className="text-muted">{t("set.dns.server")}</dt>
          <dd className="break-all font-mono">{server}</dd>
          <dt className="text-muted">{t("set.dns.answer")}</dt>
          <dd className="flex flex-wrap items-center gap-2 font-mono">
            {answers.length ? answers.join(", ") : res.live ? `— (${res.rcode})` : "—"}
            {res.fake_ip && <span className="rounded bg-accent/15 px-1.5 py-0.5 font-sans text-[11px] font-medium text-accent-ink">{t("set.dns.fake")}</span>}
          </dd>
          <dt className="text-muted">{t("set.dns.why")}</dt>
          <dd>{dnsReason(t, res)}</dd>
          {res.live_error && (
            <>
              <dt />
              <dd className="text-muted">{res.live_error}</dd>
            </>
          )}
          {res.uncertain?.length ? (
            <>
              <dt />
              <dd className="text-muted">{t("set.dns.uncertain", { list: res.uncertain.join("; ") })}</dd>
            </>
          ) : null}
        </dl>
      )}
    </div>
  );
}
