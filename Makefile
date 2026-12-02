# Build, test and install strata (git runs it as "git strata" when it is on PATH).
BIN ?= $(HOME)/.local/bin

build:
	go build -o strata ./cmd/strata

test:
	go test ./...

install:
	go build -o $(BIN)/strata ./cmd/strata

.PHONY: build test install
