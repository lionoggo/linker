// Writes android/app/src/main/res/values*/strings_shared.xml from the
// desktop app's dictionaries (web/src/i18n.tsx), so both apps use the same
// words (docs/terminology.md). Only the keys listed in KEYS are copied;
// Android-only texts live in strings.xml next to them.
//
//   node android/scripts/strings-from-i18n.mjs          write the files
//   node android/scripts/strings-from-i18n.mjs --check  fail if they are stale
import { readFileSync, writeFileSync, existsSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..", "..");

// i18n key -> Android resource name.
const KEYS = {
  "nav.home": "nav_home",
  "nav.locations": "nav_lines",
  "home.connected": "connected",
  "home.notConnected": "not_connected",
  "home.connect": "connect",
  "home.disconnect": "disconnect",
  "home.using": "home_using",
  "home.usingDirect": "home_using_direct",
  "home.usingUnknown": "home_using_unknown",
  "home.autoPlace": "home_auto_place",
  "home.mode.smart": "mode_rule",
  "home.mode.all": "mode_global",
  "home.mode.pause": "mode_direct",
  "home.mode.smartBody": "mode_rule_body",
  "home.mode.allBody": "mode_global_body",
  "home.location": "home_line",
  "home.auto": "home_auto",
  "home.change": "home_change",
  "home.noLine": "home_no_line",
  "home.noLineHint": "home_no_line_hint",
  "home.welcome": "home_welcome",
  "home.how": "home_how",
  "home.turnOn": "home_turn_on",
  "home.turnOff": "home_turn_off",
  "page.loading": "page_loading",
  "page.loadFailed": "page_load_failed",
  "page.retry": "page_retry",
  "nav.advanced": "nav_advanced",
  "home.paused": "home_paused",
  "home.fastest": "home_fastest",
  "home.fastestEmpty": "home_fastest_empty",
  "home.welcomeHint": "home_welcome_hint",
  // Apps: each app's route (web/src/pages/Apps.tsx).
  "nav.apps": "nav_apps",
  "apps.title": "apps_title",
  "apps.subtitle": "apps_subtitle",
  "apps.follow": "apps_follow",
  "apps.fastest": "apps_fastest",
  "apps.country": "apps_country",
  "apps.direct": "apps_direct",
  "apps.pickCountry": "apps_pick_country",
  "apps.pickLine": "apps_pick_line",
  "apps.now": "apps_now",
  "apps.viaDirect": "apps_via_direct",
  "apps.empty": "apps_empty",
  "apps.emptyOn": "apps_empty_on",
  "apps.emptyOff": "apps_empty_off",
  "apps.modeNotice.global": "apps_mode_global",
  "apps.modeNotice.direct": "apps_mode_direct",
  "apps.backToRule": "apps_back_to_rule",
  "apps.backToRuleDone": "apps_back_to_rule_done",
  "apps.set.follow": "apps_set_follow",
  "apps.set.auto": "apps_set_auto",
  "apps.set.country": "apps_set_country",
  "apps.set.direct": "apps_set_direct",
  // Data usage (web/src/pages/Stats.tsx).
  "stats.title": "stats_title",
  "stats.today": "stats_today",
  "stats.thisMonth": "stats_this_month",
  "stats.downUp": "stats_down_up",
  "stats.perDay": "stats_per_day",
  "stats.byApp": "stats_by_app",
  "stats.byLine": "stats_by_line",
  "stats.yesterday": "stats_yesterday",
  "stats.perHour": "stats_per_hour",
  "stats.all": "stats_all",
  "stats.other": "stats_other",
  "stats.showAll": "stats_show_all",
  "stats.ranking": "stats_ranking",
  "stats.perMonth": "stats_per_month",
  "stats.month": "stats_month",
  "stats.total": "stats_total",
  "stats.none": "stats_none",
  "stats.empty": "stats_empty",
  "stats.emptyHint": "stats_empty_hint",
  // Settings → Appearance (docs/appearance.md).
  "set.theme": "set_theme",
  "set.theme.system": "set_theme_system",
  "set.theme.light": "set_theme_light",
  "set.theme.dark": "set_theme_dark",
  "set.accent": "set_accent",
  "set.accent.hint": "set_accent_hint",
  "set.accent.mist": "set_accent_mist",
  "set.accent.sage": "set_accent_sage",
  "set.accent.mint": "set_accent_mint",
  "set.accent.clay": "set_accent_clay",
  "set.accent.mono": "set_accent_mono",
  "home.welcomeBody": "home_welcome_body",
  "ov.upload": "upload",
  "ov.download": "download",
  "q.great": "quality_great",
  "q.ok": "quality_ok",
  "q.slow": "quality_slow",
  "q.down": "quality_down",
  "q.timeout": "quality_timeout",
  "reason.delay.refused": "delay_refused",
  "reason.delay.dns": "delay_dns",
  "reason.delay.tls": "delay_tls",
  "reason.delay.closed": "delay_closed",
  "net.ms": "latency_ms",
  "home.all": "all",
  "loc.subtitle": "lines_subtitle",
  "loc.test": "lines_test",
  "loc.search": "lines_search",
  "loc.sortDefault": "lines_sort_default",
  "loc.sortSpeed": "lines_sort_speed",
  "loc.sort": "sort",
  "loc.directNow": "loc_direct_now",
  "loc.directNowHint": "loc_direct_now_hint",
  "loc.filterSource": "loc_filter_source",
  "loc.moreRegions": "loc_more_regions",
  "loc.fewer": "loc_fewer",
  "loc.locateCurrent": "loc_locate_current",
  "loc.view": "loc_view",
  "loc.viewList": "loc_view_list",
  "loc.viewCards": "loc_view_cards",
  "loc.group": "loc_group",
  "loc.noGroup": "loc_no_group",
  "loc.byPlace": "loc_by_place",
  "loc.bySub": "loc_by_sub",
  "loc.clearSearch": "clear_search",
  "req.filters": "filters",
  "onb.title": "onb_title",
  "onb.skip": "onb_skip",
  "onb.step1": "onb_step1",
  "onb.step2": "onb_step2",
  "onb.step3": "onb_step3",
  "onb.importBody": "onb_import_body",
  "onb.recommended": "onb_recommended",
  "onb.subBody": "onb_sub_body",
  "onb.paste": "onb_paste",
  "onb.pasteBody": "onb_paste_body",
  "onb.chosen": "onb_chosen",
  "onb.turnedOn": "onb_turned_on",
  "onb.finish": "onb_finish",
  "onb.reopen": "onb_reopen",
  "onb.reopenHint": "onb_reopen_hint",
  "onb.reopenButton": "onb_reopen_button",
  "loc.manual": "lines_manual",
  "loc.current": "lines_current",
  "loc.autoUsing": "lines_auto_using",
  "loc.exitNow": "lines_exit_now",
  "loc.autoBody": "lines_auto_body",
  "loc.autoAdd": "lines_auto_add",
  "loc.autoAddLabel": "lines_auto_add_label",
  "loc.autoName": "lines_auto_name",
  "loc.autoAdded": "lines_auto_added",
  "loc.lostTitle": "lines_lost_title",
  "loc.lostBody": "lines_lost_body",
  "loc.lostAction": "lines_lost_action",
  "loc.noMatch": "lines_no_match",
  "loc.notTested": "lines_not_tested",
  "loc.clear": "lines_clear",
  "req.title": "nav_requests",
  "req.subtitle": "req_subtitle",
  "req.active": "req_active",
  "req.failed": "req_failed",
  "req.close": "req_close",
  "req.closeAll": "req_close_all",
  "req.details": "req_details",
  "req.empty": "req_empty",
  "req.emptyOff": "req_empty_off",
  "req.emptyOn": "req_empty_on",
  "req.noMatch": "req_no_match",
  "req.filter": "req_filter",
  "req.error": "req_error",
  "req.rule": "req_rule",
  "req.target": "req_target",
  "req.traffic": "req_traffic",
  "req.unknownApp": "req_unknown_app",
  "req.viaDirect": "req_via_direct",
  "req.started": "req_started",
  "req.openFor": "req_open_for",
  "req.closedAfter": "req_closed_after",
  "req.app": "req_app",
  "reason.conn.timeout": "conn_timeout",
  "reason.conn.refused": "conn_refused",
  "reason.conn.dns": "conn_dns",
  "reason.conn.tls": "conn_tls",
  "reason.conn.closed": "conn_closed",
  "reason.conn.unreachable": "conn_unreachable",
  "reason.conn.failed": "conn_failed",
  "nav.settings": "nav_settings",
  "sub.title": "sub_title",
  "sub.subtitle": "sub_subtitle",
  "sub.add": "sub_add",
  "sub.updateAll": "sub_update_all",
  "sub.updateOne": "sub_update_one",
  "sub.empty": "sub_empty",
  "sub.emptyBody": "sub_empty_body",
  "sub.addTitle": "sub_add_title",
  "sub.name": "sub_name",
  "sub.namePlaceholder": "sub_name_placeholder",
  "sub.url": "sub_url",
  "sub.addUpdate": "sub_add_update",
  "sub.never": "sub_never",
  "sub.justNow": "sub_just_now",
  "sub.min": "sub_min",
  "sub.hour": "sub_hour",
  "sub.day": "sub_day",
  "sub.neverOk": "sub_never_ok",
  "sub.addedToast": "sub_added",
  "imp.title": "imp_title",
  "imp.body": "imp_body",
  "imp.import": "imp_import",
  "imp.looksLikeSub": "imp_looks_like_sub",
  "imp.looksLikeSubHint": "imp_looks_like_sub_hint",
  "imp.addAsSub": "imp_add_as_sub",
  "home.pasteLink": "paste_links",
  "home.addSub": "add_subscription",
  "route.cancel": "cancel",
  "common.close": "close",
  "upd.title": "version",
  "subEdit.save": "save",
  "pol.title": "pol_title",
  "pol.test": "pol_test",
  "pol.empty": "pol_empty",
  "pol.builtin": "pol_builtin",
  "pol.group": "pol_group",
  "pol.searchGroup": "pol_search_group",
  "pol.sort": "pol_sort",
  "group.select": "group_select",
  "group.url-test": "group_url_test",
  "group.fallback": "group_fallback",
  "group.smart": "group_smart",
  "group.load-balance": "group_load_balance",
  "group.round-robin": "group_round_robin",
  "group.consistent-hashing": "group_consistent_hashing",
  "pol.onBackup": "pol_on_backup",
  "pol.backupUsing": "pol_backup_using",
  "pol.backupWhy": "pol_backup_why",
  "pol.backupUnknown": "pol_backup_unknown",
  "pol.downCheck": "pol_down_check",
  "pol.score": "pol_score",
  "pol.scoreDown": "pol_score_down",
  "pol.scoreFew": "pol_score_few",
  "pol.scoreDownCheck": "pol_score_down_check",
  "pol.scoreUntested": "pol_score_untested",
  "pol.scoreDetailNone": "pol_score_detail_none",
  "pol.detailDownCheck": "pol_detail_down_check",
  "pol.detailScore": "pol_detail_score",
  "pol.detailFew": "pol_detail_few",
  "pol.detailRate": "pol_detail_rate",
  "pol.detailMs": "pol_detail_ms",
  "pol.detailNoMs": "pol_detail_no_ms",
  "pol.lastSwitch": "pol_last_switch",
  "pol.firstPick": "pol_first_pick",
  "pol.firstHealth": "pol_first_health",
  "pol.firstConnect": "pol_first_connect",
  "pol.switchTested": "pol_switch_tested",
  "pol.switchSpeedTest": "pol_switch_speed_test",
  "pol.switchBetter": "pol_switch_better",
  "pol.switchDownCheck": "pol_switch_down_check",
  "pol.switchDown": "pol_switch_down",
  "rules.title": "rules_title",
  "rules.everythingElse": "rules_everything_else",
  "rules.unreadable": "rules_unreadable",
  "rules.src.device": "rules_src_device",
  "rules.src.app": "rules_src_app",
  "rules.src.browser": "rules_src_browser",
  "rules.src.site": "rules_src_site",
  "rules.src.category": "rules_src_category",
  "rules.src.list": "rules_src_list",
  "mod.title": "mod_title",
  "mod.hint": "mod_hint",
  "mod.none": "mod_none",
  "mod.neverRun": "mod_never_run",
  "mod.pasted": "mod_pasted",
  "mod.updateAvailable": "mod_update_available",
  "mod.via": "mod_via",
  "mod.via.proxy": "mod_via_proxy",
  "mod.via.auto": "mod_via_auto",
  "mod.via.direct": "mod_via_direct",
  "mod.showRules": "mod_show_rules",
  "mod.skipped": "mod_skipped",
  "mod.skip.line": "mod_skip_line",
  "mod.reason.mitm": "mod_reason_mitm",
  "mod.reason.script": "mod_reason_script",
  "mod.reason.rewrite": "mod_reason_rewrite",
  "mod.reason.panel": "mod_reason_panel",
  "mod.reason.proxy": "mod_reason_proxy",
  "mod.reason.proxy_group": "mod_reason_proxy_group",
  "mod.reason.section": "mod_reason_section",
  "mod.reason.general_dns": "mod_reason_general_dns",
  "mod.reason.general": "mod_reason_general",
  "mod.reason.needs_mitm": "mod_reason_needs_mitm",
  "mod.reason.remote_list": "mod_reason_remote_list",
  "mod.reason.invalid_rule": "mod_reason_invalid_rule",
  "mod.reason.final": "mod_reason_final",
  "mod.reason.host_value": "mod_reason_host_value",
  "mod.reason.host_mapping": "mod_reason_host_mapping",
  "mod.reason.dns_server": "mod_reason_dns_server",
  // Subscription overrides, shown read-only (LNK-86).
  "ovr.link": "ovr_link",
  "ovr.allTitle": "ovr_all_title",
  "ovr.subTitle": "ovr_sub_title",
  "ovr.scopeAll": "ovr_scope_all",
  "ovr.hasWarnings": "ovr_has_warnings",
  "ovr.on": "ovr_on",
  "ovr.off": "ovr_off",
  "ovr.offHint": "ovr_off_hint",
  "ovr.inactive": "ovr_inactive",
  "ovr.orphan": "ovr_orphan",
  "ovr.empty": "ovr_empty",
  "ovr.phoneReadOnly": "ovr_phone_read_only",
  "ovr.ops.none": "ovr_ops_none",
  "ovr.warn.no_match": "ovr_warn_no_match",
  "ovr.warn.scope_missing": "ovr_warn_scope_missing",
  "ovr.warn.field_unsupported": "ovr_warn_field_unsupported",
  "ovr.warn.insecure": "ovr_warn_insecure",
  "ovr.warn.name_taken": "ovr_warn_name_taken",
  "ovr.warn.header_skipped": "ovr_warn_header_skipped",
  "ovr.warn.via_plaintext": "ovr_warn_via_plaintext",
  "ovr.warn.no_diff": "ovr_warn_no_diff",
  "ovr.mark.from": "ovr_mark_from",
  "ovr.mark.removed": "ovr_mark_removed",
};

// i18n key -> [Android plurals name, the count's placeholder]: texts with
// one {count, plural, one {...} other {...}} part (or, in Chinese, a plain
// {count}).
const PLURALS = {
  "imp.done": ["imp_done", "n"],
  "sub.nodesResult": ["sub_nodes_result", "n"],
  "sub.line": ["sub_line", "nodes"],
  "loc.testN": ["loc_test_n", "n"],
  "apps.nodes": ["apps_nodes", "n"],
  "stats.days": ["stats_days", "n"],
  "stats.inRange": ["stats_in_range", "n"],
  "pol.members": ["pol_members", "n"],
  "pol.shown": ["pol_shown", "total"],
  "pol.downFailures": ["pol_down_failures", "n"],
  "pol.scoreDownFailures": ["pol_score_down_failures", "n"],
  "pol.detailDownFailures": ["pol_detail_down_failures", "n"],
  "pol.switchDownFailures": ["pol_switch_down_failures", "n"],
  "mod.leftOut": ["mod_left_out", "n"],
  "mod.skip.lines": ["mod_skip_lines", "n"],
  "ovr.count": ["ovr_count", "n"],
  "ovr.countOff": ["ovr_count_off", "n"],
  "ovr.ops.rules": ["ovr_ops_rules", "n"],
  "ovr.ops.nodes": ["ovr_ops_nodes", "n"],
  "ovr.ops.groups": ["ovr_ops_groups", "n"],
};

// i18n key -> Android resource name, kept as an ICU message as it is: texts
// with more than one plural part, which <plurals> cannot hold. The app
// formats them with android.icu.text.MessageFormat and named arguments.
const ICU = {
  "mod.counts": "mod_counts",
};

// The three dictionaries and their resource folders.
const DICTS = [
  { name: "en", start: "const en = {", dir: "values" },
  { name: "zh", start: "const zh: Record<Key, string> = {", dir: "values-zh-rCN" },
  { name: "zhTW", start: "const zhTW: Record<Key, string> = {", dir: "values-zh-rTW" },
];

const src = readFileSync(join(root, "web/src/i18n.tsx"), "utf8");

function dict(start) {
  const i = src.indexOf(start);
  if (i < 0) throw new Error(`i18n.tsx: cannot find ${start}`);
  const out = {};
  // Entries are one per line: "key": "value",
  const re = /^\s*"([^"]+)":\s*"((?:[^"\\]|\\.)*)",?\s*$/;
  for (const line of src.slice(i + start.length).split("\n")) {
    if (/^};/.test(line)) break;
    const m = re.exec(line);
    if (m) out[m[1]] = JSON.parse(`"${m[2]}"`);
  }
  return out;
}

// The placeholders of a text in order of first appearance. Arguments are
// numbered by the English text's order, so a translation that puts them in
// another order still gets each one right.
function names(s) {
  const order = [];
  for (const m of s.matchAll(/\{(\w+)[,}]/g)) if (!order.includes(m[1])) order.push(m[1]);
  return order;
}

// {name} placeholders become positional arguments (%1$s, %2$s, ...) in
// the English order (en); a literal % is doubled.
function placeholders(s, en) {
  const order = [...en];
  return s.replace(/%/g, "%%").replace(/\{(\w+)\}/g, (_, name) => {
    if (!order.includes(name)) order.push(name);
    return `%${order.indexOf(name) + 1}$s`;
  });
}

// pluralForms turns "Added {n, plural, one {# line} other {# lines}}" into
// [["one", "Added %1$d line"], ["other", "Added %1$d lines"]]: the count is
// the first argument; other placeholders follow it. Without a plural part
// (Chinese), {n} is the count and one form serves all.
function pluralForms(s, count, en) {
  const m = /^(.*?)\{(\w+), plural, one \{([^}]*)\} other \{([^}]*)\}\}(.*)$/s.exec(s);
  if (m && m[2] !== count) throw new Error(`plural on {${m[2]}}, expected {${count}}`);
  const fill = (t) => {
    const order = [count, ...en.filter((n) => n !== count)];
    return t.replace(/%/g, "%%").replace(/#|\{(\w+)\}/g, (all, name) => {
      if (all === "#" || name === count) return "%1$d";
      if (!order.includes(name)) order.push(name);
      return `%${order.indexOf(name) + 1}$s`;
    });
  };
  if (!m) return [["other", fill(s)]];
  return [["one", fill(m[1] + m[3] + m[5])], ["other", fill(m[1] + m[4] + m[5])]];
}

