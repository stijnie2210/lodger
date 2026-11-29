.PHONY: build web test vulncheck dist dev-api dev-web clean

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
PLATFORMS := darwin/arm64 darwin/amd64 linux/amd64 linux/arm64

build: web
	go build -ldflags "$(LDFLAGS)" -o lodger ./cmd/lodger

web:
	cd web && npm ci && npm run build
	touch web/dist/.gitkeep

test:
	go test ./...
	cd web && npm run typecheck

vulncheck:
	./scripts/vulncheck.sh

dist: web
	mkdir -p dist/stage
	for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; name=lodger-$(VERSION)-$$os-$$arch; \
		mkdir -p dist/stage/$$name && \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/stage/$$name/lodger ./cmd/lodger && \
		cp LICENSE README.md dist/stage/$$name/ && \
		tar -C dist/stage -czf dist/$$name.tar.gz $$name || exit 1; \
	done
	cd dist && shasum -a 256 lodger-$(VERSION)-*.tar.gz > SHA256SUMS

dev-api:
	go run ./cmd/lodger -demo

dev-web:
	cd web && npm run dev

clean:
	rm -f lodger
	rm -rf dist
	find web/dist -mindepth 1 ! -name .gitkeep -delete
