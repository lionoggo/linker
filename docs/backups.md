# Configuration backup and restore

Open **Backup & restore** in the sidebar (under Configuration) to download one `.linker-backup.json`
file, preview a file, or return to a local recovery point. The file contains
profile settings, nodes, subscription definitions, site/app/device rules,
groups, nicknames, network policies and your personal group choices.
It does not contain downloaded subscription/rule-set caches, `cache.db`,
logs, traffic, tokens, Helper recovery journals, or the update handoff state.

## Export

**Include node credentials, subscription and module addresses** is off by default.
A public export normalizes share links to structured nodes and omits their
credentials (passwords, UUIDs, SSH private keys and passphrases, WireGuard
private and pre-shared keys, ShadowTLS passwords), transport authentication
parameters, REALITY key/ID fields, the same secrets in the nodes an override
adds and the `transport.headers` values of override patches,
subscription/rule-set URLs, module addresses, DNS policy server URLs, named
resolver URLs and other configured URLs, and the LAN password (`lan_auth`, kept back on restore only for the same username on a computer that has it; else it is listed as missing and no port is opened to the network until one is set). URLs can contain access
credentials in paths as well as queries. The file still contains configuration
names, server addresses, rules and network-policy matches.

Selecting the option turns on **Encrypt with a passphrase** (see
[Encrypted backups](#encrypted-backups)); turned off, it creates an
**unencrypted sensitive file** containing credentials and URLs. Store it
privately. Full local recovery points can also be downloaded; they use the
same export options, which default to public and unencrypted.

CLI exports create a new file with mode `0600` and refuse an existing path
or stdout. Browser downloads use the browser's file-saving and OS permissions;
Linker's local recovery-point files are always created with mode `0600`.

```sh
linker profile backup --file ./public.linker-backup.json
linker profile backup --file ./private.linker-backup.enc --include-secrets --passphrase-file ~/.linker-pass
linker profile backup --file ./private.linker-backup.json --include-secrets
linker profile backup --file ./test.json --dry-run
```

## Encrypted backups

**Encrypt with a passphrase** seals the whole file, with or without
credentials, as `….linker-backup.enc` (recovery points downloaded from the
list too). Type the passphrase twice (at least 8 characters, counted as
characters, not bytes), or use the saved backup passphrase (the one WebDAV uploads
use, when one is saved). The file is the same format as encrypted WebDAV
uploads: scrypt (N 32768, r 8, p 1) and AES-256-GCM, with a header (format,
version, KDF and its parameters, salt and a key check) sealed as additional
data, so a later Linker can raise the parameters and still open older files.
Nothing in the file is readable without the passphrase, and **Linker cannot
recover a forgotten passphrase**.

If Linker answers with a file that is not encrypted (an older daemon still
running after an upgrade), the app and the CLI refuse to save it. Encrypted
files may be up to 16 MiB (8 MiB for the backup inside).

Choosing an encrypted file (or `linker profile restore --file …`) asks for
its passphrase; the saved one is tried first when there is one. A wrong
passphrase (`unauthorized`, reason `backup.passphrase`) and a damaged file
(`invalid`, reason `backup.damaged`) are told apart; neither shows anything
of the content. Unencrypted backups import as before, and without a
passphrase nothing changes.

The passphrase is never written to the profile, `state.json`, the log or a
diagnostics report; it is masked in the log once used. The CLI reads it from
stdin (`--passphrase -`) or a file's first line (`--passphrase-file`), never
from the command line; MCP can only use the saved one
(`use_saved_passphrase`). The saved passphrase is kept as described under
[WebDAV sync](#webdav-sync) (keychain, Windows data protection or an
encrypted file).

Scheduled backups and recovery points stay local `0600` snapshots that
Linker opens without asking, so rollback never needs a passphrase. Copies
that leave this computer through WebDAV are encrypted whenever they include
credentials.

```sh
echo "$PASSPHRASE" | linker profile backup --include-secrets --passphrase - --file ./full.linker-backup.enc
linker profile backup --include-secrets --saved-passphrase
linker profile restore --file ./full.linker-backup.enc --passphrase-file ~/.linker-pass
```

## Preview and apply

Choose a file or **Preview restore** on a recovery point. The preview shows
added, removed, modified and reordered configuration, with credential/URL
values hidden. Rule differences use a longest common subsequence to show only
added/deleted lines with their original/target line numbers, including moves
as a deletion and an addition. Merely previewing changes no configuration or cache files.
When subscription metadata is unavailable or a subscription's address changed,
preview makes bounded read-only requests to validate the saved group choices.
It holds those results only in memory until confirmation. Offline or unusable
required subscriptions are named and block application.

A public file intentionally cannot restore missing credentials. Omitted node
fields can only be filled from a matching current public node identity;
changed servers/transport identities do not receive another node's credentials.
Override secrets are filled from the current override of the same name (an
added node by name and identity, patch headers by position and match). Public
files made before SSH, WireGuard and ShadowTLS keys were left out still
restore; they carry those keys in the clear.
Subscription and other URLs are filled only when their omission fingerprint
matches a current value. Missing entries are listed by name. Export again on
the source device with **Include credentials** selected, or resolve the missing
resources and preview again. Empty strings or `***` are never installed as
replacement credentials. A named resolver's URL is recovered only from a
matching name, `via`, and URL fingerprint; an omitted or mismatched URL
blocks the restore. Resolver names, outbound references and DNS policy
order are kept in either kind of backup.

**Confirm and apply** requires the exact preview, which expires after ten
minutes. A profile or personal group-choice change invalidates it. The daemon
revalidates, durably saves a full recovery point, and only then saves the
configuration and reloads an already running core. A stopped core remains
stopped. Rebuilt subscription metadata is saved only after confirmation; it
is not part of the backup document.

The system-proxy on/off state, enhanced-mode on/off state, login item, current
network overlay and update handoff fields are not restored from the file.
The current network's policies continue to apply over your restored personal
settings. If the enabled system proxy's configured listener changes, its
address follows that listener; the switch is not toggled. Browser-local
appearance and language preferences are also outside this configuration file.

If the configuration was saved but a core reload failed, the result explicitly
reports that partial outcome and retains the recovery point. Use the recovery
history after correcting the cause. When a named DNS policy is involved, a
failed replacement also suspends the stale listeners. Restoring a recovery
point while the core is suspended does not start it; restart explicitly once
the reviewed configuration is ready. A failed recovery-point write blocks
the configuration change.

```sh
linker profile restore --file ./private.linker-backup.json
# Review the redacted changes and the preview ID printed by that command.
linker profile restore --apply --preview <preview-id> --dry-run
linker profile restore --apply --preview <preview-id>
```

Do not pass a file again in the apply call: the reviewed candidate is held by
the daemon, and configuration-version checks prevent applying a stale preview.

## Automatic recovery history

`<Linker home>/backups/` belongs to that home, including `--home`, Preview and
test homes. The directory is `0700`, and the ten newest complete snapshots
are `0600`. These **full local snapshots contain credentials** so rollback can
recover the old configuration. Lists show only metadata. Only completed files
enter the list; failed writes never cause existing recovery points to be
removed. A newly saved point is finalized before the oldest are pruned.

Recovery points precede Surge and Clash imports, whole-profile replacement, backup
imports, rollback itself, and bulk rule edits. Rule mutations involving at
least two logical edits are also detected at the common apply boundary using
line-based LCS. Single additions, removals, replacements and moves do not
consume the recovery history merely because later line positions shift. Invalid
or unchanged configuration and dry runs do not create points. Small routine
settings changes and transient group/network selections are not a separate
backup collector.

```sh
linker profile list-backups
linker profile restore --backup <backup-id>
linker profile restore --apply --preview <preview-id>
linker profile backup --backup <backup-id> --file ./point.json
```

Bulk editors should call
`Service.ChangeProfileWithBackup(reason, dryRun, change)` with a non-sensitive
reason label and a callback that mutates only the supplied profile clone.
The helper holds the service lock across clone, validation, snapshot and apply.
The callback must not call another Service method or acquire its lock.

## Scheduled backups

Linker can back up the configuration on a schedule: **Backups → Scheduled
backups** in the app, `linker autobackup set`, or MCP `set_auto_backup`.
It is off until turned on; the defaults are every 24 hours, keep 7, only when
the configuration changed.

- A scheduled backup is the same full local snapshot as a recovery point
  (credentials included, `0600`), kept in `<home>/backups/auto/` with its own
  keep count (1 to 100), so scheduled backups never push out the recovery
  points saved before changes, and the reverse. Lowering the count removes
  the oldest at once. They list with the recovery points (`kind: "auto"`) and
  preview, restore and download the same way, by ID.
- **Only when changed** (on by default) skips a backup when the configuration,
  personal group choices and modules are as at the last scheduled backup; the
  check still counts as the interval's run.
- The daemon looks at the schedule every minute and keeps wall-clock times
  (time asleep counts), so a backup that fell due while the computer slept is
  made within a minute of waking. While Linker is not running nothing is made; when it starts and a
  backup is overdue, one is made two minutes later. The phone apps do not make
  scheduled backups.
- A failed scheduled attempt is recorded (`last_error`, `failures`) and
  retried an hour later (or at the interval, when shorter). After three
  failures in a row, about two hours after the first, Linker says so once
  (notification category `backup`, code `backup.failed`, on by default); the
  next success clears the count, and a later run of failures is told again.
- **Back up now** (`linker autobackup run`) saves one at once and leaves the
  schedule alone: the next scheduled backup is still due when it was, and a
  failure is shown to whoever asked, not counted. A success does clear a run
  of scheduled failures (`last_error`, `failures`): it shows backups work
  again.
- A backup file that can't be read (damaged, or not Linker's) is left out of
  the list and reported by ID (`unreadable` in `GET /v1/profile/backups`),
  never removed, and not counted (`backups` in the schedule counts readable
  ones); it does not stop the others from being listed or the oldest from
  being removed. The Backups page says how many there are. When the oldest
  can't be removed, the backup still counts as saved and `last_error` carries
  the warning.
- The schedule is this computer's (`state.json`): it is not in the profile,
  in backups or in exports.

```sh
linker autobackup show
linker autobackup set --enabled --interval 24h --keep 7
linker autobackup set --no-only-changed --dry-run
linker autobackup run
```

API: `GET /v1/backups/schedule` →
`{supported,enabled,interval,keep,only_when_changed,last_run?,last_check?,next_run?,last_error?,failures?,backups}`;
`PATCH /v1/backups/schedule` with any of `{enabled,interval,keep,only_when_changed,dry_run}`
(`interval`: `6h`, `12h`, `24h`, `7d`; `keep`: 1 to 100) answers the schedule;
`POST /v1/backups/run` `{dry_run?}` saves one now, changed or not →
`{dry_run,saved,backup?}`. Where scheduled backups are not made, GET answers
`supported: false` and the others `unsupported`. `GET /v1/status` says
`features.auto_backup`.

## WebDAV sync

Backups can also go to a WebDAV folder (a NAS, Nextcloud, a hosted
WebDAV): **Backups → WebDAV**, `linker webdav set`, or MCP `set_webdav`.

- **Address**: `https://…` only. Plain `http://` is accepted only on this
  computer or the local network (a private address or a `.local`, `.lan`,
  `.home.arpa` or `.internal` name), and the app and CLI warn that the
  password then crosses the network in the clear (Basic authentication).
  No user or password in the address: the user name is a field of its own.
  Linker makes the folder itself (MKCOL) when it is missing; the folder
  above it must exist.
- **坚果云 (Jianguoyun)**: the address `https://dav.jianguoyun.com/dav/` is
  its root, which takes folders but refuses files put directly in it (403).
  Given that root, Linker uses (and makes) the folder `linker` inside it and
  saves `https://dav.jianguoyun.com/dav/linker/` as the address; any other
  folder inside `/dav/` is used as given. The password is not the account
  password but an app password made in 坚果云 under Account info › Security ›
  Third-party apps (账户信息 › 安全选项 › 第三方应用管理).
- **Password**: write-only. It is kept in the system keychain on macOS, with
  Windows data protection on Windows, and elsewhere in an AES-encrypted file
  under `<home>/secrets` (0600) whose key is in a file next to it: that keeps
  it out of backups, diagnostics and casual reading, not away from someone
  who can read files as the same user. Keychain items made through
  `/usr/bin/security` are likewise readable by any process of the same user
  (the same threat model as the file). A daemon running as root on macOS
  (a system service), or in a session with no login keychain (a launch
  daemon with a user name, an SSH session), uses the encrypted file; the
  setting's `secret_store` says which and why (`note_code`: `root`,
  `no_tool`, `no_keychain`). Switching between running as root and as a user
  changes the store, so the password and passphrase read as not set: set
  them again. The API, CLI and MCP only
  ever say whether it is set; it is never in `state.json`, the log or a
  diagnostics report. Changing the server (scheme, host or port) forgets it
  unless a new one comes with the change, so a password only goes to the
  server it was given for. The CLI reads it from stdin (`--password -`) or a
  file (`--password-file`), never from the command line; MCP cannot set it.
