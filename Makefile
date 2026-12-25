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

# 一指令運行環境（infra/scripts/infralens.sh）
.PHONY: bootstrap upgrade shutdown start stop restart status

bootstrap:
	infra/scripts/infralens.sh bootstrap

upgrade:
	infra/scripts/infralens.sh upgrade $(TAG)

shutdown:
	infra/scripts/infralens.sh shutdown

start:
	infra/scripts/infralens.sh start

stop:
	infra/scripts/infralens.sh stop

restart:
	infra/scripts/infralens.sh restart

status:
	infra/scripts/infralens.sh status
