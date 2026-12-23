SHELL := /bin/sh

.PHONY: run test vet fmt build migrate-up migrate-down seed vuln

run:
	go run ./cmd/api

test:
	@set -a; if [ -f .env ]; then . ./.env; fi; set +a; go test -race -p 1 ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

build:
	@mkdir -p bin
	go build -o bin/api ./cmd/api

migrate-up:
	@set -a; if [ -f .env ]; then . ./.env; fi; set +a; \
	test -n "$$DATABASE_URL" || { echo "DATABASE_URL is not set" >&2; exit 1; }; \
	migrate -path migrations -database "$$DATABASE_URL" up

migrate-down:
	@set -a; if [ -f .env ]; then . ./.env; fi; set +a; \
	test -n "$$DATABASE_URL" || { echo "DATABASE_URL is not set" >&2; exit 1; }; \
	migrate -path migrations -database "$$DATABASE_URL" down 1

seed:
	go run ./cmd/seed

vuln:
	govulncheck ./...