- **What is uploaded**: by default the public export (node credentials and
  subscription, module and rule-list addresses left out, as with **Download
  backup**), as `linker-<device>-<YYYYMMDD-HHMMSS>.linker-backup.json`. With
  **Include credentials** the full configuration is uploaded, always
  encrypted with a passphrase (at least 8 characters, kept like the
  password) as `….linker-backup.enc`: scrypt (N 32768, r 8, p 1) and
  AES-256-GCM, the header (format, version, KDF parameters, salt and a key
  check) sealed as additional data, so changing it makes the file not open;
  a wrong passphrase and a damaged file give different errors. A file asking
  for heavier scrypt parameters than Linker writes (N above 2^17, r other
  than 8, p other than 1) is refused as damaged without running scrypt, so a
  file from the server can't make Linker use gigabytes of memory.
- **When**: after each scheduled backup that saved something, and again at
  the next interval after a failed upload; **Upload now** at any time;
  **Back up now** uploads too when WebDAV is on. Uploads go directly, or with
  **Through Linker** via Linker's own proxy port (Linker must be on), for a
  server that needs it.
- **Keep**: the newest *N* of this device's files (default 30, 1 to 100) stay;
  older ones of this device are removed. Files of other devices
  (`linker-<other device>-…`) and anything else in the folder are never
  touched. The device name is set the first time WebDAV is set up: this
  computer's name and a random suffix (`macbook-pro-3fa2`), so two computers
  with the same name don't remove each other's files and renaming the
  computer leaves its files with it. It can be changed (`--device`).
