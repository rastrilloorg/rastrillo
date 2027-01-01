# TAG, make release's tag, is taken literally before anything can expand
# it: make would run a $(shell ...) inside a command-line or environment
# value, and from 4.4 it expands exported values for every $(shell).
override TAG := $(value TAG)

# example-helloworld/blog/tickets/notes are deliberately NOT listed here:
# GNU Make treats a name in .PHONY as an explicit (empty) rule, which
# pre-empts the example-% pattern rule below and makes those targets
# silently no-op with "Nothing to be done" - exit 0, and the sweep never
# runs. None of the four names a real file, so the pattern rule already
# reruns unconditionally without needing .PHONY's safety here.
.PHONY: ci suite suite-roles databases gofmt budget code root next-go perf staticcheck govulncheck gitleaks chromedp-graph gorm-free race generate-check scaffold-smoke rte-vendor-check browser \
        browser-sweep mirror mirror-check release release-check money litestream money-cldr conform bench locale-dates golden-v2 golden-v2-check golden-v2-selftest \
        crypto-v2-mutants crypto-v2-js-mutants noble-bundle-check

# The READMEs' documented sweeps all run with GOFLAGS=-mod=mod: the tests
# that build scratch modules (replace => this repo) rely on it to resolve
# module data the scratch go.sum does not carry. Without it, -mod=readonly
# fails every nested go build on a fresh machine.
export GOFLAGS = -mod=mod

# CGO_ENABLED=0 across the tree is an acceptance criterion, not a
# preference: static binaries, and gormlite must never quietly pull in a
# cgo driver because a C toolchain happened to be present. Only the tests
# that look for races are an exception (race, and DATABASE_RACE's), each
# for its own command.
export CGO_ENABLED = 0

# The gate runs on one known Go, not whichever release the machine has.
# govulncheck reports the standard library's vulnerabilities for the
# toolchain doing the scan, so a runner one patch release behind would
# fail the gate for code nobody changed, and a laptop and a runner on
# different patches would disagree about what passing means. go fetches
# this release through the module proxy on first use.
#
# A plain =, not ?=: Go's own container images set GOTOOLCHAIN=local, and
# ?= would quietly keep whatever Go they ship. Override on the command
# line if you must: make ci GOTOOLCHAIN=local. Raise it with each Go
# security release; govulncheck naming a stdlib package "Found in" this
# version is the signal.
#
# A new minor release is its own change, not a raise of this line:
# internal/tmplescape's TestForkMatchesToolchain fails until the
# html/template fork is re-synced from it, and that gives every compiled
# template a new fingerprint, so each one is generated again.
export GOTOOLCHAIN = go1.27.5

BIN := $(CURDIR)/.build

# Keep compiler/linker scratch on the checkout filesystem when shared /tmp is full.
export GOTMPDIR ?= $(BIN)/tmp
EXAMPLES := helloworld blog tickets notes

# ci is the one gate: what a runner executes and what you run before
# pushing are the same definition. .amadan/ci.d/ reports these one by
# one; it never keeps its own copy of a command.
#
# The cheap checks go first and alone, so a stray gofmt still costs
# seconds. generate-check is among them because it rewrites
# examples/*/gen: run beside the example builds, it could hand one a
# half-written file. golden-v2-check is among them because it takes
# seconds once its OpenSSL is built, and when it has to build it, it
# should not be taking cores from the suite's shards.
# noble-bundle-check is among them for the same reason: seconds, and a
# download the first time. Everything else is the suite.
ci: gofmt chromedp-graph gorm-free generate-check golden-v2-check noble-bundle-check suite

# The suite's roles. Under amadan, .amadan/ci.d/50-suite@N runs N
# shards at once and each runs one role, so the run takes as long as
# the slowest role rather than the sum of them all; by hand, or as a
# step with no @N, the roles run one after another. N must equal the
# number of roles here: hack/suite.sh refuses any other count rather
# than run some roles twice and others nowhere, and amadan_ci_test.go
# checks the two agree before a runner ever sees them.
#
# The slowest role is how long the suite takes, so the slow packages
# are roles of their own. The browser packages are a role each, and
# ROOT_SPLIT's packages leave root's go test ./... for test.<pkg> roles.
# A package written pkg@n is n roles, each a slice of its tests, dealt
# by hack/gotest.sh. In a role's name a / in the path is a . so
# internal/designsystem@6 becomes browser.internal.designsystem~1of6
# to ~6of6.
BROWSER_PKGS := harness webauthn ui@2 pow crypto internal/designsystem@6 internal/designsystem/sweep internal/designsystem/history auth signin internal/basepathe2e internal/scaffoldcheck rte
ROOT_SPLIT := internal/designsystem@4 cmd/rastrillo@2 cmd/dsgen internal/scaffoldcheck
go-roles = $(foreach p,$(2),$(if $(findstring @,$(p)),$(call go-slices,$(1),$(subst /,.,$(word 1,$(subst @, ,$(p)))),$(word 2,$(subst @, ,$(p)))),$(1).$(subst /,.,$(p))))
go-slices = $(foreach k,$(shell seq 1 $(3)),$(1).$(2)~$(k)of$(3))
BROWSER_ROLES := $(call go-roles,browser,$(BROWSER_PKGS))
TEST_ROLES := $(call go-roles,test,$(ROOT_SPLIT))
DATABASES := mysql-8.0 mysql-8.4 postgres-15 postgres-18
# The packages with tests that need a server.
DATABASE_PKGS := ./dialect ./db/... ./internal/servertest ./migrate \
	./internal/wholetx ./outbox ./ratelimit ./sessions
