// Client for the linkerd API (docs/api.md). Same-origin /v1 paths: in the
// app they are served in-process; in development Vite proxies them.

export interface ApiError {
  error: string;
  message: string;
  suggestion?: string;
  retryable: boolean;
  details?: string[]; // specifics, e.g. what still uses a group that cannot be removed
  reason_code?: string; // which known problem (docs/api.md, reason codes)
  reason_args?: Record<string, string>;
}

export class LinkerError extends Error {
  constructor(public body: ApiError) {
    super(body.message);
  }
}

// ProfileGroup is a policy group as the profile writes it (POST
// /v1/groups/set, GET /v1/groups/config).
export interface ProfileGroup {
  name: string;
  type: string;
  proxies?: string[];
  use?: string[];
  filter?: string;
  include_all?: boolean;
  country?: string;
  pick?: string;
  strategy?: string;
  url?: string;
  interval?: string;
  tolerance?: number;
  timeout?: number;
}

export interface GroupConfigList {
  groups: ProfileGroup[];
  subscriptions: string[];
}

export interface GroupState {
  name: string;
  type: "select" | "url-test" | "fallback" | "load-balance" | "smart" | string;
  strategy?: "round-robin" | "consistent-hashing" | string; // load-balance only
  members: string[];
  selected: string;
  now?: string;
  // Fallback groups: members that are down, and why.
  unhealthy?: Record<string, string>;
  // Smart groups: each member's score (numbers only) and the latest switch.
  scores?: Record<string, MemberScore>;
  last_switch?: GroupSwitch;
  // Smart groups: how many sites moved to a line faster for them in the
  // last hour (a count; never which sites).
  site_moves?: number;
  // From the profile: the country of a group of every line exiting there,
  // and whether its members are listed by hand. Absent from older Linkers.
  country?: string;
  picked?: boolean;
  proxies?: string[]; // a picked group's members as the profile lists them
}

export interface MemberScore {
  score: number; // 0–100
  success_rate: number; // 0–1, as it is (not the smoothed rate the score uses)
  latency_ms?: number; // average of the results that worked; absent when none did
  samples: number; // 0: not tested yet
  few?: boolean; // too few recent results for success_rate to mean much
  down?: boolean;
  down_reason?: "failures" | "check" | string;
  failures?: number; // real connection failures in a row
}

export interface GroupSwitch {
  from: string;
  to: string;
  reason: string; // English, member names and numbers only
  failover?: boolean;
  at: string;
}

export interface SystemProxy {
  enabled: boolean;
  server?: string;
  owned?: boolean; // Linker set it (another app's proxy is enabled but not owned)
}

export interface Status {
  version: string;
  core: string;
  core_version: string;
  running: boolean;
  mode: "rule" | "global" | "direct";
  listen: string;
  system_proxy?: SystemProxy;
  home: string;
  revision: string;
  nodes: number;
  groups?: GroupState[];
  last_error?: string;
  last_error_code?: string;
  last_error_args?: Record<string, string>;
  warnings?: string[];
  nicknames?: Record<string, string>;
  // The person's own policy groups that app, site and device routes can
  // name as group:<name> (not the main group, automatic ones or apps' own).
  route_groups?: string[];
  via?: Record<string, string>; // proxy chains: node -> node or group it connects through
  tun?: boolean; // enhanced mode (the saved choice)
  apps_blocked?: number; // apps blocked when Linker is off (Windows)
  // What sends this computer's traffic to a running Linker; "none": neither
  // the system proxy nor enhanced mode (only apps set to use its address).
  capture?: "tun" | "system_proxy" | "none";
  // The direct DNS server when it falls back (enhanced or gateway mode,
  // direct DNS "system"): failing while the network's DNS server does not
  // answer and the fallbacks do.
  direct_dns?: { failing?: boolean; since?: string; fallbacks: string[]; fallback_answers?: number };
  // Windows: enhanced mode is saved, but this app is not elevated, so the
  // core runs in normal mode until the person restarts as administrator.
  tun_needs_admin?: boolean;
  // Windows: this app process holds administrator rights (UAC).
  admin?: boolean;
  // Windows: enhanced mode works by restarting the app elevated.
  admin_supported?: boolean;
  helper?: "ready" | "outdated" | "missing" | ""; // the Linker Helper enhanced mode needs
  helper_update?: boolean; // a ready helper from another Linker release: an update is offered
  // Enhanced mode is on and the core runs in an outdated Linker Helper:
  // this version's core changes are not active until it is updated.
  helper_stale?: boolean;
  // Set while Linker reconnects by itself after the Linker Helper restarted
  // unexpectedly ("reconnecting"), or when it gave up ("failed").
  helper_recovery?: { state: "reconnecting" | "failed"; since: string; tries?: number; error?: string };
  // macOS 13+: the Linker Helper bundled in the app, as SMAppService sees it.
  // requires_approval: allow it in System Settings (POST /v1/helper/approve opens it).
  helper_registration?: "not_registered" | "enabled" | "requires_approval" | "not_found";
  // Set when this Linker cannot install the helper itself (CLI daemon, Linux):
  // the command a person runs, and whether it installs a service or keeps running.
  helper_setup?: { command: string; mode: "install" | "run" };
  start_issue?: StartIssue; // why the last start failed, when there is a fix
  network_policy?: string; // the network policy in force (it may set mode)
  // Optional parts this platform offers: unlock (service checks) is false
  // in the phone apps and absent from Linkers that do not have it.
  features?: { network_audit: boolean; platform?: string; auto_backup?: boolean; unlock?: boolean; tailscale?: boolean };
  // The current subscription: the one source the main group takes lines
  // from ("profile", "subscription:<name>"); absent otherwise. Several
  // sources in use show as sources[].enabled.
  lines_from?: string;
  sources?: LineSource[];
  // The UI's accent colour, kept by Linker for the app and the LAN web UI
  // alike; accent_chosen is false while it is the default nobody picked.
  // Absent from Linkers older than the setting.
  accent?: string;
  accent_chosen?: boolean;
  // Rule data the running core waits for (no copy yet: its rules match
  // nothing meanwhile); absent when every rule set has a copy.
  rule_data?: RuleDataState;
}

export interface RuleDataState {
  pending: string[]; // names as GET /v1/rulesets shows them
  downloading?: boolean;
  error?: string; // the last failed try
}

// LineSource is the lines added by hand (id "profile") or a subscription
// (id "subscription:<name>"); enabled says whether its lines are in use
// (absent from older Linkers, where lines_from alone says).
export interface LineSource {
  id: string;
  name?: string;
  lines: number;
  enabled?: boolean;
}

// Notification is something Linker tells people about (GET /v1/notifications).
export interface Notification {
  id: number;
  time: string;
  category: string; // subscription, enhanced, update, failover, network
  code: string; // what it is, for translation (note.<code>.title / .body)
  args?: Record<string, string>;
  text: string; // English
  page: string; // the page that shows more
}

export interface Notifications {
  settings: Record<string, boolean>;
  recent: Notification[];
}

export interface Change {
  dry_run: boolean;
  applied: boolean;
  revision: string;
  reloaded: boolean;
  changed?: boolean;
  summary: string;
  summary_code?: string; // what it did, for translation (docs/api.md, summary codes)
  summary_args?: Record<string, string>;
  warnings?: string[];
  system_proxy_reason?: string; // why the system proxy was not set along with it (docs/api.md, reason codes)
  selected?: { group: string; member: string }; // a line the change picked on its own
  backup_id?: string; // the recovery point saved just before the change: what Undo restores
  backup_at?: string;
  // What a change to the profile adds, removes or updates, item by item (a dry run: would).
  changes?: ChangeItem[];
  changes_more?: number;
}

// proxyFailure is why the system proxy was not set along with a change that
// did the rest, as an error to show; undefined without a known reason.
export function proxyFailure(ch: Change): LinkerError | undefined {
  if (!ch.system_proxy_reason) return undefined;
  const message = ch.warnings?.find((w) => w.startsWith("system proxy:")) ?? "";
  return new LinkerError({ error: "unavailable", message, retryable: false, reason_code: ch.system_proxy_reason });
}

export interface ChangeItem {
  action: "add" | "remove" | "update" | string;
  kind: string;
  name: string;
}

export interface StartIssue {
  reason: "port_in_use" | string;
  setting: "listen" | "browser_listen" | "socks_listen" | "http_listen" | "";
  listen: string;
  free_listen?: string;
  // The program listening on the busy address, where the system tells;
  // holder_linker: another copy of Linker itself.
  holder_pid?: number;
  holder_name?: string;
  holder_linker?: boolean;
}


export interface NodeInfo {
  name: string;
  type: string;
  server: string;
  port: number;
  source: string;
  via?: string;
  missing_credentials?: boolean; // restored without its password or key: refuses connections until given
  tls?: { enabled: boolean; sni?: string; reality?: unknown };
  transport?: { type: string };
  // Overrides that added or changed the node (field names only).
  added_by?: string;
  changed_by?: { override: string; fields: string[] }[];
  // A line of the profile that a subscription also serves (every field but
  // the name the same): that line's name, and the subscription.
  same_as?: string;
  same_as_subscription?: string;
}

// A profile line a subscription also serves. twin is the subscription's
// line: as named now in a list, as named after the removal in its result.
export interface DuplicateLine {
  name: string;
  subscription: string;
  twin: string;
  refs?: string[];
}

export interface Delay {
  name: string;
  ms?: number;
  error?: string;
  error_code?: string; // delay.timeout, delay.refused, delay.dns, delay.tls, delay.closed, delay.failed
  at?: string; // when it was measured
}