- **Redirects** are never followed: a server answering 3xx fails the
  request, so a redirected upload is never taken for a success (and old
  files are not removed on the strength of it), and the password is never
  sent on to another address.
- **Failures**: recorded each time; after three in a row Linker says so once
  (category `backup`, code `backup.upload_failed`) until an upload works.
  A 401 from the server is the user name or password (`reason_code`
  `webdav.unauthorized`). A 403 is not: the server took them but refuses
  the request, most often because the folder does not allow writing there
  (`webdav.forbidden`); choose a folder you can write to.

```sh
echo "$DAV_PASSWORD" | linker webdav set --url https://dav.example.com/linker --username me --password - --enabled
linker webdav test
linker webdav test --dry-run      # the setting and password only, no request
linker webdav set --include-secrets --passphrase-file ~/.linker-passphrase
linker webdav upload --dry-run
linker webdav show
```

API: `GET /v1/backups/webdav` →
`{supported,enabled,url,username,plain_http?,password_set,include_secrets,passphrase_set,keep,via_proxy,device,secret_store:{kind,note?,note_code?},last_upload?,last_file?,last_error?,failures?}`;
`PATCH /v1/backups/webdav` with any of
`{enabled,url,username,password,clear_password,include_secrets,passphrase,clear_passphrase,keep,via_proxy,device,dry_run}`
(the secrets are write-only); `POST /v1/backups/webdav/test` `{dry_run?}` →
`{dry_run?,ok,files}`;
`POST /v1/backups/webdav/upload` `{dry_run?}` →
`{dry_run,file,size,encrypted,removed}`. `POST /v1/backups/run` answers with
`upload` or `upload_error` when WebDAV is on. A diagnostics report names the
WebDAV server by host only. `last_error` (and `upload_last_error` in a
diagnostics report) never holds the address, a path or a secret: WebDAV
errors carry the operation and status, and secret-store errors a fixed text.

