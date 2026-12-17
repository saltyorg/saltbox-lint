SHELL := /bin/bash
.DEFAULT_GOAL := build

GOLANGCI_VERSION := v2.14.0
GORELEASER_VERSION := v2.18.1
GOVULNCHECK_VERSION := v1.8.0
TOOLS := $(CURDIR)/bin/tools
GOLANGCI := $(TOOLS)/golangci-lint-$(GOLANGCI_VERSION)/golangci-lint
GORELEASER := $(TOOLS)/goreleaser-$(GORELEASER_VERSION)/goreleaser
GOVULNCHECK := $(TOOLS)/govulncheck-$(GOVULNCHECK_VERSION)/govulncheck
EXT_STAMP := extension/node_modules/.saltbox-lock-stamp
VERSION ?= dev

.PHONY: tools catalog check format-check build snapshot extension-deps extension-check release-artifacts docs-check docs-update rules-update fuzz-check vulnerability-check annregex-wasm-check

tools: $(GOLANGCI) $(GORELEASER) $(GOVULNCHECK)

$(GOLANGCI):
	GOBIN='$(dir $(GOLANGCI))' go run ./tools/installtool github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)

$(GORELEASER):
	GOBIN='$(dir $(GORELEASER))' go run ./tools/installtool github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION)

$(GOVULNCHECK):
	GOBIN='$(dir $(GOVULNCHECK))' go run ./tools/installtool golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

vulnerability-check: $(GOVULNCHECK)
	go run ./tools/vulncheck '$(GOVULNCHECK)' bin/vulnerability

# Refreshes the tracked embedded catalog through Saltbox's managed Ansible
# wrappers. Ordinary checks, builds, and snapshots use the frozen catalog.
catalog:
	go run ./tools/catalog

format-check:
	@set -o pipefail; files="$$(git ls-files --cached --others --exclude-standard -z -- '*.go' | while IFS= read -r -d '' path; do if [[ -e "$$path" || -L "$$path" ]]; then printf '%s\0' "$$path"; fi; done | xargs -0 -r gofmt -l)" || exit $$?; if [[ -n "$$files" ]]; then printf 'Run gofmt on:\n%s\n' "$$files"; exit 1; fi

$(EXT_STAMP): extension/package-lock.json
	npm --prefix extension ci --ignore-scripts
	touch '$@'

extension-deps: $(EXT_STAMP)

# Gate commands never rewrite sources or module files. Bootstrap tools and Go
# caches may be populated; build/release artifacts live in ignored directories.
extension-check: $(EXT_STAMP)
	npm --prefix extension run build
	npm --prefix extension test
	npm --prefix extension run test:release
	npm --prefix extension run format:check

docs-update:
	go run ./tools/docscheck --platforms-write

rules-update:
	go run ./tools/rule-reference --write

docs-check:
	go run ./tools/rule-reference
	go run ./tools/docscheck --platforms-check
	go run ./tools/docscheck

check: tools format-check extension-check docs-check vulnerability-check
	go run ./tools/gocheck tidy
	go run ./tools/gocheck go vet
	go run ./tools/gocheck '$(GOLANGCI)' run
	go run ./tools/gocheck go test -race
	go -C third_party/nuri test -race . ./internal/grammar ./internal/oniguruma ./internal/tokenizer
	$(GORELEASER) check

# Opt-in qualification: fixed per-target budgets, separate minimizable properties.
# Ordinary go test (and check) already executes every committed seed.
fuzz-check:
	@set -e; for spec in lint:FuzzParseSource lint:FuzzExpressionSpans yamlindex:FuzzSourceCoordinates format:FuzzWhitespaceFixes lint:FuzzStructuralFixes format:FuzzCanonicalFormatting; do \
		package="$${spec%%:*}"; target="$${spec##*:}"; \
		GOMAXPROCS=2 go test "./$$package" -run '^$$' -fuzz "^$$target$$" -fuzztime=10s -parallel=2 -timeout=1m; \
	done

# Opt-in: rebuilds internal/annregex/annregex.wasm in its pinned Docker image
# and fails unless it is bit for bit the committed module. Needs Docker and
# network access; ordinary checks verify the embedded module's recorded hash.
annregex-wasm-check:
	internal/annregex/wasm-build/build.sh --check

build: check
	CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -X main.version=$(VERSION)' -o bin/saltbox-lint .

snapshot: check
	SALTBOX_GORELEASER='$(GORELEASER)' npm --prefix extension run package

# Local artifacts only; stable tag and manifest version must agree.
release-artifacts: check
	SALTBOX_GORELEASER='$(GORELEASER)' npm --prefix extension run package -- --stable
