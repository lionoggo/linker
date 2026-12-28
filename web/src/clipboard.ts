// copyText puts text on the clipboard; WebViews without clipboard
// permission fall back to a selection copy. It reports success.
//
// The text may be a promise (fetched on click). WebKit (WKWebView on
// macOS, Safari) lets a page write the clipboard only during the user's
// click, which an await ends, so the write must start before the text is
// there: a ClipboardItem whose value is a promise, handed over in the
// same task as the click. Where that is not supported, the text is
// awaited and written as before. If the promise fails, its own error is
// thrown, not a copy failure.
export async function copyText(text: string | Promise<string>): Promise<boolean> {
  if (typeof text !== "string") {
    let written: Promise<void> | undefined;
    try {
      if (typeof ClipboardItem !== "undefined" && navigator.clipboard?.write) {
        const blob = text.then((s) => new Blob([s], { type: "text/plain" }));
        blob.catch(() => {}); // a failed fetch is reported below
        written = navigator.clipboard.write([new ClipboardItem({ "text/plain": blob })]);
        written.catch(() => {}); // awaited below, after the text
      }
    } catch {
      written = undefined; // no promise values in a ClipboardItem here
    }
    const s = await text; // throws the fetch's own error
    if (written) {
      try {
        await written;
        return true;
      } catch {
        // refused: try the plain ways below
      }
    }
    return copyText(s);
  }
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand("copy");
    ta.remove();
    return ok;
  }
}
