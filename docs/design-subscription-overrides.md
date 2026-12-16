# Design: subscription overrides (LNK-77)

Status: proposal for review. No code yet; the implementation is split into the steps at the end.

Clash Verge Rev (CVR) lets people keep their own changes on top of a profile they do not control: rules, proxies and proxy groups to prepend, append or delete, a Merge file deep-merged into the config, and a JavaScript function that may rewrite anything. It is one of the most used parts of CVR. Linker should offer the same outcome, but declarative only: no scripts.

## 1. Where Linker differs from CVR

In CVR a "profile" (subscription) is a whole Clash configuration (nodes, groups, rules, DNS), downloaded again on every update. Without overrides, every update throws local edits away.

In Linker the parts are split:

| | Owner | Survives a subscription update | Survives a Clash/Surge import |
| --- | --- | --- | --- |
| Subscription nodes | the provider (`subscriptions:` brings only nodes) | renamed and filtered by `filter`, `exclude`, `rename`, `flag` | yes (subscriptions are kept) |
| Groups, rules, rule sets, chains | the person (`profile.yaml`) | yes, untouched | **no**: `profile import-clash` / `import-surge` replace them |
| Modules | a third party, switched on by the person | yes | yes (`state.json`) |
| This computer's settings | the person | yes | yes ([Settings kept on import](profile.md#settings-kept-on-import)) |

So Linker already keeps the person's rules and groups through subscription updates. The gaps are:

1. **Node fixes that survive updates.** A provider's nodes need the same correction every time: turn UDP on, set an SNI, skip certificate checks on one line, send a few nodes through a chain, drop some, add a node of one's own that should count as part of that subscription (and so appear under it on the Lines page and with `lines_from`). Today only names can be filtered or rewritten.
2. **Rule and group edits that survive a configuration import.** People who take their routing from a provider's Clash or Surge configuration and import it again when it changes lose their own rules and groups each time. CVR's `prepend`/`append`/`delete` exist for exactly this.
3. **One place for "my changes"**, separate from what was imported, that can be switched off, previewed and rolled back as a whole.

Overrides cover these three. They are not a second way to set up routing from scratch: the profile stays the main place for that.

## 2. Configuration

Overrides live in the profile, under a new top-level key, in order:

```yaml
overrides:
  - name: Airport fixes             # unique, shown in the app and in errors
    scope: subscription:airport     # or "all"
    enabled: true                   # default true; off keeps it without effect
    nodes:
      remove: ["^Expire", "Traffic"]    # regular expressions on the final names
      patch:
        - match: "HK|JP"                # regular expression on the final names
          set: {up_mbps: 50, down_mbps: 200}
        - match: "^US 0[1-3]$"
          set: {tls.sni: cdn.example.com, tls.insecure: true}
          via: Home relay               # chain, as `via:` does today
      add:                              # nodes that count as this subscription's
        - uri: "ss://...#Airport backup"
    groups:
      prepend: [{name: Streaming, type: select, proxies: [US 01, US 02]}]
      append:  [{name: Games, type: url-test, use: [airport], filter: "JP"}]
      delete: [Old region]              # group names (whole-name match)
      members:                          # change members of an existing group
        Proxy: {prepend: [Streaming], append: [Games], delete: [DIRECT]}
    rules:
      prepend: ["DOMAIN-SUFFIX,corp.example,DIRECT"]
      append:  ["GEOIP,JP,Games"]
      delete:  ["GEOSITE,category-ads-all,REJECT"]   # whole lines, after normalising

  - name: Mine everywhere
    scope: all
    rules:
      prepend: ["PROCESS-NAME,Zoom,DIRECT"]
```

### Scope

- `subscription:<name>`: `nodes` operations apply to that subscription's nodes only (after its `filter`, `exclude`, `rename` and `flag`). Its `groups` and `rules` apply as long as the subscription exists. A scope naming a subscription that does not exist is kept, marked inactive, and reported (`override.scope_missing`); it starts working when a subscription by that name comes back, like `via` entries for absent nodes do today.
- `all`: `nodes` operations apply to the nodes of every subscription and to the profile's own nodes; `groups` and `rules` always apply.

