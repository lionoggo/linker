# Privacy policy

Linker for macOS, Windows, Linux, iOS and Android. Last updated: December 18, 2026.

**Short version:** Linker collects nothing about you. It has no account, no analytics, no ads and no tracking, and it sends nothing to us. It sends your traffic through the servers you choose, and you can read every line of its source code.

## What Linker keeps, and where

Everything Linker uses stays on your device, in its own data folder (on iPhone and iPad, the app's App Group container). That covers:

- your profile: lines (proxy servers, with their addresses and passwords), subscriptions, groups, rules and settings;
- recent requests (which app or site, which rule and line), for the Requests page: at most the last 1,000, in memory while Linker runs;
- latency results, data usage counts, the exit location of each line, and the results of service checks;
- on iPhone and iPad, a small summary for the widgets: on or off, the line and the mode.

Files that hold passwords are readable only by Linker. On a phone, the keys and passwords Linker keeps for later (an AI assistant's API key, a WebDAV password) are in the iPhone's Keychain, or encrypted with a key in the Android Keystore. Nothing here is uploaded anywhere. On a phone, deleting the app deletes it all; on a computer, so does deleting its data folder.

## What Linker sends, and to whom

Linker connects only where your setup tells it to:

- **Your traffic** goes to the line you chose, or directly, as your rules decide. The operators of those servers can see the traffic you send through them, as with any proxy or VPN. Choose operators you trust.
- **Subscriptions** are downloaded from the addresses you added, when you add or update them.
- **Speed tests** fetch a small test page through each line (by default `https://www.gstatic.com/generate_204`, or the address set in your profile).
- **Exit location:** after it starts, Linker asks a public IP service through each line where that line's traffic leaves the internet (`ipinfo.io`, else `api.ip.sb` or Cloudflare's trace page). Those services see the line's address, not yours.
- **Rule lists and modules** you add are downloaded from their addresses.
- **Updates (desktop only):** this fork does not check for new versions and downloads none.

- **The AI assistant (only if you set it up):** what you type in its chat, and Linker's state as it reads it (names of lines, groups and subscriptions, rules, the sites and apps in your request history, latencies, log lines), go to the model service you chose (Anthropic, or an OpenAI-compatible service), with your own API key. Passwords, keys, server addresses and subscription addresses are masked first; links you paste stay on your device. See [the assistant](assistant.md). That service's own privacy policy applies to what it receives.

None of these requests carry an identifier for you or your device.

## Service checks

When you ask Linker (desktop only) to check which services work through your lines, it visits those services through the lines you chose: by default Netflix, Disney+, YouTube, OpenAI (ChatGPT), Anthropic (Claude) and Google (Gemini), each through the line being checked, directly, not through your rules or on your open connections. Nothing runs on its own: not when Linker starts, not after a subscription update.

- The services see the line's address and a plain browser-like request. Nothing of yours goes with it: no cookies, accounts, sign-ins or history; cookies they send back are dropped.
- The results (per line and service: works or not, the region, when) stay on your device in `unlock.json`, readable only by Linker. A diagnostics report counts them, without line names or regions.
- **Updating the list of services** (`linker unlock update`) downloads it directly from its address, by default this project's file on GitHub, like updating a rule list. A downloaded list can only make Linker visit `https` addresses with plain requests, within fixed limits ([service checks](service-checks.md)).

## Where do these sites go now?

When you ask Linker (`linker route check`, or an agent through `check_routes`) where common sites go, it visits a fixed list of sites the way an app on this computer would, through Linker's own proxy port, so your rules, mode and chosen lines decide the path. Nothing runs on its own.

- The sites: `www.google.com`, `www.youtube.com`, `github.com`, `chatgpt.com` and `claude.ai`, and those of the countries your rules send directly: `www.baidu.com` and `www.bilibili.com` (China, also when your rules name none of the three), `ya.ru` and `vk.com` (Russia), `www.digikala.com` and `www.aparat.com` (Iran). Or the ones you pick.
- Each site gets at most 3 small requests: a secure (TLS) connection and one `HEAD /` request with a plain browser User-Agent, no cookies, accounts or history; the answer's body is not read. Each site sees the address of the line its traffic used (or yours, where it goes directly), as for any visit.
- Linker asks no other service anything for this check: it does not look up where your own connection is. Whether a hint applies is decided from your rules alone.
- The last result (per site: reached or not, the HTTP status, the time, the rule and line) is kept in memory only, until Linker stops.

## What we receive

Nothing. We run no servers that Linker talks to, and we get no usage data or crash reports from it. If you send us a bug report or email, we see only what you choose to send.

## Children

Linker is not directed at children and collects no data from anyone.

## Changes

If this policy changes, the new version will be published at this address with a new date. Earlier versions stay in the repository's history.

## Contact

Open an issue at <https://github.com/chenhg5/linker/issues>.
