# Privileged Helper configuration subset

The Helper accepts an explicit subset of sing-box **v1.14.6**, defined in
`internal/helper/config_policy.go`. This policy applies to macOS/Linux Helpers
and to Windows config sanitization. **Windows core Check/Start remains disabled**;
this policy alone does not authorize enabling it.

Every config object and array is checked before any referenced input is opened.
Unknown fields, noncanonical field aliases, unsupported component types and
nested objects in scalar/listable data are rejected, rather than silently
removed. Recursive logical rules have a bounded nesting depth. The core still
checks exact scalar types, required fields and network semantics afterward.

The subset covers Linker's desktop/TUN/gateway compiler output: its local
listeners, supported proxy protocols and groups, WireGuard endpoints, the
embedded tailnet (one Tailscale endpoint and its DNS server), DNS and route
rules. The isolated Linux TUN acceptance server's basic Shadowsocks
inbound is also explicitly supported. Arbitrary upstream options are not an extension mechanism. ACME,
certificate providers/directories, Tor state, NTP/system-clock writes,
network namespaces, external executables, unreviewed services and other disk
writers are unsupported, including fields without a `_path` suffix.

Known compatibility fields remain explicitly managed: log output is removed,
cache storage is forced into the Helper directory, and external dashboard paths
and downloads are removed. Unknown experimental components are rejected.
Core-managed system-proxy changes are forbidden. HTTP transport headers are
scalar/listable application data, so keys such as `certificate_path` do not
become filesystem inputs. TLS/SSH/certificate and rule-set input paths still
pass through the existing input authorization/private-copy machinery; remote
rule sets' `initial_path` is an input too.

The Tailscale endpoint takes exactly the fields Linker's compiler emits
(login key, control URL, host name, ephemeral, routes, exit node, tags). Its
SSH server, certificates, DERP and relay servers, system interface, listen
port and dialer options are rejected, and so is a second endpoint. Its
`state_directory` and `taildrop_directory` are replaced by the Helper's own
`<Helper dir>/tailscale/<owner uid>/<name>/{state,taildrop}`: root never
reads or writes a folder the client names, and two users never share a
node. The node's identity reaches that folder only through the Helper's own
hand-over (`/start` with a state, written as new files, then swapped in);
received files leave it only as streams over the authenticated socket.

Shadowsocks accepts only the built-in `obfs-local` and `v2ray-plugin` options
reviewed here. SIP003 options have an independent key allow-list and a 64 KiB
limit, including escaped key/separator handling. In particular `cert` becomes
a hidden TLS file input in v2ray-plugin and is rejected; inline `certRaw` remains
available. Errors do not include option values.

## The Helper's own name lookups

When a config has a Tailscale endpoint, a TUN inbound and a `dns-direct`
server, the Helper adds one DNS rule in front of every other DNS rule
(`dns.rules[0]`): queries from the Helper's own process go to `dns-direct`.
Tailscale's DERP and netcheck dials resolve a relay's host name through the
operating system's resolver, inside this process; that query would otherwise
come back into the core and could be answered with a Fake IP, sent to the
tailnet's split DNS, or sent to a proxied resolver. The endpoint's
control-plane lookups already take the direct resolver
(`route.default_domain_resolver`), so this rule makes the relay's lookups
behave the same. The rule matches the Helper's own executable path
(`os.Executable()` and its symlink-resolved form), never a process name, so
the daemon and the CLI are not affected. It is added by the Helper and not by
the compiler: the daemon cannot know the path the Helper was installed at.

Because the Helper's own lookups skip every DNS rule, `dns.hosts` does not
answer them; `/etc/hosts` still does, since the Go resolver reads that file
first.

On macOS a process that resolves names through libSystem (`getaddrinfo`) has
its query sent by `mDNSResponder`, so a rule by process path would not match
it, and on Linux a stub resolver such as systemd-resolved's `127.0.0.53`
forwards the query into the TUN on this process's behalf. While such a config
runs, the Helper therefore pins its own resolver: `net.DefaultResolver` gets
`PreferGo` and a `Dial` that sends every DNS packet of this process to the
core's DNS entry point (the `dns-in` listener on macOS, the TUN address' peer
on Linux). This affects only the Helper process; sing-box itself never uses
`net.DefaultResolver`. The Helper logs one line per start ("own lookups
pinned to the core's DNS") and clears the pin when the config stops; without
a pin the Helper's lookups go through the system's resolver as before, so
macOS split DNS (a VPN's own domains) keeps working.

Changing the embedded sing-box version must fail the policy pin test until the
subset and its consumers have been reviewed. Compiler/core contract tests run
default and rich protocol/TUN fixtures through this filter as well as the core.
Negative tests inject an unknown field at every options object in a nested
fixture and verify rejection before the input reader is called.

Remaining Windows M2a gates include pre-I/O path rejection, verified client-token
AccessCheck, handle-based identity/ancestry and private copies, IPC identity and
strict RPC dispatch. The broader filesystem-consumer inventory and bounded
HTTP(S)-only test/download policy remain separate review work. This config
subset is not a general filesystem sandbox or a completed Windows authorization
boundary; implicit OS trust-store/resolver/process reads still exist.
