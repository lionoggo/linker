import { useCallback, useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { api, type PendingLink } from "../api";
import { useApp } from "../state";
import { dateLocale, useT } from "../i18n";
import { changeText } from "../errors";
import { countryName } from "../region";
import { lineName } from "./dialogs";
import { Modal, useToast } from "./ui";

// QuickLinkConfirm asks before a linker:// link changes something. Such
// links come from other programs and web pages; the system does not say
// which, so the dialog does not name one. Only in the desktop app, which
// holds the pending link (GET /v1/app/action). Nothing is focused on
// Allow: a stray Enter must not approve what another program asked for.
export function QuickLinkConfirm() {
  const { t, lang } = useT();
  const toast = useToast();
  const { status, refresh } = useApp();
  const [inApp, setInApp] = useState(false);
  const [pending, setPending] = useState<PendingLink>();
  const [remember, setRemember] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    api.appInfo().then((v) => setInApp(!!v?.app));
  }, []);
  const poll = useCallback(() => {
    api.pendingLink().then(
      (p) => setPending((old) => (p?.id === old?.id ? old : p ?? undefined)),
      () => undefined,
    );
  }, []);
  useEffect(() => {
    if (!inApp) return;
    poll();
    const tick = setInterval(() => document.visibilityState !== "hidden" && poll(), 1500);
    window.addEventListener("focus", poll);
    return () => {
      clearInterval(tick);
      window.removeEventListener("focus", poll);
    };
  }, [inApp, poll]);
  useEffect(() => setRemember(false), [pending?.id]);
  // A newer link replaces the pending one under the cursor: Allow waits a
  // second after the dialog changes, so a click meant for the old one does
  // not approve the new one.
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    setArmed(false);
    if (!pending?.id) return;
    const id = setTimeout(() => setArmed(true), 1000);
    return () => clearTimeout(id);
  }, [pending?.id]);

  if (!pending) return null;
  const a = pending.action;
  const modeName = (m?: string) => t(m === "global" ? "home.mode.all" : m === "direct" ? "home.mode.pause" : "home.mode.smart");
  // Where a route link sends the site, in the words the app uses.
  const viaName = (via = "") =>
    via === "proxy"
      ? t("link.via.proxy")
      : via === "auto"
        ? t("link.via.auto")
        : via === "direct"
          ? t("link.via.direct")
          : via.startsWith("node:")
            ? lineName(status, via.slice(5), t("home.auto"))
            : /^[A-Z]{2}$/.test(via)
              ? countryName(via, lang)
              : via;
  // The end, as a time today, or with "tomorrow".
  const ends = (until?: string) => {
    if (!until) return "";
    const d = new Date(until);
    const time = d.toLocaleTimeString(dateLocale(lang), { hour: "2-digit", minute: "2-digit" });
    return d.toDateString() === new Date().toDateString() ? time : t("link.tomorrow", { time });
  };
  const what =
    a.kind === "mode"
      ? t("link.wantMode", { mode: modeName(a.mode) })
      : a.kind === "select"
        ? t("link.wantSelect", { group: a.group ?? "", member: status?.nicknames?.[a.member ?? ""] ?? a.member ?? "" })
        : a.kind === "route"
          ? t("link.wantRoute", { site: a.site ?? "", via: viaName(a.via), until: ends(a.until) })
          : a.kind === "install-config"
            ? a.existing
              ? t("link.wantInstallExisting", { name: a.existing })
              : t("link.wantInstall", { name: a.sub_name ?? "", host: (a.sub_host ?? "").replace(/^https?:\/\//, "").replace(/\/…$/, "") })
            : t("link.wantOther");
  const answer = async (allow: boolean) => {
    setBusy(true);
    try {
      const r = await api.answerLink(pending.id, allow, allow && remember);
      // An added subscription says which line it chose, as the Subscriptions page does.
      if (allow && r.change?.selected && a.kind === "install-config")
        toast.ok(t("sub.addedSelected", { name: r.change.summary_args?.name ?? a.sub_name ?? "", line: lineName(status, r.change.selected.member, t("home.auto")) }));
      else if (allow && r.change) toast.ok(changeText(r.change, t));
      refresh();
    } catch (e) {
      toast.fail(e);
    } finally {
      setBusy(false);
      setPending(undefined);
    }
  };
  return (
    <Modal
      title={t("link.title")}
      onClose={() => !busy && answer(false)}
      footer={
        <>
          <button className="btn-ghost" disabled={busy} onClick={() => answer(false)}>
            {t("link.cancel")}
          </button>
          <button className="btn-primary" disabled={busy || !armed} onClick={() => answer(true)}>
            {busy && a.kind === "install-config" ? (
              <>
                <Loader2 size={13} className="animate-spin" /> {t("link.reading")}
              </>
            ) : (
              t("link.allow")
            )}
          </button>
        </>
      }
    >
      <p className="text-[12.5px] text-muted">{t("link.from")}</p>
      <p className="mt-1.5 text-[14px] font-medium">{what}</p>
      {a.kind === "install-config" && a.insecure && (
        <p className="mt-3 rounded-xl bg-warn/10 p-3 text-[12px] leading-relaxed text-warn" role="status">
          {t("link.insecure")}
        </p>
      )}
      {(a.kind === "mode" || a.kind === "select" || a.kind === "route") && (
        <label className="mt-4 flex items-center gap-2 text-[12.5px]">
          <input type="checkbox" checked={remember} onChange={(e) => setRemember(e.target.checked)} />
          {t(a.kind === "mode" ? "link.rememberMode" : a.kind === "route" ? "link.rememberRoute" : "link.rememberSelect")}
        </label>
      )}
      <p className="mt-3 text-[11.5px] text-muted">{t(a.kind === "install-config" ? "link.installHint" : "link.hint")}</p>
    </Modal>
  );
}
