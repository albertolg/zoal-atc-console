# The Makefile

Every workflow in this repository goes through the Makefile: building,
running, testing, measuring and shipping the console. Plain `make` (the
default goal is `help`) lists every target with a one-line description; this
page is the full reference — what each target does, what it needs, which
variables change its behaviour, and the workflows the targets fit into.
[`working-here.md`](working-here.md) carries the short version.

Targets fall into four groups:

- **The gate and everyday checks** — what must pass before a change is called
  done.
- **Running a console** — one process, two processes, or the compose stack
  behind a load balancer.
- **Suites behind build tags** — tests that need something outside the
  repository (a model, an X-Plane installation, the plugin's source,
  recordings). Never run by the gate, always vetted by it.
- **Measurements and data** — numbers for decisions and the assets the
  console embeds, rather than pass/fail checks.

## Prerequisites

| Need | For |
| --- | --- |
| Go (the version in `go.mod`) | Everything. |
| Docker | `redis`, `redis-test`, `dev`, `rollout`, `scale`, `haproxy-reload` — and `test`, `race`, `gate`, `test-load`, which start the test Redis for you. |
| An X-Plane 12 installation (`XPLANE`, default `~/X-Plane 12`) | Every target that runs a console (`run`, `run-pair`, `dev`, `replay`), plus `test-xplane` and `timetable`. |
| A language model: Ollama at `LLM_URL` with `LLM_MODEL` installed, or the `codex`/`copilot` CLI logged in on this machine | Running a console verifies the model at startup: `run`, `run-pair`, `replay`, `test-model`, `compare-models`. `dev` takes Ollama only — a container has neither CLI nor its login. |
| The plugin repository (`ZOAL_ATC_PLUGIN`, default `~/git/zoal-atc`) and a C++ compiler | `test-plugin`, `measure-traffic`. |
| Node | `dashboard` (`npm ci` + `npm run build`), and `standalone`'s PDF guide (`npx marked`). |
| Google Chrome | `standalone` only: `scripts/markdown-pdf.sh` prints the install guide with headless Chrome (override the path with `CHROME`). |
| cmake | `measure-traffic`, which builds the plugin's own measurement tool. |

## The gate and everyday checks

| Target | What it does |
| --- | --- |
| `make help` | Lists the targets: greps this file's `## ` comments. `container-provider` is the only target without one, being a guard rather than a command. |
| `make build` | Builds `bin/console` from `cmd/console`. |
| `make fmt` | `gofmt -w` over every Go file. |
| `make lint` | `go vet` over the whole repository **and** over every build-tag suite (`model,xplane,flight,catalog,explore,load,compare,plugin`), then fails on any unformatted file. The gate runs none of those suites, but vets them, so a rename that breaks one fails here rather than unseen until somebody runs it. |
| `make race` | All tests under `-race`, against the test Redis (started if needed), 15-minute timeout. The race detector rather than plain `test` because almost everything here is a goroutine reading or writing a socket or a stream. |
| `make test` | All tests against the throwaway test Redis on 6380 (started if needed). |
| `make gate` | `lint` + `race`. **This must pass before a change is called done.** |
| `make clean` | Removes `bin/`. Deliberately preserves `logs/` for postmortem debugging. |

## Running a console

| Target | What it does |
| --- | --- |
| `make run` | One console process hosting every component, with the dashboard bundle as committed. Listens on `ADDR` (default `127.0.0.1:8765`). The only run target that works with `LLM_PROVIDER=codex` or `copilot`, because a CLI provider needs the machine it is logged in on. |
| `make run-pair` | Two whole consoles sharing one Redis: instance `a` on :8801 and `b` on :8802, logging to `logs/a.jsonl` and `logs/b.jsonl`. Connect an aircraft to either; whichever instance takes a turn from Redis decides it. |
| `make dev` | The target to use with an aircraft connected. Docker Compose starts Redis and HAProxy (never recreated if already running, except once a Redis made before the consoles reached it over a Unix socket: its data is kept); `scripts/rollout.sh --watch` then builds an image — the console and the current dashboard bundle — and keeps two identical consoles healthy, replacing them one at a time whenever `cmd/`, `internal/` or `go.mod` changes, so a healthy console always holds sockets. HAProxy alone owns host loopback :8765, the origin the local plugin and the Cloudflare Tunnel use. Ctrl-C stops the watching and leaves the stack running; `docker compose logs -f console` follows the consoles. |
| `make rollout` | One rolling replacement without watching: rebuild the image, replace each replica only after its replacement is healthy. |
| `make scale REPLICAS=n` | Run n consoles, configured exactly as `make dev` configures them; later rollouts keep the count. |
| `make haproxy-reload` | Validate and reload a locally edited `deploy/haproxy.cfg` (`USR2`) without dropping open sockets. |
| `make compose-env` | Print the compose settings as shell exports. For `scripts/rollout.sh`; rarely run by hand. |
| `make container-provider` | The guard `dev`, `rollout` and `scale` depend on: fails when `LLM_PROVIDER` is a CLI a container cannot use, and says to stop the containers and use `make run`. Not a command in itself. |

