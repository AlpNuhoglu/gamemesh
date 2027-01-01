<div align="center">

# GameMesh

**A scalable multiplayer game backend in Go, proven in production from October 2026 to January 2027.**

[![CI](https://github.com/AlpNuhoglu/gamemesh/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/AlpNuhoglu/gamemesh/actions/workflows/ci.yml)
![Production](https://img.shields.io/badge/production-retired%20January%202027-lightgrey)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Kubernetes](https://img.shields.io/badge/k3s-v1.35-326CE5?logo=kubernetes&logoColor=white)
![License](https://img.shields.io/badge/license-MIT-blue)

Seven Go microservices — player identity, JWT auth with server-side revocation,
rank-based matchmaking, real-time leaderboards, distributed presence and
WebSocket event delivery — over PostgreSQL, Redis and NATS JetStream with a
transactional outbox, instrumented end to end with Prometheus and
OpenTelemetry. For about ten weeks GitHub Actions deployed it to a hardened
Kubernetes cluster on every merge.

</div>

> **Status: the public deployment is retired; the code runs locally.** GameMesh
> served `api.gamemesh.app` from a single-node k3s cluster from 2026-10-22 to
> 2027-01-01. It had served its purpose and had no regular users, so the server
> was shut down. The production sections and measurements below describe that
> deployment and are kept as its record. `gamemesh.app` is not being renewed:
> do not rely on anything you find at that address.

| You want to | Go to |
|---|---|
| Run the whole stack, or play the game, on your machine | [Quick start](#quick-start) |
| See how it is built, and what was weighed against it | [Architecture](#architecture) |
| See how it ran on a real server | [Production](#production) · [CI/CD](#cicd) · [Security](#security) |
| Check the numbers | [Testing & load testing](#testing--load-testing) · [In-game latency](#in-game-latency) |
| Know what it does not do | [Known limits](#known-limits) |
| Put it on a server again | [Bringing it back](#bringing-it-back) |

A game runs on it: **Ghost Tag**, a two-player chase in which the runner sees
the hunter only as a trail two seconds old. You play another player or, after
five seconds, the server's bot, with no account to make. Start the stack and
open <http://localhost:8080/play/> ([design](docs/ghosttag-design-v3.1.md)).

---

## Contents

- [Highlights](#highlights)
- [Architecture](#architecture)
- [Production](#production)
- [CI/CD](#cicd)
- [Security](#security)
- [Services](#services)
- [Quick start](#quick-start)
- [Kubernetes locally (k3d)](#kubernetes-locally-k3d)
- [Messaging & the transactional outbox](#messaging--the-transactional-outbox)
- [Presence](#presence)
- [Observability](#observability)
- [Testing & load testing](#testing--load-testing)
- [In-game latency](#in-game-latency)
- [Configuration](#configuration)
- [Repository layout](#repository-layout)
- [Known limits](#known-limits)
- [Roadmap](#roadmap)
- [Documentation](#documentation)

## Highlights

The production figures were measured while it was live.

| | |
|---|---|
| **Ran in production** | Ten weeks on a single-node k3s cluster on a VPS, behind Traefik with Let's Encrypt certificates managed by cert-manager |
| **Public status page** | Request rate, p95/p99 latency, 5xx rate and open WebSocket connections, live from Prometheus; read-only, no login. Only the page's own paths reached Grafana, and an admission policy kept it that way ([screenshot](docs/images/status-page-under-load.png)) |
| **Backups, restored for real** | Postgres and k3s's own state, encrypted for a key that was not on the server, sent off it every night to a bucket that kept each object undeletable for 30 days. Restored into an empty VM following the runbook: **38 min** from disaster to a working login |
| **Alerts from outside** | Probes of the API and the status page, a daily certificate check and a dead man's switch on the backups, all outside the server. Tested by breaking things: the gateway scaled to 0 alerted in **13 s**, a backup broken on purpose in under **10 s** |
| **Continuous deployment** | Merge to live in **6 min 46 s**; **3,494 / 3,494** public requests answered 200 during the rollout |
| **Self-healing releases** | A deliberately broken release was merged to test it: the rollout hit its deadline, the previous commit was redeployed with its own manifests, the old pod never restarted |
| **No standing credentials in CI** | GitHub Actions reached the cluster over Tailscale with short-lived OIDC tokens only — no kubeconfig, no service-account token, no VPN key stored anywhere |
| **Durable, traced events** | NATS JetStream with a transactional outbox; one trace spans HTTP → Postgres → relay → NATS → WebSocket |
| **Supply chain** | Every action pinned by SHA, every image by digest; Trivy, gitleaks and govulncheck gated every release, and [most still gate every merge](#cicd) |

## Architecture

```mermaid
flowchart LR
    Client(("Game Client"))

    subgraph Edge
        GW["API Gateway :8080<br/>JWT termination + revocation,<br/>rate limiting, routing"]
        WS["WebSocket Gateway :8084<br/>rooms, event fan-out"]
    end

    subgraph Services
        PL["Player Service :8081<br/>register / login / profiles"]
        MM["Matchmaking Service :8082<br/>rank-window pairing every 5s"]
        LB["Leaderboard Service :8083<br/>global rankings"]
        PR["Presence Service :8086<br/>distributed player state"]
        OR["Outbox Relay :8085<br/>polls outbox → NATS"]
    end

    subgraph Data
        PG[("PostgreSQL<br/>players, player_stats,<br/>outbox_events")]
        RD[("Redis<br/>ZSET leaderboard & queue,<br/>room + session + presence")]
        NATS[("NATS JetStream<br/>durable event streams")]
    end

    Client -->|HTTPS| GW
    Client -->|WSS| WS
    GW --> PL & MM & LB
    GW -->|"/ws (upgrade proxy)"| WS
    WS -->|connection lifecycle| PR
    PL --> PG
    PL -->|sessions| RD
    MM -->|queue + rooms| RD
    LB -->|sorted set| RD
    PR -->|presence keys| RD

    PL -.->|"outbox_events (same tx)"| PG
    OR -->|poll| PG
    OR -.->|PlayerRegistered| NATS
    MM -.->|MatchFound| NATS
    LB -.->|LeaderboardUpdated| NATS
    PR -.->|PresenceChanged| NATS
    NATS -.->|per-instance consumers| WS

    PROM["Prometheus"] -. scrapes /metrics .-> GW & PL & MM & LB & WS & PR & OR
    GRAF["Grafana"] --> PROM
    OTELC["OTel Collector"] --> JG["Jaeger"]
    GW & PL & MM & LB & WS & PR & OR -. OTLP spans .-> OTELC
```

### Two paths to a player's socket

Game traffic and backend events reach a player through the same WebSocket and
share nothing before it.

```mermaid
flowchart LR
    subgraph EPH["Ephemeral: in memory, at-most-once, one replica"]
        A(("Player A"))
        HUB["WebSocket hub"]
        B(("Player B"))
        A ==>|"relay<br/>60/s per player, 1 KiB"| HUB
        HUB ==>|"Relay<br/>shed if the receiver is slow"| B
    end

    subgraph DUR["Durable: stored, at-least-once between services"]
        PL["player"]
        OB[("Postgres<br/>outbox_events")]
        RL["outbox-relay"]
        SV["matchmaking<br/>leaderboard<br/>presence"]
        JS[("NATS JetStream")]
        PL -.->|"same transaction"| OB
        OB -.->|poll| RL
        RL -.->|publish| JS
        SV -.->|publish| JS
    end

    JS -.->|"MatchFound, LeaderboardUpdated, ...<br/>the hub only consumes"| HUB
```

| | Ephemeral (thick) | Durable (dotted) |
|---|---|---|
| Carries | `relay`: movement, position, input; in a validated room also the game's own `Game` frames | `MatchFound`, `LeaderboardUpdated`, presence, `PlayerRegistered` |
| Route | client → hub → clients | service → JetStream (player events: Postgres outbox first) → hub |
| What is kept | Nothing: a frame that cannot be queued for its receiver is dropped and counted | The event, in a JetStream stream on disk; a consuming service that fails gets it again, up to 5 deliveries |
| Last hop, hub → socket | Best effort | Best effort as well: a player who is not connected is not sent the event later and reads the state from the REST API |
| Time inside the server | 0.02–0.20 ms per message (measured); a validated room adds about 0.012 ms (measured) | Not on the per-frame path |

The two meet only in the hub, and only in one direction: the bus delivers into
it, and nothing a client sends can reach the bus. That is not a convention but
four tests on the source (`internal/wsgateway/boundary_test.go`): the relay
imports no bus, outbox or transport; only the bridge imports the bus; the
service contains no `Publish` call; the relay's frame type is not a durable
event's name. Anything that must not be lost goes through a durable path,
never through `relay`.

A room's ephemeral traffic is carried in one of two modes. Which one is
decided by matchmaking's record of the room, never by the client.

| Mode | Rooms | What the server does with a client's `relay` |
|---|---|---|
| **opaque-relay** | Every room without a game (the default) | Does not read it. Passes `data` on byte for byte to the room's other members, writing only `from`, the sender's identity, from its JWT |
| **validated-room** | Ghost Tag rooms (`"mode":"ghosttag"` at the queue) | Opens it and runs it through the game: speed, turn and arena validation, capture, half and match transitions. What the other player gets is the server's own `Game` frame, never the client's packet. The match result is decided on the server; a ranked one is to be written to Redis by the WebSocket service, keyed by the room ([design](docs/ghosttag-design-v3.1.md), section 4; not built yet, so every match is unranked) |

The validated room costs the server about 12 µs more per message than the
relay (0.073 ms against 0.061 ms), and is not measurable end to end:
[docs/latency.md](docs/latency.md#validated-rooms-ghost-tag-measured-2026-11-17).

<details>
<summary><b>Data model</b></summary>

```mermaid
erDiagram
    PLAYERS ||--o| PLAYER_STATS : has
    PLAYERS {
        uuid id PK
        varchar username UK
        varchar email UK
        varchar password_hash
        timestamptz created_at
        timestamptz updated_at
    }
    PLAYER_STATS {
        uuid player_id PK, FK
        int rank
        bigint score
        int games_played
        timestamptz updated_at
    }
    OUTBOX_EVENTS {
        uuid id PK
        text event_type
        text topic
        jsonb payload
        jsonb carrier
        text status
        timestamptz created_at
        timestamptz published_at
        int attempt_count
    }
```

</details>

### Decisions, and what was weighed against them

| Decision | Why | The alternative, and why not |
|---|---|---|
| **Transactional outbox for player events** | The player row and its event are written in one Postgres transaction and a relay publishes afterwards, so a committed registration cannot lose its event. Relay replicas share the table through `FOR UPDATE SKIP LOCKED`, without a leader. | *Publishing right after the commit*, a dual write: a crash between the two loses the event and leaves no trace of it. *Two-phase commit* between Postgres and NATS: neither supports it cheaply. The price paid instead is duplicates, so consumers are idempotent. [docs/outbox.md](docs/outbox.md) |
| **NATS JetStream as the event bus** | Durable, replayable, at-least-once with explicit ACK/NAK: `MatchFound` routes players into a game, so losing it between services is a correctness bug. Work-queue consumers share a durable; the WebSocket fan-out uses one ephemeral consumer per replica so every replica sees every event. | *Redis Pub/Sub*, the first transport and still selectable (`EVENT_BUS=redis`): already in the stack and faster, but a subscriber that is restarting never sees the message, and there is no acknowledgement or replay. *Core NATS* has the same gap. Kafka would fit behind the same `Publisher`/`Subscriber` interface and was not tried. [docs/messaging.md](docs/messaging.md) |
| **Game traffic stays off the bus** | A position update is worthless a moment later and there are tens of them a second per player, so it is relayed from memory, at-most-once, and dropped for a slow receiver. The server holds a message for 0.02–0.20 ms. | *The same message through JetStream.* Measured once, as an experiment on a branch that is not merged: the server held the message 6–10 times longer, and every frame would wait on NATS, up to the 5 s publish timeout when it is slow. The cost of the choice: the relay does not cross replicas, so the websocket service runs one. [docs/latency.md](docs/latency.md) |
| **k3s on one VPS** | Certified Kubernetes as a single binary, with Traefik, a load balancer and local-path storage included. The same Kustomize base runs on a laptop (k3d) and ran in production, and the server can be rebuilt from the runbook. | *kubeadm*: far more to install and maintain for a single node. Running the compose file on the server was never weighed: Kubernetes was the goal from the start. One node is one failure domain, whatever runs on it ([Known limits](#known-limits)). |

### Further design decisions

| Decision | Rationale |
|---|---|
| **Gateway terminates JWT, forwards `X-User-ID`** | Auth lives in one place; internal services stay simple and are reachable only on the cluster network. The WebSocket service validates tokens itself (browsers can't set headers on an upgrade) and re-checks the session at the handshake and every 10 s, so a logout closes live sockets too. |
| **Session revocation with a short-TTL in-process cache** | Every authenticated request honours logout without a Redis round-trip per request: a 5 s positive cache bounds how long a revoked token stays usable on one replica. |
| **Redis ZSETs for leaderboard and matchmaking queue** | `ZADD`/`ZREVRANK` are O(log n) at millions of members; a rank-scored queue lets each 5 s tick pair neighbours in O(n) with no sort step. |
| **Presence as its own service with TTL + heartbeat** | A full state machine (`ONLINE`/`IN_QUEUE`/`IN_MATCH`/`AWAY`/`OFFLINE`); a 45 s TTL refreshed every 15 s means a crashed client heals itself with no reaper job. |
| **Trace context inside the event envelope** | W3C trace headers travel in a `Carrier` field, so a trace survives Redis, NATS *and* the outbox's database round-trip. |
| **Fail fast on weak production config** | With `APP_ENV=production` every service refuses to start on a missing, short (< 32 chars) or default secret — a misconfigured release never takes traffic. |

Full discussion: [docs/architecture.md](docs/architecture.md)

## Production

The deployment as it ran from 2026-10-22 to 2027-01-01. None of it is up today;
the manifests, server settings and runbook that produced it are all in this
repository.

```mermaid
flowchart LR
    U(("Players")) -->|"api.gamemesh.app<br/>DNSSEC, CAA: Let's Encrypt only"| FW
    subgraph VPS["VPS · Ubuntu 24.04 · 2 vCPU / 4 GB"]
        FW["Provider firewall<br/>80/443 only"] --> TR["Traefik<br/>TLS 1.2/1.3, HTTP → HTTPS"]
        TR -->|"/, /health, /api"| GWp["gateway"]
        TR -->|"/ws"| WSp["websocket"]
        CM["cert-manager"] -. "HTTP-01, ECDSA P-384" .-> TR
        API["Kubernetes API<br/>(tailnet only)"]
    end
    Dev(("Developer")) -->|push to main| GHA["GitHub Actions<br/>test · scan · build · publish"]
    GHA -->|"GHCR images<br/>amd64 + arm64"| VPS
    GHA -->|"Tailscale (OIDC) +<br/>Kubernetes OIDC token"| API
```

| Layer | What ran |
|---|---|
| **Host** | One netcup VPS (x86), Ubuntu 24.04 with unattended security updates and reboots only when an update needs one; SSH only over Tailscale, keys only, no root login |
| **Network** | Provider-level firewall in front of the VM: only 80/443 (and Tailscale's WireGuard port) reached it. The Kubernetes API, the kubelet and SSH were unreachable from the internet (measured from another network) |
| **Cluster** | k3s v1.35 (single node), Secrets encrypted at rest, flannel `host-gw` (no UDP listener), Traefik keeping the client's real address for per-client rate limiting |
| **TLS** | cert-manager v1.21 with Let's Encrypt (staging proven first), ECDSA P-384 certificates (P-256 until 2026-12-07) |
| **Workloads** | The prod Kustomize overlay: 10 pods, all under Pod Security `restricted` (non-root, read-only root filesystem, no capabilities, seccomp), with startup/readiness/liveness probes and graceful shutdown |
| **Rebuild** | The whole server is reproducible from [docs/deployment.md](docs/deployment.md), verified by a rebuild drill on an empty VM |

A reboot was back to serving in about 40 seconds without intervention; a k3s
restart served every request (3,636 / 3,636).

### What was switched off

| | State since 2027-01-01 |
|---|---|
| **Server** | Powered off, its contract cancelled |
| **DNS** | The records for `api` and `status` are deleted; the domain expires in October 2027 |
| **Access** | CI's Tailscale credential, the backup bucket's tokens and every GitHub Actions secret are revoked or deleted |
| **Workflows** | `deploy`, `cluster-access` and `cert-check` are disabled; `ci` no longer publishes or deploys |

### Bringing it back

The [runbook](docs/deployment.md) rebuilds a server from an empty VM. Before
following it:

1. **Use your own domain.** `api.gamemesh.app` and `status.gamemesh.app` are
   written into the ingress, the admission policies, the deploy's smoke test
   and the certificate check.
2. **Restore `publish` and `deploy` in `ci.yml`** from the history (pull
   request [#233](https://github.com/AlpNuhoglu/gamemesh/pull/233) removed
   them), and enable the three disabled workflows.
3. **Make the image scans block again.** The comments in `ci.yml` name the
   settings. Expect findings: they were red in several images when they were
   relaxed, so take the fixes first.
4. **Create every secret anew.** None of the old ones is valid.

## CI/CD

### Today

```text
pull request, push to main, nightly
  ──► lint · unit tests (-race) · integration (Testcontainers) · web client
      · dependency, secret and misconfiguration scan · gitleaks (full history)
      · kubeconform · govulncheck · image builds ──► ci-ok (the one required check)
  ──► image scans (own and third-party): report only
```

The image scans still run and list what they find, but have not blocked since
production was retired: no server runs these images, and most fixes wait for an
upstream rebuild. Everything else still blocks a merge. Nothing is published or
deployed.

### While it was live

```text
pull request ──► the checks above, image scans included, all blocking ──► ci-ok

push to main ──► the same ──► publish (GHCR, amd64 + arm64, by commit SHA)
                          ──► deploy (environment: production, one at a time)
```

The **deploy** job, whose steps are still in
[`.github/actions/deploy`](.github/actions/deploy), did four things:

1. joined the tailnet as an ephemeral, ACL-restricted node and obtained GitHub
   OIDC tokens the Kubernetes API accepted only from this repository's `main`
   in the `production` environment;
2. checked that the commit's images were published, then applied the prod
   overlay after a server-side dry run;
3. waited for every rollout, then for `https://api.gamemesh.app` to serve the
   commit from the outside;
4. on any failure, redeployed the commit that ran before **with its own
   manifests and images** and failed the job.

## Security

The rules are in the manifests and server settings, and apply again to any
server built from them.

- **Least privilege for CI.** CI's Kubernetes identity may write only what the
  prod overlay holds, in one namespace — no Secrets, exec, delete, RBAC or
  cluster-scoped rights — and a `ValidatingAdmissionPolicy` keeps Services
  `ClusterIP` (no `externalIPs`) and Ingresses on the one public host,
  whoever writes them.
- **No long-lived credentials.** Tailscale workload identity federation and
  Kubernetes structured authentication both trust GitHub's OIDC tokens
  (5-minute lifetime), validated against immutable repository and owner IDs.
- **Pinned supply chain.** Actions by commit SHA, base and third-party images
  by digest, kubectl and kubeconform by checksum; Dependabot proposes updates.
  Accepted scanner findings are scoped to one file or binary and expire.
- **Secrets.** Never in the repository; random 32-byte values created in the
  cluster, encrypted at rest; services refuse weak values in production.
- **Edge.** In production: an HSTS-preloaded `.app` domain, DNSSEC, a CAA record
  allowing only Let's Encrypt, DMARC `p=reject`. In the code: spoofed
  `X-Forwarded-For` headers are ignored.

## Services

| Service | Port | Responsibility |
|---|---|---|
| `gateway` | 8080 | JWT termination + revocation check, rate limiting, CORS, reverse proxy, WebSocket upgrade passthrough |
| `player` | 8081 | Registration, login/logout, profiles, `player_stats`, outbox writes |
| `matchmaking` | 8082 | Rank-window queue, 5 s pairing tick, room creation, stale-entry eviction |
| `leaderboard` | 8083 | Score submission, global rankings, rank lookup |
| `websocket` | 8084 | Client connections, rooms, event fan-out, session checks, presence feed |
| `outbox-relay` | 8085 | Polls `outbox_events`, publishes to NATS, retries, dead-letters |
| `presence` | 8086 | Presence state machine, heartbeats, friend presence lookup |

Every service exposes `/livez` and `/readyz` (the latter checks its own
dependencies) and `/metrics`; the gateway's `/health` reports the deployed
commit.

## Quick start

One command brings up the whole stack — services, datastores and the
observability tools:

```bash
cp .env.example .env      # optional; everything has dev defaults
docker compose up --build
```

| URL | What |
|---|---|
| http://localhost:8080/play/ | **Ghost Tag**: wait five seconds for the bot, or open a private window as the second player |
| http://localhost:8080 | API Gateway |
| ws://localhost:8084/ws?token=… | WebSocket Gateway |
| http://localhost:16686 | Jaeger — distributed traces |
| http://localhost:9090 | Prometheus |
| http://localhost:3000 | Grafana — "GameMesh Overview" dashboard pre-provisioned |
| http://localhost:8222 | NATS monitoring |

Ports are bound to `127.0.0.1` only.

<details>
<summary><b>Smoke test</b></summary>

```bash
# Register + login
curl -s localhost:8080/api/v1/auth/register -d '{"username":"neo","email":"neo@example.com","password":"password123"}'
TOKEN=$(curl -s localhost:8080/api/v1/auth/login -d '{"identifier":"neo","password":"password123"}' | jq -r .token)

# Submit a score, read the leaderboard
curl -s localhost:8080/api/v1/score -H "Authorization: Bearer $TOKEN" -d '{"score":150,"increment":true}'
curl -s localhost:8080/api/v1/leaderboard/top/10

# Queue for a match (two players within the rank window are paired within 5 s)
curl -s localhost:8080/api/v1/queue -H "Authorization: Bearer $TOKEN" -d '{"rank":1000}'

# Live events
npx wscat -c "ws://localhost:8084/ws?token=$TOKEN"

# Then open Jaeger (:16686), pick the "gateway" service and follow the request
# end to end, including the asynchronous NATS hop.
```

</details>

<details>
<summary><b>Without Docker</b></summary>

```bash
# Needs local PostgreSQL + Redis + NATS (or: docker compose up postgres redis nats)
go run ./cmd/player & go run ./cmd/leaderboard & go run ./cmd/matchmaking &
go run ./cmd/presence & go run ./cmd/outbox-relay & go run ./cmd/websocket &
go run ./cmd/gateway
```

Set `OTEL_ENABLED=false` when running without a collector: the code paths stay
identical, spans just become non-recording.

</details>

### Browser client

The Ghost Tag client lives in `web/` (Vite, TypeScript). The gateway embeds its
build and serves it at `/play/`, only when `GAME_CLIENT_ENABLED` is on (Docker
Compose turns it on); with the flag off the path is a 404. The gateway's Docker
image builds the client itself, so the commands below are only for working on
it or for running the gateway without Docker.

```bash
make web        # npm ci + npm run build, writes internal/gateway/webui/embedded/app
make web-test   # type check and unit tests
cd web && npm run dev   # dev server on :5173, proxies /api and /ws to the gateway on :8080
```

Run `make web` before `go run ./cmd/gateway`, or `/play/` answers 503.

## Kubernetes locally (k3d)

The same distribution and base manifests as production had, on your machine:

```bash
k3d cluster create gamemesh --image rancher/k3s:v1.35.5-k3s1 \
  --api-port 127.0.0.1:6550 -p "127.0.0.1:18080:80@loadbalancer" --agents 0 --wait

make k8s-build     # builds gamemesh/<service>:dev and loads it into k3d
make k8s-apply     # kubectl apply -k deployments/k8s/overlays/local (refuses any other context)

kubectl -n gamemesh get pods
curl -H 'Host: gamemesh.localhost' http://127.0.0.1:18080/health
```

The manifests are a Kustomize tree: `base/` for what every environment shares,
`overlays/local` (local images, generated dev secrets) and
`overlays/prod` (published images, one replica each, TLS; what the server ran);
`monitoring/` (Prometheus and Grafana, in their own namespace). Guide:
[docs/deployment.md](docs/deployment.md)

## Messaging & the transactional outbox

Inter-service events flow over **NATS JetStream** (durable, at-least-once,
replayable) behind the `events.Publisher` / `events.Subscriber` interfaces;
`EVENT_BUS=redis` switches to Redis Pub/Sub without touching a service.

Player identity events use the **transactional outbox**: the player service
inserts into `outbox_events` in the same transaction as the business write, and
`outbox-relay` polls, publishes and marks rows published; failed publishes are
retried and eventually dead-lettered.

| Topic | Events |
|---|---|
| `events.player` | `PlayerRegistered`, `PlayerUpdated`, `SessionRevoked` (via outbox) |
| `events.matchmaking` | `MatchFound` |
| `events.leaderboard` | `LeaderboardUpdated` |
| `events.presence` | `PresenceOnline`, `PresenceOffline`, `PresenceStateChanged` |

Details: [docs/messaging.md](docs/messaging.md) · [docs/outbox.md](docs/outbox.md)

## Presence

```
OFFLINE → ONLINE → IN_QUEUE → IN_MATCH → ONLINE → …  (AWAY from any state)
```

Presence keys carry a 45 s TTL refreshed by 15 s heartbeats, so a missing key
**is** offline. The WebSocket gateway feeds connection lifecycle over HTTP and
batches the heartbeats of all its connections into one bulk call. Only
`OFFLINE → IN_QUEUE` and `OFFLINE → IN_MATCH` are rejected, so future
reconnect, party and rematch flows never need the state machine edited.

Details: [docs/presence.md](docs/presence.md)

## Observability

- **Metrics** — a Prometheus registry per service: per-route request/error/
  latency histograms plus domain metrics (active WebSocket connections, queue
  depth, matches created, events published/consumed/failed, presence
  transitions, outbox depth and dead-letters).
- **Tracing** — OpenTelemetry in all seven services over OTLP to a Collector
  and Jaeger; Gin, the gateway's proxy, Redis and GORM are instrumented (query
  values excluded), with manual spans on the business paths. High-volume event
  types are sampled down to 1 % while trace context keeps propagating.
- **Logs** — structured zap with `request_id`, `user_id`, `client_ip` and
  `trace_id`/`span_id` on every request, so a log line jumps to its trace.

Docker Compose runs all of it. In production, Prometheus and Grafana ran in
their own namespace, never exposed, and tracing (the Collector and Jaeger) was
not deployed. Nine of Grafana's panels were public on a status page. The first
four, under a k6 load from outside (30 requests/s and 20 WebSocket connections; the latency
spike at the start is k6's 40 bcrypt-bound register and login calls, the
load's own p95 is 2.5 ms server-side):

![The status page under load](docs/images/status-page-under-load.png)

Details: [docs/observability.md](docs/observability.md)

## Testing & load testing

```bash
make test               # unit tests, -race, coverage
make test-integration   # Testcontainers: real PostgreSQL + Redis (needs Docker)
make lint               # golangci-lint
make k6-matchmaking     # ramp to 5,000 concurrent matchmaking players
make k6-leaderboard     # 10,000 leaderboard updates
make k6-websocket       # 1,000 concurrent WebSocket clients
```

Measured at 500 virtual users for 1 minute on a single laptop that also runs
the load generator, all seven services and every datastore (`POOL=500 k6 run
--vus 500 --duration 1m`, docker-compose, rate limit raised as below;
2026-10-25) — a realistic arrival pattern, not a throughput benchmark. The p95
is the load's own (`http_req_duration{phase:load}`): setup's register and login
calls are bcrypt-bound, about 200 ms each, and counting them put matchmaking's
p95 anywhere between 86 and 190 ms from run to run (the "112 ms" this table
used to show):

| Scenario | What a virtual user does | Iterations | Req/s | p95 | Errors |
|---|---|---|---|---|---|
| matchmaking | `POST /api/v1/queue`, polls `GET /api/v1/queue/status` until matched, `DELETE /api/v1/queue` if not | 6,500 | 194 | 27–31 ms *(two runs)* | 0.00–0.13 % |
| leaderboard | `POST /api/v1/score`; every tenth iteration also `GET /api/v1/leaderboard/top/10` | 332,138 | 2,838 | 18 ms | 0.01 % |
| websocket | Opens `/ws`, queues (`POST /api/v1/queue`), joins the room its `MatchFound` names, stays 30–60 s, leaves | 936–955 sessions (avg 45–46 s) *(two runs, 2026-11-15)* | — | 22–73 ms *(connect)* | 0.00 % |

All three are HTTP or connection figures through the gateway. None of them is
the time a game message takes between two players; that is
[In-game latency](#in-game-latency), measured separately.

The websocket row was measured again on 2026-11-15 with a rewritten script.
Since 2026-11-14 a join is accepted only for a room matchmaking created and
only from one of its two players, so the rooms the old script made up
(`load-room-N`, ten clients each) are refused. A session now does what a
player does: it queues with its socket open, is matched, and joins the room
it is given. In the two runs:

- **Every session that was matched joined its room, and every one that joined
  was sent its partner's join or leave** (656 of 656 and 687 of 687). No join
  was refused. One session in the second run found no partner within 30 s.
- **`MatchFound` came 2.0–2.3 s after queueing at the median,** 4.4–4.6 s at
  p95 and 9.3–9.6 s at most: the matcher runs every 5 s. The join was answered
  within 2–3 ms at p95, on k6's millisecond clock.
- **About 270–280 sessions per run were still open when the run ended** and
  are not in those counts.

The earlier row, 989 sessions and 129 ms to connect (2026-10-25), came from
the old script. Only the connect figure measures the same thing in both.

The few errors are connections reset between k6 and Docker Desktop's port
forwarding, before the gateway. Before the gateway reused its upstream
connections (finding #96), the leaderboard run at 770 requests/s answered
12.7 % with 502: the gateway had run out of local ports.

<details>
<summary><b>Before citing numbers</b></summary>

- **The gateway rate-limits per client IP** (`RATE_LIMIT_RPS`, default 50). k6
  sends from one address, so above ~50 rps an unmodified run measures the
  limiter (80 % HTTP 429 at 500 VUs). Raise it for the load-test run only:
  `RATE_LIMIT_RPS=20000 RATE_LIMIT_BURST=40000 docker compose up -d --no-deps gateway`.
  The websocket scenario needs it too at `--vus 500`: every session queues
  once through the gateway, and 500 starting together had 392 of their queue
  calls refused at the default limit.
- **`POOL` must be ≥ the VU count:** each script provisions real accounts, and
  two VUs sharing a token are the same queue member.
- **500 VUs is the honest level on this hardware.** At 1,000 VUs a Jaeger trace
  shows the server spending 21 ms at p95 while k6 observes 204 ms; the slowest
  traces spend 99 % of their wall clock queueing on a saturated host, against
  267 µs of Redis work. The figures are a lower bound for dedicated hosts.

Full write-up: [docs/postmortem-throughput-ceiling.md](docs/postmortem-throughput-ceiling.md)

</details>

## In-game latency

**Measured, not reduced.** One player's message reached the other in about
40 ms in production, from a home connection in İstanbul to the server in
Nuremberg and back; a third run two days later took 73 ms, with the ping
round trip at 66 ms. The server held it for 0.02–0.20 ms (0.12–0.20 ms in
production, from its own histogram); the rest is network. Six candidate
improvements were examined and none gave a measurable gain: five were already
in place, and the one that needed a code change stayed inside the noise and
was reverted.

Game messages travel client → WebSocket hub → clients, in memory
(`{"action":"relay"}`), and never through JetStream or the outbox. In a
validated room (Ghost Tag) the hub hands them to the room's game, which
answers in their place; that costs the server about 12 µs more per message and
nothing measurable end to end (`latencybench -mode ghosttag`, local only).
[`scripts/latencybench`](scripts/latencybench) pairs players through
matchmaking and times 500 messages per pair on the monotonic clock.

| Where | Pairs | p50 | p95 | p99 | Ping round trip p50 |
|---|---|---|---|---|---|
| **Production**, İstanbul (home connection) → Nuremberg → İstanbul | 1 | 39.9 ms | 41.7 ms | 42.8 ms | 40.0 ms |
| | 10 | 41.7 ms | 45.0 ms | 48.0 ms | 41.6 ms |
| | 1, two days later | 73.1 ms | 117.2 ms | 391.2 ms | 65.8 ms |
| Local, bench and server on one machine | 1 | 1.07 ms | 1.58 ms | 1.95 ms | 0.80 ms |
| | 50 | 0.29 ms | 0.43 ms | 0.59 ms | 0.32 ms |

That third run as the server saw it, on the public
status page (2026-11-14, 19:29:47–19:30:24 UTC, one pair, 20 messages a second): 0.20 ms a message on average, nothing shed
and nothing rejected. Each point covers the minute before it, so the lines run
on past the end of the run.

![The status page's relay panels during a one-pair run](docs/images/status-page-relay.png)

Before and after, locally. No server change is in the code between the two
columns; where they differ, it is the session (the Docker VM was restarted in
between), which is why every change was compared with a control from its own
session.

| Pairs | | Baseline | After | Inside the server (mean) |
|---|---|---|---|---|
| 1 | p50 / p95 / p99 | 1.30 / 2.15 / 2.82 ms | 1.07 / 1.58 / 1.95 ms | 0.13 → 0.11 ms |
| 50 | p50 / p95 / p99 | 0.28 / 0.39 / 0.60 ms | 0.29 / 0.43 / 0.59 ms | 0.022 → 0.024 ms |

| Examined | Finding (50 pairs, noise 0.02 ms at p50) |
|---|---|
| Game traffic on JetStream or the outbox | None was; the boundary is now pinned by source tests |
| Nagle's algorithm | Already off, read from the socket. An explicit call measured 0.293 ms against 0.290 ms: reverted |
| Compression | Already not negotiated; a test keeps it so |
| Batching | None on this path: a frame waits 0.006 ms to be written |
| Extra hop | There was none in production. The local gateway hop costs 0.04 ms |
| Write path | No wait: 0.013 ms per write |

**EXPERIMENT, not a result.** A throwaway build that sends the same message
through JetStream and back measured +0.09 ms p50 at 50 pairs and +1.67 ms at
one pair, with the server holding the message 6–10 times longer. The relay
never took that route, so nothing was gained by avoiding it.

The relay does not cross websocket replicas, which is why production ran one.
Method, every run and what was left out: [docs/latency.md](docs/latency.md).

## Configuration

Everything is environment-driven with working development defaults — see
[.env.example](.env.example). The knobs worth knowing:

| Variable | Default | What |
|---|---|---|
| `APP_ENV` | `development` | `production` refuses missing, short or default secrets |
| `EVENT_BUS` | `nats` | `nats` (JetStream) or `redis` (Pub/Sub) |
| `MATCH_INTERVAL_SECONDS` / `MATCH_RANK_WINDOW` | `5` / `100` | Pairing tick and rank tolerance |
| `PRESENCE_TTL` / `PRESENCE_HEARTBEAT_INTERVAL` | `45s` / `15s` | Presence expiry and refresh cadence |
| `SESSION_CACHE_TTL` | `5s` | Revocation-check cache; the worst-case revocation lag |
| `RATE_LIMIT_RPS` / `RATE_LIMIT_BURST` | `50` / `100` | Per-client rate limit at the gateway |
| `TRUSTED_PROXIES` | — | Proxies whose `X-Forwarded-For` the gateway believes (Traefik's pod network in Kubernetes) |
| `OTEL_ENABLED` | `true` | Tracing on or off; the code path is the same |

## Repository layout

```
cmd/            entrypoints of the seven services
internal/       service logic (handlers → services → repositories)
pkg/            shared libraries: auth, config, database, events, health,
                httpx, logger, metrics, middleware, server, tracing
deployments/
  docker/       the one multi-service Dockerfile
  backup/       the nightly backup's image: dump, encrypt, upload
  postgres/     the database image: the official one with Alpine's fixes
  k8s/          Kustomize: base, overlays/{local,prod},
                monitoring, namespaces, cluster-level manifests (cert-manager,
                issuers, RBAC, admission policies, Traefik)
  server/       the retired VPS: sshd and update policies, k3s config, OIDC
                auth, Tailscale policy, k3s backup
.github/        CI; the disabled deploy, cluster-access and cert-check
                workflows; reusable actions
web/            the Ghost Tag browser client (Vite, TypeScript)
migrations/     versioned SQL migrations
scripts/        database schema and seed, k6 load tests, latency bench,
                k8s helpers
tests/          Testcontainers integration tests
docs/           architecture, API, operations
```

## Known limits

What the system does not do, or was not shown to do before production was
retired. The first two groups and the last hold wherever it runs; **Data and
recovery** and **Operations** describe the server.

**One of everything**

- **One node.** The deployment had a single failure domain: with the VPS down,
  everything was. Every service ran one replica.
- **The websocket service cannot run a second replica.** The in-game relay fans
  out from one replica's memory and does not cross replicas, so two players of
  a room on different replicas would never hear each other. The real-time path
  therefore does not scale horizontally, and a rollout of that service closes
  every open connection; clients have to reconnect.
- **Rate limits are per process.** The gateway's per-client limit and the
  relay's per-player limit live in memory; with more replicas each would allow
  its own share.

**Real-time path**

- **The relay is at-most-once.** A frame for a receiver whose send buffer is
  full is dropped and counted, never retried. A player may send 60 messages a
  second (burst 120) with 1 KiB of data each; more is dropped without a reply.
- **Rooms expire after an hour** (`ROOM_TTL`). Players already in the room
  stay; one who drops after that cannot rejoin.
- **When Redis is unreachable** a join is refused, but the 10 s session re-check
  keeps existing connections open instead of closing them, so a revoked
  session's sockets can outlive it until Redis is back.
- **Latency was measured from one place:** both players on one home connection
  in İstanbul. 50 pairs were not run against production, and the slow tail
  (one message at 138 ms) was recorded, not traced.

**Data and recovery**

- **Backups covered Postgres and k3s's state, nightly.** Up to a day of writes
  could be lost. Redis (sessions, the matchmaking queue, presence, the
  leaderboard's sorted set), the JetStream streams and Prometheus's history
  were not backed up: after a restore every player logs in again and the
  leaderboard starts empty.
- **The restore was done once,** into an empty VM: 38 minutes, about 25 of them
  on two problems the runbook has since been corrected for. It was not
  timed again with the corrected runbook, and restoring over a live database
  was never tried.
- **A rollback redeploys the previous commit's manifests and images.** It does
  not undo a schema change, data, or cluster-level manifests.
- **Volume sizes are not enforced.** Every volume is a directory on the node's
  one partition (`local-path`), so one that fills the disk fills it for all.
  The disk was checked hourly from inside (alerts at 70 % and 85 %) and shown
  on the status page; unused images were removed after a week.

**Operations**

- **Alerts went by e-mail only,** from outside probes that ran every 3 minutes;
  there were no alert rules inside the cluster ([Roadmap](#roadmap)).
- **No certificate was ever renewed on schedule.** The first ones were replaced
  on 2026-12-07, when their keys moved to P-384, and the server was retired
  before the new ones came due.
- **The deploy's smoke test is narrow:** `/health` has to report the commit,
  `/api/v1/leaderboard` to answer 200, and a join on `/ws` to get an answer. It
  does not register, queue or submit a score, and it cannot tell whether the
  room lookup behind a join works.
- **Cluster-level manifests were applied by hand** (RBAC, admission policies,
  issuers, the kubelet's settings); CI could not touch them, and nothing
  checked that the server matched the repository.
- **Grafana's login form is not switched off.** What kept it from the internet
  was the ingress, which routes only the public dashboard's own paths, and the
  admission policy that refuses any other route.

**Accounts**

- **Accounts are deleted only with the game's release flag on.** With
  `GAME_CLIENT_ENABLED` a player can delete their own account
  (`DELETE /api/v1/players/me`), and a sweep removes guest accounts idle for
  30 days and the accounts the latency measurement left
  (`bench…@latencybench.invalid`; production held 44 of them). Without the
  flag there is no way to delete an account. `deploysmoke`, which the deploy
  logs in as, is an ordinary account outside those names.
- **Any logged-in player can submit any score for themselves.** The leaderboard
  trusts `POST /api/v1/score`; there is no game server to vouch for a result.

## Roadmap

Deliberately not built; none of it is in the code. Most of it was planned for the
server, so with production retired it is a list of what would come next if
GameMesh were deployed again, not work in progress.

**In the code, useful without a server:**
- **Ranked Ghost Tag:** the WebSocket service writes a match's result to Redis;
  every match is unranked until then ([design](docs/ghosttag-design-v3.1.md),
  section 4).
- **JWT:** asymmetric signing, so only the player service can mint tokens, and a
  key ID for rotation without logging everyone out.
- **One versioned migration tool** instead of four places that define the schema;
  distroless images.

**Alerts that wake someone:** a phone notification or an on-call rotation, and
outside probes more often than every 3 minutes, so that a shorter outage cannot
pass unseen.

**Monitoring:**
- **Alerting:** Alertmanager with rules for pods not ready or crash
  looping, disk over 80 %, memory pressure and OOM kills, failed scrapes;
  tested with `promtool test rules` and a real trigger.
- **Logs:** collected and searchable (Loki), next to the metrics.
- **Long-term metrics:** production kept 7 days or 2 GB on the node.
- **Status page polish:** theme; a logarithmic latency axis, so a burst of
  bcrypt-bound logins does not flatten the millisecond scale.
- **More panels:** per-service breakdowns, container and node resources
  (cAdvisor, node-exporter), Traefik's own edge metrics.
- **Load tests from CI:** k6 from GitHub Actions runners rather than a laptop on
  a home network, and as a performance regression check.

**Platform:**
- High availability: more than one node, a managed or operator-run Postgres
  (CloudNativePG), a leader lock so matchmaking can roll out without a gap.
- NetworkPolicy between pods; GitOps (Argo CD or Flux) instead of push deploys.
- k3s 1.36; dual-stack, then an AAAA record.
- Scanning the arm64 images and cert-manager's; Secrets encrypted with
  secretbox once k3s supports it as stable.

The deployment plans keep the full lists, with what each item is waiting for:
[phase 1](docs/deployment-phase1-plan.md), [phase 2](docs/deployment-phase2-plan.md) *(Turkish)*.

## Documentation

- [Architecture & design decisions](docs/architecture.md) · [Design document](docs/design-document.md)
- [API reference](docs/api.md)
- [Messaging](docs/messaging.md) · [Transactional outbox](docs/outbox.md) · [Presence](docs/presence.md)
- [Observability](docs/observability.md)
- [In-game latency](docs/latency.md) — what was measured, how, and what each change did
- [**Deployment & production runbook**](docs/deployment.md) — rebuild, deploy, roll back, rotate secrets, troubleshoot
- [Troubleshooting](docs/troubleshooting.md)
- [Throughput post-mortem](docs/postmortem-throughput-ceiling.md)
- [Deployment phase 1 plan & findings](docs/deployment-phase1-plan.md) *(Turkish)* — every step from a laptop to production, with measurements
- [Deployment phase 2 plan & findings](docs/deployment-phase2-plan.md) *(Turkish)* — monitoring, the public status page, load validation; backups and outside alerting

## License

MIT