## Restore from WebDAV

**Backups → WebDAV → Restore from WebDAV…** lists the Linker backups in the
folder from every device (`linker webdav list`, MCP `list_webdav_backups`,
`GET /v1/backups/webdav/files` →
`{files:[{name,device,created_at,size,encrypted,this_device}]}`), newest first.
**Preview** opens it like a backup file: the same redacted changes, issues and
warnings, then **Apply** (`linker webdav restore --file <name>`, then
`linker profile restore --apply --preview <id>`; the API takes
`POST /v1/profile/restore/preview` with `{webdav_file, passphrase?}`).
An encrypted backup opens with the passphrase given (write-only; stdin or a
file in the CLI) or the saved one; MCP can only use the saved one. A wrong
passphrase is `unauthorized`, a damaged file `invalid`.

A backup without credentials keeps this computer's: for each node, the
password, UUID or key of the node with the **same name and destination**
(protocol, server, port, TLS server name and transport host — the rule saved
secrets follow everywhere) is kept; other public fields may differ. A node
with none to keep is restored **marked** `missing_credentials`: it stays in its
groups and rules, refuses every connection (nothing is sent to its server),
is labelled **Missing credentials** in Lines and `node list`, and the preview
lists it (warning code `missing_credentials`, `params.name`). Adding its share
link again fills it in and clears the mark. Missing subscription, rule-list and
setting addresses still block a restore, as before.