// GoneLine: the line an entry names is in no subscription now (the
// provider dropped or renamed it). The entry is kept and uses it again once
// it is back; meanwhile its traffic uses `using`: the main group, or REJECT
// when that has no line left (never DIRECT).
export interface GoneLine {
  line: string;
  using: string;
}

export interface Rule {
  type: string;
  value?: string;
  policy: string;
  no_resolve?: boolean;
  line: string;
  conditions?: Rule[]; // AND, OR, NOT: their parts (rules without policy); SUB-RULE: its condition
  sub?: string; // SUB-RULE: the sub-rule table it enters (policy is empty)
  source?: RuleSource; // inferred role of the condition
  error?: string; // set when Linker cannot read the line
  removed_by?: string; // an override deletes it from the rules in force
  gone?: GoneLine; // its policy is a line that is gone now
}

// OverrideRule is a rule an override adds (GET /v1/rules overrides): it
// goes before rules[before] (rules.length: at the end), and is edited in
// its override.
export interface OverrideRule extends Rule {
  override: string;
  before: number;
}

export type RuleSource = "device" | "app" | "browser" | "site" | "category" | "list" | "final" | "manual";

export interface RuleTypeInfo {
  type: string;
  kind: string; // domain, keyword, regex, cidr, country, category, process, path, port, protocol, asn, subnet, network, ruleset, user, logical, final, text
  example?: string;
  no_resolve?: boolean;
  logical?: boolean;
  max_conditions?: number;
}

// Listener: an extra local proxy port with its own routing (rules: a
// sub-rule table, policy: one policy, neither: the main rules).
export interface Listener {
  name: string;
  type: "mixed" | "socks" | "http";
  listen: string;
  users?: { username: string; password: string }[]; // passwords are *** unless secrets
  rules?: string;
  policy?: string;
  // limit: a speed cap in Mbit/s shared by all the port's connections;
  // left out when saving keeps the saved one, {} removes it.
  limit?: { down?: number; up?: number };
}

// Magpie (a gateway for AI accounts) on this computer, and the listener
// named "magpie" that gives it a proxy port of its own.
export interface Magpie {
  running: boolean;
  listener?: Listener;
  proxy?: string; // the listener's address, for Magpie's proxy setting
  free_listen?: string; // without a listener: a free address for one
}

export interface ListenerList {
  listeners: Listener[];
  sub_rules: string[]; // table names
  warnings?: string[]; // open to other devices without a password
}

// SubRuleTable: a named rule table that listeners and SUB-RULE rules use.
// Without a final MATCH, what it does not match falls back to the main rules.
export interface SubRuleTable {
  name: string;
  rules: string[];
  listeners?: string[];
  sub_rules?: number; // SUB-RULE rules that enter it
}

export interface RuleTypes {
  types: RuleTypeInfo[];
  policies: string[]; // DIRECT, REJECT, groups, nodes
  groups: string[];
  rule_sets: string[];
  categories?: { id: string; matches: string[] }[];
}

export interface EffectiveRule extends Rule {
  index?: number;
  layer?: string;
  display_policy?: string;
}

export interface RuleList {
  revision: string;
  preview_base?: string;
  rules: Rule[];
  overrides?: OverrideRule[];
  effective?: EffectiveRule[];
}

export interface RuleSample {
  host: string;
  process?: string;
  port?: number;
  network?: string;
  ips?: string[];
}

export interface RuleEditRequest {
  kind: "add" | "update" | "move" | "remove" | "category";
  rule?: string;
  index?: number;
  position?: number;
  before_rule?: string;
  from?: number;
  to?: number;
  category?: string;
  policy?: string;
  sample?: RuleSample;
}

export interface RuleShadow {
  kind: "covered" | "removed";
  rule: string;
  index?: number;
  ordinal?: number;
  layer?: string;
  position?: number;
}

export interface RuleEditPreview {
  preview_id: string;
  expires_at: string;
  revision: string;
  kind: RuleEditRequest["kind"];
  rule?: Rule;
  index: number;
  ordinal?: number;
  changed: boolean;
  can_apply: boolean;
  shadow?: RuleShadow;
  impacts: { host: string; process?: string; before: Explanation; after: Explanation; certain: boolean }[];
  changes: Change["changes"];
  warnings?: string[];
}

export interface RuleEditResult extends Change {
  changed: boolean;
  saved: boolean;
  live: boolean;
  mode: string;
  shadow?: RuleShadow;
  apply_error?: ApiError;
  undo_base?: string;
}

export interface RuleCheckResult {
  ok: boolean;
  rule?: Rule;
  error?: string;
  suggestion?: string;
}

export interface RenameRule {
  pattern: string;
  replace: string;
}

// SubscriptionUsage: the plan as the provider reports it.
export interface SubscriptionUsage {
  upload: number;
  download: number;
  used: number;
  total: number; // 0: no limit given
  remaining: number;
  expire?: string;
  days_left?: number;
  alert?: "expired" | "exhausted" | "expiring" | "low";
}

export interface Subscription {
  name: string;
  url: string; // masked: scheme://host/…
  interval?: string; // empty: update by hand
  filter?: string;
  exclude?: string;
  rename?: RenameRule[];
  flag?: boolean;
  user_agent?: string; // empty: Linker's own
  // "system_proxy": updates through this computer's proxy setting when it
  // is another program's; empty: automatically.
  update_via?: string;
  // Set when update_via is system_proxy but the last update went
  // automatically: "linker", "none", "pac" or "unreadable".
  update_via_note?: string;
  nodes: number;
  updated_at?: string; // last successful update
  last_attempt?: string;
  last_error?: string;
  last_error_code?: string;
  last_error_args?: Record<string, string>;
  failures?: number; // failed updates in a row
  usage?: SubscriptionUsage;
  suggested_interval?: string;
}

// SubscriptionSet edits a subscription; omitted fields stay.
export interface SubscriptionSet {
  name: string;
  interval?: string;
  filter?: string;
  exclude?: string;
  rename?: RenameRule[];
  flag?: boolean;
  user_agent?: string; // "" goes back to Linker's own
  update_via?: string; // "" (automatic) or "system_proxy"
  // Renames the subscription; groups, the lines setting and overrides that name it follow.
  new_name?: string;
  dry_run?: boolean;
}

export interface SubscriptionPreview {
  nodes: { original: string; name: string; kept: boolean }[];
  total: number;
  kept: number;
  renamed: number;
  follow?: { name: string; new_name?: string; where: string[] }[];
  lost?: { name: string; where: string[] }[];
}

export interface Explanation {
  mode: string;
  rule?: string;
  rule_index?: number;
  policy: string;
  chain?: string[];
  node?: string;
  uncertain?: { index: number; rule: string; note?: string }[];
  // layer: the temporary rule (its id) or module (module:<name>) whose
  // rule matched; rule_index is then empty.
  layer?: string;
  listener?: string; // the listener the request came in on
  sub_rule?: string; // the sub-rule table whose rule matched (sub_index in it)
  sub_index?: number;
  fell_back?: boolean; // the listener's table matched nothing: the main rules decided
  note?: string;
}

export interface ImportResult extends Change {
  format: string;
  imported: string[];
  skipped?: { item: string; reason: string; code?: string }[]; // code: a kind of line Linker can't connect with (xhttp, amneziawg, ...)
  in_subscription?: Record<string, string>; // not added: a subscription serves it (name -> subscription)
}

export interface Traffic {
  running: boolean;
  up_bps: number;
  down_bps: number;
  up_total: number;
  down_total: number;
  connections: number;
  history: { up: number; down: number }[];
}

export interface Connection {
  source_ip?: string;
  source_port?: string;
  source_name?: string;
  id: string;
  network: string;
  host: string;
  dest_ip?: string;
  dest_port?: string;
  process?: string;
  inbound?: string;
  rule: string;
  chain: string[];
  upload: number;
  download: number;
  start: string;
  end?: string; // set once closed
}

// Request is one entry of the request history: an open connection
// (active) or a recently closed one.
export interface Request extends Connection {
  app?: string;
  via?: "direct" | "proxy" | "reject";
  active?: boolean;
  // Where the matched rule comes from: override:<name>, module:<name>
  // or a temporary rule's id; none for the person's own rules.
  layer?: string;
  rule_index?: number;
  rule_revision?: string;
  // Why the connection failed: the node and the kind of failure in
  // English, and the kind as a code (reason.conn.*).
  error?: string;
  error_code?: string;
  // How many requests this row stands for with collapse: repeats next to
  // each other (same target, app, line and outcome). Absent for one.
  count?: number;
  // An open connection's live speed in bytes per second, smoothed over a
  // few seconds by the daemon; absent when closed or not measured yet.
  up_bps?: number;
  down_bps?: number;
}

// Usage is GET /v1/stats: data used per day (last N days) and per month,
// oldest first, each split by app and by line (node, DIRECT, REJECT).
export interface UsageItem {
  name: string;
  up: number;
  down: number;
}

export interface UsageDay {
  date: string; // 2006-01-02, or 2006-01 for a month
  up: number;
  down: number;
  apps: UsageItem[];
  vias: UsageItem[];
  devices: UsageItem[];
}

export interface Usage {
  days: UsageDay[];
  months: UsageDay[];
}

// UsageSeries is GET /v1/stats/series: data used over time by app, line or
// device. Buckets are hours of today (2006-01-02T15) or days (2006-01-02),
// oldest first; Total and each item's series line up with them. Items are
// largest first, then at most one item with other: true (the rest).
export type UsageBy = "app" | "line" | "device";
export type UsageRange = "today" | "7d" | "30d";

export interface UsagePoint {
  up: number;
  down: number;
}

