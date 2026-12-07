GO ?= python3 scripts/proxy-go.py
VERSION ?= $(shell python3 -c 'import json; print(json.load(open("mygo.json"))["version"])')
LDFLAGS := -s -w -X main.version=$(VERSION)
DESKTOP_LDFLAGS := $(LDFLAGS) -X github.com/egoist/mygo.production=1
.DEFAULT_GOAL := build
.PHONY: build cli app dist app-icon run bindings frontend frontend-assets frontend-check frontend-e2e check-fast e2e-fast e2e-build vet fmt-check verify e2e design-shots clean e2e-clean tray-icons channel-check

APP_ICON_NAME := aicat
APP_ICON_SOURCE := build/darwin/$(APP_ICON_NAME).icon
APP_ICON_OUTPUT := build/app-icon

assets/tray-motion.json: assets/logo.svg build/icon/gen.go build/icon/tail.go
	$(GO) run ./build/icon/*.go tray-motion assets/logo.svg assets

tray-icons: assets/tray-motion.json
	@test -f assets/tray.png -a -f assets/tray-active.png -a -f assets/tray-active.svg -a -f assets/tray-motion.png || $(GO) run ./build/icon/*.go tray-motion assets/logo.svg assets

ui/node_modules/.aicat-install: ui/package.json ui/package-lock.json
	npm --prefix ui ci --ignore-scripts
	@touch $@

bindings: tray-icons
	$(GO) tool mygo generate

frontend-assets: ui/node_modules/.aicat-install
	npm --prefix ui run build

frontend: ui/node_modules/.aicat-install bindings
	npm --prefix ui run build

frontend-e2e: ui/node_modules/.aicat-install bindings
	npm --prefix ui run check
	npm --prefix ui run build:e2e

bin/channel-host/.ready: $(wildcard runtime/channel-host/sqlite3mc/*) runtime/channel-host/host.mjs runtime/channel-host/native.mjs runtime/channel-host/validate.mjs runtime/channel-host/prepare.mjs runtime/channel-host/shim/sdk.mjs runtime/channel-host/shim/text.mjs runtime/channel-host/shim/package.json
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
		--minimum-deployment-target 13.0 \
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
	sed 's/@VERSION@/$(VERSION)/g' build/darwin/Info.plist > "build/desktop/aicat.app/Contents/Info.plist"

dist: tray-icons
	$(GO) tool mygo build -version "$(VERSION)" $(MYGO_BUILD_FLAGS)

run: frontend bin/channel-host/.ready
	$(GO) build -tags aicat_embed -ldflags "$(LDFLAGS)" -o bin/aicat-dev ./cmd/aicat
	bin/aicat-dev

vet: bindings
	$(GO) vet ./...

fmt-check:
	@test -z "$$(gofmt -l $$(rg --files cmd internal ui assets -g '*.go' -g '!node_modules'))" || { echo 'Run gofmt on Go sources'; exit 1; }

frontend-check: ui/node_modules/.aicat-install bindings channel-check
	npm --prefix ui run check
	npm --prefix ui run lint:translations
	npm --prefix ui run format:check
	node --check e2e/desktop.cjs
	node --check e2e/design.cjs
	node --check e2e/icons.cjs
	node --check e2e/app-tree.cjs
	node --check e2e/list-selection.cjs
	node --check e2e/traffic-default.cjs
	node --check e2e/system-proxy.cjs
	node --check e2e/tray.cjs
	node --check e2e/tray-assets.cjs
	node --check e2e/tunnel.cjs
	node --check e2e/codex.cjs
	@for script in e2e/*.cjs e2e/fixtures/*.cjs; do node --check "$$script" || exit 1; done
	node --check e2e/design-shots.cjs
	node --check e2e/branding.cjs
	node --check e2e/titlebar-navigation.cjs
	node --check e2e/rooms.cjs
	node --check e2e/messages.cjs
	node --check e2e/wecom.cjs
	node --check e2e/wecom-live.cjs
	node --check e2e/channel-install-failure.cjs
	node --check e2e/extension-lifecycle.cjs
	node --check e2e/settings-navigation.cjs
	node --check e2e/extension-categories.cjs
	node --check e2e/extension-icons.cjs
	python3 -m py_compile e2e/prototype.py runtime/channel-host/sqlite3mc/build.py

verify: frontend-check fmt-check vet build cli app
	$(GO) test ./...
	bin/aicat-cli --version
	bin/aicat-cli serve --help
	python3 e2e/build.py

check-fast:
	$(GO) test ./...
	$(GO) vet ./...
	npm --prefix ui run check
	npm --prefix ui run lint:translations

e2e-fast: bin/channel-host/.ready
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

design-shots:
	node e2e/design-shots.cjs build/design-shots $(SCENES)

e2e-clean:
	python3 e2e/artifacts.py prune

clean: e2e-clean
	rm -rf bin .mygo ui/dist ui/dist-e2e

channel-check:
	node --check runtime/channel-host/host.mjs
	node --check runtime/channel-host/native.mjs
	node --check runtime/channel-host/prepare.mjs
	node --check runtime/channel-host/validate.mjs
	node --check runtime/channel-host/shim/sdk.mjs
	node --check runtime/channel-host/shim/text.mjs
