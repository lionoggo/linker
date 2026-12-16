# Bind a DNS resolver to a specific outbound

Use a named DNS resolver when a domain's DNS queries must go through a
particular proxy group rather than follow the profile's final policy.
Linker compiles this binding to sing-box's native DNS `detour`; you do not
need to write or install a separate sing-box config.

| Setting | What it controls |
| --- | --- |
| `dns.servers[].url` | Which DNS server answers the query. |
| `dns.servers[].via` | Which Linker group or node sends the query. `Claude` below is a group **you** name, not a built-in group or a rule. |
| `dns.policy[].resolver` | Which domains use the named resolver. The first matching policy wins. |
| `rules` | Which outbound carries the application connection. Set this separately if it should use the same group as DNS. |

## 1. Prepare a dedicated group

Start in a separate Preview profile or an isolated Linker home with its own
loopback listener. For an acceptance test, use [the local fixtures](#4-verify-without-opening-the-service)
instead of sending requests to the service.

On macOS, `make preview-app APP_BUILD_DIR="$(mktemp -d)"` builds the
Preview bundle outside the normal app build directory. Preview has its own
application data, distinct from ordinary Linker. If you already use
Preview, its data are **not** disposable; use an isolated CLI home for the
fixtures.

In **Lines → Line groups**, create a `select` group, for example `Claude`,
and add your dedicated node(s) plus `REJECT`. If a suitable group already
exists, use its exact name. Choose the dedicated node, not `REJECT`, to
allow lookups and connections. Do not put `DIRECT` or a general-purpose
fallback in the dedicated group. `REJECT` is a deliberate off switch, not
a standby proxy.

## 2. Set up the resolver and its domain policies

In **Settings → Advanced · DNS → Named DNS resolvers**, add an entry:

- Resolver name: `claude-doh`
- DNS server: `https://1.1.1.1/dns-query`
- Outbound policy: `Claude`

The server URL must use an IP address, and the HTTPS server must present a
certificate valid for that IP. The address above is a public DoH example;
use the local DoH endpoint and trusted test certificate in an isolated test.
Do not put private DNS URL paths into shared logs or shell history.

In **DNS by domain**, select `claude-doh` for `anthropic.com`, `claude.ai`,
and `claude.com`. A suffix also covers its subdomains, such as
`api.anthropic.com`. Make sure earlier policies or Hosts entries do not
already cover the names unintentionally. Keep any deliberate office
exceptions and MagicDNS settings separate. In **Rules**, route the same
three suffixes to `Claude` ahead of broader business rules and keep Linker
in **Rule** mode.

If you also use a `RULE-SET` or `GEOSITE` match before or in a named
policy, download its domain-only data first. For `GEOSITE:cn`, run
`linker ruleset update --name geosite-cn` on the same instance. Fixed
Hosts IPs keep priority; an overlapping or ambiguous Hosts alias is
refused.

## 3. Use the profile or CLI instead of the UI

This is a **fragment** for the Linker profile (`profile.yaml`), assuming
there is already a node named `Claude Line`. Merge the entries into the
corresponding lists; do not replace an existing profile or its `MATCH` rule
with this excerpt.

```yaml
mode: rule
groups:
  - {name: Claude, type: select, proxies: ["Claude Line", REJECT]}
dns:
  servers:
    - {name: claude-doh, url: "https://1.1.1.1/dns-query", via: Claude}
  policy:
    - {match: anthropic.com, resolver: claude-doh}
    - {match: claude.ai, resolver: claude-doh}
    - {match: claude.com, resolver: claude-doh}
rules:
  - DOMAIN-SUFFIX,anthropic.com,Claude
  - DOMAIN-SUFFIX,claude.ai,Claude
  - DOMAIN-SUFFIX,claude.com,Claude
  - MATCH,DIRECT
```

Save a [recovery point](backups.md#automatic-recovery-history) before
configuring a real profile. To apply a complete edited file, use
`linker profile check --file <file>`, then preview with
`linker profile set --file <file> --revision <revision> --dry-run`.
Get the revision of the profile you edited from `linker profile get`, and
only remove `--dry-run` after checking the preview.

Alternatively, use these commands against the intended Linker instance
where the `Claude` group and business rules already exist. For a separate
CLI daemon, create a dedicated directory (for example with `mktemp -d`).
Pass it as `linker --home <dir>` to both the daemon and every client
command. Start the daemon with `daemon run --addr 127.0.0.1:<unused-port>
--no-updates`; on macOS also pass `--helper-label` with a unique test label
so it does not use the installed Helper. Use an unused proxy port in the
profile. Do not enable system proxy or enhanced mode for this walkthrough.
The commands below store a public DoH example; they are not the isolated
test fixture. For private URLs, use the masked editing flow in the UI or
a local profile with file permissions that protect the URL.

```sh
linker dns resolver-set --name claude-doh \
  --url https://1.1.1.1/dns-query --via Claude --dry-run
# After checking the preview, run the same command without --dry-run.
linker dns resolver-set --name claude-doh \
  --url https://1.1.1.1/dns-query --via Claude
for domain in anthropic.com claude.ai claude.com; do
  linker dns policy-add --match "$domain" --resolver claude-doh
done
linker dns show
```

Use exactly one of `resolver` and `server` per DNS policy. The older
`server: direct`, `server: remote`, and address forms still work, but
only the named form binds an independent outbound.

## 4. Verify without opening the service

From a source checkout, these tests start the actual embedded core with
temporary files and loopback-only fixtures: a TLS DoH server, counted
proxy hops, and a mock application. No real Claude app, website, or
production profile is needed. Run with Linker's standard build tags:

```sh
tags=with_gvisor,with_quic,with_utls,with_wireguard,with_clash_api,with_dhcp
go test -race -count=1 -v -tags "$tags" \
  ./internal/compile ./internal/core/singbox ./internal/integration \
  -run '^(TestNamedDNSPolicyCompilesIndependentOutbound|TestNamedDNSDetour|TestNamedDNSOverSystemProxy)$'
```

The generated configuration should contain `detour: Claude` on
`dns-resolver-claude-doh`. The three domain suffixes (including subdomains
such as `api.anthropic.com` and `www.claude.com`) and their mock HTTPS
CONNECT requests should be observed on the selected mock hop.
After switching the group to `REJECT`, DNS should return `SERVFAIL`,
new business connections should fail, and the fallback sentinels should
stay idle.

For an already approved live profile,
`linker dns query --name api.anthropic.com` makes a real DNS lookup when the
core is running, but does not open the service. Check `resolver`, `via`,
`live`, and `rcode`.
`via` is the configured policy, not proof of the selected hop; use
destination counters and the real business chain to confirm egress.
Never use `profile compile` to collect a production diagnostic: its output
can include unredacted secrets.

Changing only `MATCH` does not change the resolver's detour. Changing
the app's whole mode to Direct or Global can still change application
routing. This feature applies only to lookups handled by Linker and
requests where Linker can identify the hostname; it is not an OS-wide
block for cached IPs, app-controlled DNS, or traffic that bypasses Linker.

## 5. Roll back or migrate

- If the group was set to `REJECT` for a test, reselect the known working
  node. Do not change the resolver to `DIRECT` to recover.
- To revert a configuration change, preview and apply the saved recovery
  point in **Backup & restore**. For manual removal, remove the matching
  DNS policies first, then the named resolver; review the business rules
  separately. Use a recovery point for an atomic return to a known policy.
- If saving reported a revision but the reload failed, the new profile is
  already on disk. Fix the reported problem and restart the core, or
  restore the preceding revision before starting it again. Turning off
  enhanced mode explicitly can release a retained OS DNS takeover.
- A downloaded update of a rule list or GeoSite that a named DNS policy
  uses (by the profile in force when the download ends) is checked as a
  separate candidate file before it replaces the stored copy; until then
  the stored copy and its details stay as they were. If it cannot be used
  (for example, upstream added an IP rule), or the configuration does not
  build with it for any other reason, the previous copy is kept, the core
  keeps running, and the rule list shows why.
- When an automatic reload (a network change, temporary rules that end or
  that you remove) cannot be made because the Linker Helper did not answer,
  either whether its core runs or whether it supports named resolvers, the
  running core keeps its previous configuration instead of being
  suspended. Linker shows the pending change as the last error and retries
  every few seconds, waiting longer each time (up to two minutes), until
  the Helper answers; the retry loads the settings in force then. It never
  starts a core that was stopped meanwhile, and never stops one because
  the Helper stays silent. A new temporary rule or module change is refused
  instead, and nothing is retried for it. A configuration the Helper or the
  core rejects still suspends named DNS, as described above.
- After an update, Linker refuses configuration changes until the previous
  Linker Helper is taken over or stopped, since it may still hold the OS
  DNS settings. `linker core stop` stops it. If the Helper is gone (its
  socket or Windows service no longer exists, as after an uninstall),
  `core stop` clears that state instead of failing. If the Helper exists but
  does not answer, `core stop` keeps failing, because it may still hold the
  DNS settings: restart or reinstall the Helper (one that starts again
  first restores DNS settings a crashed one left).
- Do not stop the 10535 DNS bridge or the 2336 backend just because
  the mock tests pass. First inventory the old consumers, verify their
  equivalent native paths on the intended platform, and migrate one at
  a time with a way back. See the
  [verification and migration plan](testing/named-dns-resolvers.md).
