BIN      := bin/burrow
PKG      := github.com/Nick-800/burrow
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT   ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
LDFLAGS  := -s -w -X $(PKG)/internal/cli.Version=$(VERSION) -X $(PKG)/internal/cli.Commit=$(COMMIT)
GOLANGCI ?= golangci-lint

export CGO_ENABLED := 0

.PHONY: build test vet lint check cross clean

build:
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/burrow

test:
	CGO_ENABLED=1 go test -race ./...

vet:
	go vet ./...

lint:
	$(GOLANGCI) run

check: vet test lint

cross:
	GOOS=darwin  GOARCH=arm64 go build -o /dev/null ./...
	GOOS=windows GOARCH=amd64 go build -o /dev/null ./...

clean:
	rm -rf bin dist