## Format and API

The version-1 JSON envelope has `format: "linker-backup"`, `version`, creation
time, `includes_secrets`, a random omission salt, the typed `profile`, personal
`selected` choices, `modules` (each module's name, switch, address, interval,
via, content and skipped parts, in list order) and an omission manifest. A
public export leaves module addresses out (omission kind `module`); a restore
on the same computer fills them in again, elsewhere the module is restored
without its address (warning code `module_no_address`) and is no longer
updated. A file without `modules` (made before modules were kept) leaves the
current modules as they are. The restore preview lists modules added,
removed, changed and reordered (section `modules`). Backups made by v0.3.7 or later include
modules, and Linker versions before v0.3.7 cannot read them. It has no filesystem paths or
runtime-state import fields. Unknown envelope fields/versions and files over
8 MiB are rejected. This is a configuration backup, not a filesystem archive.

API endpoints use the existing authenticated loopback contract:

- `POST /v1/profile/backup`: `{include_secrets?:false, backup_id?:string}` →
  `{data,filename,includes_secrets}`. The caller saves `data` to a file;
  CLI tools return only safe path/option metadata to their terminal.
- `GET /v1/profile/backups` → `{backups:[{id,created_at,reason,includes_secrets,size,kind?}]}`,
  newest first; `kind` is `auto` for a scheduled backup.
- `POST /v1/profile/restore/preview`: `{data}` or `{backup_id}` →
  `{preview_id,base_revision,expires_at,changes,issues,warnings,can_apply,includes_secrets}`.
  Differences contain only redacted `before`/`after` text.
- `POST /v1/profile/restore`: `{preview_id,dry_run?:false}` → the usual Change,
  plus `backup_id` and optional `reload_error`. Applied-but-reload-failed is
  distinguished from a rejected restore. Requests accept IDs, never server paths.

MCP exposes `export_profile_backup`, `list_profile_backups`,
`preview_profile_restore` and `restore_profile` with the same fields.

Preview responses also include `issue_details` and `warning_details` arrays of
`{code,params?}` for localized clients. `params.name` identifies a missing
resource without copying credentials. The legacy English `issues`/`warnings`
remain for CLI/MCP compatibility. Restore results include `warning_details` too.
UI clients suppress codes already explained beside their controls (`preserve`,
`missing_hint`, `subscription_checked`, `reload_failed`). Rule differences carry
`line`; section/kind/line and setting keys are presentation-independent labels.

## Migrate from another application

Use **Migrate from Surge / Clash** on this page, in Overview's first-run guide, or on Overview's welcome screen. Detection
is read-only and returns metadata rather than source contents. Preview before
importing; the existing Surge/Clash import transaction saves one recovery point
first. Dry runs, invalid previews and unchanged imports do not create recovery
points. A changed source file requires another preview. See
[local application migration](profile.md#migrate-from-an-installed-proxy-application).