export interface UsageSeriesItem {
  name: string;
  label?: string; // a device's name, when known
  up: number;
  down: number;
  series: UsagePoint[];
  other?: boolean;
}

export interface UsageSeries {
  by: UsageBy;
  range: UsageRange;
  buckets: string[];
  total: UsagePoint[];
  up: number;
  down: number;
  items: UsageSeriesItem[];
}

// Built-in Tailscale configuration and status from /v1/tailscale.
export interface TailscaleConfig {
  name?: string;
  control_url?: string;
  hostname?: string;
  ephemeral?: boolean;
  accept_routes?: boolean;
  accept_search_domain?: boolean;
  exit_node?: string;
  exit_node_allow_lan_access?: boolean;
  advertise_routes?: string[];
  advertise_exit_node?: boolean;
  advertise_tags?: string[];
  allow_local_ports?: number[];
  taildrop_dir?: string;
}

export interface TailnetPeer {
  id: string;
  host_name?: string;
  dns_name?: string;
  ips?: string[];
  owner?: string;
  os?: string;
  expired?: boolean;
  online?: boolean;
  exit_node?: boolean;
  exit_node_option?: boolean;
}

export interface TailscaleStatus {
  configured: boolean;
  running: boolean;
  policy?: string;
  tailnet?: string;
  state?: string;
  auth_url?: string;
  self?: TailnetPeer;
  peers?: TailnetPeer[];
  exit_node?: TailnetPeer;
  exit_node_want: string;
  exit_node_from: string;
  exit_node_error?: string;
  exit_node_error_code?: string;
  joined: boolean;
  key_saved: boolean;
  external_client?: string;
  config?: TailscaleConfig;
  profile_revision?: string;
  error?: string;
}

export interface TailscaleSet {
  config?: TailscaleConfig;
  off?: boolean;
  preserve_external?: boolean;
  profile_revision: string;
  dry_run?: boolean;
}

// Network is GET /v1/network: the network this computer is on and the
// network policies (switch mode or lines by network).
export interface NetworkSnapshot {
  interface?: string;
  type?: "wifi" | "ethernet" | "other";
  addrs?: string[];
  gateway?: string;
  router_mac?: string;
  ssid?: string;
  ssid_hidden?: boolean; // on Wi-Fi, but the OS hides the name
}

export interface NetworkMatch {
  ssid?: string[];
  router?: string[];
  gateway?: string[];
  cidr?: string[];
  type?: string[];
}

export interface NetworkPolicy {
  name: string;
  match: NetworkMatch;
  mode?: string;
  select?: Record<string, string>;
}

export interface NetworkInfo {
  network: NetworkSnapshot;
  known: boolean;
  policy?: string; // the matching policy
  mode?: string; // what it still sets
  select?: Record<string, string>;
  policies: NetworkPolicy[];
}

export interface GatewayPowerHold { supported: boolean; enabled: boolean; held: boolean; reason?: string; detail?: string }
export interface LAN {
  allow_lan: boolean;
  running: boolean;
  listen: string;
  port: number;
  addresses: { ip: string; interface: string }[];
  // Set when devices on the network give a username and password; the
  // password is "***" unless asked with secrets. An older daemon leaves it out.
  auth?: { username: string; password: string; password_set: boolean };
  // Router mode (a Linux router running Linker as root).
  gateway?: { supported: boolean; enabled: boolean; interfaces: string[]; dns_listen: string; lan_dns: boolean };
  /** Gateway mode on this computer (docs/lan-devices.md#gateway-mode). */
  desktop_gateway?: {
    supported: boolean; enabled: boolean; active: boolean; reason?: string; detail?: string; interface?: string;
    addresses?: { ip: string; netmask: string; prefix: number }[]; dns: boolean; dns_error?: string;
keep_awake?: GatewayPowerHold; keep_lid_awake?: GatewayPowerHold;
  };
}
export interface Device {
  id?: string;
  addresses?: string[];
  custom_name?: boolean;
  legacy?: boolean;
  bind_mac?: string;
  address_rule?: string;
  address_rules?: {ip: string; policy: string; route: string; gone?: GoneLine}[];
  ip: string;
  name?: string;
  up: number;
  down: number;
  active: number;
  last_seen?: string;
  recent: Request[];
  route: string;
  policy?: string;
  gone?: GoneLine; // its rule's line is gone now (route is still node:<it>)
  mac?: string; // from the router's DHCP leases
  // "lan" (the default an older daemon leaves out) or "tailnet": a peer of
  // the built-in tailnet, listed whether or not it ever used this computer.
  source?: "lan" | "tailnet";
  tailnet?: { online: boolean; uses_this_machine: boolean; addresses: string[] };
}
// One line of Linker's own or the core's log, already masked.
export interface LogEntry {
  id: number;
  time: string;
  level: "trace" | "debug" | "info" | "warn" | "error";
  source: "core" | "linker";
  text: string;
}
export interface LogQuery {
  since?: number;
  level?: string;
  source?: string;
  q?: string;
  limit?: number;
}
export interface LogList {
  logs: LogEntry[];
  next: number;
  level: string; // what is being kept
  boot?: string; // new when the daemon restarted: read again from since=0
}
export interface RequestQuery {
  app?: string;
  host?: string;
  via?: string;
  state?: "active" | "closed" | "failed";
  q?: string; // every word must match, -word must not, "a phrase" is one word
  collapse?: boolean;
  limit?: number;
}

export interface Settings {
  profile_revision?: string;
  tun_preserve_tailscale?: boolean;
  listen: string;
  allow_lan: boolean;
  // The LAN password: devices on the network give lan_user and its
  // password; "" turns it off. lan_password is never read back, only
  // lan_password_set; a PATCH with only lan_password keeps the username.
  lan_user?: string;
  lan_password?: string;
  lan_password_set?: boolean;
  browser_listen: string;
  socks_listen?: string; // extra SOCKS-only port, "" = off
  http_listen?: string; // extra HTTP-only port, "" = off
  ipv6?: boolean; // false: IPv4 only, IPv6 connections refused
  ipv6_allow_ula?: boolean; // with ipv6 off: allow non-public (ULA) IPv6, still filter/refuse public IPv6
  tun_stack?: "system" | "gvisor" | "mixed" | string; // enhanced mode's stack
  tun_mtu?: number; // enhanced mode's MTU, 1280-9000; 0 = the core's default
  tun_strict_route?: boolean; // enhanced mode keeps traffic from going around it
  fake_ip_filter?: string[]; // names that keep real answers while Fake IP is on (Clash syntax)
  test_url: string;
  dns_remote: string[];
  // How dns_remote is reached: "proxy" (default) or "direct". An older daemon leaves it out.
  dns_remote_detour?: "proxy" | "direct";
  dns_direct: string[];
  // Leaving a DNS collection out of a PUT keeps it.
  dns_hosts?: Record<string, string[]>;
  dns_servers?: DNSServer[];
  dns_policy?: DNSPolicy[];
  launch_at_login?: boolean;
  log_level?: string; // trace, debug, info, warn, error: what the log keeps
  launch_at_login_supported: boolean;
  menu_bar_speed?: boolean; // only in the app: speed next to the menu-bar icon
  launch_silently?: boolean; // only in the app: opened at login, start in the tray without the window
  lightweight_window?: boolean; // only in the app: closing the window frees it
  hide_dock_icon?: boolean; // only in the app on macOS: closing the window hides the Dock icon
  update_reminders?: boolean; // look for new releases by itself and say so (default true)
  quick_links_trusted?: string[]; // only in the app: linker:// kinds that run without asking
  accent?: string; // the UI's accent colour (mist, sage, mint, clay, mono)
  accent_chosen?: boolean;
  // The home page's cards (home/layout.ts); absent while it is the default.
  home_layout?: HomeLayoutData;
  home_layout_reset?: boolean; // PATCH only: back to the default
}

// GET /v1/performance: what Linker's own processes use (docs/api.md).
export interface ProcessStats {
  role: "linker" | "helper" | string;
  pid?: number;
  memory?: number; // bytes: the OS's figure (memory_source "os") or the Go runtime's ("go")
  memory_source?: "os" | "go";
  go_memory?: number;
  go_heap?: number;
  goroutines?: number;
  cpu_percent?: number; // of one processor, since the previous request; absent on the first
  started?: string;
  unreported?: boolean; // a helper too old to measure itself
}
export interface Performance {
  at: string;
  memory: number;
  processes: ProcessStats[];
  // "high": above 1 GB for half a minute; "growing": kept rising over the
  // last half hour (from: the memory it began at). Absent when fine.
  alert?: { kind: "high" | "growing" | string; since: string; from?: number };
  history?: { at: string; memory: number }[]; // ?history=true: every 10 s, the last hour
  core_starts?: CoreStart[]; // the latest, oldest first; absent from older Linkers
}
// One start of the proxy core: reload when it replaced a running one (open
// connections ended), enhanced when the Linker Helper runs it.
export interface CoreStart {
  at: string;
  took_ms: number;
  reload?: boolean;
  enhanced?: boolean;
  failed?: boolean;
}

export type HomeCardSize = "third" | "twoThirds" | "full";
export interface HomeLayoutData {
  version: number;
  cards: { id: string; size?: HomeCardSize }[];
}

export interface NodeShare {
  name: string;
  uri: string;
  secrets: boolean;
  source: string;
  warnings?: string[];
}

export interface NodeExport {
  format: string;
  filename: string;
  content: string;
  secrets: boolean;
  nodes: string[];
  skipped?: { name: string; reason: string; code: string }[];
  from_subscription?: { name: string; subscription: string }[];
  warnings?: string[];
}

export interface DNSPolicy {
  match: string;
  server?: string;
  resolver?: string;
}

