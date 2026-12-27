// The glass sidebar of the macOS app (cmd/linker-app/glass_darwin.go). The
// choice is remembered here, off unless turned on; the app answers whether it
// offers it (macOS 26 or later) and whether it shows. Elsewhere there is no
// one to answer: no switch, and the page stays solid.
export type GlassState = { available: boolean; clear: boolean; held: "" | "transparency" | "contrast" | "unavailable" };

const key = "linker.glass";
const none: GlassState = { available: false, clear: false, held: "" };

type Bridge = { postMessage(m: string): void };
function bridge(): Bridge | undefined {
  if (typeof window === "undefined") return undefined;
  return (window as { webkit?: { messageHandlers?: { external?: Bridge } } }).webkit?.messageHandlers?.external;
}

export function getGlass(): boolean {
  try {
    return localStorage.getItem(key) === "1";
  } catch {
    return false; // storage unavailable
  }
}

let state = none;
let wanted: boolean | undefined; // read once; kept if storage is unavailable
const listeners = new Set<() => void>();

const glassWanted = () => (wanted ??= getGlass());

// What Settings shows: the app's last answer and the choice. The same object
// until one of them changes (useSyncExternalStore).
let snapshot = { ...none, wanted: false };
export function getGlassSnapshot() {
  const on = glassWanted();
  if (snapshot.wanted !== on || snapshot.available !== state.available || snapshot.held !== state.held || snapshot.clear !== state.clear)
    snapshot = { ...state, wanted: on };
  return snapshot;
}

export function onGlass(f: () => void) {
  listeners.add(f);
  return () => void listeners.delete(f);
}

function paint(clear: boolean) {
  document.documentElement.toggleAttribute("data-glass", clear);
}

let listening = false;

// syncGlass tells the app what is wanted and in which theme. It runs at
// start, on every theme change and when the choice or the system's
// accessibility settings change.
export function syncGlass() {
  const app = bridge();
  if (!app) return;
  if (!listening) {
    listening = true;
    window.addEventListener("linker-glass", (e) => {
      state = (e as CustomEvent<GlassState>).detail;
      paint(state.clear && glassWanted());
      listeners.forEach((f) => f());
    });
    window.addEventListener("linker-glass-recheck", syncGlass);
    // Before the first paint, so that a sidebar left on glass does not
    // start solid; the answer corrects it.
    paint(glassWanted());
  }
  const theme = document.documentElement.getAttribute("data-theme") ?? "system";
  app.postMessage(`linker-glass:${glassWanted() ? 1 : 0}:${theme}`);
}

export function setGlass(on: boolean) {
  wanted = on;
  try {
    localStorage.setItem(key, on ? "1" : "0");
  } catch {
    // storage unavailable
  }
  if (!on) paint(false);
  listeners.forEach((f) => f());
  syncGlass();
}
