#!/usr/bin/env python3
"""Filter GitHub issue events and send one credential-safe myco webhook call."""

import argparse
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

REPOSITORY = "chenhg5/linker"
RECIPIENT = "cloud-19-claude-vtiw"
IGNORED_LOGINS = {"chenhg5"}
INTERNAL_ASSOCIATIONS = {"OWNER", "MEMBER", "COLLABORATOR"}
GENERATED = re.compile(
    r"(?:\bgenerated\s+(?:by|with)\b.{0,160}|\bco-authored-by\s*:.{0,80})"
    r"\b(?:claude(?:\s+code)?|codex|copilot|myco|gemini(?:\s+cli)?|cursor|kiro|antigravity)\b",
    re.IGNORECASE | re.DOTALL,
)
MAX_PAYLOAD_BYTES = 16_000  # The myco webhook endpoint accepts at most 16 KiB.


class WatchError(Exception):
    """An operator-safe error; never include credentials or remote response text."""


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise WatchError("Webhook redirect refused; inspect the configured HTTPS endpoint")


def credentials(url, secret):
    parsed = urllib.parse.urlsplit(url)
    if (parsed.scheme != "https" or not parsed.hostname or parsed.username
            or parsed.password or parsed.query or parsed.fragment
            or not re.fullmatch(r"/hooks/aut_[a-z0-9]+", parsed.path)):
        raise WatchError("Set a valid HTTPS myco /hooks/aut_... URL without query credentials")
    if not secret or len(secret) > 4096 or any(c in secret for c in "\r\n"):
        raise WatchError("Set a valid webhook secret in LINKER_ISSUE_WEBHOOK_SECRET")
    return url, secret


def actor(user):
    login = user.get("login", "") if isinstance(user, dict) else ""
    if not isinstance(login, str) or not re.fullmatch(r"[A-Za-z0-9_\-\[\]]{1,100}", login):
        raise WatchError("GitHub actor login is missing or invalid")
    return login


def issue_change(event_name, event):
    """Comments are external-only; new/reopened issues include owner-created issues."""
    if event.get("repository", {}).get("full_name", "").lower() != REPOSITORY:
        return None
    if event_name == "workflow_dispatch":
        test = event.get("inputs", {}).get("test_notification", False)
        if test not in (True, "true"):
            return None
        return {
            "kind": "联调测试（无需处理真实 issue）", "number": 0,
            "title": "Linker issue watcher delivery test",
            "url": f"https://github.com/{REPOSITORY}/issues",
            "author": actor(event.get("sender")), "event_id": "manual-test",
        }
    issue = event.get("issue") or {}
    if "pull_request" in issue or issue.get("state") != "open":
        return None
    number = issue.get("number")
    if type(number) is not int or number <= 0:
        raise WatchError("GitHub issue number is missing or invalid")
    title = issue.get("title")
    if not isinstance(title, str) or not title.strip() or len(title) > 1024:
        raise WatchError("GitHub issue title is missing or oversized")
    change = {"number": number, "title": title,
              "url": f"https://github.com/{REPOSITORY}/issues/{number}"}
    action = event.get("action")
    if event_name == "issues" and action in ("opened", "reopened"):
        change.update(kind="新 issue" if action == "opened" else "重新打开 issue",
                      author=actor(issue.get("user") if action == "opened" else event.get("sender")),
                      event_id=f"issue:{number}:{action}:{issue.get('updated_at', '')}")
        return change
    if event_name != "issue_comment" or action != "created":
        return None
    comment = event.get("comment") or {}
    user = comment.get("user") or {}
    login = actor(user)
    if (login.lower() in IGNORED_LOGINS or user.get("type") != "User"
            or login.lower().endswith("[bot]")
            or comment.get("author_association", "").upper() in INTERNAL_ASSOCIATIONS
            or GENERATED.search(comment.get("body") or "")):
        return None
    cid = comment.get("id")
    if type(cid) is not int or cid <= 0:
        raise WatchError("GitHub comment id is missing or invalid")
    change.update(kind="新评论", author=login, event_id=f"comment:{cid}",
                  url=change["url"] + f"#issuecomment-{cid}")
    return change


