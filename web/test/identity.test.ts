import { describe, expect, test } from "vitest";
import { Api, ApiError } from "../src/net/api";
import { EARLY_RENEWAL_MS, Identity, STORAGE_KEY, type StoredIdentity } from "../src/net/identity";
import { fakeFetch, MemoryKV, settle, type Call } from "./fakes";

// The renewal table of section 3.6, one test per row, against a fake server.

const NOW = Date.parse("2026-11-22T12:00:00Z");
const iso = (ms: number) => new Date(ms).toISOString();

let guests = 0;
let logins = 0;

// The account the stored identity belongs to, as the server has it. Its
// name can differ from the stored one: it was changed since.
const STORED_ID = "3f2b8c1e-6a4d-4e2f-9b1a-7c5d8e9f0a1b";
const STORED_NAME = "SwiftFox4821";
const STORED_SECRET = "the-secret";

/**
 * server is a fake of the two auth endpoints. login answers loginStatus, and
 * when that is 200 it does what the real one does: the identifier is the
 * account's player id or the name it has NOW (nameNow), the password its
 * secret, anything else is a 401.
 */
function server(loginStatus = 200, expiresIn = 2 * 3600_000, nameNow = STORED_NAME) {
  guests = 0;
  logins = 0;
  return fakeFetch((c: Call) => {
    if (c.method === "POST" && c.url === "/api/v1/auth/guest") {
      guests++;
      return {
        status: 201,
        body: {
          token: `guest-token-${guests}`, expires_at: iso(NOW + expiresIn), secret: `secret-${guests}`,
          player: { id: `p-${guests}`, username: `Guest${guests}`, is_guest: true },
        },
      };
    }
    if (c.method === "POST" && c.url === "/api/v1/auth/login") {
      logins++;
      if (loginStatus !== 200) return { status: loginStatus, body: { error: "invalid credentials" } };
      const b = c.body as { identifier: string; password: string };
      if ((b.identifier !== STORED_ID && b.identifier !== nameNow) || b.password !== STORED_SECRET) {
        return { status: 401, body: { error: "invalid credentials" } };
      }
      return {
        status: 200,
        body: { token: `renewed-${logins}`, expires_at: iso(NOW + expiresIn), player: { id: STORED_ID, username: nameNow } },
      };
    }
    return undefined;
  });
}

function stored(expiresAt: number): StoredIdentity {
  return { playerId: STORED_ID, username: STORED_NAME, token: "old-token", expiresAt: iso(expiresAt), secret: STORED_SECRET };
}

function kvWith(id: StoredIdentity): MemoryKV {
  const kv = new MemoryKV();
  kv.setItem(STORAGE_KEY, JSON.stringify(id));
  return kv;
}

function noSecretInUrls(calls: Call[], secret: string) {
  for (const c of calls) expect(c.url).not.toContain(secret);
}

describe("first visit", () => {
  test("one guest call, and the whole identity is kept", async () => {
    const s = server();
    const kv = new MemoryKV();
    const id = await new Identity(new Api(s.fetch), kv).ensure(NOW);
    expect(s.calls.map((c) => c.url)).toEqual(["/api/v1/auth/guest"]);
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!)).toEqual({
      playerId: "p-1", username: "Guest1", token: "guest-token-1", expiresAt: iso(NOW + 2 * 3600_000), secret: "secret-1",
    });
    expect(id.playerId).toBe("p-1");
  });

  test("a returning player with time left makes no call", async () => {
    const s = server();
    const id = await new Identity(new Api(s.fetch), kvWith(stored(NOW + 3600_000))).ensure(NOW);
    expect(s.calls).toEqual([]);
    expect(id.token).toBe("old-token");
  });
});

