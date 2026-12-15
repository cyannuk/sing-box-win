module github.com/cyannuk/sing-box-win

go 1.26.0

require github.com/sagernet/sing-box v1.14.9-lx.56.0.20261215084821-7a7333e9d082

// The core is sing-box-lx from the cyannuk/sing-box-lx fork (branch
// lx-log-platform-writer: log.PlatformColorWriter/PlatformTimestampWriter on
// top of Leadaxe/sing-box-lx). Go ignores replace directives of
// dependencies, so the four fork submodules sing-box-lx replaces must be
// replaced here as well, otherwise upstream versions (without AWG, the sing-tun
// and gvisor fixes, utls-lx) are silently linked in. They are pinned to the
// same Leadaxe/*-lx commits as sing-box-lx/submodules; update them together.
replace github.com/sagernet/sing-box => github.com/cyannuk/sing-box-lx v1.14.9-lx.56.0.20261215084821-7a7333e9d082

replace github.com/sagernet/wireguard-go => github.com/Leadaxe/wireguard-go-awg2-lx v0.0.0-20261213194727-2a1d5c99382c

replace github.com/sagernet/sing-tun => github.com/Leadaxe/sing-tun-lx v0.0.0-20261213194651-475c580afdc9

replace github.com/sagernet/gvisor => github.com/Leadaxe/gvisor-lx v0.0.0-20260805115331-117243aa02fa

replace github.com/metacubex/utls => github.com/Leadaxe/utls-lx v1.8.8-0.20261114124401-5b1d579d1486

require (
	github.com/rodrigocfd/windigo v0.2.7
	github.com/sagernet/sing v0.9.7-0.20261213143948-a04fd3e97e84
	github.com/tc-hib/winres v0.3.1
	golang.org/x/crypto v0.58.0
	golang.org/x/sys v0.49.0
)

require (
	github.com/andybalholm/brotli v1.1.0 // indirect
	github.com/caddyserver/certmagic v0.25.3-0.20260421143802-60d9d8b415d6 // indirect
	github.com/caddyserver/zerossl v0.1.5 // indirect
	github.com/cilium/ebpf v0.16.0 // indirect
	github.com/database64128/netx-go v0.1.1 // indirect
	github.com/database64128/tfo-go/v2 v2.4.2 // indirect
	github.com/florianl/go-nfqueue/v2 v2.1.0 // indirect
	github.com/fsnotify/fsnotify v1.10.1 // indirect
	github.com/go-chi/chi/v5 v5.2.5 // indirect
	github.com/go-ole/go-ole v1.3.0 // indirect
	github.com/gobwas/httphead v0.1.0 // indirect
	github.com/gobwas/pool v0.2.1 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/gofrs/uuid/v5 v5.5.1 // indirect
	github.com/google/btree v1.1.3 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/hashicorp/yamux v0.1.2 // indirect
	github.com/jsimonetti/rtnetlink v1.4.1 // indirect
	github.com/klauspost/compress v1.20.5 // indirect
	github.com/klauspost/cpuid/v2 v2.3.0 // indirect
	github.com/libdns/acmedns v0.5.0 // indirect
	github.com/libdns/alidns v1.0.6 // indirect
	github.com/libdns/cloudflare v0.2.2 // indirect
	github.com/libdns/libdns v1.1.1 // indirect
	github.com/logrusorgru/aurora v2.0.3+incompatible // indirect
	github.com/mdlayher/netlink v1.11.2 // indirect
	github.com/mdlayher/socket v0.6.0 // indirect
	github.com/metacubex/utls v1.9.0-alpha.1 // indirect
	github.com/mholt/acmez/v3 v3.1.6 // indirect
	github.com/miekg/dns v1.1.72 // indirect
	github.com/nfnt/resize v0.0.0-20180221191011-83c6a9932646 // indirect
	github.com/quic-go/qpack v0.6.0 // indirect
	github.com/sagernet/bbolt v0.0.0-20261124060517-2ab7bd6d2bff // indirect
	github.com/sagernet/fswatch v0.1.3-0.20261206004412-0f3da2cc8c36 // indirect
	github.com/sagernet/gvisor v0.0.0-20260727.0-sing-box-mod.1 // indirect
	github.com/sagernet/netlink v0.0.0-20261125120807-b006b90aa077 // indirect
	github.com/sagernet/nftables v0.3.0-mod.4.0.20261114074246-0b310c3e010b // indirect
	github.com/sagernet/quic-go v0.61.0-sing-box-mod.16 // indirect
	github.com/sagernet/sing-mux v0.3.10-0.20261130041420-bc4e03cf6f04 // indirect
	github.com/sagernet/sing-quic v0.7.2-0.20261207120018-a512d1004402 // indirect
	github.com/sagernet/sing-snell v0.0.0-20261130040758-408285b2f496 // indirect
	github.com/sagernet/sing-tun v0.9.7-0.20261213145835-f9322412d883 // indirect
	github.com/sagernet/sing-usbip v0.0.0-20261213125708-20ca06a085d0 // indirect
	github.com/sagernet/sing-vmess v0.2.9-0.20261130040717-f97239c0f17e // indirect
	github.com/sagernet/smux v1.5.50-sing-box-mod.1 // indirect
	github.com/sagernet/wireguard-go v0.0.8-0.20261213132849-e688beddfd07 // indirect
	github.com/sagernet/ws v0.0.0-20231204124109-acfe8907c854 // indirect
	github.com/vishvananda/netns v0.0.5 // indirect
	github.com/zeebo/blake3 v0.2.4 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	go.uber.org/zap v1.27.1 // indirect
	go.uber.org/zap/exp v0.3.0 // indirect
	go4.org/netipx v0.0.0-20231129151722-fdeea329fbba // indirect
	golang.org/x/exp v0.0.0-20260410095643-746e56fc9e2f // indirect
	golang.org/x/image v0.41.0 // indirect
	golang.org/x/mod v0.41.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	golang.org/x/time v0.15.0 // indirect
	golang.org/x/tools v0.51.0 // indirect
	golang.zx2c4.com/wintun v0.0.0-20230126152724-0fa3db229ce2 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260526163538-3dc84a4a5aaa // indirect
	google.golang.org/grpc v1.83.2 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
	lukechampine.com/blake3 v1.3.0 // indirect
)
