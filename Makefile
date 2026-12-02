GO ?= go
GOFMT ?= $(shell $(GO) env GOROOT)/bin/gofmt
NPM ?= npm
BUILD_DIR ?= bin
# Build identity for make build: the commit and its date, in UTC. Override on
# the command line only (make build VERSION=...), not from the environment.
VERSION = dev
REVISION = $(shell git rev-parse --verify --quiet HEAD 2>/dev/null || echo unknown)
BUILD_TIME = $(shell TZ=UTC git log -1 --no-show-signature --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd 2>/dev/null)
LDFLAGS = -X 'main.version=$(VERSION)' -X 'main.revision=$(REVISION)' -X 'main.buildTime=$(BUILD_TIME)'
GOVULNCHECK_VERSION := v1.9.0
ACTIONLINT_VERSION := v1.7.12
GO_LICENSES_VERSION := v2.0.1
# Keep equal to the version input of zizmor-action in .github/workflows/ci.yml.
ZIZMOR_VERSION := 1.32.0
UVX ?= uvx
# Keep equal to the version inputs of goreleaser-action and download-syft in
# .github/workflows/ci.yml and release.yml.
GORELEASER_VERSION := v2.19.0
SYFT_VERSION := v1.55.0
# kind and the image of its node, the default image of that kind release,
# pinned by digest.
KIND_VERSION := v0.33.0
KIND_NODE_IMAGE := kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
TOOLS_DIR := $(CURDIR)/.cache/tools
GORELEASER := $(TOOLS_DIR)/goreleaser-$(GORELEASER_VERSION)/goreleaser
SYFT_DIR := $(TOOLS_DIR)/syft-$(SYFT_VERSION)
GO_LICENSES := $(TOOLS_DIR)/go-licenses-$(GO_LICENSES_VERSION)/go-licenses
KIND := $(TOOLS_DIR)/kind-$(KIND_VERSION)/kind
# The file that make licenses writes; make licenses-check writes it elsewhere.
LICENSES_FILE = THIRD_PARTY_LICENSES
# The platforms of the release binaries, as in .goreleaser.yaml.
LICENSES_PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64
SNAPSHOT_FLAGS ?=
FUZZ_TIME ?= 10s
BENCH_TIME ?= 2s

.PHONY: help build fmt fmt-check vet test test-e2e test-k8s fuzz bench bench-load mod-check check ci vuln workflows-check workflows-audit licenses licenses-check release-check release-snapshot docs-install docs-audit docs-dev docs-build docs-check docs-preview

help:
	@echo "make check           Check Go formatting, modules, vet, tests and build"
	@echo "make ci              Run Go checks, fuzzing, vulnerability scan, workflow lint, licenses check, docs build and checks"
	@echo "make build           Build tessera in bin/"
	@echo "make fmt             Format Go sources"
	@echo "make test-e2e        Run tessera in Docker with Envoy and a test upstream (needs Docker)"
	@echo "make test-k8s        Apply the Kubernetes examples to a kind cluster and send requests through Envoy (needs Docker)"
	@echo "make fuzz            Run each fuzz target for $(FUZZ_TIME)"
	@echo "make bench           Run the benchmarks of a decision, of the sets, of the areas, of the databases, of the user-agent analysis and of the custom metrics for $(BENCH_TIME) each"
	@echo "make bench-load      Measure tessera under load through Envoy in Docker: latency, CPU and memory (needs Docker)"
	@echo "make vuln            Scan Go code using pinned govulncheck"
	@echo "make workflows-check Validate GitHub Actions workflows"
	@echo "make workflows-audit Audit workflows and Dependabot configuration using pinned zizmor (needs uv)"
	@echo "make licenses        Write THIRD_PARTY_LICENSES using pinned go-licenses"
	@echo "make licenses-check  Check that THIRD_PARTY_LICENSES is up to date"
	@echo "make release-check   Validate the GoReleaser configuration"
	@echo "make release-snapshot Build archives, checksums, SBOMs and images in dist/ without publishing (needs Docker)"
	@echo "make docs-install    Install locked documentation dependencies"
	@echo "make docs-audit      Check documentation dependency advisories"
	@echo "make docs-dev        Serve documentation locally"
	@echo "make docs-build      Build the static documentation site and check its links"
	@echo "make docs-check      Render every built page in Chrome and check its diagrams"
	@echo "make docs-preview    Preview the built documentation site"

build:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/tessera ./cmd/tessera

fmt:
	@git rev-parse --is-inside-work-tree >/dev/null 2>&1 || { echo "make fmt: not inside a Git work tree; run gofmt -w on the Go files instead" >&2; exit 1; }
	git ls-files -z --cached --others --exclude-standard -- '*.go' | xargs -0 "$(GOFMT)" -w

