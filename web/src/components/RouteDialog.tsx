import { useEffect, useState } from "react";
import { AppWindow, ArrowRight, Globe, Loader2 } from "lucide-react";
import { api, type Connection, type Explanation } from "../api";
import { useApp } from "../state";
import { chain, useT } from "../i18n";
import { appName, processRuleName, siteOf } from "../format";
import { Checkbox, Modal, useToast } from "./ui";

type Scope = "app" | "site";

// RouteDialog turns a live connection into a rule: "this app" or "this site"
// goes through a chosen policy from now on.
export function RouteDialog({ conn, onClose, onDone }: { conn: Connection; onClose: () => void; onDone: () => void }) {
  const { status } = useApp();
  const { t } = useT();
  const toast = useToast();
  const app = appName(conn.process);
  const proc = processRuleName(conn.process);
  const site = siteOf(conn.host);
  const [scope, setScope] = useState<Scope>(proc ? "app" : "site");
  const policies = [...(status?.groups ?? []).map((g) => g.name), "DIRECT", "REJECT"];
  const current = conn.chain[0] ?? "";
  const [policy, setPolicy] = useState(policies.find((p) => p !== current) ?? policies[0]);
  const [now, setNow] = useState(true);
  const [busy, setBusy] = useState(false);
  const [before, setBefore] = useState<Explanation>();

  const rule = scope === "app" ? `PROCESS-NAME,${proc},${policy}` : `DOMAIN-SUFFIX,${site},${policy}`;

  useEffect(() => {
    api.explain(conn.host, scope === "app" ? proc : undefined).then(setBefore, () => setBefore(undefined));
  }, [conn.host, proc, scope]);

  const save = async () => {
    setBusy(true);
    try {
      await api.addRule(rule, 0);
      if (now) {
        // Close matching connections so they reconnect through the new route.
        const { connections } = await api.connections();
        const match = connections.filter((c) =>
          scope === "app" ? processRuleName(c.process) === proc : c.host === site || c.host.endsWith("." + site),
        );
        await Promise.all(match.map((c) => api.closeConnection(c.id).catch(() => undefined)));
      }
      toast.ok(t("route.done", { what: scope === "app" ? app : site, policy }));
      onDone();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };

  const Option = ({ value, icon, title, sub, disabled }: { value: Scope; icon: React.ReactNode; title: string; sub: string; disabled?: boolean }) => (
    <button
      disabled={disabled}
      onClick={() => setScope(value)}
      className={`flex flex-1 items-start gap-2.5 rounded-lg border p-3 text-start transition-all disabled:opacity-40 ${
        scope === value ? "border-accent bg-accent/[0.07] ring-1 ring-accent" : "border-line hover:border-fg/20"
      }`}
    >
      <div className="mt-0.5 text-accent">{icon}</div>
      <div className="min-w-0">
        <div dir="auto" className="truncate font-medium">{title}</div>
        <div className="truncate text-[11px] text-muted">{sub}</div>
      </div>
    </button>
  );

  return (
    <Modal
      title={t("route.title")}
      onClose={onClose}
      footer={
        <>
          <button className="btn-ghost" onClick={onClose}>
            {t("route.cancel")}
          </button>
          <button className="btn-primary" disabled={busy || !policy} onClick={save}>
            {busy && <Loader2 size={13} className="animate-spin" />} {t("route.apply")}
          </button>
        </>
      }
    >
      <div className="space-y-4">
        <div className="flex gap-2">
          <Option value="app" icon={<AppWindow size={16} />} title={app || t("route.noApp")} sub={t("route.allOfApp")} disabled={!proc} />
          <Option value="site" icon={<Globe size={16} />} title={site} sub={t("route.allOfSite")} />
        </div>
        <label className="block">
          <span className="label">{t("route.goes")}</span>
          <div className="mt-1.5 flex flex-wrap gap-1.5">
            {policies.map((p) => (
              <button
                key={p}
                onClick={() => setPolicy(p)}
                className={`rounded-md border px-2.5 py-1 text-[12px] transition-colors ${
                  policy === p ? "border-accent bg-accent text-bg" : "border-line hover:border-fg/20"
                }`}
              >
                {p}
              </button>
            ))}
          </div>
        </label>
        <div className="rounded-lg bg-fg/[0.03] p-3 text-[12px]">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-muted">{t("route.now")}</span>
            <span className="rounded bg-fg/[0.07] px-1.5 py-px">{chain(before?.chain ?? conn.chain)}</span>
            <ArrowRight size={12} className="text-muted" />
            <span className="rounded bg-accent px-1.5 py-px font-medium text-bg">{policy}</span>
          </div>
          <div className="mt-2 font-mono text-[11px] text-muted">{rule}</div>
          {scope === "app" && <div className="mt-1 text-[11px] text-muted">{t("route.appHint")}</div>}
        </div>
        <label className="flex items-center gap-2 text-[13px]">
          <Checkbox checked={now} onChange={(e) => setNow(e.target.checked)} />
          {t("route.reconnect")}
        </label>
      </div>
    </Modal>
  );
}
