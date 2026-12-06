import { expect, test } from "@playwright/test";
import { KEY, leaveQueue, stored } from "./helpers";

// The renewal against the real server (section 3.6): a guest comes back
// with a token that has run out, and its name was changed since the page
// stored it. A client that renewed by the stored name would be answered
// 401, take the account for a deleted one and open a new guest. The page
// must come back as the same player, under the name the server has.

test.afterEach(async ({ page, request }) => {
  await leaveQueue(page, request);
});

test("a guest renamed since its identity was stored renews as the same player", async ({ page, request }) => {
  await page.goto("/play/");
  const before = await stored(page);

  // The name changes on the server, as another tab of the same profile
  // would change it. Letters and digits, 3 to 16, and not taken.
  const renamed = `R${Date.now().toString(36)}${Math.floor(Math.random() * 1296).toString(36)}`.slice(0, 16);
  const put = await request.put("/api/v1/players/me", {
    headers: { Authorization: `Bearer ${before.token}` },
    data: { username: renamed },
  });
  expect(put.status()).toBe(200);
  expect(renamed).not.toBe(before.username);

  // The page's copy keeps the old name, and its token is now out of date.
  await page.evaluate(
    ([k, v]) => window.localStorage.setItem(k as string, v as string),
    [KEY, JSON.stringify({ ...before, expiresAt: new Date(Date.now() - 60_000).toISOString() })] as const,
  );

  const guests: string[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/api/v1/auth/guest")) guests.push(r.url());
  });
  const login = page.waitForRequest((r) => r.url().endsWith("/api/v1/auth/login"), { timeout: 30_000 });
  await page.reload();

  // Only the identifier is looked at: the body also carries the secret.
  // Soft, so that a failure also shows what it cost the player below.
  const identifier = ((await login).postDataJSON() as { identifier: string }).identifier;
  expect.soft(identifier).toBe(before.playerId);

  // The renewal is over when the store holds another token than before.
  await page.waitForFunction(
    ([k, old]) => {
      const raw = window.localStorage.getItem(k as string);
      return raw !== null && (JSON.parse(raw) as { token: string }).token !== old;
    },
    [KEY, before.token] as const,
    { timeout: 30_000 },
  );
  const after = await stored(page);
  expect(after.playerId).toBe(before.playerId);
  expect(after.username).toBe(renamed);
  expect(after.secret).toBe(before.secret);
  expect(Date.parse(after.expiresAt)).toBeGreaterThan(Date.now());
  expect(guests).toEqual([]);
});
