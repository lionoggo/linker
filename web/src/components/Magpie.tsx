import { useEffect, useState } from "react";
import { Copy, Trash2, X } from "lucide-react";
import { api, type Change, type Magpie } from "../api";
import { copyText } from "../clipboard";
import { changeText } from "../errors";
import { useT } from "../i18n";
import { mainGroup } from "../simple";
import { useApp } from "../state";
import type { Line } from "../pages/Apps";
import { useStored } from "./filters";
import { useToast } from "./ui";

// MagpieCard: Magpie connects to every AI provider itself, so it gets a
// proxy port of its own (the listener "magpie") in one click, with the
// address to paste into Magpie. Linker does not touch Magpie's settings.
// The offer can be closed: it stays hidden in this browser until a port
// exists (made with the CLI, say), which always shows.
export function MagpieCard({ magpie, lines, groups, onChanged }: { magpie: Magpie; lines: Line[]; groups: string[]; onChanged: () => void }) {
  const { t } = useT();
  const toast = useToast();
  const { status, refresh } = useApp();
  const [hidden, setHidden] = useStored("linker.magpie.hidden", "", (v) => v === "" || v === "1");
  const [busy, setBusy] = useState(false);
  const [picked, setPicked] = useState<string>();
  // Where the AI tools row of the Sites page goes, if it has a route.
  const [ai, setAi] = useState<string>();
  useEffect(() => {
    api.sites().then(
      (s) => {
        const p = s.categories.find((c) => c.id === "ai")?.policy;
        setAi(p && p !== "REJECT" ? p : undefined);
      },
      () => setAi(undefined),
    );
  }, [status?.revision]);

  const l = magpie.listener;
  const home = mainGroup(status)?.name;
  const policy = l ? l.policy ?? "" : picked ?? ai ?? home ?? "";
  const options: { value: string; label: string }[] = [];
  const add = (value: string | undefined, label: string) => {
    if (value !== undefined && !options.some((o) => o.value === value)) options.push({ value, label });
  };
  add(ai, t("mag.viaAI", { name: lines.find((x) => x.name === ai)?.label ?? ai ?? "" }));
  add(home, t("apps.follow"));
  groups.forEach((g) => add(g, g));
  lines.forEach((x) => add(x.name, x.label));
  // A route set elsewhere (Settings, the CLI) that is none of these.
  add(policy, policy || (l?.rules ? t("lis.viaRules", { name: l.rules }) : t("lis.viaMain")));

  const run = async (f: () => Promise<Change>) => {
    setBusy(true);
    try {
      toast.ok(changeText(await f(), t));
      setPicked(undefined);
      onChanged();
      refresh();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
    }
  };
  const choose = (v: string) => (l ? run(() => api.setListener({ ...l, policy: v, rules: undefined })) : setPicked(v));

  if (!l && hidden === "1") return null;
  return (
    <section className="card space-y-3 px-5 py-4" aria-label="Magpie" data-magpie={l ? "on" : "off"}>
      <div className="relative pe-8">
        {!l && (
          <button
            className="btn-ghost absolute -end-2 -top-1 p-1.5"
            aria-label={t("common.close")}
            title={t("common.close")}
            onClick={() => setHidden("1")}
            data-magpie-close
          >
            <X size={14} />
          </button>
        )}
        <h2 className="text-[14px] font-medium">{l ? t("mag.titleOn") : t("mag.title")}</h2>
        <p className="mt-0.5 text-[12px] leading-relaxed text-muted">{l ? t("mag.hintOn") : t("mag.hint")}</p>
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        {l && magpie.proxy && (
          <>
            <code className="select-text rounded-md bg-fg/[0.05] px-2.5 py-1.5 font-mono text-[13px]" data-magpie-proxy>
              {magpie.proxy}
            </code>
            <button
              className="btn-ghost"
              onClick={async () => ((await copyText(magpie.proxy!)) ? toast.ok(t("mag.copied")) : toast.fail(new Error(t("logs.copyFailed"))))}
              data-magpie-copy
            >
              <Copy size={14} /> {t("mag.copy")}
            </button>
          </>
        )}
        <label className="flex items-center gap-2 text-[13px]">
          {t("mag.via")}
          <select className={`field ${l ? "w-40" : "w-64"}`} value={policy} disabled={busy} onChange={(e) => choose(e.target.value)} data-magpie-via>
            {options.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
        </label>
        {l ? (
          <button className="btn-ghost ms-auto" disabled={busy} onClick={() => run(() => api.removeListener(l.name))} data-magpie-remove>
            <Trash2 size={14} /> {t("mag.remove")}
          </button>
        ) : (
          <button
            className="btn-primary ms-auto"
            disabled={busy || !magpie.free_listen || !policy}
            onClick={() => run(() => api.setListener({ name: "magpie", type: "mixed", listen: magpie.free_listen!, policy }))}
            data-magpie-add
          >
            {t("mag.add")}
          </button>
        )}
      </div>
    </section>
  );
}
