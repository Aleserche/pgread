BIN := pgread
PREFIX ?= $(HOME)/.local
VERSION ?= 0.1.0
LDFLAGS := -X github.com/Aleserche/pgread/internal/app.BuildVersion=$(VERSION)

.PHONY: build install test e2e vet clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BIN) ./cmd/pgread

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
