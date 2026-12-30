.PHONY: help test-unit fmt vet install auto-config

CATEGRAF_DIR ?= ../categraf
CONF_DIR ?= conf/input.tencentcloud

help:
	@echo "Targets:"
	@echo "  make test-unit                       Run zero-dependency Go unit tests for ./internal/..."
	@echo "  make fmt                             Format all Go source files with gofmt"
	@echo "  make vet                             Run go vet on ./internal/..."
	@echo "  make auto-config CONF_DIR=...        Auto-detect cloud host & credentials to enable/disable templates"
	@echo "  make install CATEGRAF_DIR=/path/to/categraf"
	@echo "                                       Install inputs/tencentcloud and conf/input.tencentcloud into Categraf"

test-unit:
	go test -race -count=1 -v ./internal/...

fmt:
	gofmt -s -w .

vet:
	go vet ./internal/...

auto-config:
	bash scripts/auto_configure.sh --conf-dir "$(CONF_DIR)"

install:
	bash scripts/install_into_categraf.sh "$(CATEGRAF_DIR)"
