// The arm-trustzone backend lives in its own module on purpose: it requires
// the root module, never the reverse, so the root's go.mod stays
// interface-only. It has no replace directive and the repository has no
// go.work.
module github.com/jeremyhahn/go-enclave/backends/armtrustzone

go 1.27.5

require (
	github.com/jeremyhahn/go-enclave v0.13.14-alpha
	golang.org/x/sys v0.51.0
)
