import { useLayoutEffect, useRef } from "react";
import { cutMiddle } from "../format";

// MiddleCut is a name on one line (or on at most the given lines) that loses
// its middle, not its end, when it is too long. CSS cuts only the end, so the text is measured here. The
// width must come from the layout around it (flex-1, w-full), not the text.
// The tooltip has the whole name, and screen readers say all of it.
export function MiddleCut({ text, lines = 1, className = "" }: { text: string; lines?: number; className?: string }) {
  const box = useRef<HTMLSpanElement>(null);
  const seen = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const el = box.current;
    const out = seen.current;
    if (!el || !out) return;
    const fit = () => {
      const width = el.getBoundingClientRect().width;
      if (!width) return; // not shown
      out.textContent = cutMiddle(text, (s) => {
        out.textContent = s;
        if (out.getBoundingClientRect().width > width) return false;
        return new Set(Array.from(out.getClientRects(), (r) => Math.round(r.top))).size <= lines;
      });
      el.title = out.textContent === text ? "" : text;
    };
    fit();
    const ro = new ResizeObserver(fit);
    ro.observe(el);
    return () => ro.disconnect();
  }, [text, lines]);
  return (
    <span ref={box} data-cut dir="auto" className={`relative overflow-hidden ${lines > 1 ? "break-words" : "whitespace-nowrap"} ${className}`}>
      {/* No children: the effect above writes the text, React leaves it alone. */}
      <span ref={seen} aria-hidden="true" />
      <span className="sr-only">{text}</span>
    </span>
  );
}