# The newest of each also looks for races, which need cgo, like race below.
DATABASE_RACE := mysql-8.4 postgres-18
DATABASE_ROLES := $(addprefix database-,$(DATABASES))
SUITE := root $(TEST_ROLES) databases next-go staticcheck govulncheck gitleaks money litestream conform bench budget code race \
         $(addprefix example-,$(EXAMPLES)) scaffold-smoke rte-vendor-check $(BROWSER_ROLES)

suite:
	@MAKE='$(MAKE)' ./hack/suite.sh $(SUITE)

# What amadan_ci_test.go counts against the step's @N.
suite-roles:
	@echo $(SUITE)

# The repo's own Go files, not everything under the checkout: GOTMPDIR is
# .build/tmp, and a go command killed mid-build (a Ctrl-C, or a runner
# cancelling a job a newer push superseded) leaves its generated
# _testmain.go and cgo files there. gofmt -l . walked into them and failed
# the next run on files nobody wrote. Dot-directories are pruned, the same
# rule ./... applies. It is a walk of the working tree rather than a git
# listing, so an unstaged deletion is simply absent instead of a missing
# path. NUL-delimited so a path with a space stays one argument, and a
# gofmt error (a file that does not parse) fails the target instead of
# vanishing into stderr.
gofmt:
	@out=$$(find . -name '.?*' -type d -prune -o -name '*.go' -type f -print0 | xargs -0 gofmt -l) || exit 1; \
	if [ -n "$$out" ]; then echo "gofmt needed on:"; echo "$$out"; exit 1; fi

# Each directory at 5,000 source and 8,000 test lines, the budget every
# scaffolded app carries; .rastrillo/budgets.txt records the exceptions.
# money and the examples are separate modules, each measured from its
# own root (the root walk stops at a nested go.mod).
budget: | $(BIN)/tmp
	go run ./cmd/rastrillo budget size
	go run ./cmd/rastrillo budget size money
	go run ./cmd/rastrillo budget size bench/agent
	go run ./cmd/rastrillo budget size hack/litestream
	@for e in $(EXAMPLES); do go run ./cmd/rastrillo budget size examples/$$e || exit 1; done

# The readable-code limits: 80 columns, 400-line files, 40-line functions
# (15 for an action) and no single-letter names. Each module's
# .rastrillo/code.txt records the offences it had when the gate began,
# and the records only go down. Measured module by module, as budget is.
# Agents copy the examples, so they must not teach markup the CSP drops.
code: | $(BIN)/tmp
	go run ./cmd/rastrillo budget code
	go run ./cmd/rastrillo budget code money
	go run ./cmd/rastrillo budget code hack/litestream
	@for e in $(EXAMPLES); do go run ./cmd/rastrillo budget code examples/$$e || exit 1; done
	@for e in $(EXAMPLES); do go run ./cmd/rastrillo csp examples/$$e || exit 1; done

# conform checks the Go implementation against the rules in
# rastrillo/spec, which bind a port in any language: the probe's own tests,
# then the kit on conformance/probe. The probe's go.mod has the version of
# both the kit and the files that every probe shares. What Go does not
# follow is in the probe's conform.toml, each with its reason.
#
# --allow-known lets every check of a rule listed there fail, so known.txt
# has the checks themselves, as the kit prints them. A new failure in a
# listed rule, or one that is fixed, then fails the run too.
conform:
	$(MAKE) -C conformance/probe test
	cd conformance/probe && { go tool rastrillo-conform run --allow-known \
		> $(BIN)/tmp/conform.txt; status=$$?; \
		cat $(BIN)/tmp/conform.txt; exit $$status; }
	@grep '^known ' $(BIN)/tmp/conform.txt | \
		diff -u conformance/probe/known.txt - || { \
		echo "conform: the known failures are not those in conformance/probe/known.txt."; \
		echo "  +  fails now and is not listed: make it pass, or list it and give its reason in conform.toml."; \
		echo "  -  no longer fails: take the line out, and its rule out of conform.toml if that was its last."; \
		exit 1; }