Settings you hand `make dev` from outside it — `PREFIX`, `LLM_URL`,
`LLM_MODEL`, `DASHBOARD_TOKEN` — are pinned for the lifetime of the watcher;
everything else is read again from the Makefile before every roll, so a
changed default reaches the consoles without restarting `make dev`.

## Suites behind build tags

Tests that need something outside the repository live behind build tags and
are never part of `make gate`: the gate is hermetic and has to run on a
machine with no model, no X-Plane and no plugin checkout. Each uses
`-count=1`, because Go caches a passing test and cannot see a change outside
the repository — `test-plugin` once passed from the cache against a plugin
path that no longer existed.

| Target | Tag | What it proves | Needs |
| --- | --- | --- | --- |
| `make test-plugin` | `plugin` | `wire.Encode`'s output parses the way the aircraft plugin's own hand-written JSON parser parses it — checked against the plugin's source, not against this repository's description of it. | Plugin repo, C++ compiler. |
| `make test-xplane` | `xplane` | What navdata, terrain and Approach read out of a real X-Plane installation: the channel join against `atc.dat` and every airport `apt.dat` publishes, rather than against a fixture. | X-Plane installation. |
| `make test-model` | `model` | Each role's corpus of what pilots actually say — plain, abbreviated, and damaged the way whisper damages it — through the production prompt, parser and confidence gate, asserting the intent and the words committed, never a confidence decimal. It takes minutes, and the answer can change when nothing in this repository did; that is why it is not the gate. Point it at another model with `LLM_PROVIDER`/`LLM_MODEL` before flying a role's corpus on one. | The configured model. |
| `make test-load` | `load` | A bank of aircraft keying up on one frequency all get answered, and how long each waited (`FLIGHTS=`, default 20). | Test Redis. |
| `make replay FLIGHT=<dir>` | `flight` | A recorded flight flown through a whole console again on its own clock. Defaults to the latest session in `RECORDINGS`; 4-hour timeout. | A recording, Redis, X-Plane data, the model. |
| `make explore` | `explore` | The console with no model treated as the state machine it is: every state a flight can reach by button, every deadline, delivery result and tune, and the dead ends among them with the shortest path there (`docs/architecture/exploration.md`). Leg by leg; minutes. | A few minutes. |
| `make explore-whole` | `explore` | The same search with no leg boundaries — each flight as one search from first call to last. Hours, and a whole flight writes tens of gigabytes: point `EXPLORE_DIR` at a disk with room (empty uses the system temporary directory). | Hours, big disk. |
| `make catalog-candidates` | `catalog` | What the open tier had to look up across the recorded flights, grouped by tool — the work list for what the catalogue should cover next. | `RECORDINGS`. |

## Measurements and data

These produce numbers for decisions and assets for the build, not verdicts.

