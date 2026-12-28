import { changeText } from "../errors";
import { useEffect, useState } from "react";
import { AlertTriangle, Lock, Pencil, Plus, Trash2 } from "lucide-react";
import { api, type Change, type Listener } from "../api";
import { useApp } from "../state";
import { useT, type T } from "../i18n";
import { Segmented, usePoll, useToast } from "./ui";

type Route = "main" | "rules" | "policy";

// open: the listener takes connections from other devices (not a loopback
// address), as the daemon decides.
export function listenerOpen(listen: string): boolean {
  const i = listen.lastIndexOf(":");
  if (i < 0) return false;
  const host = listen.slice(0, i).replace(/^\[|\]$/g, "").toLowerCase();
  if (host === "localhost" || host === "::1" || /^127\./.test(host)) return false;
  return true;
}

// capText is a listener's cap without its unit: "↓20 ↑5".
export function capText(limit: Listener["limit"]): string {
  return [limit?.down ? `↓${limit.down}` : "", limit?.up ? `↑${limit.up}` : ""].filter(Boolean).join(" ");
}

// limitValue reads a cap field: undefined for empty, NaN for bad input.
function limitValue(s: string): number | undefined {
  const v = s.trim();
  if (v === "") return undefined;
  const n = Number(v);
  return Number.isFinite(n) && (n === 0 || (n >= 0.1 && n <= 100000)) ? n : NaN;
}

function routeText(l: Listener, t: T): string {
  if (l.rules) return t("lis.viaRules", { name: l.rules });
  if (l.policy) return t("lis.viaPolicy", { name: l.policy });
  return t("lis.viaMain");
}

// Listeners: extra local proxy ports, each with its own routing (a
// sub-rule table, one policy, or the main rules). Settings › Advanced.
export function Listeners() {
  const { t } = useT();
  const toast = useToast();
  const { refresh } = useApp();
  const { data, reload } = usePoll(api.listeners, 10000);
  const [policies, setPolicies] = useState<string[]>([]);
  const [editing, setEditing] = useState<Listener | "new">();
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api.ruleTypes().then((r) => setPolicies(r.policies), () => {});
  }, []);

  const run = async (f: () => Promise<Change>) => {
    setBusy(true);
    try {
      const ch = await f();
      toast.ok(changeText(ch, t));
      reload();
      refresh();
      return true;
    } catch (e) {
      toast.fail(e);
      return false;
    } finally {
      setBusy(false);
    }
  };

  const list = data?.listeners ?? [];
  return (
    <div data-listeners>
      <div className="label flex items-center gap-2 border-y border-line px-5 py-2">
        <span className="flex-1">{t("lis.title")}</span>
        {!editing && (
          <button className="btn-ghost h-7 px-2.5 text-[12px] normal-case tracking-normal" disabled={busy} onClick={() => setEditing("new")} data-listener-add>
            <Plus size={13} />
            {t("lis.add")}
          </button>
        )}
      </div>
      <p className="px-5 py-2.5 text-[12px] text-muted">{t("lis.hint")}</p>
      {editing && (
        <ListenerForm
          initial={editing === "new" ? undefined : editing}
          taken={list.map((l) => l.name)}
          tables={data?.sub_rules ?? []}
          policies={policies}
          busy={busy}
          onCancel={() => setEditing(undefined)}
          onSave={async (l) => (await run(() => api.setListener(l))) && setEditing(undefined)}
        />
      )}
      {list.length === 0 && !editing && <div className="px-5 pb-3 text-[12px] text-muted">{t("lis.none")}</div>}
      {list.map((l) => {
        const open = listenerOpen(l.listen);
        const bare = open && !l.users?.length;
        return (
          <div key={l.name} className="flex items-center gap-3 border-t border-line/60 px-5 py-3" data-listener={l.name}>
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-1.5">
                <span dir="auto" className="truncate font-medium">{l.name}</span>
                {!!l.users?.length && <Lock size={12} className="shrink-0 text-muted" aria-label={t("lis.hasUsers")} />}
              </div>
              <div className="truncate text-[12px] text-muted">
                <span className="font-mono">{l.listen}</span> · {t(`lis.type.${l.type}`)} · {routeText(l, t)}
                {capText(l.limit) && <span data-listener-cap> · {t("lis.cap", { text: capText(l.limit) })}</span>}
              </div>
              {bare && (
                <div className="mt-1 flex items-center gap-1.5 text-[12px] text-warn" data-listener-warning>
                  <AlertTriangle size={12} className="shrink-0" />
                  {t("lis.openWarn")}
                </div>
              )}
            </div>
            <button className="btn-icon shrink-0" aria-label={t("lis.edit", { name: l.name })} title={t("lis.edit", { name: l.name })} disabled={busy || !!editing} onClick={() => setEditing(l)}>
              <Pencil size={13} />
            </button>
            <button className="btn-icon shrink-0" aria-label={t("lis.remove", { name: l.name })} title={t("lis.remove", { name: l.name })} disabled={busy} onClick={() => run(() => api.removeListener(l.name))}>
              <Trash2 size={13} />
            </button>
          </div>
        );
      })}
    </div>
  );
}

