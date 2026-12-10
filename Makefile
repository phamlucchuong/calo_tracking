
-include backend/.env

SHELL 		    := /bin/bash
MIGRATE         := migrate
MIGRATIONS_DIR  := backend/migrations
DB_URL          := postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@localhost:$(POSTGRESQL_PORT)/$(POSTGRES_DB)?sslmode=disable
MIGRATE_CMD     := $(MIGRATE) -path $(MIGRATIONS_DIR) -database "$(DB_URL)"
NAME	?= feature_default_name
FILES 			:= dto.go model.go handler.go service.go repository.go repository_gorm.go

init:
	@echo "Initializing the project..."
	@echo "Loading environment variables from backend/.env"
	@echo "Environment variables loaded."
	bash scripts/bootstrap.sh

.PHONY: gen-feature
gen-feature:
	@echo "Generating feature resources: $(NAME)"
	@mkdir -p backend/internal/features/$(NAME)
	@for file in $(FILES); do \
		echo "package $(NAME)" > backend/internal/features/$(NAME)/$$file; \
	done
	@echo "Created package $(NAME) files successfully."

dc-up:
	docker compose -f docker-compose.yaml up -d

dc-down:
	docker compose -f docker-compose.yaml down

dc-restart:
	docker compose -f docker-compose.yaml down
	docker compose -f docker-compose.yaml up -d

dc-logs:
	docker compose -f docker-compose.yaml logs -f

dc-ps:
	docker compose -f docker-compose.yaml ps

dc-build:
	docker compose -f docker-compose.yaml build

deploy-prod:
	bash scripts/deploy.sh

deploy-check:
	bash scripts/deploy.sh --check-only

prod-config:
	docker compose -f docker-compose.prod.yaml config > /dev/null

prod-build:
	docker compose -f docker-compose.prod.yaml build

prod-ps:
	docker compose -f docker-compose.prod.yaml ps

prod-logs:
	docker compose -f docker-compose.prod.yaml logs -f

backup:
	bash scripts/backup.sh

run-be:
	cd backend && go run ./cmd/server/main.go

mcp-init:
	cd mcp-server && python3 -m venv .venv && .venv/bin/pip install -e ".[dev]"

mcp-dev:
	cd mcp-server && .venv/bin/uvicorn app.main:app --host 0.0.0.0 --port 8001 --reload

mcp-test:
	cd mcp-server && .venv/bin/python -m pytest -q

install-migrate:
	go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest

migrate-up:
	$(MIGRATE_CMD) up

migrate-down:
	$(MIGRATE_CMD) down 1

migrate-down-all:
	$(MIGRATE_CMD) down -all

migrate-status:
	$(MIGRATE_CMD) version

migrate-new:
	@if [ -z "$(name)" ]; then \
		read -p "Enter migration name (snake_case): " name; \
	else \
		name=$(name); \
	fi; \
	$(MIGRATE) create -ext sql -dir $(MIGRATIONS_DIR) -seq $$name