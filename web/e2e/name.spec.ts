import { expect, test, type Page, type WebSocket } from "@playwright/test";
import { freshName, leaveQueue, shot, stored, waitState, type Stored } from "./helpers";

// The player sees their name and may change it (section 3.7), against the
// real server: the name survives a reload as the same player, the next
// match carries it, a rename on the match-end screen starts nothing by
// itself, and on a phone the field takes a touch and the line fits.
//
// The server allows three renames an hour per account; every test here
// renames once, each with a guest of its own.

let pages: Page[] = [];

test.afterEach(async ({ request }) => {
  for (const p of pages) await leaveQueue(p, request);
  pages = [];
});

/** frames records what each of the page's WebSockets sends and receives. */
function frames(page: Page): { sockets: { ws: WebSocket; sent: string[]; got: string[] }[] } {
  const rec: { sockets: { ws: WebSocket; sent: string[]; got: string[] }[] } = { sockets: [] };
  page.on("websocket", (ws) => {
    const s = { ws, sent: [] as string[], got: [] as string[] };
    rec.sockets.push(s);
    ws.on("framesent", (f) => s.sent.push(String(f.payload)));
    ws.on("framereceived", (f) => s.got.push(String(f.payload)));
  });
  return rec;
}

/** renamedTo waits until the page stores name with a token other than before's. */
async function renamedTo(page: Page, name: string, before: Stored): Promise<Stored> {
  await page.waitForFunction(
    ([k, n, old]) => {
      const raw = window.localStorage.getItem(k as string);
      if (raw === null) return false;
      const v = JSON.parse(raw) as { username: string; token: string; nameStale?: boolean };
      return v.username === n && v.token !== old && v.nameStale !== true;
    },
    ["ghosttag.identity", name, before.token] as const,
    { timeout: 30_000 },
  );
  return stored(page);
}

/** typeName opens the editor and types name with real key presses. */
async function typeName(page: Page, name: string): Promise<void> {
  await page.getByRole("button", { name: "Change your name" }).click();
  const field = page.getByRole("textbox", { name: "Your name" });
  await expect(field).toBeFocused();
  await page.keyboard.press("ControlOrMeta+A");
  await page.keyboard.type(name);
  await expect(field).toHaveValue(name);
}

async function opens(page: Page): Promise<number> {
  return Number((await page.locator("body").getAttribute("data-opens")) ?? "0");
}

test("a changed name is there after a reload, and the player is the same", async ({ page }) => {
  pages.push(page);
  await page.goto("/play/");
  const before = await stored(page);
  await expect(page.locator(".top .self")).toHaveText(before.username);
  await expect(page.locator(".screen .me-line")).toContainText(`Playing as ${before.username}`);

  // W, A, S and D are the game's keys: typed into the field, they must
  // reach it.
  const name = freshName("Wasd");
  await typeName(page, name);
  await shot(page, "name-01-editing");
  await page.keyboard.press("Enter");

  const after = await renamedTo(page, name, before);
  expect(after.playerId).toBe(before.playerId);
  await expect(page.locator(".top .self")).toHaveText(name);
  await expect(page.locator(".screen .me-line")).toContainText(`Playing as ${name}`);
  await shot(page, "name-02-saved");

  const guests: string[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/api/v1/auth/guest")) guests.push(r.url());
  });
  await page.reload();
  const reloaded = await stored(page);
  expect(reloaded.playerId).toBe(before.playerId);
  expect(reloaded.username).toBe(name);
  await expect(page.locator(".top .self")).toHaveText(name);
  await expect(page.locator(".screen .me-line")).toContainText(`Playing as ${name}`);
  expect(guests).toEqual([]);
});

test("in the match after a rename, snap carries the new name", async ({ page }) => {
  pages.push(page);
  const rec = frames(page);
  await page.goto("/play/");
  const before = await stored(page);
  const name = freshName("Snap");
  await typeName(page, name);
  await page.keyboard.press("Enter");
  await renamedTo(page, name, before);

  // No opponent within five seconds: the bot. The name the room uses is
  // the one in the token the socket was opened with.
  await waitState(page, "COUNTDOWN_1", 30_000);
  const room = await page.locator("body").getAttribute("data-room");
  const snaps = rec.sockets
    .flatMap((s) => s.got)
    .map((f) => JSON.parse(f) as { type: string; room: string; data?: { t?: string; players?: { id: string; name: string }[] } })
    .filter((m) => m.type === "Game" && m.room === room && m.data?.t === "snap");
  expect(snaps.length).toBeGreaterThan(0);
  for (const s of snaps) expect(s.data!.players!.find((p) => p.id === before.playerId)?.name).toBe(name);
  await expect(page.locator(".top .self")).toHaveText(name);
  await shot(page, "name-03-match");
});

