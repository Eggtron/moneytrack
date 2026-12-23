.PHONY: build web test dev

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o moneytrack .

web:
	cd web && npm ci && npm run build

test:
	go vet . ./internal/...
	go test -race ./internal/...

# Backend on :8080. Run `npm run dev` in web/ for the frontend with live reload.
dev:
	go run .
