# Rust Rush — Session Log

> This file is referenced from several TODO.md entries (Phases 18/19/20/25) but
> was never actually committed to the repo — the earlier sessions' notes lived
> outside it. Starting it here, from the August 19, 2026 session forward.

---

## August 19, 2026 — Prevent path-blocking tower placement + live placement preview

### The problem

A July 2026 fix made a fully walled-in enemy stop in place instead of counting
as a leak, so the player takes no damage for sealing the lane. Correct on its
own, but it opened a farming exploit: wall the lane mid-wave, let towers shoot
the frozen enemies for free (they take damage, deal none, and never reach the
goal), then sell one tower to reopen the route and let the near-dead enemies
walk in.

The fix is prevention, not detection. If a placement can never seal the only
route, the exploit has no setup. Existing trapped-enemy handling in
`updateEnemies` is untouched — it's still reachable in real play, because a
tower can wall an enemy into a pocket while spawn→goal stays open.

### What was built

**Server (the actual fix)**

- `ErrPathBlocked` added alongside `ErrInsufficientGold` / `ErrInvalidPlacement`
  in `state.go`.
- `pathExistsWithExtraBlock(start, goal, extraX, extraY) bool` — the
  reachability half of `findPath` with one extra ad-hoc blocked cell. Mirrors
  `findPath`'s blocked-set construction (map walls + every existing tower) and
  its expansion order, but returns a bool: no parent walk, no path allocation.
  `mapDef.set` is a fixed-size array, so `blocked := gs.mapDef.set` copies —
  the shared registry entry is never mutated.
- `AddTower` runs the check after every existing validity check and **before**
  gold is deducted, so a rejection leaves the room byte-for-byte unchanged.
  Skipped when `SpawnPoint`/`GoalPoint` are nil (mirrors `RecalculateEnemyPaths`).
- `WouldBlockPath(x, y) bool` — read-only preview wrapper under `RLock`.

**Server (preview endpoint)**

- `MessageTypeCheckPlacement = "check_placement"` in `hub.go`.
- `client.go` handler: takes `{x, y}`, replies to the requesting client only
  (not broadcast) with `{x, y, blocks_path}`. Echoes x/y back so an async reply
  can be matched to its cell. Purely advisory — `AddTower` is still the gate.
- `place_tower` rejection ack now distinguishes `path_blocked` from
  `invalid_placement`. Protocol/log only; the client ignores the ack status.

**Client**

- `PlacementCheckStore` (in `types/game.ts`): `results` (cell → blocks_path),
  `pending` (cell → epoch), and an `epoch` counter. Created in `App`, passed to
  `GameCanvas` as a ref like `liveStateRef`. App writes replies; GameCanvas
  requests, reads and invalidates.
- Requests fire from a `useEffect` keyed on the hovered cell, and only for
  cells that already pass every synchronous check (not a wall/spawn/goal, not
  occupied) — a cell that's invalid for another reason is never asked about.
- Three ghost-tower states replace the old binary valid/invalid:
  **pending** (breathing alpha 0.34±0.06, no range ring), **confirmed safe**
  (unchanged 0.45 + range ring), **blocks path** (0.25 ghost + a red no-entry
  glyph: stroked circle with one diagonal bar).
- Click gating: a placement click only proceeds on a cached `blocks_path: false`.

### Judgment calls (visual first drafts — expected to be tuned)

1. **Pending alpha: `0.34 + 0.06 * sin(t * 5)`** (≈0.28–0.40, ~1.26 s period).
   Sits between the placeable 0.45 and the rejected 0.25. The pulse is there
   because a static in-between alpha reads as "dim", not as "waiting" — but on
   localhost the reply lands in ~1 ms, so this state is almost never seen in
   practice. It only matters on a real network. **Tune or drop the pulse
   freely.**
2. **Pending hides the range ring.** The ring is the strongest "go ahead"
   signal on the board; showing it before the placement is cleared would read
   as approval. This is what makes pending visually distinct from safe in a
   still frame — the alpha difference alone is subtle (see
   `playtest-shots/pathblock-1-safe.png` vs `pathblock-2-pending.png`).
3. **Blocks-path glyph: circle + diagonal bar**, radius `CELL_SIZE * 0.33`,
   3px stroke, 8px red bloom, drawn at full opacity over a 0.25 ghost. Reuses
   `PALETTE.danger` per the brief but deliberately **not** the existing
   corner-to-corner slash — that slash means "you cannot build on this cell at
   all" (wall/spawn/goal/broke), whereas this is a different problem: the cell
   is fine, the *maze* is the issue. At 0.25 the ghost turret underneath is
   quite faint behind the glyph; readable, but if "still-visible ghost" matters
   more, raise that alpha.
