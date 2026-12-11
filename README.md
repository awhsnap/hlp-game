# HALF-LIFE PROTOCOL (working title)

A browser strategy game about time. Your clock is your life, your currency and
your score, and it never stops draining. Stake time on tasks across a low-poly
vector map, outlast your rivals, and try to keep your mind intact while the
Ministry of Continuity's terminal starts lying to you.

Inspired by the cold, quiet dread of DEFCON and the time-as-money world of *In Time*.

## Modes

- **Skirmish** (solo): you against 1 to 3 AI rivals, each with its own personality.
- **Grid War** (multiplayer): host a grid, share the five-letter code, and play in
  real time with up to 4 controllers. The host can fill empty seats with AI.

## How a match works

- Five phases of 90 seconds. Every phase, everyone's clock drains faster.
- The **task board** lists jobs on map nodes. Each one costs a stake up front.
  Dispatch one of your 3 agents; it travels, works, then comes home.

| Task | What it does |
|---|---|
| Harvest | Drains a node's reserve into your clock. Costs lucidity. Empty nodes become ghost zones. |
| Courier | Pick up a capsule and carry it to another node. The payout rots in transit. |
| Claim | Annex a neutral node. It tithes time to you until its reserve runs out. |
| Sabotage | Freeze a rival's node and skim their clock. They get a trace with your name. |
| Mercy | Give time away. Restores lucidity; a neutral city joins you. |
| Contract | Anonymous job. Big payout, a trap, or a piece of the story. |

- **Zones**: eastern zones cost more and pay more.
- **Lucidity**: cruelty wears it down. Below 45 you see tasks that do not exist.
  Below 25 the map misreports who owns what and phantom agents appear.
- **Loans**: the Ministry lends an hour at 20% interest per phase. Debt counts
  against your final score.
- **Winning**: last clock running, or the most time (minus debt) when the
  Global Reserve hits zero.

Keys: `1`-`9` dispatch the task in that slot, `L` loan, `R` repay, `M` sound.
Drag to pan the map, scroll to zoom, click a node to inspect it.

## Architecture

One Go binary, no third-party dependencies.

```
main.go                  entry point; reads PORT and HLP_SPEED
internal/game/           authoritative simulation (no networking)
  world.go               zones, nodes, headquarters
  game.go                clocks, phases, agents, commands
  tasks.go               task generation and resolution
  ai.go                  rival personalities
  view.go                per-player views (and lucidity distortions)
  text.go                Ministry broadcasts and lore
internal/server/         HTTP API, rooms, Server-Sent Events
web/static/              embedded client: HTML, CSS, JS, vendored Three.js
```

- The server ticks each room 10 times a second and streams each player their own
  view 5 times a second over **Server-Sent Events**. Commands are plain JSON POSTs.
- The client renders the map with **Three.js** (vendored in `web/static/vendor`,
  MIT licensed) and the HUD with plain DOM.
- Rooms live in memory and are cleaned up 2 minutes after everyone leaves.

### API

| Method | Path | Body |
|---|---|---|
| POST | `/api/skirmish` | `{name, rivals}` → `{room, token, player}` |
| POST | `/api/rooms` | `{name}` → host a Grid War lobby |
| POST | `/api/rooms/{code}/join` | `{name}` |
| POST | `/api/rooms/{code}/command` | `{token, type, task?}`; type is `dispatch`, `loan`, `repay`, `add_ai`, `start` |
| GET | `/api/rooms/{code}/stream?token=` | SSE: one `init` event, then `state` events |
| GET | `/healthz` | |

## Develop

```sh
make run        # http://localhost:8080
make fast       # matches run 4x speed (HLP_SPEED=4)
make test       # vet + unit tests, including an AI-only balance run
```

`go test ./internal/game -run Balance -v` prints match length and survival for AI-only games.
Tuning constants are at the top of `internal/game/game.go`.

## Deploy to Fly.io

Pushing to `main` runs the tests and deploys through GitHub Actions
(`.github/workflows/deploy.yml`). It needs a repository secret named
`FLY_API_TOKEN`; the workflow creates the Fly app on the first run.

To deploy by hand instead:

```sh
fly launch --no-deploy --copy-config   # first time only; pick an app name if hlp-game is taken
make deploy                            # fly deploy --ha=false
```

Matches are held in memory, so keep the app on **one machine**. A second machine
would not know about rooms created on the first. If Fly ever creates two, run
`fly scale count 1`. The machine stops when idle and wakes on the next visit.

## Next steps

- Persist nothing yet: add accounts and match history when needed.
- Story campaign (*Borrowed Hours*) layered on the same simulation.
- Reconnect grace for Grid War, spectators, and a public lobby list.
- Balance: humans currently do better than the AI; tune `AIReaction`, payouts and drain.
