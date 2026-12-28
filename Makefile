GO ?= go
VERSION ?= $(shell python3 -c 'import json; print(json.load(open("mygo.json"))["version"])')
LDFLAGS := -s -w -X main.version=$(VERSION)
DESKTOP_LDFLAGS := $(LDFLAGS) -X github.com/egoist/mygo.production=1
.DEFAULT_GOAL := build
.PHONY: build cli app dist windows app-icon run bindings frontend frontend-assets frontend-check frontend-typecheck frontend-e2e check-fast e2e-fast e2e-build vet fmt-check verify e2e clean e2e-clean artifacts-check tray-icons channel-check

APP_ICON_NAME := aicat
APP_ICON_SOURCE := packaging/darwin/$(APP_ICON_NAME).icon
APP_ICON_OUTPUT := build/app-icon

ifeq ($(shell uname -s),Darwin)
# External cgo linking otherwise inherits the Mac build host's deployment target.
export MACOSX_DEPLOYMENT_TARGET := $(shell $(GO) tool link -h 2>&1 | awk '$$1 == "-macos" {getline; print $$NF}' | tr -cd '0-9.')
# Include the deployment target in cgo's cache key as well as the link step.
MACOS_MIN_FLAG := -mmacosx-version-min=$(MACOSX_DEPLOYMENT_TARGET)
export CGO_CFLAGS := $(or $(CGO_CFLAGS),-O2 -g) $(MACOS_MIN_FLAG) -Werror=unguarded-availability-new
export CGO_CXXFLAGS := $(or $(CGO_CXXFLAGS),-O2 -g) $(MACOS_MIN_FLAG) -Werror=unguarded-availability-new
export CGO_LDFLAGS := $(or $(CGO_LDFLAGS),-O2 -g) $(MACOS_MIN_FLAG)
endif

build/go.mod:
	@mkdir -p build
	@printf 'module aicat-build-artifacts\n' > $@

bindings cli check-fast e2e-fast: | build/go.mod
build cli app dist run verify e2e-build e2e-fast: | e2e-clean

assets/tray-motion.json: assets/logo.svg scripts/icon/gen.go scripts/icon/tail.go | build/go.mod
	$(GO) run ./scripts/icon/*.go tray-motion assets/logo.svg assets

tray-icons: assets/tray-motion.json
	@test -f assets/tray.png -a -f assets/tray-active.png -a -f assets/tray-active.svg -a -f assets/tray-motion.png || $(GO) run ./scripts/icon/*.go tray-motion assets/logo.svg assets

ui/node_modules/.aicat-install: ui/package.json ui/package-lock.json
	npm --prefix ui ci --ignore-scripts
	@touch $@

bindings: tray-icons
	$(GO) tool mygo generate

frontend-assets: ui/node_modules/.aicat-install
	npm --prefix ui run build

frontend-typecheck: ui/node_modules/.aicat-install bindings
	npm --prefix ui run check

frontend: frontend-typecheck
	npm --prefix ui run build:assets

frontend-e2e: frontend-typecheck
	npm --prefix ui run build:e2e

bin/channel-host/.ready: runtime/channel-host/prepare.mjs runtime/channel-host/bun.json runtime/channel-host/shim/sdk.mjs runtime/channel-host/shim/text.mjs runtime/channel-host/shim/package.json
	node runtime/channel-host/prepare.mjs

build: tray-icons frontend bin/channel-host/.ready
	@mkdir -p bin
	$(GO) build -tags aicat_embed,mygo_noinspector -trimpath -ldflags "$(DESKTOP_LDFLAGS)" -o bin/aicat ./cmd/aicat

cli: bin/channel-host/.ready
	@mkdir -p bin
	CGO_ENABLED=0 $(GO) build -tags nogui -trimpath -ldflags "$(LDFLAGS)" -o bin/aicat-cli ./cmd/aicat

app-icon:
	@mkdir -p "$(APP_ICON_OUTPUT)"
	xcrun actool "$(APP_ICON_SOURCE)" \
		--compile "$(APP_ICON_OUTPUT)" \
		--platform macosx \
		--minimum-deployment-target "$(MACOSX_DEPLOYMENT_TARGET)" \
		--app-icon "$(APP_ICON_NAME)" \
		--standalone-icon-behavior all \
		--output-partial-info-plist "$(APP_ICON_OUTPUT)/partial.plist" \
		--output-format human-readable-text \
		--notices \
		--warnings

# Manual embed is supported by MyGo. Local bundles remain unsigned;
# its CLI packager would add signing and distribution artifacts.
app: build app-icon
	@mkdir -p "build/desktop/aicat.app/Contents/MacOS" "build/desktop/aicat.app/Contents/Resources"
	cp bin/aicat "build/desktop/aicat.app/Contents/MacOS/aicat.next"
	mv -f "build/desktop/aicat.app/Contents/MacOS/aicat.next" "build/desktop/aicat.app/Contents/MacOS/aicat"
	cp "$(APP_ICON_OUTPUT)/$(APP_ICON_NAME).icns" "build/desktop/aicat.app/Contents/Resources/$(APP_ICON_NAME).icns"
	cp "$(APP_ICON_OUTPUT)/Assets.car" "build/desktop/aicat.app/Contents/Resources/Assets.car"
	rm -rf "build/desktop/aicat.app/Contents/Resources/channel-host"
	cp -R bin/channel-host "build/desktop/aicat.app/Contents/Resources/channel-host"
	python3 scripts/release-macos.py bundle-info --version "$(VERSION)" build/desktop/aicat.app

dist: tray-icons
	@case "$(MYGO_BUILD_FLAGS)" in *windows/*) echo 'Use make windows (WINDOWS_BUILD_FLAGS="--arch arm64" for ARM64) to package the matching Windows runtime'; exit 1;; esac
	$(GO) tool mygo build -version "$(VERSION)" $(MYGO_BUILD_FLAGS)

windows:
	python3 scripts/build-windows.py $(WINDOWS_BUILD_FLAGS)

run: frontend bin/channel-host/.ready
	$(GO) build -tags aicat_embed -ldflags "$(LDFLAGS)" -o bin/aicat-dev ./cmd/aicat
	bin/aicat-dev

vet: bindings
	$(GO) vet ./...

fmt-check:
	@test -z "$$(gofmt -l $$(rg --files cmd internal ui assets scripts/icon -g '*.go' -g '!node_modules'))" || { echo 'Run gofmt on Go sources'; exit 1; }

frontend-check: frontend-typecheck channel-check
	npm --prefix ui run lint:translations
	npm --prefix ui run format:check
	@for script in e2e/*.cjs e2e/lib/*.cjs e2e/fixtures/*.cjs e2e/suites/*/*.cjs; do node --check "$$script" || exit 1; done
	node --test e2e/cli-env.test.cjs
	python3 -m py_compile e2e/prototype.py

