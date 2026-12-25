module yunremote/app

go 1.26.0

require (
	yunremote/channel v0.0.0
	yunremote/clip v0.0.0
	yunremote/gateway v0.0.0
	yunremote/identity v0.0.0
	yunremote/rd v0.0.0
	yunremote/xfer v0.0.0
)

require (
	github.com/quic-go/quic-go v0.67.0 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace (
	yunremote/channel => ../channel
	yunremote/clip => ../clip
	yunremote/gateway => ../gateway
	yunremote/identity => ../identity
	yunremote/rd => ../rd
	yunremote/xfer => ../xfer
)
