.PHONY: build test run tidy release

VERSION ?= 1.0.0
LDFLAGS := -s -w -X github.com/wickford/slackarr/internal/cli.version=$(VERSION)

build:
	go build -trimpath -ldflags="$(LDFLAGS)" -o slackarr ./cmd/slackarr

release:
	./build.sh

test:
	go test ./...

run: build
	./slackarr

tidy:
	go mod tidy
