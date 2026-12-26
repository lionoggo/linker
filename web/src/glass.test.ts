import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// A page as much as glass.ts needs one.
function page(stored: Record<string, string>, app: boolean) {
  const sent: string[] = [];
  const attrs = new Map<string, string>();
  const target = new EventTarget();
  vi.stubGlobal("localStorage", {
    getItem: (k: string) => stored[k] ?? null,
    setItem: (k: string, v: string) => void (stored[k] = v),
  });
  vi.stubGlobal("document", {
    documentElement: {
      getAttribute: (n: string) => attrs.get(n) ?? null,
      toggleAttribute: (n: string, on: boolean) => void (on ? attrs.set(n, "") : attrs.delete(n)),
    },
  });
  vi.stubGlobal("window", Object.assign(target, app ? { webkit: { messageHandlers: { external: { postMessage: (m: string) => sent.push(m) } } } } : {}));
  const answer = (detail: object) => target.dispatchEvent(new CustomEvent("linker-glass", { detail }));
  return { sent, attrs, stored, answer, target };
}

describe("glass sidebar preference", () => {
  beforeEach(() => vi.resetModules());
  afterEach(() => vi.unstubAllGlobals());

  it("is off and solid unless turned on", async () => {
    const p = page({}, true);
    const g = await import("./glass");
    g.syncGlass();
    expect(p.sent).toEqual(["linker-glass:0:system"]);
    expect(p.attrs.has("data-glass")).toBe(false);
    p.answer({ available: true, clear: false, held: "" });
    expect(g.getGlassSnapshot().available).toBe(true);
    expect(p.attrs.has("data-glass")).toBe(false);
  });

  it("is kept, painted before the answer, and follows it", async () => {
    const p = page({ "linker.glass": "1" }, true);
    const g = await import("./glass");
    g.syncGlass();
    expect(p.sent).toEqual(["linker-glass:1:system"]);
    expect(p.attrs.has("data-glass")).toBe(true);
    p.answer({ available: true, clear: false, held: "transparency" });
    expect(p.attrs.has("data-glass")).toBe(false);
    expect(g.getGlassSnapshot().held).toBe("transparency");
    p.target.dispatchEvent(new Event("linker-glass-recheck"));
    expect(p.sent).toHaveLength(2);
    p.answer({ available: true, clear: true, held: "" });
    expect(p.attrs.has("data-glass")).toBe(true);
  });

  it("turns off at once", async () => {
    const p = page({ "linker.glass": "1" }, true);
    const g = await import("./glass");
    g.syncGlass();
    g.setGlass(false);
    expect(p.attrs.has("data-glass")).toBe(false);
    expect(p.stored["linker.glass"]).toBe("0");
    expect(p.sent[p.sent.length - 1]).toBe("linker-glass:0:system");
    // A late answer to the earlier question does not bring it back.
    p.answer({ available: true, clear: true, held: "" });
    expect(p.attrs.has("data-glass")).toBe(false);
  });

  it("does nothing outside the app", async () => {
    const p = page({ "linker.glass": "1" }, false);
    const g = await import("./glass");
    g.syncGlass();
    expect(p.attrs.has("data-glass")).toBe(false);
    expect(g.getGlassSnapshot().available).toBe(false);
  });
});
