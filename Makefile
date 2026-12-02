.PHONY: build test vet run docker image

build:
	go build -o bin/displayd ./cmd/displayd

test:
	go test ./...

vet:
	go vet ./...

# Run against a local copy of the example config.
run:
	DISPLAYS_CONFIG=config.example.json go run ./cmd/displayd -listen :8080

image:
	docker buildx build --platform linux/amd64 -t ghcr.io/csubj/displays:dev --load .
