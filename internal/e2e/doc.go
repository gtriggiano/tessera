// Package e2e holds the end-to-end test, behind the e2e build tag: Envoy, a
// tessera image built from the working tree and a test upstream, run in
// Docker. make test-e2e runs it; make check compiles it, and runs the tests
// of the helpers of the load report, which need no build tag.
package e2e
