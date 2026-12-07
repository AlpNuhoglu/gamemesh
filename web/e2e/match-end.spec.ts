import { expect, test, type Page } from "@playwright/test";
import { leaveQueue, stored, waitState } from "./helpers";

// The match-end screen stays until the player presses "Play again"
// (section 3.7), against the real server: a connection that drops there and
// comes back must not put the player into a new search by itself.

let pages: Page[] = [];

test.afterEach(async ({ request }) => {
  for (const p of pages) await leaveQueue(p, request);
  pages = [];
});

interface Conn {
  sent: string[];
  /** drop closes the connection as a server that is shutting down does. */
  drop: () => Promise<void>;
}

/**
 * proxied puts the test between the page and the server's WebSocket: every
 * frame goes through unchanged, what the page sends is recorded, and the
 * test can drop a connection.
 */
async function proxied(page: Page): Promise<Conn[]> {
  const conns: Conn[] = [];
  await page.routeWebSocket(/\/ws\?/, (ws) => {
    const server = ws.connectToServer();
    const c: Conn = { sent: [], drop: () => ws.close({ code: 1001, reason: "server shutting down" }) };
    conns.push(c);
    ws.onMessage((m) => {
      c.sent.push(String(m));
      server.send(m);
    });
    server.onMessage((m) => ws.send(m));
  });
  return conns;
}

async function opens(page: Page): Promise<number> {
  return Number((await page.locator("body").getAttribute("data-opens")) ?? "0");
}

function actions(c: Conn): string[] {
  return c.sent.map((f) => (JSON.parse(f) as { action: string }).action);
}

test("a connection that drops on the match-end screen comes back without starting a search", async ({ browser }) => {
  // The quickest way to the end screen: two players are matched, one
  // leaves, and the other wins when the grace runs out.
  const a = await (await browser.newContext()).newPage();
  const b = await (await browser.newContext()).newPage();
  pages.push(a, b);
  const conns = await proxied(a);
  await Promise.all([a.goto("/play/"), b.goto("/play/")]);
  await Promise.all([waitState(a, "COUNTDOWN_1", 30_000), waitState(b, "COUNTDOWN_1", 30_000)]);
  const room = await a.locator("body").getAttribute("data-room");
  expect(room).not.toBeNull();
  expect(await b.locator("body").getAttribute("data-room")).toBe(room);
  await b.close();
  await waitState(a, "FINISHED", 30_000);
  await expect(a.locator('.screen[data-screen="end"]')).toBeVisible();

  // The match was played on this connection: the proxy sees what the page
  // sends.
  expect(conns).toHaveLength(1);
  expect(actions(conns[0]!)).toContain("join");

  const queued: string[] = [];
  a.on("request", (r) => {
    if (r.method() === "POST" && r.url().endsWith("/api/v1/queue")) queued.push(r.url());
  });
  const opened = await opens(a);
  await conns[0]!.drop();

  // The page counts a connection as open only after it has sent the join
  // of the room it is in; so once the count has gone up, a join of the
  // finished room would already be with the proxy.
  await expect.poll(() => opens(a), { timeout: 30_000 }).toBeGreaterThan(opened);
  expect(conns).toHaveLength(2);
  expect.soft(actions(conns[1]!)).toEqual([]);

  // A page that had joined the finished room would be refused and would
  // queue by itself: the server's answer to a join comes within the second.
  await a.waitForTimeout(2_000);
  expect.soft(actions(conns[1]!)).toEqual([]);
  expect.soft(queued).toEqual([]);
  await expect.soft(a.locator('.screen[data-screen="end"]')).toBeVisible();
  expect(await a.locator("body").getAttribute("data-room")).toBe(room);

  // Why the room is left when the match ends: the server refuses a join of
  // a finished room, and the client reads a refusal as a room to give up on.
  expect(await joinFinished(a, (await stored(a)).token, room!)).toEqual({ type: "JoinRejected", room });

  // "Play again" still starts the search, on the connection that came back.
  await a.getByRole("button", { name: "Play again" }).click();
  await expect.poll(() => queued.length, { timeout: 30_000 }).toBe(1);
  await expect(a.locator('.screen[data-screen="end"]')).toBeHidden();
});

/** joinFinished joins room on a WebSocket of its own and returns the server's first answer. */
async function joinFinished(page: Page, token: string, room: string): Promise<unknown> {
  return page.evaluate(
    ([token, room]) =>
      new Promise((resolve, reject) => {
        const ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws?token=${encodeURIComponent(token)}`);
        ws.onopen = () => ws.send(JSON.stringify({ action: "join", room }));
        ws.onmessage = (e) => {
          const m = JSON.parse(String(e.data)) as { type: string; room: string };
          if (m.type === "Game") return;
          resolve({ type: m.type, room: m.room });
          ws.close();
        };
        ws.onerror = () => reject(new Error("socket error"));
      }),
    [token, room] as const,
  );
}
