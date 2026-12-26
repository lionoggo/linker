// "Don't remind me" about browsers skipping Linker, remembered on this
// device. It is forgotten once the system proxy is on again, so turning it
// off later is pointed out again.
const KEY = "linker.bypassDismissed";
const listeners = new Set<() => void>();
let memory = false; // when storage is unavailable

export function bypassDismissed(): boolean {
  try {
    return localStorage.getItem(KEY) === "1";
  } catch {
    return memory;
  }
}

function write(on: boolean) {
  if (on === bypassDismissed()) return;
  memory = on;
  try {
    if (on) localStorage.setItem(KEY, "1");
    else localStorage.removeItem(KEY);
  } catch {
    // storage unavailable: remembered until the page is closed
  }
  listeners.forEach((l) => l());
}

export const dismissBypass = () => write(true);

// seeSystemProxy is told each status: on again ends the dismissal.
export function seeSystemProxy(enabled: boolean | undefined) {
  if (enabled) write(false);
}

export function subscribeBypass(l: () => void) {
  listeners.add(l);
  return () => void listeners.delete(l);
}
