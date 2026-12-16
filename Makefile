ifeq ($(OS),Windows_NT)
EXE := .exe
else
EXE :=
endif

CLI_BIN := build/bin/ternterm-cli$(EXE)
LDFLAGS := -s -w

.PHONY: all build build-gui build-cli dev test vet typecheck check site icon help

all: build

## build: Build both GUI app (wails) and console CLI (ternterm-cli)
build: build-gui build-cli

## build-gui: Build the Wails desktop binary -> build/bin/ternterm
build-gui:
	wails build

## build-cli: Build the console CLI binary -> build/bin/ternterm-cli
build-cli:
	go build -ldflags="$(LDFLAGS)" -o $(CLI_BIN) ./cmd/ternterm-cli

## dev: Start Wails hot-reload dev server
dev:
	wails dev

## test: Run all Go backend tests
test:
	go test ./...

## vet: Run go vet on all packages
vet:
	go vet ./...

## typecheck: Run TypeScript type-check in frontend/
typecheck:
	cd frontend && npx tsc --noEmit

## check: Run vet, Go tests, and frontend type-check
check: vet test typecheck

## site: Regenerate docs/zh-TW/ and sitemap.xml
site:
	go run ./cmd/gensite

## icon: Regenerate app icons from cmd/genicon
icon:
	go run ./cmd/genicon

## help: Show available make targets
help:
	@echo "Targets:"
	@echo "  make build       - Build GUI (wails) and CLI (ternterm-cli)"
	@echo "  make build-gui   - Build Wails GUI only"
	@echo "  make build-cli   - Build console CLI only ($(CLI_BIN))"
	@echo "  make dev         - Run wails dev"
	@echo "  make test        - Run go test ./..."
	@echo "  make vet         - Run go vet ./..."
	@echo "  make typecheck   - Run frontend tsc --noEmit"
	@echo "  make check       - Run vet, test, and typecheck"
	@echo "  make site        - Regenerate docs/zh-TW/ and sitemap.xml"
	@echo "  make icon        - Regenerate app icons"
