.PHONY: help run build test vet fmt up down logs restart backup restore seed smoke clean

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BIN     := bin/daytrack

help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

build: ## Build the binary into bin/
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/daytrack

run: ## Run locally (expects DATABASE_URL and DAYTRACK_JWT_SECRET in the env)
	go run ./cmd/daytrack

test: ## Run unit tests
	go test ./...

vet: ## go vet
	go vet ./...

fmt: ## Format the source
	gofmt -s -w .

up: ## Build and start the stack
	docker compose up -d --build

down: ## Stop the stack (data volume is kept)
	docker compose down

restart: ## Restart just the app container
	docker compose restart app

logs: ## Tail the app logs
	docker compose logs -f app

backup: ## Dump the database into ./backups
	@mkdir -p backups
	docker compose exec -T db pg_dump -U daytrack -Fc daytrack > backups/daytrack-$$(date +%Y%m%d-%H%M%S).dump
	@echo "wrote backups/daytrack-$$(date +%Y%m%d-%H%M%S).dump"

restore: ## Restore a dump: make restore FILE=backups/daytrack-....dump
	@test -n "$(FILE)" || (echo "usage: make restore FILE=backups/daytrack-....dump" && exit 1)
	docker compose exec -T db pg_restore -U daytrack -d daytrack --clean --if-exists < $(FILE)

seed: ## Fill the account with demo history: make seed PASS=... [DAYS=60]
	@test -n "$(PASS)" || (echo "usage: make seed PASS=<your password> [DAYS=60]" && exit 1)
	python3 scripts/seed_demo.py --base http://localhost:$${DAYTRACK_PORT:-8080} \
		--user $${DAYTRACK_ADMIN_USER:-admin} --password '$(PASS)' --days $${DAYS:-60}

smoke: ## Exercise the API end to end: make smoke PASS=...
	@test -n "$(PASS)" || (echo "usage: make smoke PASS=<your password>" && exit 1)
	BASE=http://localhost:$${DAYTRACK_PORT:-8080} USER=$${DAYTRACK_ADMIN_USER:-admin} \
		PASS='$(PASS)' ./scripts/smoke.sh

clean: ## Remove build output
	rm -rf bin
