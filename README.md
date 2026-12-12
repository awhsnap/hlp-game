# HALF-LIFE PROTOCOL (working title)

A real-time browser strategy game about time, played on a low-poly vector map.
Every city holds a pool of time. Drag from your city to send it; land more than a
city holds and it is yours. Spend time to upgrade and link your cities, and keep
your mind intact while the Ministry of Continuity's terminal starts lying to you.

Inspired by the cold, quiet dread of DEFCON and the time-as-money world of *In Time*.

## Modes

- **Skirmish** (solo): you against 1 to 3 AI rivals, each with its own personality.
- **Grid War** (multiplayer): host a grid, share the five-letter code, and play in
  real time with up to 4 controllers. The host can fill empty seats with AI.

## Time Fronts: how a match works

- **Cities** hold time (shown as H:MM) and refill while you own them. Grey cities are
  neutral and start with a small garrison: grab them early.
- **Drag** from one of your cities to any city to send a stream (25/50/75/100% with
  keys 1–4). Streams lose a little time in flight. Landing more than a hostile
  city holds captures it, upgrades included. Sending to your own city reinforces it.
- **Click** your city to open the upgrade ring. Upgrades are paid from that city's pool
  and cost a little upkeep:

| Upgrade | Effect per tier (max 3) |
|---|---|
| Mint | +50% production, bigger cap |
| Bulwark | hostile streams shrink 15% on arrival |
| Relay | streams sent from here fly 30% faster and rot slower |

- **Trade routes**: shift-drag between two of your cities (or ROUTE in the ring).
  Both produce 30% more per route, up to two each. Rival streams passing over a route cut it.
- **Capitals** absorb a further 25% of hostile streams. **Time Banks** produce more and
  are immune to inflation.
- **Inflation**: each new phase (five phases of 100 seconds) shrinks every pool outside a bank.
- **Stimulus**: the Ministry injects 45 minutes into your capital, at 20% interest per
  phase. Debt counts against your final score.
- **Lucidity**: captures, cut routes and stimulus wear your mind down. Below 45, rival
  and neutral numbers are misreported. Below 25, ownership flickers and phantom streams
  head for your cities.
- **Winning**: take everything, or hold the most time (minus debt) when phase V ends.

The in-game "Orders from the Ministry" panel walks new players through the first moves.

## Architecture

One Go binary, no third-party dependencies.

```
main.go                  entry point; reads PORT and HLP_SPEED
internal/game/           authoritative simulation (no networking)
  world.go               zones, cities, capitals
  game.go                pools, streams, capture, upgrades, routes, phases, commands
  ai.go                  rival personalities (expand, defend, invest, attack)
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
| POST | `/api/rooms/{code}/command` | `{token, type, ...}`: `send {from,to,frac}`, `upgrade {node,kind}`, `route {from,to}`, `stimulus`, `repay`, `add_ai`, `start` |
| GET | `/api/rooms/{code}/stream?token=` | SSE: one `init` event, then `state` events |
| GET | `/healthz` | |

## Develop

```sh
make run        # http://localhost:8080
make fast       # matches run 4x speed (HLP_SPEED=4)
make test       # vet + unit tests, including an AI-only balance run
```

`go test ./internal/game -run Balance -v` prints match length, survivors, upgrades and routes for AI-only games.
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
- Balance: AI-only matches are decided by conquest in 4–6 minutes; tune the constants in `game.go` and the AI's think interval.
