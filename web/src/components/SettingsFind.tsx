import { Children, createContext, isValidElement, useContext, type ReactNode } from "react";
import { finds } from "../settingsFind";

// What is typed in Settings' search, and the names of the tab and group a row is
// in, which counts as the row's words too.
const Find = createContext({ q: "", section: "" });

export function FindProvider({ q, children }: { q: string; children: ReactNode }) {
  return <Find.Provider value={{ q, section: "" }}>{children}</Find.Provider>;
}

export function FindSection({ text, children }: { text: string; children: ReactNode }) {
  const { q } = useContext(Find);
  return <Find.Provider value={{ q, section: text }}>{children}</Find.Provider>;
}

// textOf is the text in a node, for hints made of several parts.
function textOf(n: ReactNode): string {
  return Children.toArray(n)
    .map((c) => (typeof c === "string" || typeof c === "number" ? String(c) : isValidElement<{ children?: ReactNode }>(c) ? textOf(c.props.children) : ""))
    .join(" ");
}

// useFound: whether the search keeps a row with these texts. Rows it leaves
// out are hidden, not removed, so a half-typed value survives a search.
export function useFound(...texts: ReactNode[]): boolean {
  const { q, section } = useContext(Find);
  return !q.trim() || finds(q, section, ...texts.map(textOf));
}

// Findable makes a block that is not a Row (a list, a whole card) one the
// search keeps or hides. line: it is a row among others, with their divider.
// anchor: its name, as a Row's. Without content it takes no room.
export function Findable({ text, line, anchor, children }: { text: ReactNode[]; line?: boolean; anchor: string; children: ReactNode }) {
  const found = useFound(...text);
  return (
    <div className={`${line ? "border-b border-line/60 last:border-0 [&>*]:border-b-0" : ""} ${found ? "empty:hidden" : "hidden"}`} data-anchor={anchor} data-find-row>
      {children}
    </div>
  );
}
