# Linker on a Linux server

Run Linker on a Linux server without a desktop (Ubuntu, Debian, Fedora and
others with systemd; amd64 or arm64) and manage it from a browser: lines,
subscriptions, groups, rules, requests, logs and settings, in the same web UI
as the desktop app.

`linker server install` sets this up: a systemd service that runs
`linker daemon run` as its own user, with the web UI on port 9099 behind a
password.

## Install

Download the CLI archive for the server's architecture from the
[releases](https://github.com/chenhg5/linker/releases)
(`linker_<version>_linux_amd64.tar.gz` or `..._linux_arm64.tar.gz`), then:

```sh
tar xzf linker_<version>_linux_amd64.tar.gz
cd linker_<version>_linux_amd64
sudo ./linker-linux-amd64 server install
```

It asks for the web password (twice), then:

1. creates the system user `linker` (no login shell);
2. creates `/var/lib/linker` (mode 0700, owned by `linker`): the profile,
   subscriptions and web password live there, and Linker writes its files
   with mode 0600;
3. copies the binary to `/usr/local/bin/linker`;
4. writes `/etc/systemd/system/linker.service`, enables it and starts it.

Then open `http://<server address>:9099/` and sign in.

To see what it would do first: `linker server install --dry-run` (no root
needed; it prints every step and the unit file). To script it, pass the
password on stdin:

```sh
printf '%s\n' "$PW" | sudo ./linker-linux-amd64 server install --password-stdin
```

| Flag | Default | |
| --- | --- | --- |
| `--web-addr` | `0.0.0.0:9099` | Where the web UI listens: `address:port`, or `interface:port` (`eth0:9099`: each of its addresses, followed as they change). Anything beyond loopback needs a web password; install refuses without one. |
| `--home-dir` | `/var/lib/linker` | The service's data folder. |
| `--user` | `linker` | The system user it runs as (created when missing; never root). |
| `--bin` | `/usr/local/bin/linker` | Where the binary is installed. |
| `--password-stdin` | | Read the web password from the first line of stdin (it also changes an existing one). |

`linker server status` shows whether the service runs, its web address,
whether a password is set and the installed version.

## Open the web UI safely

The web UI is plain HTTP. With a password, sign-in is rate limited (after 5
wrong passwords from one address each try waits longer, up to 5 minutes) and
sessions end after 12 hours without use, but anyone on the path can read the
traffic. Choose by where the server is:

- **Overview or office network you trust:** the default (`0.0.0.0:9099`) with a
  password is fine. Do not forward the port from the internet.
- **Server on the internet (a VPS):** keep the web UI on loopback and reach it
  through SSH or a reverse proxy with HTTPS:

  ```sh
  sudo linker server install --web-addr 127.0.0.1:9099
  ```

  - **SSH tunnel** (nothing else to set up): on your computer run
    `ssh -N -L 9099:127.0.0.1:9099 you@server` and open
    `http://127.0.0.1:9099/`.
  - **HTTPS reverse proxy**, for example Caddy (it gets a certificate itself):

    ```
    linker.example.com {
        reverse_proxy 127.0.0.1:9099
    }
    ```

    or nginx:

    ```
    location / {
        proxy_pass http://127.0.0.1:9099;
        proxy_set_header Host $host;
    }
    ```

    Set a web password here too (`--password-stdin`, or `web password`
    below): the reverse proxy makes the web UI public.

Change the password later (sessions signed in with the old one end):

```sh
sudo -u linker linker --home /var/lib/linker web password
```

## Use it as a gateway

Other devices can use the server as their proxy: in the web UI open
**Devices** and turn on **Allow LAN access**. Devices then set their HTTP/SOCKS proxy
to `<server address>:<mixed port>` (shown on that page; 7890 unless changed in
Settings › Network). Open that port in the server's firewall only for networks
you trust: anyone who reaches it can use your lines.

Enhanced mode (TUN) is not available for the service: it runs as an
unprivileged user without capabilities.

## The built-in tailnet on a server

The [built-in tailnet](profile.md#tailnet) runs on a server in normal mode,
as it does on a desktop without enhanced mode. A login key is kept in the
secret store; a server has no keychain, so Linker keeps it in its encrypted
file store under the service's home (`/var/lib/linker`, mode 0600) instead.
Log in as the service's user, with the key on standard input:

```sh
sudo -u linker linker --home /var/lib/linker tailscale login --auth-key-stdin < key.txt
```

The node's identity lives in `/var/lib/linker/tailscale/<name>/state` (0700)
and is never part of a backup or a diagnostics export.

## What the web UI shows on a server

The service runs with `--server`, so the web UI hides what needs a desktop:
the system proxy switch, open at login, the menu bar and enhanced mode, and
says why in Settings. Everything else works as in the app.

## The CLI on the server

The service keeps its data in `/var/lib/linker`; run the CLI as its user with
that home:

```sh
sudo -u linker linker --home /var/lib/linker status
sudo -u linker linker --home /var/lib/linker sub add --url '<subscription URL>'
```

Logs go to the journal: `journalctl -u linker -f`.

## Upgrade

Download the new release's CLI archive and run `server install` from it
again. It keeps the settings it was installed with (address, home, user)
unless you pass them again, replaces the binary and restarts the service:

```sh
sudo ./linker-linux-amd64 server install
```

The web UI tells you when a new version is out; it does not replace the
binary itself.

## Back up

The web UI's **Backups** page exports and restores a backup and can send
scheduled backups to WebDAV ([Backups](backups.md)). To copy everything,
stop the service and archive its home:

```sh
sudo systemctl stop linker
sudo tar czf linker-backup.tgz -C /var/lib linker
sudo systemctl start linker
```

The archive holds your lines' passwords and subscription addresses: keep it
private.

## Uninstall

```sh
sudo linker server uninstall          # stops and removes the service and the binary; keeps /var/lib/linker and the user
sudo linker server uninstall --purge  # also removes /var/lib/linker and the user
```

Both take `--dry-run`. Uninstall only removes a unit that `server install`
wrote.

## Open it in myco

On a computer that runs a myco agent, `myco page serve --port 9099 --name
"Linker"` makes the web page a live page in the myco App. myco drops
cookies on the way, so the page keeps its session in the tab instead; sign
in with the same password.

## Without systemd

`server install` needs systemd. With another init system, run the daemon
yourself as an unprivileged user:

```sh
linker --home /var/lib/linker web password
linker --home /var/lib/linker daemon run --web-addr 0.0.0.0:9099 --server
```

On OpenWrt use the package instead: [Linker on OpenWrt](openwrt.md).