function ListenerForm({
  initial,
  taken,
  tables,
  policies,
  busy,
  onCancel,
  onSave,
}: {
  initial?: Listener;
  taken: string[];
  tables: string[];
  policies: string[];
  busy: boolean;
  onCancel: () => void;
  onSave: (l: Listener) => void;
}) {
  const { t } = useT();
  const [name, setName] = useState(initial?.name ?? "");
  const [type, setType] = useState<Listener["type"]>(initial?.type ?? "mixed");
  const [listen, setListen] = useState(initial?.listen ?? "127.0.0.1:7920");
  const [route, setRoute] = useState<Route>(initial?.rules ? "rules" : initial?.policy ? "policy" : "main");
  const [table, setTable] = useState(initial?.rules ?? tables[0] ?? "");
  const [policy, setPolicy] = useState(initial?.policy ?? policies[0] ?? "");
  const user = initial?.users?.[0];
  const [username, setUsername] = useState(user?.username ?? "");
  // An existing password is *** (masked): kept unless a new one is typed.
  const [password, setPassword] = useState(user?.password ?? "");
  const [down, setDown] = useState(initial?.limit?.down ? String(initial.limit.down) : "");
  const [up, setUp] = useState(initial?.limit?.up ? String(initial.limit.up) : "");
  useEffect(() => {
    if (!policy && policies.length) setPolicy(policies[0]);
  }, [policies]); // eslint-disable-line react-hooks/exhaustive-deps

  const n = name.trim();
  const clash = !initial && taken.includes(n);
  const badName = n !== "" && !/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(n);
  const badListen = !/^(\[[^\]]+\]|[^:\s]*):\d{1,5}$/.test(listen.trim());
  const halfUser = (username.trim() === "") !== (password === "");
  const downV = limitValue(down);
  const upV = limitValue(up);
  const badLimit = Number.isNaN(downV) || Number.isNaN(upV);
  const ok = n !== "" && !clash && !badName && !badListen && !halfUser && !badLimit && (route !== "rules" || table !== "") && (route !== "policy" || policy !== "");
  const bare = listenerOpen(listen.trim()) && username.trim() === "";
  const save = () =>
    onSave({
      name: n,
      type,
      listen: listen.trim(),
      ...(route === "rules" ? { rules: table } : {}),
      ...(route === "policy" ? { policy } : {}),
      ...(username.trim() ? { users: [{ username: username.trim(), password }] } : {}),
      // Always sent: {} removes a cap the form cleared.
      limit: { ...(downV ? { down: downV } : {}), ...(upV ? { up: upV } : {}) },
    });
  const row = "flex flex-wrap items-center gap-3";
  const lbl = "w-24 shrink-0 text-[13px]";
  return (
    <div className="space-y-3 border-t border-line/60 bg-fg/[0.02] px-5 py-4" data-listener-form>
      <div className={row}>
        <label className={lbl} htmlFor="lis-name">
          {t("lis.name")}
        </label>
        <input id="lis-name" className="field w-48" value={name} disabled={!!initial} placeholder="work" onChange={(e) => setName(e.target.value)} autoFocus={!initial} />
        {clash && <span className="text-[12px] text-bad">{t("lis.nameTaken")}</span>}
        {badName && <span className="text-[12px] text-bad">{t("lis.nameBad")}</span>}
      </div>
      <div className={row}>
        <span className={lbl}>{t("lis.typeLabel")}</span>
        <Segmented<Listener["type"]>
          value={type}
          onChange={setType}
          options={[
            { value: "mixed", label: t("lis.type.mixed") },
            { value: "socks", label: t("lis.type.socks") },
            { value: "http", label: t("lis.type.http") },
          ]}
        />
      </div>
      <div className={row}>
        <label className={lbl} htmlFor="lis-listen">
          {t("lis.listen")}
        </label>
        <input id="lis-listen" className="field w-48 font-mono" value={listen} onChange={(e) => setListen(e.target.value)} />
        <span className="text-[12px] text-muted">{badListen ? <span className="text-bad">{t("lis.listenBad")}</span> : t("lis.listenHint")}</span>
      </div>
      <div className={row}>
        <span className={lbl}>{t("lis.routeLabel")}</span>
        <Segmented<Route>
          value={route}
          onChange={setRoute}
          options={[
            { value: "main", label: t("lis.route.main") },
            { value: "rules", label: t("lis.route.rules") },
            { value: "policy", label: t("lis.route.policy") },
          ]}
        />
      </div>
      {route === "rules" && (
        <div className={row}>
          <label className={lbl} htmlFor="lis-table">
            {t("lis.table")}
          </label>
          {tables.length ? (
            <select id="lis-table" className="field w-48" value={table} onChange={(e) => setTable(e.target.value)}>
              {tables.map((x) => (
                <option key={x} value={x}>
                  {x}
                </option>
              ))}
            </select>
          ) : (
            <span className="text-[12px] text-muted">{t("lis.noTables")}</span>
          )}
          <span className="text-[12px] text-muted">{t("lis.tableHint")}</span>
        </div>
      )}
      {route === "policy" && (
        <div className={row}>
          <label className={lbl} htmlFor="lis-policy">
            {t("lis.policy")}
          </label>
          <select id="lis-policy" className="field w-48" value={policy} onChange={(e) => setPolicy(e.target.value)}>
            {policies.map((x) => (
              <option key={x} value={x}>
                {x}
              </option>
            ))}
          </select>
        </div>
      )}
      <div className={row}>
        <label className={lbl} htmlFor="lis-user">
          {t("lis.user")}
        </label>
        <input id="lis-user" className="field w-36" value={username} autoComplete="off" placeholder={t("lis.optional")} onChange={(e) => setUsername(e.target.value)} />
        <input
          className="field w-36"
          type="password"
          aria-label={t("lis.password")}
          placeholder={t("lis.password")}
          autoComplete="new-password"
          value={password}
          onFocus={() => password === "***" && setPassword("")}
          onChange={(e) => setPassword(e.target.value)}
        />
        {halfUser && <span className="text-[12px] text-bad">{t("lis.userBoth")}</span>}
      </div>
      <div className={row} data-listener-limit>
        <span className={lbl}>{t("lis.limit")}</span>
        <input
          className="field w-20"
          inputMode="decimal"
          aria-label={`${t("lis.limitDown")} (${t("lis.limitUnit")})`}
          placeholder={t("lis.limitDown")}
          value={down}
          onChange={(e) => setDown(e.target.value)}
          data-listener-limit-down
        />
        <input
          className="field w-20"
          inputMode="decimal"
          aria-label={`${t("lis.limitUp")} (${t("lis.limitUnit")})`}
          placeholder={t("lis.limitUp")}
          value={up}
          onChange={(e) => setUp(e.target.value)}
          data-listener-limit-up
        />
        <span className="text-[12px] text-muted">{t("lis.limitUnit")}</span>
        {badLimit && <span className="text-[12px] text-bad">{t("lis.limitBad")}</span>}
      </div>
      <p className="-mt-1 ps-[108px] text-[12px] text-muted">{t("lis.limitHint")}</p>
      {bare && (
        <div className="flex items-start gap-1.5 text-[12px] text-warn" data-listener-form-warning>
          <AlertTriangle size={13} className="mt-px shrink-0" />
          {t("lis.openWarn")}
        </div>
      )}
      <div className="flex justify-end gap-2">
        <button className="btn-ghost" onClick={onCancel} disabled={busy}>
          {t("route.cancel")}
        </button>
        <button className="btn-primary" onClick={save} disabled={!ok || busy} data-listener-save>
          {t("lis.save")}
        </button>
      </div>
    </div>
  );
}