money:
	cd money && go build ./... && go vet ./... && go test ./... -count=1

# hack/litestream runs the code docs/site/hosting-elsewhere.md gives for
# Litestream inside an app. It is a separate module so that Litestream
# and the AWS SDK never join the framework's build graph.
litestream: | $(BIN)/tmp
	cd hack/litestream && go vet ./... && go test ./... -count=1

# bench/agent is the agent benchmark (docs/superpowers/specs/
# 2026-10-30-agent-benchmark-design.md), a separate module so chromedp's
# measuring code never joins the framework's build graph. Only its
# offline tests run here; a round spends money and needs a token.
bench: | $(BIN)/tmp
	cd bench/agent && go build ./... && go vet ./... && go test ./... -count=1

# money-cldr is the evidence behind the multi-currency money spec
# (docs/superpowers/specs/2026-10-09-multi-currency-money-design.md). It
# fetches the pinned cldr-json files and ISO 4217 editions (about 45 MB)
# and checks their hashes, regenerates locales/ (the core, the language
# packs and the storage set) and fails if a committed file differs or a
# generated one is untracked: git diff cannot see a new pack, and the
# generator deletes the pack of a language CLDR dropped so that git diff
# sees that. It runs the offline tests, compares the shipped currency
# and number packages with ICU through Node in every shipped locale,
# measures each pack's binary cost, and re-measures the rejected
# golang.org/x/text route. It is not in ci: it needs the network, and Node's CLDR must
# match the data's. The offline half alone is
# `cd hack/moneycldr && go test ./...`.
MONEY_CLDR_DIR ?= $(BIN)/cldr
money-cldr: | $(BIN)/tmp
	cd hack/moneycldr && go run ./cmd/fetch -dir $(MONEY_CLDR_DIR)
	cd hack/moneycldr && go run ./cmd/gen -dir $(MONEY_CLDR_DIR) && git diff --exit-code -- ../../locales testdata && \
		! git ls-files --others --exclude-standard -- '../../locales/*_gen.go' testdata | grep .
	cd hack/moneycldr && go vet ./... && go test ./... -count=1
	cd hack/moneycldr && go run ./cmd/check -emit $(BIN)/tmp/money-grid.tsv && \
		node oracle/intl.js < $(BIN)/tmp/money-grid.tsv > $(BIN)/tmp/money-intl.tsv && \
		go run ./cmd/check -compare $(BIN)/tmp/money-intl.tsv && \
		go run ./cmd/packsize && \
		go run ./cmd/xtext $(BIN)/tmp/money-intl.tsv
	cd hack/moneycldr && go run ./cmd/numcheck > $(BIN)/tmp/numbers.tsv && \
		node oracle/numbers.js < $(BIN)/tmp/numbers.tsv

# locale-dates rewrites locales/<pack>/dates_gen.go, the CLDR date
# patterns and names the dates package writes with, from the ICU the
# node on PATH links (it must carry the packs' CLDR, or gen.mjs stops),
# then dates/testdata/date_labels.json, the cases Go and dates.mjs are
# held to. Commit them with hack/cldrdates/coverage.tsv.
locale-dates:
	node hack/cldrdates/gen.mjs
	go test ./dates/ -run 'TestDateLabelsAreCurrent$$' -count=1 -update

# golden-v2 rewrites crypto/testdata/golden-v2.json, the vectors that
# define crypto v2's sealing and signing suites
# (docs/superpowers/specs/2026-12-04-crypto-v2-design.md, section 6).
# They come from a C program over OpenSSL, crypto/testdata/gen, so that
# nothing the Go package or its JavaScript twin could get wrong is in
# them. It first recomputes the published vectors it is pinned to, by
# SHA-256, and writes nothing if one differs.
#
# golden-v2-check is the gate, and part of ci: it writes the file again
# and compares it with the committed one, byte for byte. A test that
# pinned the file's hash could not do this. It would stay green when
# the generator changed and the file did not, and when the file and the
# hash were edited together. The file names the OpenSSL that wrote it,
# so the generator is built against one pinned release, fetched as
# source by SHA-256 and built by run.sh: half a minute on four cores,
# once.
#
# golden-v2-selftest plants a mismatch in each published value, and
# changes each input, to show the generator stopping. It is a thousand
# runs of the generator, one after another, six minutes, and is not in
# ci.
#
# The OpenSSL build and the 21 MB of inputs are kept in GOLDEN_V2_CACHE
# once made and fetched. Where a runner hands the job an absolute
# GOCACHE that is inside it, as staticcheck's cache is and for the same
# reason: it is writable there, and it is the directory hosted CI's
# build cache is meant to carry from one machine to the next. Today
# that cache carries nothing for this repository, Go's modules
# included, so on hosted CI the step fetches and builds every time:
# under a minute. Anywhere else the cache is in the checkout. The
# scratch directory goes in .build/tmp, on disk, because a runner's
# /tmp can be in RAM.
ifneq ($(filter /%,$(firstword $(GOCACHE))),)
export GOLDEN_V2_CACHE ?= $(GOCACHE)/golden-v2
endif
export GOLDEN_V2_CACHE ?= $(BIN)/golden-v2
GOLDEN_V2 := TMPDIR=$(BIN)/tmp crypto/testdata/gen/run.sh
golden-v2: | $(BIN)/tmp
	$(GOLDEN_V2) write crypto/testdata/golden-v2.json

