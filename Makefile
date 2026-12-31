SHELL := /bin/bash

BIN_DIR ?= bin
# Loopback by default. The dashboard shows every transcript, position and
# clearance the facility can see and has no credential unless DASHBOARD_TOKEN is
# set (run, run-pair and dev all read it); serving a network without one leaves
# it open.
ADDR    ?= 127.0.0.1:8765
PREFIX  ?= atc
REDIS   ?= 127.0.0.1:6379
# What controller language judgement asks: ollama, or the codex or copilot CLI
# installed and logged in on this machine. A CLI with no LLM_MODEL uses its own
# default, and runs only where it is logged in: make run, not make dev.
LLM_PROVIDER ?= ollama
LLM_URL ?= http://192.168.68.54:11434
ifeq ($(LLM_PROVIDER),ollama)
LLM_MODEL ?= qwen4:35b-a3b-q4_K_M
endif
LLM_ENV = ZOAL_ATC_LLM_PROVIDER=$(LLM_PROVIDER) ZOAL_ATC_LLM_URL=$(LLM_URL) ZOAL_ATC_LLM_MODEL=$(LLM_MODEL)
LLM_FLAGS = -llm-provider $(LLM_PROVIDER) -llm-url $(LLM_URL) -llm-model "$(LLM_MODEL)"
# The X-Plane installation the navdata dataset is built from.
XPLANE  ?= $(HOME)/X-Plane 12
# Its global scenery, whose elevation is the ground radar positions keep
# aircraft above. The link is followed here because a container cannot follow
# it. Empty where there is none: the console uses navdata's grid minimum.
SCENERY ?= $(shell cd "$(XPLANE)/Global Scenery/X-Plane 12 Global Scenery" 2>/dev/null && pwd -P)
# What has been read from it, 60 KB a degree square, kept across runs.
TERRAIN ?= $(HOME)/.cache/zoal-atc/terrain
# Development runs a real fleet behind the same loopback origin used by the
# Cloudflare Tunnel. Empty leaves the dashboard open, with no basic auth;
# set it to require one.
DASHBOARD_TOKEN ?= 
# Every flight session is recorded here, one directory per "new flight", ready
# for the replay (ZOAL_ATC_REPLAY_FLIGHT=<one of them>). RECORDINGS= turns it off.
RECORDINGS ?= $(HOME)/atc-flights
# The recorded days of airline traffic the console flies, which `make timetable`
# makes from adsb.lol. One already exported by the
# research repository is used where it is. Missing means no traffic.
TIMETABLE ?= $(or $(wildcard $(HOME)/git/flight-data-research/data/timetable.sqlite),$(HOME)/.cache/zoal-atc/timetable/timetable.sqlite)
# How many of the newest days `make timetable` records: 7 is a whole week, some
# 3.5 GB of download each. Days it already has are left.
DAYS ?= 1

GO      ?= go
FLIGHTS ?= 20
GOFILES := $(shell find . -name '*.go' -not -path './.git/*' -not -path './.claude/*')

FRONTEND := internal/web/view/frontend

.DEFAULT_GOAL := help

.PHONY: help
help: ## List targets
	@grep -hE '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

.PHONY: redis
redis: ## Start the Redis every console shares
	docker compose up -d redis
	@until docker compose exec -T redis redis-cli ping >/dev/null 2>&1; do sleep 0.3; done
	@echo "redis ready on $(REDIS)"

.PHONY: build
build: ## Build the console into bin/
	$(GO) build -o $(BIN_DIR)/console ./cmd/console

# What a person is given to run a console with no Docker, no Redis and no
# repository: the settings, the schedule its traffic flies (made first
# where there is none), the guide as Markdown and as a PDF, and a program and a start file for each system the
# plugin ships on (deploy/standalone). It is one zip for every system because
# the schedule is nearly all of it. It is the dashboard as committed, like
# `build`. The programs are not signed, and the guide says what that asks of
# the person.
DIST_DIR ?= dist
STANDALONE := $(DIST_DIR)/zoal-atc-console
STANDALONE_BUILD := CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w"

