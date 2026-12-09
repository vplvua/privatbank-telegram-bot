ENV_FILE ?= .env
IMAGE ?= privatbank-telegram-bot

.PHONY: test lint run docker-build docker-run

test:
	go test ./...

lint:
	go vet ./...
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

run:
	set -a; . ./$(ENV_FILE); set +a; go run ./cmd/bot

docker-build:
	docker build -t $(IMAGE) .

docker-run: docker-build
	docker run --rm --env-file $(ENV_FILE) $(IMAGE)
