.PHONY: build web guest desktop test generate docker
build: web guest
	CGO_ENABLED=0 go build -ldflags='-s -w' -o bin/tinybox .
	CGO_ENABLED=0 go build -ldflags='-s -w' -o bin/tinyboxctl ./cmd/tinyboxctl
web:
	cd web && npm ci --no-audit --no-fund && npm run build && touch dist/.gitkeep
guest:
	sh scripts/guest.sh
desktop:
	cd desktop && go build -o ../bin/tinybox-desktop .
test: guest
	buf lint
	go test ./...
	cd desktop && go test ./...
generate:
	ent generate ./internal/store/ent/schema
	buf generate
docker:
	docker build -t tinybox:local .
