import type { Key, T } from "./i18n";

// Lines Linker recognises but cannot connect with have a code (the daemon's
// node.Skip*), shown in the app's own words; any other skip keeps the
// daemon's English reason. amneziawg and amneziawg_conf come only from
// daemons without AmneziaWG support.
const why: Record<string, Key> = {
  xhttp: "imp.why.xhttp",
  amneziawg: "imp.why.amneziawg",
  amneziawg_conf: "imp.why.amneziawg_conf",
  amnezia_key: "imp.why.amnezia_key",
  amneziawg_15: "imp.why.amneziawg_15",
  tls: "imp.why.tls",
};

export function skipText(t: T, s: { item: string; reason: string; code?: string }): string {
  const key = s.code ? why[s.code] : undefined;
  return key ? t(key, { item: s.item }) : t("imp.skipped", { item: s.item, reason: s.reason });
}
