# Code style

One way to do each of the things every package does. Where the code
disagrees with this page, the code is what changes; a new exception is a
change to this page first.

What a machine can check is checked: `style_test.go` at the repository root
runs in `make test` and `make gate` and fails on an import of `cmd` from `internal`, a second
name for an aliased package, a package documented in the wrong place, a
setter or functional option after `New`, a logger that is not the last
argument, a file that declares a type's config, the type or its constructor
out of order, an interface listing a method its package never calls, a constructor returning an interface, a type whose
methods call their receiver by two names, a method on a struct type with a
value receiver, an exported method with no doc
comment in another file than its type, and a doc comment that opens with the
name of another declaration than the one under it. `guides_test.go` beside it
fails when a guide, a `CLAUDE.md` or the README names a file or a piece of code
that is not there, and when a `CLAUDE.md` is too long or has been left behind by
its package.

The interface rules follow Marc Nuri's "Go Interfaces: Design Patterns & Best
Practices" (blog.marcnuri.com), which is the Go community's ordinary advice:
small interfaces, declared where they are used, introduced only when there is
more than one thing to put behind them.

## Layers

`cmd/console` reads flags and wires. It holds the console's `config`, one
`start<Component>` function per component, and the adapters that join one
package's port to another package's type. It holds no policy, geometry or
state machine: those belong to the internal package that owns the capability,
where they can be tested without a console.

Nothing under `internal/` imports `cmd`. A package that needs settings
declares its own `Config` with only the fields it reads, and the command
fills it in.

Controller packages keep the import rule in `internal/atc/CLAUDE.md` and the architecture
test: `atc/contract`, `atc/readback`, `atc/answer` and `geo`, nothing else.

## Interfaces

- **Declared by the consumer.** A package names the interface it needs, next
  to the code that calls it, with only the methods it calls. Routing's
  `Flights` is routing's, even though `flight.Flights` satisfies it.
  `atc/contract` is the one shared vocabulary, because seven controllers and
  the runtime consume the same ports.
- **Only what the consumer calls.** An interface lists the methods its
  package calls and no others, so nothing depends on what it does not use.
  Most are one to three methods; a store the consumer uses whole
  (`navdata.Store`, `flight.Store`) is as big as that use. The packages that
  hold shared vocabulary — `atc/contract`, `event`, `frequency`, `wire`,
  `web/model` — declare ports many packages share, and are the exception.
- **Named for the capability**: `Ledger`, `Occupancy`, `Sequencer`. Never
  `Manager`, `Service` or `Interface`, and no `I` prefix or `Impl` suffix.
- **Only with a second implementation.** A real one and a test double count
  as two. A type with one implementation and no test seam is used concretely.
