OUT ?= dist
ARCH ?=
APP := $(OUT)/$(if $(ARCH),$(ARCH)/)Kuri.app
BUILD := /bin/bash scripts/package-macos.sh

export CGO_ENABLED := 1
export MACOSX_DEPLOYMENT_TARGET := 13.0

.PHONY: app test run check package-macos package-all

# Preserve dist/Kuri.app for native development. Explicit architectures are
# always isolated under OUT, even when building both packages on one host.
app:
	$(BUILD) app "$(ARCH)" "$(OUT)"

run: app
	open "$(APP)"

test:
	go test ./...

check:
	go vet ./...
	go test -race -shuffle=on ./...
	@for file in web/*.js; do node --check "$$file" || exit 1; done
	@for file in scripts/*.sh; do bash -n "$$file" || exit 1; done
	@python3 -c 'from pathlib import Path; p=Path("internal/localmodel/qwen.py"); compile(p.read_bytes(),str(p),"exec")'

package-macos:
	$(BUILD) package "$(ARCH)" "$(OUT)"

package-all:
	$(MAKE) package-macos ARCH=arm64
	$(MAKE) package-macos ARCH=amd64
	/bin/bash scripts/collect-macos.sh "$(OUT)"
