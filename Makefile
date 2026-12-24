# Settings come from the environment. A file named .env is read if there is one,
# and its values win over the shell's.
-include .env
export

STATICCHECK := $(if $(wildcard $(HOME)/go/bin/staticcheck),$(HOME)/go/bin/staticcheck,go run honnef.co/go/tools/cmd/staticcheck@2026.2.2)

.PHONY: migrate api notifier bot build fmt test lint check generate loadtest

migrate:
	go run ./cmd/migrate

api:
	go run ./cmd/api

notifier:
	go run ./cmd/notifier

bot:
	go run ./cmd/bot

build:
	go build -o bin/ ./cmd/...

fmt:
	gofmt -w cmd internal migrations

test:
	go test -race ./...

lint:
	@unformatted=$$(gofmt -l cmd internal migrations); \
	if [ -n "$$unformatted" ]; then echo "not formatted, run make fmt:"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	$(STATICCHECK) ./...

check: lint test

generate:
	go tool -modfile=tools/go.mod buf generate
	npm --prefix web run generate

# 500 students, 100 seats: see docs/LOAD_TEST.md.
loadtest:
	loadtest/run.sh
