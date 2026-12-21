# cardo-flash: one binary, one SQLite file, one page.
#
# `make check` is what every change must pass; `make release` produces the
# artifacts install.sh downloads. Version and download location are parameters, not hard-coded.

VERSION  ?= 0.2.0
BASE_URL ?=

.PHONY: build test vet fmt check sqlc import-bench release clean

build:
	mkdir -p dist/.stage
	CGO_ENABLED=0 go build -o dist/.stage/cardo-flash ./cmd/cardo-flash

test:
	go test ./... -count=1

# The acceptance import number: 1M synthetic events, 10 s and 200 MB budgets (import_test.go).
import-bench:
	CARDO_FLASH_TEST_IMPORT=1000000 go test ./internal/ingest -run TestImportSyntheticEvents -count=1 -v -timeout 300s

vet:
	go vet ./...

fmt:
	gofmt -l .

check: vet test
	@test -z "$$(gofmt -l .)" || (gofmt -l . && echo "gofmt reported files above" && exit 1)

sqlc:
	sqlc generate

release:
	sh scripts/release.sh $(VERSION) $(BASE_URL)

clean:
	rm -rf dist
