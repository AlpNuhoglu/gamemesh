import { describe, expect, test } from "vitest";
import { chooseStore, type Stores } from "../src/net/storage";
import { MemoryKV } from "./fakes";

// The identity's storage: localStorage, unless the page was opened with
// ?guest=tab (a developer option for two guests in one browser profile).

function stores(opts: { localBlocked?: boolean; sessionBlocked?: boolean } = {}) {
  const local = new MemoryKV();
  const session = new MemoryKV();
  const s: Stores = {
    local: () => {
      if (opts.localBlocked) throw new Error("SecurityError");
      return local;
    },
    session: () => {
      if (opts.sessionBlocked) throw new Error("SecurityError");
      return session;
    },
  };
  return { s, local, session };
}

describe("without the parameter nothing changes", () => {
  test.each(["", "?debug=1", "?guest=", "?guest=TAB", "?guest=tabs", "?tab=guest"])("%j keeps it in localStorage", (search) => {
    const { s, local } = stores();
    const c = chooseStore(search, s);
    expect(c.kind).toBe("local");
    expect(c.store).toBe(local);
  });
});

describe("?guest=tab", () => {
  test.each(["?guest=tab", "?debug=1&guest=tab", "?guest=tab&debug=1"])("%j keeps it in sessionStorage", (search) => {
    const { s, session } = stores();
    const c = chooseStore(search, s);
    expect(c.kind).toBe("session");
    expect(c.store).toBe(session);
  });

  test("two tabs, two sessions: what one stores the other does not see", () => {
    const a = stores();
    const b = stores();
    chooseStore("?guest=tab", a.s).store.setItem("k", "tab A");
    expect(chooseStore("?guest=tab", b.s).store.getItem("k")).toBeNull();
    expect(a.local.getItem("k")).toBeNull(); // and the shared localStorage is not touched
  });
});

describe("blocked storage", () => {
  test("blocked localStorage: an identity for this page only", () => {
    const { s, session } = stores({ localBlocked: true });
    const c = chooseStore("", s);
    expect(c.kind).toBe("memory");
    c.store.setItem("k", "v");
    expect(c.store.getItem("k")).toBe("v");
    expect(session.getItem("k")).toBeNull();
  });

  test("blocked sessionStorage with ?guest=tab: this page only, never the shared localStorage", () => {
    const { s, local } = stores({ sessionBlocked: true });
    const c = chooseStore("?guest=tab", s);
    expect(c.kind).toBe("memory");
    c.store.setItem("k", "v");
    expect(local.getItem("k")).toBeNull();
  });

  test("a storage handed out but failing on use counts as blocked", () => {
    const failing = { getItem: () => { throw new Error("SecurityError"); }, setItem: () => {}, removeItem: () => {} };
    const c = chooseStore("", { local: () => failing, session: () => new MemoryKV() });
    expect(c.kind).toBe("memory");
    expect(c.store).not.toBe(failing);
  });
});
