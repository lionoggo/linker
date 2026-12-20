import { useEffect } from "react";

// The mode to return to after a pause (rule or global): the page keeps
// it up to date whichever cards it shows, the connection card's button
// goes back to it.
const KEY = "linker.lastMode";

export function lastMode(): "rule" | "global" {
  try {
    return localStorage.getItem(KEY) === "global" ? "global" : "rule";
  } catch {
    return "rule";
  }
}

export function useTrackLastMode(mode: string | undefined) {
  useEffect(() => {
    if (mode === "rule" || mode === "global") {
      try {
        localStorage.setItem(KEY, mode);
      } catch {
        /* fine without it */
      }
    }
  }, [mode]);
}
