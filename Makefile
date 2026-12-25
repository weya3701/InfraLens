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
