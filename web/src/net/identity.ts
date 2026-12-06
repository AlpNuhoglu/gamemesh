// The player's identity and its silent renewal (design document, section
// 3.6; the guest account is section 9, Note C).
//
// First visit: one POST /auth/guest, and {player id, username, token,
// expires_at, secret} is kept in localStorage. The token lives two hours;
// the client renews it through POST /auth/login with the player id and the
// secret, which is the renewal table of section 3.6:
//
//   out of a match, under 10 minutes left  renew (the caller reopens the socket)
//   a REST call answered 401              renew, repeat the call once
//   the WebSocket closed with 1008        renew (socket.ts reconnects and rejoins)
//   the renewal itself answered 401       drop the stored identity, new guest
//   the player changed their name         store it, renew (the caller reopens)
//
// The renewal names the account by its player id, never by its name: a name
// can change (section 16), and a login under a name the account no longer
// has is a 401, which reads exactly like the last row and would cost the
// player the account. The stored username is only what is shown.
//
// A rename never opens a new guest for the name it was given: it does not go
// through authed. Only the last row of the table can make a new guest, and
// then the name typed for the old account is not given to the new one.
//
// The player never sees any of it. The token and the secret are never
// logged, and the secret only ever travels in a POST body.

import { ApiError, type Api, type PlayerRef, type TokenAnswer } from "./api";

export interface StoredIdentity {
  playerId: string;
  username: string;
  token: string;
  expiresAt: string;
  secret: string;
  /**
   * The name was changed and the token still carries the old one: the
   * renewal after the rename failed. Kept in the store, so that a reload
   * renews before anything else; any renewal writes the identity without it.
   */
  nameStale?: true;
}

/**
 * RenameResult is what a rename came to.
 *
 *   ok         the name is the account's, and the token carries it
 *   ok-stale   the name is the account's, the token still the old one
 *   invalid    400: not 3 to 16 letters and digits, blocked or reserved
 *   taken      409
 *   too-often  429: the hourly limit
 *   failed     the network, a 503, anything else: nothing changed
 *   gone       the account is gone; a new guest was made under its own name
 */
export type RenameResult = "ok" | "ok-stale" | "invalid" | "taken" | "too-often" | "failed" | "gone";

function refusal(e: unknown): RenameResult {
  if (!(e instanceof ApiError)) return "failed";
  switch (e.status) {
    case 400:
      return "invalid";
    case 409:
      return "taken";
    case 429:
      return "too-often";
    default:
      return "failed";
  }
}

/** KV is the part of localStorage identity uses. */
export interface KV {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export const STORAGE_KEY = "ghosttag.identity";

/** How long before expiry the token is renewed out of a match (section 3.6). */
export const EARLY_RENEWAL_MS = 10 * 60 * 1000;

function parseStored(raw: string | null): StoredIdentity | null {
  if (raw === null) return null;
  try {
    const v = JSON.parse(raw) as Record<string, unknown>;
    const keys = ["playerId", "username", "token", "expiresAt", "secret"] as const;
    for (const k of keys) if (typeof v[k] !== "string" || v[k] === "") return null;
    const id: StoredIdentity = {
      playerId: v["playerId"] as string,
      username: v["username"] as string,
      token: v["token"] as string,
      expiresAt: v["expiresAt"] as string,
      secret: v["secret"] as string,
    };
    if (v["nameStale"] === true) id.nameStale = true;
    return id;
  } catch {
    return null;
  }
}

export class Identity {
  private cur: StoredIdentity | null = null;
  private renewing: Promise<StoredIdentity> | null = null;
  private creating: Promise<StoredIdentity> | null = null;
  /** How many renewals ran; for the developer overlay. */
  renewals = 0;

  constructor(
    private readonly api: Api,
    private readonly store: KV,
  ) {}

  /** current is the identity in use, or null before ensure. */
  current(): StoredIdentity | null {
    return this.cur;
  }

  /**
   * ensure loads the stored identity, or makes a guest on a first visit. A
   * stored token that is due for renewal (or already expired) is renewed
   * here: at start-up the player is in no match.
   */
  async ensure(now: number): Promise<StoredIdentity> {
    if (this.cur === null) this.cur = parseStored(this.store.getItem(STORAGE_KEY));
    if (this.cur === null) return this.createGuest();
    if (!this.dueForRenewal(now)) return this.cur;
    const cur = this.cur;
    try {
      return await this.renew();
    } catch (e) {
      // Due only because the name changed: the token still works and
      // carries the old name until a renewal gets through. Playing under
      // the old name beats not playing.
      if (this.cur === cur && cur.nameStale === true && !this.expiring(now)) return cur;
      throw e;
    }
  }

  /**
   * dueForRenewal: under EARLY_RENEWAL_MS left on the token at now, or the
   * token carries a name the account no longer has.
   */
  dueForRenewal(now: number): boolean {
    if (this.cur === null) return false;
    return this.cur.nameStale === true || this.expiring(now);
  }