describe("row 1: out of a match with under 10 minutes left", () => {
  // The identity in the store is in the shape the client has always
  // written, so one stored before renewal went by id renews the same way.
  test("renews with the player id and the secret in the body", async () => {
    const s = server();
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    const later = NOW + 3600_000 - EARLY_RENEWAL_MS + 1;
    expect(await idn.renewIfDue(later, false)).toBe(true);
    expect(s.calls).toHaveLength(1);
    expect(s.calls[0]!.body).toEqual({ identifier: STORED_ID, password: STORED_SECRET });
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!).token).toBe("renewed-1");
    // The secret is kept: the login answer does not carry it.
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!).secret).toBe("the-secret");
    noSecretInUrls(s.calls, "the-secret");
  });

  test("not in a match", async () => {
    const s = server();
    const idn = new Identity(new Api(s.fetch), kvWith(stored(NOW + 3600_000)));
    await idn.ensure(NOW);
    expect(await idn.renewIfDue(NOW + 3600_000 - 60_000, true)).toBe(false);
    expect(s.calls).toEqual([]);
  });

  test("not with more than 10 minutes left", async () => {
    const s = server();
    const idn = new Identity(new Api(s.fetch), kvWith(stored(NOW + 3600_000)));
    await idn.ensure(NOW);
    expect(await idn.renewIfDue(NOW + 3600_000 - EARLY_RENEWAL_MS - 1, false)).toBe(false);
    expect(s.calls).toEqual([]);
  });

  test("a stored token already close to expiry is renewed at start-up", async () => {
    const s = server();
    const id = await new Identity(new Api(s.fetch), kvWith(stored(NOW + 60_000))).ensure(NOW);
    expect(s.calls.map((c) => c.url)).toEqual(["/api/v1/auth/login"]);
    expect(id.token).toBe("renewed-1");
  });
});

describe("row 2: a REST call answered 401", () => {
  test("renews and repeats the call once, with the new token", async () => {
    const s = server();
    const idn = new Identity(new Api(s.fetch), kvWith(stored(NOW + 3600_000)));
    await idn.ensure(NOW);
    const seen: string[] = [];
    const out = await idn.authed(async (token) => {
      seen.push(token);
      if (token === "old-token") throw new ApiError(401, "expired");
      return "ok";
    });
    expect(out).toBe("ok");
    expect(seen).toEqual(["old-token", "renewed-1"]);
    expect(logins).toBe(1);
  });

  test("a second 401 is not retried again", async () => {
    const s = server();
    const idn = new Identity(new Api(s.fetch), kvWith(stored(NOW + 3600_000)));
    await idn.ensure(NOW);
    let n = 0;
    await expect(
      idn.authed(async () => {
        n++;
        throw new ApiError(401, "expired");
      }),
    ).rejects.toThrow();
    expect(n).toBe(2);
    expect(logins).toBe(1);
  });

  test("another error is not a reason to renew", async () => {
    const s = server();
    const idn = new Identity(new Api(s.fetch), kvWith(stored(NOW + 3600_000)));
    await idn.ensure(NOW);
    await expect(idn.authed(async () => Promise.reject(new ApiError(500, "boom")))).rejects.toThrow();
    expect(logins).toBe(0);
  });
});

describe("row 4: the renewal itself answered 401", () => {
  test("the stored identity is dropped and a new guest made", async () => {
    const s = server(401);
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    const id = await idn.renew();
    expect(s.calls.map((c) => c.url)).toEqual(["/api/v1/auth/login", "/api/v1/auth/guest"]);
    expect(id.playerId).toBe("p-1");
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!).playerId).toBe("p-1");
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!).secret).toBe("secret-1");
  });

  test("a renewal that fails otherwise keeps the identity", async () => {
    const s = server(503);
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    await expect(idn.renew()).rejects.toThrow();
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!).playerId).toBe(STORED_ID);
    expect(guests).toBe(0);
  });
});

