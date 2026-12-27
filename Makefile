.PHONY: build web guest desktop test generate docker docker-local
build: web guest
	go mod download
	sh scripts/notices.sh
	CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o bin/tinybox .
	CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o bin/tinyboxctl ./cmd/tinyboxctl
web:
	cd web && npm ci --no-audit --no-fund && npm run build
guest:
	sh scripts/guest.sh
desktop:
	cd desktop && go tool nsgo build -target linux_x64 -installers=false
	mkdir -p dist
	tar -C desktop/dist -czf dist/TinyBox-desktop-linux-amd64.tar.gz TinyBox-$$(awk '/^version:/ {print $$2}' desktop/nsgo.yaml)-linux_x64
test: guest
	buf lint
	go test ./...
	cd desktop && go test ./...
generate:
	ent generate ./internal/store/ent/schema
	buf generate
docker:
	docker build -t tinybox:local .

# Uses the native Linux Go toolchain, without needing Node/Go base images.
docker-local: build
	CGO_ENABLED=0 go test ./...
	sh scripts/docker-local.sh