.PHONY: standalone
standalone: ## Zip a console for Mac, Windows and Linux without Docker or Redis, with its guide and flight schedule, into dist/
	@test -s "$(TIMETABLE)" || $(MAKE) timetable
	rm -rf "$(STANDALONE)" "$(STANDALONE).zip"
	mkdir -p "$(STANDALONE)/programs"
	GOOS=darwin GOARCH=arm64 $(STANDALONE_BUILD) -o "$(STANDALONE)/programs/console-mac" ./cmd/console
	GOOS=windows GOARCH=amd64 $(STANDALONE_BUILD) -o "$(STANDALONE)/programs/console-windows.exe" ./cmd/console
	GOOS=linux GOARCH=amd64 $(STANDALONE_BUILD) -o "$(STANDALONE)/programs/console-linux" ./cmd/console
	cp deploy/standalone/start-* deploy/standalone/config.yaml deploy/standalone/INSTALL.md "$(STANDALONE)/"
	cp "$(TIMETABLE)" "$(STANDALONE)/timetable.sqlite"
	scripts/markdown-pdf.sh deploy/standalone/INSTALL.md deploy/standalone/install.css "$(STANDALONE)/INSTALL.pdf"
	cd "$(DIST_DIR)" && zip -qrX zoal-atc-console.zip zoal-atc-console
	@ls -lh "$(STANDALONE).zip"

# Redis is not optional in tests: consumer groups, acknowledgement, reclaim,
# compare-and-set state and outbox recovery are core behavior. TESTFLAGS is for
# more `go test` flags, here and in `race`: CI measures the gate's coverage
# with it.
TESTFLAGS ?=
.PHONY: test
test: redis-test ## Run the tests (against their own Redis)
	REDIS_ADDR=$(TEST_REDIS) $(GO) test $(TESTFLAGS) ./...

# -count=1 because Go caches a passing test and cannot see the plugin's source
# change: without it this passed, from the cache, against a path that did not
# exist.
.PHONY: test-plugin
test-plugin: ## Check the wire encoder against the aircraft plugin's own JSON parser
	$(GO) test -tags plugin -count=1 ./internal/wire/...

# The channel join against the simulator's own two files rather than against a
# fixture: atc.dat's Toronto Centre block and every airport apt.dat publishes
# inside it. Out of the gate because it needs an X-Plane installation, which is
# the same reason test-plugin is out of it.
.PHONY: test-xplane
test-xplane: ## Check what the console reads out of a real X-Plane installation
	ZOAL_ATC_XPLANE="$(XPLANE)" $(GO) test -tags xplane -count=1 -v ./internal/navdata/... ./internal/terrain/... ./internal/atc/approach/...

# Deliberately not part of gate. The gate is hermetic and has to run on a
# machine with no model; this needs one, takes minutes, and its answer can
# change when nothing in this repository did. Each listed role owns its corpus,
# production prompt, parser and confidence gate. `routing` is in the list and is
# not a role: it owns the one question asked about a facility rather than about
# a pilot — which of a field's several positions for a role works an aircraft
# where it is — and the whole design rests on the model being able to read
# "Ground South" against an aeroplane south of the field.
.PHONY: test-model
test-model: ## Put what pilots actually say to the model that will hear it
	$(LLM_ENV) \
		$(GO) test -tags model -count=1 -v -timeout 3600s \
		./internal/atc/readback/... ./internal/atc/answer/... \
		./internal/atc/delivery/... ./internal/atc/ground/... \
		./internal/atc/tower/... \
		./internal/atc/departure/... \
		./internal/atc/approach/... \
		./internal/atc/center/... \
		./internal/atc/oceanic/... \
		./internal/routing/...

