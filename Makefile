.PHONY: dev build test vet icon install clean

APP_NAME := use-ai
BUILD_DIR := build/bin
INSTALL_NAME := UseAI.app

# Development mode with hot reload
dev:
	wails dev

# First valid codesigning identity, or "-" (a local signature without one).
SIGN_IDENTITY := $(shell security find-identity -v -p codesigning 2>/dev/null | awk 'NR==1 && $$2 ~ /^[0-9A-F]{40}$$/ {print $$2}')
ifeq ($(SIGN_IDENTITY),)
SIGN_IDENTITY := -
endif

APP := $(BUILD_DIR)/$(APP_NAME).app

# Build the .app bundle, with the Claude Code status line helper inside it.
# Adding a file breaks the signature, so signing comes last.
build:
	wails build
	go build -o "$(APP)/Contents/MacOS/use-ai-statusline" ./cmd/use-ai-statusline
	codesign --force --deep --sign "$(SIGN_IDENTITY)" "$(APP)"

# Run all tests
test:
	go test ./...

vet:
	go vet ./...

# Regenerate build/appicon.png
icon:
	go run ./tools/icon

# Build and install to /Applications as "UseAI.app"
install: build
	rm -rf "/Applications/$(INSTALL_NAME)"
	rm -rf "/Applications/Use Claude.app"
	cp -r "$(APP)" "/Applications/$(INSTALL_NAME)"
	@echo "Installed /Applications/$(INSTALL_NAME)"

clean:
	rm -rf $(BUILD_DIR)
