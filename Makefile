.PHONY: gen css test build run docker-up docker-down

gen:
	templ generate

css:
	npm run css:build

test: gen css
	go test -v ./...

build: gen css
	go build -o bin/famframe ./cmd/famframe

run: gen css
	go run ./cmd/famframe

docker-up:
	docker compose up -d --build

docker-down:
	docker compose down