- **Accept interfaces, return concrete types.** Constructors return `*T`,
  never the interface it happens to satisfy. A factory that chooses which
  implementation to build (`motion.NewLeg`, by the leg's path terminator) is
  the one case that returns the interface, because there is no single type
  to return.
- **A function as an interface** is an `XxxFunc` type with the interface's
  one method, declared beside the interface it adapts
  (`contract.FlightPlansFunc`). The command does not declare its own.
- **Compile-time checks** (`var _ Ledger = (*TransmissionLedger)(nil)`) go
  where the implementing package already imports the interface's package.
  An import is never added for one; the composition root is the check then.

## Components

A component is anything that runs: a worker on a stream, a carrier, a
projector, a server. Each has exactly one shape.

```go
// NewWorker carries ... (what it does, in a sentence)
func NewWorker(flights Flights, ledger Ledger, stream event.Stream,
	cfg WorkerConfig, log *slog.Logger) (*Worker, error)

func (w *Worker) Run(ctx context.Context) error
```

- **Required ports are arguments**, in the order the work flows, with the
  event stream last among them. The compiler then refuses a console that
  forgot one. The constructor still rejects a nil.
- **Everything optional is a field of the config**, nil or zero meaning off
  or the default: settings, timeouts, `Pace`, `Now`, and optional ports such
  as an airtime arbiter or a voice registry. The constructor fills in the
  defaults, so a zero config is a working one.
- **No setters after construction.** No `WithX` methods returning the
  receiver and no functional options: a component is complete when `New`
  returns, so nothing can `Run` it half configured, and nothing writes to it
  from another goroutine afterwards.
- **The config is called `Config`**, or `<Type>Config` where a package
  builds more than one component (`WorkerConfig`, `CarrierConfig`). Not
  `Options`, `Ports`, `Params` or `Settings`.
- **The logger is last, named `log`**, stored in a field named `log`, and
  `slog.Default()` when nil.
- **`Run(ctx) error`** is the only entry point, and the command starts it
  under the supervisor (`c.workers.run`). Nothing is started with a bare `go`.

Controller modules are the one other shape: `New(deps Dependencies)
*Module`, because the runtime builds all seven alike from
`roles.Dependencies`. Values (a `motion.Taxi`, a `wire.Traffic`) are
constructed however reads best; this section is about things that run. The
scenario `Harness` is a test language and keeps its fluent setters, because a
scenario reads as the sentence it tests.

A function that composes components rather than being one — `pipeline.Start`,
`web.New`, `flightreplay.Start` — takes a single `Config` and the logger
last, because what it is given is a list, not a few ports.

Redis adapters take the client first: `NewXStore(client *Client, …)`.

A controller package is laid out the same way in every role, so a reader who
knows one knows where to look in the other six: `module.go` (`Dependencies`,
`Module`, `New`, `Handle`), `state.go`, `pilot.go` (`handlePilot`),
`judge.go`, `phraseology.go`, `phrasebook.go`, `readback.go`,
`coordination.go`, `observe.go`, `menu.go`, `answer.go`, `explain.go`,
`questions.go` and `messages.go` (its sentences, in `messages/`), with a file
per procedure beside them. A subject several roles have goes by one name in each:
`emergency.go`, `handoff.go`, `separation.go`, `radar.go`. `pilot.go` and
`observe.go` hold the order things are asked in, and what each one decides is in
its own file.

## Receivers

A method on a struct type takes a pointer receiver, in tests as well: one kind
of receiver everywhere, so a reader never has to look up how a method was
declared to know whether a call can change the value. A named type that is not
a struct — a string enum such as `contract.Role`, a `Func` adapter, a slice or
a map — keeps a value receiver, because its constants and conversions have no
address. Once one of its methods needs a pointer, as an `UnmarshalJSON` or a
heap's `Push` does, every method on it takes one (`contract.Slots`): a type
never mixes the two.

A pointer method needs something addressable to call. A value a function
returns is held in a variable first (`at := ownship.Position()` and then
`at.Usable()`), and a composite literal is taken by its address
(`(&contract.RunwayHold{...}).Key()`). A method that answers a changed copy
copies its receiver before changing anything (`out := *m`), so the value it was
called on stays as it was. A frame or fake that satisfies an interface is
passed as a pointer, and the constructors that build one (`wire.NewGUIEvent`)
return it.

## Names

- Packages are named for the capability they own, never `utils`, `common`,
  `handlers` or a protocol mechanism. A reader who has not opened the package
  should be able to guess what is in it: `turn`, not `stt`, for a package that
  transcribes nothing.
- One word means one thing. A name already taken by something else here is not
  reused, however well it fits: a pilot is a person, so the AI's package is
  `aipilot`, and a controller's sentences are its messages because "the
  catalogue" is the facts a question is matched against.
- A type is declared where it is owned, not in the package that asks for it: the
  fleet's refusals are `fleet`'s, and the web layer reads them.
- A file is named for what it holds, never for how it came to exist: no `glue`,
  `misc` or `helpers`. What `internal/redis` builds over a client is a `Store`,
  in the file named for it (`runway_decision.go` holds `RunwayDecisionStore`).
- A Go rename never changes a stream name, event type, Redis key or JSON field.
  Recorded flights and consoles still running the last build read them.
- Every package is in the package maps in `CLAUDE.md` and
  `docs/development/README.md`.
- No `Get` prefix on a getter or constructor, and no stutter:
  `redis.Open`, not `redis.NewRedisStore`.
- An import is aliased only when its name would clash or mislead, and then
  always the same way: `internal/redis` is `redisstore` (it is not go-redis),
  `internal/atc/runtime` is `atcruntime` (it is not the standard library's),
  and `internal/web/model` is `webmodel` (a bare `model` here reads as the language
  model, which is `internal/llm`). A
  file-local clash, such as a test rig named for a package, aliases that
  package in that file only.

## Files

A package's doc comment is in the file named after the package
(`turn/turn.go`), in `doc.go` where there is no such file, or in the one
file a small package has. Every package has one. A package of some thirty files
or more has an index of them by subject there (`redis`, `contract`, `approach`,
`center`, `navdata`), and a new file is added to it. Each component
has its own file named for it (`worker.go`, `carrier.go`), holding, in order:
the interfaces it consumes, its config, the type, the constructor, `Run`, and
the rest. Any other file that constructs a type with `New` keeps the same
order for it: ports, config, type, constructor.

Imports are in three groups: the standard library, other people's packages,
then this repository's.

A file that has come to hold a second subject is split by subject, and the new
file named for it: `gateway/server.go` is the server, `connection.go` one
aircraft's socket and `claim.go` who holds a flight.

A file may declare a method on a type another file of the package declares,
when the method serves this file's subject: `Separation` projects each
aircraft's path, so `AircraftState.Straight` sits in `separation.go`. Such an
exported method carries a doc comment, because it is the one method whose
reader cannot find the receiver where the method is. One comment may stand
over a run of one-line methods on consecutive lines, as over a group of
constants: `contract/point.go` says once what seven `Position` methods are.
