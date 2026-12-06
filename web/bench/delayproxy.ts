import { connect, createServer, type Server, type Socket } from "node:net";

// A TCP proxy that holds every chunk for a while: the network between one
// player and the server, for the corrections bench. Each direction is
// delayed by delayMs, plus or minus up to jitterMs chosen per chunk, and
// chunks leave in the order they came, as on a TCP stream, where a late
// segment holds back the ones behind it.
//
// It delays; it does not lose. Loss on a real path shows on a stream as a
// stall of a retransmission timeout, and that is not modelled here: the
// loss rows of docs/latency.md were made with tc netem on a container's
// interface.

export interface Net {
  /** One way, in milliseconds: the round trip is twice this. */
  delayMs: number;
  /** Each chunk's delay is delayMs ± up to this, uniform. */
  jitterMs: number;
}

export interface Proxy {
  port: number;
  close(): Promise<void>;
}

// pipe forwards from to to through the delay. An end or an error travels
// behind the data that came before it.
//
// Everything waits in one queue per direction and leaves from its head. A
// timer per chunk would not do: timers are rounded to whole milliseconds, so
// two chunks due at the same moment could fire in the wrong order and the
// stream would arrive scrambled.
function pipe(from: Socket, to: Socket, net: Net): void {
  const queue: { at: number; fn: () => void }[] = [];
  let timer: ReturnType<typeof setTimeout> | null = null;
  const drain = () => {
    timer = null;
    while (queue.length > 0 && queue[0]!.at <= performance.now()) queue.shift()!.fn();
    if (queue.length > 0) timer = setTimeout(drain, Math.max(0, Math.ceil(queue[0]!.at - performance.now())));
  };
  const later = (fn: () => void) => {
    // No network: nothing is held, not even for a turn of the event loop.
    if (net.delayMs === 0 && net.jitterMs === 0) return fn();
    const jitter = net.jitterMs > 0 ? (Math.random() * 2 - 1) * net.jitterMs : 0;
    // A chunk whose own time comes before that of the one in front still
    // waits behind it in the queue: a late one holds back those behind it.
    const at = performance.now() + Math.max(0, net.delayMs + jitter);
    queue.push({ at, fn });
    if (timer === null) timer = setTimeout(drain, Math.max(0, Math.ceil(at - performance.now())));
  };
  from.on("data", (chunk: Buffer) => later(() => { if (!to.destroyed) to.write(chunk); }));
  from.on("end", () => later(() => to.end()));
  from.on("error", () => later(() => to.destroy()));
  from.on("close", () => later(() => { if (!to.destroyed) to.end(); }));
}

/** startProxy listens on a free local port and forwards to host:port through net. */
export function startProxy(host: string, port: number, net: Net): Promise<Proxy> {
  const open = new Set<Socket>();
  const server: Server = createServer((client) => {
    const upstream = connect({ host, port });
    for (const s of [client, upstream]) {
      s.setNoDelay(true);
      open.add(s);
      s.on("close", () => open.delete(s));
    }
    pipe(client, upstream, net);
    pipe(upstream, client, net);
  });
  return new Promise((resolve, reject) => {
    server.on("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      if (addr === null || typeof addr === "string") return reject(new Error("no port"));
      resolve({
        port: addr.port,
        close: () =>
          new Promise<void>((done) => {
            for (const s of open) s.destroy();
            server.close(() => done());
          }),
      });
    });
  });
}