golden-v2-check: | $(BIN)/tmp
	$(GOLDEN_V2) verify crypto/testdata/golden-v2.json

golden-v2-selftest: | $(BIN)/tmp
	$(GOLDEN_V2) selftest

# noble-bundle-check is the gate on crypto/js/vendor/noble-pq-0.7.1.mjs,
# the one file of other people's code that an app serves for crypto v2
# (the same spec, section 5.3; crypto/js/vendor/RECORD.md). It builds
# the file again from the npm packages it is pinned to, each fetched by
# URL and refused unless its hashes are the pinned ones, and compares
# the result with the checked-in file, byte for byte. Then it runs that
# file against the Wycheproof files golden-v2.json pins. A hash pinned
# in a test could do neither: it would stay green if the pins and the
# file had never agreed.
#
# It needs Node, and the network for what it has not kept: 5 MB the
# first time, the three packages, the bundler and the Wycheproof files.
# They are kept in NOBLE_BUNDLE_CACHE, which goes where GOLDEN_V2_CACHE
# goes and for the same reasons.
ifneq ($(filter /%,$(firstword $(GOCACHE))),)
export NOBLE_BUNDLE_CACHE ?= $(GOCACHE)/noble-bundle
endif
export NOBLE_BUNDLE_CACHE ?= $(BIN)/noble-bundle
noble-bundle-check: | $(BIN)/tmp
	TMPDIR=$(BIN)/tmp $(MAKE) -C crypto/js/vendor bundle wycheproof

# database-<server> runs the tests that need MySQL or Postgres beside
# that server, which hack/databases.sh fetches, starts and removes. The
# servers are kept where golden-v2's OpenSSL is, for the same reasons.
ifneq ($(filter /%,$(firstword $(GOCACHE))),)
export DATABASES_CACHE ?= $(GOCACHE)/databases
endif
export DATABASES_CACHE ?= $(BIN)/databases
.PHONY: $(DATABASE_ROLES)
$(DATABASE_ROLES): database-%: | $(BIN)/tmp
	TMPDIR=$(BIN)/tmp CGO_ENABLED=$(if $(filter $*,$(DATABASE_RACE)),1,0) \
		hack/databases.sh $* go test -count=1 \
		$(if $(filter $*,$(DATABASE_RACE)),-race) $(DATABASE_PKGS)

# databases is all of them in turn, and one role of the suite. The shards
# run at once on one machine, and four servers beside the browsers are
# four more things that hold them up. A loop, or make -j would start all four.
databases:
	@for server in $(DATABASES); do \
		$(MAKE) --no-print-directory database-$$server || exit 1; \
	done

# crypto-v2-mutants shows the crypto package's tests failing on each
# mutation of crypto v2's Go code that the same spec's section 6 lists,
# on those of the standard library under it, and on a few more:
# hack/crypto-v2-mutants.sh has the list and says how. It changes
# nothing in the checkout. It is some thirty runs of one package's
# tests, a minute or two, and is not in ci. MUTANT=aad runs only the
# mutants with aad in their names.
crypto-v2-mutants: | $(BIN)/tmp
	hack/crypto-v2-mutants.sh $(MUTANT)

# crypto-v2-js-mutants is the same for the JavaScript twin: its own
# tests failing on each mutation of the twin that section 6 lists, on
# those of its admission of backends and of failing closed, and on a
# changed bundle. hack/crypto-v2-js-mutants.sh has the list. Not in ci,
# for the same reason; MUTANT= works as above.
crypto-v2-js-mutants: | $(BIN)/tmp
	TMPDIR=$(BIN)/tmp hack/crypto-v2-js-mutants.sh $(MUTANT)

