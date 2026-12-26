import { useEffect, useRef, useState } from "react";
import { useT } from "../../i18n";

// A group can have thousands of lines: drawing them all at once freezes the
// page. Lists here draw a page of them, and the next ones as the end comes
// into view.
const PAGE = 120;

// usePaged says how many of total to draw. key names what is listed (the
// search, say): another one starts from the first page again.
export function usePaged(total: number, key: string): { n: number; left: number; more: () => void } {
  const [at, setAt] = useState({ key, n: PAGE });
  const n = at.key === key ? at.n : PAGE;
  return { n, left: Math.max(0, total - n), more: () => setAt({ key, n: n + PAGE }) };
}

// MoreButton ends such a list: it asks for more once scrolled into view,
// or when pressed.
export function MoreButton({ left, more }: { left: number; more: () => void }) {
  const { t } = useT();
  const ref = useRef<HTMLButtonElement>(null);
  const moreRef = useRef(more);
  moreRef.current = more;
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    // Made anew after each page, so a button still in view asks again.
    const io = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && moreRef.current());
    io.observe(el);
    return () => io.disconnect();
  }, [left]);
  if (left <= 0) return null;
  return (
    <button ref={ref} type="button" className="col-span-full h-8 px-2 text-[12px] text-accent2 hover:underline" onClick={more} data-group-more>
      {t("grp.more", { n: left })}
    </button>
  );
}
