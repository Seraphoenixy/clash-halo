module clash-halo/native/windows

go 1.27.3

require (
	clash-halo/mihomo v0.0.0
	github.com/Microsoft/go-winio v0.6.4
	golang.org/x/sys v0.49.0
)

replace clash-halo/mihomo => ../mihomo