// Android string resources escape quotes and apostrophes.
function escape(s) {
  return s
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
    .replace(/\\/g, "\\\\").replace(/'/g, "\\'").replace(/"/g, '\\"')
    .replace(/^@/, "\\@").replace(/^\?/, "\\?");
}

const check = process.argv.includes("--check");
let stale = false;
const enWords = dict(DICTS[0].start);
// The AI assistant's screen (docs/assistant.md) uses every asst.* text and
// the assistant's reason and change codes, named by key: asst.card.apply
// is asst_card_apply, reason.assistant.key_invalid reason_assistant_key_invalid.
const resName = (k) => k.replace(/([A-Z]+)([A-Z][a-z])/g, "$1_$2").replace(/([a-z])([A-Z])/g, "$1_$2").replace(/[.\-]/g, "_").toLowerCase();
KEYS["ag.title"] = "ag_title";
for (const k of Object.keys(enWords)) {
  // What a change did (chg.*), for the assistant's applied cards; the few
  // with a plural other than {n} stay the daemon's words.
  if (k.startsWith("chg.") && !/, plural/.test(enWords[k])) {
    KEYS[k] = resName(k);
    continue;
  }
  if (!(k.startsWith("asst.") || k.startsWith("reason.assistant.") || k.startsWith("chg.assistant."))) continue;
  if (/\{n, plural/.test(enWords[k])) PLURALS[k] = [resName(k), "n"];
  else KEYS[k] = resName(k);
}
for (const d of DICTS) {
  const words = dict(d.start);
  let xml = '<?xml version="1.0" encoding="utf-8"?>\n';
  xml += "<!-- Generated by android/scripts/strings-from-i18n.mjs from web/src/i18n.tsx. Do not edit. -->\n<resources>\n";
  for (const [key, res] of Object.entries(KEYS)) {
    if (!(key in words)) throw new Error(`i18n.tsx (${d.name}): no ${key}`);
    xml += `    <string name="${res}">${escape(placeholders(words[key], names(enWords[key])))}</string>\n`;
  }
  for (const [key, [res, count]] of Object.entries(PLURALS)) {
    if (!(key in words)) throw new Error(`i18n.tsx (${d.name}): no ${key}`);
    xml += `    <plurals name="${res}">\n`;
    for (const [q, text] of pluralForms(words[key], count, names(enWords[key]))) {
      xml += `        <item quantity="${q}">${escape(text)}</item>\n`;
    }
    xml += "    </plurals>\n";
  }
  for (const [key, res] of Object.entries(ICU)) {
    if (!(key in words)) throw new Error(`i18n.tsx (${d.name}): no ${key}`);
    xml += `    <string name="${res}" formatted="false">${escape(words[key])}</string>\n`;
  }
  // A proposal card's title (asst.will.*, chg.*) is filled from the
  // proposal's named arguments: the names, in %1$s, %2$s order, go with it.
  if (d === DICTS[0]) {
    for (const [key, res] of Object.entries(KEYS)) {
      if ((key.startsWith("asst.will.") || key.startsWith("chg.")) && names(enWords[key]).length) {
        xml += `    <string name="${res}__args" translatable="false">${names(enWords[key]).join(",")}</string>\n`;
      }
    }
  }
  xml += "</resources>\n";
  const file = join(root, "android/app/src/main/res", d.dir, "strings_shared.xml");
  if (check) {
    if (!existsSync(file) || readFileSync(file, "utf8") !== xml) {
      console.error(`stale: ${file}`);
      stale = true;
    }
  } else {
    writeFileSync(file, xml);
  }
}
if (stale) {
  console.error("run: node android/scripts/strings-from-i18n.mjs");
  process.exit(1);
}