// The reason renewal goes by player id (section 3.6): the name can change,
// in another tab or on another visit, and the stored one is then stale.
describe("the account's name changed since it was stored", () => {
  test("the renewal still finds the account: same player, no new guest", async () => {
    const s = server(200, 2 * 3600_000, "Trinity");
    const kv = kvWith(stored(NOW + 60_000));
    const id = await new Identity(new Api(s.fetch), kv).ensure(NOW);
    expect(s.calls.map((c) => c.url)).toEqual(["/api/v1/auth/login"]);
    expect(guests).toBe(0);
    expect(id.playerId).toBe(STORED_ID);
    expect(id.token).toBe("renewed-1");
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!).secret).toBe(STORED_SECRET);
  });

  test("the name the server answers with replaces the stored one", async () => {
    const s = server(200, 2 * 3600_000, "Trinity");
    const kv = kvWith(stored(NOW + 60_000));
    const idn = new Identity(new Api(s.fetch), kv);
    expect((await idn.ensure(NOW)).username).toBe("Trinity");
    expect(idn.current()?.username).toBe("Trinity");
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!).username).toBe("Trinity");
  });
});

test("concurrent renewals share one login", async () => {
  const s = server();
  const idn = new Identity(new Api(s.fetch), kvWith(stored(NOW + 3600_000)));
  await idn.ensure(NOW);
  const [a, b] = await Promise.all([idn.renew(), idn.renew()]);
  expect(a.token).toBe(b.token);
  expect(logins).toBe(1);
});

// ---- the rename (sections 3.6 and 3.7) ----------------------------------

/**
 * account is a fake of the server around one account (STORED_ID): guest,
 * login by id or by the name it has now, and PUT /players/me. The tokens it
 * hands out name the name they carry, as the real token's username claim
 * does. put answers each PUT in turn (a number is a status, "net" a network
 * failure); login, if given, does the same for each login, before the
 * account is looked at. A token the account was not given is a 401.
 */
function account(opts: { put?: (number | "net")[]; login?: (number | "net")[]; holdFirstLogin?: Promise<void> } = {}) {
  let name = STORED_NAME;
  let gone = false;
  const live = new Set(["old-token"]);
  const puts = [...(opts.put ?? [200])];
  const loginPlan = [...(opts.login ?? [])];
  const calls: Call[] = [];
  let guestsMade = 0;
  let loginsMade = 0;
  const fetch = async (url: string, init?: RequestInit): Promise<Response> => {
    const headers = (init?.headers ?? {}) as Record<string, string>;
    const c: Call = {
      method: init?.method ?? "GET",
      url,
      body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
      auth: headers["Authorization"],
    };
    calls.push(c);
    const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
    if (c.method === "POST" && url === "/api/v1/auth/guest") {
      guestsMade++;
      return json(201, {
        token: `guest-token-${guestsMade}`, expires_at: iso(NOW + 2 * 3600_000), secret: `secret-${guestsMade}`,
        player: { id: `p-${guestsMade}`, username: `Guest${guestsMade}`, is_guest: true },
      });
    }
    if (c.method === "POST" && url === "/api/v1/auth/login") {
      loginsMade++;
      const n = loginsMade;
      // The answer is made when the request arrives: a login sent before a
      // rename carries the old name, however late it is answered.
      const plan = loginPlan.shift() ?? 200;
      const b = c.body as { identifier: string; password: string };
      const ok = !gone && (b.identifier === STORED_ID || b.identifier === name) && b.password === STORED_SECRET;
      const token = `token-${n}-${name}`;
      const answer =
        plan === "net" ? null
        : plan !== 200 ? json(plan, { error: "x" })
        : !ok ? json(401, { error: "invalid credentials" })
        : json(200, { token, expires_at: iso(NOW + 2 * 3600_000), player: { id: STORED_ID, username: name } });
      if (answer !== null && plan === 200 && ok) live.add(token);
      if (n === 1 && opts.holdFirstLogin !== undefined) await opts.holdFirstLogin;
      if (answer === null) throw new TypeError("network");
      return answer;
    }
    if (c.method === "PUT" && url === "/api/v1/players/me") {
      const plan = puts.shift() ?? 200;
      if (plan === "net") throw new TypeError("network");
      if (plan !== 200) return json(plan, { error: "x" });
      if (gone || !live.has((c.auth ?? "").replace("Bearer ", ""))) return json(401, { error: "unauthorized" });
      name = (c.body as { username: string }).username;
      return json(200, { id: STORED_ID, username: name, is_guest: true });
    }
    return json(404, { error: "not found" });
  };
  return {
    fetch,
    calls,
    guests: () => guestsMade,
    nameNow: () => name,
    /** expire makes every token issued so far invalid, as an expiry does. */
    expire: () => live.clear(),
    /** remove deletes the account: every login and token is refused. */
    remove: () => {
      gone = true;
    },
  };
}