# measure-traffic is how often a cockpit needs to be sent other aircraft
# (#1128): the AI motion model's truth and every recorded real flight, fed to
# the plugin's own TrackSmoother at several rates and clocks by the plugin's
# traffic_measure tool, and the error and judder of what it draws per phase.
# A measurement, not a check; docs/architecture/traffic.md has the numbers.
MEASURE_DIR ?= $(CURDIR)/.measure-traffic
ZOAL_ATC_PLUGIN ?= $(HOME)/git/zoal-atc
.PHONY: measure-traffic
measure-traffic: ## How often a cockpit needs other aircraft, measured through the plugin's smoother
	rm -rf "$(MEASURE_DIR)" && mkdir -p "$(MEASURE_DIR)/truth"
	ZOAL_ATC_MEASURE_TRAFFIC="$(MEASURE_DIR)/truth" $(GO) test -count=1 -run TestMeasureTrafficTruth ./internal/aipilot/motion/
	python3 -I scripts/traffic-truth-from-recordings.py "$(RECORDINGS)" "$(MEASURE_DIR)/truth"
	cmake -S "$(ZOAL_ATC_PLUGIN)" -B "$(MEASURE_DIR)/build" -DCMAKE_BUILD_TYPE=Release -DZOAL_ATC_BUILD_TESTS=ON >/dev/null
	cmake --build "$(MEASURE_DIR)/build" --target traffic_measure --parallel >/dev/null
	"$(MEASURE_DIR)/build/traffic_measure" "$(MEASURE_DIR)/truth" | tee "$(MEASURE_DIR)/results.md"

# compare-models asks twenty prompts this console really sent — from the DEBUG
# log of live flights, each labelled with the answer it should have had — of
# every model in MODELS, through production's own transport and per-task
# decoding, and prints accuracy and latency side by side. A measurement, not a
# gate. REPEAT=n asks each prompt n times; CASES=readback,sector narrows by
# name; OUT=file.json is where every answer is kept. MODELS=codex/gpt-6-luna,copilot
# asks the CLIs: a model behind one is <cli>/<model>, and the bare name its
# default. The default is LLM_MODEL, beside Ollama's where that is a CLI's.
MODELS ?= $(if $(filter ollama,$(LLM_PROVIDER)),$(LLM_MODEL),$(LLM_PROVIDER)$(if $(LLM_MODEL),/$(LLM_MODEL))$(COMMA)qwen4:35b-a3b-q4_K_M)
COMMA := ,
OUT ?= out.json
REPEAT ?= 1
.PHONY: compare-models
compare-models: ## Accuracy and speed of several models on real prompts (MODELS=a,b,c)
	ZOAL_ATC_LLM_URL=$(LLM_URL) COMPARE_MODELS="$(MODELS)" COMPARE_REPEAT=$(REPEAT) \
		COMPARE_CASES="$(CASES)" COMPARE_OUT="$(abspath $(OUT))" \
		$(GO) test -tags compare -count=1 -v -timeout 7200s \
		-run '^TestCompareModels$$' ./internal/llm/

.PHONY: replay
replay: ## Fly a recorded flight through a whole console again (FLIGHT=<dir>, default the latest)
	ZOAL_ATC_REPLAY_FLIGHT="$(or $(FLIGHT),$(shell ls -td "$(RECORDINGS)"/*/ 2>/dev/null | head -1))" \
	$(LLM_ENV) ZOAL_ATC_XPLANE="$(XPLANE)" \
	$(GO) test -tags flight -count=1 -run TestFlyTheCapturedFlightAgain -timeout 4h -v ./test/flightreplay/

.PHONY: catalog-candidates
catalog-candidates: ## What the open tier had to look up, grouped by tool: the catalogue's work list (RECORDINGS=<dir>)
	ZOAL_ATC_RECORDINGS="$(RECORDINGS)" $(GO) test -tags catalog -count=1 -run '^TestCatalogCandidates$$' -v ./internal/recording/

