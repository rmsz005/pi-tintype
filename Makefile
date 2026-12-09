# tintype: the dashboard, settings, photos and timelapse (Go), cross-compiled
# for the Pi. The camera server, ocellus, lives in its own repository:
# https://github.com/rmsz005/pi-ocellus. CI runs locally: make ci (scripts/ci.sh, same jobs as .github/workflows/ci.yml).
PI      ?= root@pi
# The Pi's address for browsers: ssh's HostName for it (an ssh alias like
# "pi" may be no name the rest of the system can resolve), else the name.
PI_ADDR ?= $(or $(shell ssh -G $(subst root@,,$(PI)) 2>/dev/null | awk '/^hostname /{print $$2}'),$(subst root@,,$(PI)))
REPO    ?= rmsz005/pi-tintype
# Version baked into tintype (`tintype -version`, logged at startup). Releases
# pass the tag; local builds describe the checkout.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GOFLAGS := GOOS=linux GOARCH=arm GOARM=6 CGO_ENABLED=0
# Only this repository is built: a go.work file in a parent folder is ignored.
export GOWORK := off
# Where tintype is installed from (install, deploy-release).
TINTYPE_BIN ?= tintype-linux-armv6

.PHONY: ci test lint ui-test smoke-local e2e build binary install install-monitoring install-security-report install-backup-read install-cert-install install-ipv6-firewall deploy hooks deploy-release release release-check

# Every CI job, in parallel, here (GitHub's CI is manual-only): scripts/ci.sh.
ci:
	scripts/ci.sh

test:
	gofmt -l . | (! grep .)
	go vet ./...
	go test -race ./...

# Needs golangci-lint v2 (or use make ci, which runs it in Docker); config in .golangci.yml.
lint:
	golangci-lint run ./...

build: test binary

# The ARMv6 binary. Reproducible: the same commit and Go version give the
# same bytes on any machine, which `make release` relies on.
binary:
	$(GOFLAGS) go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o tintype-linux-armv6 ./cmd/tintype

# Installs the binary and the sandboxed systemd unit: its own user, the files
# it owns and the root path units that restart ocellus or reboot when it asks
# (docs/runbooks/sandbox-units.md). Install ocellus's sandboxed unit first;
# tintype-setup stops if it is not there.
install:
	@# The work is deploy/pi/install.sh, run on the Pi (the install door runs the same file).
	tools/pi-run.sh $(PI) deploy/pi/install.sh $(TINTYPE_BIN)
	node tools/smoke.mjs http://$(PI_ADDR):8080/

# Pi health metrics for Prometheus on :9100 and a journal that survives a
# reboot (deploy/pi/monitoring, optional):
#   make install-monitoring NODE_EXPORTER=path/to/node_exporter
# NODE_EXPORTER is the official linux-armv6 build (github.com/prometheus/node_exporter,
# check it against its sha256sums.txt). Doesn't touch tintype or ocellus.
install-monitoring:
	@[ -f "$(NODE_EXPORTER)" ] || { echo "usage: make install-monitoring NODE_EXPORTER=path/to/node_exporter (linux-armv6)"; exit 2; }
	tools/pi-run.sh $(PI) deploy/pi/extras/monitoring.sh $(NODE_EXPORTER)

# The read-only report for an audit key (deploy/pi/scripts/security-report, optional).
# The key itself is added by hand to authorized_keys, as the script's header shows.
install-security-report:
	tools/pi-run.sh $(PI) deploy/pi/extras/security-report.sh

# The read-only backup reader for a backup key (deploy/pi/scripts/tintype-backup-read, optional).
# The key itself is added by hand to authorized_keys, as the script's header shows.
install-backup-read:
	tools/pi-run.sh $(PI) deploy/pi/extras/backup-read.sh

# The certificate installer for a cert key (deploy/pi/scripts/tintype-cert-install, optional),
# when another machine renews tintype's own certificate. Key and settings by hand, see its header.
install-cert-install:
	tools/pi-run.sh $(PI) deploy/pi/extras/cert-install.sh

# An IPv6 firewall for the Pi (deploy/pi/scripts/ipv6-firewall, optional): the dashboard has
# no login, so new IPv6 connections are dropped. Doesn't touch IPv4, tintype or ocellus.
install-ipv6-firewall:
	tools/pi-run.sh $(PI) deploy/pi/extras/ipv6-firewall.sh

