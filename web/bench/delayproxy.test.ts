import { connect, createServer, type AddressInfo } from "node:net";
import { expect, test } from "vitest";
import { startProxy } from "./delayproxy";

// The corrections bench (bench/corrections.spec.ts) puts this proxy between
// a page and the server. If it scrambled or dropped bytes the page would
// break in ways that look like the game's fault, so the stream is checked
// here: everything arrives, in order, and not before the delay.

// echo answers every chunk with the same bytes.
function echo(): Promise<{ port: number; close(): void }> {
  const server = createServer((s) => s.on("data", (d) => s.write(d)));
  return new Promise((res) => server.listen(0, "127.0.0.1", () => res({ port: (server.address() as AddressInfo).port, close: () => server.close() })));
}

// roundTrip sends n numbered chunks, a burst every millisecond, and resolves
// with what came back and when the first byte did.
function roundTrip(port: number, n: number): Promise<{ got: string; want: string; firstAfterMs: number }> {
  return new Promise((res, rej) => {
    const s = connect({ host: "127.0.0.1", port });
    let got = "";
    let want = "";
    let first = -1;
    const t0 = performance.now();
    s.setNoDelay(true);
    s.on("error", rej);
    s.on("data", (d) => {
      if (first < 0) first = performance.now() - t0;
      got += d.toString();
      if (got.length === want.length && sent === n) {
        s.destroy();
        res({ got, want, firstAfterMs: first });
      }
    });
    let sent = 0;
    const burst = () => {
      for (let k = 0; k < 5 && sent < n; k++, sent++) {
        const chunk = `<${sent}>`;
        want += chunk;
        s.write(chunk);
      }
      if (sent < n) setTimeout(burst, 1);
    };
    s.on("connect", burst);
  });
}

test("the stream arrives whole and in order through delay and jitter", async () => {
  const up = await echo();
  const proxy = await startProxy("127.0.0.1", up.port, { delayMs: 6, jitterMs: 5 });
  try {
    const r = await roundTrip(proxy.port, 1500);
    expect(r.got).toBe(r.want);
  } finally {
    await proxy.close();
    up.close();
  }
});

test("nothing arrives before the delay of both directions", async () => {
  const up = await echo();
  const proxy = await startProxy("127.0.0.1", up.port, { delayMs: 30, jitterMs: 0 });
  try {
    const r = await roundTrip(proxy.port, 20);
    expect(r.got).toBe(r.want);
    // No upper bound: how late a loaded machine delivers says nothing about
    // the proxy, and a chunk is never released before its time.
    expect(r.firstAfterMs).toBeGreaterThanOrEqual(60);
  } finally {
    await proxy.close();
    up.close();
  }
});

test("with no delay the proxy passes everything straight through", async () => {
  const up = await echo();
  const proxy = await startProxy("127.0.0.1", up.port, { delayMs: 0, jitterMs: 0 });
  try {
    const r = await roundTrip(proxy.port, 300);
    expect(r.got).toBe(r.want);
  } finally {
    await proxy.close();
    up.close();
  }
});
