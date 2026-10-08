# edisplay: server (Go) + firmware (PlatformIO)

SERVER := server
BIN    := $(SERVER)/bin/edisplayd
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: help build test test-ops check-private vet run check docker preview deploy install fw-build fw-esp32s3 fw-esp8266 fw-publish clean

help:
	@grep -E '^[a-z0-9-]+:.*##' $(MAKEFILE_LIST) | sed 's/:.*##/\t/' | column -t -s "$$(printf '\t')"

build: ## build the server (edisplayd) and the publisher (edisp)
	cd $(SERVER) && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/edisplayd ./cmd/edisplayd
	cd $(SERVER) && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/edisp ./cmd/edisp

install: build ## link edisp into ~/.local/bin
	mkdir -p $(HOME)/.local/bin && ln -sf $(CURDIR)/$(SERVER)/bin/edisp $(HOME)/.local/bin/edisp

deploy: ## build the arm64 image and (re)start it on the server (see deploy/deploy.sh)
	deploy/deploy.sh

test: ## run all server tests with the race detector
	cd $(SERVER) && go vet ./... && go test -race -count=1 ./...

test-ops: ## run the deploy tooling tests
	python3 ops/scribe-beta/test_deploy_tools.py && python3 ops/scribe-beta/test_prepare_env.py

check-private: ## fail if a value from your .env appears in a tracked file (run before pushing)
	python3 ops/check_private_data.py

run: build ## run the server with the demo config (fake data) on :8080
	cd $(SERVER) && ./bin/edisplayd -config config.example.yaml

check: build ## validate a config: make check CONFIG=path
	cd $(SERVER) && ./bin/edisplayd -check -config $(or $(CONFIG),config.example.yaml)

preview: ## write PNGs of the demo layouts to /tmp/edisplay-preview
	mkdir -p /tmp/edisplay-preview && cd $(SERVER) && EDISPLAY_DUMP=/tmp/edisplay-preview go test ./internal/render -run TestDump -count=1

docker: ## build the container image
	docker build -t edisplay:$(VERSION) --build-arg VERSION=$(VERSION) $(SERVER)

fw-build: fw-esp32s3 fw-esp8266 ## compile both firmware targets

fw-esp32s3: ## compile the ESP32-S3 firmware
	cd firmware && pio run -e esp32s3

fw-esp8266: ## compile the ESP8266 (D1 mini) firmware
	cd firmware && pio run -e esp8266

fw-publish: ## upload a built firmware for OTA: make fw-publish ENV=esp8266
	@test -n "$(ENV)" || { echo "usage: make fw-publish ENV=esp8266|esp32s3"; exit 2; }
	@ver=$$(sed -n 's/.*-DFW_VERSION=\\"\([0-9.]*\)\\".*/\1/p' firmware/platformio.ini | head -1); \
	  test -n "$$ver" || { echo "FW_VERSION not found in platformio.ini"; exit 1; }; \
	  $(SERVER)/bin/edisp firmware $(ENV) $$ver firmware/.pio/build/$(ENV)/firmware.bin

clean:
	rm -rf $(SERVER)/bin firmware/.pio