export interface DNSServer {
  name: string;
  url: string;
  via: string;
}

export interface DNSQueryResult {
  name: string;
  type: string;
  step: string;
  server: string;
  address?: string;
  via?: string;
  resolver?: string;
  match?: string;
  reason: string; // English, for agents; the app translates reason_code
  reason_code: string;
  reason_args?: Record<string, string>;
  hosts?: string[];
  alias?: string;
  fake_ip: boolean;
  uncertain?: string[];
  live: boolean;
  rcode?: string;
  answers?: { name: string; type: string; ttl: number; data: string }[];
  live_error?: string;
}

export interface SiteResult {
  id: string;
  name: string;
  url: string;
  ok: boolean;
  ms?: number;
  status?: number;
  error?: string;
  via?: string;
}

/** GET/POST /v1/route/check: where common sites really go now. */
export interface RouteCheckSite {
  id: string;
  name: string;
  host: string;
  category: "china" | "russia" | "iran" | "global" | "ai";
  /** Visited when no site is asked for. */
  usual?: boolean;
}
export interface RouteCheckResult extends RouteCheckSite {
  /** Any HTTP status means reached (a 403 too). */
  reached: boolean;
  status?: number;
  latency_ms?: number;
  tries: number;
  failed?: number;
  fail?: "proxy" | "connect" | "timeout" | "reset" | "tls" | "http";
  fail_text?: string;
  rule?: string;
  layer?: string;
  chain?: string[];
  predicted?: string;
  predicted_rule?: string;
  predicted_unsure?: boolean;
  hint?: "china_via_line" | "russia_via_line" | "iran_via_line" | "blocked_direct" | "differs";
}
export interface RouteCheck {
  checked_at?: string;
  mode?: string;
  results: RouteCheckResult[];
  sites: RouteCheckSite[];
}

export interface Probe {
  target?: string;
  samples: number;
  lost: number;
  avg_ms?: number;
  jitter_ms?: number;
  bad: boolean;
}

export interface Diagnosis {
  verdict: "ok" | "local" | "line" | "offline" | "off";
  local: Probe;
  line?: Probe;
  node?: string;
  checked_at: string;
}

export interface SiteRoute {
  route: string; // off, proxy, auto, a country code, node:<name>, direct, reject or custom
  policy?: string;
  overridden_by?: string; // the module whose rules decide this first
  gone?: GoneLine; // policy is a line that is gone now (route is still node:<it>)
}

export interface SiteCategory extends SiteRoute {
  id: string;
  rules: string[];
}

export interface SiteRule extends SiteRoute {
  domain: string;
  exact?: boolean;
}

// A downloaded rule set (GET /v1/rulesets): a rule list, IP-ASN data, or
// GeoIP / GeoSite data. source has anything that may be a token masked.
export interface RuleSetInfo {
  name: string;
  kind: "list" | "asn" | "geoip" | "geosite";
  source: string;
  loaded: "local" | "core" | "waiting";
  format?: string;
  updated_at?: string;
  tried_at?: string;
  bytes?: number;
  rules?: number;
  error?: string;
  interval?: string;
}
export interface RuleSetUpdateResult {
  results: { name: string; changed?: boolean; bytes?: number; rules?: number; error?: string }[];
  reload: "none" | "reloaded" | "would_reload";
  reload_reason?: string;
  reload_for?: string[]; // the sets whose first copy or changed rules are the reason
  dry_run?: boolean;
}
export interface RuleListInfo extends SiteRoute {
  name: string;
  url: string;
  format?: string;
  interval?: string;
  kind?: string;
  rules?: number;
  skipped?: number;
  updated_at?: string;
  error?: string;
}

export interface Sites {
  categories: SiteCategory[];
  sites: SiteRule[];
  lists: RuleListInfo[];
  final: SiteRoute;
}

// Temporary makes a route last only a while (docs/api.md): for a
// duration (30m, 2h) or until a time (RFC 3339).
export interface Temporary {
  for?: string;
  until?: string;
}

export interface SiteRouteRequest extends Temporary {
  category?: string;
  domain?: string;
  exact?: boolean;
  list?: string;
  final?: boolean;
  via: string;
}

// ModuleSkip is a part of a module Linker did not take, and why.
export interface ModuleSkip {
  section: string;
  line?: number;
  lines?: number;
  code: string; // mod.reason.<code> in the app's texts
  key?: string;
  reason: string; // English
}

// ModulePreview is what adding or updating a module would do
// (docs/modules.md); nothing changes until applyModule(preview_id).
export interface ModulePreview {
  preview_id?: string;
  kind: "add" | "update";
  name: string;
  description?: string;
  expires?: string;
  rules: number;
  hosts: number;
  dns_policy: number;
  sites: string[];
  sites_more?: number;
  overrides?: string[];
  skipped?: ModuleSkip[];
  rules_added?: string[];
  rules_removed?: string[];
  hosts_changed?: string[];
  dns_changed?: string[];
  unchanged?: boolean;
}

// ModuleInfo is one module (GET /v1/modules), in the order they apply.
export interface ModuleInfo {
  name: string;
  description?: string;
  source: string; // "text", or the https address (masked)
  remote: boolean;
  interval?: string;
  enabled: boolean;
  via: string;
  rules: string[];
  hosts: number;
  dns_policy: number;
  skipped?: ModuleSkip[];
  left_out?: string[];
  added: string;
  updated: string;
  checked?: string;
  last_error?: string;
  update?: ModulePreview;
}

export interface ModuleSource {
  url?: string;
  text?: string;
  name?: string;
  via?: string;
  interval?: string;
}

// TempRule is a temporary rule in force (GET /v1/temporary).
export interface TempRule {
  id: string;
  subject: string; // site:<domain>, category:<id>, list:<name>, app:<name>, rule:<match>
  code: string; // what it does, as a summary code
  args?: Record<string, string>;
  text: string; // English
  via: string;
  rules: string[];
  created: string;
  expires: string;
  switches_live: boolean;
  fallback?: string;
}

export interface UpdateInfo {
  current: string;
  disabled?: string;
  latest?: string;
  newer: boolean;
  notes?: string;
  url?: string;
  published?: string;
  asset?: string;
  checked_at?: string;
  error?: string;
  error_kind?: "rate_limited" | "unreachable" | "failed";
  downloaded?: boolean;
  can_install?: boolean;
  // While a download runs: how far (bytes; total 0 when unknown).
  downloading?: boolean;
  progress?: { done: number; total: number };
  // Why the last download failed, and its reason code (reason.update.*).
  download_error?: string;
  download_error_code?: string;
  reminders?: boolean; // update_reminders: off, the new-version card stays away (older daemons: absent, on)
  dismissed?: string; // the release not to remind of (POST /v1/update/dismiss)
}

export interface AppInfo {
  name: string;
  path: string;
  match: string;
  matches?: string[];
  route?: string; // follow, auto, proxy, direct, a country code, or custom
  background?: boolean;
  routes?: { via: string; count: number; hosts: string[] | null }[]; // open connections by where they go
  last_seen: string;
  last_host?: string;
  via?: string;
  rule?: string;
  gone?: GoneLine; // its rule's line is gone now (route is still node:<it>)
  blocked?: boolean; // no network unless Linker carries it (GET /v1/appblock)
  self?: boolean; // Linker itself
}

// GET /v1/appblock: apps blocked when Linker is off (Windows).
export interface AppBlockStatus {
  supported: boolean;
  apps: { name: string; path: string; folder: string; programs: number; problem?: string }[];
  programs: number;
  in_sync: boolean;
  stale?: string[]; // updated since the filters were set: sync
  leftover?: number; // blocked programs no listed app asks for: sync
  needs_admin: boolean;
  tun_permit: boolean;
  error?: string;
}

export interface AppBlockChange extends Change {
  programs?: string[];
  status: AppBlockStatus;
}

export interface Region {
  country?: string;
  city?: string;
  area?: string;
  org?: string;
  ip?: string;
  checked_at: string;
  error?: string;
}

// Service checks (docs/api.md, GET /v1/unlock): which services work
// through which line. A result never carries an address.
export type UnlockStatus = "available" | "partial" | "blocked" | "unknown" | "error";
export interface UnlockResult {
  status: UnlockStatus | string;
  region?: string; // ISO 3166 code, when the service says which
  checked_at: string;
  error?: "rate_limited" | "timeout" | "failed" | "canceled" | string;
  // With error "failed": where it broke down. A fixed word, never an address.
  cause?: "core" | "dns" | "connect" | "tls" | "closed" | "http" | "request" | "other" | string;
}
export interface UnlockTarget {
  id: string;
  name: string;
  category: "streaming" | "ai" | "other" | string;
}
export interface UnlockState {
  targets: UnlockTarget[];
  list: { source: string; updated?: string };
  results: Record<string, Record<string, UnlockResult>>; // line -> service -> result
  running?: boolean;
}
export interface UnlockCheckRequest {
  nodes?: string[];
  group?: string;
  targets?: string[];
  force?: boolean;
  dry_run?: boolean;
}
export interface UnlockCheck {
  results: Record<string, Record<string, UnlockResult>>;
  checked: number;
  skipped?: Record<string, string[]>;
  rate_limited?: string[];
  canceled?: boolean;
  dry_run?: boolean;
  pending?: Record<string, string[]>; // dry run: what would be asked
}

// The LAN web UI behind a proxy that drops cookies (a myco page): the
// sign-in page keeps the session id for this tab, and every request sends
// it in a header.
const sessionKey = "linker.session";
function sessionHeaders(): Record<string, string> {
  try {
    const s = sessionStorage.getItem(sessionKey);
    return s ? { "X-Linker-Session": s } : {};
  } catch {
    return {};
  }
}
export function signedOut() {
  try {
    sessionStorage.removeItem(sessionKey);
  } catch {
    // nothing kept
  }
  location.assign("/login");
}

