// Package k8s holds the tests of the Kubernetes examples of
// docs/examples/kubernetes/. Behind the k8s build tag: a kind cluster, a
// tessera image built from the working tree, the two topologies applied and
// requests sent through Envoy, which make test-k8s runs. make check compiles
// it, and runs the check of their Envoy image.
package k8s
