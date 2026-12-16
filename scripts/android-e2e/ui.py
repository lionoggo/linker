"""Finds a text on the emulator's screen (uiautomator dump) and taps it.

    python3 ui.py tap TEXT [TEXT...]     tap the first node showing one of the texts
    python3 ui.py has TEXT [TEXT...]     exit 0 if one of the texts is on screen
    python3 ui.py hold TEXT [TEXT...]    long-press it (a launcher icon's menu)
"""
import re
import subprocess
import sys
import xml.etree.ElementTree as ET


def dump():
    # uiautomator waits for the screen to go idle; give up after a while
    # rather than hang the run (the caller retries).
    try:
        subprocess.run(["adb", "shell", "uiautomator", "dump", "/sdcard/ui.xml"],
                       capture_output=True, timeout=15)
        out = subprocess.run(["adb", "exec-out", "cat", "/sdcard/ui.xml"],
                             capture_output=True, timeout=15).stdout
    except subprocess.TimeoutExpired:
        print("ui.py: uiautomator dump timed out", file=sys.stderr)
        return None
    try:
        return ET.fromstring(out)
    except ET.ParseError:
        return None


def find(root, texts):
    if root is None:
        return None
    for node in root.iter("node"):
        if node.get("text") in texts or node.get("content-desc") in texts:
            return node
    return None


def center(node):
    x1, y1, x2, y2 = map(int, re.findall(r"\d+", node.get("bounds")))
    return str((x1 + x2) // 2), str((y1 + y2) // 2)


def tap(node):
    subprocess.run(["adb", "shell", "input", "tap", *center(node)], check=True)


def hold(node):
    x, y = center(node)
    subprocess.run(["adb", "shell", "input", "swipe", x, y, x, y, "1200"], check=True)


def screen():
    """The screen, after dismissing a system "isn't responding" dialog (a
    slow emulator's launcher, not the app under test) with Wait."""
    root = dump()
    for _ in range(3):
        if root is None or not any((n.get("text") or "").endswith("isn't responding") for n in root.iter("node")):
            return root
        wait = find(root, ["Wait"])
        if wait is None:
            return root
        print("ui.py: dismissed an \"isn't responding\" dialog", file=sys.stderr)
        tap(wait)
        root = dump()
    return root


def main():
    cmd, texts = sys.argv[1], sys.argv[2:]
    node = find(screen(), texts)
    if node is None:
        sys.exit(1)
    if cmd == "tap":
        tap(node)
    elif cmd == "hold":
        hold(node)


if __name__ == "__main__":
    main()