.PHONY: fsm
fsm: ## Read every controller's state machine out of its source into docs/controller-fsm (open index.html)
	$(GO) run ./scripts/fsmmap -commit "$$(git rev-parse --short HEAD)" -out docs/controller-fsm/data.js

# Where a search keeps its states. A whole flight writes tens of gigabytes, so
# point this at a disk with room; empty is the system's temporary directory.
EXPLORE_DIR ?=

.PHONY: explore
explore: ## Every state a flight can reach by button, and the dead ends among them (docs/architecture/exploration.md)
	ZOAL_ATC_EXPLORE_DIR="$(EXPLORE_DIR)" $(GO) test -tags explore -count=1 -v -timeout 7200s -run 'HasNoDeadEnds|LeavesNothingWaiting' ./test/exploration/ ./internal/atc/...

.PHONY: explore-whole
explore-whole: ## Each flight as one search from first call to last, not leg by leg (hours; set EXPLORE_DIR)
	ZOAL_ATC_EXPLORE_DIR="$(EXPLORE_DIR)" ZOAL_ATC_EXPLORE_WHOLE=1 ZOAL_ATC_EXPLORE_PROGRESS=1 \
		$(GO) test -tags explore -count=1 -v -timeout 2400m -run 'TestConsoleWhole' ./test/exploration/

.PHONY: test-load
test-load: redis-test ## Put a bank of aircraft on one frequency and time the answers
	REDIS_ADDR=$(TEST_REDIS) ZOAL_ATC_LOAD_FLIGHTS=$(FLIGHTS) $(GO) test -tags load -count=1 -run BankOfArrivals -v -timeout 600s ./internal/transmission/

.PHONY: race
race: redis-test ## Run the tests under the race detector
	REDIS_ADDR=$(TEST_REDIS) $(GO) test -race -timeout 900s $(TESTFLAGS) ./...

# The tests' own Redis: a throwaway container on another port, never the one the
# live console shares. On 17 November the gate ran against the console's Redis
# while it was full, failed on out-of-memory, and every test run had been adding
# its load to the store pilots were flying on. No persistence, its own memory
# ceiling, and nothing in it outlives a test.
TEST_REDIS ?= 127.0.0.1:6380
TEST_REDIS_CONTAINER ?= zoal-atc-redis-test

.PHONY: redis-test
redis-test: ## Start the Redis the tests use, apart from the console's
	@docker inspect $(TEST_REDIS_CONTAINER) >/dev/null 2>&1 || \
		docker run -d --name $(TEST_REDIS_CONTAINER) -p $(TEST_REDIS):6379 redis:7-alpine \
			redis-server --save "" --appendonly no --maxmemory 1gb --maxmemory-policy noeviction >/dev/null
	@docker start $(TEST_REDIS_CONTAINER) >/dev/null
	@until docker exec $(TEST_REDIS_CONTAINER) redis-cli ping >/dev/null 2>&1; do sleep 0.3; done

# The flags every console run on this machine shares, in one place so `run` and
# `run-pair` cannot drift into being two different consoles. The dashboard's
# password goes in the environment, where a process listing does not show it.
CONSOLE_FLAGS := -prefix $(PREFIX) -redis $(REDIS) $(LLM_FLAGS) -xplane "$(XPLANE)" -scenery "$(SCENERY)" -terrain-cache "$(TERRAIN)" -recordings "$(RECORDINGS)" -timetable "$(TIMETABLE)"
CONSOLE_ENV := $(if $(DASHBOARD_TOKEN),ZOAL_ATC_DASHBOARD_TOKEN="$(DASHBOARD_TOKEN)")

# The dashboard is a React app bundled into internal/web/view/static, which Go
# embeds into the binary. The bundle is committed so `make build` needs no Node
# toolchain, which means a stale bundle is silently embedded after a frontend
# change. This is what refreshes it.
.PHONY: dashboard
dashboard: $(FRONTEND)/node_modules ## Bundle the dashboard React app into the embedded assets
	cd $(FRONTEND) && npm run build

