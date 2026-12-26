type AppWindow = {
  chrome?: { webview?: { postMessage?: (m: string) => void } };
  webkit?: { messageHandlers?: { external?: { postMessage?: (m: string) => void } } };
};

let told = false;

// tellAppReady tells the desktop app (Wails) that this page listens. Until
// then it keeps what it sends to the window, such as "open the Rules page"
// from the tray menu, a notification or a linker:// link, and never runs
// it. Wails' own runtime script does this; we do not load that script. In
// a browser there is nobody to tell.
export function tellAppReady() {
  if (told) return;
  told = true;
  const w = window as unknown as AppWindow;
  const win = w.chrome?.webview;
  const handler = w.webkit?.messageHandlers?.external;
  if (win?.postMessage) win.postMessage("wails:runtime:ready");
  else handler?.postMessage?.("wails:runtime:ready");
}
