OUT ?= dist
ARCH ?=
APP := $(OUT)/$(if $(ARCH),$(ARCH)/)Kuri.app
BUILD := /bin/bash scripts/package-macos.sh

export CGO_ENABLED := 1
export MACOSX_DEPLOYMENT_TARGET := 13.0

.PHONY: app test run check check-web check-ui package-macos package-all

# Preserve dist/Kuri.app for native development. Explicit architectures are
# always isolated under OUT, even when building both packages on one host.
app:
	$(BUILD) app "$(ARCH)" "$(OUT)"

run: app
	open "$(APP)"

test:
	go test ./...

check: check-web
	go vet ./...
	go test -race -shuffle=on ./...
	@for file in scripts/*.sh; do bash -n "$$file" || exit 1; done

check-web:
	node --experimental-vm-modules scripts/check-web.mjs

check-ui: check-web
	swift internal/gui/testdata/ui/smoke.swift

package-macos:
	$(BUILD) package "$(ARCH)" "$(OUT)"

package-all:
	$(MAKE) package-macos ARCH=arm64
	$(MAKE) package-macos ARCH=amd64
	/bin/bash scripts/collect-macos.sh "$(OUT)"