.PHONY: lint-mini-message lint-room-instructions
lint-mini-message:
	python3 e2e/mini-message-check.py

lint-room-instructions:
	$(GO) test -count=1 ./internal/agent -run '^Test(RoomInstruction|HostMCP)Boundary$$'

verify: lint-mini-message frontend-check fmt-check vet build cli app
	$(GO) test ./...
	bin/aicat-cli --version
	bin/aicat-cli serve --help
	python3 e2e/build.py
	python3 e2e/release-macos-check.py
	python3 e2e/artifacts-check.py

check-fast: lint-mini-message
	$(GO) test ./...
	$(GO) vet ./...
	npm --prefix ui run check
	npm --prefix ui run lint:translations

ui/dist-e2e/index.html: ui/node_modules/.aicat-install
	npm --prefix ui run build:e2e

.PHONY: test-prompt prompt-build
test-prompt: lint-room-instructions | build/go.mod
	node --test e2e/prompt.test.cjs
	node e2e/prompt.cjs

prompt-build: ui/dist-e2e/index.html
e2e-fast prompt-build: bin/channel-host/.ready
	@mkdir -p bin
	$(GO) build -tags e2e -trimpath -ldflags "$(DESKTOP_LDFLAGS)" -o bin/aicat-e2e ./cmd/aicat

e2e-build: frontend-e2e bin/channel-host/.ready
	@mkdir -p bin
	$(GO) build -race -tags e2e -trimpath -ldflags "$(DESKTOP_LDFLAGS)" -o bin/aicat-e2e ./cmd/aicat
	$(GO) build -race -tags nogui,e2e -trimpath -ldflags "$(LDFLAGS)" -o bin/aicat-cli-e2e ./cmd/aicat
	$(GO) build -race -tags e2e -trimpath -ldflags "$(LDFLAGS)" -o bin/install-plugin-e2e ./e2e/install-plugin.go
	$(GO) build -race -tags e2e -trimpath -o bin/websocket-e2e ./e2e/websocket.go

e2e: e2e-build
	python3 e2e/prototype.py --background --binary bin/aicat-e2e

e2e-clean:
	python3 e2e/artifacts.py prune

artifacts-check:
	python3 e2e/artifacts-check.py

clean:
	rm -rf build bin .mygo ui/dist ui/dist-e2e

channel-check:
	node --check runtime/channel-host/prepare.mjs
	node --check runtime/channel-host/shim/sdk.mjs
	node --check runtime/channel-host/shim/text.mjs