  /** expiring: under EARLY_RENEWAL_MS left on the token at now. */
  private expiring(now: number): boolean {
    if (this.cur === null) return false;
    const exp = Date.parse(this.cur.expiresAt);
    return !Number.isFinite(exp) || exp - now < EARLY_RENEWAL_MS;
  }

  /**
   * renewIfDue is the first row of the table: out of a match and close to
   * expiry, renew. It says whether it renewed; the caller then reopens the
   * WebSocket with the new token.
   */
  async renewIfDue(now: number, inMatch: boolean): Promise<boolean> {
    if (inMatch || !this.dueForRenewal(now)) return false;
    await this.renew();
    return true;
  }

  /**
   * renew takes a new token with the player id and the secret. Concurrent
   * callers share one renewal. A 401 means the account is gone (deleted, or
   * swept): the stored identity is dropped and a new guest made. The answer
   * carries the account's name as it is now, and that is what is stored.
   */
  renew(): Promise<StoredIdentity> {
    if (this.renewing !== null) return this.renewing;
    const cur = this.cur;
    if (cur === null) return this.createGuest();
    this.renewing = (async () => {
      try {
        const a = await this.api.login(cur.playerId, cur.secret);
        this.renewals++;
        return this.save(a, cur.secret);
      } catch (e) {
        if (e instanceof ApiError && e.status === 401) {
          this.drop();
          return this.createGuest();
        }
        throw e;
      } finally {
        this.renewing = null;
      }
    })();
    return this.renewing;
  }

  /**
   * authed runs a REST call with the token. On a 401 it renews and repeats
   * the call once; a second 401 is the caller's.
   */
  async authed<T>(call: (token: string) => Promise<T>): Promise<T> {
    const id = this.cur ?? (await this.createGuest());
    try {
      return await call(id.token);
    } catch (e) {
      if (!(e instanceof ApiError) || e.status !== 401) throw e;
    }
    const fresh = await this.renew();
    return call(fresh.token);
  }

  /**
   * rename gives the account the name, stores the name the server answers
   * with, and renews the token by id so that it carries the new name (the
   * caller then reopens the WebSocket). A 401 on the rename renews and
   * repeats it once; if that renewal finds the account gone, the table's
   * last row has made a new guest, and the name is not given to it.
   */
  async rename(name: string): Promise<RenameResult> {
    const before = this.cur;
    if (before === null) return "failed";
    let answer: PlayerRef;
    try {
      answer = await this.api.rename(before.token, name);
    } catch (e) {
      if (!(e instanceof ApiError) || e.status !== 401) return refusal(e);
      let fresh: StoredIdentity;
      try {
        fresh = await this.renew();
      } catch {
        return this.cur?.playerId === before.playerId ? "failed" : "gone";
      }
      if (fresh.playerId !== before.playerId) return "gone";
      try {
        answer = await this.api.rename(fresh.token, name);
      } catch (e2) {
        return refusal(e2);
      }
    }
    const cur = this.cur;
    if (cur === null || cur.playerId !== answer.id) return "gone";
    // The name is the account's from here on, whatever the renewal does.
    this.write({ ...cur, username: answer.username, nameStale: true });
    try {
      const fresh = await this.renewAfter();
      return fresh.playerId === before.playerId ? "ok" : "gone";
    } catch {
      return this.cur?.playerId === before.playerId ? "ok-stale" : "gone";
    }
  }

  /**
   * renewAfter is a renewal that starts now. One already in flight began
   * before the rename was answered, and the token it brings may carry the
   * old name: it is waited out, not shared.
   */
  private async renewAfter(): Promise<StoredIdentity> {
    while (this.renewing !== null) await this.renewing.catch(() => undefined);
    return this.renew();
  }

  private createGuest(): Promise<StoredIdentity> {
    if (this.creating !== null) return this.creating;
    this.creating = (async () => {
      try {
        const g = await this.api.guest();
        return this.save(g, g.secret);
      } finally {
        this.creating = null;
      }
    })();
    return this.creating;
  }

  private save(a: TokenAnswer, secret: string): StoredIdentity {
    return this.write({
      playerId: a.player.id,
      username: a.player.username,
      token: a.token,
      expiresAt: a.expires_at,
      secret,
    });
  }

  private write(id: StoredIdentity): StoredIdentity {
    this.cur = id;
    try {
      this.store.setItem(STORAGE_KEY, JSON.stringify(id));
    } catch {
      // Storage full or blocked (a private window): the identity lives for
      // this page only, and the next visit is a new guest.
    }
    return id;
  }

  private drop(): void {
    this.cur = null;
    try {
      this.store.removeItem(STORAGE_KEY);
    } catch {
      // As in save.
    }
  }
}