def payload(events):
    # A detection batch can contain several events: deduplicate it and POST once.
    changes = {}
    for name, event in events:
        if not isinstance(event, dict):
            raise WatchError("GitHub event must be a JSON object")
        change = issue_change(name, event)
        if change:
            changes[change["event_id"]] = change
    if not changes:
        return None
    value = {"repository": REPOSITORY, "changes": list(changes.values())}
    data = json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode()
    if len(data) > MAX_PAYLOAD_BYTES:
        raise WatchError("Detection batch exceeds the webhook limit; no partial notification sent")
    return data


def send(data, url, secret, *, opener=None, run_id=""):
    url, secret = credentials(url, secret)
    req = urllib.request.Request(url, data=data, method="POST", headers={
        "Authorization": "Bearer " + secret, "Content-Type": "application/json",
        "User-Agent": "linker-issue-watch", "X-Request-Id": "linker-issues-" + run_id,
    })
    try:
        with (opener or urllib.request.build_opener(NoRedirect())).open(req, timeout=30) as response:
            # A 202 alone can contain outcome=failed/skipped: require a task receipt.
            raw = response.read(64 * 1024 + 1)
            if len(raw) > 64 * 1024:
                raise WatchError("Oversized webhook response; inspect the automation run")
            result = json.loads(raw)
    except urllib.error.HTTPError as error:
        raise WatchError(f"Webhook returned HTTP {error.code}; inspect before retrying") from None
    except (OSError, TimeoutError, ValueError) as error:
        raise WatchError("Webhook receipt unavailable; inspect automation runs before retrying") from None
    run = result.get("run", {}) if isinstance(result, dict) else {}
    message = run.get("message_id", "")
    if run.get("outcome") != "sent" or not re.fullmatch(r"msg_[a-z0-9]+", message):
        raise WatchError("Webhook did not confirm a sent task; inspect its automation run")
    return message


def notify(events, *, env=None, opener=None, dry_run=False):
    data = payload(events)
    if data is None:
        print("No qualifying Linker issue activity; no task sent.")
        return None
    if dry_run:
        print(data.decode())  # Public issue metadata only, no comment bodies or credentials.
        return None
    env = os.environ if env is None else env
    message = send(data, env.get("LINKER_ISSUE_WEBHOOK_URL", ""),
                   env.get("LINKER_ISSUE_WEBHOOK_SECRET", ""), opener=opener,
                   run_id=env.get("GITHUB_RUN_ID", ""))
    print(f"Sent {len(json.loads(data)['changes'])} change(s) to {RECIPIENT}: {message}")
    return message


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dry-run", action="store_true", help="Preview public metadata without sending")
    parser.add_argument("--event-name", default=os.environ.get("GITHUB_EVENT_NAME"))
    parser.add_argument("--event-path", default=os.environ.get("GITHUB_EVENT_PATH"))
    parser.add_argument("--batch", help="JSON array of {event_name, payload}; combine one detection batch")
    args = parser.parse_args()
    try:
        if args.batch:
            batch = json.loads(Path(args.batch).read_text())
            if not isinstance(batch, list) or any(
                    not isinstance(row, dict) or not isinstance(row.get("event_name"), str)
                    or not isinstance(row.get("payload"), dict) for row in batch):
                raise WatchError("Batch must contain event_name and payload objects")
            events = [(row["event_name"], row["payload"]) for row in batch]
        else:
            if not args.event_name or not args.event_path:
                raise WatchError("Provide GITHUB_EVENT_NAME and GITHUB_EVENT_PATH")
            event = json.loads(Path(args.event_path).read_text())
            events = [(args.event_name, event)]
        notify(events, dry_run=args.dry_run)
    except (WatchError, OSError, ValueError):
        # Never print exceptions from HTTP/subprocesses: they may contain credentials.
        # WatchError strings above are fixed operator-safe diagnostics.
        error = sys.exc_info()[1]
        print(str(error) if isinstance(error, WatchError) else "Cannot read valid GitHub event JSON", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
