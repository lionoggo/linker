# Design: service availability checks (LNK-80)

Status: approved plan, written down before the code; PR 2 (the engine) refined it where the services' real pages asked for it (marked "Refined"). The implementation is split into the PRs at the end.

Many people pick a line for one service: a Netflix library, YouTube Premium in their country, ChatGPT or Claude that refuse some regions. Clash Verge Rev and similar clients have an "unlock test" that asks each service, through each node, whether it works there and in which region. Linker should answer the same question per line, without disturbing what the person is doing and without getting their nodes blocked by the services it asks.

## 1. What it does

- For chosen lines (one, a group's members, or the lines a filter shows) and chosen services, Linker asks each service through that line whether it is available, and in which region.
- Results are kept per line and service and shown on the Lines page; the CLI, API and MCP read and refresh them.
- Checks run only when asked. Nothing runs on its own: not after a subscription update, not on start.

Results per line and service:

| Status | Meaning |
| --- | --- |
| `available` | the service works through this line (with `region` when the service says which) |
| `partial` | it works but limited; Netflix: only Netflix's own titles |
| `blocked` | the service refuses this line or its region |
| `unknown` | the service answered in a way the check does not recognise |
| `error` | no answer: the line failed, timed out, or the service asked to slow down (`rate_limited`) |

## 2. How a check reaches a service

A new optional core interface, next to `core.Fetcher` and `core.Downloader`:

```go
// Prober is implemented by cores that can make one HTTP request through a
// named outbound (node or group) and report what came back.
type Prober interface {
	Probe(ctx context.Context, outbound string, req ProbeRequest) (ProbeResponse, error)
}

type ProbeRequest struct {
	Method          string            // GET or HEAD
	URL             string            // https only
	Header          map[string]string // allowed names only (section 4)
	FollowRedirects bool              // at most 5, https only
	MaxBody         int64             // 0: 64 KB; at most 1 MB
}

type ProbeResponse struct {
	Status    int
	Header    map[string]string // the response's headers, without cookies
	FinalURL  string
	Body      []byte // capped at MaxBody
	Truncated bool   // the body was longer than MaxBody
}
```

- `core.ValidateProbe` holds every request to section 4 (method, https, port 443, a public host name, the body cap). The cores check it themselves (defence in depth; the Helper too, since it runs as root) and drop headers outside the allowed four. `core.HTTPProbe` is the HTTP side every core shares: its own client, no keep-alive, no cookie jar, no proxy from the environment, redirects followed only when asked and only to addresses a probe may visit (otherwise the redirect itself is the answer).
- Refined: the cap is 1 MB, not 64 KB. Measured in December 2026, the markers a check reads sit deep in the services' pages: YouTube's "not available in your country" about 300 KB into its mobile page, Gemini's region about 830 KB in. Requests that need only the status ask for 4 KB, and the connection is closed after what was read.

- The request is dialled through the named outbound directly, as `Fetch` is today: it does not go through the person's rules, does not use or reuse their connections (no keep-alive, its own client per check), and changes nothing in the configuration. Open connections are not touched.
- sing-box implements it in `internal/core/singbox`; the dual core and the remote core (Linker Helper) pass it on, the latter over its existing control channel like `Fetch` (`/probe`; a Helper from before says it is too old).
- Linker must be on; otherwise the check answers `unavailable` ("turn Linker on first"), as locating nodes does.
- No cookies, no stored credentials, no authorisation: each request starts clean, and responses' cookies are dropped.

## 3. What to check: the target list

The services and how to read their answers are data, not code, so a service that changes its pages can be followed without a release.

A built-in list (`internal/unlock/targets.yaml`, embedded) holds the first services: **Netflix** (full library or own titles only), **Disney+**, **YouTube Premium**, **ChatGPT**, **Claude** and **Gemini**.

```yaml
version: 1
targets:
  - id: netflix
    name: Netflix
    category: streaming          # streaming | ai
    steps:                       # tried in order; the first step whose rules decide, decides
      - request: {url: "https://www.netflix.com/title/81280792"}   # a title licensed from others
        rules:
          - {status: [200], result: available, region: {from: final_url, pattern: "netflix\\.com/([a-z]{2})(?:-[a-z]{2})?/title"}}
          - {status: [404], next: true}                            # not licensed here: try an own title
          - {status: [403], result: blocked}
      - request: {url: "https://www.netflix.com/title/80018499"}   # a Netflix original
        rules:
          - {status: [200], result: partial}
          - {status: [403, 404], result: blocked}
    region:                      # when a rule above found none
      - {request: {url: "https://www.netflix.com/"}, from: body, pattern: "\"countryCode\":\"([A-Z]{2})\""}
```

The example shows the format; `internal/unlock/targets.yaml` holds the rules Linker uses for each service, with the reasons in comments.

- A request has `url` and may set `method` (`GET`, the default, or `HEAD`), `header` (section 4), `follow_redirects` and `max_body` (bytes; default 64 KB, at most 1 MB).
- A rule matches when every condition it gives holds: `status` (list), `body` (a regular expression on what was read), `header` (`{name, pattern}`), `location` or `final_url` (expressions), and refined: `complete: true` (the whole body was read, so a rule after one that looks for a "not available" marker can trust its absence). It sets `result` (`available`, `partial`, `blocked`, `unknown`, or `rate_limited`: the service's own "slow down") and, with `available`, `partial` or `blocked`, may take `region` (`{from: body | final_url | location | header, name?, pattern}`: the first non-empty group of the pattern); or it says `next` to go on to the next step. The first rule that matches decides; a step where none matches is `unknown`.
- `region` lookups (at most 3, each `{request, from, name?, pattern}`) run in order when a working result has no region yet.
- Services that refuse by region use a region list. The region comes from a rule or a lookup (for the AI services, the service's own `/cdn-cgi/trace`, `loc=`). With `supported_regions`, a region outside the list is `blocked`. Refined: a list may give `blocked_regions` instead (a region in it is `blocked`), the safer form when the service's own answer (a redirect, an error code) already catches most refusals and its list of where it works is long and changes often: a wrong long list says `blocked` where the service works. With either list and no region found, the result is `unknown`.
- Whatever matches no rule is `unknown`; Linker never guesses.
- Regions are ISO 3166 codes in capitals; a service that says two lowercase letters, `UK` or three letters (Gemini: `USA`) is read as such.
- `category` is `streaming`, `ai` or `other`.

**Updating the list.** `linker unlock update` (and the API) downloads a newer list:

- Default address: this repository's raw `internal/unlock/targets.yaml` on `main`. It can be set to another address, which must be `https`.
- At most 256 KB, read strictly: unknown keys, a different `version`, an invalid expression, or anything section 4 does not allow, and the whole list is refused, keeping the one in use.
- Kept in the Linker home (`unlock-targets.yaml`, 0600). When it is missing or unreadable, the built-in list is used. `linker unlock list` says which list is in use and its date.

## 4. Limits on what a list may make Linker do

A list from the network decides which addresses Linker visits through the person's lines, so it is held to what a check needs and no more:

- Methods: `GET` and `HEAD` only. No request bodies.
- URLs: `https` only, a host name (no IP addresses, no `localhost`, no private or link-local names), port 443. Redirects are followed only to `https` and at most 5 times.
- Headers: only `User-Agent`, `Accept`, `Accept-Language` and `Referer`. No `Cookie`, `Authorization` or any other.
- At most 8 steps per service, 16 rules per step, 3 region lookups per service, 30 services per list, 300 regions per region list, 1 MB read per answer (64 KB unless the request asks for more; section 2), 10 s per request. Header values are one line of at most 512 bytes.
- Regular expressions are Go's (RE2: no catastrophic backtracking), at most 512 bytes each. Their compiled size is bounded too, since RE2's time grows with the program's size times the text's: no repeat above `{100}`, at most 120 compiled instructions per expression and 2000 across a list (the built-in list uses at most 42 and about 860).
- A host name is checked as a name: one that resolves to a private address (a `nip.io`-style name) cannot be caught that way. Every request is dialled through the chosen node, so such a name reaches the node's network, not this computer's; and only nodes are checked, never `DIRECT`.

The built-in list obeys the same limits; a test checks it.

## 5. Not getting lines blocked

The services do not like many quick requests from one address. Linker spaces them out:

- At most 4 requests at once overall, and at most 2 at once to the same service, with 300–800 ms (random) between two requests to the same service.
- A service that answers `429` (or the target's own "slow down" rule) is not asked again in that run; its remaining checks report `error` with `rate_limited` ("try again later").
- A result is reused for 6 hours. Checking again before that needs `force`, and even then a line and service checked in the last 10 minutes are not asked again (the cached result comes back). Refined: a failed check (`error`) is reused only for those 10 minutes, so it is asked again soon, but not at once.
- One run checks at most 100 lines; more are refused with a clear error. One run at a time: a second one while a check runs is `unavailable` (try again), so two runs do not double the pace a service sees.
- One run takes at most 10 minutes. It runs on its own, not on the request: if the caller goes away (a 100-line run can outlast a client's timeout), it goes on and keeps its results as they come (`GET /v1/unlock` shows them, with `running`). `POST /v1/unlock/cancel` stops it. When it is stopped or reaches the limit, what it has not checked is `canceled` and not kept; the engine looks at the run's end before each step, rule and region lookup, so it stops at once.
- A request waits for the service's next slot without holding one of the four overall slots, then takes one; it books the service's next start only when it really starts (if another request of the service started first, it gives the slot back and waits again), so requests that waited do not bunch up. Tests set the engine's clock, wait and randomness.

## 6. Results and cache

`unlock.json` in the Linker home (0600): for each line and service, `status`, `region`, `checked_at` and, for errors, a short `error` (the kind of failure: `rate_limited`, `timeout`, `failed`; never an address or a secret) and, with `failed`, a `cause` (where it broke down: `core`, `dns`, `connect`, `tls`, `closed`, `http`, `request` or `other`, sorted from the error's type and a few fixed phrases; the error's text is never kept), and where the downloaded list in use came from and when. Results for lines that no longer exist are dropped when the file is next written, and so are those of a line whose destination changed (same name, another protocol, server, port or chain): the file keeps a fingerprint of each line (a hash of those, never a secret), compared on every read and check. It survives restarts. A stopped run's unfinished checks (`canceled`) are not kept.

The diagnostics report (`GET /v1/diagnostics`) carries only counts and the time of the latest check (`unlock`: the list built in or downloaded, services, lines and results kept, how many are `rate_limited` or errors, `last_check`): never a line's name, a region or a per-line result.

## 7. API, CLI, MCP

| | |
| --- | --- |
| `GET /v1/unlock` | the services (`targets`: `id`, `name`, `category`), the list in use (`list`: `source`, `builtin` or the address, down to its host unless it is Linker's own; `updated`), and the cached results by line (`results`): `{line: {service: {status, region?, checked_at, error?}}}`, and `running` while a check runs |
| `POST /v1/unlock/check` | `{"nodes"?, "group"?, "targets"?, "force"?, "dry_run"?}` (nodes, or a group's members with nested groups followed, else every line; targets default to all). Runs the checks and returns the `results` of those lines, `checked` (pairs asked now), `skipped` (`{line: [service]}`, cached and not due), `rate_limited` services and `canceled` (stopped or at the 10-minute limit). A dry run asks nothing and returns `pending` (`{line: [service]}`, what would be asked) and `skipped`. `unavailable` when Linker is off or a check runs, `invalid` for more than 100 lines |
| `POST /v1/unlock/cancel` | stops the check under way: `{"canceled"}` |
| `POST /v1/unlock/update` | `{"url"?, "dry_run"?}`: download and switch to a newer list (section 3), or say why it was refused (`invalid`; the list in use stays). Without `url`: the address used last, else the default |

- CLI: `linker node unlock [--node X]… [--group G] [--target netflix]… [--force] [--dry-run]`, `linker unlock list [--node X]…`, `linker unlock cancel`, `linker unlock update [--url] [--dry-run]`. Output: one line per node, its services and regions.
- MCP: `get_unlock` (cached results), `check_unlock` (runs checks, or previews them with `dry_run`; the description says it asks third-party services through the chosen lines, and to check only what the person asked about) and `cancel_unlock`.
- `GET /v1/nodes` does not change; the Lines page reads `GET /v1/unlock`.
- Phone apps: the daemon embedded in the iOS and Android apps reports `status.features.unlock=false`, and the `/v1/unlock` endpoints answer `unsupported` there; desktops report `true`.

## 8. Lines page

- Each line shows the services it was checked for as small tags: "Netflix US", "Netflix · own titles", "ChatGPT", with the same quiet style as the existing source tags. A blocked service is shown struck or dimmed ("Claude ✗"); hover gives the time of the check. Lines never checked show nothing.
- A **Check services** action in the toolbar checks the lines the current filter shows (all services), with progress, and can be stopped.
- The first time it is used, one line under the toolbar says that checking visits these services through the selected lines (no dialog). It is remembered on this device.
- The filters get "Works with: service", which keeps lines whose last result for that service is `available` or `partial`.

## 9. Privacy

- A check visits the services in the list (Netflix, Disney+, YouTube, OpenAI, Anthropic, Google) through the chosen lines. The services see the line's address and a plain browser-like request, nothing of the person's: no cookies, accounts or history.
- Updating the list contacts the list address (by default GitHub) directly, like updating a rule list.
- `docs/privacy.md` gets a section saying this, and the Lines page's one-line note links to it.

## 10. Tests

- Offline only. The engine is tested against `httptest` servers (`internal/unlock/unlocktest`: a TLS server per line, reached through `core.HTTPProbe`) that answer as each service does in each case (available with region, own titles only, blocked, redirect to an "unavailable" page, `429`, a timeout, an unrecognised page). The built-in list runs against those fixtures.
- Daemon tests use a fake `Prober` that sends each request to those servers; they cover limits (concurrency, spacing, `429` stopping a service, cache and `force`, the 10-minute floor, 100 lines), the cache file mode, and that a refused list keeps the old one.
- `internal/core/singbox`: `Probe` through a direct outbound to a local server (headers allowed and dropped, redirects, body cap).
- The list loader: every limit in section 4, and the built-in list passing them.
- ui-smoke: tags shown from cached results, the first-use note once, the filter, and no sideways scrolling at 860 and 1100.

## 11. Implementation (one PR each)

1. This document.
2. `core.Prober` (sing-box, dual, remote), `internal/unlock` (list, loader, engine, limits, cache), the daemon service, API, CLI, MCP, docs (`api.md`, `privacy.md`, a user section), tests.
3. The Lines page: tags, Check services with progress and the first-use note, the filter, i18n, ui-smoke, screenshots.
