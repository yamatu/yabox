.PHONY: dev-backend dev-frontend build-frontend build-backend build test lint clean

build-frontend:
	cd frontend && pnpm install --frozen-lockfile && pnpm build

build-backend:
	cd backend && go build -trimpath -ldflags="-s -w" -o bin/yabox ./cmd/yabox

build: build-frontend build-backend

test:
	cd backend && go test -v ./...

lint:
	cd backend && go vet ./...
	cd frontend && pnpm typecheck

clean:
	rm -rf backend/bin frontend/dist