fmt-check:
	@git rev-parse --is-inside-work-tree >/dev/null 2>&1 || { echo "make fmt-check: not inside a Git work tree; run gofmt -l on the Go files instead" >&2; exit 1; }
	@files=$$(git ls-files -z --cached --others --exclude-standard -- '*.go' | xargs -0 "$(GOFMT)" -l) || exit $$?; if [ -n "$$files" ]; then echo "Go files need formatting:"; echo "$$files"; exit 1; fi

# The end-to-end test builds only with the e2e tag, its load measurement
# with the e2e and load tags, and the test of the Kubernetes examples with
# the k8s tag: vet compiles them too.
vet:
	$(GO) vet ./...
	$(GO) vet -tags e2e ./internal/e2e
	$(GO) vet -tags e2e,load ./internal/e2e
	$(GO) vet -tags k8s ./internal/k8s

test:
	$(GO) test -race -count=1 ./...

# Builds an image of tessera from the working tree with the Dockerfile, and
# runs it in Docker with Envoy and a test upstream (internal/e2e).
test-e2e:
	$(GO) test -tags e2e -count=1 -v -timeout 10m ./internal/e2e

# kind is built once per version into .cache/tools/. The test creates a kind
# cluster with KIND_NODE_IMAGE, loads an image of tessera built from the
# working tree, applies the examples of docs/examples/kubernetes/ with the
# kubectl of the node, and deletes the cluster (internal/k8s).
$(KIND):
	GOBIN=$(dir $@) $(GO) install sigs.k8s.io/kind@$(KIND_VERSION)

test-k8s: $(KIND)
	KIND="$(KIND)" KIND_NODE_IMAGE="$(KIND_NODE_IMAGE)" $(GO) test -tags k8s -count=1 -v -timeout 20m ./internal/k8s

# Each fuzz target gets one line, as in:
#	$(GO) test ./internal/<package> -run='^$$' -fuzz=Fuzz<Name> -fuzztime=$(FUZZ_TIME) -fuzzminimizetime=1x -parallel=2
fuzz:
	$(GO) test ./internal/request -run='^$$' -fuzz=FuzzNormalize -fuzztime=$(FUZZ_TIME) -fuzzminimizetime=1x -parallel=2
	$(GO) test ./internal/request -run='^$$' -fuzz=FuzzClientIP -fuzztime=$(FUZZ_TIME) -fuzzminimizetime=1x -parallel=2
	$(GO) test ./internal/sets -run='^$$' -fuzz=FuzzRead -fuzztime=$(FUZZ_TIME) -fuzzminimizetime=1x -parallel=2
	$(GO) test ./internal/sets -run='^$$' -fuzz=FuzzParseValue -fuzztime=$(FUZZ_TIME) -fuzzminimizetime=1x -parallel=2
	$(GO) test ./internal/enrichment -run='^$$' -fuzz=FuzzParse -fuzztime=$(FUZZ_TIME) -fuzzminimizetime=1x -parallel=2
	$(GO) test ./internal/useragent -run='^$$' -fuzz=FuzzAnalyze -fuzztime=$(FUZZ_TIME) -fuzzminimizetime=1x -parallel=2
	$(GO) test ./internal/area -run='^$$' -fuzz=FuzzReadGeoJSON -fuzztime=$(FUZZ_TIME) -fuzzminimizetime=1x -parallel=2

# The benchmarks of one decision over ten typical rules, alone, after a rule
# on a set of 100,000 and of 1,000,000 networks, after two rules on the
# databases as large as GeoLite2 City and ASN, after a rule on the user-agent
# header with the cache of its analysis warm and cold, after a rule on
# 10,000 geofences, and with upstream headers and decision fields: time,
# memory and allocations per decision, and the percentiles of the time of
# each, from one goroutine and from many at once. Then the lookups in those
# sets, areas and databases, the memory per entry of each type of set and per
# vertex of the areas, and the reading of a set of one million entries, of
# large GeoJSON documents and of those databases, with the memory of one copy
# and the peak during repeated reads; and the analysis of a user-agent
# header with the cache cold and warm, from one goroutine and from many, of
# the slowest headers, and the memory of the cache; and the custom metrics:
# the hand-over of a decision to their queue, the work of a worker for a
# metric of 1, 5 and 10 labels, a scrape of many series, and the memory of a
# series and of a queued decision. One package at a time (-p 1), so that
# their times do not mix.
bench:
	$(GO) test -p 1 ./internal/engine ./internal/sets ./internal/area ./internal/enrichment ./internal/useragent ./internal/source ./internal/custommetrics -run='^$$' -bench=. -benchmem -benchtime=$(BENCH_TIME) -count=1

