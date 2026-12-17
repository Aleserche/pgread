BIN := pgread
PREFIX ?= $(HOME)/.local

.PHONY: build install test e2e vet clean

build:
	go build -trimpath -o bin/$(BIN) ./cmd/pgread

install: build
	install -Dm755 bin/$(BIN) $(PREFIX)/bin/$(BIN)

test:
	go test ./...

e2e:
	cd e2e && go test ./...

vet:
	go vet ./...

clean:
	rm -rf bin
