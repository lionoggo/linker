# Linux server end to end

`run.sh` tests `linker server install` for real on a Linux machine with
systemd ([Linker on a Linux server](../../docs/linux-server.md)). It:

1. checks that install refuses a web UI on `0.0.0.0` without a password and changes nothing;
2. installs with `--password-stdin` and checks:
   - the service is active and enabled, and runs as `linker`;
   - the home and `web-password` permissions;
   - the unit's hardening (`systemd-analyze security` is printed for information);
   - the web UI: 401 and a redirect to `/login` while signed out, a wrong password refused, 200 once signed in, and `/v1/app` reporting a server;
3. installs again from another path with no flags as an upgrade, and checks that the address, user and password are kept, the binary is replaced and the service restarted;
4. runs `uninstall --purge` and checks that the service, unit, binary, home and user are gone.

It installs into `/usr/local/bin`, `/var/lib/linker` and `/etc/systemd/system`, so
run it on throwaway machines only (CI runs it on GitHub's `ubuntu-latest`). It
refuses to start when a Linker service is already installed.

```bash
make server-e2e                                  # builds bin/linker, then runs it (sudo if not root)
make server-e2e SERVER_E2E_DIR=/tmp/server-e2e   # keep logs in a known folder
SERVER_E2E_PORT=19099                            # web UI port (default)
```