test("a rename on the match-end screen does not start a match by itself", async ({ browser }) => {
  // The quickest way to the end screen: two players are matched, one
  // leaves, and the other wins when the grace runs out.
  const a = await (await browser.newContext()).newPage();
  const b = await (await browser.newContext()).newPage();
  pages.push(a, b);
  const rec = frames(a);
  await Promise.all([a.goto("/play/"), b.goto("/play/")]);
  await Promise.all([waitState(a, "COUNTDOWN_1", 30_000), waitState(b, "COUNTDOWN_1", 30_000)]);
  const room = await a.locator("body").getAttribute("data-room");
  expect(room).not.toBeNull();
  expect(await b.locator("body").getAttribute("data-room")).toBe(room);
  await b.close();
  await waitState(a, "FINISHED", 30_000);
  await expect(a.locator('.screen[data-screen="end"]')).toBeVisible();

  const before = await stored(a);
  const opened = await opens(a);
  const queued: string[] = [];
  a.on("request", (r) => {
    if (r.method() === "POST" && r.url().endsWith("/api/v1/queue")) queued.push(r.url());
  });

  // Enter on the name as it is closes the field in the same key press; the
  // focus goes back to "Play again" only after it, or the same Enter would
  // press it.
  const field = a.getByRole("textbox", { name: "Your name" });
  await a.getByRole("button", { name: "Change your name" }).click();
  await expect(field).toBeFocused();
  await a.keyboard.press("Enter");
  await expect(field).toBeHidden();
  await expect(a.getByRole("button", { name: "Play again" })).toBeFocused();
  await expect(a.locator('.screen[data-screen="end"]')).toBeVisible();

  // Enter saves a new name: it must not reach "Play again" either.
  const name = freshName("End");
  await typeName(a, name);
  await expect(a.getByRole("button", { name: "Play again" })).toBeDisabled();
  await a.keyboard.press("Enter");
  await renamedTo(a, name, before);

  // The socket is reopened with the new token. Every join is sent before
  // the page counts the connection as open, so once it has, a join of the
  // finished room would already be on the wire.
  await expect.poll(() => opens(a), { timeout: 30_000 }).toBeGreaterThan(opened);
  const last = rec.sockets[rec.sockets.length - 1]!;
  expect(last.ws.url()).toContain(encodeURIComponent((await stored(a)).token));
  expect(last.sent.map((f) => JSON.parse(f) as { action: string }).filter((m) => m.action === "join")).toEqual([]);
  expect(queued).toEqual([]);
  await expect(a.locator('.screen[data-screen="end"]')).toBeVisible();
  expect(await a.locator("body").getAttribute("data-room")).toBe(room);
  await expect(a.locator(".screen .me-line")).toContainText(`Playing as ${name}`);
  await expect(a.getByRole("button", { name: "Play again" })).toBeFocused();
  await shot(a, "name-04-end");

  // Why the room is left when the match ends: the server refuses a join of
  // a finished room, and the client would read the refusal as a room to
  // give up on.
  const answer = await joinFinished(a, (await stored(a)).token, room!);
  expect(answer).toEqual({ type: "JoinRejected", room });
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

test("on a phone: the field takes a touch, and the name line fits", async ({ browser }, testInfo) => {
  const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
  const page = await ctx.newPage();
  pages.push(page);
  await page.goto("/play/");
  const before = await stored(page);
  const field = page.getByRole("textbox", { name: "Your name" });

  await page.getByRole("button", { name: "Change your name" }).tap();
  await expect(field).toBeFocused();
  // iOS zooms into a field whose text is under 16 px.
  expect(Number.parseFloat(await field.evaluate((e) => getComputedStyle(e).fontSize))).toBeGreaterThanOrEqual(16);
  // Away and back by touch: the stick must not take the touch on the field.
  await page.locator(".screen h1").tap();
  await expect(field).not.toBeFocused();
  await field.tap();
  await expect(field).toBeFocused();

  // The widest name there can be: sixteen characters, mostly W.
  const name = freshName("MW", 16, "W");
  await field.fill(name);
  await fits(page, ".screen .name-form");
  await testInfo.attach("phone-editing", { path: await shot(page, "name-05-phone-editing"), contentType: "image/png" });
  await page.getByRole("button", { name: "Save" }).tap();
  await renamedTo(page, name, before);

  await expect(page.locator(".screen .me-line")).toContainText(`Playing as ${name}`);
  await fits(page, ".screen .me-line");
  await fits(page, ".top");
  await testInfo.attach("phone-saved", { path: await shot(page, "name-06-phone-saved"), contentType: "image/png" });
});

/** fits: the element lies within the viewport's width and nothing in it overflows. */
async function fits(page: Page, selector: string): Promise<void> {
  const m = await page.locator(selector).evaluate((e) => {
    const r = e.getBoundingClientRect();
    const box = e.closest(".screen-box") ?? e;
    return { left: r.left, right: r.right, vw: window.innerWidth, over: e.scrollWidth - e.clientWidth, boxOver: box.scrollWidth - box.clientWidth };
  });
  expect(m.left).toBeGreaterThanOrEqual(0);
  expect(m.right).toBeLessThanOrEqual(m.vw);
  expect(m.over).toBeLessThanOrEqual(0);
  expect(m.boxOver).toBeLessThanOrEqual(0);
}