# RASTRILLO_TEST_REQUIRE_NODE turns every nodetest skip into a failure
# here: on a laptop without Node a skip is honest, but a gate that lost
# node would otherwise go green having checked none of the JavaScript
# twins. Override with RASTRILLO_TEST_REQUIRE_NODE= to run without it.
RASTRILLO_TEST_REQUIRE_NODE ?= 1
# root tests every package but ROOT_SPLIT's, whose tests run in the
# test.<pkg> roles; `make root $(TEST_ROLES)` is the old whole.
root:
	go build ./...
	go vet ./...
	RASTRILLO_TEST_REQUIRE_NODE=$(RASTRILLO_TEST_REQUIRE_NODE) ./hack/gotest.sh root '$(ROOT_SPLIT)'

test.%: | $(BIN)/tmp
	RASTRILLO_TEST_REQUIRE_NODE=$(RASTRILLO_TEST_REQUIRE_NODE) ./hack/gotest.sh test '$*'

# An app builds with whatever Go its machine has, not with GOTOOLCHAIN
# above, so the gate builds with the next release too. Go 1.27 turned
# the jsonv2 experiment on, which makes go-json-experiment an alias of
# the standard library's encoding/json/v2, and the version pinned then
# did not compile against 1.27's: every app broke while this gate, on
# 1.26, stayed green. op hooks into json's decoding, and api and mcp
# write json, so their tests run on the next Go. go fetches NEXT_GO
# through the module proxy on first use, as it does GOTOOLCHAIN, and
# the runner's module cache keeps it.
#
# tmplgen and tmplmigrate read the standard library's export data
# through x/tools, and a building tree says nothing about that: 1.27
# writes export data version 5, x/tools v0.48.0 read only up to 4, and
# every app scaffolded on 1.27 shipped with its templates uncompiled.
#
# NEXT_GO is empty while the release after GOTOOLCHAIN's has no release
# candidate, and the lane then says so instead of building with it. Go
# 1.28 has none yet: set NEXT_GO to go1.28rc1 when it is out, and move
# it to each later candidate and release.
#
# The last command is about this Go, not the next. From 1.27 root's
# plain run uses the standard library's json v2, so go-json-experiment's
# own code, which an app built with GOEXPERIMENT=nojsonv2 still gets, is
# tested only here.
NEXT_GO :=
next-go: | $(BIN)/tmp
ifeq ($(strip $(NEXT_GO)),)
	@echo "next-go: skipped building with the next Go: Go 1.28 has no release candidate yet."
	@echo "next-go: set NEXT_GO in the Makefile to go1.28rc1 when it is out."
else
	GOTOOLCHAIN=$(NEXT_GO) go build ./...
	GOTOOLCHAIN=$(NEXT_GO) go vet ./op/...
	GOTOOLCHAIN=$(NEXT_GO) go test -count=1 ./op/... ./api/... ./mcp/... \
		./internal/tmplgen/... ./internal/tmplmigrate/...
endif
	GOEXPERIMENT=nojsonv2 go test -count=1 ./op/... ./api/... ./mcp/...

# staticcheck catches what vet does not: deprecated APIs, values that are
# never read, and the &*x that looks like a copy and is not (SA4001 found
# exactly that in assertion's tests). staticcheck.conf at the root says
# which checks; every module below inherits it.
#
# go run with a version, not a tool directive: rastrillo is a library, and
# a tool's requirements in this go.mod would join every consuming app's
# module graph. cmd/rastrillo's staticcheckVersion is the scaffold's copy
# of this pin, and a test fails if the two disagree. Bump it alongside the
# go directive - a staticcheck older than the Go it reads does not know
# that release's deprecations, and says nothing - and alongside a new
# minor GOTOOLCHAIN, whose export data an older one cannot decode at all.
#
# -tags browser because no file is excluded by it: it is a strict superset
# of the plain build, and it is the only way the browser drives get read.
# The examples' rastrillo_actions files stay out - they are generator
# input, rewritten before they compile.
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2
# staticcheck keeps its cache in the user cache directory, ~/.cache,
# which a sandboxed CI runner mounts read-only: "failed to initialize
# build cache ... read-only file system". Where the runner hands the job
# an absolute GOCACHE, staticcheck's goes inside it: writable wherever
# Go's is, and evicted with it. Anywhere else it stays where staticcheck
# puts it. Not beside it: a writable GOCACHE says nothing about its
# parent.
ifneq ($(filter /%,$(firstword $(GOCACHE))),)
export STATICCHECK_CACHE ?= $(GOCACHE)/staticcheck
endif

staticcheck:
	go run $(STATICCHECK) -tags browser ./...
	cd money && go run $(STATICCHECK) ./...
	cd bench/agent && go run $(STATICCHECK) ./...
	cd hack/litestream && go run $(STATICCHECK) ./...
	@for e in $(EXAMPLES); do echo "staticcheck examples/$$e"; (cd examples/$$e && go run $(STATICCHECK) ./...) || exit 1; done

