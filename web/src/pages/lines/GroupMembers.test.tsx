import { expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { GroupState } from "../../api";
import { I18nProvider } from "../../i18n";
import { MemberGrid } from "./GroupMembers";

vi.mock("../../state", () => ({ useApp: () => ({ status: {}, regions: {}, delays: {}, testing: new Set() }) }));

const group = (name: string, members: string[], type = "select"): GroupState => ({ name, type, members, selected: members[0] });
const count = (html: string, s: string) => html.split(s).length - 1;

it("draws a page of a group with thousands of lines, and groups in it opened in place", () => {
  const many = Array.from({ length: 3000 }, (_, i) => `line ${i}`);
  const top = group("Top", ["Mid", ...many]);
  const mid = group("Mid", ["Low"]);
  const low = group("Low", ["deep"], "fallback");
  const opened: Record<string, string> = { "linker.pol.open.Top": "Mid", "linker.pol.open.Top/Mid": "Low" };
  vi.stubGlobal("localStorage", { getItem: (k: string) => opened[k] ?? null, setItem: () => {} });
  const html = renderToStaticMarkup(
    <I18nProvider>
      <MemberGrid g={top} shown={top.members} path={[]} tree={{ groupByName: new Map([top, mid, low].map((g) => [g.name, g])), nodeByName: new Map(), pick: () => {} }} />
    </I18nProvider>,
  );
  vi.unstubAllGlobals();
  expect(count(html, "data-member=")).toBe(122); // 120 of Top's, then Low and deep
  expect(html).toContain('data-nested="Mid"');
  expect(html).toContain("Mid › Low");
  expect(html).toContain("data-group-more");
});