// blobBase64 is a blob's bytes in base64 (for the app's save route).
function blobBase64(b: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).replace(/^data:[^,]*,/, ""));
    r.onerror = () => reject(r.error);
    r.readAsDataURL(b);
  });
}

// timeoutMs, when set, gives up on a request that gets no answer (a stuck
// daemon), failing with a TypeError like a network error.

// ---- AI assistant (docs/assistant.md) ----

export interface AssistantModel {
  provider: string;
  id: string;
  name: string;
  input_usd_mtok?: number;
  output_usd_mtok?: number;
  default?: boolean;
}

export interface AssistantUsage {
  month?: string;
  input: number;
  output: number;
  cache_read?: number;
  cache_write?: number;
  cost_estimate?: number;
}

export interface AssistantInfo {
  enabled: boolean;
  provider: "anthropic" | "openai" | string;
  model: string;
  base_url?: string;
  effort?: string;
  key_set: boolean;
  key_sets: Record<string, boolean>;
  ready: boolean;
  budget_usd_month?: number;
  lan_web: boolean;
  usage: AssistantUsage;
  models: AssistantModel[];
  store?: string;
  delegates?: { kind: string; path: string }[];
}

export interface AssistantSettings {
  enabled?: boolean;
  provider?: string;
  model?: string;
  base_url?: string;
  effort?: string;
  budget_usd_month?: number;
  lan_web?: boolean;
}

export interface AssistantProposal {
  id: string;
  conversation: string;
  tool: string;
  args: Record<string, unknown>;
  class: "change" | "destructive" | string;
  title: string;
  title_code?: string;
  title_args?: Record<string, string>;
  preview?: Change & { changes?: { action: string; kind: string; name: string }[]; changes_more?: number; [k: string]: unknown };
  dry_run: boolean;
  untrusted?: boolean;
  status: "pending" | "applied" | "rejected" | "expired" | "failed" | string;
  result?: Change & { [k: string]: unknown };
  error?: ApiError;
  backup_id?: string;
  created_at: string;
  done_at?: string;
}

export interface AssistantEvent {
  id: number;
  seq: number;
  time: string;
  type: "user" | "text" | "tool" | "proposal" | "usage" | "note" | "error" | "done" | string;
  text?: string;
  tool?: { id: string; name: string; args?: Record<string, unknown>; status: "running" | "done" | "error" | string; error?: string };
  proposal?: AssistantProposal;
  usage?: AssistantUsage;
  code?: string;
  args?: Record<string, string>;
  message?: string;
  stop?: string;
}

export interface AssistantConversationInfo {
  id: string;
  title: string;
  provider: string;
  model: string;
  created_at: string;
  updated_at: string;
  running: boolean;
  pending: number;
}

export interface AssistantConversation extends AssistantConversationInfo {
  events: AssistantEvent[];
  seq: number;
}

async function call<T>(method: string, path: string, body?: unknown, timeoutMs?: number): Promise<T> {
  const ctl = timeoutMs ? new AbortController() : undefined;
  const timer = ctl && setTimeout(() => ctl.abort(), timeoutMs);
  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers: { ...sessionHeaders(), ...(body === undefined ? {} : { "Content-Type": "application/json" }) },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: ctl?.signal,
    });
  } catch (e) {
    throw e instanceof DOMException && e.name === "AbortError" ? new TypeError("no answer in time") : e;
  } finally {
    if (timer) clearTimeout(timer);
  }
  const text = await res.text();
  let data: unknown = undefined;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    // fall through
  }
  if (!res.ok) {
    const e = data as ApiError | undefined;
    // The LAN web UI (a router): the session ended, so sign in again.
    if (res.status === 401 && e?.reason_code === "web.signed_out") signedOut();
    throw new LinkerError(e?.error ? e : { error: "internal", message: `HTTP ${res.status}`, retryable: res.status >= 500 });
  }
  return data as T;
}

export interface NetworkSnapshot {
  at: string;
  interfaces: {name: string; addresses?: string[]; owner: string; confidence: string}[];
  routes: {family?: string; destination: string; gateway?: string; interface: string; flags?: string}[];
  resolvers: {domain?: string; servers?: string[]; interface?: string; scope: string}[];
  errors?: string[];
}
export interface NetworkAuditReport {
  supported: boolean; tailscale_bypass?: boolean; platform: string; redacted: boolean; snapshot: NetworkSnapshot;
  services?: {service: string; servers: string[]; automatic: boolean}[];
  port53?: string[]; known_software?: string[];
  lookups?: {target: string; interface?: string; error?: string}[];
  findings: {id: string; severity: string; summary: string; evidence?: string[]}[];
  changes?: {dns?: {services: Record<string, {before: string[]; installed: string[]; status: string; error?: string}>}; session?: {started_at: string; stopped_at?: string; before: NetworkSnapshot; active?: NetworkSnapshot; after?: NetworkSnapshot}};
  limitations: string[];
}

export type Hotkeys = {
  supported: boolean;
  ready: boolean;
  bindings: Record<string, string>;
  active: Record<string, string>;
  errors: Record<string, string>;
  action_errors?: Record<string, string>;
  warnings?: Record<string, string[]>;
};