# govulncheck reports only vulnerabilities this code can reach, so a
# finding is a real call path, not a dependency merely present in go.sum.
# It reads the live vulnerability database, so it can go red with no
# change here: that is the point of running it on every push. A module
# finding is fixed by raising the requirement; a standard-library one by
# raising GOTOOLCHAIN above.
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.8.0
govulncheck:
	go run $(GOVULNCHECK) ./...
	cd money && go run $(GOVULNCHECK) ./...
	cd bench/agent && go run $(GOVULNCHECK) ./...
	cd hack/litestream && go run $(GOVULNCHECK) ./...
	@for e in $(EXAMPLES); do echo "govulncheck examples/$$e"; (cd examples/$$e && go run $(GOVULNCHECK) ./...) || exit 1; done

# The whole git history, not only the tree: a key committed and deleted
# a year ago is still in every clone, and on the public GitHub mirror.
# .gitleaks.toml allows the committed test vectors by directory and two
# single non-secrets by value. --redact keeps anything it does find out
# of the CI log.
#
# The history of HEAD, not of every ref: gitleaks' default is
# `git log --all`, and a runner's clone keeps a ref for every branch it
# has built, so one branch's leak turned every other branch red,
# main included. A leak on a branch is that branch's own run's to find.
# The rest of the options are gitleaks' own defaults, which --log-opts
# replaces wholesale.
GITLEAKS := github.com/zricethezav/gitleaks/v8@v8.30.1
gitleaks:
	go run $(GITLEAKS) git --no-banner --redact --log-opts='--full-history --diff-filter=tuxdb HEAD' .

# The README promises chromedp stays out of the ordinary build graph.
# This is that sentence, executable. go list runs on its own line for
# the reason gorm-free's does: piped straight into grep, a go list that
# could not run printed nothing and the check passed. It did, on the
# cloud runner's first rastrillo job, where go could not fetch its
# toolchain and every later step failed for that reason.
chromedp-graph:
	@deps=$$(go list -deps ./...) || exit 1; \
	if echo "$$deps" | grep -i chromedp; then \
		echo "go list -deps ./... pulls chromedp - the README's promise is broken"; \
		exit 1; \
	fi

# The packages an app adopts to get a subsystem - its schema, its
# handlers - must not link GORM: an app that keeps its data in raw SQL
# (Tito Go is the first) would otherwise take on a second persistence
# layer to use pow or sessions. migrate is where GORM used to leak in;
# gormfn and modeldiff are the two places it is allowed to live.
GORM_FREE = ./dialect ./db/mysqlpool ./db/postgrespool ./migrate ./pow ./ratelimit ./sessions ./blobs ./jobs ./eventlog ./auth \
            ./password ./passkey ./totp ./secondfactor ./vault ./csrf \
            ./mail ./carlos ./crypto ./flash ./form ./dbtest ./clientip ./nodetest ./background \
            ./xlsx ./table \
            ./perf ./lastsignin ./budget ./perf/perftest ./locales ./currency \
            ./currency/replay ./currency/sqlmoney ./addresses ./names ./number ./dates ./audit ./privacy
# go list runs on its own line so its failure fails the target: piped
# straight into grep, a path that stopped resolving printed nothing and
# the fence passed without checking anything.
gorm-free:
	@deps=$$(go list -deps $(GORM_FREE)) || exit 1; \
	if echo "$$deps" | grep '^gorm.io/'; then \
		echo "a GORM-free package now links GORM (see GORM_FREE in the Makefile)"; \
		exit 1; \
	fi

# -race needs cgo, so this target overrides the file-wide
# CGO_ENABLED=0, as DATABASE_RACE's do: the static-binary criterion is about what ships, not
# what a detector build links. Scoped to the packages whose tests
# are actually concurrent - jobs (Start spawns a goroutine per job while
# Get reads the same map) sessions and assertion verification; provision,
# whose publishers on one hostname must serialize; and
# ui.Pages alone in ui, whose isolation test runs 200 executions in two
# languages at once; and tmpl, whose sets are prepared by whichever of
# many concurrent first executions gets there first. Of db only what
# two parts of an app's transaction do at once.
race:
	CGO_ENABLED=1 go test -race -count=1 ./background/ ./jobs/ ./live/ ./sessions/ ./assertion/ ./locales/ ./provision/ ./tmpl/
	CGO_ENABLED=1 go test -race -count=1 -run '^TestPages' ./ui/
	CGO_ENABLED=1 go test -race -count=1 -run '^TestATransactionMayFail' ./db/

