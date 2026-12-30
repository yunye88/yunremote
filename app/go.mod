module yunremote/app

go 1.26.0

require (
	golang.org/x/sys v0.50.0
	yunremote/channel v0.0.0
	yunremote/clip v0.0.0
	yunremote/core v0.0.0
	yunremote/feature v0.0.0
	yunremote/gateway v0.0.0
	yunremote/identity v0.0.0
	yunremote/media v0.0.0
	yunremote/rd v0.0.0
	yunremote/terminal v0.0.0
	yunremote/xfer v0.0.0
)

require (
	github.com/quic-go/quic-go v0.67.0 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/net v0.64.0 // indirect
)

replace (
	yunremote/channel => ../channel
	yunremote/clip => ../clip
	yunremote/core => ../core
	yunremote/feature => ../feature
	yunremote/gateway => ../gateway
	yunremote/identity => ../identity
	yunremote/media => ../media
	yunremote/rd => ../rd
	yunremote/terminal => ../terminal
	yunremote/xfer => ../xfer
)
