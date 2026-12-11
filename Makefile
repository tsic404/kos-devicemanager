# Local entry points for the kos-devicemanager extension package. CI runs the
# targets one step at a time: unit tests, the statement-coverage gate, the
# integration suite and the installable package. Nothing here pushes or
# publishes: the repository is the delivery.

SHELL := /bin/sh
GO ?= go

# Unit tests are the only input to the coverage gate. The integration suite
# under tests/ needs cross-component wiring and is not part of the unit rate.
UNIT_PACKAGES := ./pkg/... ./cmd/...
COVER_PACKAGES := ./pkg/...,./cmd/...
COVERAGE_THRESHOLD ?= 80

.PHONY: all verify lint fmt-check vet test integration cover package clean

all: verify test

fmt-check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt required for:"; echo "$$unformatted"; exit 1; \
	fi

vet:
	$(GO) vet ./...

verify: fmt-check vet

lint: fmt-check vet

test:
	$(GO) test $(UNIT_PACKAGES) -count=1

integration:
	$(GO) test ./tests/... -count=1

# cover measures every own production statement, including zero-hit files, at
# the exact ratio before rounding. Go reports statements, not physical lines.
cover:
	$(GO) test $(UNIT_PACKAGES) -count=1 -coverpkg=$(COVER_PACKAGES) -coverprofile=cover.out
	@awk -v threshold=$(COVERAGE_THRESHOLD) 'NR > 1 { block = $$1; if (!(block in seen) || $$3 > count[block]) count[block] = $$3; statements[block] = $$2; seen[block] = 1 } END { total = 0; covered = 0; for (block in seen) { total += statements[block]; if (count[block] > 0) covered += statements[block] } if (total == 0) { print "coverage gate failed: no statements measured"; exit 1 } printf "unit coverage: %d/%d statements = %.2f%% (threshold %s%%)\n", covered, total, 100 * covered / total, threshold; if (covered * 100 < total * threshold) { print "coverage gate failed"; exit 1 } }' cover.out

package:
	$(GO) run ./cmd/kosdevicemanager -out dist

clean:
	rm -rf dist cover.out
