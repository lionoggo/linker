# Embedded tailnet end to end (Docker)

`run.sh` checks the embedded Tailscale endpoint against a real coordination
server, without touching the host's network or any real tailnet. The
containers share a private Docker network:

- `hs`: Headscale (`ghcr.io/juanfont/headscale`), with `headscale.yaml`;
- `peer`: a plain Tailscale node (`ghcr.io/tailscale/tailscale`, userspace
  networking) serving HTTP on :8000 and a UDP echo on :8001 (`peerhttp`),
  offering to be an exit node;
- `outside`: an HTTP server on a second network only the peer is on;
- phase 1, `linker`: `TestTailnetEndToEnd` from `internal/core/singbox`, which
  compiles a profile with a `tailscale` block and runs it on the embedded core;
- phase 2, `daemon`: `TestTailnetDaemonEndToEnd` from `internal/integration`,
  the daemon with the real core in a temporary home (`LINKER_SECRETS=file`);
- phase 3, `enh`: enhanced mode. `enhanced.sh` runs `linker helper run` as
  root for user `me` (uid 1000) in a container with `NET_ADMIN` and
  `/dev/net/tun`, points the system resolver into the TUN interface, and
  runs `TestTailnetEnhancedEndToEnd` as `me`. This changes only that
  container (and the Docker VM's kernel state for it), never the host.

```bash
sh scripts/tailscale-e2e/run.sh
TAILNET_E2E_DIR=~/tailnet-e2e sh scripts/tailscale-e2e/run.sh   # keep logs in a known folder
```

The two Docker networks get fixed subnets, `10.203.0.0/24` and
`10.204.0.0/24` (`TAILNET_E2E_SUBNET`, `TAILNET_E2E_SUBNET_OUT`). They must
not overlap Linker's TUN address `172.19.0.1/30`, which Docker's default
address pool hands out: in phase 3, Headscale and the peer would then sit
inside the TUN interface's own subnet and enhanced mode could not reach
them. Phase 5 adds `10.207.0.0/24` (its tailnet nodes), `10.205.0.0/24`
(the subnet `router5` offers) and `10.206.0.0/24` (the one Linker offers).

It needs Docker and Go. The work folder must be one Docker can mount (with
Colima, under your home folder). Images are pulled anonymously from ghcr.io,
whatever registry logins the docker configuration holds; set
`TAILNET_E2E_KEEP_DOCKER_CONFIG=1` to use it as it is. `HS_IMAGE`,
`TS_IMAGE` and `BASE_IMAGE` choose other images.

Checks, one `PASS` or `FAIL` line each, then `RESULT pass=N fail=M`:

1. outbound TCP through the local proxy port to the peer by tailnet address
   and by MagicDNS name;
2. the peer reaches a local service on an `allow_local_ports` port;
3. the peer is refused on another loopback-only port, and on Linker's proxy
   port;
4. the embedded core test itself passed;
5. phase 2: the tailnet waits with a login page; a key logs it in and is
   deleted once the node has joined; the peer is listed as an exit node;
6. the exit node is chosen live (no core restart), kept after a restart,
   cleared live, and stays cleared after a restart (the node itself would
   remember it); the node keeps its identity across restarts;
7. Taildrop: a file from the peer lands in the Taildrop folder, is listed,
   announced and deleted; a file Linker sends arrives at the peer intact;
8. logout deletes the identity; the next login is a new node;
9. the daemon test itself passed;
10. phase 3: the core runs in the Helper; a key logs it in there and the
    identity comes back to the daemon; ordinary programs (no proxy) reach
    the peer by address and MagicDNS name, over TCP, UDP and ICMP;
11. Taildrop in enhanced mode: a received file ends up in the Taildrop
    folder owned by the user, nothing stays in the Helper's inbox; a file
    sent through the Helper arrives;
12. enhanced -> normal -> enhanced keeps the node, and Headscale lists one
    `linker-enh` node; the Helper's copy is in its own root-only folder,
    and it never wrote into the user's home.
13. phase 4, `derpA`, `derpB`, `derpC`: forced DERP. `derp.sh` drops every
    UDP packet on eth0 inside its container (no direct WireGuard path, no
    STUN), so the only way to the peer is the relay, and runs
    `TestTailnetForcedDERP` as `me` against the Helper. Each scenario has
    its own coordination server (`hsA`…), its own peer (`peerA`…) and a
    fresh Headscale database: nothing is restarted between them. The DERP
    map names the relay's node by host name only (`hs` in A, `derp`, a
    second name for the same server, in B, `hs` behind a stub resolver on
    loopback in C), and `derpproxy` puts TLS in front of Headscale's
    embedded relay on :8443. Checks: TCP to the peer by tailnet address and
    by MagicDNS name, UDP and ICMP, over the relay; the peer reaches Linker
    through the relay only (no direct address) and reaches the
    `allow_local_ports` service; Taildrop both ways; the core dials the real
    relay address, never a fake IP, and the relay's name takes the direct
    resolver.
14. phase 5, routes, on its own coordination server: Linker (the CLI
    daemon, normal mode) takes a subnet another node (`router5`) offers
    (`accept_routes`) and reaches a host in it through its proxy port; it
    offers its own subnet and itself as exit node (`advertise_routes`,
    `advertise_exit_node`), and the peer sees the exit node and reaches a
    host behind Linker; a `REJECT` rule in Linker's profile stops the
    peer's traffic to another host there (which Linker's container itself
    reaches); the peer is listed by `linker device list` as a tailnet
    device, a `--via reject` route for it stops its traffic while another
    node still gets through, and `--via direct` lets it through again.

`INFO` lines are not counted: traffic through the exit node to `outside`
does not get through in this Docker setup for the official Tailscale client
either (`tailscale set --exit-node`, userspace or kernel mode), so it is
checked on a real tailnet instead.

`TAILNET_E2E_ONLY_ROUTES=1 sh scripts/tailscale-e2e/run.sh` runs phase 5
alone. `TAILNET_E2E_ONLY_DERP=1 sh scripts/tailscale-e2e/run.sh` runs phase 4 alone
(it no longer needs the containers of phases 1-3), and
`TAILNET_E2E_DERP_ONLY=AC` picks the scenarios.

Logs (`hs.log`, `peer.log`, `linker.log`, `daemon.log`, `enh.log`,
`file-cp.log`, `file-cp3.log`, and `shared3/` with the Helper's and the
phase 3 test's logs, `results` from the test and `results.root` from
`enhanced.sh`'s own root checks, `shared4A/`, `shared4B/` and `shared4C/`
with each phase 4 scenario's logs and results) and the compiled
`config.json` stay in the work folder.
