# Service checks

Which of your lines work with Netflix, Disney+, YouTube Premium, ChatGPT, Claude and Gemini, and in which region? Linker can ask each service through each line. Checks run only when you ask, on Linker for macOS, Windows and Linux (not in the phone apps).

```bash
linker node unlock --node "JP 01"                     # every service through one line
linker node unlock --group Proxy --target chatgpt     # one service through a group's lines
linker node unlock --group Proxy --dry-run            # what would be asked, asking nothing
linker unlock list                                    # the last results, checking nothing
linker unlock cancel                                  # stop the check under way
```

## On the Lines page

Each line shows the services it was checked for as small tags: `Netflix US`, `Netflix US · own titles` (another service that works with limits says `limited`), `ChatGPT`; a service that refuses the line is struck through (`Claude ✗`), and one that gave no answer (`!`) or an answer Linker does not recognise (`?`) has a dashed border. Hovering a tag (or a screen reader) says what the result means and when it was checked (for no answer, which kind: a timeout, the line failed, or the service asked to slow down). Lines never checked show nothing. A line shows its tags on one row; those that do not fit are behind **+N**, which opens the full list with what each result means (by click or keyboard).

**Check services** in the toolbar checks the lines the page shows now (its region, source and search filters), every service, at most 100 lines at a time. A line under the toolbar says how far it is, and the tags fill in as answers come; **Stop check** stops it. The first time you check on a device, a line under the toolbar says that checking visits these services through the lines shown, with a link to the [privacy policy](privacy.md#service-checks). The filters get **Works with**, which keeps the lines whose last result for that service is that it works (own titles or limited included). Linker must be on to check; the phone apps do not show any of this.

Each line gets one result per service:

| Result | Meaning |
| --- | --- |
| `netflix JP` | works, in that region (when the service says which) |
| `netflix (own titles) US` | works but limited: Netflix shows only its own titles here |
| `claude ✗` | the service refuses this line or its region |
| `gemini ?` | the service answered in a way Linker does not recognise; Linker never guesses |
| `chatgpt ! timeout` | no answer: the line failed or timed out, or the service asked to slow down (`rate_limited`: try again later) |

## On the Policy groups page

Each group has **Check services** beside **Test speed**. It checks the group's lines, those of the groups in it included, with the same results, pacing and limit as `linker node unlock --group` (at most 100 lines), and each member shows its last results as the same tags as on the Lines page. One check runs at a time: while one runs, the group that started it shows **Stop check**.

## Choosing a line for AI services

Check ChatGPT, Claude and Gemini through your lines, then send the AI category through one that works with them: `linker node unlock --group Proxy --target chatgpt --target claude --target gemini`, then `linker site route --category ai --via "node:JP 01"`.

## Not getting lines blocked

Services do not like many quick requests from one address, so Linker spaces the checks out: at most four requests at once, at most two to the same service, 300 to 800 ms apart. A service that answers "too many requests" is not asked again in that run. A result is reused for 6 hours (a failed one for 10 minutes); `--force` asks again, but never about a line and service checked in the last 10 minutes. One check covers at most 100 lines (pick lines with `--node` or `--group`) and runs for at most 10 minutes, one at a time, and Linker must be on. Checking many lines takes a few minutes. The check goes on if the command that started it is stopped or times out: `linker unlock list` shows the results as they come, and `linker unlock cancel` stops it. When a check is stopped or reaches its 10 minutes, what it had not checked yet is not kept. A reload (a subscription or rule update, a network change, and the like) stops a check in progress too; just run it again.

Results belong to where a line goes: when a line's server, port, protocol or chain changes (even under the same name), its results are dropped. A new password keeps them.

## What a check sends

A check visits the services in the list (Netflix, Disney+, YouTube, OpenAI, Anthropic, Google) through the chosen line, directly: not through your rules and not on your open connections. The services see the line's address and a plain browser-like request, nothing of yours: no cookies, accounts or history. Only your nodes are checked, never `DIRECT`, so even a list address whose name points at a private address reaches the node's network, not your computer's or your LAN. See the [privacy policy](privacy.md#service-checks).

## The list of services

The services, and how to read their answers, are a list Linker carries (`internal/unlock/targets.yaml`), so a service that changes its pages can be followed without a new Linker:

```bash
linker unlock update --dry-run   # download Linker's newest list and check it
linker unlock update             # switch to it
linker unlock update --url https://example.com/my-targets.yaml
```

A downloaded list is kept in the Linker data folder (`unlock-targets.yaml`) and held to strict limits: GET or HEAD requests to `https` addresses on port 443 only, a few plain headers, no cookies, at most 30 services and 256 KB, and small regular expressions (no repeat above 100, at most 120 compiled steps each and 2000 for the whole list), so a list cannot make a check slow. A list that breaks them is refused and the one in use stays. `linker unlock list` says which list is in use. The format is described in the [design notes](design-service-unlock.md#3-what-to-check-the-target-list).

Agents use the MCP tools `get_unlock` (the last results) and `check_unlock` (asks the services), or `GET /v1/unlock` and `POST /v1/unlock/check` in the [HTTP API](api.md).