# The examples are separate modules with a replace back to this
# checkout, so the root sweep does not compile them - each needs its own
# ./... . blog, tickets and notes carry a `go tool sqlc` directive, so
# their first run fetches sqlc through the module proxy; that network
# access is load-bearing - do not cache it away without keeping the
# module download path working.
#
# The examples are where generated template code meets real pages, so
# their tests run in shadow mode, as hack/gotest.sh runs the root's: a
# compiled page whose bytes differ from html/template's fails the test.
example-%: | $(BIN)/tmp
	cd examples/$* && go build ./... && go vet ./... && RASTRILLO_TEMPLATE_SHADOW=1 go test ./... -count=1

# Not a file target, deliberately. A stale binary from an earlier
# checkout would let generate-check and scaffold-smoke pass against a
# generator that is not the one in the tree - and .PHONY does NOT save a
# target with a directory component, which is how that shipped unnoticed
# (verified: with .build/rastrillo present, `make -n generate-check`
# omits the go build entirely).
.PHONY: build-cli
build-cli:
	@mkdir -p $(BIN)
	go build -o $(BIN)/rastrillo ./cmd/rastrillo

# generate --check is the ship gate; the second loop plus git diff
# proves the committed gen/ output still matches what today's generator
# writes.
generate-check: build-cli
	@for e in $(EXAMPLES); do $(BIN)/rastrillo generate --check examples/$$e || exit 1; done
	@for e in $(EXAMPLES); do $(BIN)/rastrillo generate examples/$$e || exit 1; done
	# Scoped to what the generator actually writes (internal/generate/generate.go's
	# single outDir, joined with "gen" by sqlcrun.go and icons.go): every committed
	# generated file lives under examples/*/gen/. An unscoped `git diff --exit-code`
	# fails on ANY uncommitted tracked change anywhere in the repo, which makes this
	# gate refuse to run on a dirty tree - contradicting AGENTS.md's "run before
	# pushing". The quoting keeps the glob for git to expand, not the shell. The
	# trailing /** is load-bearing: a pathspec containing a glob character is matched
	# with fnmatch, not treated as a directory prefix, so 'examples/*/gen' alone
	# matches nothing below gen/ - only 'examples/*/gen/**' recurses into it.
	# api/v1.json is the one file generate writes outside gen/ (the committed API
	# contract, JSON API spec section 6); --check above already fails when it is
	# stale, so this only catches a generator that writes it differently. The
	# compiled templates are the other: each goes in the package that builds the
	# set, anywhere under the example, so its pathspec is a recursive glob.
	git diff --exit-code -- 'examples/*/gen/**' 'examples/*/api/v1.json' 'examples/*/**/rastrillo_templates_gen.go'

# The bundle is generated; rebuilding it from the pinned tarballs and
# comparing is the only way to know nobody edited it by hand. It fetches
# from registry.npmjs.org on a cold module cache, so a runner with no route
# there fails this role rather than skipping it.
rte-vendor-check:
	./rte/vendor-prosemirror.sh --check

# Depends on the binary, NOT on generate-check: sharing that prerequisite
# would make step 95 re-run step 90's work and fail for step 90's reasons,
# so a red run would not say which gate actually broke.
scaffold-smoke: build-cli
	./hack/scaffold-smoke.sh

# The browser drive: the ui select journey, the harness's own checks,
# the design system's, webauthn's PRF ceremonies including the
# prfByAssertion fallback, crypto v2's JS twin on the browser's own
# primitives, the sign-in screen's whole journey, and a new
# app's own drive on a plain and a sign-in scaffold, one
# package or slice per browser.<pkg>[~<k>of<n>] target (a / in the path
# is a . in the name). `make browser` runs them one after another, as
# the old -p 1 did; the suite runs each as its own shard. RASTRILLO_BROWSER_OPTIONAL
# stays unset on purpose: a skip is not a pass, so a machine that loses
# its browser fails loudly instead of reporting green.
# Chromium profiles also need room when the shared /tmp tmpfs fills.
# -timeout 20m: the design system's package drives every preview at
# phone and desktop widths and takes 7-8 minutes on a quiet machine, so
# go test's default 10 minutes killed it whenever the box was shared
# with other builds. The limit is per package; a real hang still dies.
browser: $(BROWSER_ROLES)

# The browser packages that need full Chromium rather than a headless
# shell, where both are installed (hack/gotest.sh). ui's busy-button
# drive needs the back/forward cache, which the shell never restores;
# the history package's bfcache and new-tab legs need the same cache
# restore, plus a Ctrl-click actually opening a new tab, which the
# shell also never does. Not sweep: those legs used to live there, but
# sweep's own heavy sweeps (real rendering at many widths and locales)
# were already most of its 20-minute package timeout, and full Chromium
# pushed them past it on the cloud runner. history holds only the legs
# that need full Chromium, so it stays cheap there.
export FULL_CHROMIUM := ui internal/designsystem/history

