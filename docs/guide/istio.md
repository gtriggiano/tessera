---
description: "Make the Istio ingress gateway ask tessera about every request, with an extension provider and a CUSTOM authorization policy that fails closed."
---

# Use tessera with Istio

Make an Istio ingress gateway ask **tessera** about every HTTP request, with tessera deployed as a central service. At the end, the gateway denies what your rules deny, and also denies a request that it gets no decision for.

::: tip What this page was run on
The outputs on this page come from a run on a [kind](https://kind.sigs.k8s.io/) cluster, with Kubernetes 1.37 and Istio 1.32.0. As in [Deploy on Kubernetes](./kubernetes.md), the run copied the example databases of the repository in place of the two `geoipupdate` containers.
:::

## Prerequisites

- A cluster that runs a Kubernetes version that [Istio 1.32 supports](https://istio.io/latest/docs/releases/supported-releases/), 1.33 to 1.37.
- `kubectl`, with access to the cluster, and `git`, which `kubectl kustomize` runs to read the Gateway API from GitHub.
- What [Deploy on Kubernetes](./kubernetes.md#prerequisites) asks for the central service: a network plugin that enforces NetworkPolicy, and a MaxMind account.
- A copy of the directory `central/` of the [Kubernetes examples](https://github.com/gtriggiano/tessera/tree/v{{VERSION}}/docs/examples/kubernetes).

Run the commands of this page from one directory. It holds the copy of `central/`, the Istio release that you download, and the files that this page shows.

## Install Istio

Install Istio 1.32.0 with `istioctl`, as Istio's [getting started guide](https://istio.io/latest/docs/setup/getting-started/) does.

1. Download the release:

   ```sh
   curl -L https://istio.io/downloadIstio | ISTIO_VERSION=1.32.0 sh -
   ```

   The script writes the release to the directory `istio-1.32.0`. It holds `istioctl` in `bin/`, and the samples, among them the test application of this page. Add `istioctl` to your path, and check its version:

   ```sh
   export PATH="$PWD/istio-1.32.0/bin:$PATH"
   istioctl version --remote=false
   ```

   ```text
   client version: 1.32.0
   ```

2. Install the custom resources of the [Gateway API](https://gateway-api.sigs.k8s.io/), at version v1.6.1, which Istio 1.32 documents. The command installs them only when the cluster does not have them yet:

   ```sh
   kubectl get crd gateways.gateway.networking.k8s.io > /dev/null 2>&1 || \
     { kubectl kustomize "github.com/kubernetes-sigs/gateway-api/config/crd?ref=v1.6.1" | kubectl apply -f -; }
   ```

   ```text
   customresourcedefinition.apiextensions.k8s.io/backendtlspolicies.gateway.networking.k8s.io created
   customresourcedefinition.apiextensions.k8s.io/gatewayclasses.gateway.networking.k8s.io created
   customresourcedefinition.apiextensions.k8s.io/gateways.gateway.networking.k8s.io created
   customresourcedefinition.apiextensions.k8s.io/grpcroutes.gateway.networking.k8s.io created
   customresourcedefinition.apiextensions.k8s.io/httproutes.gateway.networking.k8s.io created
   customresourcedefinition.apiextensions.k8s.io/listenersets.gateway.networking.k8s.io created
   customresourcedefinition.apiextensions.k8s.io/referencegrants.gateway.networking.k8s.io created
   customresourcedefinition.apiextensions.k8s.io/tcproutes.gateway.networking.k8s.io created
   customresourcedefinition.apiextensions.k8s.io/tlsroutes.gateway.networking.k8s.io created
   customresourcedefinition.apiextensions.k8s.io/udproutes.gateway.networking.k8s.io created
   validatingadmissionpolicy.admissionregistration.k8s.io/safe-upgrades.gateway.networking.k8s.io created
   validatingadmissionpolicybinding.admissionregistration.k8s.io/safe-upgrades.gateway.networking.k8s.io created
   ```

3. Write the installation options to `istio.yaml`:

   ```yaml [istio.yaml]
   apiVersion: install.istio.io/v1alpha1
   kind: IstioOperator
   spec:
     profile: minimal
     meshConfig:
       defaultConfig:
         connectionSettings:
           profile: EDGE
       extensionProviders:
         - name: tessera
           envoyExtAuthzGrpc:
             service: tessera.tessera.svc.cluster.local
             port: 9001
             timeout: 1s
             failOpen: false
             statusOnError: "503"
   ```

   - `profile: minimal` installs istiod, the control plane of Istio, and no gateway. The gateway of this page comes from a Gateway resource.
   - `connectionSettings` with the profile `EDGE` gives every gateway the settings of Envoy's [edge proxy best practices](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/best_practices/edge), and leaves the sidecars alone. Three of them protect the decisions of tessera. The others are limits for an edge proxy, such as 5 minutes to receive a request ([Review the limits of the profile EDGE](#review-the-limits-of-the-profile-edge)).
   - `extensionProviders` declares tessera to Istio as the provider `tessera`, which an authorization policy names ([Ask tessera at the gateway](#ask-tessera-at-the-gateway)).

   The fields of `envoyExtAuthzGrpc` configure how the gateway calls tessera:

   - `service` and `port` name the Service `tessera` of the central service, in the namespace `tessera`. Istio calls it over HTTP/2, as gRPC requires, since the port name starts with `grpc` ([Protocol selection](https://istio.io/latest/docs/ops/configuration/traffic-management/protocol-selection/)).
   - `timeout` bounds how long the gateway waits for a decision. Without it, the gateway waits up to 600 seconds.
   - `failOpen: false` makes the gateway deny a request that it gets no decision for ([Deny when tessera does not answer](#deny-when-tessera-does-not-answer)).
   - `statusOnError: "503"` answers such a request with 503, which tells it apart from a denial, 403 by default.

   The gateway sends every request header to tessera: the gRPC provider has no field that selects them. Leave `includeRequestBodyInCheck` unset, since tessera does not read the body ([Leave the request body out](./connect-envoy.md#leave-the-request-body-out)).

4. Install Istio:

   ```sh
   istioctl install -f istio.yaml -y
   ```

   `istioctl` shows its progress, and ends with `✔ Installation complete`.

   On a mesh that already runs, add the `meshConfig` keys of `istio.yaml` to your own installation options instead: `istioctl install` removes what its file does not declare. Then restart the gateway pods, which read `connectionSettings` when they start.

## Deploy tessera as a central service

Deploy tessera in the namespace `tessera`, as [Deploy tessera as a central service](./kubernetes.md#deploy-tessera-as-a-central-service) describes, with the change below. Create the namespace and the Secret `maxmind` first ([Store the MaxMind account in a Secret](./kubernetes.md#store-the-maxmind-account-in-a-secret)).

The NetworkPolicy `tessera` admits to the gRPC port the Envoy pods of the namespace `envoy`. Here, the Envoy that calls tessera is the gateway, in the namespace `istio-ingress`. Istio labels its pods with `gateway.networking.k8s.io/gateway-name` and the name of the Gateway. In `central/tessera.yaml`, change the first rule of the NetworkPolicy to:

```yaml [tessera.yaml]
  ingress:
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: istio-ingress
          podSelector:
            matchLabels:
              gateway.networking.k8s.io/gateway-name: gateway
      ports:
        - port: grpc
```

Leave the namespace `tessera` without the label `istio-injection`, so that its pods get no Istio sidecar. The gateway then calls tessera directly, and the pods run as the Kubernetes guide describes them. To encrypt the calls with a sidecar, see [Encrypt the calls to tessera](#encrypt-the-calls-to-tessera).

Apply the directory, and wait for the pods:

```sh
kubectl apply --kustomize central --namespace tessera
kubectl rollout status deployment/tessera --namespace tessera
```

```text
serviceaccount/tessera created
configmap/tessera-config-fm597ff77m created
service/tessera created
deployment.apps/tessera created
poddisruptionbudget.policy/tessera created
networkpolicy.networking.k8s.io/tessera created
Waiting for deployment "tessera" rollout to finish: 0 of 2 updated replicas are available...
Waiting for deployment "tessera" rollout to finish: 1 of 2 updated replicas are available...
deployment "tessera" successfully rolled out
```

Istio gives the gateway the address of every pod behind the Service `tessera`, and the gateway spreads its calls across them.

## Deploy the gateway and an application

Create the gateway in a namespace of its own, `istio-ingress`. `gateway.yaml` declares a Gateway of the class `istio`, for which Istio deploys an Envoy and a Service, both named `gateway-istio`:

```yaml [gateway.yaml]
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: gateway
  namespace: istio-ingress
  annotations:
    networking.istio.io/service-type: ClusterIP
spec:
  gatewayClassName: istio
  listeners:
    - name: http
      port: 80
      protocol: HTTP
      allowedRoutes:
        namespaces:
          from: All
```

- The listener accepts HTTP on port 80, and the routes of every namespace.
- The annotation `networking.istio.io/service-type: ClusterIP` gives the Service a cluster IP, since kind has no load balancer. On a cluster with load balancers, remove it: the Service is then of type `LoadBalancer`.

```sh
kubectl create namespace istio-ingress
kubectl apply -f gateway.yaml
kubectl wait --namespace istio-ingress --for=condition=programmed gateway/gateway
```

```text
namespace/istio-ingress created
gateway.gateway.networking.k8s.io/gateway created
gateway.gateway.networking.k8s.io/gateway condition met
```

Deploy a test application in the namespace `web`, with an Istio sidecar: `httpbin`, a sample of the Istio release that echoes each request. `route.yaml` sends the requests for `www.example.com` from the gateway to it:

```yaml [route.yaml]
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: httpbin
  namespace: web
spec:
  parentRefs:
    - name: gateway
      namespace: istio-ingress
  hostnames: ["www.example.com"]
  rules:
    - backendRefs:
        - name: httpbin
          port: 8000
```

```sh
kubectl create namespace web
kubectl label namespace web istio-injection=enabled
kubectl apply --namespace web -f istio-1.32.0/samples/httpbin/httpbin.yaml
kubectl apply -f route.yaml
kubectl rollout status deployment/httpbin --namespace web
```

```text
namespace/web created
namespace/web labeled
serviceaccount/httpbin created
service/httpbin created
deployment.apps/httpbin created
httproute.gateway.networking.k8s.io/httpbin created
Waiting for deployment "httpbin" rollout to finish: 0 of 1 updated replicas are available...
deployment "httpbin" successfully rolled out
```

## Ask tessera at the gateway

`policy.yaml` makes the gateway ask the provider `tessera` about its requests:

```yaml [policy.yaml]
apiVersion: security.istio.io/v1
kind: AuthorizationPolicy
metadata:
  name: tessera
  namespace: istio-ingress
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: Gateway
      name: gateway
  action: CUSTOM
  provider:
    name: tessera
  rules:
    - {}
```

- `targetRefs` applies the policy to the Gateway `gateway`, which must be in the namespace of the policy.
- `action: CUSTOM` hands the decision to the extension provider that `provider` names.
- `rules` with one empty rule matches every request. A rule with conditions makes the gateway send the requests that it does not match on, undecided. Istio refuses a `CUSTOM` policy without rules.

```sh
kubectl apply -f policy.yaml
```

```text
authorizationpolicy.security.istio.io/tessera created
```

Istio evaluates `CUSTOM` policies before its `DENY` and `ALLOW` policies ([Authorization Policy](https://istio.io/latest/docs/reference/config/security/authorization-policy/)). A request that tessera allows can still be denied by one of them. A request that no route of the gateway matches gets 404 from the gateway, which does not ask tessera.

Istio refuses its dry-run annotation, `istio.io/dry-run`, on a `CUSTOM` policy. To try your rules without denying requests, use the [audit mode](./policy-rules.md#audit-a-policy) of tessera.

Check the settings that the gateway received for its listener:

```sh
istioctl proxy-config listener deployment/gateway-istio.istio-ingress --port 80 -o json | grep -oE '"(clusterName|timeout|code|failureModeAllow|normalizePath|mergeSlashes|pathWithEscapedSlashesAction|headersWithUnderscoresAction)": [^,]*'
```

```text
"clusterName": "outbound|9001||tessera.tessera.svc.cluster.local"
"timeout": "1s"
"code": "ServiceUnavailable"
"headersWithUnderscoresAction": "REJECT_REQUEST"
"normalizePath": true
"mergeSlashes": true
"pathWithEscapedSlashesAction": "UNESCAPE_AND_REDIRECT"
```

- `clusterName`, `timeout` and `code` come from the provider: the gateway calls tessera, waits 1 second at most, and answers 503 when it gets no decision.
- `failureModeAllow` is absent, so Envoy keeps its default, `false`. With `failOpen: true`, the line `"failureModeAllow": true` appears.
- The other four settings normalize the path and reject header names with underscores, as the next sections describe.

### Ask tessera at a workload instead

To make the sidecar of one workload ask tessera, write the policy in the namespace of the workload, with a `selector` in place of `targetRefs`:

```yaml [workload-policy.yaml]
apiVersion: security.istio.io/v1
kind: AuthorizationPolicy
metadata:
  name: tessera
  namespace: web
spec:
  selector:
    matchLabels:
      app: httpbin
  action: CUSTOM
  provider:
    name: tessera
  rules:
    - {}
```

- Admit the pods of the workload to the gRPC port in the NetworkPolicy `tessera`: their sidecars call tessera.
- The sidecar receives each request from the gateway, and does not append to `X-Forwarded-For`. The address of the connection, which `peer` reads, is that of the gateway pod.
- To read the client address, set `client_ip.from: x_forwarded_for`, with `client_ip.trusted_hops` equal to the `numTrustedProxies` of the gateway ([Set the client address](#set-the-client-address)).
- The profile `EDGE` does not reach the sidecar, which only resolves `.` and `..`. It does not merge slashes, redirect encoded slashes or reject header names with underscores.
- Let requests reach the workload only through the gateway, for two reasons. The gateway applies the profile `EDGE`, and a request from inside the mesh carries the `X-Forwarded-For` header that its sender wrote. An `ALLOW` AuthorizationPolicy on the workload can admit only the principal of the gateway, `cluster.local/ns/istio-ingress/sa/gateway-istio`, as `mtls.yaml` does for tessera ([Encrypt the calls to tessera](#encrypt-the-calls-to-tessera)).

Check it as in [Verify it](#verify-it): with `peer`, the `decision` event of a request through the gateway has the address of the gateway pod as `client_ip`.

## Deny when tessera does not answer

With `failOpen: false`, the gateway denies a request that it gets no decision for: when tessera is unreachable, too slow, or ends the call with an error. It answers with the status of `statusOnError`. [Verify it](#verify-it) stops tessera to show it.

A `CUSTOM` policy that names a provider missing from the mesh configuration denies every request that it matches, with 403.

::: danger Keep failOpen false
With `failOpen: true`, the gateway allows every request that it cannot get a decision for. A client that makes tessera slow or unreachable gets through ([Deny when tessera does not answer](./connect-envoy.md#deny-when-tessera-does-not-answer)).
:::

## Normalize the path

tessera receives the path as the gateway sends it ([Normalize the path](./connect-envoy.md#normalize-the-path)). The gateway of this page has the three settings of that section:

- `normalizePath` comes from Istio's default path normalization, `BASE`, which resolves the `.` and `..` segments.
- `mergeSlashes` and `pathWithEscapedSlashesAction: UNESCAPE_AND_REDIRECT` come from the profile `EDGE`. They merge adjacent slashes, and redirect a path with encoded slashes to the decoded one.

The path that tessera receives is then the path that the gateway routes and sends to the upstream. Leave [`meshConfig.pathNormalization`](https://istio.io/latest/docs/ops/best-practices/security/#understand-path-normalization-in-authorization-policy) at its default. With `NONE`, the gateway does not resolve `..`, and the profile `EDGE` does not change that.

Normalization keeps the case of the path, as in Envoy: write conditions on the path for the case that your upstream accepts ([Normalize the path](./connect-envoy.md#normalize-the-path)).

## Reject header names with underscores

The profile `EDGE` sets `headersWithUnderscoresAction: REJECT_REQUEST` on the gateway, as [Reject header names with underscores](./connect-envoy.md#reject-header-names-with-underscores) recommends. A client then cannot send a header such as `x_client_country`, which an upstream can read as the upstream header `x-client-country` of the manifests.

Istio leaves Envoy's limit on header size at its default, 60 KiB, and the profile `EDGE` does not change it. Keep it ([Keep the limit on header size](./connect-envoy.md#keep-the-limit-on-header-size)).

## Review the limits of the profile EDGE

The profile `EDGE` of `istio.yaml` applies to every gateway of the mesh, and to no sidecar. Besides the three settings of the two sections above, it sets these limits on each gateway ([Profile EDGE](https://istio.io/latest/docs/reference/config/istio.mesh.v1alpha1/#ProxyConfig-ConnectionSettings-Profile-EDGE)):

- 5 minutes to receive a whole request, and 60 seconds to receive its headers;
- 5 minutes without activity before a stream ends, and 1 hour without a request before a connection closes;
- 100 concurrent streams on an HTTP/2 connection, with flow-control windows of 64 KiB per stream and 1 MiB per connection;
- buffers of 32 KiB for each connection, toward the clients and toward the upstreams.

Check that your applications fit them, such as an upload that lasts more than 5 minutes. A field that you set in `connectionSettings` replaces the value of the profile. It applies to the sidecars too.

## Set the client address

By default, tessera reads the address of the connection to the gateway, `peer` ([Set the client address](./client-address.md)). Keep it when the gateway receives the connections of the clients themselves.

When clients reach the gateway through proxies that append to `X-Forwarded-For`, such as a load balancer of HTTP, declare their number on both sides:

1. In `istio.yaml`, set [`numTrustedProxies`](https://istio.io/latest/docs/ops/configuration/traffic-management/network-topologies/) to the number of proxies in front of the gateway, here one:

   ```yaml [istio.yaml]
   spec:
     meshConfig:
       defaultConfig:
         gatewayTopology:
           numTrustedProxies: 1
   ```

   Keep the other options of the file, and install again:

   ```sh
   istioctl install -f istio.yaml -y
   ```

   `istioctl` ends with `✔ Installation complete`. The gateway pods read the setting when they start: restart them.

   ```sh
   kubectl rollout restart deployment/gateway-istio --namespace istio-ingress
   kubectl rollout status deployment/gateway-istio --namespace istio-ingress
   ```

   ```text
   deployment.apps/gateway-istio restarted
   Waiting for deployment "gateway-istio" rollout to finish: 1 old replicas are pending termination...
   Waiting for deployment "gateway-istio" rollout to finish: 1 old replicas are pending termination...
   deployment "gateway-istio" successfully rolled out
   ```

2. In `central/config.yaml`, set [`client_ip.trusted_hops`](../reference/configuration.md#client-ip-trusted-hops) to the same number, and apply the directory again:

   ```yaml [config.yaml]
   client_ip:
     from: x_forwarded_for
     trusted_hops: 1
   ```

The gateway appends the address of the proxy to `X-Forwarded-For`. tessera skips it, and reads the address that the proxy appended: the address that the gateway trusts too. `peer` does not follow `numTrustedProxies`, and reads the address of the proxy.

A request that reaches the gateway with fewer `X-Forwarded-For` entries than `numTrustedProxies` has no client address in tessera. Its conditions on the address count against allowing. The gateway uses the address of the connection instead.

::: danger Count the proxies exactly
A count above the number of proxies lets the client choose its address ([Clients come through proxies that append to X-Forwarded-For](./client-address.md#clients-come-through-proxies-that-append-to-x-forwarded-for)). Change `numTrustedProxies` and `client_ip.trusted_hops` together.

Let clients reach the gateway only through those proxies. A client that connects to the gateway directly, such as a pod of the cluster, writes the entry that tessera reads.
:::

The gateway sets `X-Envoy-External-Address` to the address it trusts. Read `X-Forwarded-For` rather than that header: a request that the gateway considers internal keeps the value that the client sent ([x-envoy-external-address](./client-address.md#clients-come-through-a-proxy-that-sets-a-header)). Istio lists in the `internal_address_config` of the gateway the `fromCidr` ranges of [`meshNetworks`](https://istio.io/latest/docs/reference/config/istio.mesh.v1alpha1/#MeshNetworks), if you declare any.

## Encrypt the calls to tessera

By default, the gateway calls tessera in cleartext, on the pod network that the NetworkPolicy restricts. Encrypt the calls when other workloads share that network ([What Envoy must do](../architecture/security.md#what-envoy-must-do)).

Istio mutual TLS, with a sidecar on tessera, encrypts the calls and proves the identity of each side. This page leaves out the [`server.tls`](../reference/configuration.md#server-tls) of tessera: Istio would give the gateway its client certificate only if the gateway could list every Secret of its namespace. Label the namespace `tessera` for sidecar injection, and restart the pods:

```sh
kubectl label namespace tessera istio-injection=enabled
kubectl rollout restart deployment/tessera --namespace tessera
kubectl rollout status deployment/tessera --namespace tessera
kubectl get pods --namespace tessera
```

```text
namespace/tessera labeled
deployment.apps/tessera restarted
Waiting for deployment "tessera" rollout to finish: 1 out of 2 new replicas have been updated...
Waiting for deployment "tessera" rollout to finish: 1 out of 2 new replicas have been updated...
Waiting for deployment "tessera" rollout to finish: 1 out of 2 new replicas have been updated...
Waiting for deployment "tessera" rollout to finish: 1 old replicas are pending termination...
Waiting for deployment "tessera" rollout to finish: 1 old replicas are pending termination...
deployment "tessera" successfully rolled out
NAME                       READY   STATUS        RESTARTS   AGE
tessera-645c475b55-5j5df   3/3     Running       0          4s
tessera-645c475b55-plk2d   3/3     Running       0          9s
tessera-65bf455464-4l75h   2/2     Terminating   0          44s
tessera-65bf455464-6f98r   2/2     Terminating   0          44s
```

Each new pod runs three containers: tessera, `geoipupdate` and the sidecar `istio-proxy`. Istio starts the sidecar before the init container `geoipupdate-first`, as a [native sidecar](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/), and stops it after tessera. Istio rewrites the tessera probes to go through the sidecar agent. In a mesh whose `outboundTrafficPolicy` is `REGISTRY_ONLY`, the sidecar blocks the downloads of `geoipupdate`: declare the MaxMind hosts in a ServiceEntry.

`mtls.yaml` requires mutual TLS on the gRPC port, and admits only the gateway to it:

```yaml [mtls.yaml]
apiVersion: security.istio.io/v1
kind: PeerAuthentication
metadata:
  name: tessera
  namespace: tessera
spec:
  selector:
    matchLabels:
      app.kubernetes.io/name: tessera
  mtls:
    mode: STRICT
  portLevelMtls:
    9090:
      mode: PERMISSIVE
---
apiVersion: security.istio.io/v1
kind: AuthorizationPolicy
metadata:
  name: tessera
  namespace: tessera
spec:
  selector:
    matchLabels:
      app.kubernetes.io/name: tessera
  action: ALLOW
  rules:
    - from:
        - source:
            principals: ["cluster.local/ns/istio-ingress/sa/gateway-istio"]
      to:
        - operation:
            ports: ["9001"]
    - to:
        - operation:
            ports: ["9090"]
```

- The PeerAuthentication requires mutual TLS on every port, `STRICT`, except on the admin port, `9090`. There, it also accepts the cleartext of a Prometheus outside the mesh.
- The AuthorizationPolicy admits to the gRPC port only the identity of the gateway, its service account `gateway-istio`. It admits every client to the admin port, which the NetworkPolicy still restricts.
- When a workload asks tessera ([Ask tessera at a workload instead](#ask-tessera-at-a-workload-instead)), add the principal of its service account to the first rule.

```sh
kubectl apply -f mtls.yaml
```

```text
peerauthentication.security.istio.io/tessera created
authorizationpolicy.security.istio.io/tessera created
```

Check the mode of a new pod, with a name from the list above:

```sh
istioctl x describe pod tessera-645c475b55-5j5df --namespace tessera
```

```text
Pod: tessera-645c475b55-5j5df
   Pod Revision: default
   Pod Ports: 9001 (tessera), 9090 (tessera)
--------------------
Service: tessera
   Port: grpc 9001/GRPC targets pod port 9001
   Port: admin 9090/UnsupportedProtocol targets pod port 9090
9001:
9001 RBAC policies: ns[tessera]-policy[tessera]-rule[0], ns[tessera]-policy[tessera]-rule[1]
9090:
--------------------
Effective PeerAuthentication:
   Workload mTLS mode: STRICT
   Port Level mTLS mode:
      9090: PERMISSIVE
Applied PeerAuthentication:
   tessera.tessera
Skipping Gateway information (no ingress gateway pods)
```

The requests of [Verify it](#verify-it) then reach tessera through mutual TLS only: the sidecar refuses a call in cleartext on the gRPC port.

## Verify it

Forward a local port to the gateway, and keep the command running:

```sh
kubectl port-forward --namespace istio-ingress service/gateway-istio 8080:80
```

```text
Forwarding from 127.0.0.1:8080 -> 80
Forwarding from [::1]:8080 -> 80
```

From a second terminal, send a request that the policy allows. It reaches `httpbin`, which writes the rest of the response:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/get
```

```text
HTTP/1.1 200 OK
...
```

A request for the admin pages gets the response of the rule `admin`:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/admin/users
```

```text
HTTP/1.1 404 Not Found
date: Thu, 03 Dec 2026 07:16:18 GMT
server: istio-envoy
content-length: 0
```

tessera writes a [`decision`](../reference/logs.md#decision) event for the denial:

```sh
kubectl logs --namespace tessera --selector app.kubernetes.io/name=tessera --container tessera | grep msg=decision
```

```text
ts=2026-12-03T07:16:18.478Z level=warn msg=decision request_id=60dd51fa-d3bd-43e1-9660-3069d8fc07d4 host=www.example.com method=GET path=/admin/users client_ip=127.0.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.056
```

Through `kubectl port-forward`, the request reaches the gateway from the loopback interface of its pod, so the client address is `127.0.0.1`.

A path with `..` reaches tessera normalized, and gets the same response:

```sh
curl -i --path-as-is -H 'Host: www.example.com' http://127.0.0.1:8080/public/../admin/users
```

```text
HTTP/1.1 404 Not Found
date: Thu, 03 Dec 2026 07:16:20 GMT
server: istio-envoy
content-length: 0
```

A header name with an underscore gets 400 from the gateway, which does not ask tessera:

```sh
curl -i -H 'Host: www.example.com' -H 'x_client_country: IT' http://127.0.0.1:8080/get
```

```text
HTTP/1.1 400 Bad Request
content-length: 11
content-type: text/plain
date: Thu, 03 Dec 2026 07:16:20 GMT
server: istio-envoy
connection: close

Bad Request
```

Stop tessera, and send the first request again:

```sh
kubectl scale deployment/tessera --namespace tessera --replicas 0
kubectl wait --namespace tessera --for=delete pod --selector app.kubernetes.io/name=tessera --timeout 90s
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/get
```

```text
deployment.apps/tessera scaled
pod/tessera-645c475b55-5j5df condition met
pod/tessera-645c475b55-plk2d condition met
HTTP/1.1 503 Service Unavailable
date: Thu, 03 Dec 2026 07:16:26 GMT
server: istio-envoy
content-length: 0
```

The gateway answers with the status of `statusOnError` and an empty body. Start tessera again:

```sh
kubectl scale deployment/tessera --namespace tessera --replicas 2
kubectl rollout status deployment/tessera --namespace tessera
```

```text
deployment.apps/tessera scaled
Waiting for deployment "tessera" rollout to finish: 0 of 2 updated replicas are available...
Waiting for deployment "tessera" rollout to finish: 1 of 2 updated replicas are available...
deployment "tessera" successfully rolled out
```

## Next steps

- [Deploy on Kubernetes](./kubernetes.md): the manifests of the central service, their probes and limits, and the memory of tessera.
- [Set the client address](./client-address.md): read the client address behind your load balancer.
- [Monitor with Prometheus](./monitoring.md): scrape the admin port, and alert on what matters.
- [Security model](../architecture/security.md): what tessera trusts, and what Envoy must do.