# Runs tessera in Docker with Envoy and a test upstream, as make test-e2e
# does, with the representative configuration of
# internal/e2e/testdata/load.yaml, and sends requests through Envoy from a
# load generator in a container (internal/e2e/loadgen): at several rates,
# then during a refresh of a set and of both databases, then the same with
# GOMEMLIMIT, three runs each. It reports the time of a decision, of the call
# to tessera as Envoy measures it and of a request, the CPU of tessera, and
# its memory at rest, under load and at the peak of the refresh. The LOAD_*
# environment variables of TestLoad change the rates, the durations, the
# runs and GOMEMLIMIT.
bench-load:
	$(GO) test -tags e2e,load -count=1 -v -timeout 90m -run '^TestLoad$$' ./internal/e2e

mod-check:
	$(GO) mod tidy -diff

check: fmt-check mod-check vet test build

vuln:
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

workflows-check:
	$(GO) run github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION) -shellcheck= .github/workflows/*.yml

workflows-audit:
	@command -v $(UVX) >/dev/null 2>&1 || { echo "make workflows-audit: $(UVX) not found; install uv from https://docs.astral.sh/uv/" >&2; exit 1; }
	$(UVX) zizmor@$(ZIZMOR_VERSION) --offline .

# THIRD_PARTY_LICENSES holds the license of the Go standard library, then, for
# each module linked into the binary on any of LICENSES_PLATFORMS, the license
# files that go-licenses finds for the packages of the binary, with the
# licenses it identifies in each, and the other license files (LICENSE*,
# LICENCE*, COPYING*, UNLICENSE*) and the NOTICE files next to them, which
# NOTICE points to. make licenses fails when a module has no license file and
# when go-licenses takes another file, such as a README, for a license. The
# file names modules and files, never versions or URLs: a new version of a
# module changes it only when it changes one of those texts. go-licenses is
# built once per version into .cache/tools/, not run with go run, which
# would build it for the GOOS and GOARCH of each report; it runs with the Go
# toolchain of go.mod, whose GOROOT tells it which packages are the standard
# library.
define LICENSES_HEADER
Third-party licenses of tessera

The tessera binaries and container images include the Go standard library and
runtime and the Go modules below. For each of them, this file reproduces the
license files that cover the packages that tessera uses, with the licenses
that google/go-licenses identifies in each file, and the other license files
and the NOTICE files next to them. The texts prevail over the license names.

make licenses writes this file from the tessera repository: do not edit it.
endef
export LICENSES_HEADER

# Reads the modules that go list prints, the license files that go-licenses
# reports, for every platform, and the files next to them (extra), and prints
# one line for each file: the module path, the path of the file in the module,
# its absolute path and the names of its licenses, empty for an extra file.
define LICENSES_AWK
$$1 == "module" { dir[$$2] = $$3 "/"; next }
$$1 == "license" && $$3 == "Unknown" {
	if (!unknown[$$4]++) { print "make licenses: go-licenses finds no license for " $$4 > "/dev/stderr"; failed = 1 }
	next
}
$$1 == "license" && !seen[$$2, $$3]++ {
	base = toupper($$2); sub(/.*\//, "", base)
	if (base !~ /^(UN)?LICEN[SC]E|^COPYING/) { print "make licenses: go-licenses takes " $$2 ", not a license file, for the license of " $$4 > "/dev/stderr"; failed = 1 }
	else if ($$2 in names) names[$$2] = names[$$2] ", " $$3
	else { names[$$2] = $$3; add($$2) }
}
$$1 == "extra" && !($$2 in names) { names[$$2] = ""; add($$2) }
function add(f,   m, n) {
	n = 0
	for (m in dir) if (index(f, dir[m]) == 1 && length(dir[m]) > n) { module[f] = m; n = length(dir[m]) }
	if (n > 0) file[f] = substr(f, n + 1)
	else { print "make licenses: no module holds " f > "/dev/stderr"; failed = 1 }
}
END {
	for (f in module) covered[module[f]] = 1
	for (m in dir) if (!(m in covered)) { print "make licenses: no license file for module " m > "/dev/stderr"; failed = 1 }
	for (f in module) print module[f] "\t" file[f] "\t" f "\t" names[f]
	exit failed
}
endef
export LICENSES_AWK

$(GO_LICENSES):
	GOBIN=$(dir $@) $(GO) install github.com/google/go-licenses/v2@$(GO_LICENSES_VERSION)

licenses: $(GO_LICENSES)
	@set -eu; export LC_ALL=C; tab=$$(printf '\t'); tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	goroot=$$($(GO) env GOROOT); \
	printf '{{range .}}license\t{{.LicensePath}}\t{{.LicenseName}}\t{{.Name}}\n{{end}}' > "$$tmp/report.tpl"; \
	for platform in $(LICENSES_PLATFORMS); do \
		export GOOS=$${platform%/*} GOARCH=$${platform#*/} CGO_ENABLED=0; \
		$(GO) list -deps -f '{{with .Module}}{{if not .Main}}module{{"\t"}}{{.Path}}{{"\t"}}{{.Dir}}{{end}}{{end}}' ./cmd/tessera; \
		PATH="$$goroot/bin:$$PATH" GOROOT="$$goroot" $(GO_LICENSES) report ./cmd/tessera \
			--ignore github.com/gtriggiano/tessera/ --template "$$tmp/report.tpl" 2> "$$tmp/log" \
			|| { cat "$$tmp/log" >&2; exit 1; }; \
	done > "$$tmp/records"; \
	while IFS="$$tab" read -r kind path name package; do \
		if [ "$$kind" = license ] && [ "$$path" != Unknown ]; then \
			find "$${path%/*}" -maxdepth 1 -type f ! -name '*.go' \( -name 'LICEN[SC]E*' -o -name 'COPYING*' \
				-o -name 'UNLICEN[SC]E*' -o -iname 'NOTICE*' \) -exec printf 'extra\t%s\n' {} +; \
		fi; \
	done < "$$tmp/records" > "$$tmp/extra"; \
	awk -F '\t' "$$LICENSES_AWK" "$$tmp/records" "$$tmp/extra" > "$$tmp/unsorted"; \
	sort "$$tmp/unsorted" > "$$tmp/files"; \
	rule=$$(printf '%80s' '' | tr ' ' =); dash=$$(printf '%80s' '' | tr ' ' -); \
	{ \
		printf '%s\n' "$$LICENSES_HEADER" "" "$$rule" "Go standard library and runtime" "" "LICENSE (BSD-3-Clause)" "$$dash" ""; \
		awk 1 "$$goroot/LICENSE"; \
		previous=; \
		while IFS="$$tab" read -r module file path names; do \
			if [ "$$module" != "$$previous" ]; then printf '\n%s\n%s\n' "$$rule" "$$module"; previous=$$module; fi; \
			printf '\n%s%s\n%s\n\n' "$$file" "$${names:+ ($$names)}" "$$dash"; \
			awk 1 "$$path"; \
		done < "$$tmp/files"; \
	} > "$$tmp/out"; \
	cp "$$tmp/out" "$(LICENSES_FILE)"

