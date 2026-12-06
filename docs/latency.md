# In-game latency

How long one player's message takes to reach the other player over WebSocket,
how that time splits between the server and everything around it, and what each
change to the server did to it. Updated after every change.

The load-test figures in the README (matchmaking p95 27–31 ms at 500 virtual
users, and the others in that table) are HTTP request latency under load. They
say nothing about this path.

## What is measured

A client sends `{"action":"relay","room":"…","data":…}`; the WebSocket service
fans it out from its in-memory hub to the room's other members as
`{"type":"Relay","room":"…","from":"<player>","data":…}`
(`internal/wsgateway/relay.go`). The message does not touch NATS JetStream,
Redis or the outbox.

`scripts/latencybench` creates 2N players, pairs them through matchmaking, and in
each pair sends 550 messages of 120 bytes, one every 50 ms, from one player to
the other. The first 50 are warm-up and discarded.

| Stage | Where the clock is | How |
|---|---|---|
| Client sent → client received | The bench process | Both players are in one process, so the send time (`time.Since(processStart)`, monotonic) travels in the payload and is subtracted on receipt. Percentiles are exact, over all pairs pooled. |
| Server read → fan-out queued (`process`) | The server | `gamemesh_ws_relay_duration_seconds{stage}`, scraped before and after the counted window. The mean is exact (Δsum/Δcount); percentiles are interpolated within histogram buckets. |
| Wait in the receiver's send buffer (`queue`) | The server | Same histogram. |
| Frame write (`write`) | The server | Same histogram. |
| Server read → server wrote (`total`) | The server | Same histogram. |
| Network | The bench process | WebSocket ping → pong round trip on every connection. A cross-check, not a subtraction: pings are sparse (20 per connection) and travel as control frames. |

Client and server clocks are never subtracted from each other. "Outside the
server" below is end-to-end minus the server's `total`.

## Production

The number to quote. Measured 2026-11-12 on commit `1554985`, from a laptop on
a home connection in İstanbul to `wss://api.gamemesh.app`, a netcup VPS in
Nuremberg: TLS, Traefik, then one websocket replica on the single-node k3s
cluster (2 vCPU, 4 GB). One run per row, 550 messages per pair, the first 50
discarded.