| Target | What it does |
| --- | --- |
| `make compare-models` | Twenty prompts this console really sent — from the DEBUG log of live flights, each labelled with the answer it should have had — through production's own transport and per-task decoding, for every model in `MODELS`, printing accuracy and latency side by side. `REPEAT=n` asks each prompt n times; `CASES=readback,sector` narrows by name; `OUT=file.json` keeps every answer. `MODELS=codex/gpt-6-luna,copilot` asks the CLIs: a model behind one is `<cli>/<model>`, the bare name its default. The default is `LLM_MODEL`, beside Ollama's where that is a CLI's. 2-hour timeout. |
| `make measure-traffic` | How often a cockpit needs to be sent other aircraft (#1128): the AI motion model's truth and every recorded real flight, fed through the plugin's own TrackSmoother at several rates and clocks by the plugin's `traffic_measure` tool, and the error and judder of what it draws per phase. Writes `.measure-traffic/results.md`; `docs/architecture/traffic.md` has the numbers. |
| `make fsm` | Reads every controller's state machine out of its source into `docs/controller-fsm/data.js` (stamped with the current commit); open `docs/controller-fsm/index.html`. Run it after controller changes and commit the result. |
| `make redis` | Starts the Redis every live console shares (Docker Compose, `REDIS`, default 127.0.0.1:6379) and waits for it to answer. |
| `make redis-test` | Starts the tests' throwaway Redis: container `zoal-atc-redis-test` on `TEST_REDIS` (default 127.0.0.1:6380), no persistence, a 1 GB memory ceiling, nothing outliving a test. `test`, `race`, `test-load` and `gate` start it for you. |
| `make timetable` | Records the newest `DAYS` days of adsb.lol's ADS-B into the console's timetable (`TIMETABLE`), routed against `XPLANE`'s navdata so the AI flights file a SID, STAR and route. Some 3.5 GB of download and a few minutes a day; days it already has are left. A running console flies the new file once it is restarted. |
| `make dashboard` | Rebuilds the React dashboard into `internal/web/view/static`, which Go embeds into the binary (`npm ci` first when the lockfile is newer). The bundle is committed so `make build` needs no Node — which also means a frontend change without this target silently embeds a stale bundle. Run it and commit the result. |
| `make standalone` | Builds `dist/zoal-atc-console.zip`: static, stripped binaries for macOS arm64, Windows amd64 and Linux amd64, a start file per system, `config.yaml`, the timetable, and the install guide as Markdown and PDF — a console for a person with no Docker, no Redis and no repository (`deploy/standalone`). Where there is no `TIMETABLE` it runs `make timetable` first, which needs `XPLANE`. The PDF needs Node and Chrome. The programs are not signed, and the guide says what that asks of the person. |

## Variables

Every variable is `?=`, so the command line and the environment both override
it: `make dev XPLANE="/path/to/X-Plane 12"`, `make test-model LLM_PROVIDER=codex`.

### What the consoles are configured with

These feed the flags and `ZOAL_ATC_*` environment variables of `run`,
`run-pair`, `dev`, `replay` and the model suites. The console binary itself
adds its own layers — a flag wins over the environment, the environment over
`config.yaml`, the file over the Go default (the README has the full table).

| Variable | Default | Meaning |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8765` | Where `run` listens. Loopback by default because the dashboard shows everything and has no credential unless `DASHBOARD_TOKEN` is set. **8765 is also the Cloudflare Tunnel's origin: never bind anything else to it.** (`run-pair` ignores this and uses 8801/8802.) |
| `PREFIX` | `atc` | The console's Redis key prefix (`-prefix`). |
| `REDIS` | `127.0.0.1:6379` | The Redis live consoles share. |
| `XPLANE` | `~/X-Plane 12` | The installation the navdata dataset is built from; mounted read-only under compose. |
| `SCENERY` | derived from `XPLANE` | Its global scenery, whose elevation is the ground radar positions keep aircraft above. Follows symlinks here because a container cannot; empty where there is none, and the console uses navdata's grid minimum. |
| `TERRAIN` | `~/.cache/zoal-atc/terrain` | What has been read from the scenery mesh, 60 KB a degree square, kept across runs. |
| `DASHBOARD_TOKEN` | *(empty)* | The dashboard's basic-auth password. Empty leaves the board open — loopback only, with a warning in the log — because it shows every transcript, position and clearance the facility can see. `run`, `run-pair` and `dev` all pass it through, in the environment rather than on a command line. |
| `RECORDINGS` | `~/atc-flights` | Where every flight session is recorded, one directory per "new flight". `replay` and `catalog-candidates` read it; `RECORDINGS=` turns recording off. |
| `TIMETABLE` | `~/.cache/zoal-atc/timetable/timetable.sqlite`, or the research repository's export where there is one | The recorded traffic the console flies. |
| `DAYS` | `1` | How many of the newest days `make timetable` records, 1 to 7. |

### The model

| Variable | Default | Meaning |
| --- | --- | --- |
| `LLM_PROVIDER` | `ollama` | `ollama`, or the `codex` or `copilot` CLI logged in on this machine. A CLI works only where it is logged in: `make run`, not `make dev`. |
| `LLM_URL` | `http://192.168.68.54:11434` | The Ollama address. This default suits one developer's machine — override it. |
| `LLM_MODEL` | `qwen4:35b-a3b-q4_K_M` (ollama only) | The model controller judgement asks. A CLI provider with no model uses its own default. |

### Tests, measurements and outputs

| Variable | Default | Meaning |
| --- | --- | --- |
| `TESTFLAGS` | empty | More `go test` flags for `make test`, `make race` and `make gate`; CI runs the gate with `-coverprofile`. |
| `TEST_REDIS` | `127.0.0.1:6380` | The tests' own Redis, apart from the console's on 6379. |
| `TEST_REDIS_CONTAINER` | `zoal-atc-redis-test` | Its Docker container name. |
| `FLIGHTS` | `20` | `test-load`: how many aircraft key up at once. |
| `FLIGHT` | latest in `RECORDINGS` | `replay`: which recording to fly again. |
| `EXPLORE_DIR` | *(empty: system temp)* | Where `explore`/`explore-whole` keep their states; a whole flight spills tens of gigabytes, so point it at a disk with room. |
| `MODELS` | `LLM_MODEL`, beside Ollama's | `compare-models`: comma-separated `<cli>/<model>` or bare Ollama names. |
| `REPEAT` | `1` | `compare-models`: asks per prompt. |
| `CASES` | *(all)* | `compare-models`: narrow by case name, e.g. `readback,sector`. |
| `OUT` | `out.json` | `compare-models`: where every answer is kept. |
| `MEASURE_DIR` | `./.measure-traffic` | `measure-traffic`: its workspace, removed and rebuilt each run. |
| `ZOAL_ATC_PLUGIN` | `~/git/zoal-atc` | The plugin repository. |
| `DIST_DIR` | `dist` | `standalone`: where the zip is built. |
| `GO` | `go` | The Go toolchain. |
| `BIN_DIR` | `bin` | Where `build` puts the console. |

## Rules worth knowing

- **Two Redises, never mixed.** 6379 is the live console's (`make redis`);
  6380 is the tests' (`make redis-test`). On 17 November the gate ran against
  the console's Redis while it was full, failed on out-of-memory, and had been
  adding its load to the store pilots were flying on. Tests isolate themselves
  by key prefix and never flush.
- **Port 8765 is the tunnel.** The Cloudflare Tunnel for the live console
  terminates there, and `ADDR` defaults to it. Never bind a test server or
  another tool to 8765 on a machine serving the tunnel.
- **`make gate` is the definition of done.** Formatting, vet (build-tag suites
  included), and every test under the race detector. Everything else on this
  page is optional or needs something the gate deliberately does not assume.
- **The dashboard is open without `DASHBOARD_TOKEN`.** It shows every
  transcript, position and clearance; the console warns when it serves a
  network without one. Set the token for anything but a loopback run.
- **A CLI model provider never runs under compose.** `dev`, `rollout` and
  `scale` refuse `LLM_PROVIDER=codex`/`copilot` at the `container-provider`
  guard rather than starting consoles that never become healthy. Use
  `make run LLM_PROVIDER=codex`.
- **A frontend change needs `make dashboard`.** The bundle is committed;
  without the rebuild the stale one is silently embedded.
- **Wire changes need `make test-plugin`.** It compiles the aircraft's own
  JSON parser and checks what the encoder produces against what actually reads
  it.

## Common workflows

**First checkout.** Install the prerequisites above. `make test` to see the
suite green (it starts its own Redis). `make timetable` if you want the AI
traffic, `make dashboard` if you touched the frontend. Then `make dev` and
connect an aircraft — which must transcribe in the cockpit; a plugin without
its model sends audio, and this console refuses it with a reason in
`/v1/dead-letters`.

**A change, start to finish.** Edit; `make fmt`; `make gate`. Add
`make test-plugin` when `internal/wire` changed, `make dashboard` (and commit
the bundle) when the frontend did, `make test-model` when a role's prompt or
corpus did. The work lands as one pull request from a git worktree.

**Flying with an aircraft.** `make dev` with Ollama, or `make run
LLM_PROVIDER=codex` to ask a logged-in CLI instead. The dashboard is at
`http://127.0.0.1:8765/dashboard`.

**A flight went wrong.** Find the turn in the dashboard transcript, then
`make replay FLIGHT=<the directory under RECORDINGS>` to fly the recorded
session through a whole console again. [`working-here.md`](working-here.md)
has the rest of the debugging path (`/v1/trace`, `/v1/dead-letters`,
`/metrics`).

**Choosing or changing a model.** `make test-model` proves a role's corpus
survives the model that will hear it; `make compare-models MODELS=a,b` puts
the real prompts beside each other for accuracy and latency. The numbers
belong in `docs/design.md`, not in a PR description.

**Hardening a controller.** Fly it, write the findings into the role's
document (`docs/delivery.md` and siblings), fix the list. `make test-model`
before and after; `make explore` for the dead ends a button press can reach.