import { syncGlass } from "./glass";

// Appearance: follow the system, or force light or dark. Remembered on this
// device; applied before the first paint (see main.tsx).
export type Theme = "system" | "light" | "dark";

export function getTheme(): Theme {
  try {
    const v = localStorage.getItem("linker.theme");
    if (v === "light" || v === "dark") return v;
  } catch {
    // storage unavailable
  }
  return "system";
}

export function applyTheme(t: Theme) {
  const root = document.documentElement;
  if (t === "system") root.removeAttribute("data-theme");
  else root.setAttribute("data-theme", t);
  syncGlass();
}

export function setTheme(t: Theme) {
  try {
    localStorage.setItem("linker.theme", t);
  } catch {
    // storage unavailable
  }
  applyTheme(t);
}

// Accent colour on top of the black, white and grey base. Linker keeps the
// choice (status.accent, set with PATCH /v1/settings), so the app and the
// LAN web UI share it; localStorage only caches it, to paint the right
// colour before the first status arrives. The swatches show each colour
// as it is in light and in dark mode (index.css has the same values).
export type Accent = "mist" | "sage" | "mint" | "clay" | "mono";
export const accents: { id: Accent; light: string; dark: string }[] = [
  { id: "mist", light: "95 115 134", dark: "152 174 198" },
  { id: "sage", light: "94 118 101", dark: "150 182 158" },
  { id: "mint", light: "83 119 116", dark: "142 186 180" },
  { id: "clay", light: "138 105 88", dark: "212 170 148" },
  { id: "mono", light: "var(--fg)", dark: "var(--fg)" },
];

const accentKey = "linker.accent";
// Set once this browser's own choice (from before Linker kept it) has been
// handed to Linker, or Linker already had one: from then on Linker wins.
const migratedKey = "linker.accent.migrated";

export function isAccent(v: unknown): v is Accent {
  return accents.some((a) => a.id === v);
}

function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null; // storage unavailable
  }
}

function write(key: string, v: string) {
  try {
    localStorage.setItem(key, v);
  } catch {
    // storage unavailable
  }
}

export function getAccent(): Accent {
  const v = read(accentKey);
  return isAccent(v) ? v : "mist";
}

export function applyAccent(a: Accent) {
  const root = document.documentElement;
  if (a === "mist") root.removeAttribute("data-accent");
  else root.setAttribute("data-accent", a);
}

// showAccent paints a and caches it for the next start.
export function showAccent(a: Accent) {
  write(accentKey, a);
  applyAccent(a);
}

// While a choice made here is on its way to Linker, the status may still
// say the old colour: do not paint that back.
let saving = 0;

// chooseAccent paints a at once and saves it in Linker; on failure the
// colour Linker has comes back and the error is thrown.
export async function chooseAccent(a: Accent, save: (a: Accent) => Promise<unknown>, previous: Accent) {
  saving++;
  showAccent(a);
  try {
    await save(a);
    write(migratedKey, "1");
  } catch (e) {
    showAccent(previous);
    throw e;
  } finally {
    saving--;
  }
}

// syncAccent follows Linker's accent from the status (every open window
// polls it, so a change made elsewhere shows within a poll). The first
// time, a colour this browser chose before Linker kept the setting is
// handed to Linker, unless Linker already has one: then Linker's wins.
export function syncAccent(status: { accent?: string; accent_chosen?: boolean } | undefined, save: (a: Accent) => Promise<unknown>) {
  if (!status || status.accent === undefined || saving > 0) return; // older Linker: keep this browser's
  if (read(migratedKey) !== "1") {
    const mine = read(accentKey);
    if (!status.accent_chosen && isAccent(mine)) {
      // Mark first so two windows starting together send it once.
      write(migratedKey, "1");
      chooseAccent(mine, save, mine).catch(() => write(migratedKey, ""));
      return;
    }
    write(migratedKey, "1");
  }
  const a = isAccent(status.accent) ? status.accent : "mist";
  if (a !== getAccent() || (document.documentElement.getAttribute("data-accent") ?? "mist") !== a) showAccent(a);
}
