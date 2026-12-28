# Modules

A module is a set of rules, hosts entries and per-domain DNS servers that you turn on and off as a whole: an ad blocker, the rules one service needs, a team's shared routes. Linker reads its own YAML and Surge `.sgmodule` files, pasted or from an https address.

Modules never change your profile. Their rules are laid over it while they are on, after the device rules and temporary rules and before your own rules, in the order of the module list (the first module wins). Their hosts entries and DNS servers come after yours: where you set the same name, yours wins.

## What Linker takes from a Surge module

| Part | Taken |
| --- | --- |
| `#!name`, `#!desc` | the module's name and description |
| `[Rule]` | domain, IP, process, logical and other rules Linker supports. `REJECT-TINYGIF` and the other `REJECT-*` policies become `REJECT` |
| `[Host]` | hosts entries, and `domain = server:<dns>` per-domain DNS servers |
| `[General]` | nothing: `dns-server` and other settings would change every lookup or the whole app, so set them in Settings instead |
| `[MITM]`, `[Script]`, `[URL Rewrite]`, `[Header Rewrite]`, `[Body Rewrite]`, `[Map Local]`, `[Panel]` | never: Linker does not decrypt HTTPS and never runs scripts |
| `[Proxy]`, `[Proxy Group]` | no: lines come from subscriptions |

Rules are also skipped when they need MITM (`USER-AGENT`, `URL-REGEX`), point at a remote list (`RULE-SET,https://…`, `DOMAIN-SET`: subscribe to the list instead), or set the final rule (`FINAL`/`MATCH`). Everything skipped is listed with the reason when you add or update the module.

A module may have at most 5000 rules and be at most 1 MB.

Linker's own module format:

```yaml
name: Work
description: Office sites direct, the rest as usual
rules:
  - DOMAIN-SUFFIX,corp.example,DIRECT
  - DOMAIN-SUFFIX,wiki.example,Proxy
hosts:
  printer.corp.example: 10.0.0.20
dns_policy:
  - {match: "*.corp.example", server: 10.0.0.53}
```

## Policies

A rule keeps its policy when your profile has it (`DIRECT`, `REJECT`, a group or a node). Any other policy (Surge's `PROXY`, a group name from someone else's setup) goes where the module's *via* says: `proxy` (the default: the home page choice), `auto`, a country code such as `US`, `node:<name>` or `direct`. A rule naming a rule list you have not subscribed to is left out until you do; `linker module list` shows such rules.

## Adding

Adding always shows a preview first: how many rules, hosts and DNS servers, the sites it routes, which of your own site, category and list routes it would decide instead, and what was skipped. The module is added (and turned on) only when you confirm.

```bash
linker module add --file block-ads.sgmodule            # preview
linker module apply --preview a-1a2b3c4d5e6f7a8b       # add it
linker module add --url https://example.com/x.sgmodule --yes   # preview and add
```

In the app: Rules → Modules → Add.

## Updates

A module from an address is checked once a day (`--interval` changes it, at least one hour). A version that differs is never used by itself: it waits, with what changes (rules added and removed, hosts and DNS servers changed, new skipped parts), until you apply it. Linker tells you once per version (notification kind `modules`, on by default).

```bash
linker module update --name "Block Ads"                # read it now, show what changes
linker module apply --preview u-0a1b2c3d4e5f           # use the newer version
```

The address may carry a token: like subscription addresses it is masked in the app, the API (unless `?secrets=true`), logs and errors. Modules are kept in Linker's data folder (`state.json` and `modules/`), not in the profile. Backups include them (name, switch, order, content, via); a module's address only when you export with credentials. Restoring previews which modules come and go.

## Where it shows

- Rules page: the Modules section lists each module with its switch, rules, skipped parts and waiting update.
- `linker site list` / `GET /v1/sites`: a site, kind of site or rule list a module decides instead of your route has `overridden_by`.
- `linker route explain` / `explain_route`: `layer` is `module:<name>` when a module's rule matched.