browser.%: | $(BIN)/tmp
	./hack/gotest.sh browser '$*'

# browser-sweep is the sweep package's full size: every locale a sweep
# covers, not the suite's narrower subsets (sweepLocales and
# narrowLocales in internal/designsystem/sweep). Run it by hand before
# any release that changes locale strings, the pinned bar's controls or
# preview content: those are exactly what the dropped locales could
# regress unevenly. Deliberately not a suite role: at full size the
# pinned-bar fit alone took 284 of the package's 385 seconds under load.
browser-sweep:
	TMPDIR="$${TMPDIR:-/var/tmp}" RASTRILLO_SWEEP=full go test -tags browser -timeout 20m ./internal/designsystem/sweep/ -count=1


# The measurement tests: how long the money upgrade's rename and a
# mergeable store's boot replay take on a 200,000-event log. Logged,
# not asserted, so they are evidence for the hibernation and upgrade
# notes rather than a check, and each inserts 200,000 rows first. They
# carry the scaffold's perf tag and stay out of make ci: this is where
# they run. Serial and uncached, as a timing should be.
perf: | $(BIN)/tmp
	go test -tags perf -count=1 -p 1 -run 'Cost$$' -v ./eventlog/
	cd examples/tickets && go test -tags perf -count=1 -p 1 -run 'Cost$$' -v ./internal/ticketstest/

# origin (amadan) is where work lands; the GitHub remote is a mirror and
# nothing else. Deliberately NOT part of ci: a runner must not push, and a
# drift alarm wired into the gate would turn every branch red for
# something no branch did.
#
# The push is fast-forward only, on purpose. A commit that exists on the
# mirror and not on origin is the failure this pair exists to catch -
# #142 was squash-merged on GitHub, so its commits were never ancestors
# of anything origin had, and three pieces of SKILL.md sat there for
# days looking merged. --force would paper over exactly that, so if this
# target is rejected, do not reach for it: read what the mirror has that
# origin does not, carry it across on a branch cut from the mirror's main,
# and land that with an ordinary merge, never -squash - a squash copies the
# mirror's commits instead of adopting them, and this push stays rejected.
MIRROR_REMOTE ?= github

mirror:
	git fetch origin main
	git push $(MIRROR_REMOTE) refs/remotes/origin/main:refs/heads/main
	git push $(MIRROR_REMOTE) '+refs/amadan/ledger/*:refs/amadan/ledger/*'

# Run before branching. The two mains agreeing is the only state either
# remote is ever in; anything else means someone worked on the mirror.
mirror-check:
	@git fetch -q origin main
	@git fetch -q $(MIRROR_REMOTE) main
	@o=$$(git rev-parse refs/remotes/origin/main); \
	m=$$(git rev-parse refs/remotes/$(MIRROR_REMOTE)/main); \
	if [ "$$o" = "$$m" ]; then echo "mirror in sync: $$o"; exit 0; fi; \
	echo "MIRROR DRIFT"; \
	echo "  origin/main            $$o"; \
	echo "  $(MIRROR_REMOTE)/main  $$m"; \
	echo; \
	echo "on the mirror and not on origin:"; \
	git log --oneline refs/remotes/$(MIRROR_REMOTE)/main ^refs/remotes/origin/main | sed 's/^/  /'; \
	echo; \
	echo "carry those across on a branch cut from the mirror's main, land it"; \
	echo "with an ordinary amadan branch merge (not -squash), then: make mirror"; \
	exit 1

# Every tag with a CHANGELOG section is a release on both forges, with
# the section as notes, the CLI for four platforms and their SBOMs. Not
# part of ci, for the reason mirror is not: publishing is not a runner's
# job, and a release missing is no branch's fault. Run release after
# pushing a tag, and release-check whenever you want to know nothing was
# missed. Releases are signed with hack/sign-ssh.sh (the release key in
# 1Password); SIGN= with no value releases a tag from before signing.
# The tag is read as "$$TAG", never pasted into the line, where a
# backtick in it would run; -- keeps a TAG like -check from reading as
# a flag. DRY=1 rehearses without publishing, with the Go version above;
# the script run by hand can take another, and then its files differ.
SIGN ?= hack/sign-ssh.sh
release: export TAG := $(TAG)
release: | $(BIN)/tmp
	@test -n "$$TAG" || { echo "usage: make release TAG=vX.Y.Z"; exit 2; }
	hack/release.sh $(if $(DRY),-n) $(if $(SIGN),-sign '$(SIGN)') -- "$$TAG"

release-check:
	@hack/release.sh -check

root staticcheck govulncheck gitleaks money conform chromedp-graph race build-cli: | $(BIN)/tmp

$(BIN)/tmp:
	mkdir -p "$@"
