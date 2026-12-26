// The action-pin gate lives in its own module on purpose; see doc.go. Keeping
// a YAML parser out of the root module is the point, so do NOT move these
// requirements up to ../../go.mod.
module github.com/jeremyhahn/go-enclave/build/ci/buildgates

go 1.27.5

require (
	github.com/goccy/go-yaml v1.19.2
	golang.org/x/exp v0.0.0-20261221221335-b60be12c2001
	golang.org/x/tools v0.54.0
)

require (
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
)