4. **Cache invalidation is versioned, not surgical.** Whether a cell seals the
   lane depends on every other tower, so any placement or sale invalidates
   *every* cached answer — including "safe" ones, which can flip to "blocks"
   and back. The layout is identified by the joined tower-id list (ids are a
   monotonic counter and towers never move, so the list identifies the layout
   exactly). Derived from the throttled `gameState` prop rather than
   `liveStateRef` so it's a plain reactive dependency; the ~100 ms lag only
   means the ghost sits in pending a beat longer after a placement.
5. **Stale replies are dropped via the pending ticket, not a hover comparison.**
   The brief suggested discarding a reply if the cursor has moved on. That's
   the wrong axis: an answer is about the *cell*, not the cursor, and keeping
   it cached is what makes moving back to a cell instant. What actually goes
   stale is the *board*, so the epoch stamped on the pending entry is the
   guard — a reply whose epoch no longer matches finds no ticket and is
   discarded instead of cached as fact.

### Two holes found in self-review and closed

- **Click with no prior mousemove** (cursor already parked on the canvas at
  page load) had no cached answer, so the click did nothing and a second click
  would have died the same way. The click now seeds the check on a miss, so the
  retry lands. The click itself is still gated — that part is per the brief.
- **A dropped reply left a cell pending forever** (unclickable for the rest of
  the run, since only a layout change clears pending). `pending` is now cleared
  whenever `isConnected` goes false, so reconnecting re-asks.

### Ancillary change

`handleMouseMove` now dedupes `hoveredCell` by cell value instead of setting a
fresh object per event. The brief assumed hover state already only changed on
cell-boundary crossings; it didn't — every mousemove allocated a new `{x, y}`
and re-rendered React. Deduping was required for "one request per cell crossed"
to be true, and it cuts a re-render per mousemove as a side effect.

### Test changes that were necessary (not optional)

The brief expected existing tests to pass unmodified. Two could not, because
they deliberately construct the state that is now illegal:

- **`wallColumn` (behavior_test.go)** built its wall *through* `AddTower` and
  `t.Fatalf`'d on error — the sealing tower is now rejected. It appends to
  `gs.Towers` directly instead. The trapped-enemy tests it feeds
  (`TestTrappedEnemyStopsInsteadOfLeaking`, `TestTrappedEnemyResumesWhenUnblocked`,
  `TestSpawnWaveFullyBlockedAtStartCompletes`) are otherwise unchanged and still
  pass, and the behavior they cover is still reachable in play.