The 40 ms belongs to that pair of places. A TCP connect from the same laptop to
the same data centre took 42–46 ms when the server was chosen (2026-10-20,
`docs/deployment-phase1-plan.md`): one round trip, the same distance. A third
run two days later was slower, on the network side
([below](#a-third-run-two-days-later)).

| Pairs | Samples | Lost | p50 ms | p95 ms | p99 ms | max ms | Ping RTT p50 | Ping RTT p95 |
|---|---|---|---|---|---|---|---|---|
| 1 | 500 | 0 | 39.867 | 41.705 | 42.826 | 47.110 | 39.963 ms | 41.685 ms |
| 10 | 5 000 | 0 | 41.691 | 44.995 | 47.987 | 138.034 | 41.564 ms | 44.126 ms |

- **It is all network.** End-to-end p50 and the ping round trip differ by
  0.10 ms and 0.13 ms, in opposite directions. The server held each message
  for 0.15 ms and 0.12 ms on average (below), under half a percent of these
  40 ms.
- **The 40 ms is this client's path, twice.** A message goes sender → server →
  receiver, and both ends were the same laptop. Two real players each bring
  their own path to the server.
- The two rows were measured ten hours apart (01:14 and 11:42 UTC): the first
  attempt at ten pairs was lost when the laptop went to sleep mid-run. They
  should not be read as "ten pairs is 1.8 ms slower than one".
- **The 138 ms maximum at ten pairs is one message, and it was not the
  server:** no message spent more than 2.5 ms inside it in that window (below).
  It was recorded, not traced.
- 50 pairs were not run against production.
- The bench ran without `-cleanup-dsn`. 42 bench accounts remain in production
  (2, 20 from the lost run, 20), recognisable by `bench…@latencybench.invalid`.

### A third run, two days later

Made on 2026-11-14 at 19:29 UTC (22:29 in İstanbul, a Saturday) on commit
`ce16c44`, from the same laptop: one pair, to put traffic on the status page's
relay panels for the picture in the README. It was not meant as a measurement.
It is recorded because it does not look like the first two.

| Pairs | Samples | Lost | p50 ms | p95 ms | p99 ms | max ms | Ping RTT p50 | Ping RTT p95 |
|---|---|---|---|---|---|---|---|---|
| 1 | 500 | 0 | 73.134 | 117.193 | 391.195 | 541.095 | 65.837 ms | 130.462 ms |

- **The network round trip was longer and less even.** The ping on the run's
  own two sockets came back in 66 ms at p50 and 130 ms at p95, against 40 ms
  and 42 ms two days earlier. It is 40 pings, so a coarse figure.
- **The server was not the difference.** It held each message for 0.20 ms on
  average and none for as long as 5 ms (below): 0.28 % of the 73 ms, and
  nothing near the 541 ms maximum.
- Why the path was slower that evening was not looked into: the hour, the
  connection and the laptop itself were not told apart.
- **So 40 ms is what this path gave twice, not a floor it holds.** The client's
  connection is part of the number.
- Two more bench accounts stay in production: 44 in all.

### Inside the server, in production

`/metrics` is not public, so the bench could not scrape the stage histogram
the way it does locally. These are the same counters read afterwards from
production's Prometheus, as the difference across each run's window
(01:13:45–01:15:00 and 11:42:15–11:43:30 UTC on 2026-11-12, 19:29:30–19:31:30
UTC on 2026-11-14). The counts in each window are exactly the run's messages,
warm-up included (550, 5 500 and 550).

| Pairs | Messages | process mean | queue mean | write mean | total mean | total ~p95 | total ~p99 | Slower than 2.5 ms | Shed | Rejected |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | 550 | 0.065 ms | 0.036 ms | 0.068 ms | 0.148 ms | 0.249 ms | 0.480 ms | 0 | 0 | 0 |
| 10 | 5 500 | 0.050 ms | 0.027 ms | 0.056 ms | 0.116 ms | 0.243 ms | 0.428 ms | 0 | 0 | 0 |
| 1, third run | 550 | 0.089 ms | 0.060 ms | 0.086 ms | 0.203 ms | 0.458 ms | 1.375 ms | 1 | 0 | 0 |

Means are exact (Δsum/Δcount); p95 and p99 are interpolated within histogram
buckets, as in the local tables.

- **0.37 %, 0.28 % and 0.28 % of the end-to-end p50** (0.148 of 39.867 ms,
  0.116 of 41.691 ms, 0.203 of 73.134 ms).
- **More than locally at the same loads** (0.11–0.13 ms at one pair and
  0.05–0.06 ms at ten, on a 14-core laptop against two vCPUs here). Why was
  not looked into. Across everything measured, local and production, the
  server's mean share is 0.02–0.20 ms.
- **The third run is the slowest of the three inside the server,** and the one
  with a message over 2.5 ms (one of 550, under 5 ms). The websocket pod had
  started three minutes before it (19:26:54 UTC, the deploy of `ce16c44`) and
  these were the first messages it relayed. Whether that is the reason was not
  looked into.

## Baseline

Measured 2026-11-11 on commit `2b233e8`, before any latency change.

**Environment.** Bench and server on the same machine: Apple M4 Pro (14 cores),
macOS 27.0.1, Docker Desktop 29.9.2 (Linux VM, 14 CPUs, 8 GB). The server is
the `docker compose` stack, one websocket container; the bench runs natively on
macOS and reaches it at `ws://localhost:8084`, so every message crosses Docker
Desktop's port forwarding twice. There is no real network here: these numbers
describe the server and the local plumbing, not what a player sees; for that,
see [Production](#production).

### End to end, direct to the websocket service

Three runs per row; the value is the median of the three, the range is their
minimum and maximum. No run lost, duplicated or reordered a message, and the
server shed and rejected none.

| Pairs | Samples per run | Lost | p50 ms | p95 ms | p99 ms | max ms |
|---|---|---|---|---|---|---|
| 1 | 500 | 0 | 1.295 (1.281–1.610) | 2.147 (2.013–2.295) | 2.824 (2.514–2.851) | 3.889 (3.559–5.871) |
| 10 | 5 000 | 0 | 0.542 (0.537–0.563) | 1.142 (1.072–1.293) | 1.918 (1.563–1.954) | 3.787 (3.638–7.611) |
| 50 | 25 000 | 0 | 0.283 (0.280–0.299) | 0.392 (0.389–0.422) | 0.599 (0.587–0.603) | 4.545 (2.734–6.514) |

### Inside the server

Median of the same three runs. Means are exact; p95 and p99 are bucket
estimates.

| Pairs | process mean | queue mean | write mean | total mean | total ~p95 | total ~p99 |
|---|---|---|---|---|---|---|
| 1 | 0.057 ms | 0.030 ms | 0.062 ms | 0.131 ms | 0.245 ms | 0.404 ms |
| 10 | 0.023 ms | 0.014 ms | 0.030 ms | 0.058 ms | 0.173 ms | 0.240 ms |
| 50 | 0.009 ms | 0.006 ms | 0.012 ms | 0.022 ms | 0.043 ms | 0.050 ms |

### Where the time goes

| Pairs | End-to-end p50 | Server total (mean) | Outside the server | Ping RTT p50 |
|---|---|---|---|---|
| 1 | 1.295 ms | 0.131 ms (10%) | 1.164 ms (90%) | 0.983 ms |
| 10 | 0.542 ms | 0.058 ms (11%) | 0.484 ms (89%) | 0.552 ms |
| 50 | 0.283 ms | 0.022 ms (8%) | 0.261 ms (92%) | 0.320 ms |

### Through the gateway

The same run with the bench connected to the gateway's `/ws` proxy
(`ws://localhost:8080`) instead of the websocket service. One run per row.
Production does not take this hop: the ingress routes `/ws` straight to the
websocket service.

| Pairs | p50 ms | p95 ms | p99 ms | vs direct p50 |
|---|---|---|---|---|
| 1 | 1.997 | 2.534 | 3.079 | +0.702 |
| 10 | 0.660 | 1.334 | 2.145 | +0.118 |
| 50 | 0.344 | 0.462 | 0.653 | +0.061 |

### Reading these numbers

- **The server holds a message for 0.02–0.13 ms on average.** About nine tenths
  of the local end-to-end time is outside it: Docker Desktop's port forwarding,
  the loopback, and the bench process itself.
- **More pairs is faster, not slower.** One pair sends 20 messages a second, so
  each message finds the path idle: goroutines parked, the VM's network path
  asleep. Every stage pays a wake-up, the server's included (0.131 ms at one
  pair, 0.022 ms at fifty, for the same work). At 50 pairs (1 000 messages a
  second) everything stays warm. The one-pair row measures wake-up latency more
  than work; a real client, idle between packets, sees the same effect.
- **Noise floor.** At one pair the three runs' p50 spans 0.33 ms; at 50 pairs,
  0.02 ms. A change must move a number by more than its row's span to count.
  The 50-pair row is the one that can resolve small differences.
- **The tail.** The slowest message of a run takes 2.7–7.6 ms at every load,
  which at 50 pairs is about ten times p99. The likely cause is a garbage
  collection pause or a scheduling delay, in the server, the bench process or
  the Docker VM. It was recorded, not investigated.

## Changes

Measured 2026-11-12 on the same machine, after Docker Desktop had been
restarted. The restart alone moved the numbers (one pair: p50 1.071 ms against
the baseline's 1.295 ms, on the same code), so every change is compared with a
control taken in the same session, never with the baseline table. Each change
gets three runs at 50 pairs and counts only if it moves p50 outside the
control's range.

No change to the server made the relay faster, and none is in the code. The
server's share was 0.02 ms of 0.29 ms to begin with.

| Item | What was tried | 50 pairs p50 | Against control | Outcome |
|---|---|---|---|---|
| Control | Nothing | 0.290 ms (0.275–0.296) | | |
| B1 | Boundary tests; no runtime change | 0.290 ms (the control is this commit) | 0 ms | Tests kept |
| B2 | Explicit `SetNoDelay(true)` | 0.293 ms (0.286–0.297) | +0.003 ms, inside the noise | Reverted; test kept |
| B3 | Nothing: compression is not negotiated | | | Test kept |
| B4 | Nothing: no batching on the path | | | |
| B5 | Nothing in production; measured the local gateway hop | 0.333 ms (0.329–0.339) through the gateway | +0.043 ms for the hop | Production already direct |
| B6 | Nothing: no wait in the write path | | | |

### Control

Commit `afbff13`, direct to the websocket service. Median of three runs, range
in brackets.

| Pairs | p50 ms | p95 ms | p99 ms | Server total (mean) |
|---|---|---|---|---|
| 1 | 1.071 (0.987–1.186) | 1.578 (1.461–1.596) | 1.949 (1.800–2.004) | 0.108 ms |
| 10 | 0.473 (0.461–0.485) | 0.903 (0.882–0.969) | 1.275 (1.183–1.285) | 0.053 ms |
| 50 | 0.290 (0.277–0.293) | 0.426 (0.402–0.428) | 0.590 (0.573–0.628) | 0.024 ms |
| 50, repeated after B2 | 0.290 (0.275–0.296) | 0.389 (0.369–0.400) | 0.544 (0.541–0.601) | 0.022 ms |

The six 50-pair control runs span 0.275–0.296 ms at p50 and 0.369–0.428 ms at
p95. That is the noise floor: 0.02 ms at p50.

### B1. Keep game traffic off the durable path: 0 ms, boundary pinned

No game message ever went through JetStream or the outbox. The relay was built
hub-direct, so there was nothing to move and nothing gained. What B1 leaves is
the boundary as four checks on the source
(`internal/wsgateway/boundary_test.go`):

- `relay.go` imports neither the event bus, the outbox nor a transport;
- only `bridge.go`, the consumer, imports the event bus;
- the WebSocket service contains no `Publish` call, so nothing a client sends
  can be put on the bus;
- the relay's frame type is not the name of a durable event.

Run unchanged against the experiment below, three of the four failed. The
first passed, because the experiment put its publish in a new file and that
check reads only `relay.go`; the second and third are the ones that catch a
reroute.

#### EXPERIMENT: the same message through JetStream

This is not a before and after. The relay never took this route, and nothing
was made faster by not taking it. It is a one-off measurement of what the
durable route would cost for the same message, on branch
[`exp/relay-jetstream`](https://github.com/AlpNuhoglu/gamemesh/tree/exp/relay-jetstream)
(`04064a2`). The branch is kept so the number can be reproduced; it is not
merged and must not be: three of the boundary tests are skipped on it.

In that build an accepted relay message is published to a JetStream stream of
its own the way backend events are (synchronous publish, waiting for the
JetStream ack; file storage), consumed back by the websocket service's own
bridge consumer and its worker pool, and only then queued for the room.

| Pairs | Direct p50 | JetStream p50 | Difference | Direct p99 | JetStream p99 | Server total, direct | Server total, JetStream |
|---|---|---|---|---|---|---|---|
| 1 | 1.071 ms | 2.737 ms (1.795–2.824) | +1.666 ms | 1.949 ms | 4.627 ms | 0.108 ms | 1.074 ms |
| 10 | 0.473 ms | 0.812 ms (0.708–0.816) | +0.339 ms | 1.275 ms | 2.861 ms | 0.053 ms | 0.365 ms |
| 50 | 0.290 ms | 0.382 ms (0.375–0.388) | +0.092 ms | 0.590 ms | 0.873 ms | 0.024 ms | 0.144 ms |

Three runs per row, same session as the control; no run lost or reordered a
message.

- The server holds the message six to ten times longer. Most of it is the
  publish: the sender's read loop waits 0.12–0.83 ms for the ack before it can
  read the next message.
- This is JetStream at its best: NATS on the same host, one stream replica, an
  idle stream. A slow or unreachable NATS would hold every relay for up to the
  5 s publish timeout, where the direct path does not depend on it at all.
- The outbox route (a Postgres insert, then the relay's poll) was not measured.

### B2. Nagle: already off, explicit call reverted (0 ms)

Checked first, on the socket: `TCP_NODELAY`, read with `getsockopt` from the
server's side of a real upgraded connection, is on. On macOS and on Linux, in
the Go 1.26.11 image the service is built from. Go sets it on every TCP socket
it creates.

Then measured anyway, with an explicit `SetNoDelay(true)` after the upgrade:

| | p50 ms | p95 ms | p99 ms | Server total (mean) |
|---|---|---|---|---|
| Control, before | 0.290 (0.277–0.293) | 0.426 | 0.590 | 0.024 ms |
| Explicit `SetNoDelay(true)` | 0.293 (0.286–0.297) | 0.408 | 0.559 | 0.023 ms |
| Control, after | 0.290 (0.275–0.296) | 0.389 | 0.544 | 0.022 ms |

No difference, so the call was not committed. What is kept is the check
(`nodelay_test.go`), which fails if the option is ever off; it was seen to fail
with `SetNoDelay(false)`. Not checked: the sockets of Traefik, which sits in
front of the service in production.

### B3. Compression: already off (no change)

The upgrader never sets `EnableCompression`, and gorilla negotiates
`permessage-deflate` only when it is set. Checked on the wire: a client that
offers the extension gets a handshake without `Sec-WebSocket-Extensions`
(`compression_test.go`, seen to fail with compression enabled). Writing
`EnableCompression: false` would produce the same binary, so there was nothing
to measure.

### B4. Batching: none on this path (no change)

The batching in this codebase is in the outbox relay's poll, the matchmaking
tick and the presence heartbeat. The WebSocket path has none: a relay frame
goes from the fan-out into the receiver's send buffer and is written by the
next wake-up of its writer. The `queue` stage shows it: 0.006 ms mean and
0.022 ms p99 at 50 pairs. A batch window, even the 16 ms one, would appear
there.

### B5. Extra hop: production has none; the gateway hop costs 0.04 ms (no change)

In production the ingress routes `/ws` straight to the websocket service. The
gateway's `/ws` proxy is reachable only locally, and going through it costs:

| 50 pairs | p50 ms | p95 ms | p99 ms |
|---|---|---|---|
| Direct (control) | 0.290 (0.277–0.293) | 0.426 | 0.590 |
| Through the gateway | 0.333 (0.329–0.339) | 0.489 | 0.664 |

+0.043 ms at p50, outside the noise. The route was left in place: it is not on
the production path, and local clients that care connect to `:8084`, as the
bench and the k6 script already do.

### B6. Write path: no wait found (no change)

The writer's only ticker is the 54 s ping. Each message is one `WriteMessage`,
which writes one frame to the socket at once; a relay frame is under 300 bytes
and the write buffer is 1024. Measured at 50 pairs: `write` 0.013 ms mean and
0.035 ms p99, `queue` 0.006 ms. End-to-end p50 (0.290 ms) is no more than the
ping round trip (0.32 ms), so nothing waits after the write either.

Seen and left alone, since the whole server share is 0.024 ms: the fan-out
takes the hub's read lock, which joins and disconnects hold for writing; and
the read side allocates for every message.

## Message classes

| Class | Messages | Path | Guarantee |
|---|---|---|---|
| Ephemeral | `relay` in an opaque-relay room (movement, position, input) | client → hub → clients, in memory, unread | At-most-once; shed for a slow receiver; one replica only |
| Ephemeral | `relay` in a validated room (Ghost Tag `pos`, `ping`), and the room's answers as `Game` frames | client → hub → the room's game → clients, in memory | Same |
| Ephemeral | `PlayerJoined`, `PlayerLeft`, `JoinRejected` (room notices) | hub → clients | Same |
| Durable | `MatchFound`, `LeaderboardUpdated`, presence | service → JetStream → websocket bridge | At-least-once |
| Durable | `PlayerRegistered`, `PlayerUpdated`, `SessionRevoked` | Postgres outbox → relay → JetStream | Never lost once committed |

Anything that must not be lost goes through a durable path, never through
`relay`. Until Ghost Tag that meant the REST API. A validated room produces its
match result on the server, and a ranked result is written to Redis by the
WebSocket service in one transaction keyed by the room (design doc, section 4);
what reaches the players about it (`match_end`) is still an ephemeral `Game`
frame. That store is not built yet: every match is unranked so far.

## Validated rooms (Ghost Tag), measured 2026-11-17

Ghost Tag adds a second mode to the room. An **opaque-relay** room is what the
sections above measure: the server passes the data on unread. In a
**validated room** the server opens each position packet, validates it
(speed, turn, arena), checks for a capture, and broadcasts a `pos` of its own;
the client's packet never reaches the other player (`internal/wsgateway/game.go`,
`internal/ghosttag`). The design rule (Ghost Tag design doc, section 9, Note B) is
that what this costs is measured, not assumed. Three measurements answer it.

All runs: local stack (`docker compose`), Docker Desktop on an M4 Pro,
10 pairs, 500 counted messages per pair, every 50 ms, the same session.
`scripts/latencybench -mode ghosttag` drives a validated room (it is local
only and refuses any non-loopback address); its matches are unranked.

### 1. The opaque relay, before and after this work

Adding validated rooms changed the relay's own path in one place: the frame is
now built under the hub's read lock, after a lookup that the room is not a
validated room. The WebSocket container was switched between the image built
at `b58b893` (before) and at the Ghost Tag branch (after), the rest of the
stack unchanged, in the order before, after, before, after, before, after.
Payload 120 bytes, as in the earlier runs.

| Run | Image | End-to-end p50 | p95 | Server `process` mean (exact) | `process` p95 (estimate) | Server `total` mean |
|---|---|---|---|---|---|---|
| 1 | before | 0.546 ms | 1.154 ms | 0.025 ms | 0.053 ms | 0.060 ms |
| 2 | after | 0.543 ms | 1.194 ms | 0.025 ms | 0.061 ms | 0.062 ms |
| 3 | before | 0.542 ms | 1.282 ms | 0.024 ms | 0.050 ms | 0.060 ms |
| 4 | after | 0.563 ms | 1.262 ms | 0.026 ms | 0.063 ms | 0.063 ms |
| 5 | before | 0.562 ms | 1.266 ms | 0.025 ms | 0.057 ms | 0.064 ms |
| 6 | after | 0.558 ms | 1.364 ms | 0.026 ms | 0.061 ms | 0.062 ms |

End to end there is no difference: the before and after p50s overlap
(0.542–0.562 ms against 0.543–0.563 ms). Inside the server there is a small,
consistent one: the exact `process` mean goes from 0.0247 to 0.0257 ms on
average (+1 µs), and the `process` p95 of every "after" run is above that of
every "before" run (about +8 µs; a bucket estimate, the buckets there are 25,
50 and 100 µs). The README's 0.02–0.20 ms for the server's share still holds.

### 2. Opaque relay against validated room

The same image (after), alternating the two modes: relay, validated, relay,
validated, relay, validated. To compare the path and nothing else, both send
every 50 ms and the relay's payload is cut to 65 bytes, the size of a Ghost
Tag `pos`. Every validated run: 0 lost, 0 positions corrected by the server
(`clipped=0`), no warning.

| Run | Mode | End-to-end p50 | p95 | `process` mean (exact) | `process` p95 (estimate) | `queue` mean | `total` mean |
|---|---|---|---|---|---|---|---|
| 1 | relay | 0.583 ms | 1.453 ms | 0.028 ms | 0.074 ms | 0.017 ms | 0.068 ms |
| 2 | validated | 0.540 ms | 1.121 ms | 0.038 ms | 0.093 ms | 0.007 ms | 0.073 ms |
| 3 | relay | 0.538 ms | 1.194 ms | 0.024 ms | 0.060 ms | 0.015 ms | 0.059 ms |
| 4 | validated | 0.534 ms | 1.122 ms | 0.037 ms | 0.092 ms | 0.007 ms | 0.071 ms |
| 5 | relay | 0.505 ms | 1.090 ms | 0.023 ms | 0.049 ms | 0.015 ms | 0.057 ms |
| 6 | validated | 0.530 ms | 1.106 ms | 0.039 ms | 0.094 ms | 0.008 ms | 0.075 ms |

The relay's stages are read from `gamemesh_ws_relay_duration_seconds`, the
validated room's from `gamemesh_ws_game_duration_seconds`; both have the same
four stages, measured at the same points (read from the socket, queued for the
receiver, written).

- **`process` is about 13 µs longer** in a validated room: 0.038 ms on average
  against 0.025 ms. It is the stage that does the extra work: the packet is
  handed to the room's goroutine, decoded, validated, written to the ring,
  checked for a capture, and a new `pos` is encoded.
- **`queue` is about 8 µs shorter**, and the server's `total` ends up 12 µs
  longer: 0.073 ms against 0.061 ms. Why `queue` is shorter was not
  investigated; it is reported as measured.
- **End to end there is no difference** at this resolution: 0.530–0.540 ms
  against 0.505–0.583 ms. The 12 µs is 0.03 % of the 40 ms a message takes in
  production.

### 3. The per-packet work alone

`go test -bench` on the Ghost Tag package, ten runs each, same machine:

| Benchmark | What it covers | Median | Range | Allocations |
|---|---|---|---|---|
| `BenchmarkPacketCore` | validate + ring write + capture check | 75.2 ns | 74.6–78.8 ns | 0 |
| `BenchmarkHandlePos` | the room's whole handling of a decoded packet, including encoding the outbound `pos` | 239.5 ns | 234.7–247.8 ns | 1 (126 B) |
| `BenchmarkDecodePos` | decoding the inbound JSON | 478.8 ns | 474.7–483.3 ns | 1 (64 B) |

The validation itself is under 0.1 µs, and decoding plus handling under 1 µs.
Against the 13 µs that `process` grew by, this says the time is not in the
game's arithmetic. The rest is most likely the hand-off from the connection's
goroutine to the room's through a channel; that is an inference from the two
measurements, not a third one.

### Reading it

Validation is not free inside the server, and it is not visible outside it.
Its cost is about 12 µs per message, against 0.06 ms the server spent on the
relay and 40 ms end to end in production. Nothing was optimised: the
measurement is the result.

## In a real browser (Ghost Tag client), measured 2026-11-26

Everything above was measured with `scripts/latencybench`, a Go client. A
browser is a different client: it applies input once per frame, sends its
position on a 40 ms timer, and draws the other player through an
interpolation buffer. The design rule for the client (Ghost Tag design doc,
section 9, Note B) is that this is measured in a real browser as soon as the
client runs: from a key going down in one player's page to the frame in which
the other player's page draws the movement.

Setup: the local stack (`docker compose`, Docker Desktop on an M4 Pro, macOS
27.0.1), the built client as the gateway serves it under `/play/`, and the
installed Google Chrome 158, headless, driven by Playwright. Two pages in two
browser contexts (two guest accounts) play each other. Both pages measured a
frame interval of 16.67 ms (60 Hz). Everything runs on one machine over
loopback, so there is no network in these numbers.

Method: the page being watched is at rest. A key is held for 200 ms in it.
Both pages stamp events with `performance.timeOrigin + performance.now()`,
the same wall clock on one machine:

| Stamp | Taken |
|---|---|
| key | the `keydown` event's own timestamp, in the pressing page |
| applied | the frame that moved the pressing page's own character |
| sent | the first position packet that carries the movement |
| drawn | each frame in which the watching page drew the opponent at a new place |

All but the first come from the client's developer probe (`?debug=1`); nothing
else in the client depends on it.

### From the key to the first frame that shows it

The runner presses, the hunter watches (the hunter sees the runner live). 71
presses over the two halves of one match; one more was left out because the
server corrected the character in the same moment.

| Stage (ms) | min | p50 | p95 | max |
|---|---|---|---|---|
| key → applied | 0.2 | 7.8 | 15.8 | 16.3 |
| applied → sent | 0.1 | 9.3 | 31.9 | 34.7 |
| sent → first drawn | 0.1 | 30.3 | 37.0 | 37.6 |
| **key → first drawn** | 14.9 | **49.0** | **70.4** | 77.3 |

The stages are what the client's design predicts: up to one frame before the
input is applied, up to one send interval (40 ms) before a packet carries it,
and then the buffer. "First drawn" is the first frame in which the opponent is
anywhere new, not the frame in which it has arrived: the watching page draws
60 ms behind and interpolates between packets 40 ms apart, so the picture
starts to move about 20 ms after the packet lands, plus the wait for a frame.

### How old the picture is while the opponent moves

The first frame says when movement becomes visible. How far behind the
picture then stays is the interpolation buffer, and that is the number the
buffer's setting can be checked against. For every frame the watching page
drew during a press, the position drawn was matched to the moment the
pressing page had sent that position (its packets are 40 ms apart and the
character moves in a straight line between two of them).

| View | Frames | p5 | p50 | p95 | Setting |
|---|---|---|---|---|---|
| Live: the hunter watching the runner | 935 | 60.1 ms | **60.9 ms** | 65.2 ms | `interp_ms` 60 |
| Trail: the runner watching the hunter | 387 | 2000.9 ms | **2001.9 ms** | 2002.9 ms | `trail_ms` 2000 |

The trail was measured in a second match, with the hunter pressing: 26
presses, every frame between 2000.4 and 2017.9 ms behind.

Both views are behind by their setting plus one to two milliseconds, which is
what the packet takes through the server on loopback. So the interpolation
buffer and the trail delay do what `snap.cfg` tells them to, and nothing else
in the path holds a position back.

In the live view 891 of the 935 frames were between 55 and 70 ms behind. The
other 44 were in 19 of the 71 presses; in two of them a run of frames fell
steadily further behind (135 to 273 ms in one, 181 to 225 ms in the other).
That is what a stalled page or a late packet would look like, and also what a
wrong match of position to packet would; it was not traced.

### Reading it

- On one machine a key press is visible on the other player's screen after
  about 49 ms (p50) and 70 ms (p95), and the picture of a moving opponent is
  61 ms old. In production the network comes on top, once: the end-to-end
  figures of the "Production" section above.
- For the runner the hunter is 2.0 seconds old by design. The 60 ms of the
  live view do not appear there on top: the trail is taken from its own
  buffer.
- Nothing was tuned. The send interval and the two delays are the server's
  `Config`; changing one changes these numbers by as much.

Limits of the measurement:

- "Drawn" is the frame's `requestAnimationFrame` callback. The compositor and
  the display come after it and cannot be measured without a camera; they are
  not in these numbers.
- Headless Chrome, one browser, one machine that also runs the server and the
  second page. A real display, another browser or a phone were not measured.
- One match for each view. The keyboard only: the mouse and touch paths were
  not timed.

To repeat it, against a local stack whose gateway serves the built client:

```sh
cd web && E2E_BASE_URL=http://127.0.0.1:8080 npm run latency
```

It takes about three and a half minutes and writes every sample to
`web/bench-out/latency.json`. It stops at the start if the pages are not
drawing at 60 Hz. That happened once: on the same day, with the laptop at 19 %
battery, every page of the browser (a blank one included) drew at 33.3 ms a
frame. A run taken then, of a later build of the client (the visual pass),
put the first frame at 59 ms (p50) instead of 49. Two things differed in that
run, the frame rate and the build, so it says nothing about either alone; the
later build has to be measured again at 60 Hz. The two buffers measured the
same in it (60.9 and 2001.8 ms), as they should: they do not depend on the
frame rate.

### After the visual pass, measured 2026-11-30

The later build was measured again once the browser drew at 60 Hz (16.67 ms
a frame in both pages), the same way: 66 presses for the live view, 26 for
the trail, none left out.

| What | Before the visual pass | After it |
|---|---|---|
| Key → first frame, p50 / p95 | 49.0 / 70.4 ms | 50.3 / 68.4 ms |
| Live picture behind the sender, p50 / p95 | 60.9 / 65.2 ms | 60.8 / 63.1 ms |
| Trail behind the sender, p50 / p95 | 2001.9 / 2002.9 ms | 2001.8 / 2003.4 ms |

The differences are within what two runs of the same build differ by; the
visual pass did not change the latency. Its frame callback takes 0.3 ms (p50)
and 0.5 ms (p95) while playing. In the live view 720 of 767 frames were
between 55 and 70 ms behind; the rest were, as before, not traced.

## Corrections over a distance (Ghost Tag client), measured 2026-12-05

Everything above is about how long a message takes. This section is about
something the earlier measurements did not look at: what the player's own
character does when the server corrects it, and how that depends on the
network. It was measured after a match between a player in Türkiye and one
in Italy felt laggy: the own character was pulled back now and then, and
stuttered.

Nothing in the game was changed for this measurement. The change that
follows from it is decided in the Ghost Tag design document, section 17, and
was made on 2026-12-06; its numbers are in
["After the replay"](#after-the-replay-measured-2026-12-06) below.

### The path, from one of the two players

From the same laptop as the "Production" section, this time on Wi-Fi, to the
production server, 2026-12-05 12:30–12:51 UTC (20 minutes). Three things ran
side by side: a ping to the server and one to the home router, five a second
each, and one keep-alive HTTPS connection asking the gateway's health
endpoint every 200 ms. The last is the closest to the game's WebSocket: one
long-lived TCP stream, on which a lost segment shows as a late answer.

| What | Sent | Lost | p50 | p95 | p99 | max |
|---|---|---|---|---|---|---|
| Ping, server | 6 000 | 12 (0.20 %) | 45.7 ms | 46.8 ms | 49.3 ms | 231.9 ms |
| Ping, home router | 6 000 | 10 (0.17 %) | 3.3 ms | 4.1 ms | 6.8 ms | 119.7 ms |
| HTTPS request on one connection | 6 000 | 0 | 41.9 ms | 44.6 ms | 53.5 ms | 229.9 ms |

- **The path is steady.** Ninety-nine of a hundred pings came back within
  4 ms of the median.
- **The hiccups are mostly the first hop.** 16 server pings were more than
  20 ms slower than the median; for 11 of them the router ping with the same
  sequence number took more than 20 ms or was lost.
- **A late answer on the stream is about 180 ms late.** 31 of the 6 000
  requests were answered more than 60 ms later than the median, one every
  40 seconds or so, and the median of those was 223 ms. That is what a
  retransmitted segment looks like; the segments themselves were not
  captured.

The other player's path was not measured.

### The game over an emulated network

Setup: the local stack and the built client, as in the browser measurement
above; Chrome headless, two pages playing one match against each other, both
drawing at 60 Hz. Each page reaches the gateway through its own TCP proxy
(`socat` in a container), and the proxy's network interface is given a delay,
jitter or loss with `tc netem`. "44 ms" below means 22 ms on each direction of
each player's connection: a 44 ms round trip for each player, about the path
measured above.

Both pages hold arrow keys in a square: one direction for 600 ms, then a 90°
turn. That is a player on the keyboard turning hard and often; it is not a
recording of a real match. The pages record every WebSocket frame with their
own clock, and the developer probe records what was drawn. Of each half the
seconds 1 to 28 count, before the arena starts to shrink: 54 seconds per role
and run.

- **Corrections**: the `clamp` messages the page received.
- **Pull**: how far a correction moved the character, the distance between
  the position in the `clamp` and where the client was when it arrived (its
  last packet, carried forward by that packet's velocity).
- **Backward packets**: position packets that report a move against the
  direction of the packet before (both moves over 2 units). A character that
  runs and turns by right angles sends none.
- **Gaps**: the time between two of the opponent's packets arriving; they are
  sent 40 ms apart.

The runner's own character:

| Network, each player | Corrections | per minute | Pull p50 | Pull p95 | Backward packets |
|---|---|---|---|---|---|
| none (0 ms) | 109 | 121 | 0.9 | 3.4 | 0 |
| 44 ms | 120 | 133 | 10.8 | 22.0 | 79 |
| 44 ms, ± 5 ms jitter | 122 | 136 | 12.3 | 21.7 | 81 |
| 44 ms, 0.5 % loss | 120 | 133 | 12.2 | 35.1 | 71 |
| 44 ms, 2 % loss | 86 | 96 | 14.4 | 51.5 | 79 |
| 90 ms | 108 | 120 | 46.9 | 67.9 | 127 |

Pull is in arena units; the runner covers 260 units a second and is caught
at 36.

The hunter was not corrected once in any run. What the hunter's page saw of
the runner:

| Network, each player | Gap p50 | Gap p99 | Gap max | Gaps over 100 ms | Picture behind the sender, p50 |
|---|---|---|---|---|---|
| none (0 ms) | 40.1 ms | 47.7 ms | 67 ms | 0 | 61.5 ms |
| 44 ms | 40.0 ms | 50.1 ms | 70 ms | 0 | 106.6 ms |
| 44 ms, ± 5 ms jitter | 40.1 ms | 54.7 ms | 77 ms | 0 | 101.3 ms |
| 44 ms, 0.5 % loss | 40.0 ms | 100.4 ms | 110 ms | 13 | 105.9 ms |
| 44 ms, 2 % loss | 39.6 ms | 107.2 ms | 114 ms | 24 | 107.2 ms |
| 90 ms | 40.0 ms | 50.8 ms | 69 ms | 0 | not usable |

The percentiles are the mean of the two halves'. At 90 ms the matching of
drawn positions to the sender's path gave 64.3 ms, less than the buffer and
the path together allow (60 + 90); the method fails there, probably because
the runner's path doubles back, and the figure is not used.

### Reading it

- **The corrections do not come from the network.** The runner is corrected
  twice a second with no network at all, and the count hardly moves with
  delay, jitter or loss. The client turns at exactly the server's turn limit,
  frame by frame; the server measures the turn packet by packet, over the
  spacing of the packets' arrival. A page at 60 Hz puts two or three frames
  into a 40 ms packet, and a packet with three asks for more turn than 40 ms
  allow: in a trace of one 90° turn (simulated, below), 0.175 to 0.31 rad
  against a limit of 0.168. Once one packet is clipped the server's heading
  is behind, and every packet until the turn ends is clipped too, by 0.09
  units at first and 1.25 at the end. The hunter has no turn limit; a runner
  that never turns is not clipped in the simulation.
- **The size of a correction is the network.** On a `clamp` the client takes
  the server's position. That position belongs to a packet sent one round
  trip earlier, so the character loses what it ran since: 0.9 units with no
  network, 10.8 at 44 ms (260 units a second over 44 ms is 11.4), 46.9 at
  90 ms. After the jump the client's next packet reports a place behind the
  one before it: 79 such packets in 54 seconds at 44 ms, none without a
  network. The server, which has moved on meanwhile, reads a step backwards
  as a turn and clips it again; in the simulation the share of clipped
  packets rises from 54 % with no network to 89 % at 44 ms and 99 % at
  90 ms. At 90 ms one correction is larger than the capture distance.
- **Loss makes the opponent's picture jump.** With 0.5 % loss the hunter's
  page waited more than 100 ms for the runner's next packet 13 times in 54
  seconds, and drew the runner moving at more than twice its speed in 15
  frames, against 1 frame without loss. Loss also makes the largest pulls
  larger (p95 35 against 22).
- **The picture of the opponent is older by the path.** 61.5 ms on one
  machine, as measured before; 106.6 ms with 22 ms from each player to the
  server.

### The same thing in a simulation, and the candidate fixes

To try changes without making them, the mechanism was rebuilt outside the
browser: the client's own `Predictor` and `validateMove`
(`web/src/game/predict.ts`) on a simulated clock, one millisecond at a time,
with the server's side played by the same `validateMove` over the arrival
spacing and a `clamp` at most every 400 ms. As the game is today it gives, at
44 ms, 149 corrections a minute and a pull of 8.6 / 18.9 (p50 / p95), against
133 and 10.8 / 22.0 in the browser; with no network 141 and 1.2 / 1.4 against
121 and 0.9 / 3.4. It is a model of the mechanism, close enough to compare
candidates; it is not a measurement of the game.

Each candidate alone, 56 simulated seconds of the same key pattern. The
number is the sum of all pulls per second: how many units a second the
corrections move the character.

| Candidate | 0 ms | 44 ms | 90 ms | 150 ms | 44 ms, 0–15 ms jitter | 44 ms, 0–40 ms jitter |
|---|---|---|---|---|---|---|
| As it is | 2.2 | 28.9 | 91.6 | 104.1 | 37.9 | 57.0 |
| The `clamp` names its packet, the client replays what it did since | 2.2 | 4.7 | 4.4 | 26.9 | 5.0 | 9.1 |
| The server keeps a turn allowance of 0.25 rad | 1.5 | 4.1 | 80.5 | 85.8 | 4.2 | 6.1 |
| The client turns at 90 % of the limit | 1.6 | 2.6 | 40.5 | | 29.1 | 53.5 |
| The server reports only clips over 2 units | 2.2 | 5.8 | 87.1 | | 7.6 | 38.7 |
| Replay and turn allowance together | | 1.6 | 2.2 | 2.8 | 1.7 | 1.6 |

Empty cells were not run. With the replay the pull per correction is
1.7 / 3.5 units at 44 ms and 1.7 / 2.5 at 90 ms (p50 / p95) for this key
pattern, and no packet goes backwards; at 150 ms the p95 is 29.1. The replay
is the only single candidate that improves both 44 and 90 ms by much, and it
leaves the rule of the game alone; it does not reduce the number of
corrections. The replay has since been measured in a browser (below); the
other candidates have not.

**One key pattern is one phase.** A turn every 600 ms always meets the 40 ms
send timer and the 400 ms limit on `clamp` messages in the same way. With
the turn every 450, 587, 600, 613, 631, 709 or 900 ms instead (120 simulated
seconds each), the pull p95 is:

| Round trip | As it is | Replay | Replay and turn allowance |
|---|---|---|---|
| 44 ms | 12.9 to 21.5 | 1.9 to 12.9 | 0.8 to 1.2 |
| 90 ms | 37.2 to 61.7 | 2.5 to 22.3 | 1.5 to 1.6 |

The 600 ms pattern is the replay's best case at 90 ms. What the replay
cannot take away is the distance by which the server really is behind the
client when the `clamp` is sent: while a turn is being clipped that distance
grows from packet to packet, and the client hears of it at most every
400 ms. The median stays between 1.0 and 2.4 units in every case.

### Why the corrections happen at all, simulated 2026-12-06

The replay took the network out of a correction; the runner is still
corrected twice a second. The same simulation, with the replay on, seven
turn intervals of 120 seconds each, split the server's clips by cause:

- **Angle.** The server measures the turn per packet, the client turns per
  frame; a packet that carries three frames asks for more turn than its
  40 ms allow. The large corrections come from here.
- **Distance.** The server charged the turn penalty on the packet as a whole
  and the client frame by frame, and the penalty grew with the length of the
  step: 1.49 units per radian in a 40 ms packet, 0.62 in a 16.7 ms frame. So
  the server allowed about 0.15 units less per turning packet than the
  client used. The difference comes out of the slack, which never refills
  for a player running at full speed; once it is gone every turning packet
  is clipped. The small, constant corrections come from here.

Two changes to the rule were tried: a turn allowance (unused turn is kept,
up to 0.25 rad, the way unused distance is kept as slack) and a turn cost
that is linear in the turn (1.49 units per radian, however the turn is cut
into packets). Corrections a minute, and the pull p95 in units, lowest and
highest of the seven turn intervals:

| Round trip | | Replay (live) | + allowance | + linear cost | + both |
|---|---|---|---|---|---|
| none | a minute | 140 to 149 | 115 to 140 | 67 to 133 | 0 |
| | p95 | 1.3 to 2.0 | 0.9 to 1.2 | 0.1 to 0.6 | |
| 44 ms | a minute | 143 to 150 | 115 to 140 | 121 to 150 | 0 |
| | p95 | 1.9 to 12.9 | 0.8 to 1.2 | 2.4 to 14.6 | |
| 90 ms | a minute | 149 to 150 | 115 to 140 | 145 to 150 | 0 |
| | p95 | 2.5 to 22.3 | 1.5 to 1.6 | 2.1 to 23.1 | |
| 150 ms | a minute | 148 to 150 | 115 to 140 | 146 to 150 | 0 |
| | p95 | 11.3 to 41.5 | 2.5 to 2.6 | 13.3 to 43.4 | |
| 44 ms, 0–15 ms jitter | a minute | 133 to 141 | 81 to 114 | 127 to 138 | 0 |
| 44 ms, 144 Hz page | a minute | 144 to 149 | 129 to 142 | 137 to 149 | 0 |
| 44 ms, a 200 ms stall every 10 s | a minute | 143 to 150 | 138 to 140 | 130 to 150 | 22 |

The allowance alone removes the large corrections and leaves their number;
with both, the model has no clip left except around a stall, where the
22 corrections a minute that remain are large (p95 23 to 27 units). A
smaller allowance of 0.168 rad, one packet's worth of turn, does as well
with the linear cost in every row here and leaves 3 to 8 corrections a
minute under 0–40 ms of jitter, where 0.25 leaves none; on its own it stops
being enough at 150 ms. This is the model that
was three times too optimistic about the replay at 90 ms; the decision it
led to is in the design document, section 18, and the browser measurement
comes with the change.

### After the turn allowance and the linear turn cost, measured 2026-12-06

The rule changed as the simulation above suggested (design document,
sections 1.2 and 18): the runner's turn has an allowance of 0.25 rad that
fills with time, and every radian turned costs 1.49 units of distance
however the turn is cut into packets. Measured with the bench of the
repository (`npm run corrections`, below), the same build of the bench
against the stack before and after the change; the runner's own character:

| Network, each player | | Corrections a minute | Moved p50 | p95 | max | Backward packets |
|---|---|---|---|---|---|---|
| none | before | 122 | 0.33 | 2.22 | 3.79 | 0 |
| | after | 0 | | | | 0 |
| 44 ms | before | 132 | 1.21 | 4.43 | 15.53 | 0 |
| | after | 0 | | | | 0 |
| 44 ms, ± 5 ms each way | before | 131 | 1.16 | 4.44 | 7.00 | 0 |
| | after | 0 | | | | 0 |
| 90 ms | before | 137 | 2.21 | 7.34 | 26.39 | 2 |
| | after | 0 | | | | 0 |

- **The runner was not corrected once,** in any of the four settings, in two
  full runs of the bench after the change. In each it ran about 13 770 units
  in its 54 seconds, 255 a second: it was running and turning, with the
  same keys as before.
- **The hunter** was not corrected before or after. The gaps between the
  opponent's packets did not change (p50 40 ms, p99 49 to 58 ms).
- **The server's own counter is not zero.** Over the eight whole matches of
  the two runs it clipped 56 of the 35 926 position packets it processed
  (0.16 %). The bench counts the seconds 1 to 28 of each half; where in a
  match those clips fall was not traced.
- **The simulation said none, and this time the browser agrees.** It had
  been three times too optimistic about the replay at 90 ms.

Not measured: real players, a real distance, loss, the mouse and touch
controls (the bench holds keys).

### In production, the same day

The match that prompted this was played on 2026-12-05 between 12:07:32 and
12:10:32 UTC. Read afterwards from production's Prometheus, as the raw
counters at the two ends of that window:

| What | Count |
|---|---|
| Matches started | 3 |
| Matches completed | 1 |
| Forfeits | 2 |
| Join timeouts | 1 |
| Position packets the server processed | 1 014 |
| of them clipped (`event="clamp"`) | 277 (27 %) |
| Position packets dropped by the server | 0 |
| Time inside the server, mean | 0.22 ms |

A player sends 25 packets a second, so 1 014 packets are about 40 seconds
of one player moving, for the whole window. 224 of the 277 clipped packets
fall in the first minute, when one connection was open. Whether the forfeits were meant is not in the counters.
The server dropped nothing and held a packet for a fifth of a millisecond:
what the players felt was not the server's time.

### After the replay, measured 2026-12-06

The change: a `clamp` names the packet its position belongs to, and the
client takes the steps it ran after that packet again on top of the server's
position (design document, sections 3.1 and 17).

The same rig, key pattern and window as above, one match per row. Two
things differ from the tables above. Both builds carry a new series in the
developer probe, one entry per `clamp` with the distance it moved the
client's own state, so "moved" is read from the client and not reconstructed
from packets. And "before" was played again, on the build before the change
plus only that probe series, so that the two sides are read the same way.
(The reconstruction above gave 10.8 / 22.0 units at 44 ms; the client's own
record of the same build gives 12.9 / 21.8.)

The runner's own character, in arena units:

| Network, each player | | Corrections a minute | Moved p50 | p95 | max | Backward packets |
|---|---|---|---|---|---|---|
| none | before | 121 | 0.33 | 2.85 | 5.16 | 0 |
| | after | 124 | 0.44 | 2.67 | 3.13 | 0 |
| 44 ms | before | 132 | 12.86 | 21.78 | 35.34 | 89 |
| | after | 134 | 1.07 | 3.77 | 18.13 | 0 |
| 44 ms, ± 5 ms jitter | before | 137 | 12.91 | 26.67 | 56.04 | 76 |
| | after | 131 | 1.56 | 4.91 | 19.73 | 1 |
| 90 ms | before | 142 | 44.13 | 65.11 | 73.25 | 107 |
| | after | 138 | 1.83 | 8.13 | 41.04 | 1 |

Each row is 54 seconds of runner time, except "90 ms, before" with 38: the
runner was caught 12 seconds into one half. The hunter was not corrected in
any of the eight matches. After the change every `clamp` carried `seq`.

- **The round trip is gone from the typical correction.** The median is
  between 1 and 2 units at every delay, where it was 13 at 44 ms and 44 at
  90 ms, and the character is no longer sent backwards.
- **The check set beforehand was met at 44 ms and not at 90 ms.** It was a
  p95 close to the level without a network (3.4 units in the earlier run,
  2.9 in this one): 3.8 at 44 ms, 8.1 at 90 ms. The simulation's 2.5 at
  90 ms was the best case of its one key pattern (above).
- **What is left is the server's own lag.** Over each whole match, 2 of 206
  corrections at 44 ms and 7 of 210 at 90 ms moved the runner more than 10
  units; before, 183 of 196 and 129 of 137 did. For the 15 corrections over
  8 units, the server's position after the named packet was 5.4 to 28.0
  units away from the position the client had reported in that very packet,
  while the runner's packets reached the server 22 to 53 ms apart. So these
  are not the round trip: while a turn is being clipped the server falls
  behind packet by packet, and the client hears of it at most every 400 ms.
- **Larger than the capture distance** (36 units), over the whole match at
  90 ms: 91 of 137 corrections before, 1 of 210 after.
- **The number of corrections did not change,** and was not expected to.
  With no network nothing changed.

One match per row; loss was not played again; nothing here was measured
over a real distance or with real players.

### Repeating it

The measurement is in the repository as `web/bench/corrections.spec.ts`.
Against a local stack whose gateway serves the built client:

```sh
cd web && E2E_BASE_URL=http://127.0.0.1:8080 npm run corrections
```

It plays one match per network setting (none, 44 ms, 44 ms with ± 5 ms on
each direction, 90 ms; `CORRECTIONS_NETS` chooses others), takes about seven
minutes, prints one line per setting and writes
`web/bench-out/corrections.json`. It stops if a page is not drawing at
60 Hz.

The network is not the one the tables above were made with. Those used
`tc netem` on the interface of a proxy container; the bench in the
repository delays the bytes itself, in a small TCP proxy inside the test
process (`web/bench/delayproxy.ts`), so it needs neither Docker networking
nor root. It delays and jitters; it does not lose, so the loss rows cannot
be repeated with it. The page's own ping measured 48 ms through the 44 ms
setting and 97 ms through the 90 ms one, with 4 ms when nothing is held.

The same build through both, the runner's corrections (moved p50 / p95 /
max, backward packets):

| Network, each player | `tc netem` (the table above) | The bench's proxy |
|---|---|---|
| none | 0.44 / 2.67 / 3.13, 0 | 0.42 / 2.60 / 15.24, 0 |
| 44 ms | 1.07 / 3.77 / 18.13, 0 | 1.21 / 4.01 / 7.95, 0 |
| 44 ms, ± 5 ms each way | 1.56 / 4.91 / 19.73, 1 | 1.38 / 4.09 / 5.30, 0 |
| 90 ms | 1.83 / 8.13 / 41.04, 1 | 2.09 / 12.09 / 29.99, 6 |

The medians agree. The p95 and the maximum are a handful of corrections in
a match of about 120 and move from match to match: a second match at 90 ms
through the bench's proxy gave 1.86 / 7.90 / 43.88 with 2 backward packets.
A difference of a few units in the p95 between two runs is not a result.

### Limits of the measurement

- The key pattern is hard on the turn limit by construction. It was not
  compared with how real players move; the production window above is the
  only figure from real play, and it is 40 seconds.
- One run per row, of 54 seconds per role. The pull is reconstructed from
  the packets around the correction, not read from the client's state.
- The emulated network delays and drops packets evenly; a real path does
  neither. The Italian player's path is unknown.
- The `tc netem` scripts behind the loss rows are not in the repository.

## Not done

- **Cross-replica relay.** The relay fans out from one replica's hub, so two
  players of a room on different websocket replicas never receive each other's
  messages. Production runs one replica and its manifest says why
  (`deployments/k8s/overlays/prod/kustomization.yaml`); the local k3d overlay
  runs two and is broken for the relay. The fix is an ephemeral fan-out between
  replicas, Redis Pub/Sub or core NATS (not JetStream): each replica publishes
  a relay message once and delivers what it receives to its own room members.
  It adds a hop for cross-replica pairs and was left out of this work.
- **Deleting an account.** When these measurements were taken there was no
  endpoint for it (decided 2026-11-13), which is why the bench cleans up
  through the database and left its accounts behind in production. Since the
  browser client step there is one, behind the release flag
  (`DELETE /api/v1/players/me`), and the account sweep removes what the bench
  left once the flag is on (Ghost Tag design doc, section 9, Note C).
- **The slow tail.** The 3–8 ms maximum at every load was recorded, not traced.
- **`WS_RELAY_RATE=0`.** It is accepted and rejects every relay message; the
  setting is not validated.
- **Lock and allocations.** The relay fan-out shares the hub's lock with joins
  and disconnects, and the read side allocates per message. The server's whole
  share is 0.02 ms at 50 pairs, so neither was touched.

## Since the measurement

Done after these numbers were taken (#133, 2026-11-14), and not re-measured:

- **Who may join a room.** `join` used to accept any room ID from any
  authenticated client. It is now checked against the two players matchmaking
  stored for the room (`room:{id}` in Redis), and refused with `JoinRejected`
  otherwise. That is one Redis read per join; a relay message does not pay it.
- **The rate limit is per player**, not per connection: one bucket for all of a
  player's connections, shared with joins.

Both are outside the relay's path once a player is in the room, so the numbers
above should stand. That was an expectation; the measurement of 2026-11-17
("Validated rooms" below) took the relay before and after the later change to
its own path and found the server's share within 1 µs on the mean.

## For the game client (phase 3)

Two requirements for the client that phase 3 builds, decided 2026-11-13. They
follow from limits that are staying as they are.

- **One combined message, at most 30 a second.** A client sends what the other
  side needs (position, input, state) as one relay message per tick, not as a
  stream per kind. A player's bucket is 60 messages a second with a burst of
  120, across all of the player's connections and including joins
  (`WS_RELAY_RATE`, `WS_RELAY_BURST`); the data of one message is at most
  1 024 bytes. Two 30 Hz streams would use the whole allowance and leave
  nothing for a join, a second tab or the burst after a stall; one stream
  leaves half of it free. Messages over the limit are dropped and counted,
  without a reply.
- **Guest sessions, no real e-mail address.** The demo client plays under a
  guest or anonymous session, which phase 3 has to add. With no way to delete
  an account, the public demo must not collect an address that somebody may
  want removed.

## Running it

```sh
go run ./scripts/latencybench -pairs 10 \
  -metrics http://localhost:8084/metrics -out run.json \
  -cleanup-dsn 'postgres://gamemesh:gamemesh-dev-password@localhost:5432/gamemesh?sslmode=disable'
```

`-pairs` is the number of concurrent pairs (the runs here used 1, 10 and 50);
`-ws ws://localhost:8080` goes through the gateway. Against production:
[scripts/latencybench/README.md](../scripts/latencybench/README.md).

Bench accounts are `bench<run><n>` with the address
`bench_<run>_<n>@latencybench.invalid` (usernames must be alphanumeric, so the
address carries the marker; `.invalid` is a reserved TLD). Every run leaves the
matchmaking queue and logs its players out.

Removing the rows through the database only happens when `-cleanup-dsn` is
given (it has no default). A
player is deleted only if both hold: the address matches
`%@latencybench.invalid` and the username starts with `bench`. The tool counts
the matching players and prints the number first (`-cleanup-dry-run` stops
there), deletes at most `-cleanup-limit` players (200) with their outbox rows,
and reports what it deleted and what remains. `-cleanup-only` does just this,
for a run that crashed.

Against production the tool is run without `-cleanup-dsn`. At the end of a run
it deletes its accounts through the API (`DELETE /api/v1/players/me`) when the
server offers that endpoint. When it does not (a 404), the accounts stay,
recognisable by the same two marks, and are removed by the server's account
sweep once that is on.

What a run leaves outside Postgres expires on its own: the matchmaking room in
Redis (1 h), and the `PlayerRegistered`, `SessionRevoked` and `MatchFound`
events in JetStream (72 h, 72 h, 24 h).
