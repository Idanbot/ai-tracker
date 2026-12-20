.PHONY: build test test-go test-web lint lint-go lint-web lint-yaml web-build lighthouse gitleaks docker-build clean

BINARY_HUB := bin/ai-tracker-hub
BINARY_AGENT := bin/ai-tracker-agent
CHROME_PATH ?= $(shell ls -d "$$HOME"/.cache/ms-playwright/chromium-*/chrome-linux64/chrome 2>/dev/null | tail -n 1)
ifeq ($(CHROME_PATH),)
CHROME_PATH := $(shell command -v google-chrome 2>/dev/null || command -v chromium-browser 2>/dev/null || command -v chromium 2>/dev/null)
endif

build:
	go build -o $(BINARY_HUB) ./cmd/hub
	go build -o $(BINARY_AGENT) ./cmd/agent

test: test-go test-web

test-go:
	go vet ./cmd/... ./internal/...
	go test -race -v ./cmd/... ./internal/...

test-web:
	cd web && npm run check && npm test -- --run

lint: lint-go lint-web lint-yaml

lint-go:
	test -z "$$(gofmt -l cmd internal)"
	go vet ./cmd/... ./internal/...
	golangci-lint run ./cmd/... ./internal/...

lint-web:
	cd web && npm run lint && npm run check

lint-yaml:
	yamllint -c .yamllint.yml .github/ config.example.yaml deploy/

web-build:
	cd web && npm run build

lighthouse: build web-build
	@rm -f /tmp/ai-tracker-lh.db /tmp/ai-tracker-lh.db-wal /tmp/ai-tracker-lh.db-shm
	./$(BINARY_HUB) --config config.example.yaml --db /tmp/ai-tracker-lh.db --web-dir web/build --listen 127.0.0.1:18080 --demo-seed & \
	HUB_PID=$$!; \
	trap "kill $$HUB_PID 2>/dev/null || true; rm -f /tmp/ai-tracker-lh.db*" EXIT; \
	for i in $$(seq 1 30); do curl -fsS http://127.0.0.1:18080/healthz >/dev/null 2>&1 && break; sleep 0.2; done; \
	CHROME_PATH=$(CHROME_PATH) npx -y lighthouse http://127.0.0.1:18080 --chrome-flags="--headless=new --no-sandbox --disable-dev-shm-usage" --only-categories=performance,accessibility,best-practices,seo --output=json --output-path=/tmp/lh-mobile.json --quiet; \
	CHROME_PATH=$(CHROME_PATH) npx -y lighthouse http://127.0.0.1:18080 --preset=desktop --chrome-flags="--headless=new --no-sandbox --disable-dev-shm-usage" --only-categories=performance,accessibility,best-practices,seo --output=json --output-path=/tmp/lh-desktop.json --quiet; \
	node -e 'for (const p of ["/tmp/lh-mobile.json","/tmp/lh-desktop.json"]) { const r=require(p); console.log(p, Object.fromEntries(Object.entries(r.categories).map(([k,v])=>[k,Math.round(v.score*100)])), "CLS=" + r.audits["cumulative-layout-shift"].numericValue.toFixed(3)); }'

gitleaks:
	gitleaks detect --source . --verbose --redact

docker-build:
	docker compose -f deploy/docker-compose.yml --env-file .env.example build

clean:
	rm -rf bin/ web/build web/.svelte-kit coverage.* lh-*.json