- **`map_difficulty_sim_test.go`** `t.Fatalf`'d on any `AddTower` error. Its
  greedy bot already had "if that sealed the lane, take it back and re-place"
  logic; it now falls through to that on `ErrPathBlocked` instead of failing.
  The measured difficulty numbers are unchanged (verified with `MAP_SIM=1`) —
  the old flow placed-then-removed the sealing tower, which restored the same
  board the new flow never leaves.
  - *Minor wart left alone:* `simPlaceBestOpen`'s internal
    `if gs.FindPathFromSpawn() != nil` re-check is now logically dead (AddTower
    can't return a sealing placement). Left in place — harmless, and touching
    it risks perturbing the difficulty numbers.

### New tests

Go — `internal/game`:
- `TestAddTowerRejectsSealingThePath` — narrowing placements allowed, the
  sealing one rejected with `ErrPathBlocked`, no gold/tower mutation, path
  still open after.
- `TestAddTowerPathBlockedOnEveryMap` — subtest per registry map.
- `TestWouldBlockPath` — both outcomes, idempotent, no mutation.
- `TestPathCheckSkippedWithoutSpawnGoal` — nil-guard, no panic.

Go — `internal/websocket` (new file `placement_check_test.go`):
- `TestCheckPlacementRoundTrip` — drives `handleMessage` directly against a
  buffered send channel: reply type, x/y echo, both `blocks_path` outcomes,
  read-only (tower count unchanged), and `AddTower` refusing the same cell.
- `TestCheckPlacementIgnoresBadRequests` — non-numeric x, missing y, unknown
  room: all dropped with no reply, so a bad client can't pull something it
  might read as "safe".

### Verification

- `go vet ./...` clean; `go test ./...` all packages pass. (`-race` unavailable
  here: needs CGO.) `MAP_SIM=1` difficulty harness reruns clean.
- `gofmt`: my code is clean. `gofmt -l` still flags `state.go`/`manager.go`,
  but only for pre-existing CRLF line endings and pre-existing struct-tag
  alignment in `Enemy` — no hunk touches the new code. Left alone.
- Client: `tsc --noEmit`, `eslint --max-warnings 0`, `npm run build` all clean.
- **Playwright, 11/11 checks** (production build on :8080). Screenshots in
  `playtest-shots/pathblock-*.png`:
  - 161 mousemove events across 8 cells → **9** `check_placement` requests, 9
    distinct cells, **0** duplicates. Re-hovering an answered cell re-asks
    nothing.
  - All three ghost states captured (safe / pending / blocks).
  - Click on the sealing cell sends no `place_tower`; click while pending
    sends none either; a normal placement one cell over still acks `placed`.
  - **Bypass check:** a second raw WebSocket joining the same room and sending
    `place_tower` for the sealing cell directly — server acks `path_blocked`.
    The client gate is a courtesy; the server is the fence.

### Not touched

Map/difficulty/enemy/sound/evolution/scoring logic, and the `updateEnemies`
trapped-enemy idle/resume behavior. No git operations — working tree left for
review.

---

## November 11–12, 2026 — Docker image vulnerability fix (Go 1.27.4, Alpine zlib)

### The trigger

A Grype scan on 2026-11-11 of the running image on NinjaUnraid
(`rust-rush:latest`) found fixable issues:

- Go standard library, built with go1.25.14: 1 Critical, 7 High, 1 Medium.
  No fix on the 1.25 line; fixed in 1.26.10+ or 1.27.3+.
- Alpine zlib 1.3.2-r1 (Critical), fixed in 1.4-r0.

### What changed (`8a61f35`)

| Item | Old → New |
|---|---|
| `go.mod` `go` line | 1.25.0 → 1.27.0 |
| `go.mod` `toolchain` line | none → go1.27.4 |
| Build image | `golang:1.25-alpine` → `golang:1.27.4-alpine3.24` |
| Runtime image | `alpine:3.24` → `alpine:3.24.4` + `apk upgrade --no-cache` |
| zlib in the image | 1.3.2-r1 → 1.4-r0 |
| golang.org/x/crypto | v0.55.0 → v0.59.0 |
| golang.org/x/sys | v0.47.0 → v0.50.0 |
| modernc.org/libc | v1.73.4 → v1.73.5 |
| mattn/go-isatty | v0.0.20 → v0.0.24 |

README and SETUP now say Go 1.27+.

**The zlib catch.** Alpine 3.24.4, the newest point release, still ships zlib
1.3.2-r1; 1.4-r0 exists only in the v3.24 package repo. A base-image bump alone
would not have fixed it, so the runtime stage runs `apk upgrade --no-cache`.
Docker caches that layer, so production rebuilds need `--pull --no-cache`.

**x/crypto** went past a patch bump on purpose: v0.55.0 carries three
module-level advisories (`x/crypto/ssh` deadlocks, unmaintained `openpgp`).
govulncheck showed the code never calls them, but Grype flags by module
version. `modernc.org/sqlite` stayed at v1.53.0: newer releases are minor
bumps with no advisories.

### Go 1.25 → 1.27 breaking changes reviewed

No code changes were needed. The ones that touch this code:

- **1.26, ServeMux:** trailing-slash redirects are 307 instead of 301, so
  `/admin` → `/admin/` is no longer cached permanently by browsers.
- **1.27, encoding/json:** now backed by the v2 implementation. Same behavior,
  error text may differ. No test asserts on JSON error text; every WebSocket
  message goes through it.
- **1.26, net/url:** stricter about colons in hosts. `originAllowed` compares
  strings and never parses URLs, so unaffected.
- **1.27, gofmt and vet:** alignment tweak and a new `%w`-pointer printf check.
  Both clean, so the CI gofmt step still passes.
- `asynctimerchan` removal, TLS GODEBUG removals, `Response.Body` draining:
  not used or client-side only.

### Verification

- `go test ./...`: all 7 packages pass. WebSocket e2e and hub tests passed 3
  runs in a row. `-race` unavailable locally (no cgo); CI ran it green.
- govulncheck: no vulnerabilities. gofmt and vet clean on 1.27.4.
- **Live WebSocket smoke test** against a production-flag build with
  `ALLOWED_ORIGINS` set: foreign origin → 403; allowed origin joined, placed a
  tower, started a wave, enemies spawned; 181 `game_state` frames in 3 s
  (60/s). `/admin` → 307, `/health` → 200.
- Client: `npm audit` 0 vulnerabilities (no changes needed); lint, 12 tests
  and build pass.
- **Docker (NinjaPC, Docker Desktop):** `docker build --pull --no-cache`
  succeeded; image has zlib 1.4-r0, runs as 99:100, healthy. Grype
  `--only-fixed`: "No vulnerabilities found".
- CI on `8a61f35`: server, client and docker jobs all green.

### Deploy (2026-11-12 00:10)

Pulled `/mnt/user/appdata/rust-rush-src` through P6 Ops (`c1523f6` →
`8a61f35`). Jaime rebuilt from the Unraid terminal with
`docker compose build --pull --no-cache rust-rush && docker compose up -d rust-rush`;
the `apk upgrade` step ran fresh. New container `ec1b0ffc` (was `89f23f43`),
image `046613f1` (was `0b636c09`), healthy, 0 restarts, clean logs,
`https://rust-rush.jaime.build/health` → 200.

### Left unfixed

- busybox CVE-2025-60876 (Medium, also `ssl_client`): no fix released. It's in
  busybox `wget`, used only by the container's own health check against
  localhost.

---

## November 22, 2026 — Night-shift bug hunt, rate-limit race, LAN port closed

A night-shift run (find bugs, prove each with a failing test, fix it), then
follow-ups Jaime approved. Commit `38bb988`. Every fix below started as a
test that failed on the old code.

### Bugs fixed

- **Server crash on Continue.** `LoadSave` and `FlushSaves` called
  `wg.Wait()` on the saver's `sync.WaitGroup` while other rooms kept
  calling `wg.Add(1)`. Go panics on that ("WaitGroup is reused before
  previous Wait has returned"), which took the whole process down. A stress
  test hit it 3 of 3 runs. The saver now takes a flush marker job: `flush()`
  queues it behind everything already queued and waits for the saver to
  reach it. It also can't be starved by saves queued after it.
- **Wave stuck forever.** `RecalculateEnemyPaths` tried the enemy's next
  waypoint, then its rounded position. Past the midpoint of a step the
  rounded position *is* the next cell, so a tower placed there left both
  candidates blocked and parked the enemy in place for good. It now tries
  the next waypoint, then all four cells around the enemy (`cornerCells`),
  nearest first. All four, not just floor/ceil: just after a turn the enemy
  is up to 0.1 off-axis, and the cell it is leaving is a mixed corner (found
  by the code-review pass).
- **Parallel requests got past the account limits.** Login, register, change
  password and delete account checked `Blocked(ip)` before the ~50 ms
  Argon2 hash and called `Add(ip)` after it, so 20 of 20 parallel wrong
  passwords were checked (cap 10) and 12 of 12 parallel signups went
  through (cap 5). `WindowLimiter` now has `Reserve` (check and count in one
  locked step), `Release` and `Count`; each handler reserves first and
  releases on outcomes that shouldn't count. What counts is unchanged: wrong
  passwords, and signups that created an account. `Blocked` and `Add` were
  removed so the racy pattern can't come back.
- **Shutdown could undo a save.** Room loops keep ticking during shutdown,
  so a run that ended after `FlushSaves` queued its save deletion with
  nobody waiting, and the database then closed. `SaveAll` now pauses every
  room before saving.
- **Leaderboard ties.** Two players with the same score in the same second
  (`ended_at` has one-second resolution) were listed 1 and 2, but
  `PlayerStanding` gave both rank 1. Both queries now break exact ties by
  `user_id`.

### Behavior change

- **Endless runs are off the leaderboard** (Jaime's call). Runs started in
  Endless have no win wave capping their score. A run won and then continued
  into Endless is recorded once, at the win, with `endless = 0`, so it still
  counts.

### Deployment change: no LAN port

`netutil.ClientIP` trusts `CF-Connecting-IP` from anyone who can reach the
port. On the LAN port (host 8102) a client could send a new value every
request and land in a fresh bucket each time, which removes every per-IP
limit (admin lockout included). The old comment said this "never raises a
limit"; it now says the port must be reachable only through cloudflared.

Jaime confirmed the tunnel already targets `http://rust-rush:8080` and moved
the Uptime Kuma monitor to the public URL. P6 Ops removed `ports:` from the
compose file, and Jaime recreated the container. Verified: no host binding,
public `/health` 200, `192.168.0.12:8102` refuses. The Dockerfile's example
compose block now shows no `ports:` line.

### Verification

- `go test ./...` all 7 packages pass with the new tests; `go vet` and gofmt
  clean. Client lint, typecheck and 12 tests pass. `-race` unavailable
  locally (no cgo).
- Second opinions: a subagent bug hunt of accounts/websocket/stats/admin,
  a code-review pass and a Codex review of the diff. Every claim was checked
  against the code before acting.

### Left alone

- Password length counts bytes on the server and UTF-16 units in the
  browser, so e.g. 70 "é" passes the browser and fails the server.
- Malformed JSON frames skip the per-connection message rate limit (each
  logs a line).
- A transient database error during the WebSocket handshake makes a signed
  in player join as a guest.
- `RaiseFurthestBeaten` failing after login reports progress 0 in that one
  response (the stored value is unchanged).
- Admin login has the same check-then-count shape, but its credential
  compare is fast, so the window is tiny.
