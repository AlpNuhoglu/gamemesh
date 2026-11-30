// Where the identity is kept (section 3.6): localStorage, so the player
// comes back as the same guest the next day.
//
// For local testing, ?guest=tab keeps it in this tab's sessionStorage
// instead: two tabs of one browser profile are then two guests and can be
// matched with each other. Without the parameter nothing changes.

import type { KV } from "./identity";

export type StoreKind = "local" | "session" | "memory";

/** Stores hands out the browser's two storages; either may throw (blocked storage). */
export interface Stores {
  local(): KV;
  session(): KV;
}

/** tabGuest says whether the page asked for a guest of its own (?guest=tab). */
export function tabGuest(search: string): boolean {
  return new URLSearchParams(search).get("guest") === "tab";
}

/**
 * chooseStore picks the identity's storage for a page opened with search.
 * A storage that is blocked becomes an identity for this page only; it
 * never falls back to the other storage, which would mix the two modes.
 */
export function chooseStore(search: string, stores: Stores): { kind: StoreKind; store: KV } {
  const kind: StoreKind = tabGuest(search) ? "session" : "local";
  try {
    const s = kind === "session" ? stores.session() : stores.local();
    s.getItem("probe");
    return { kind, store: s };
  } catch {
    return { kind: "memory", store: memoryStore() };
  }
}

export function memoryStore(): KV {
  const m = new Map<string, string>();
  return { getItem: (k) => m.get(k) ?? null, setItem: (k, v) => void m.set(k, v), removeItem: (k) => void m.delete(k) };
}
