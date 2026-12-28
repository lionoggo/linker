// The React side of health.ts: what it needs, gathered once.
import { useEffect, useState, useSyncExternalStore } from "react";
import { api } from "../api";
import { useApp } from "../state";
import { useT, type Key } from "../i18n";
import { currentNode } from "../simple";
import { bypassDismissed, seeSystemProxy, subscribeBypass } from "./bypass";
import { createDiagnosisStore } from "./diagnosis";
import { goneProbe, healthOf, type Health } from "./health";

export const diagnosisStore = createDiagnosisStore(() => api.diagnose());
export const useDiagnosis = () => useSyncExternalStore(diagnosisStore.subscribe, diagnosisStore.get);

// Whether this is a server (or its web page), which has no system proxy of
// the visitor's to speak of. Asked once.
let server: Promise<boolean> | undefined;
function useServer() {
  const [v, set] = useState<boolean>();
  useEffect(() => {
    server ??= api.appInfo().then((i) => !!i?.server);
    server.then(set, () => {
      server = undefined;
    });
  }, []);
  return v;
}

const TITLES: Record<Health, Key> = {
  loading: "page.loading",
  noLines: "home.st.noLines",
  off: "home.notConnected",
  paused: "home.paused",
  offline: "home.st.offline",
  down: "home.st.down",
  bypass: "home.st.bypass",
  local: "home.st.local",
  unsteady: "home.st.unsteady",
  slow: "home.st.slow",
  ok: "home.connected",
};

const DOTS: Record<Health, string> = {
  loading: "bg-muted/50",
  noLines: "bg-muted/50",
  off: "bg-muted/50",
  paused: "bg-warn",
  offline: "bg-bad",
  down: "bg-bad",
  bypass: "bg-warn",
  local: "bg-warn",
  unsteady: "bg-warn",
  slow: "bg-warn",
  ok: "bg-good",
};

export function useHealth() {
  const { status, delays } = useApp();
  const { t } = useT();
  const { result } = useDiagnosis();
  const dismissed = useSyncExternalStore(subscribeBypass, bypassDismissed);
  const kind = healthOf({ status, delays, diagnosis: result, server: useServer(), dismissed });
  return { kind, title: t(TITLES[kind]), dot: DOTS[kind] };
}

// useDiagnosisWatch keeps the check fresh while active.
export function useDiagnosisWatch(active: boolean) {
  useEffect(() => (active ? diagnosisStore.watch() : undefined), [active]);
}

// useHealthSource belongs to the app shell: it tells the store which line
// is in use, and keeps retesting a bad result on pages without the status
// card, so the sidebar does not stay on an answer that is no longer true.
export function useHealthSource() {
  const { status } = useApp();
  const line = status?.running ? currentNode(status) ?? "" : undefined;
  useEffect(() => {
    if (status) diagnosisStore.setLine(line);
  }, [line, !!status]); // eslint-disable-line react-hooks/exhaustive-deps
  const proxied = status?.capture ? status.capture === "system_proxy" : status?.system_proxy?.enabled;
  useEffect(() => seeSystemProxy(proxied), [proxied]);
  const { result } = useDiagnosis();
  useDiagnosisWatch(!!result && (result.verdict === "offline" || result.verdict === "local" || goneProbe(result.line)));
}
