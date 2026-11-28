BIN := bin/cm-ui
# pinned and run through go, so a globally installed staticcheck built for an older Go can't break check
STATICCHECK := go run honnef.co/go/tools/cmd/staticcheck@v0.8.2
# release binaries: pure Go (CGO off), so every target cross-compiles from one Mac
PLATFORMS := darwin/arm64 darwin/amd64 linux/arm64 linux/amd64
DIST := dist
# what a release archive holds; users only type cm, which runs cm-ui for `cm ui`
SCRIPTS := bin/cm bin/claude-chat-export

.PHONY: setup run build test check real screenshot release

setup:            ## download Go modules
	go mod download

run:              ## run cm ui from source
	go run ./cmd/cm-ui

build:            ## build bin/cm-ui, which `cm ui` runs
	go build -o $(BIN) ./cmd/cm-ui

test:             ## unit tests on testdata fixtures
	go test ./...

check:            ## format, vet, staticcheck, tests
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; echo "gofmt: files above need formatting"; exit 1; }
	go vet ./...
	$(STATICCHECK) ./...
	go test ./...

real:             ## timing gates against the real ~/.claude (reads only)
	CM_REAL=1 go test ./internal/... -run Real -v

release:          ## dist/cm-<os>-<arch>.tar.gz (cm, its scripts and cm-ui) for every platform, plus SHA256SUMS
	@mkdir -p $(DIST)
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; stage="$(DIST)/cm-$$os-$$arch"; \
		echo "  $$stage.tar.gz"; \
		mkdir -p "$$stage" && cp $(SCRIPTS) "$$stage/" || exit 1; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "-s -w" -o "$$stage/cm-ui" ./cmd/cm-ui || exit 1; \
		chmod 755 "$$stage"/*; \
		COPYFILE_DISABLE=1 tar -czf "$$stage.tar.gz" -C "$$stage" $(notdir $(SCRIPTS)) cm-ui || exit 1; \
	done
	@cd $(DIST) && shasum -a 256 cm-*.tar.gz > SHA256SUMS && cat SHA256SUMS

CHROME ?= /Applications/Google Chrome.app/Contents/MacOS/Google Chrome
# one reused profile, so screenshots don't leave a new temp folder behind each run
CHROME_PROFILE ?= $(TMPDIR)cm-screenshot-chrome

screenshot:       ## docs/cm-ui.png from invented demo sessions (no real data)
	CM_SHOT="$(CURDIR)/docs/cm-ui.html" go test ./internal/ui/ -run TestScreenshot -count=1
	"$(CHROME)" --headless=new --disable-gpu --no-first-run --hide-scrollbars --user-data-dir="$(CHROME_PROFILE)" \
		--force-device-scale-factor=2 --window-size=1300,820 --screenshot="$(CURDIR)/docs/cm-ui.png" "file://$(CURDIR)/docs/cm-ui.html"
