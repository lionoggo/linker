import { memo, useLayoutEffect, useRef } from "react";
import { cutMiddle } from "../format";

// One observer of each kind serves every name on the page.
const fits = new WeakMap<Element, () => void>();
let sizes: ResizeObserver | undefined;
let views: IntersectionObserver | undefined;
const sizeWatch = () => (sizes ??= new ResizeObserver((es) => es.forEach((e) => fits.get(e.target)?.())));
// A name in view is measured (observing its size says so at once), and no
// longer once it is out of view.
const viewWatch = () => (views ??= new IntersectionObserver((es) => es.forEach((e) => (e.isIntersecting ? sizeWatch().observe(e.target) : sizeWatch().unobserve(e.target)))));

// MiddleCut is a name on one line (or on at most the given lines) that loses
// its middle, not its end, when it is too long. CSS cuts only the end, so the text is measured here. The
// width must come from the layout around it (flex-1, w-full), not the text.
// The tooltip has the whole name, and screen readers say all of it.
// lazy is for long lists: a name is measured only when it comes into view;
// until then what does not fit is hidden, so give several lines a max height.
export const MiddleCut = memo(function MiddleCut({ text, lines = 1, lazy, className = "" }: { text: string; lines?: number; lazy?: boolean; className?: string }) {
  const box = useRef<HTMLSpanElement>(null);
  const seen = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const el = box.current;
    const out = seen.current;
    if (!el || !out) return;
    const write = (s: string) => {
      if (out.textContent !== s) out.textContent = s;
    };
    let last = 0;
    const fit = () => {
      const width = el.getBoundingClientRect().width;
      if (!width || width === last) return; // not shown, or as wide as before
      last = width;
      write(
        cutMiddle(text, (s) => {
          write(s);
          if (out.getBoundingClientRect().width > width) return false;
          return new Set(Array.from(out.getClientRects(), (r) => Math.round(r.top))).size <= lines;
        }),
      );
      // Without a tooltip of its own, the one around it shows.
      if (out.textContent === text) el.removeAttribute("title");
      else el.title = text;
    };
    fits.set(el, fit);
    write(text);
    if (lazy) viewWatch().observe(el);
    else {
      fit();
      sizeWatch().observe(el);
    }
    return () => {
      views?.unobserve(el);
      sizes?.unobserve(el);
      fits.delete(el);
    };
  }, [text, lines, lazy]);
  return (
    <span ref={box} data-cut dir="auto" className={`relative overflow-hidden ${lines > 1 ? "break-words" : "whitespace-nowrap"} ${className}`}>
      {/* No children: the effect above writes the text, React leaves it alone. */}
      <span ref={seen} aria-hidden="true" />
      <span className="sr-only">{text}</span>
    </span>
  );
});
