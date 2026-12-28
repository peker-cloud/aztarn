# SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Every target delegates to a Go program under tools/, so its logic is tested
# Go code (specs/012-quality-docs-testing/contracts/make-targets.md).
# Feature 011 adds version, changelog, build, image, package, sbom, assets,
# release, reproduce and dev.

GO ?= go
BUILD := build
EXE := $(shell $(GO) env GOEXE)

# Variables (see the contract for their meaning).
STRICT ?= 0
STRICT_REQ ?= 0
SUITES ?=
RUN ?=
FUZZTIME ?= 60s
FUZZ ?= .
BENCH_PROFILE ?= reference
BENCH_REGRESSION ?= 10
BENCH_DENSITY ?= 0.10
BENCH_BASELINE ?=
CASE ?=
PAGE ?=
export STRICT STRICT_REQ SUITES RUN FUZZTIME FUZZ BENCH_PROFILE BENCH_REGRESSION BENCH_DENSITY BENCH_BASELINE
export AZTARN_TEST_PG_DSN AZTARN_PG_BIN AZTARN_CHROME GOVULNDB

SUITE_NAMES := unit golden storage integration e2e security

# tool builds and runs tools/<name> with arguments, or reports that the tool
# is not implemented yet and fails. It builds first because `go run` turns
# every non-zero exit into 1, and the tools' exit codes carry meaning (for
# example 3 = regression only for bench).
define tool
	@if [ -f tools/$(1)/main.go ]; then \
		$(GO) build -o $(BUILD)/tools/$(1)$(EXE) ./tools/$(1) && $(BUILD)/tools/$(1)$(EXE) $(2); \
	else \
		echo "make: tools/$(1) is not implemented yet" >&2; exit 1; \
	fi
endef

.PHONY: help doctor test $(addprefix test-,$(SUITE_NAMES)) test-race test-quickstart \
	check fuzz bench bench-micro bench-system golden-add docs docs-gen docs-translated \
	docs-links-external screenshots pull-test-images proto clean

help:
	@echo "Targets: doctor test test-<suite> test-race test-quickstart check fuzz"
	@echo "         bench bench-micro bench-system golden-add docs docs-gen"
	@echo "         docs-translated docs-links-external screenshots pull-test-images proto clean"
	@echo "Suites:  $(SUITE_NAMES)"

$(BUILD):
	@mkdir -p $(BUILD)

doctor:
	$(call tool,doctor,)

test: | $(BUILD)
	$(call tool,testrun,)

$(addprefix test-,$(SUITE_NAMES)): test-%: | $(BUILD)
	$(call tool,testrun,-suites $*)

test-race: | $(BUILD)
	$(call tool,testrun,-suites unit -race)

test-quickstart:
	$(call tool,quickstarttest,)

check: | $(BUILD)
	$(call tool,check,)

fuzz:
	$(call tool,fuzzall,)

bench: | $(BUILD)
	$(call tool,bench,all)

bench-micro: | $(BUILD)
	$(call tool,bench,micro)

bench-system: | $(BUILD)
	$(call tool,bench,system)

golden-add:
	@test -n "$(CASE)" || { echo "make: set CASE=<dir>" >&2; exit 1; }
	$(call tool,goldenadd,$(CASE) $(STAGES))

docs: docs-gen | $(BUILD)
	$(call tool,docsite,)

docs-gen:
	$(call tool,docgen,)

docs-translated:
	@test -n "$(PAGE)" || { echo "make: set PAGE=<path>" >&2; exit 1; }
	$(call tool,check,translated $(PAGE))

docs-links-external:
	$(call tool,check,links-external)

screenshots:
	$(call tool,screenshots,)

pull-test-images:
	$(call tool,doctor,pull-test-images)

proto: | $(BUILD)
	$(call tool,protogen,)

clean:
	rm -rf $(BUILD)