licenses-check: $(GO_LICENSES)
	@set -eu; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	$(MAKE) --no-print-directory licenses LICENSES_FILE="$$tmp/THIRD_PARTY_LICENSES"; \
	if ! cmp -s "$$tmp/THIRD_PARTY_LICENSES" THIRD_PARTY_LICENSES; then \
		diff -u THIRD_PARTY_LICENSES "$$tmp/THIRD_PARTY_LICENSES" || true; \
		echo "make licenses-check: THIRD_PARTY_LICENSES is out of date: run make licenses" >&2; \
		exit 1; \
	fi

# GoReleaser and syft are built once per version into .cache/tools/; GoReleaser
# runs syft from PATH to write the SBOMs of the archives.
$(GORELEASER):
	GOBIN=$(dir $@) $(GO) install github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION)

$(SYFT_DIR)/syft:
	GOBIN=$(SYFT_DIR) $(GO) install github.com/anchore/syft/cmd/syft@$(SYFT_VERSION)

release-check: $(GORELEASER)
	$(GORELEASER) check

release-snapshot: $(GORELEASER) $(SYFT_DIR)/syft
	PATH="$(SYFT_DIR):$$PATH" $(GORELEASER) release --snapshot --clean $(SNAPSHOT_FLAGS)

ci: check fuzz vuln workflows-check licenses-check
	$(MAKE) docs-install
	$(MAKE) docs-audit
	$(MAKE) docs-build
	$(MAKE) docs-check

docs-install:
	$(NPM) --prefix docs ci

docs-audit:
	$(NPM) --prefix docs audit --audit-level=moderate

# The bot names reference is written from the code before VitePress reads the
# pages, with Go (internal/botnames); Git ignores it.
BOT_NAMES_PAGE := docs/reference/bot-names.md

docs-dev:
	$(GO) run ./internal/botnames $(BOT_NAMES_PAGE)
	$(NPM) --prefix docs run docs:dev

docs-build:
	$(GO) run ./internal/botnames $(BOT_NAMES_PAGE)
	$(NPM) --prefix docs run docs:build

docs-check:
	$(NPM) --prefix docs run docs:check

docs-preview:
	$(NPM) --prefix docs run docs:preview
