# Moving the console to Rust

Status: **decided**, 10 December 2026. Nothing here is built yet. This
document reviews the plan the user gave and lays out how to carry it out one
package at a time without interrupting the consoles pilots fly on. The user's
answers to the questions the review raised are recorded under
[Decisions](#decisions), and the rest of the document follows them.

The plan as asked:

1. replace one package under `internal/` at a time;
2. compile each replaced package into a dll/so/dylib;
3. have the Go code load those libraries;
4. change no contract or signature;
5. move the console packages last, to retire the last of the Go.

The plan works, with four amendments. Points 1, 3, 4 and 5 stand as asked. Point
2 changes: one static library, not one dynamic library per package. Points 1
and 4 hold in full for about three-fifths of the code. The rest needs a
different seam, which the console already has. The measurements and reasons
follow.

## What was measured

A throwaway spike (scratchpad, not committed) built a Rust `staticlib` with
edition 2024 and linked it into a Go test package through cgo. It was measured on
the development machine (Apple M2 Max, Go 1.26.0, Rust 1.99.1):

| Crossing                                                   | Cost per call |
|------------------------------------------------------------|---------------|
| Go function, for reference                                 | 2.3 ns        |
| Go → Rust, scalar arguments                                | 20.9 ns       |
| Go → Rust → Go, a JSON round trip of a four-field struct   | 346 ns        |
| the same round trip in Go's own `encoding/json`            | 1,136 ns      |
| Rust → Go callback, on the thread Go called in on          | 105 ns        |
| Rust → Go callback, from a thread Rust created             | 136 ns        |

The spike also showed four things:

- A Rust panic caught with `catch_unwind` crossed back to Go as an ordinary
  error, and the whole suite ran under `-race`.
- `serde_json` and Go do not write the same JSON. For `{3.0, "<a&b>"}` Go writes
  `{"a":3,"d":"\u003ca\u0026b\u003e"}` and serde_json writes
  `{"a":3.0,"d":"<a&b>"}`.
- A `cdylib` that calls back into Go cannot be linked on macOS. The
  Go-exported symbol is undefined when the dylib is linked, and `ld` refuses it.
  A `staticlib` resolves it when the console is linked.
- A Rust `staticlib` needs only `-lSystem -lc -lm` on macOS
  (`--print native-static-libs`).

A controller activation already costs milliseconds and a model call takes
seconds, so a crossing costs nothing next to the work it carries. The
crossing is a cost only for a function Go calls in a tight loop. That limit
decides which packages can sit behind the boundary.

## The four amendments

### 1. One Rust library, not one per package

Rust has no stable ABI between separately built libraries. Every `cdylib`
carries its own standard library, allocator and panic runtime, and two
`staticlib`s linked into one binary collide on the Rust runtime's symbols. A
Rust type also cannot cross from one library to another, so with a library per
package, Rust Delivery could not call Rust readback without going back through
C.

The fix is the usual Rust layout. There is one Cargo workspace with **one crate
per Go package**, and those crates call each other natively. **One** crate,
`atc-ffi`, depends on the crates that have moved and exports the C ABI. The Go
console links that one library. Moving a package means adding its crate to
`atc-ffi`'s dependencies.

### 2. Linked statically, not loaded at run time

`atc-ffi` builds as a `staticlib` and cgo links it into `console`. The console
stays one binary: the Dockerfile still copies one file, nothing depends on
`LD_LIBRARY_PATH` or `DYLD_*` (which macOS strips from child processes), and
the Go code and the library cannot drift apart in version.

The cost is cgo. `CGO_ENABLED=0` goes, the Dockerfile gains a Rust stage, and
`make gate` needs `cargo`. If run-time loading is still wanted, `atc-ffi` can
also emit a `cdylib` with a build flag. Go would then register its callbacks as
function pointers at start-up rather than as linked symbols, which the macOS
failure above requires. With `purego`, that version could even keep
`CGO_ENABLED=0`. The ABI below is designed so both options stay open.

### 3. Three kinds of package, three ways to move them

A package can be replaced behind its own Go signatures only when two things
hold: its callers make a few coarse calls per pilot turn, and it starts no
goroutines of its own. About three-fifths of the code meets both conditions
(78,000 of 128,000 lines). The rest is one of the following:

- **Vocabulary.** `atc/contract` is imported by nearly every package. Go code
  needs Go types, so while any Go package uses `contract.Input`, the Go
  declaration of `contract.Input` must exist. These packages are **mirrored**,
  not replaced. A Rust crate holds the same types and mechanics, golden tests
  prove the two agree, and the Go copy is deleted when its last Go importer is.
- **Services.** These are packages that run goroutines, hold Redis consumer
  groups or own sockets. Putting their bodies behind a C call would mean a
  tokio runtime inside the Go process calling back into Go for every port, and
  nothing would be gained until the end. These packages already talk to each
  other through Redis, and the design keeps those contracts the same whether
  components share a process or not. A service therefore moves as a **Rust
  component inside the Go process**. The Go console starts it through the
  library, it runs on Rust's own runtime, and it reaches the rest of the
  console only through Redis. When Go is gone, it stays where it is, because
  the Rust console is one process just as the Go console is today.
- **The console.** `cmd/console`, the gateway and the web surface own the
  listener. They move last, as asked, and replace the Go binary.

### 4. The boundary carries the JSON Redis already holds

Every type that crosses already has `json` tags: 421 in `atc/contract` across
167 types, with one file of custom marshalers (`slots.go`). That JSON is already
the contract, because it is what Redis stores and what an older console still
running during a rollout reads. The boundary uses that encoding and adds no
second schema language.

Byte identity matters where bytes are hashed. `internal/llm` fingerprints the
encoded request. `atc/runtime` fingerprints menus and guidance. A readback
item's key is an instruction's fingerprint, and `atc/contract`'s phrasebook
chooses by FNV-32a of a transmission ID. So the Rust side writes JSON through
one formatter that reproduces Go's output exactly: integral floats without
`.0`, `<`, `>`, `&`, U+2028 and U+2029 escaped, map keys sorted, `time.Time` as
RFC 3339 with nanoseconds, trailing zeros trimmed and the offset kept, and
`omitempty` by Go's zero values. Go's own output is the test.

## Which package is which

Line counts are non-test source.

| Kind | Package | Lines | How it moves | Phase |
|---|---|---:|---|---|
| Replaced | `airline`, `aircraft` | 226 | the pilot; tables read from the same embedded files | 1 |
| Mirrored | `atc/contract` | 7,351 | types generated from Go; mechanics ported; Go copy deleted at the end | 2 |
| Replaced | `atc/readback` | 1,507 | shim; the model reached through a port callback | 3 |
| Replaced | `atc/answer` | 2,231 | shim; `Desk` methods called by value | 3 |
| Replaced | `atc/oceanic` … `atc/center` | 59,747 | one role per step, behind `contract.Module` | 4 |
| Replaced | `navdata` (parse and build) | ~7,000 | `Builder` and the parsers; `Store` as a port | 5 |
| Replaced | `motion`, `weather` (decode), `runwayinuse`, `timetable`, `flightplan` (parse), `transcription` (prompt), `atis` | ~7,000 | coarse functions behind shims | 5 |
| Mirrored | `event`, `turn`, `wire`, `frequency` | 2,081 | types and encoders the Rust components need | 6 |
| Component | `surveillance`, `conversation`, `recording`, `guidance`, `traffic`, `activation`, `transmission`, `routing`, `flight`, `llm`, `atc/runtime`, `panel`, `fleet`, `aipilot`, `dashboard`, navdata's dataset (~800), and `redis` store by store with each | ~29,000 | Rust component inside the Go process, Redis the only link | 6 |
| Console | `cmd/console`, `gateway`, `web/*`, `logging`, `pipeline`, `atc/roles`, `flightreplay`, `scenario`, `exploration`, `redistest` | ~11,900 | a Rust `console` binary replaces the Go one | 7 |

Phase 5 does not depend on Phase 4 and runs beside it: it is the queue the
local models work through while Claude reviews controllers.

## The boundary

### One small C ABI, written once

The ABI is fixed. A new package adds a registry entry, never a new C symbol, so
the `unsafe` code is written and reviewed once and no generated file ever holds
any.

```c
typedef struct { uint8_t *ptr; size_t len; size_t cap; } AtcBuf;

uint32_t atc_abi_version(void);
AtcBuf   atc_buf_alloc(size_t len);          /* every crossing buffer is Rust's */
void     atc_buf_free(AtcBuf buf);

/* a stateless function, by registered name: JSON in, JSON out */
int32_t  atc_call(const uint8_t *name, size_t name_len,
                  const uint8_t *req, size_t req_len, AtcBuf *out);

/* an object holding Go ports: a controller module, a navdata builder */
int32_t  atc_object_new(const uint8_t *kind, size_t kind_len,
                        const uint8_t *config, size_t config_len,
                        uintptr_t go_ports, uint64_t *handle, AtcBuf *err);
int32_t  atc_object_invoke(uint64_t handle, const uint8_t *method, size_t method_len,
                           uintptr_t go_ctx, const uint8_t *req, size_t req_len,
                           AtcBuf *out);
void     atc_object_drop(uint64_t handle);

/* Phase 6: the Rust components, under Rust's own supervisor */
int32_t  atc_components_run(const uint8_t *config, size_t config_len,
                            uint64_t stop, AtcBuf *err);  /* blocks until stopped */
void     atc_stop(uint64_t stop);
void     atc_clock_advance(uint64_t clock, int64_t unix_nanos);  /* a replay's clock */
int32_t  atc_logs_next(int64_t wait_ms, AtcBuf *out);           /* Go drains Rust's logs */

/* implemented in Go, exported with //export */
int32_t  atcGoPort(uintptr_t go_ports, uintptr_t go_ctx,
                   const uint8_t *port, size_t port_len,
                   const uint8_t *req, size_t req_len, AtcBuf *out);
void     atcGoRelease(uintptr_t go_handle);
```

Return codes are `0` (ok), `1` (an error, `out` holding
`{"kind":…,"message":…}`) and `2` (a caught panic). The rules on each side:

- Every buffer that crosses is allocated and freed by Rust, so there is one
  allocator. Go copies out and calls `atc_buf_free`.
- A Go buffer passed in is borrowed for the duration of the call only, which
  is cgo's pointer rule.
- Rust objects live in a registry keyed by `u64`, never behind raw pointers. A
  stale handle is an error, not undefined behavior. Every registered object is
  `Send + Sync`, because many goroutines call one module.
- Go values reach Rust as `runtime/cgo.Handle`s. A module's ports are released
  by `atcGoRelease` when its Rust object drops. A call's context handle lives
  for that call only.
- Rust calls Go only on the thread Go called in on. Phase 6 components never
  call Go at all.
- `catch_unwind` wraps every exported function, and the release profile
  unwinds. A panic costs one activation an error, which the runtime already
  handles. It never costs the process, which is every pilot.
- `atc_abi_version` is checked at start-up, and a mismatch refuses to start.
- `cbindgen` writes the header, which is committed. The gate fails if the
  header is stale.

On the Go side, cgo lives in one package and nowhere else. Its proposed name is
`internal/rust`. Every shim calls it in typed Go:

```go
func Call[Req, Resp any](name string, req Req) (Resp, error)
func NewObject(kind string, config any, ports Ports) (*Object, error)
func (o *Object) Invoke(ctx context.Context, method string, req, resp any) error
```

### Ports are callbacks until their owner moves

A controller is handed 7 (Oceanic) to 22 (Center) ports. They are one- to
three-method interfaces in `atc/contract`, 34 methods across 26 ports. In Rust
each port is an async trait in `atc-contract` with the same methods. The FFI
layer implements each trait once, as a call through `atcGoPort` that takes the
port's name and the arguments as JSON. Go dispatches that call to the interface
value it was given at `New`. When a port's owner later moves (the Redis stores,
`routing`, `navdata`'s dataset, `llm`), the Rust controller is given the native
Rust implementation instead, and the callback for that port is never made again.

Four details have to cross with the call:

- **The context.** The call carries a `Cx<'a>` holding the Go context's
  handle, its deadline, and the one context value the runtime sets for
  controllers: `contract.ForSimulated`. The `'a` lifetime ties `Cx` to the
  call, so the compiler refuses any code that keeps it. Center's
  `clearedArrivalKey` context value becomes a field of its own per-call state.
- **Errors.** Go sentinels map to Rust enum variants and back, so `errors.Is`
  still answers. `contract.ErrModelAbsent` is the only sentinel
  `atc/contract`, `atc/readback` and `atc/answer` declare.
- **Cancellation.** A cancelled Go context makes the Go port return its
  error, Rust returns that error, and `Handle` fails exactly as it fails now.
  Rust never watches the context itself.
- **Waiting on the model.** A goroutine inside a cgo callback is locked to its
  OS thread. A decision waiting 45 seconds on the model therefore holds a
  thread rather than parking a goroutine. The number of such decisions is
  bounded by what a worker may claim, and `make test-load` measures it on the
  first role's port branch.

One port needs a cache. `Surfaces` returns an airport's whole taxi diagram,
and Ground asks for it on every activation. Encoded as JSON at a large field,
that diagram may be hundreds of kilobytes. A diagram does not change within a
dataset, so the Rust adapter caches it by airport and dataset id. Phase 0
measures the payload at KJFK and CYYZ before anything depends on the number.

### The Go body goes when the Rust body merges

A package's Go body and its Rust body exist side by side only on the port
branch. The branch runs the two against each other (see
[Moving one package](#moving-one-package)) and then deletes the Go body in its
last commit. What merges is the shim and the Rust body. A rollback is a revert
and a redeploy. That means everything that proves the port has to pass before
the merge, and the pull request records the evidence.

The trial packages, `airline` and `aircraft`, are the one exception. They
merge with both bodies and a switch, `-rust` / `ZOAL_ATC_RUST`, which lets
their `New` choose between the two without changing a signature. Without the
build tag `rust`, `internal/rust` compiles to a stub that reports "not built",
the switch refuses to turn on, and `CGO_ENABLED=0` builds keep working.
Production therefore stays pure Go until the trial passes. Then cgo goes to
production, the trial packages lose their Go bodies, and the switch and the
build tag are removed.

While a port branch is open, `main` keeps changing the Go files it ports. The
drift ledger (Phase 0) lists every ported file whose Go source changed after
it was ported, so the branch re-ports those files before it merges. Once the
Go body is deleted, there is nothing left to drift.

## The Rust workspace

```text
Cargo.toml                 workspace: edition 2024, resolver 3, [workspace.lints]
rust-toolchain.toml        pinned stable; MSRV is the pin
deny.toml                  cargo-deny: licences, advisories, duplicate versions
crates/
  gocompat/                Go's JSON, float text and time, exactly
  ffi/                     atc-ffi: the C ABI; the only crate with `unsafe`
  contract/                atc-contract: generated types + ported mechanics + port traits
  readback/ answer/        atc-readback, atc-answer
  delivery/ … center/      one crate per role
  navdata/ motion/ …       one crate per moved package, same name as the Go package
  architecture/            tests only: the import rules, in Rust
```

The workspace sits at the repository root, beside `go.mod`, so the final state
needs no move. Crates are named for the Go package they replace, with an `atc-`
prefix, so `docs/style.md`'s naming rules carry over unchanged.

### Best practice, made checkable

- **Lints are set at workspace level and enforced by the gate:**
  - `unsafe_code = "forbid"` everywhere except `atc-ffi`, where
    `clippy::undocumented_unsafe_blocks` requires a `// SAFETY:` comment on
    every block;
  - `clippy::unwrap_used`, `expect_used` and `panic` denied outside tests;
  - `clippy::iter_over_hash_type`, so nothing written out depends on hash
    order;
  - `missing_docs` on public items;
  - `clippy -D warnings` and `rustfmt --check` in `make gate`.
- **Errors.** Libraries return `thiserror` enums, and `anyhow` appears only in
  binaries and tests. An error says what failed in the package's words, as the
  Go errors do.
- **Structure follows `docs/style.md`.** Traits are declared by their consumer
  and list only what it calls. Constructors return concrete types, never
  `Box<dyn …>`. Required ports are arguments, everything optional is in
  `Config: Default`, and there are no setters after `new`. Components expose
  `async fn run(self, stop) -> Result<()>`. Controllers keep
  `Module::new(deps: Dependencies)`. The logger-last rule becomes a `tracing`
  span per component, because in Rust the subscriber is ambient.
- **Async only where ports are.** Policy is plain `fn`. Only the path from
  `handle` down to a port call is `async`. At the FFI edge the future is driven
  on the calling Go thread: with `pollster` while every port is a callback,
  and with `Handle::block_on` on the library's small tokio runtime once native
  async ports exist (Phase 6). The same controller code later runs unchanged
  in the Rust console. Ports use `async-trait` until `async fn` in `dyn` traits
  is stable on the pinned toolchain.
- **Types.** Go's `(T, bool)` becomes `Option<T>` and `(T, error)` becomes
  `Result<T, E>`. A named string type (`FlightID`) becomes a newtype. A string
  enum becomes an enum with an `Other(String)` variant, so a value written by a
  newer console survives a round trip. Pointers become `Option`, and maps that
  are written out become `BTreeMap`.
- **Data has one copy.** `messages/*.txt`, `phrasebook.txt`, the airline and
  aircraft tables and `preferences.yaml` are read by `include_str!` from the
  Go package's own directory. They are not copied. The Redis Lua scripts move
  into `.lua` files that `//go:embed` and `include_str!` both read before
  Phase 6 needs them: 51 scripts in 29 files.
- **External crates are an allowlist**, held by the architecture crate's test.
  Controller crates may depend on `atc-contract`, `atc-readback`, `atc-answer`,
  `gocompat`, `serde`, `thiserror` and `regex`, and nothing else. `regex` is
  on the list because the controllers already use `regexp`: Center and Ground
  directly, and readback, answer and the contract beneath them. Any other
  dependency is a decision, made the way CLAUDE.md requires for a fourth
  controller import.

### Types are generated while Go owns them

`scripts/rusttypes` is a Go program built on `go/packages`. It writes the Rust
declaration of every exported type in a package, honouring that type's `json`
tags, `omitempty`, pointers, named types and the few custom marshalers
(contract's `slots.go`, flightplan's SimBrief plan, routing's sectors). Its
output goes to `crates/<pkg>/src/generated/` and is never edited by hand.
Methods are written in ordinary `impl` blocks, in one Rust module per Go file.
The gate regenerates the types and fails on a difference, so a change to a Go
type cannot land without its Rust twin. At Phase 7, Rust becomes the source,
the generated files become ordinary code, and the generator is deleted.

### Go semantics a translation must keep

The translation rules are written once, in the qwen port template. The ones
that have already bitten other ports:

- **Floats as text.** Spoken numbers, `%v`, `strconv.FormatFloat` and JSON
  all go through `gocompat`, never through `format!("{}")`.
- **Sorts.** `sort.Slice` and `slices.SortFunc` are unstable, and Rust's
  `sort_by` is stable. The three unstable sorts in `internal/atc` get a
  tiebreak, in Go, wherever two elements can compare equal, before their
  packages are ported.
- **Integers.** Go integer overflow wraps silently, and Rust panics in debug
  builds. Hashes such as FNV use `wrapping_mul`.
- **Trigonometry.** `internal/atc` makes 69 calls to `math.Sin`, `Cos`,
  `Atan2` and the rest. Go implements these itself, and Rust calls the
  platform's libm, so the two can differ in the last bit. The differential
  harness compares floats to 1e-9 and reports a changed decision separately
  from a changed digit.
- **Strings.** Go strings are bytes, and `len` and indexing count bytes.
  Whisper text arrives through Go's JSON encoder, which has already replaced
  invalid UTF-8, so Rust's `String` is safe. `regexp` maps to the `regex`
  crate, which uses the same RE2 syntax.
- **Zero time.** `time.Time{}` is a value Go code tests with `IsZero`, and
  `omitempty` never omits it. `gocompat::Time` models it the same way.

## Moving one package

This is the recipe for every replaced package. Step 1 is its own pull request.
Steps 2 to 4 are one pull request, cut from a worktree as usual, and its last
commit deletes the Go body.

1. **Prepare, in Go (Claude).**
   - Add a tiebreak to any unstable sort with ties.
   - Move embedded data into files both languages read.
   - Add golden emitters: Go tests that write each exported function's inputs
     and outputs, and each type's JSON, to `testdata/rust/<pkg>/` under
     `-update`.
2. **Build the crate.**
   - *(Claude)* Generate the types. Write one Rust module per Go file, each
     with its `//! Ported from internal/<pkg>/<file>.go @ <blob sha>` header
     and every signature in place with a `todo!()` body. Write the port traits
     and the error enum, and copy the Go doc comments across. `cargo check`
     passes.
   - *(qwen)* Port the package's internal Go tests, 13% of all test lines, into
     `#[cfg(test)]` modules, and wire in the golden tests. They fail.
   - *(qwen)* Fill in the bodies: one job per module, one batch per crate.
     Each job is checked by the skill's `rust_port_check.py`, which fails
     only on errors and warnings in the job's own module and then runs that
     module's tests. A crate-wide check would hand a job a sibling's
     half-written errors. Claude runs `cargo clippy -D warnings` and the
     crate's tests after the batch.
   - *(Claude)* Review the risky modules, run everything, and fix what is
     wrong.
3. **Shim and compare (Claude).**
   - Register the crate's functions and objects in `atc-ffi`.
   - Give the Go package its shim: every exported name unchanged, and the
     package's own Go data types (a role's `State`, `UseCase`) kept, because
     they are its API. Until the last commit, the Go body stays beside the shim
     under another name, so the two can be run against each other.
   - **Conformance:** `go test ./internal/<pkg>/...` against the shim. The
     black-box Go tests (77,160 lines, 87% of the suite) cross the boundary
     unchanged and test the Rust body. They keep doing so after the merge.
   - **Differential:** the same inputs go to the Go body and the Rust body,
     and the outputs must match.
     - A pure package is run over its goldens, plus whatever real input it
       has. For the navdata build, that is the installation's own X-Plane
       folder, and the result must be the same airports and the same decoded
       chunks.
     - A controller must pass three checks:
       - `make explore` reports identical state graphs with the role in Go and
         in Rust (Delivery's exploration already runs in the gate);
       - every recording in `~/atc-flights` replays to the same outcomes;
       - `make test-model` commits the same intents.

       Running a controller in shadow in production is not an option: calling
       `Handle` twice would hold two runways and post two strips.
   - The drift ledger is empty, so every Go file changed on `main` since it
     was ported has been ported again.
4. **Delete the Go body and merge.**
   - The last commit removes the Go body, leaving the shim and the Go data
     types.
   - The pull request description records the differential results.
   - Merge after `make test` passes, as for any pull request. A rollback is a
     revert.

## Offloading to qwen

The work splits the way the qwen-offload skill expects. Claude writes the
contracts, skeletons and failing tests, qwen fills in the bodies, and Claude
verifies.

- **The spec is the Go file.** A new template,
  `.claude/skills/qwen-offload/templates/port-go-rust.md`, holds the
  translation rules above. Each job's spec names one Go source file, and its
  `--out` is the skeleton module.
- **The context is curated.** A job's context is the Go file, the skeleton,
  the generated types it uses, and a **signature digest** of the crate: every
  `fn` signature in the crate, extracted from the skeletons by a script, so a
  module knows its siblings without reading them. The hosts run with
  `num_ctx` 32,768, so a job's input stays under about 18,000 tokens and leaves
  room for about a thousand lines of output.
- **Large files are split.** 80 of the 598 Go source files run past 400 lines,
  among them `delivery/state.go` (1,007) and `ground/route.go` (938). Each
  becomes a directory module whose submodules are filled as separate jobs.
  Rust allows `impl` blocks for one type across several files, so splitting
  costs nothing.
- **Batches run in parallel.** Skeletons fix every signature before any body
  is written, so all the modules of one crate are independent and go into one
  batch across the three slots.
- **The scale.** About 700 jobs for the source and about 120 for the internal
  tests. Claude's review, not generation, sets the pace.
- **What stays Claude's:**
  - `atc-ffi`, `internal/rust`, `gocompat` and the type generator;
  - the port traits and `Cx`;
  - the drift ledger and the differential harness;
  - everything with leases, streams, consumer groups or sockets: `event`,
    `redis`, `atc/runtime`, `activation`, `routing`, `gateway`;
  - review of every controller's `judge.rs` and the prompt goldens.

  These are the parts CLAUDE.md already reserves.

## Phases

**Phase 0: foundations.** About six pull requests. Claude does the work, and
pilots see no change.

- Deliverables:
  - the workspace, lints, `deny.toml` and the pinned toolchain;
  - `gocompat`, checked against Go-written goldens;
  - `atc-ffi` with `internal/rust`, behind the `rust` tag, with benchmarks
    reproducing the spike;
  - the `Surfaces` payload measured at KJFK and CYYZ;
  - `scripts/rusttypes` and its check in the gate;
  - the drift ledger (`scripts/portdrift`), which lists each ported Go file
    that changed on `main` after it was ported; a port branch merges only when
    the list is empty;
  - the qwen port template and the signature-digest script;
  - the architecture crate.
- `make gate` gains `cargo fmt --check`, `cargo clippy`, `cargo test` and
  `cargo deny`, plus `go test -tags rust` until the trial ends and the tag goes.
- Exit: both builds pass the full suite, and the production Dockerfile is
  unchanged.

**Phase 1: the trial.** `airline`, then `aircraft`. These two packages are
small, have no ports, and read embedded tables. They prove the shim,
conformance, the Docker stage and the rollout. They are the only packages that
merge with their Go body and the switch still in place (see
[The Go body goes when the Rust body merges](#the-go-body-goes-when-the-rust-body-merges)).

- They run under the switch in `make dev` until they have been the default
  there without a rollback.
- Exit, in one pull request:
  - the Dockerfile gains a Rust build stage and builds with `CGO_ENABLED=1`,
    which is when cgo reaches production;
  - the trial packages' Go bodies are deleted;
  - the switch and the `rust` build tag are removed.

  From then on, every package deletes its Go body when its port merges.

**Phase 2: the contract mirror.** All 167 types are generated. The mechanics
are ported by qwen, one job per Go file: `RadioCallsign`, `SpokenDigits`,
`FrequencyHz.Spoken`, `Phrasebook`, `Recorder`, `HandoffDesk`, `Point`,
`LandingFields` and the rest. Each is checked against goldens written by Go.
The Go package does not change.

**Phase 3: the shared questions.** `atc/readback`, then `atc/answer`, replaced
behind shims. This is the first live use of a port callback (`LanguageModel`)
and of prompt goldens, which require the prompts to be byte-identical so that
fingerprints and measured behavior both survive. Their `make test-model`
corpora run through the shim. From this phase on, Go controllers and Rust
controllers ask the same implementation.

**Phase 4: the controllers, one role per step.** The order is Oceanic (2,728
lines, the fewest ports), Delivery (its exploration is in the gate, so it has
the strongest differential check), Departure, Tower, Ground, Approach, and
Center (open tier, tools and landline).

- Each role's `State` types are generated from its Go `State`, so state
  written by a Go console reads in a Rust one and back during a rollout.
- `make fsm` reads controllers from Go source (`scripts/fsmmap`). It learns to
  read Rust, with `syn`, on the first role's port branch, because that branch
  deletes the Go source it reads.
- `style_test.go` and `contract/architecture_test.go` hand over to the
  architecture crate for the code they no longer see.

**Phase 5: libraries with I/O at their edges.** This phase runs beside
Phase 4:

- `navdata`'s parsers and `Builder`, with `Store` as a port and chunks in the
  shape `DecodeChunk` reads. They are compared against the Go build on the
  installation's own X-Plane folder before the merge. `dataset_id` hashes the
  sources, so the chunk bytes need not match: the decoded chunks must.
- `motion`, weather decoding, `runwayinuse`, `timetable` (`rusqlite`),
  OFP parsing, `transcription.Prompt` and `atis`.
- The dataset's query side stays in Go until `routing` moves.

**Phase 6: services become Rust components inside the Go process.** They stay
in that process when the Go code around them goes.

- The first step builds the Rust half of the process, which the Rust console
  later keeps unchanged:
  - one small tokio runtime, two to four workers, sized against `GOMAXPROCS`;
  - a Rust supervisor with the same capped-backoff restart policy as
    `cmd/console`'s;
  - the console's configuration, received as JSON from Go;
  - the clock: the wall clock live, and in a replay an atomic that
    `atc_clock_advance` moves forward exactly as `flightreplay`'s clock moves;
  - logging through `tracing`.
- Further prerequisites:
  - Rust `event` (envelopes, `Subscription`, `Pace`);
  - the `redis` stores, ported one by one with the component that owns each,
    reading the shared `.lua` files;
  - a Redis client (`redis-rs` with `ConnectionManager` is the default
    choice).
- Go's supervisor runs one entry, `rust`, which calls `atc_components_run` with
  the list of components that have moved. The Rust supervisor runs those
  components, restarts a component whose task panicked, and on stop hands each
  component's pending work back to its group, as the Go components do. The
  `tracing` records come back through `atc_logs_next` to a goroutine that
  writes them with Go's `slog`, so the process still has one log file. Nothing
  in Rust calls Go.
- A component's port pull request removes its Go worker and its `start…` in
  `cmd/console`, and adds its name to the Rust list. Go code that reads the
  component's Redis keys keeps its Go reading code, mirrored, until that code
  moves too.
- The order runs from fewest in-process consumers to most:
  1. `surveillance`, `conversation`, `recording`, `guidance`, `traffic`;
  2. the weather service reader and the transcription pusher;
  3. `activation`, `transmission`;
  4. `routing` with its `Directory` and `Staffing`, the navdata dataset,
     `flight`;
  5. `llm`, whose cache keys must match byte for byte;
  6. `atc/runtime`, after which controllers run on the Rust runtime with
     native ports and their Go shims leave production;
  7. `panel`, `fleet`, `aipilot`, and the dashboard read model.
- Verification:
  - **Go tests.** A Go test that gives a worker a Go fake cannot drive a Rust
    component, which never calls Go. Those tests are ported to Rust in the
    component's port pull request, against the tests' own Redis. The
    end-to-end pipeline test (a pilot keys up and hears the reply) stays in Go
    and crosses every moved component.
  - **A mixed pair** (`make run-pair`) runs `main`'s console beside the port
    branch's. The two share the component's consumer group, one in Go and one
    in Rust, exactly as they will during the rollout that ships it.

**Phase 7: the console.** A Rust `console` binary built on `clap`, `axum` and
`tokio`. Its `main` wraps the supervisor, runtime, clock and configuration
that have run inside the Go process since Phase 6, so what is new at the
cutover is the shell around them:

- the same flag names and environment variables;
- the same route table;
- the gateway re-tested against the client's exact handshake bytes;
- the dashboard serving the same embedded assets;
- stdout at INFO and a rotating JSONL file at DEBUG, the `tracing` output
  that until now went through Go's `slog`;
- `scenario`, `exploration` and `flightreplay` ported.

During the roll, Go and Rust consoles coexist, and the contracts already make
that safe. Then the Go code goes: the shims, `internal/rust`, `atc-ffi`, the
log and clock crossings, and the generator. The Rust console is one process,
as the Go console is today, and every component stays in it. The black-box Go
tests are ported to Rust integration tests. That is a qwen-shaped job of about
77,000 lines, and it can begin per package as soon as the package's Go body is
deleted. CLAUDE.md and `docs/style.md` are rewritten for Rust.

## Risks and what they cost

- **A moving target.** Eight pull requests landed between 7 and 9 December, four
  of them in controllers. A role keeps changing in Go while its port branch is
  open. The drift ledger lists every Go file changed since it was ported, and
  the branch cannot merge until it has ported those files again. Keeping port
  branches short keeps that list short.
- **No rollback by flag.** Once the trial is over, a port merges without its
  Go body. A port that misbehaves in flight is reverted and redeployed. That is
  why the differential checks are a merge condition rather than a follow-up.
- **A Rust abort takes down the whole process**, including the pilots'
  sockets, which the gateway holds until Phase 7. This is the cost accepted in
  decision 3. A caught panic costs one activation or one component restart,
  but some failures cannot be caught:
  - running out of memory, which Rust handles by aborting;
  - a stack overflow;
  - a crash in a dependency written in C (SQLite through `rusqlite`, zstd).

  The mitigations:
  - `clippy::exit` and a ban on `abort` in library code;
  - a short, vetted list of C dependencies;
  - every cache and queue bounded, as the stream caps already are;
  - `make test-load` run on each service's port branch.
- **Two copies of the vocabulary** exist from Phase 2 to Phase 7. The
  generator and the goldens keep them identical, and every contract change pays
  for regeneration.
- **cgo becomes required** when the trial ends. The consequences are a Rust
  stage in the Docker build, `cargo` for `make gate`, and cross-compilation
  needing a C toolchain. The race detector is unaffected, and it does not see
  Rust's memory, which Rust's own rules protect.
- **Memory outside Go's view.** `GOMEMLIMIT` does not count Rust's heap, so
  the container limit is what bounds the two together.
- **Profiling sees half the process.** Go's `pprof` does not see Rust frames.
  The Rust half is profiled with a native sampler (`samply`, `perf`).
- **Exploration through the boundary** pays JSON on every step. It is measured
  when Delivery moves; if `make explore-whole` slows badly, porting `scenario`
  moves earlier.
- **Two schedulers in one process** in Phase 6: Go's and a small tokio
  runtime. Sizing tokio small avoids oversubscribing the CPU.

## Decisions

Decided by the user on 10 December 2026:

1. **One static library**, not a dll/so/dylib per package. `atc-ffi` is a
   `staticlib` linked by cgo. It can still emit a `cdylib` later, at the cost
   of registering Go's callbacks as a function-pointer table.
2. **cgo reaches production after the two-package trial**, once `airline` and
   `aircraft` have been the default in `make dev` without a rollback.
3. **Services run as Rust components inside the Go process**, started through
   the library and linked to the rest only through Redis. When Go is removed
   they stay in the same process: the Rust console is one process, as the Go
   console is. Two alternatives were weighed and not taken:
   - a Rust child process that the Go console supervises;
   - a separate Rust service.

   Either would have contained a Rust abort and built the Rust console's shell
   earlier. In-process keeps the deployment unchanged and needs no channel
   between processes. Building the Rust supervisor, runtime, clock and
   configuration first in Phase 6 recovers most of the early start.
4. **The Go body is deleted when its Rust body merges.** The exception is the
   two trial packages, which keep theirs behind a switch until the trial ends.
   Everything that proves a port runs on its branch before the merge, and a
   rollback is a revert.
5. **Names.** `internal/rust` is the one cgo package, and the crates are
   `atc-<package>` under `crates/` at the repository root. `internal/rust`,
   `atc-ffi` and every shim are removed in Phase 7, when no Go code is left to
   call Rust.
