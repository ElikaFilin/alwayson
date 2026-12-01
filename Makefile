GO      ?= go
BIN     ?= bin/alwayson
PKG     ?= ./...
ARGS    ?=

.PHONY: all build run test vet lint tidy clean

all: tidy vet test build

build:
	@mkdir -p $(dir $(BIN))
	$(GO) build -o $(BIN) ./cmd/alwayson

run: build
	./$(BIN) $(ARGS)

test:
	$(GO) test $(PKG)

vet:
	$(GO) vet $(PKG)

lint: vet

tidy:
	$(GO) mod tidy

clean:
	rm -rf bin/