$(FRONTEND)/node_modules: $(FRONTEND)/package-lock.json
	cd $(FRONTEND) && npm ci
	@touch $@

.PHONY: timetable
timetable: ## Record the newest days of real airline traffic into the console's timetable, routed against XPLANE's navdata (DAYS=7 for a week)
	mkdir -p "$(dir $(TIMETABLE))"
	$(GO) run ./cmd/timetable -days $(DAYS) -xplane "$(XPLANE)" -out "$(TIMETABLE)"

.PHONY: run
run: build ## Run every component, embedded dashboard as committed
	$(CONSOLE_ENV) $(BIN_DIR)/console -addr $(ADDR) $(CONSOLE_FLAGS)

# What the console service is configured from; exported for every compose call
# so the rollout builds and starts exactly what `make dev` would.
COMPOSE_ENV = \
	XPLANE_PATH="$(XPLANE)" \
	SCENERY_PATH="$(SCENERY)" \
	TERRAIN_PATH="$(TERRAIN)" \
	PREFIX="$(PREFIX)" \
	LLM_URL="$(LLM_URL)" \
	LLM_MODEL="$(LLM_MODEL)" \
	DASHBOARD_TOKEN="$(DASHBOARD_TOKEN)" \
	RECORDINGS_PATH="$(RECORDINGS)" \
	TIMETABLE_DIR="$(dir $(TIMETABLE))" \
	TIMETABLE_FILE="$(notdir $(TIMETABLE))"

# The settings of COMPOSE_ENV that collide by name with a variable of this
# Makefile, and which of them make dev was given from outside it (the
# environment or the command line). A rollout keeps those as given and reads
# the rest from this file again before every roll (compose-env), so a changed
# default reaches the consoles without restarting make dev. On 5 December a
# watcher started before the model changed was still rolling every console
# onto the old one, and a second console started by hand ran the new one.
COMPOSE_SHARED = PREFIX LLM_URL LLM_MODEL DASHBOARD_TOKEN
COMPOSE_PINNED = $(strip $(foreach v,$(COMPOSE_SHARED),$(if $(filter environment% command,$(origin $(v))),$(v))))

.PHONY: compose-env
compose-env: ## Print COMPOSE_ENV as shell exports, for scripts/rollout.sh
	@env -i $(COMPOSE_ENV) /bin/sh -c 'export -p' | grep -E '^export (XPLANE_PATH|SCENERY_PATH|TERRAIN_PATH|PREFIX|LLM_URL|LLM_MODEL|DASHBOARD_TOKEN|RECORDINGS_PATH|TIMETABLE_DIR|TIMETABLE_FILE)='

# A container has neither CLI nor the login of either, so a provider that needs
# one is refused here rather than by a console that never becomes healthy.
.PHONY: container-provider
container-provider:
	@test "$(LLM_PROVIDER)" = ollama || { \
		echo "LLM_PROVIDER=$(LLM_PROVIDER) is a CLI logged in on this machine, which a container cannot use." >&2; \
		echo "Stop the containers' consoles and use: make run LLM_PROVIDER=$(LLM_PROVIDER)" >&2; exit 2; }

# The target to use when there is an aircraft connected. The image builds both
# the console and the current dashboard bundle, then Compose runs two identical
# consoles against Redis. Neither console publishes its own port: HAProxy alone
# owns host loopback :8765 and discovers the replicas by service name, which is
# the same origin the local plugin and Cloudflare Tunnel use. Redis and HAProxy
# are started only if they are not running and never recreated, except a Redis
# from before the consoles reached it over a socket (redis-socket); the consoles are
# then watched, and a pull or an edit under cmd/, internal/ or go.mod rebuilds
# the image and replaces them one at a time (scripts/rollout.sh), so there is
# always a healthy console holding sockets. Ctrl-C stops watching and leaves
# everything running; `docker compose logs -f console` follows them.
.PHONY: dev
dev: container-provider ## Run Redis, two full consoles and the localhost:8765 load balancer, rolling the consoles on every change
	$(COMPOSE_ENV) docker compose up -d --no-recreate redis haproxy
	@$(MAKE) -s --no-print-directory redis-socket
	$(COMPOSE_ENV) ROLLOUT_PINNED="$(COMPOSE_PINNED)" scripts/rollout.sh --watch