Open question for review: CVR applies a profile's overrides only while that profile is active. The nearest Linker idea is `lines_from` (the current subscription). I propose **not** tying rule/group overrides to `lines_from`: switching the current subscription would then silently change routing for sites, which `lines_from` today never does (it only limits which lines the main group uses). If reviewers want it, it can be an opt-in `when: current` later.

### What an override can do

| Part | Operations | Matches on |
| --- | --- | --- |
| `nodes` | `remove`, `patch` (`set` a whitelist of fields, and `via`), `add` | regular expressions on final node names; `add` takes the same entries as `proxies:` (share links or fields) |
| `groups` | `prepend`, `append`, `delete`, `members` (`prepend`, `append`, `delete` per group) | whole group names; members by whole name |
| `rules` | `prepend`, `append`, `delete` | whole rule lines after normalising (case of the type, spaces, `no-resolve` position), as the Rules page already does |

`nodes.via` (added node name → node or group) chains the nodes the override's own `add` brings, since patches run before `add` and never see added nodes.

Fields `patch.set` may change are the node model's (`internal/node`) non-secret tuning fields, named as in `proxies:`: `tls.sni`, `tls.insecure`, `tls.alpn`, `tls.fingerprint`, `transport.host`, `transport.path`, `transport.headers`, `up_mbps`, `down_mbps`, `ports`, `hop_interval`, `congestion`, `udp_relay_mode`, `zero_rtt`, `heartbeat`, and AnyTLS's idle-session settings. A field the node's protocol does not use is skipped for that node with a warning (`override.field_unsupported`), not an error. Fields Clash users often want and the node model has no place for yet (`udp`, `tfo`, `mptcp`, `ip-version`, multiplexing) are out of scope until the node model and compiler learn them; the override then gains them with no format change.

### What it cannot do

- Run code. No scripts, no templates, no conditions beyond regular expressions on names.
- Change secrets: `password`, `uuid`, private and pre-shared keys, the server address and port. A provider's node with wrong credentials is fixed by the provider; letting an override rewrite secrets would also mean storing them twice. (`add` may carry secrets, like any `proxies:` entry, and they are masked the same way.)
- Change this computer's settings: mode, listen addresses, LAN access, enhanced mode, DNS, test URL, network policies. They already belong to the person and are kept on import. CVR filters the same kind of keys ("managed by Settings").
- Replace the final rule. `MATCH` stays last; `append` goes before it. Changing where everything else goes is `linker site route --final` / the Sites page, as today.
- Rename nodes: that is the subscription's `rename`, which already moves every reference. Overrides match the names after it.
- Add hosts or DNS servers: that is what modules and `dns.hosts` / `dns.policy` are for.
- Order between overrides beyond list order: the first override in the list is applied first; there is no priority field.

## 3. Order and how it fits with what exists

When Linker resolves the profile:

1. **Subscription nodes**, as cached.
2. Each subscription's **`filter`, `exclude`, `rename`, `flag`** (unchanged).
3. **Override node operations**, overrides in list order, within each: `remove`, then `patch`, then `add`. Then the existing collision rule (`<subscription>/<name>`) runs on the result, so `add` cannot shadow another subscription's node.
4. **Profile groups** with **override group operations**: `delete`, `members`, then `prepend` (before the profile's groups, in order) and `append` (after them). Because the first `select` group is the main group, a prepended `select` group would become the main group: refused with `override.main_group` unless it is the existing main group's own position (keep it simple: prepended groups may not be `select`, or reviewers decide to allow it explicitly).
5. **`lines_from`** limits the main group as today, after overrides, so added nodes count as their subscription's lines.
6. **Rules**, from first to last:
   1. device rules (unchanged),
   2. temporary rules (unchanged),
   3. modules (unchanged),
   4. **override `prepend`**, overrides in list order,
   5. the profile's rules **minus override `delete`**,
   6. **override `append`**,
   7. the final `MATCH`.

Why overrides sit after modules: modules are "on top of your rules" by design (docs/modules.md) and their policies already fall back to the person's choices. Overrides are the person's own rules that survive imports, so they belong with the person's rules, ahead of them. A module rule therefore still wins over an override rule for the same site, exactly as it wins over a rule written in `rules:`. The Sites page's "Decided by module X" marking keeps working without change, and `route explain` reports `layer: override:<name>` for an override rule.

### Conflicts and errors

Overrides are checked with the profile, by the same `profile check` path, so the existing rules hold (members must exist, no loops, valid rule syntax, known rule sets). Specifically:

| Case | Result |
| --- | --- |
| Invalid regular expression, unknown `set` field, rule with bad syntax, group with a loop | the save is refused (`invalid`, reason codes `override.*`), as for any profile error |
| `groups.prepend`/`append` name equal to an existing group or node | refused, `override.group_exists` (no silent replacing; `delete` it first in the same override) |
| `delete` / `members.delete` naming something that is not there | not an error: kept, reported as a warning (`override.no_match`). After the next import or update it may match again |
| `remove`/`patch` matching no node | warning only, for the same reason |
| A rule or group (from the profile or an override) naming a node that an override `remove`d | the existing rule: groups lose the member (a group left empty rejects traffic); a rule naming it is refused at save time, with the override named as the cause |
| Two overrides `patch` the same field of a node | the later one in the list wins; the preview lists the node under both |
| Override for a missing subscription | inactive and reported, not an error (see Scope) |
| Subscription update makes a previously valid override invalid (a `members` target group was deleted by an import, say) | the core still starts: the failing operation is skipped and reported once in the event log and on the Subscriptions page, like layers that no longer fit today (`withLayers`) |

Imports: `profile import-clash` / `import-surge` and migration **keep `overrides`**, like subscriptions and this computer's settings, and list them in the preview ("3 overrides stay and are applied to the imported routing"), with any that no longer match flagged before the import is confirmed.

## 4. UI

**Subscriptions page.** Each subscription card gets an "Overrides" entry with a count ("2 overrides, 1 off"). A first row on the page, "Overrides for all subscriptions", holds the `scope: all` ones.

**Editor** (a dialog, one override at a time, built on the LNK-65 popover and dialog components):

- Header: name, scope (fixed when opened from a card), on/off switch.
- Tabs **Nodes**, **Groups**, **Rules**:
  - Nodes: a list of operations; each `patch` shows a pattern field with "matches 12 nodes" live, and the fields to set as switches and inputs (no free YAML needed). `add` reuses the node import box (paste links).
  - Groups and Rules: three lists each (Before, After, Remove), with the Rules page's existing rule editor and validation for each line.
- A **YAML** tab for people who prefer to paste, with the same validation.
- **Preview** (always before saving): the server's dry-run result as a diff:
  - nodes: removed, added, changed (field: old → new), per node, grouped by operation;
  - groups: added, removed, members changed;
  - rules: the final order around the edit (a few lines before and after), with added lines marked and deleted lines struck through;
  - warnings (`no_match`, unsupported fields) and the references that would be lost.
- **Save** writes the profile through `ChangeProfileWithBackup`, so every save is a recovery point. **Roll back** is the existing restore list (Settings → Backups) plus an "Undo" in the save toast that restores that point. Switching an override off is the quick way back and also saves a point.

**Elsewhere**: the Lines page marks nodes an override added ("added by override X") or changed; `route explain` and the Requests page show `override:<name>` as the layer of a matching rule; the Rules page lists override rules read-only in their place with a link to edit them on the Subscriptions page.

## 5. CLI, API, MCP

Following the CLI rules (`noun verb`, JSON when piped, `--dry-run` on every change, structured errors).

```bash
linker override list [--scope subscription:airport]
linker override get --name "Airport fixes"
linker override set --file fixes.yaml [--dry-run]          # add or replace by name
linker override set --name "Mine" --scope all --rule-prepend "PROCESS-NAME,Zoom,DIRECT" [--dry-run]
linker override enable|disable --name "Airport fixes" [--dry-run]
linker override remove --name "Airport fixes" [--dry-run]
linker override move --name "Mine" --to 0 [--dry-run]
linker override import-cvr --file Rules.yaml --kind rules --scope subscription:airport [--dry-run]
```

API (`docs/api.md`, `internal/api`), all changes return `Change` with summary codes `override.set`, `override.removed`, `override.enabled`, `override.disabled`, `override.moved`:

| Endpoint | Body | Result |
| --- | --- | --- |
| `GET /v1/overrides` | | list with `active`, `warnings`, counts |
| `POST /v1/overrides/set` | `{"override", "dry_run"?}` | `Change` + `diff` |
| `POST /v1/overrides/remove` | `{"name", "dry_run"?}` | `Change` + `diff` |
| `POST /v1/overrides/enable` | `{"name", "enabled", "dry_run"?}` | `Change` + `diff` |
| `POST /v1/overrides/move` | `{"name", "to", "dry_run"?}` | `Change` |
| `POST /v1/overrides/import-cvr` | `{"yaml", "kind", "scope", "name"?, "dry_run"?}` | `Change` + `diff` + `skipped` |

`diff` is the same structure the editor shows: `nodes` (`added`, `removed`, `changed[{name, field, from, to}]`), `groups` (`added`, `removed`, `members[{group, added, removed}]`), `rules` (`added[{line, at}]`, `removed`), `warnings[{code, args, text}]`. Field values of secrets never appear in it; changed `sni` and the like do (they are not secrets).

MCP: `list_overrides`, `set_override` (with `dry_run`, which agents should call first; the tool description says so), `remove_override`, `preview_override` (an alias of `set_override` with `dry_run: true`, because agents look for "preview"). Agent audit (`docs/agent-audit.md`) records override changes like other profile changes.

`linker profile get` shows `overrides:` in place; `PUT /v1/profile` accepts them and validates them as above.

## 6. Importing CVR overrides

What CVR has, from its source (`src-tauri/src/enhance/seq.rs`, `merge.rs`, `mod.rs` on the main branch; the Merge guide page was unavailable when checked):

- **Sequence files** for `rules`, `proxies` and `proxy-groups`, with exactly three keys: `prepend` (list), `append` (list), `delete` (list of strings; whole-entry match for rules, `name` match for proxies and groups). Deleting a proxy also removes it from every group; prepended/appended proxies are added to the first `select` group.
- **Merge** YAML: no special keys; every top-level key is deep-merged into the config (mappings recursively, lists and scalars replaced), `dns` shallow-extended, `hosts` replaced. Older docs mention `prepend-rules`/`append-rules`-style keys in Merge files; the current source does not handle them.
- **Script**: JavaScript `main(config, profileName)`.
- Order: per-profile sequence files, then settings, then global Merge and Script, then per-profile Merge and Script; control-plane keys (ports, `mode`, `allow-lan`, `log-level`, …) are discarded afterwards.

Mapping:

| CVR | Linker | Notes |
| --- | --- | --- |
| Rules sequence `prepend` / `append` / `delete` | `rules.prepend` / `append` / `delete` | rules go through the Clash rule importer (unsupported types and `MATCH` reported and dropped, as for `import-clash`); `delete` lines normalised the same way |
| Proxies sequence `prepend` / `append` | `nodes.add` | through the Clash proxy codec; CVR's "also add to the first select group" becomes `groups.members.<main group>.append` (or `prepend`), shown in the preview |
| Proxies sequence `delete` | `nodes.remove` with `^<escaped name>$` | |
| Groups sequence `prepend` / `append` / `delete` | `groups.prepend` / `append` / `delete` | Clash group types map as in `import-clash` (`select`, `url-test`, `fallback`, `load-balance`, `smart`; others reported); `use`/`proxy-providers` reported |
| Merge `rules`, `proxies`, `proxy-groups` (replace lists) | not mapped | a Merge that replaces whole lists is a full configuration: suggest `profile import-clash` instead |
| Merge `prepend-rules`, `append-rules`, `prepend-proxies`, `append-proxies`, `prepend-proxy-groups`, `append-proxy-groups` (older files) | as the sequence keys above | accepted for old files people still have |
| Merge `rule-providers` | `rule_sets` entries the added rules need | only those referenced; added to the profile, listed in the preview |
| Merge `dns`, `hosts`, ports, `mode`, `tun`, `allow-lan`, other top-level keys | not mapped | this computer's settings or core internals: reported as skipped with the reason, as Surge `[General]` is for modules |
| Script | not mapped | reported: "Linker does not run scripts" |

The import always previews first (`dry_run`), creates one override named after the file unless `name` is given, and lists every skipped part with the reason, never the original secret values.

## 7. Tests

- `internal/profile`: table tests for each operation and their order (remove → patch → add; group delete → members → prepend/append; rules prepend/delete/append around `MATCH`), regex errors, scope missing, `no_match` warnings, collision handling with `add`, `lines_from` counting added nodes, secrets never accepted in `set`, the field whitelist per protocol.
- `internal/compile`: `TestCheckDefaultAndRichProfiles` gets a profile with overrides of every kind so the result runs through the embedded sing-box.
- `internal/daemon`: rule order with device, temporary, module and override layers; `route explain` reports `override:<name>`; an import keeps overrides and reports those that stop matching; a subscription update that invalidates an operation is skipped and reported once; `ChangeProfileWithBackup` makes a restore point; dry-run changes nothing and returns `diff`.
- CVR import: fixtures for the three sequence files, a Merge with old-style keys, a Merge with only settings (all skipped), each mapping row above.
- `internal/integration`: `override set --dry-run`, `set`, `disable`, `remove` through the CLI against a real core; secrets masked in `override get` and in `diff`.
- MCP: `set_override` schema and dry-run.
- ui-smoke: open the editor from a subscription card, add a `patch` and a prepended rule, preview shows the diff, save, the Lines page marks the node, Undo restores; light and dark at 1100 and 860.

## 8. Migration and compatibility

- New optional key; profiles without `overrides:` behave exactly as now. Older Linker versions parse the profile without strict field checks (`profile.Parse` uses plain `yaml.Unmarshal`), so they keep working with a profile that has `overrides:` but **ignore** it: a Mac or Linker Helper on an older version would route without the overrides, and an older app that saves the profile would drop them. Plan: the release that adds overrides also makes the profile writer keep unknown top-level keys (so a later key is never dropped by an older writer), and the app warns when the Linker Helper is older than the profile's features, as it does for `linker-fallback` groups.
- Backups and restore carry overrides (they are in the profile); restore preview lists them.
- Existing subscription `filter`/`exclude`/`rename`/`flag` stay where they are. They are the naming step that overrides match against; moving them would break every existing profile for no gain.
- iOS/Android: read-only list at first (they share the profile), editing later.

### Secrets shown as `***` (decided in review of #145 and #147)

`***` placeholders guard against secrets leaking by accident (a listing pasted into a chat, an agent that echoes what it read). They do not guard against a malicious caller: whoever holds the local API token can read every secret with `secrets=true`. So:

- A save that keeps a secret from `***` must leave the node reaching its server the same way. If the protocol, server, port, SNI, transport host, `via` or `tls.insecure` change, the save is refused (`profile.secret_placeholder`) until the secret is given again.
- A patch's `transport.headers` values are pinned to the servers they were given for (`servers`). Nodes that match later get the other patch fields, but not the headers (`override.header_skipped`).
- A new patch that sets `via` or `tls.insecure` on an existing node is allowed: it is the feature. It is made visible instead of refused:
  - `insecure` in the diff and warnings;
  - `override.via_plaintext` when the node's credentials would cross the `via` node unencrypted (SOCKS, or HTTP without TLS, with a username or password).

  The MCP tools tell agents to tell the person about both before saving.

## 9. Implementation steps (after review)

1. Profile model, validation and resolve order (`internal/profile`), with tests; `profile check` and `PUT /v1/profile` support. No UI.
2. Rule layering in the daemon and compile; `route explain`; import keeps overrides.
3. API, CLI, MCP, dry-run `diff`; docs (`profile.md`, `api.md`).
4. CVR import.
5. Subscriptions page editor, preview, Lines/Rules page markers; ui-smoke.
6. Phone apps (read-only list).

## Questions for review

1. Should subscription-scoped rule/group overrides follow `lines_from` (CVR's "active profile") or always apply (proposed)?
2. May a prepended group be a `select` group (and so become the main group)? Proposed: no.
3. Compatibility: is "older versions ignore `overrides:`, with a warning about an older Linker Helper" acceptable, or should older writers be stopped from saving such a profile (a profile version bump)?
4. Is `nodes.add` with `scope: subscription:x` (nodes that count as that subscription's) wanted, or should added nodes always be profile nodes?
