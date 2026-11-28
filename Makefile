.PHONY: build web test dev-api dev-web clean

build: web
	go build -o lodger ./cmd/lodger

web:
	cd web && npm ci && npm run build
	touch web/dist/.gitkeep

test:
	go test ./...
	cd web && npm run typecheck

dev-api:
	go run ./cmd/lodger -demo

dev-web:
	cd web && npm run dev

clean:
	rm -f lodger
	find web/dist -mindepth 1 ! -name .gitkeep -delete
