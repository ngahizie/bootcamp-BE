SHELL := /bin/sh

.PHONY: run test vet fmt build migrate-up migrate-down seed uat vuln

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

# UAT backend end-to-end terhadap server lokal (DB dummy berisi hasil seed).
# Jalankan server lebih dulu (`make run`) lalu `BASE_URL=http://localhost:8080 make uat`.
uat:
	bash scripts/uat.sh

vuln:
	govulncheck ./...
