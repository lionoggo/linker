import { api } from "./api";

// In the desktop app the window shows Linker's pages only: it has no
// address bar or back button, so a web page loaded in it could not be left,
// and its web view opens no new windows. keepWindowOnLinker sends links to
// other sites to the person's browser, and ignores links and files dropped
// on the page, which would load in it.
export function keepWindowOnLinker(): () => void {
  const click = (e: MouseEvent) => {
    if (e.defaultPrevented || (e.type === "auxclick" && e.button !== 1)) return;
    const a = e.target instanceof Element ? e.target.closest<HTMLAnchorElement>("a[href]") : null;
    if (!a || a.hasAttribute("download") || !/^https?:$/.test(a.protocol) || a.origin === location.origin) return;
    e.preventDefault();
    void api.openInBrowser(a.href).catch(() => undefined);
  };
  const drop = (e: DragEvent) => {
    if (e.defaultPrevented) return;
    const el = e.target instanceof Element ? e.target.closest("input, textarea") : null;
    const file = !!e.dataTransfer?.types.includes("Files");
    // Text dropped into a field, and a file onto a file field, work as usual.
    if (el && (!file || (el instanceof HTMLInputElement && el.type === "file"))) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "none";
  };
  window.addEventListener("click", click);
  window.addEventListener("auxclick", click);
  window.addEventListener("dragover", drop);
  window.addEventListener("drop", drop);
  return () => {
    window.removeEventListener("click", click);
    window.removeEventListener("auxclick", click);
    window.removeEventListener("dragover", drop);
    window.removeEventListener("drop", drop);
  };
}
