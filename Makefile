# DeziroMenu Makefile
# Native UI builds MUST use -tags mygo_nowebview (no WebView2 / WebKitGTK).

GO ?= go
BUILD_TAGS ?= mygo_nowebview
BIN_DIR ?= bin

.PHONY: all build build-gui build-engine build-cli build-extractor build-ntfs-helper build-linux-headless test test-race vet tidy clean

all: build

build: build-gui build-engine build-cli build-extractor build-ntfs-helper

build-gui:
	$(GO) build -tags $(BUILD_TAGS) -o $(BIN_DIR)/deziromenu$(shell $(GO) env GOEXE) ./cmd/deziromenu

build-engine:
	$(GO) build -o $(BIN_DIR)/deziromenud$(shell $(GO) env GOEXE) ./cmd/deziromenud

build-cli:
	$(GO) build -o $(BIN_DIR)/deziromenuctl$(shell $(GO) env GOEXE) ./cmd/deziromenuctl

build-extractor:
	$(GO) build -o $(BIN_DIR)/deziromenu-extractor$(shell $(GO) env GOEXE) ./cmd/deziromenu-extractor

build-ntfs-helper:
	$(GO) build -o $(BIN_DIR)/deziromenu-ntfs-helper$(shell $(GO) env GOEXE) ./cmd/deziromenu-ntfs-helper

build-linux-headless:
	GOOS=linux GOARCH=amd64 $(GO) build -o $(BIN_DIR)/linux-amd64/deziromenud ./cmd/deziromenud
	GOOS=linux GOARCH=amd64 $(GO) build -o $(BIN_DIR)/linux-amd64/deziromenuctl ./cmd/deziromenuctl
	GOOS=linux GOARCH=amd64 $(GO) build -o $(BIN_DIR)/linux-amd64/deziromenu-extractor ./cmd/deziromenu-extractor

test:
	$(GO) test -tags $(BUILD_TAGS) ./...

test-race:
	$(GO) test -race -tags $(BUILD_TAGS) ./...

vet:
	$(GO) vet -tags $(BUILD_TAGS) ./...

clean:
	rm -rf $(BIN_DIR)