export const api = {
  tailscale: () => call<TailscaleStatus>("GET", "/v1/tailscale"),
  setTailscale: (req: TailscaleSet) => call<Change>("PUT", "/v1/tailscale", req),
  tailscaleLogin: () => call<Change & { state?: string; auth_url?: string }>("POST", "/v1/tailscale/login", {}, 30000),
  tailscaleLogout: () => call<Change>("POST", "/v1/tailscale/logout", {}, 60000),
  tailscaleExitNode: (peer: string) => call<Change>("PUT", "/v1/tailscale/exit-node", { peer }, 20000),
  // passphrase or use_saved_passphrase encrypts the file (.linker-backup.enc).
  exportBackup: (include_secrets = false, backup_id?: string, enc?: { passphrase?: string; use_saved_passphrase?: boolean }) =>
    call<{data: string; filename: string; includes_secrets: boolean; encrypted?: boolean}>("POST", "/v1/profile/backup", {include_secrets, backup_id, ...enc}),
  webdav: () => call<WebDAVSettings>("GET", "/v1/backups/webdav"),
  setWebDAV: (p: WebDAVPatch) => call<WebDAVSettings>("PATCH", "/v1/backups/webdav", p),
  webdavFiles: () => call<{ files: WebDAVFile[] }>("GET", "/v1/backups/webdav/files"),
  testWebDAV: () => call<{ ok: boolean; files: number }>("POST", "/v1/backups/webdav/test", {}),
  uploadWebDAV: () => call<WebDAVUpload>("POST", "/v1/backups/webdav/upload", {}),
  autoBackup: () => call<AutoBackup>("GET", "/v1/backups/schedule"),
  setAutoBackup: (p: AutoBackupPatch) => call<AutoBackup>("PATCH", "/v1/backups/schedule", p),
  runAutoBackup: () => call<{ saved: boolean; backup?: ProfileBackup }>("POST", "/v1/backups/run", {}),
  listBackups: () => call<{backups: ProfileBackup[]; unreadable?: string[]}>("GET", "/v1/profile/backups"),
  previewRestore: (req: RestoreSource) => call<RestorePreview>("POST", "/v1/profile/restore/preview", req),
  restoreBackup: (preview_id: string) => call<Change & {backup_id?: string; warning_details: BackupMessage[]; reload_error?: string}>("POST", "/v1/profile/restore", {preview_id}),
  devices: () => call<{ devices: Device[]; days: number }>("GET", "/v1/devices"),
  lan: (secrets = false) => call<LAN>("GET", secrets ? "/v1/lan?secrets=true" : "/v1/lan"),
  routeDevice: (ip: string, via: string, mac?: string, bind?: boolean) => call<Change>("POST", "/v1/devices/route", { ip, via, mac, bind }),
  nameDevice: (ip: string, name: string, mac?: string) => call<Change>("POST", "/v1/devices/name", { ip, mac, name }),
  setGateway: (enabled: boolean) => call<Change>("POST", "/v1/gateway", { enabled }),
  setGatewayPower: (settings: { keep_awake?: boolean; keep_lid_awake?: boolean; dry_run?: boolean }) => call<Change>("POST", "/v1/lan/gateway/power", settings),
  setLANGateway: (enabled: boolean) => call<Change>("POST", "/v1/lan/gateway", { enabled }),
  networkAudit: (targets: string[] = [], redact = true) => {
    const q = new URLSearchParams({redact: String(redact)});
    targets.forEach(t => q.append("target", t));
    return call<NetworkAuditReport>("GET", `/v1/net/audit?${q}`);
  },
  status: () => call<Status>("GET", "/v1/status", undefined, 5000),
  // The desktop app answers these itself (not the daemon): null outside it.
  // web: the LAN web UI of `linker daemon run --web-addr` (a router).
  openBrowser: (url: string) => call<{ opened: boolean }>("POST", "/v1/app/open-url", { url }),
  hotkeys: () => call<Hotkeys>("GET", "/v1/app/hotkeys", undefined, 5000),
  setHotkey: (action: string, key: string) => call<Hotkeys>("PATCH", "/v1/app/hotkeys", { action, key }, 10000),
  appInfo: () => call<{ app: boolean; restart: boolean; open_url?: boolean; notifications?: boolean; hotkeys?: boolean; save?: boolean; lang?: boolean; open?: boolean; web?: boolean; server?: boolean }>("GET", "/v1/app", undefined, 3000).catch(() => null),
  // The app only: the language chosen in Settings ("system" follows the
  // system), for the tray menu, notifications and prompts.
  setAppLang: (lang: string) => call<{ lang: string }>("PUT", "/v1/app/lang", { lang }),
  webLogout: () => call<{ signed_in: boolean }>("POST", "/v1/web/logout"),
  // The desktop app only (null elsewhere): whether clash:// links (providers'
  // one-click import) open Linker; docs/links.md.
  clashLinks: () => call<{ supported: boolean; on: boolean }>("GET", "/v1/app/clash-links", undefined, 3000).catch(() => null),
  setClashLinks: (on: boolean) => call<{ supported: boolean; on: boolean }>("PUT", "/v1/app/clash-links", { on }),
  // Notifications (docs/api.md): switches by kind, and the recent ones after since.
  notifications: (since = 0) => call<Notifications>("GET", `/v1/notifications?since=${since}`, undefined, 10_000),
  setNotifications: (settings: Record<string, boolean>) => call<Notifications>("PATCH", "/v1/notifications", { settings }),
  // In the app only: ask the system for permission to notify (macOS asks once).
  authorizeNotifications: () => call<{ authorized: boolean }>("POST", "/v1/app/notifications/authorize").catch(() => null),
  // saveFile saves a file the UI made: in the app through the system's
  // Save dialog (its web view saves no downloads), in a browser as a
  // download. path is where the app saved it; canceled, that the person
  // closed the dialog.
  saveFile: async (filename: string, content: string | Blob): Promise<{ path?: string; canceled?: boolean; browser?: boolean }> => {
    const info = await api.appInfo();
    if (!info?.save) {
      const blob = typeof content === "string" ? new Blob([content], { type: "application/json" }) : content;
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      return { browser: true };
    }
    const body: { filename: string; data?: string; data_base64?: string } = { filename };
    if (typeof content === "string") body.data = content;
    else body.data_base64 = await blobBase64(content);
    return call<{ path?: string; canceled?: boolean }>("POST", "/v1/app/save", body);
  },
  // The app only: opens a web page in the person's browser (appLinks.ts).
  openInBrowser: (url: string) => call<{ opened: boolean }>("POST", "/v1/app/open", { url }),
  revealFile: (path: string) => call<{ revealed: boolean }>("POST", "/v1/app/reveal", { path }),
  restartApp: () => call<{ restarting: boolean }>("POST", "/v1/app/restart", {}, 10000),
  // A linker:// link waiting to be allowed (app only; undefined when none).
  pendingLink: () => call<PendingLink | undefined>("GET", "/v1/app/action", undefined, 3000),
  answerLink: (id: string, allow: boolean, remember: boolean) =>
    call<{ done: boolean; change?: Change }>("POST", `/v1/app/action/${encodeURIComponent(id)}`, { allow, remember }),
  traffic: () => call<Traffic>("GET", "/v1/traffic"),
  checkSites: () => call<SiteResult[]>("POST", "/v1/check", {}),
  apps: () => call<{ apps: AppInfo[]; magpie?: Magpie }>("GET", "/v1/apps"),
  diagnose: () => call<Diagnosis>("POST", "/v1/diagnose", {}),
  setNickname: (name: string, nickname: string) => call<Change>("POST", "/v1/nodes/nickname", { name, nickname }),
  setVia: (name: string, via: string) => call<Change>("POST", "/v1/nodes/via", { name, via }),
  routeApp: (name: string, via: string, tmp: Temporary = {}) => call<Change>("POST", "/v1/apps/route", { name, via, ...tmp }),
  appBlock: () => call<AppBlockStatus>("GET", "/v1/appblock"),
  blockApp: (name: string, on: boolean) => call<AppBlockChange>("POST", "/v1/appblock", { name, off: !on }),
  syncAppBlock: () => call<AppBlockChange>("POST", "/v1/appblock/sync", {}),
  temporary: () => call<{ rules: TempRule[] }>("GET", "/v1/temporary"),
  assistant: () => call<AssistantInfo>("GET", "/v1/assistant"),
  setAssistant: (p: AssistantSettings) => call<Change>("PATCH", "/v1/assistant", p),
  setAssistantKey: (provider: string, key: string, dry_run = false) => call<Change>("POST", "/v1/assistant/key", { provider, key, dry_run }, 90000),
  removeAssistantKey: (provider: string) => call<Change>("DELETE", `/v1/assistant/key?provider=${encodeURIComponent(provider)}`),
  assistantConversations: () => call<AssistantConversationInfo[]>("GET", "/v1/assistant/conversations"),
  askAssistant: (text: string, lang: string, conversation?: string) =>
    call<{ conversation: string; seq: number; handles?: number }>("POST", "/v1/assistant/conversations", { text, lang, conversation }),
  assistantConversation: (id: string, after = 0, wait = 0) =>
    call<AssistantConversation>("GET", `/v1/assistant/conversations/${encodeURIComponent(id)}?after=${after}&wait=${wait}`, undefined, (wait + 15) * 1000),
  cancelAssistant: (id: string) => call<{ cancelled: boolean }>("POST", `/v1/assistant/conversations/${encodeURIComponent(id)}/cancel`, {}),
  removeAssistantConversation: (id: string) => call<{ removed: number }>("DELETE", `/v1/assistant/conversations/${encodeURIComponent(id)}`),
  applyProposal: (id: string) => call<{ proposal: AssistantProposal; result?: Change }>("POST", `/v1/assistant/proposals/${encodeURIComponent(id)}/apply`, {}, 120000),
  rejectProposal: (id: string) => call<AssistantProposal>("POST", `/v1/assistant/proposals/${encodeURIComponent(id)}/reject`, {}),
  modules: () => call<{ modules: ModuleInfo[] }>("GET", "/v1/modules"),
  previewModule: (src: ModuleSource) => call<ModulePreview>("POST", "/v1/modules/preview", src),
  applyModule: (preview_id: string) => call<Change>("POST", "/v1/modules/apply", { preview_id }),
  checkModule: (name: string) => call<ModulePreview>("POST", "/v1/modules/update", { name }),
  setModuleEnabled: (name: string, on: boolean) => call<Change>("POST", on ? "/v1/modules/enable" : "/v1/modules/disable", { name }),
  setModule: (name: string, set: { via?: string; interval?: string; position?: number }) => call<Change>("POST", "/v1/modules/set", { name, ...set }),
  removeModule: (name: string) => call<Change>("POST", "/v1/modules/remove", { name }),
  extendTemp: (id: string, tmp: Temporary) => call<Change>("POST", "/v1/temporary/extend", { id, ...tmp }),
  removeTemp: (id: string) => call<Change>("POST", "/v1/temporary/remove", { id }),
  sites: () => call<Sites>("GET", "/v1/sites"),
  routeSite: (req: SiteRouteRequest) => call<Change>("POST", "/v1/sites/route", req),
  addRuleList: (url: string, via = "proxy", name?: string) => call<Change>("POST", "/v1/rulelists", { url, via, name }),
  removeRuleList: (name: string) => call<Change>("POST", "/v1/rulelists/remove", { names: [name] }),
  // helper_outdated: the core runs in a Linker Helper too old to load a
  // changed list in place.
  ruleSets: () => call<{ rule_sets: RuleSetInfo[]; helper_outdated?: boolean }>("GET", "/v1/rulesets"),
  updateRuleSets: (names?: string[], dry_run?: boolean) => call<RuleSetUpdateResult>("POST", "/v1/rulesets/update", { names, dry_run }),
  updateRuleLists: (names?: string[]) => call<{ name: string; rules?: number; error?: string }[]>("POST", "/v1/rulelists/update", { names }),
  regions: () => call<Record<string, Region>>("GET", "/v1/regions"),
  locate: (force = false) => call<Record<string, Region>>("POST", "/v1/regions/locate", { force }),
  settings: () => call<Settings>("GET", "/v1/settings"),
  // Changes only the settings given, so an old copy never undoes another change.
  patchSettings: (s: Partial<Settings>) => call<Change>("PATCH", "/v1/settings", s),
  dnsQuery: (name: string, type = "A") => call<DNSQueryResult>("POST", "/v1/dns/query", { name, type }),
  connections: () => call<{ connections: Connection[] }>("GET", "/v1/connections"),
  network: () => call<NetworkInfo>("GET", "/v1/network"),
  listeners: () => call<ListenerList>("GET", "/v1/listeners"),
  setListener: (listener: Listener, dry_run = false) => call<Change>("POST", "/v1/listeners/set", { listener, dry_run }),
  removeListener: (name: string) => call<Change>("POST", "/v1/listeners/remove", { name }),
  subRules: () => call<SubRuleTable[]>("GET", "/v1/sub-rules"),
  setSubRules: (name: string, rules: string[], dry_run = false) => call<Change>("POST", "/v1/sub-rules/set", { name, rules, dry_run }),
  removeSubRules: (name: string) => call<Change>("POST", "/v1/sub-rules/remove", { name }),
  setNetworkPolicy: (policy: NetworkPolicy, here = false) => call<Change>("POST", "/v1/network/policies", { policy, here }),
  removeNetworkPolicy: (name: string) => call<Change>("POST", "/v1/network/policies", { remove: name }),
  setSubscription: (req: SubscriptionSet) => call<Change>("POST", "/v1/subscriptions/set", req),
  previewSubscription: (req: SubscriptionSet) => call<SubscriptionPreview>("POST", "/v1/subscriptions/preview", req),
  stats: (days = 30) => call<Usage>("GET", `/v1/stats?days=${days}`),
  statsSeries: (by: UsageBy, range: UsageRange, top = 10) => call<UsageSeries>("GET", `/v1/stats/series?by=${by}&range=${range}&top=${top}`),
  requests: (q: RequestQuery = {}) => {
    const p = new URLSearchParams();
    for (const [k, v] of Object.entries(q)) if (v !== undefined && v !== "") p.set(k, String(v));
    const qs = p.toString();
    return call<{ requests: Request[]; total: number }>("GET", "/v1/requests" + (qs ? "?" + qs : ""));
  },
  logs: (q: LogQuery = {}) => {
    const p = new URLSearchParams();
    for (const [k, v] of Object.entries(q)) if (v !== undefined && v !== "") p.set(k, String(v));
    const qs = p.toString();
    return call<LogList>("GET", "/v1/logs" + (qs ? "?" + qs : ""));
  },
  // diagnosticsZip is the support report as a zip (diagnostics.json and
  // logs.txt), with the file name the daemon suggests.
  diagnosticsZip: async (): Promise<{ blob: Blob; filename: string }> => {
    const res = await fetch("/v1/diagnostics?format=zip", { headers: sessionHeaders() });
    if (!res.ok) {
      const e = (await res.json().catch(() => undefined)) as ApiError | undefined;
      // The LAN web UI: the session ended, so sign in again (as call does).
      if (res.status === 401 && e?.reason_code === "web.signed_out") signedOut();
      throw new LinkerError(e?.error ? e : { error: "internal", message: `HTTP ${res.status}`, retryable: res.status >= 500 });
    }
    const name = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "")?.[1] ?? "linker-diagnostics.zip";
    return { blob: await res.blob(), filename: name };
  },
  closeConnection: (id?: string) => call<Change>("POST", "/v1/connections/close", id ? { id } : { all: true }),
  start: (systemProxy: boolean) => call<Change>("POST", "/v1/core/start", { system_proxy: systemProxy }),
  stop: () => call<Change>("POST", "/v1/core/stop"),
  setMode: (mode: string) => call<Change>("POST", "/v1/mode", { mode }),
  setTUN: (enabled: boolean) => call<Change>("POST", "/v1/tun", { enabled }),
  // Installs or updates the Linker Helper (the system asks for the
  // administrator password) and starts the core in it again.
  installHelper: () => call<Status>("POST", "/v1/helper/install", {}, 120000),
  approveHelper: () => call<Status>("POST", "/v1/helper/approve"),
  // Windows: ask for UAC and restart Linker elevated; enhanced mode follows.
  restartAsAdmin: () => call<{ restarting: boolean }>("POST", "/v1/app/restart-as-admin"),
  update: (force = false) => call<UpdateInfo>("GET", force ? "/v1/update?force=1" : "/v1/update"),
  installUpdate: () => call<UpdateInfo>("POST", "/v1/update/install", {}),
  downloadUpdate: () => call<UpdateInfo>("POST", "/v1/update/download", {}),
  cancelUpdate: () => call<UpdateInfo>("POST", "/v1/update/cancel", {}),
  dismissUpdate: (version: string) => call<UpdateInfo>("POST", "/v1/update/dismiss", { version }),
  systemProxy: (enabled: boolean) => call<Change>("POST", "/v1/system-proxy", { enabled }),
  groups: () => call<GroupState[]>("GET", "/v1/groups"),
  select: (group: string, member: string) => call<Change>("POST", "/v1/groups/select", { group, member }),
  groupConfig: () => call<GroupConfigList>("GET", "/v1/groups/config"),
  // Adds or replaces a group; with old_name, renames that one (what names it follows).
  setGroup: (group: ProfileGroup, opts: { old_name?: string; dry_run?: boolean } = {}) => call<Change>("POST", "/v1/groups/set", { group, ...opts }),
  removeGroup: (name: string, dry_run = false) => call<Change>("POST", "/v1/groups/remove", { name, dry_run }),
  // An automatic group of the main group's lines, added to it unchosen.
  addAutoGroup: (name: string, dry_run = false) => call<Change>("POST", "/v1/groups/add-auto", { name, dry_run }),
  linesFrom: (source: string) => call<Change>("POST", "/v1/lines/from", { source }),
  // sourceOn turns one source's lines on or off, keeping the others.
  sourceOn: (source: string, enabled: boolean) => call<Change>("POST", "/v1/lines/from", { source, enabled }),
  // The last latency per node or group from the daemon (ten minutes), so
  // tests made elsewhere (the menu bar, the CLI, an agent) show here too.
  // maxAge in seconds; 0 returns every result the daemon keeps (across restarts).
  delays: (maxAge = 0) => call<{ delays: Record<string, { ms?: number; error?: string; error_code?: string; at: string }> }>("GET", `/v1/delays?max_age=${maxAge}`),
  test: (req: { names?: string[]; group?: string; timeout_ms?: number }) =>
    call<{ url: string; results: Delay[] }>("POST", "/v1/test", req),
  nodes: () => call<{ nodes: NodeInfo[] }>("GET", "/v1/nodes"),
  // Service checks: the last results (asks nothing), a check (runs until
  // done; GET /v1/unlock shows its results as they come), and stop.
  unlock: () => call<UnlockState>("GET", "/v1/unlock", undefined, 10000),
  checkUnlock: (req: UnlockCheckRequest) => call<UnlockCheck>("POST", "/v1/unlock/check", req),
  cancelUnlock: () => call<{ canceled: boolean }>("POST", "/v1/unlock/cancel", {}),
  importSurge: (conf: string, dry_run = false, override?: string[]) => call<ProfileImportResult>("POST", "/v1/profile/import-surge", {conf, dry_run, override}),
	 detectProfiles: () => call<{profiles:MigrationCandidate[]}>("GET", "/v1/profile/detect"),
	 migrateProfile: (id:string,dry_run:boolean,preview_id?:string,override?:string[]) => call<ProfileMigrationResult>("POST","/v1/profile/migrate",{id,dry_run,preview_id,override}),
  importClash: (yaml: string, dry_run = false, override?: string[]) => call<ProfileImportResult>("POST", "/v1/profile/import-clash", {yaml, dry_run, override}),
  importNodes: (text: string, dryRun = false) => call<ImportResult>("POST", "/v1/nodes/import", { text, dry_run: dryRun }),
  removeNodes: (names: string[]) => call<Change>("POST", "/v1/nodes/remove", { names }),
  removeDuplicateLines: (names?: string[], dry_run = false) => call<Change & { lines: DuplicateLine[] }>("POST", "/v1/nodes/duplicates/remove", { names, dry_run }),
  nodeShare: (name: string, secrets = false) =>
    call<NodeShare>("GET", `/v1/nodes/share?name=${encodeURIComponent(name)}${secrets ? "&secrets=true" : ""}`),
  exportNodes: (format: string, secrets = false, names?: string[]) =>
    call<NodeExport>("POST", `/v1/nodes/export${secrets ? "?secrets=true" : ""}`, { format, names }),
  rules: () => call<RuleList>("GET", "/v1/rules"),
  addRule: (rule: string, position = -1, tmp: Temporary = {}) => call<Change>("POST", "/v1/rules/add", { rule, position, ...tmp }),
  previewRuleEdit: (req: RuleEditRequest) => call<RuleEditPreview>("POST", "/v1/rules/preview", req),
  applyRuleEdit: (preview_id: string) => call<RuleEditResult>("POST", "/v1/rules/apply", { preview_id }),
  ruleTypes: () => call<RuleTypes>("GET", "/v1/rules/types"),
  checkRule: (rule: string, index?: number) => call<RuleCheckResult>("POST", "/v1/rules/check", { rule, index }),
  updateRule: (index: number, rule: string) => call<Change>("POST", "/v1/rules/update", { index, rule }),
  moveRule: (from: number, to: number) => call<Change>("POST", "/v1/rules/move", { from, to }),
  removeRule: (index: number) => call<Change>("POST", "/v1/rules/remove", { index }),
  routeCheck: () => call<RouteCheck>("GET", "/v1/route/check"),
  checkRoutes: (sites?: string[]) => call<RouteCheck>("POST", "/v1/route/check", { sites }),
  explain: (host: string, process?: string, port?: number) =>
    call<Explanation>("POST", "/v1/route/explain", { host, process: process || undefined, port: port || undefined }),
  subscriptions: () => call<Subscription[]>("GET", "/v1/subscriptions"),
  performance: (history = false) => call<Performance>("GET", `/v1/performance${history ? "?history=true" : ""}`),
  // subscriptionURL is one subscription's real address (it holds its access
  // token): fetched only when asked, never kept in page state.
  subscriptionURL: async (name: string) => {
    const s = (await call<Subscription[]>("GET", "/v1/subscriptions?secrets=true")).find((x) => x.name === name);
    if (!s?.url) throw new Error(`no subscription named ${name}`);
    return s.url;
  },
  addSubscription: (s: { name: string; url: string; filter?: string; interval?: string; group?: string; user_agent?: string; update_via?: string }) =>
    call<Change>("POST", "/v1/subscriptions/add", { ...s, update: true }),
  updateSubscriptions: (names?: string[]) =>
    call<{ name: string; nodes: number; error?: string; error_code?: string; error_args?: Record<string, string> }[]>("POST", "/v1/subscriptions/update", { names }),
  removeSubscription: (name: string) => call<Change>("POST", "/v1/subscriptions/remove", { names: [name] }),
  // Secrets (node passwords, keys, subscription URLs) are *** unless secrets; saving keeps the saved ones.
  profile: (secrets = false) => call<{ yaml: string; revision: string; secrets_hidden?: boolean }>("GET", `/v1/profile${secrets ? "?secrets=true" : ""}`),
  putProfile: (yaml: string, revision: string, dryRun = false) =>
    call<Change>("PUT", "/v1/profile", { yaml, revision, dry_run: dryRun }),
  // Overrides (docs/profile.md, "Overrides"). Listed without secrets (***);
  // saving the placeholders back keeps the saved values. Every change
  // answers with its diff; dry_run only previews it.
  overrides: () => call<OverrideList>("GET", "/v1/overrides"),
  // expect_revision: the revision a dry run reported; the change is refused
  // (conflict) if the profile changed since, so what is applied is what
  // was previewed.
  setOverride: (override: Override, dry_run = false, expect_revision?: string) => call<OverrideChange>("POST", "/v1/overrides/set", { override, dry_run, expect_revision }),
  // The override as YAML, read and checked by the daemon; the result has it as read.
  setOverrideYAML: (yaml: string, dry_run = false, expect_revision?: string) => call<OverrideChange>("POST", "/v1/overrides/set", { yaml, dry_run, expect_revision }),
  enableOverride: (name: string, enabled: boolean, dry_run = false, expect_revision?: string) => call<OverrideChange>("POST", "/v1/overrides/enable", { name, enabled, dry_run, expect_revision }),
  moveOverride: (name: string, to: number, dry_run = false) => call<OverrideChange>("POST", "/v1/overrides/move", { name, to, dry_run }),
  removeOverride: (name: string, dry_run = false, expect_revision?: string) => call<OverrideChange>("POST", "/v1/overrides/remove", { name, dry_run, expect_revision }),
  importCVR: (req: { yaml: string; kind?: CVRKind; name?: string; scope?: string; dry_run?: boolean; expect_revision?: string }) => call<OverrideCVRResult>("POST", "/v1/overrides/import-cvr", req),
};

