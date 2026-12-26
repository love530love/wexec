GO      ?= go
LDFLAGS := -s -w
PKG     := ./cmd/wexec
DIST    := dist
PLATFORMS := windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/arm64

.PHONY: all build test vet fmt generate cross dist clean windows-check smoke

all: fmt-check vet test build

build:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o wexec $(PKG)

# Unit + integration tests. No network, no Windows host required: the quoting algorithm is
# checked against CPython-generated golden vectors and the Windows-only code paths are
# compiled in the cross build below.
test:
	$(GO) test -count=1 ./...

vet:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

fmt-check:
	@out=$$(gofmt -l . ); if [ -n "$$out" ]; then echo "gofmt needed: $$out"; exit 1; fi

# Re-embed rules/antipatterns.json and the markdown assets into the binary.
generate:
	$(GO) generate ./...

cross:
	@mkdir -p $(DIST)
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; ext=""; \
		[ "$$os" = "windows" ] && ext=".exe"; \
		out=$(DIST)/wexec-$$os-$$arch$$ext; \
		echo "build $$out"; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $$out $(PKG) || exit 1; \
	done

# Release artefacts: one zip per binary; the release workflow adds SHA256SUMS.txt.
dist: cross
	@cd $(DIST) && for f in wexec-*; do \
		case "$$f" in *.zip|*.tar.gz) continue;; esac; \
		case "$$f" in *.exe) zip="$${f%.exe}.zip";; *) zip="$$f.zip";; esac; \
		zip -qj "$$zip" "$$f"; \
	done
	@ls -1 $(DIST)

clean:
	rm -rf $(DIST) wexec

# Compile-only proof that the Windows-specific runner still builds.
windows-check:
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 $(GO) build ./...

# Run this on a real Windows host (optional CI job) to verify the runtime assumptions
# that a Linux sandbox cannot: PATHEXT, codepage, tree kill, PowerShell versions.
smoke:
	pwsh -NoProfile -NonInteractive -ExecutionPolicy Bypass -File scripts/win-smoke.ps1