deploy: ui-test build install

# Touch-gesture tests of the dashboard, against a throwaway local tintype.
# Headless Chrome is found by tools/chrome.mjs (Mac or Linux); set CHROME to override.
ui-test:
	node --test tools/compact.test.mjs tools/latest.test.mjs tools/boxsave.test.mjs
	tools/with-local-tintype.sh node tools/touchtest.mjs

# The post-deploy smoke test, against a throwaway local tintype.
smoke-local:
	tools/with-local-tintype.sh node tools/smoke.mjs

# End-to-end check against the real camera: settings, gallery, focus assist and
# live view, in headless Chrome. Briefly uses the camera; changes no settings.
e2e:
	node tools/e2e.mjs http://$(PI_ADDR):8080/

# Commit messages are checked locally too (Conventional Commits, see README).
hooks:
	git config core.hooksPath .githooks

# Installs a published GitHub release on the Pi: make deploy-release VERSION=v1.2.3
# Downloads tintype with gh, checks it against SHA256SUMS and installs it like
# deploy does, unless the Pi already runs that exact binary. ocellus is
# installed from its own repository's releases (rmsz005/pi-ocellus).
deploy-release:
	@case "$(VERSION)" in v[0-9]*.[0-9]*.[0-9]*) ;; *) echo "usage: make deploy-release VERSION=vX.Y.Z"; exit 2;; esac
	rm -rf .release/$(VERSION) && mkdir -p .release/$(VERSION)
	gh release download $(VERSION) -R $(REPO) -D .release/$(VERSION) -p tintype-linux-armv6 -p SHA256SUMS
	cd .release/$(VERSION) && shasum -a 256 -c SHA256SUMS
	@want=$$(grep " tintype-linux-armv6$$" .release/$(VERSION)/SHA256SUMS | cut -d' ' -f1); \
	if ssh $(PI) 'sha256sum /usr/local/bin/tintype 2>/dev/null' | grep -q "^$$want "; then echo "tintype: unchanged, skipped"; \
	else $(MAKE) install TINTYPE_BIN=.release/$(VERSION)/tintype-linux-armv6; fi
	@# Versions as tintype sees them, and whether ocellus speaks its protocol.
	@ssh $(PI) 'curl -sf http://127.0.0.1:8080/api/state' | python3 -c 'import json,sys; v=json.load(sys.stdin)["versions"]; c=v["ocellus"]; \
	  print("running: tintype", v["tintype"], "| ocellus", c["version"] or "(unknown)", "protocol", c["protocol"], "" if c["protocol"] == c["expected"] else "MISMATCH: expected %d" % c["expected"])'

# Ships the pending release to the Pi now, without waiting for GitHub's
# build: merges the release PR, builds the tag here (the same bytes CI
# builds), installs it and runs the end-to-end checks. See tools/release.sh.
release:
	tools/release.sh

# Confirms the Pi runs exactly the binary GitHub published for VERSION
# (once its build is done; waits for it up to 10 minutes).
release-check:
	@case "$(VERSION)" in v[0-9]*.[0-9]*.[0-9]*) ;; *) echo "usage: make release-check VERSION=vX.Y.Z"; exit 2;; esac
	@for i in $$(seq 120); do gh release view $(VERSION) -R $(REPO) --json assets -q '.assets[].name' 2>/dev/null | grep -qx SHA256SUMS && break; sleep 5; done
	@want=$$(gh release download $(VERSION) -R $(REPO) -p SHA256SUMS -O - | grep " tintype-linux-armv6$$" | cut -d' ' -f1); \
	have=$$(ssh $(PI) 'sha256sum /usr/local/bin/tintype' | cut -d' ' -f1); \
	if [ -n "$$want" ] && [ "$$want" = "$$have" ]; then echo "tintype $(VERSION): the Pi runs the published binary ($$(echo $$want | cut -c1-16)…)"; \
	else echo "tintype $(VERSION): the Pi's binary ($$(echo $$have | cut -c1-16)…) isn't the published one ($$(echo $$want | cut -c1-16)…): make deploy-release VERSION=$(VERSION)"; exit 1; fi

