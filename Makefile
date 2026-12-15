# sing-box-win — Windows tray client on the sing-box-lx core (windows/amd64 only).
#
# The core is ../sing-box-lx (see the replace directives in go.mod); its four
# fork submodules must be checked out:
#   git -C ../sing-box-lx submodule update --init submodules/wireguard-go \
#       submodules/sing-tun submodules/gvisor submodules/utls

VERSION ?= 0.1.0
CORE_VERSION := $(shell git -C ../sing-box-lx describe --tags --always 2>/dev/null)

# Core features: TUN stack (gvisor), QUIC (DNS over QUIC / HTTP3), WireGuard + AmneziaWG, uTLS/REALITY, XHTTP.
TAGS = with_gvisor,with_quic,with_wireguard,with_awg,with_utls,with_xhttp,badlinkname,tfogo_checklinkname0

LDFLAGS = -H windowsgui -s -w -buildid= -checklinkname=0 \
	-X 'github.com/sagernet/sing-box/constant.Version=$(CORE_VERSION)'

export GOOS = windows
export GOARCH = amd64
export CGO_ENABLED = 0
export GOTOOLCHAIN ?= local

OUT = dist/sing-box-win.exe

.PHONY: build resources test vet clean

build: resources
	go build -trimpath -tags '$(TAGS)' -ldflags "$(LDFLAGS)" -o $(OUT) .

resources:
	GOOS= GOARCH= go run ./cmd/genres -version $(VERSION)

# Unit tests run on the build host (importer, profile generation, log buffer).
test:
	GOOS= GOARCH= go test -count=1 -tags '$(TAGS)' -ldflags=-checklinkname=0 ./core ./importer ./include ./sshconfig ./profile ./icon

vet:
	go vet -tags '$(TAGS)' ./...

clean:
	rm -rf dist rsrc_windows_amd64.syso