// Override is one set of the person's own changes kept apart from what
// subscriptions and imports bring (internal/profile/overrides.go).
export interface Override {
  name: string;
  scope: string; // "all" or "subscription:<name>"
  enabled?: boolean; // absent: on
  nodes?: OverrideNodes;
  groups?: OverrideGroups;
  rules?: OverrideRules;
}

export interface OverrideNodes {
  remove?: string[]; // regular expressions on node names
  patch?: NodePatch[];
  add?: ProxyEntry[];
  via?: Record<string, string>; // chains for the nodes add adds
}

export interface NodePatch {
  match: string;
  set?: Record<string, unknown>;
  via?: string;
  servers?: string[]; // set by Linker: where transport.headers values go
}

// ProxyEntry is a share link ({uri, name?}) or a node's fields.
export interface ProxyEntry {
  uri?: string;
  name?: string;
  type?: string;
  server?: string;
  port?: number;
  [field: string]: unknown;
}

export interface GroupDef {
  name: string;
  type: string;
  proxies?: string[];
  use?: string[];
  filter?: string;
  [field: string]: unknown;
}

export interface MemberOps {
  prepend?: string[];
  append?: string[];
  delete?: string[];
}

export interface OverrideGroups {
  prepend?: GroupDef[];
  append?: GroupDef[];
  delete?: string[];
  members?: Record<string, MemberOps>;
}

