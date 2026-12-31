.PHONY: fetch fetch-all test vet build clean

fetch:
	./scripts/fetch-mhtml.sh

fetch-all:
	./scripts/fetch-mhtml.sh all

vet: fetch
	go vet ./...

test: fetch
	go test -race -v ./...

build: fetch
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.1.0-dev" -o bin/mhtml-server ./cmd/mhtml-server

clean:
	rm -rf bin dist
