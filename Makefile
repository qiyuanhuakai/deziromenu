# DeziroMenu Makefile (multi-arch: Windows amd64/arm64 with PE icons & Authenticode signing, Linux amd64/arm64; no portable release)
# Native UI builds MUST use -tags mygo_nowebview (zero WebView2 / WebKitGTK).
# Windows GUI builds MUST include -H=windowsgui so launching deziromenu.exe never flashes a console window.

GO ?= go
VERSION ?= $(shell go run ./scripts/version.go)
BUILD_TAGS ?= mygo_nowebview
BIN_DIR ?= bin
LDFLAGS ?= -s -w -X main.version=$(VERSION)
WIN_GUI_LDFLAGS ?= -s -w -H=windowsgui -X main.version=$(VERSION)

.PHONY: all winres verify-winres sign-windows build build-gui build-engine build-cli build-worker build-extractor build-seekfs \
        build-windows-amd64 build-windows-arm64 build-linux-amd64-headless build-linux-arm64-headless \
        test test-race vet clean

all: build

winres:
	$(GO) run ./scripts/gen_winres.go -version $(VERSION)

verify-winres:
	$(GO) run ./scripts/verify_winres.go -arch amd64 $(BIN_DIR)/windows-amd64/*.exe
	$(GO) run ./scripts/verify_winres.go -arch arm64 $(BIN_DIR)/windows-arm64/*.exe

sign-windows:
	pwsh -NoProfile -File ./scripts/sign-windows.ps1 -Paths $(BIN_DIR)/windows-amd64
	pwsh -NoProfile -File ./scripts/sign-windows.ps1 -Paths $(BIN_DIR)/windows-arm64

build: build-gui build-engine build-cli build-worker $(if $(filter windows,$(shell $(GO) env GOOS)),build-seekfs,build-extractor)

build-gui:
	$(GO) build -tags $(BUILD_TAGS) -trimpath -ldflags "$(if $(filter windows,$(shell $(GO) env GOOS)),$(WIN_GUI_LDFLAGS),$(LDFLAGS))" -o $(BIN_DIR)/deziromenu$(shell $(GO) env GOEXE) ./cmd/deziromenu

build-engine:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/deziromenud$(shell $(GO) env GOEXE) ./cmd/deziromenud

build-cli:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/deziromenuctl$(shell $(GO) env GOEXE) ./cmd/deziromenuctl

build-worker:
	$(GO) build -tags moeluanojit -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/deziromenu-worker$(shell $(GO) env GOEXE) ./cmd/deziromenu-worker

build-extractor:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/deziromenu-extractor$(shell $(GO) env GOEXE) ./cmd/deziromenu-extractor

build-seekfs:
	$(GO) run ./scripts/build_seekfs.go -arch $(shell $(GO) env GOARCH) -out $(BIN_DIR)/seekfs.exe

build-windows-amd64:
	GOOS=windows GOARCH=amd64 $(GO) build -tags $(BUILD_TAGS) -trimpath -ldflags "$(WIN_GUI_LDFLAGS)" -o $(BIN_DIR)/windows-amd64/deziromenu.exe ./cmd/deziromenu
	GOOS=windows GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/windows-amd64/deziromenud.exe ./cmd/deziromenud
	GOOS=windows GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/windows-amd64/deziromenuctl.exe ./cmd/deziromenuctl
	GOOS=windows GOARCH=amd64 $(GO) build -tags moeluanojit -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/windows-amd64/deziromenu-worker.exe ./cmd/deziromenu-worker
	$(GO) run ./scripts/build_seekfs.go -arch amd64 -out $(BIN_DIR)/windows-amd64/seekfs.exe

build-windows-arm64:
	GOOS=windows GOARCH=arm64 $(GO) build -tags $(BUILD_TAGS) -trimpath -ldflags "$(WIN_GUI_LDFLAGS)" -o $(BIN_DIR)/windows-arm64/deziromenu.exe ./cmd/deziromenu
	GOOS=windows GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/windows-arm64/deziromenud.exe ./cmd/deziromenud
	GOOS=windows GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/windows-arm64/deziromenuctl.exe ./cmd/deziromenuctl
	GOOS=windows GOARCH=arm64 $(GO) build -tags moeluanojit -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/windows-arm64/deziromenu-worker.exe ./cmd/deziromenu-worker
	$(GO) run ./scripts/build_seekfs.go -arch arm64 -out $(BIN_DIR)/windows-arm64/seekfs.exe

build-linux-amd64-headless:
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/linux-amd64/deziromenud ./cmd/deziromenud
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/linux-amd64/deziromenuctl ./cmd/deziromenuctl
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -tags moeluanojit -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/linux-amd64/deziromenu-worker ./cmd/deziromenu-worker
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/linux-amd64/deziromenu-extractor ./cmd/deziromenu-extractor

build-linux-arm64-headless:
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/linux-arm64/deziromenud ./cmd/deziromenud
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/linux-arm64/deziromenuctl ./cmd/deziromenuctl
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -tags moeluanojit -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/linux-arm64/deziromenu-worker ./cmd/deziromenu-worker
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/linux-arm64/deziromenu-extractor ./cmd/deziromenu-extractor

test:
	$(GO) test -tags $(BUILD_TAGS) ./...

test-race:
	$(GO) test -race -tags $(BUILD_TAGS) ./...

vet:
	$(GO) vet -tags $(BUILD_TAGS) ./...

clean:
	rm -rf $(BIN_DIR)