export interface OverrideRules {
  prepend?: string[];
  append?: string[];
  delete?: string[];
}

export interface OverrideWarning {
  override: string;
  code: string; // override.no_match, scope_missing, field_unsupported, insecure, name_taken, header_skipped, via_plaintext, no_diff
  text: string; // English
  node?: string;
}

export interface OverrideInfo extends Override {
  active: boolean; // on, and its subscription exists
  warnings?: OverrideWarning[];
}

export interface OverrideList {
  overrides: OverrideInfo[];
  patch_fields: string[];
}

export interface OverrideDiff {
  nodes: { added?: string[]; removed?: string[]; changed?: { name: string; field: string; from?: string; to?: string }[] };
  groups: { added?: string[]; removed?: string[]; members?: { group: string; added?: string[]; removed?: string[]; order_from?: string[]; order_to?: string[] }[] };
  rules: { added?: { line: string; at: number }[]; removed?: string[]; moved?: { line: string; from: number; to: number }[] };
  insecure?: string[]; // nodes whose certificate checks the change turns off
  warnings?: OverrideWarning[];
}

export interface OverrideChange extends Change {
  changed?: boolean;
  diff: OverrideDiff;
  override?: Override; // set from YAML: the override as read (secrets ***)
}

export type CVRKind = "" | "rules" | "proxies" | "groups" | "merge";

export interface OverrideCVRResult extends OverrideChange {
  override: Override;
  rule_sets?: { name: string }[];
  skipped?: { item: string; reason: string }[];
  // Subscriptions a Merge file's global-ua became the User-Agent of.
  user_agent_set?: string[];
}

// KeptOverride is an override a Clash or Surge import keeps; switched_off:
// it no longer fits the imported routing, so the import turned it off.
export interface KeptOverride {
  name: string;
  scope: string;
  enabled: boolean;
  switched_off?: boolean;
  warnings?: string[];
}

export interface ProfileBackup {
 id: string;
 created_at: string;
 reason: string;
 includes_secrets: boolean;
 size: number;
 kind?: "auto"; // a scheduled backup
 // The change it was saved before, for translation (docs/api.md, summary codes).
 change_code?: string;
 change_args?: Record<string, string>;
}
export interface AutoBackup {
  supported: boolean;
  enabled: boolean;
  interval: "6h" | "12h" | "24h" | "7d" | string;
  keep: number;
  only_when_changed: boolean;
  last_run?: string;
  last_check?: string;
  next_run?: string;
  last_error?: string;
  failures?: number;
  backups: number;
}
export interface WebDAVSettings {
  supported: boolean;
  enabled: boolean;
  url?: string;
  username?: string;
  plain_http?: boolean;
  password_set: boolean;
  include_secrets: boolean;
  passphrase_set: boolean;
  keep: number;
  via_proxy: boolean;
  device: string;
  secret_store: { kind: "keychain" | "dpapi" | "file" | string; note?: string; note_code?: "root" | "no_tool" | "no_keychain" | string };
  last_upload?: string;
  last_file?: string;
  last_error?: string;
  failures?: number;
}
export interface WebDAVPatch {
  enabled?: boolean;
  url?: string;
  username?: string;
  password?: string;
  clear_password?: boolean;
  include_secrets?: boolean;
  passphrase?: string;
  clear_passphrase?: boolean;
  keep?: number;
  via_proxy?: boolean;
  device?: string;
}
// A backup to preview: a file's text, a recovery point or scheduled
// backup, or a file in the WebDAV folder (passphrase: for an encrypted
// one, when none is saved).
export interface RestoreSource { data?: string; backup_id?: string; expect_revision?: string; expect_base?: string; webdav_file?: string; passphrase?: string }
export interface WebDAVFile { name: string; device: string; created_at: string; size: number; encrypted: boolean; this_device: boolean }
export interface WebDAVUpload { file: string; size: number; encrypted: boolean; removed: string[] }
export type AutoBackupPatch = Partial<Pick<AutoBackup, "enabled" | "interval" | "keep" | "only_when_changed">> & { dry_run?: boolean };
export interface BackupMessage { code: string; params?: Record<string, string> }
export interface BackupDifference {
 line?: number;
 fields?: string[];
 section: string;
 kind: "added" | "removed" | "modified" | "reordered";
 name: string;
 before?: string;
 after?: string;
}
export interface RestorePreview {
 issue_details: BackupMessage[];
 warning_details: BackupMessage[];
 preview_id: string;
 base_revision: string;
 expires_at: string;
 changes: BackupDifference[];
 issues: string[];
 warnings: string[];
 can_apply: boolean;
 includes_secrets: boolean;
}

export interface ProfileImportResult extends Change {
  in_subscription?: DuplicateLine[]; // the config's lines a subscription already serves: not copied
  proxies: number;
  groups: number;
  rules: number;
  dropped?: { item: string; reason: string; code?: string }[];
  proxy_names?: string[];
  group_names?: string[];
  replaces?: { proxies: number; groups: number; rules: number }; // what of the current profile it replaces
  subscriptions_join?: string[]; // kept subscriptions whose lines join main_group
  subscriptions_added?: string[]; // the config's proxy-providers, added as subscriptions
  main_group?: string;
  // Settings of this computer the config sets differently: kept unless
  // named in the request's override. dns.hosts and dns.policy are counts.
  settings?: ImportSetting[];
  overrides?: KeptOverride[]; // the profile's overrides, kept and applied to the imported routing
}

export interface ImportSetting {
  key: "mode" | "test_url" | "dns.direct" | "dns.hosts" | "dns.policy" | "dns.proxy_server" | "fake_ip_filter" | "listeners";
  current: string;
  imported: string;
  overridden: boolean;
  notes?: string[]; // what the import changed to keep the setting working (listeners)
}

// PendingLink is a linker:// action another program or web page asked for.
export interface PendingLink {
  id: string;
  expires: string;
  action: {
    kind: "mode" | "select" | "route" | "install-config";
    mode?: string;
    group?: string;
    member?: string;
    site?: string;
    via?: string;
    for?: string;
    until?: string;
    // install-config: the subscription's name and scheme://host/… (never the
    // whole address, which carries the provider's token).
    sub_name?: string;
    sub_host?: string;
    insecure?: boolean;
    existing?: string;
  };
}

export interface MigrationCandidate {
  id:string;software:string;name:string;format:string;modified_at:string;
  proxies:number;groups:number;current:boolean;available:boolean;reason?:string;reason_code?:string;
}
export interface ProfileMigrationResult extends ProfileImportResult {
  source:MigrationCandidate;preview_id?:string;expires_at?:string;
}