# The consoles reach Redis over a Unix socket (docker-compose.yml). A Redis
# container made before that has none, and a console pointed at it never becomes
# healthy, so that Redis is recreated, once. Its append-only file is on a volume
# Compose keeps, so every flight in progress is read back; the consoles running
# lose Redis for as long as it takes to load, and reconnect.
.PHONY: redis-socket
redis-socket:
	@docker compose exec -T redis test -S /sock/redis.sock 2>/dev/null || { \
		echo "redis has no socket for the consoles yet: recreating it (its data is kept)"; \
		$(COMPOSE_ENV) docker compose up -d redis; \
		until docker compose exec -T redis test -S /sock/redis.sock 2>/dev/null && \
			docker compose exec -T redis redis-cli ping 2>/dev/null | grep -q PONG; do sleep 0.5; done; \
		echo "redis ready, with its socket"; }

.PHONY: rollout
rollout: container-provider redis-socket ## Rebuild the console and replace its replicas one at a time, each after its replacement is healthy
	$(COMPOSE_ENV) ROLLOUT_PINNED="$(COMPOSE_PINNED)" scripts/rollout.sh

.PHONY: scale
scale: container-provider redis-socket ## Run REPLICAS consoles (REPLICAS=2), configured exactly as make dev configures them; the rollout keeps the count
	@test -n "$(REPLICAS)" || { echo "usage: make scale REPLICAS=<n>" >&2; exit 2; }
	$(COMPOSE_ENV) docker compose up -d --no-deps --no-build --no-recreate --scale console=$(REPLICAS) console

.PHONY: haproxy-reload
haproxy-reload: ## Reload HAProxy's checked-out deploy/haproxy.cfg without dropping open sockets
	docker compose exec -T haproxy haproxy -c -f /usr/local/etc/haproxy-deploy/haproxy.cfg
	docker compose kill -s USR2 haproxy

.PHONY: run-pair
run-pair: build ## Two whole consoles, one facility, sharing work through Redis
	@echo "a :8801 and b :8802 each host every component; Redis splits the work between them"
	@echo "connect an aircraft to either; whichever instance takes a turn from Redis decides it"
	@trap 'kill 0' EXIT; \
	$(CONSOLE_ENV) $(BIN_DIR)/console -addr 127.0.0.1:8801 -instance a -log-file logs/a.jsonl $(CONSOLE_FLAGS) & \
	$(CONSOLE_ENV) $(BIN_DIR)/console -addr 127.0.0.1:8802 -instance b -log-file logs/b.jsonl $(CONSOLE_FLAGS) & \
	wait

.PHONY: fmt
fmt: ## Format
	gofmt -w $(GOFILES)

# Every build tag the tests use. The gate runs none of these suites, so without
# vetting them a renamed function would break one unseen until somebody ran it.
TEST_TAGS := model,xplane,flight,catalog,explore,load,compare,plugin

.PHONY: lint
lint: ## Vet, the suites behind build tags included, and check formatting
	$(GO) vet ./...
	$(GO) vet -tags $(TEST_TAGS) ./...
	@unformatted=$$(gofmt -l $(GOFILES)); \
	if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi

# The gate is what has to pass before anything is called done. It is deliberately
# the race detector rather than plain `test`: almost everything here is a
# goroutine reading or writing a socket or a stream, and a race that only shows
# up with a second aircraft or a second console connected is exactly the bug this
# console exists to avoid.
.PHONY: gate
gate: lint race ## Everything that must pass before calling a change done

.PHONY: clean
clean: ## Remove build output (operational logs are preserved)
	rm -rf $(BIN_DIR)

