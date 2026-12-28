import { api } from "../api";
import { goTo, useApp } from "../state";
import { useT } from "../i18n";
import { usePoll } from "../components/ui";
import { useHomeEnv } from "./kit";
import { dnsHost } from "./text";

// StatusChips: the settings that change how traffic flows and that no card
// shows (enhanced mode is on the mode card). Each opens the row that
// changes it, which flashes.
export function StatusChips() {
  const { status } = useApp();
  const { server } = useHomeEnv();
  const { t } = useT();
  const settings = usePoll(api.settings, 30000).data;
  if (!status) return null;
  const on = (v: boolean) => (v ? t("home.st.on") : t("home.st.off"));
  const chips: { key: string; label: string; value: string; lit?: boolean; go: () => void }[] = [];
  const sp = status.system_proxy;
  if (!server && sp) {
    // owned: on and pointing at this Linker, not at another program.
    const lit = !!sp.enabled && !!sp.owned && status.running;
    chips.push({ key: "sysproxy", label: t("ov.sysproxy"), value: on(lit), lit, go: () => goTo("diagnostics", "sysproxy") });
  }
  if (settings) {
    const dns = (settings.dns_remote ?? []).map(dnsHost).filter(Boolean);
    const ipv6 = settings.ipv6 !== false;
    chips.push({ key: "dns", label: t("home.st.dns"), value: dns.length ? dns[0] + (dns.length > 1 ? ` +${dns.length - 1}` : "") : t("home.st.dnsDefault"), go: () => goTo("settings", "dns") });
    chips.push({ key: "ipv6", label: t("set.ipv6"), value: on(ipv6), lit: ipv6, go: () => goTo("settings", "ipv6") });
    chips.push({ key: "lan", label: t("home.st.lan"), value: on(settings.allow_lan), lit: settings.allow_lan, go: () => goTo("settings", "lan") });
  }
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5" data-status-chips>
      {chips.map((c) => (
        <button
          key={c.key}
          onClick={c.go}
          title={t("home.st.open", { name: c.label })}
          className="flex max-w-full flex-wrap items-center gap-x-1.5 rounded-[10px] text-left bg-fg/[0.04] px-2 py-0.5 transition-colors hover:bg-fg/[0.08] hover:text-fg"
          data-status-chip={c.key}
        >
          {c.lit !== undefined && <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${c.lit ? "bg-good" : "bg-fg/25"}`} aria-hidden />}
          <span className="shrink-0">{c.label}</span>
          <span className="min-w-0 break-all font-medium text-fg">{c.value}</span>
        </button>
      ))}
    </div>
  );
}
