.PHONY: build build-go web test test-integration test-integration-provider test-e2e lint init start stop restart status clean

BINARY := corpit
BUILD_DIR := bin

web:
	cd ./web && bun install && bun run build-only

build: web
	go build -o $(BUILD_DIR)/$(BINARY) ./cmd/corpit

build-go:
	go build -o $(BUILD_DIR)/$(BINARY) ./cmd/corpit

test:
	go test -v -race ./...

test-integration:
	go test -tags=integration -v ./tests/integration/

test-integration-provider:
	CORPIT_INTEGRATION_PROVIDER=1 go test -tags=integration -v ./tests/integration/

test-e2e:
	go test -tags=e2e -v -timeout 120s ./tests/e2e/

lint:
	go vet ./...

init: build
	$(BUILD_DIR)/$(BINARY) init -c configs/example.yaml

start: build
	$(BUILD_DIR)/$(BINARY) start -c configs/example.yaml

stop:
	$(BUILD_DIR)/$(BINARY) stop

restart: build
	$(BUILD_DIR)/$(BINARY) restart -c configs/example.yaml

status:
	$(BUILD_DIR)/$(BINARY) status -c configs/example.yaml

clean:
	rm -rf $(BUILD_DIR)
