# Tailscale desktop controls

Open **Settings → Sharing → Tailscale**. The card is the last one there, below
the local network settings. Its first row is one setting with three values:

- **Off**: Linker doesn't use Tailscale.
- **External app**: the Tailscale app on this computer manages it. Linker
  leaves it alone and doesn't list its devices.
- **Built-in**: Linker connects to the tailnet itself.

It shows the mode in force. Choosing another one opens a confirmation; the
control keeps the current mode until that is saved, and cancelling or a
failure changes nothing (see [Mode changes](#mode-changes-and-compatibility)).

With Built-in an **Account** row opens below: the connection state, the
account once connected, and one button, **Log in** while logged out and
**Manage** otherwise. Both open the same panel. Authentication and any required
administrator approval complete joining the tailnet; there is no further
inbound/outbound setup step.

While the state is first read nothing is selected. When it cannot be read, the
card says so with a link that tries again; the mode cannot be changed until a
read succeeds.

## Login and devices

Login obtains an authentication address only when needed, then opens the
system browser through the desktop's native browser API. The panel shows
progress and failure explicitly. Retry, QR code and Copy login link reuse
the current address. A stopped core starts only after the person's login
action, without taking system-proxy ownership. A machine waiting for
administrator approval shows that state and never requests another login.

The same sidebar automatically becomes the device list after authorization.
It shows the live connection and account, this device, and other devices
with both text and dot online states. A configured profile or saved identity
alone is not treated as connected. An empty list means no other devices
have joined; this device's address remains available.

Once connected, the devices follow below the Account row, up to five of them: this one first and
marked, then those online, then those offline, each with its state in words
and a dot, in the panel's order. A row opens the panel on that device's
details. When there are more, **View all N devices** ends the list and opens
the panel's own, as **Manage** does. The card shows devices only while
the tailnet is connected and was read in the last ten seconds; otherwise it
shows the state alone. It is read every three seconds while the Sharing tab
and the window can be seen, and never starts the core or a login. A search in
Settings finds the card, but not its devices.

Select a device to view its IPv4 and device DNS name, each with Copy and
short copy feedback. Additional addresses are collapsed. Use an address in
the relevant application; Linker does not guess a service or its port.
Back restores the list's scroll position. The title and Close stay fixed
while the content scrolls. Login, QR, details, optional network functions
and logout use one sidebar. Opening, polling and copying are read-only.

Only **This device → More** offers **Network options** and **Log out of
tailnet**. Logout confirms deletion of this device's identity and saved
login key; Cancel keeps the current connection and returns to its details.
The local account is matched by user ID and is never inferred from peers.

## Optional network functions

**This device → More → Network options** has three purpose-based actions:

- **Use another device for internet access**: one effective exit selector,
  with Do not use as the default. Selection applies live without a core
  reload; failure keeps the previous choice. It affects only traffic assigned
  to Tailscale, not all proxy or DIRECT traffic. Network-policy ownership is
  shown when relevant. Offline devices are unavailable for new choices;
  an empty exit list has no selector. Do not use overrides a profile default.
- **Access networks shared by other devices**: accept their advertised
  subnet routes. Ordinary device-to-device access does not need this option.
- **Share this device's network**: a secondary form for advertising a local
  subnet or offering internet access. Specify the subnet explicitly.
  Advertising an exit and using another exit are mutually exclusive.
  Administrator approval is separate from saving the local configuration.

Profile changes use **Apply network changes** only when there are edits.
The impact message explains that applying actual network settings can reload
the running core and briefly interrupt connections. Going between the network
and sharing views keeps the draft. A stale revision shows an error and requires
returning to read current settings; it is never automatically rebased.
Fields absent from these forms stay in the configuration. Unchanged requests
do not save or reload; downloaded-resource refreshes still load new contents.

By default, peers can connect to running local services through this device's
tailnet address, subject to tailnet access policies. Linker's proxy, control
and management ports stay blocked before local routing. An existing nonempty
`allow_local_ports` list retains the older explicit local restriction. Only
those profiles show **Use default service access** in Network options; applying
that explicit edit removes the restriction. It is never cleared on upgrade
or during unrelated edits. The list does not restrict services reached through
an advertised LAN address. Forwarded subnet and exit traffic follows Linker
rules; ordinary login does not enable this forwarding.

## Mode changes and compatibility

The mode is chosen in the card's first row (**Off**, **External app**,
**Built-in**), and each choice asks first, by mouse and by keyboard. It is
separate from logout. Leaving Built-in stops the built-in connection and keeps
its identity until explicit logout. The external application manages its own
account and connectivity; the card says that it does, and has no account or
devices.

A mode change saves the built-in block and external preservation in one
revision-checked transaction, with one focused confirmation. Invalid or
stale changes save neither setting. Rules referencing a removed tailnet
policy must first be updated. Enabling continues directly into login.

Enhanced mode requires a Helper with a compatible core and RPC protocol; a
different application release alone does not require upgrading it. It also
requires a disconnected external
Tailscale client. Quitting that application can leave its VPN connected.
Installing or upgrading the Helper remains an explicit action, under
**Settings → Connection → Enhanced mode**; the Tailscale card links there when
the Helper is needed. It never enables enhanced mode automatically. Builds without embedded Tailscale retain
their existing external-client controls. Headscale, ephemeral mode, ACL tags,
short-name resolution and Taildrop settings remain available in the profile,
CLI and API. Taildrop transfers remain in the CLI, API and MCP.

## Closing and quitting

Closing the window keeps the core in the menu bar. Normal Quit and Cmd+Q
prepare network recovery off the UI thread before the application terminates.
Linker clears only proxy entries still pointing at its installed endpoint,
restores its DNS changes and then closes the core. A failed restore cancels
the quit and reports the error; the Helper retains its DNS provider when DNS
recovery fails. Existing update/restart handoff keeps its separate behavior.

An original DNS entry pointing at the Helper's own loopback address is kept
only if another process supplies that UDP DNS listener. Otherwise that entry
is removed; an empty original list restores automatic DNS. Independent DNS
providers and external configuration changes remain intact. Repeated starts
and stops do not turn an orphaned self-resolver into a valid original setting.
This guarantee belongs to Helper protocol generation 2; upgrading from an
older generation is a real recovery capability update, independent of app
release-number differences.