const said = (calls: Call[]) => calls.map((c) => `${c.method} ${c.url}`);

describe("rename", () => {
  test("the stored identity carries the new name and a token issued after it", async () => {
    const s = account();
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    expect(await idn.rename("Trinity")).toBe("ok");
    expect(said(s.calls)).toEqual(["PUT /api/v1/players/me", "POST /api/v1/auth/login"]);
    expect(s.calls[0]!.body).toEqual({ username: "Trinity" });
    expect(s.calls[0]!.auth).toBe("Bearer old-token");
    expect(s.calls[1]!.body).toEqual({ identifier: STORED_ID, password: STORED_SECRET });
    const kept = JSON.parse(kv.getItem(STORAGE_KEY)!) as StoredIdentity;
    expect(kept).toEqual({
      playerId: STORED_ID, username: "Trinity", token: "token-1-Trinity", expiresAt: iso(NOW + 2 * 3600_000), secret: STORED_SECRET,
    });
    expect(idn.current()).toEqual(kept);
    expect(s.guests()).toBe(0);
  });

  const refusals: [number | "net", string][] = [
    [400, "invalid"],
    [409, "taken"],
    [429, "too-often"],
    [503, "failed"],
    ["net", "failed"],
  ];
  for (const [put, result] of refusals) {
    test(`${put}: "${result}", no new guest, nothing stored changes`, async () => {
      const s = account({ put: [put] });
      const kv = kvWith(stored(NOW + 3600_000));
      const idn = new Identity(new Api(s.fetch), kv);
      await idn.ensure(NOW);
      expect(await idn.rename("Trinity")).toBe(result);
      expect(said(s.calls)).toEqual(["PUT /api/v1/players/me"]);
      expect(JSON.parse(kv.getItem(STORAGE_KEY)!)).toEqual(stored(NOW + 3600_000));
      expect(s.guests()).toBe(0);
    });
  }

  test("a 401 on the rename: renewed by id, the rename repeated once with the new token, no new guest", async () => {
    const s = account();
    s.expire();
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    expect(await idn.rename("Trinity")).toBe("ok");
    expect(said(s.calls)).toEqual([
      "PUT /api/v1/players/me", "POST /api/v1/auth/login", "PUT /api/v1/players/me", "POST /api/v1/auth/login",
    ]);
    expect(s.calls[1]!.body).toEqual({ identifier: STORED_ID, password: STORED_SECRET });
    expect(s.calls[2]!.auth).toBe(`Bearer token-1-${STORED_NAME}`);
    expect(s.guests()).toBe(0);
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!)).toMatchObject({ playerId: STORED_ID, username: "Trinity", token: "token-2-Trinity" });
  });

  test("a 401 on the repeated rename too is a failure, not a new guest", async () => {
    const s = account({ put: [401, 401] });
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    expect(await idn.rename("Trinity")).toBe("failed");
    expect(said(s.calls)).toEqual(["PUT /api/v1/players/me", "POST /api/v1/auth/login", "PUT /api/v1/players/me"]);
    expect(s.guests()).toBe(0);
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!)).toMatchObject({ playerId: STORED_ID, username: STORED_NAME });
  });

  test("the account is gone: the table's last row applies, and the typed name is not given to the new guest", async () => {
    const s = account();
    s.remove();
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    expect(await idn.rename("Trinity")).toBe("gone");
    // No rename was sent with the new guest's token.
    expect(said(s.calls)).toEqual(["PUT /api/v1/players/me", "POST /api/v1/auth/login", "POST /api/v1/auth/guest"]);
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!)).toEqual({
      playerId: "p-1", username: "Guest1", token: "guest-token-1", expiresAt: iso(NOW + 2 * 3600_000), secret: "secret-1",
    });
  });

  test("the account goes between the rename and its renewal: a new guest under its own name, and the result says so", async () => {
    // The rename is answered 200 and the renewal after it 401: the table's
    // last row. The editor must not be told the name was saved.
    const s = account({ login: [401] });
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    expect(await idn.rename("Trinity")).toBe("gone");
    expect(said(s.calls)).toEqual(["PUT /api/v1/players/me", "POST /api/v1/auth/login", "POST /api/v1/auth/guest"]);
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!)).toEqual({
      playerId: "p-1", username: "Guest1", token: "guest-token-1", expiresAt: iso(NOW + 2 * 3600_000), secret: "secret-1",
    });
  });

  test("renamed but not renewed: the new name is kept and shown, and the token is renewed at the next chance, also after a reload", async () => {
    const s = account({ login: ["net"] });
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    expect(await idn.rename("Trinity")).toBe("ok-stale");
    expect(idn.current()).toMatchObject({ username: "Trinity", token: "old-token" });
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!)).toMatchObject({ username: "Trinity", token: "old-token", nameStale: true });
    // In a match: not now.
    expect(await idn.renewIfDue(NOW, true)).toBe(false);

    // The page is reloaded with the token far from its expiry: the first
    // thing it does is the renewal.
    const reloaded = new Identity(new Api(s.fetch), kv);
    const id = await reloaded.ensure(NOW);
    expect(id).toMatchObject({ playerId: STORED_ID, username: "Trinity", token: "token-2-Trinity" });
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!).nameStale).toBeUndefined();
    expect(reloaded.dueForRenewal(NOW)).toBe(false);
    expect(s.guests()).toBe(0);
  });

  test("renamed but not renewed, reloaded while logins still fail: the page goes on with the token it has", async () => {
    const s = account({ login: ["net", "net"] });
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    expect(await idn.rename("Trinity")).toBe("ok-stale");
    const reloaded = new Identity(new Api(s.fetch), kv);
    const id = await reloaded.ensure(NOW);
    expect(id).toMatchObject({ playerId: STORED_ID, username: "Trinity", token: "old-token", nameStale: true });
    // Still due: the next chance out of a match tries again.
    expect(reloaded.dueForRenewal(NOW)).toBe(true);
    expect(s.guests()).toBe(0);
  });

  test("renamed but not renewed, and the token is about to run out: the failure is the caller's", async () => {
    const s = account({ login: ["net", "net"] });
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    expect(await idn.rename("Trinity")).toBe("ok-stale");
    const reloaded = new Identity(new Api(s.fetch), kv);
    await expect(reloaded.ensure(NOW + 3600_000 - 60_000)).rejects.toThrow();
  });

  test("renamed but not renewed, same page: the next renewal out of a match takes the new name", async () => {
    const s = account({ login: ["net"] });
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    expect(await idn.rename("Trinity")).toBe("ok-stale");
    expect(await idn.renewIfDue(NOW, false)).toBe(true);
    expect(idn.current()).toMatchObject({ username: "Trinity", token: "token-2-Trinity" });
  });

  test("a renewal already in flight when the rename is answered is not the one kept", async () => {
    let release!: () => void;
    const s = account({ holdFirstLogin: new Promise<void>((r) => (release = r)) });
    const kv = kvWith(stored(NOW + 3600_000));
    const idn = new Identity(new Api(s.fetch), kv);
    await idn.ensure(NOW);
    // The once-a-minute renewal goes out first and is answered late.
    const early = idn.renew();
    const renamed = idn.rename("Trinity");
    await settle();
    expect(said(s.calls)).toEqual(["POST /api/v1/auth/login", "PUT /api/v1/players/me"]);
    release();
    expect((await early).token).toBe(`token-1-${STORED_NAME}`);
    expect(await renamed).toBe("ok");
    expect(said(s.calls)).toEqual(["POST /api/v1/auth/login", "PUT /api/v1/players/me", "POST /api/v1/auth/login"]);
    expect(idn.current()).toMatchObject({ username: "Trinity", token: "token-2-Trinity" });
    expect(JSON.parse(kv.getItem(STORAGE_KEY)!)).toMatchObject({ username: "Trinity", token: "token-2-Trinity" });
  });
});
