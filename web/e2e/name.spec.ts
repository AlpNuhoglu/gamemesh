import { expect, test, type Page, type WebSocket } from "@playwright/test";
import { freshName, leaveQueue, shot, stored, waitState, type Stored } from "./helpers";

// The player sees their name and may change it (section 3.7), against the
// real server: the name survives a reload as the same player, a name with a
// bad word is refused where it was typed, the next match carries the name,
// the match-end screen has no name line, and on a phone the field takes a
// touch and the line fits.
//
// The server allows three renames an hour per account; a test here renames
// once at most, each with a guest of its own.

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

test("a name with a bad word is refused in the field, and the player keeps their name", async ({ page }) => {
  pages.push(page);
  await page.goto("/play/");
  const before = await stored(page);
  const field = page.getByRole("textbox", { name: "Your name" });
  const said = page.locator('.screen [role="alert"]');

  // Three disguises of words on the public lists (Turkish, English, and a
  // stretched letter). A refused name is not a rename: the hourly limit
  // does not count it, so one guest can try all three.
  for (const bad of ["Orospu99", "xXbl0wj0bXx", "kuuurwa"]) {
    await typeName(page, bad);
    await page.keyboard.press("Enter");
    await expect(said).toHaveText("That name is not allowed. Try another one.");
    await expect(field).toHaveValue(bad);
    await page.keyboard.press("Escape");
    await expect(field).toBeHidden();
  }
  expect((await stored(page)).username).toBe(before.username);
  await expect(page.locator(".top .self")).toHaveText(before.username);

  // An ordinary name that holds a listed word inside it ("anal") is taken.
  const name = freshName("Kanal");
  await typeName(page, name);
  await page.keyboard.press("Enter");
  await renamedTo(page, name, before);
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

test("the match-end screen has no name line: the name stays in the top strip", async ({ browser }) => {
  // The quickest way to the end screen: two players are matched, one
  // leaves, and the other wins when the grace runs out.
  const a = await (await browser.newContext()).newPage();
  const b = await (await browser.newContext()).newPage();
  pages.push(a, b);
  await Promise.all([a.goto("/play/"), b.goto("/play/")]);
  const me = await stored(a);
  // While looking, the line is there to see: what is checked below is the
  // end screen, not a line that never shows.
  await expect(a.locator(".screen .name-line")).toBeVisible();
  await expect(a.locator(".screen .me-line")).toContainText(`Playing as ${me.username}`);
  await Promise.all([waitState(a, "COUNTDOWN_1", 30_000), waitState(b, "COUNTDOWN_1", 30_000)]);
  await b.close();
  await waitState(a, "FINISHED", 30_000);
  await expect(a.locator('.screen[data-screen="end"]')).toBeVisible();
  await expect(a.getByRole("button", { name: "Play again" })).toBeFocused();

  await expect(a.locator(".screen .name-line")).toBeHidden();
  await expect(a.getByRole("button", { name: "Change your name" })).toBeHidden();
  // What the box shows (hidden text is not in innerText).
  expect(await a.locator(".screen-box").innerText()).not.toContain("Playing as");
  await expect(a.locator(".top .self")).toHaveText(me.username);
  await shot(a, "name-04-end");

  // Looking again, the line and its control are back.
  await a.getByRole("button", { name: "Play again" }).click();
  await expect(a.locator('.screen[data-screen="looking"]')).toBeVisible();
  await expect(a.locator(".screen .name-line")).toBeVisible();
  await expect(a.locator(".screen .me-line")).toContainText(`Playing as ${me.username}`);
  await expect(a.getByRole("button", { name: "Change your name" })).toBeVisible();
});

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
