.PHONY: setup web build test e2e run

setup:
	npm ci
	go mod download

web:
	npm run build

build: web
	go build -trimpath -o bin/infralens .

test: web
	go vet ./...
	go test ./...

e2e: build
	npm run test:e2e

run: build
	./bin/infralens

.PHONY: db-up db-down db-status db-migrate db-test db-psql db-backup

db-up:
	infra/scripts/db.sh up

db-down:
	infra/scripts/db.sh down

db-status:
	infra/scripts/db.sh status

db-migrate:
	infra/scripts/db.sh migrate

db-test:
	infra/scripts/db.sh test

db-psql:
	infra/scripts/db.sh psql

db-backup:
	infra/scripts/db.sh backup

.PHONY: db-gotest
db-gotest: web
	infra/scripts/db.sh gotest

.PHONY: db-e2e
db-e2e: build
	infra/scripts/db.sh e2e
