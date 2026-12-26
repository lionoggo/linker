import { changeText } from "../errors";
import { useState } from "react";
import { Cable, Check, Plus, Trash2, Wifi, WifiOff } from "lucide-react";
import { api, type Change, type NetworkInfo, type NetworkPolicy } from "../api";
import { useApp } from "../state";
import { chain, useT } from "../i18n";
import { Segmented, usePoll, useToast } from "./ui";

type ModeChoice = "keep" | "rule" | "global" | "direct";

// NetworkPolicies: switch mode or lines by network (network_policies),
// with the network the computer is on now and a one-click "this network".
export function NetworkPolicies() {
  const { t, lang } = useT();
  const toast = useToast();
  const { status, refresh } = useApp();
  const { data, reload } = usePoll(api.network, 5000);
  const [adding, setAdding] = useState(false);
  const [busy, setBusy] = useState(false);

  const run = async (f: () => Promise<Change>) => {
    setBusy(true);
    try {
      toast.ok(changeText(await f(), t));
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

  const n = data?.network;
  const online = !!data?.known && !!n?.interface;
  const canHere = online && !!(n?.router_mac || n?.gateway);
  const label = (p: NetworkPolicy) => describe(p, { t, lang });

  return (
    <section className="card overflow-hidden">
      <div className="label border-b border-line px-5 py-2.5">{t("np.title")}</div>
      <div className="flex items-start gap-3 border-b border-line/60 px-5 py-3.5">
        <div className="mt-0.5 text-muted">{!online ? <WifiOff size={16} /> : n?.type === "wifi" ? <Wifi size={16} /> : <Cable size={16} />}</div>
        <div className="min-w-0 flex-1">
          <div className="font-medium">
            {!data?.known ? t("np.reading") : !online ? t("np.offline") : <CurrentNetwork info={data} />}
          </div>
          <div className="mt-0.5 text-[12px] text-muted">
            {data?.policy ? t("np.inForce", { name: data.policy }) : t("np.hint")}
            {online && n?.ssid_hidden ? " " + t("np.ssidHidden") : ""}
          </div>
        </div>
        {!adding && (
          <button className="btn-ghost shrink-0" disabled={!canHere || busy} onClick={() => setAdding(true)} title={canHere ? "" : t("np.noRouter")}>
            <Plus size={13} />
            {t("np.addHere")}
          </button>
        )}
      </div>
      {adding && (
        <AddForm
          busy={busy}
          groups={(status?.groups ?? []).filter((g) => g.type === "select" && !g.name.startsWith("App: "))}
          taken={(data?.policies ?? []).map((p) => p.name)}
          onCancel={() => setAdding(false)}
          onSave={async (p) => (await run(() => api.setNetworkPolicy(p, true))) && setAdding(false)}
        />
      )}
      {(data?.policies ?? []).map((p) => (
        <div key={p.name} className="flex items-center gap-3 border-b border-line/60 px-5 py-3 last:border-0">
          <div className="w-4 shrink-0 text-accent">{p.name === data?.policy && <Check size={14} aria-label={t("np.active")} />}</div>
          <div className="min-w-0 flex-1">
            <div dir="auto" className="truncate font-medium">{p.name}</div>
            <div className="truncate text-[12px] text-muted" title={label(p).when}>
              {label(p).when} → {label(p).does}
            </div>
          </div>
          <button className="btn-icon shrink-0" aria-label={t("np.remove", { name: p.name })} title={t("np.remove", { name: p.name })} disabled={busy} onClick={() => run(() => api.removeNetworkPolicy(p.name))}>
            <Trash2 size={13} />
          </button>
        </div>
      ))}
    </section>
  );
}

function CurrentNetwork({ info }: { info: NetworkInfo }) {
  const { t } = useT();
  const n = info.network;
  const kind = n.type === "wifi" ? (n.ssid ? t("np.wifiNamed", { ssid: n.ssid }) : "Wi-Fi") : n.type === "ethernet" ? t("np.ethernet") : t("np.other");
  // Interface, gateway and router: what a policy can match on.
  const details = [
    n.interface ? t("np.iface", { name: n.interface }) : "",
    n.gateway ? t("np.gateway", { ip: n.gateway }) : "",
    n.router_mac ? t("np.router", { mac: n.router_mac }) : "",
  ].filter(Boolean);
  return (
    <span>
      {t("np.now", { kind })}
      {details.length > 0 && <span className="ms-2 font-mono text-[12px] font-normal text-muted">{details.join(" · ")}</span>}
    </span>
  );
}

function describe(p: NetworkPolicy, { t }: Pick<ReturnType<typeof useT>, "t" | "lang">) {
  const m = p.match;
  const when = [
    ...(m.router ?? []).map((x) => t("np.router", { mac: x })),
    ...(m.gateway ?? []).map((x) => t("np.gateway", { ip: x })),
    ...(m.cidr ?? []).map((x) => t("np.cidr", { cidr: x })),
    ...(m.ssid ?? []).map((x) => t("np.wifiNamed", { ssid: x })),
    ...(m.type ?? []).map((x) => (x === "wifi" ? "Wi-Fi" : x === "ethernet" ? t("np.ethernet") : t("np.other"))),
  ].join(t("np.or"));
  const does = [
    ...(p.mode ? [t(`np.mode.${p.mode as "rule" | "global" | "direct"}`)] : []),
    ...Object.entries(p.select ?? {}).map(([g, v]) => chain([g, v])),
  ].join(t("np.and"));
  return { when, does };
}

function AddForm({
  busy,
  groups,
  taken,
  onCancel,
  onSave,
}: {
  busy: boolean;
  groups: { name: string; members: string[] }[];
  taken: string[];
  onCancel: () => void;
  onSave: (p: NetworkPolicy) => void;
}) {
  const { t } = useT();
  const [name, setName] = useState("");
  const [mode, setMode] = useState<ModeChoice>("direct");
  const group = groups[0];
  const [member, setMember] = useState("");
  const clash = taken.includes(name.trim());
  const ok = name.trim() !== "" && !clash && (mode !== "keep" || member !== "");
  const save = () =>
    onSave({
      name: name.trim(),
      match: {},
      ...(mode !== "keep" ? { mode } : {}),
      ...(group && member ? { select: { [group.name]: member } } : {}),
    });
  return (
    <div className="space-y-3 border-b border-line/60 bg-fg/[0.02] px-5 py-4">
      <div className="text-[12px] text-muted">{t("np.formHint")}</div>
      <div className="flex flex-wrap items-center gap-3">
        <label className="w-20 shrink-0 text-[13px]" htmlFor="np-name">
          {t("np.name")}
        </label>
        <input id="np-name" className="field w-48" placeholder={t("np.namePlaceholder")} value={name} onChange={(e) => setName(e.target.value)} autoFocus />
        {clash && <span className="text-[12px] text-bad">{t("np.nameTaken")}</span>}
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <span className="w-20 shrink-0 text-[13px]">{t("np.modeLabel")}</span>
        <Segmented<ModeChoice>
          value={mode}
          onChange={setMode}
          options={[
            { value: "keep", label: t("np.keep") },
            { value: "rule", label: t("np.mode.rule") },
            { value: "global", label: t("np.mode.global") },
            { value: "direct", label: t("np.mode.direct") },
          ]}
        />
      </div>
      {group && (
        <div className="flex flex-wrap items-center gap-3">
          <label className="w-20 shrink-0 text-[13px]" htmlFor="np-line">
            {t("np.line", { group: group.name })}
          </label>
          <select id="np-line" className="field w-56" value={member} onChange={(e) => setMember(e.target.value)}>
            <option value="">{t("np.keep")}</option>
            {group.members.map((m) => (
              <option key={m} value={m}>
                {m}
              </option>
            ))}
          </select>
        </div>
      )}
      <div className="flex justify-end gap-2">
        <button className="btn-ghost" onClick={onCancel} disabled={busy}>
          {t("route.cancel")}
        </button>
        <button className="btn-primary" onClick={save} disabled={!ok || busy}>
          {t("np.save")}
        </button>
      </div>
    </div>
  );
}
