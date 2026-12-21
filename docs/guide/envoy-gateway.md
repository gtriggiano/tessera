---
description: "Install Envoy Gateway on a kind cluster, deploy tessera as a central service, and make the Envoy proxies of a Gateway ask tessera about every request."
---

# Use tessera with Envoy Gateway

Make the Envoy proxies of [Envoy Gateway](https://gateway.envoyproxy.io/) ask **tessera** about every request of a Gateway, on a local kind cluster. At the end, the proxies deny what your rules deny, and deny a request that they get no decision for.

Envoy Gateway runs Envoy for the Kubernetes Gateway API. Its `SecurityPolicy` writes the `ext_authz` filter of [Connect Envoy](./connect-envoy.md) for you. This page shows how each setting of that guide maps to Envoy Gateway.

::: tip What this page ran
The outputs on this page come from a run on kind v0.33.0, with Kubernetes 1.37 and Envoy Gateway v1.10.0, whose proxies run Envoy 1.40. The run copied the example databases of the repository in place of the `geoipupdate` containers, which need a MaxMind account.
:::

## Prerequisites

- [Docker](https://docs.docker.com/get-started/get-docker/) and [kind](https://kind.sigs.k8s.io/docs/user/quick-start/#installation). On a cluster of your own, check its Kubernetes version in the [compatibility matrix](https://gateway.envoyproxy.io/news/releases/matrix/) of Envoy Gateway, and skip [Create a cluster](#create-a-cluster).
- `kubectl`, [Helm](https://helm.sh/docs/intro/install/) 3, and OpenSSL 3 for the certificates of [Encrypt the connection with TLS](#encrypt-the-connection-with-tls).
- The directory `central/` of the [Kubernetes manifests](./kubernetes.md), in your working directory.
- A MaxMind account ID and license key, in the files `account-id.txt` and `license-key.txt` ([Store the MaxMind account in a Secret](./kubernetes.md#store-the-maxmind-account-in-a-secret)).

## Create a cluster

Create a kind cluster of one node:

```sh
kind create cluster --name tessera-envoy-gateway
```

kind prints its steps, and ends with `Set kubectl context to "kind-tessera-envoy-gateway"`. Its network plugin enforces NetworkPolicy, which the manifests of tessera rely on.

## Install Envoy Gateway

Install Envoy Gateway v1.10.0 with its Helm chart, as [Install with Helm](https://gateway.envoyproxy.io/v1.10/install/install-helm/) describes. The chart installs the Gateway API CRDs too, v1.6.1 from the experimental channel, and those of Envoy Gateway, such as `SecurityPolicy`:

```sh
helm install eg oci://docker.io/envoyproxy/gateway-helm --version v1.10.0 --namespace envoy-gateway-system --create-namespace
```

```text
Pulled: docker.io/envoyproxy/gateway-helm:v1.10.0
Digest: sha256:dcb82a14c04b426615a71d97222c7edf9f5ff58b800d241e71ac5784ae6dc7b7
NAME: eg
LAST DEPLOYED: Thu Dec  3 08:08:22 2026
NAMESPACE: envoy-gateway-system
STATUS: deployed
REVISION: 1
TEST SUITE: None
NOTES:
...
```

When your cluster already has the Gateway API CRDs, install the chart without them, as [Install with Helm](https://gateway.envoyproxy.io/v1.10/install/install-helm/#installing-crds-separately) describes. Wait for the controller of Envoy Gateway:

```sh
kubectl wait --timeout=5m --namespace envoy-gateway-system deployment/envoy-gateway --for=condition=Available
```

```text
deployment.apps/envoy-gateway condition met
```

## Create a Gateway and a test upstream

The quickstart of Envoy Gateway creates a Gateway, a route and an upstream, in the namespace `default`:

```sh
kubectl apply --filename https://raw.githubusercontent.com/envoyproxy/gateway/v1.10.0/examples/kubernetes/quickstart.yaml --namespace default
```

```text
gatewayclass.gateway.networking.k8s.io/eg created
gateway.gateway.networking.k8s.io/eg created
serviceaccount/backend created
service/backend created
deployment.apps/backend created
httproute.gateway.networking.k8s.io/backend created
```

- The GatewayClass `eg` names the controller of Envoy Gateway.
- The Gateway `eg` listens for HTTP on port `80`. Envoy Gateway runs its Envoy proxies in a Deployment of the namespace `envoy-gateway-system`, behind a Service of type `LoadBalancer`.
- The HTTPRoute `backend` sends the requests for `www.example.com` to the Service `backend`.
- The Deployment `backend` is the test upstream: an echo server, which answers each request with a description of it in JSON.

Wait for the proxies:

```sh
kubectl wait --timeout=5m --namespace envoy-gateway-system deployment --selector gateway.envoyproxy.io/owning-gateway-name=eg --for=condition=Available
```

```text
deployment.apps/envoy-default-eg-e41e7b31 condition met
```

Envoy Gateway creates the Deployment of the proxies a few seconds after the Gateway. When the command answers `error: no matching resources found`, run it again.

The Gateway itself stays not programmed on kind:

```sh
kubectl get gateway eg --namespace default
```

```text
NAME   CLASS   ADDRESS   PROGRAMMED   AGE
eg     eg                False        12s
```

kind gives no external address to a Service of type `LoadBalancer`, so the Gateway has no address, and Envoy Gateway reports it as not programmed. The proxies run anyway. This page reaches them with `kubectl port-forward`, as the [quickstart](https://gateway.envoyproxy.io/v1.10/tasks/quickstart/) of Envoy Gateway does without a load balancer. Forward the local port `8888` to the Service of the proxies, and keep the command running:

```sh
export ENVOY_SERVICE=$(kubectl get service --namespace envoy-gateway-system --selector gateway.envoyproxy.io/owning-gateway-name=eg,gateway.envoyproxy.io/owning-gateway-namespace=default --output jsonpath='{.items[0].metadata.name}')
kubectl port-forward --namespace envoy-gateway-system service/$ENVOY_SERVICE 8888:80
```

```text
Forwarding from 127.0.0.1:8888 -> 10080
Forwarding from [::1]:8888 -> 10080
```

The proxies run without privileges, so Envoy Gateway maps the port `80` of the Gateway to the port `10080` of their pods. From a second terminal, send a request. Without tessera, the proxies send it on to the echo server:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8888/
```

```text
HTTP/1.1 200 OK
content-type: application/json
x-content-type-options: nosniff
date: Thu, 03 Dec 2026 07:09:24 GMT
content-length: 485

{
 "path": "/",
 "host": "www.example.com",
 "method": "GET",
 ...
```

## Deploy tessera

Deploy tessera as the [central service](./kubernetes.md#deploy-tessera-as-a-central-service) of the Kubernetes manifests, in the namespace `tessera`, with one change. Their NetworkPolicy `tessera` admits to the gRPC port the pods with the label `app.kubernetes.io/name: envoy` in the namespace `envoy`. The proxies of Envoy Gateway have that label, in the namespace `envoy-gateway-system`. In `central/tessera.yaml`, change the namespace of the first rule of the NetworkPolicy:

```yaml [tessera.yaml]
ingress:
  - from:
      - namespaceSelector:
          matchLabels:
            kubernetes.io/metadata.name: envoy-gateway-system
        podSelector:
          matchLabels:
            app.kubernetes.io/name: envoy
    ports:
      - port: grpc
```

When Envoy Gateway runs the proxies in another namespace, such as the namespace of the Gateway, admit that namespace instead. Then create the namespace and the Secret, and apply the directory:

```sh
kubectl create namespace tessera
kubectl create secret generic maxmind --namespace tessera --from-file=account-id=account-id.txt --from-file=license-key=license-key.txt
kubectl apply --kustomize central --namespace tessera
kubectl rollout status deployment/tessera --namespace tessera
```

```text
namespace/tessera created
secret/maxmind created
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

## Send the requests to tessera

A `SecurityPolicy` with `extAuth` gives the `ext_authz` filter to the proxies of its target. The policy lives in the namespace of the Gateway, `default`, and calls the Service `tessera` of the namespace `tessera`. Such a reference to another namespace needs a ReferenceGrant in the namespace of the Service:

```yaml [referencegrant.yaml]
apiVersion: gateway.networking.k8s.io/v1
kind: ReferenceGrant
metadata:
  name: envoy-gateway
  namespace: tessera
spec:
  from:
    - group: gateway.envoyproxy.io
      kind: SecurityPolicy
      namespace: default
  to:
    - group: ""
      kind: Service
      name: tessera
```

The policy:

```yaml [securitypolicy.yaml]
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: SecurityPolicy
metadata:
  name: tessera
  namespace: default
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: Gateway
      name: eg
  extAuth:
    failOpen: false
    statusOnError: 503
    timeout: 1s
    grpc:
      backendRefs:
        - name: tessera
          namespace: tessera
          port: 9001
```

- `targetRefs` attaches the policy to the Gateway `eg`. The proxies then ask tessera about every request, on every route of the Gateway ([Attach the policy to the Gateway](#attach-the-policy-to-the-gateway)).
- `grpc` calls tessera over gRPC, at port `9001` of the Service `tessera`. The proxies call the ready pods of the Service directly, and spread the calls across them.
- `failOpen: false` makes the proxies deny a request that they get no decision for. It is the default: write it, so that a change to it shows in a review ([Deny when tessera does not answer](#deny-when-tessera-does-not-answer)).
- `statusOnError` is the status of such a denial, here 503. A denial by tessera gets 403 by default, so you can tell the two apart.
- `timeout` bounds how long the proxies wait for a decision. Without it, they wait 10 seconds.
- `headersToExtAuth` is left out, so the proxies send tessera every header of the request. With a list, tessera receives only the headers that it names: your rules, `ua` and [`client_ip`](../reference/configuration.md#client-ip) then see no other ([Send every header to tessera](./connect-envoy.md#send-every-header-to-tessera)).
- `bodyToExtAuth` is left out, so the proxies do not send the body, which tessera does not read ([Leave the request body out](./connect-envoy.md#leave-the-request-body-out)).

Apply both files, and read the status of the policy:

```sh
kubectl apply --filename referencegrant.yaml --filename securitypolicy.yaml
kubectl get securitypolicy tessera --namespace default --output jsonpath='{.status.ancestors[*].conditions[*].message}'
```

```text
referencegrant.gateway.networking.k8s.io/envoy-gateway created
securitypolicy.gateway.envoyproxy.io/tessera created
Policy has been accepted.
```

The status can take a few seconds to appear: when the second command prints nothing, run it again. Any message other than `Policy has been accepted.` can mean that the proxies skip tessera: read it before you go on.

A target takes one `SecurityPolicy`: when the Gateway already has one, add the `extAuth` block to it. Otherwise Envoy Gateway applies the oldest policy, and the other one reports `Unable to target Gateway eg, another SecurityPolicy has already attached to it`. The proxies then skip tessera, without a 500.

::: warning Without the ReferenceGrant, every request gets 500
Envoy Gateway does not accept the policy, and its status says why: `ExtAuth: backend ref to Service tessera/tessera not permitted by any ReferenceGrant.` The proxies then answer every request of the Gateway with 500, without calling tessera.
:::

## Attach the policy to the Gateway

Attach the policy to the Gateway or to a route:

- A `SecurityPolicy` that targets the Gateway applies to every route of the Gateway, those added later included.
- A `SecurityPolicy` that targets an HTTPRoute applies to that route only. The proxies send the requests of the other routes on, undecided.

Attach it to the Gateway, so that a new route cannot skip tessera.

::: danger A more specific policy replaces the policy of the Gateway
A `SecurityPolicy` on a route, on one listener of the Gateway (`sectionName`) or on a ListenerSet replaces the policy of the Gateway for its target. It does so even when it sets no `extAuth`. For example, a policy with only `cors` on the HTTPRoute `backend` let `/admin/users` reach the upstream, undecided.

`mergeType: StrategicMerge` works on a route policy only. Envoy Gateway then merges it with the policy of the Gateway, `extAuth` included: leave `extAuth` out of it, or it changes the call to tessera for that route. On a listener or a ListenerSet, repeat the `extAuth` block of the policy `tessera`.

The status of the policy `tessera` names the routes and listeners where another policy replaces it, such as `This policy is being overridden by other securityPolicies for these routes: [default/backend]`.
:::

[Precedence](https://gateway.envoyproxy.io/v1.10/concepts/gateway_api_extensions/security-policy/#precedence) in the documentation of Envoy Gateway lists which policy applies to a request.

## Deny when tessera does not answer

With `failOpen: false`, the proxies deny a request when they get no decision for it:

- When a call to tessera fails, the proxies answer with `statusOnError`, here 503. A call fails when it takes longer than `timeout`, when tessera answers it with an error, or when a NetworkPolicy drops it.
- When the Service `tessera` has no ready pod, Envoy Gateway stops accepting the policy. Its status says `ExtAuth: no ready endpoints for the related Service tessera/tessera.` The proxies then answer every request of the Gateway with 500, without calling tessera ([Verify it](#verify-it)).

The manifests run two replicas of tessera ([Deploy tessera as a central service](./kubernetes.md#deploy-tessera-as-a-central-service)).

::: danger Keep failOpen false
With `failOpen: true`, the proxies allow every request that they get no decision for. Envoy Gateway also leaves tessera out when the policy is not valid, such as when the Service `tessera` has no ready pod. In a test with `failOpen: true` and tessera stopped, `/admin/users` reached the upstream.
:::

## Set the client address

Through `kubectl port-forward`, the proxies receive each request from the loopback interface of their pod, so tessera reads the client address `127.0.0.1`. In production, clients reach the proxies through a load balancer. Choose the source of the client address as [Set the client address](./client-address.md) describes, and configure Envoy Gateway to match.

When the load balancer passes the connections through and keeps their source address, keep the default `client_ip.from: peer`, and add no policy. The Service of the proxies has `externalTrafficPolicy: Local`, which [preserves the client source IP](https://kubernetes.io/docs/tasks/access-application-cluster/create-external-load-balancer/#preserving-the-client-source-ip). Use `x_forwarded_for` only when the load balancer appends to `X-Forwarded-For`. Otherwise the client writes the entry that tessera reads, and chooses its address.

When the load balancer appends the client address to `X-Forwarded-For`, give the Gateway a `ClientTrafficPolicy`. Set `clientIPDetection.xForwardedFor.numTrustedHops` to the number of proxies in front of the Gateway:

```yaml [clienttrafficpolicy.yaml]
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: ClientTrafficPolicy
metadata:
  name: client-address
  namespace: default
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: Gateway
      name: eg
  clientIPDetection:
    xForwardedFor:
      numTrustedHops: 1
```

Set [`client_ip.trusted_hops`](../reference/configuration.md#client-ip-trusted-hops) to the same number:

```yaml [config.yaml]
client_ip:
  from: x_forwarded_for
  trusted_hops: 1
```

- Envoy Gateway counts `numTrustedHops` from the right of the `X-Forwarded-For` header that the proxies receive. The proxies then append the address of the connection to the header that they send tessera.
- tessera skips `trusted_hops` entries from the right of that header, and reads the same address as the proxies. An entry that a client writes stays on the left, and tessera never reads it.
- The address of the connection to the proxies stays that of the load balancer. With the default `peer`, tessera would read the address of the load balancer: set `x_forwarded_for`, as above.

When the load balancer sends the PROXY protocol instead, give the `ClientTrafficPolicy` the field `proxyProtocol: {}`, and keep the default `peer`. The proxies then take the client address from the PROXY protocol header, and refuse a connection without one.

::: danger Count the proxies exactly
With a number above the proxies in front of the Gateway, tessera reads an entry that the client wrote. Let clients reach the proxies only through the load balancer ([Set the client address](./client-address.md#clients-come-through-proxies-that-append-to-x-forwarded-for)).
:::

## Keep the path and header settings

By default, the proxies of Envoy Gateway already have the settings of [Connect Envoy](./connect-envoy.md) on the path and the headers. A `ClientTrafficPolicy` can change them:

| Setting of Connect Envoy | Field of `ClientTrafficPolicy` | Default of Envoy Gateway |
| --- | --- | --- |
| [`normalize_path: true`](./connect-envoy.md#normalize-the-path) | None: always on | On |
| [`merge_slashes: true`](./connect-envoy.md#normalize-the-path) | `path.disableMergeSlashes` | Slashes merged |
| [`path_with_escaped_slashes_action`](./connect-envoy.md#normalize-the-path) | `path.escapedSlashesAction` | `UnescapeAndRedirect` |
| [`headers_with_underscores_action`](./connect-envoy.md#reject-header-names-with-underscores) | `headers.withUnderscoresAction` | `RejectRequest` |
| [`max_request_headers_kb`](./connect-envoy.md#keep-the-limit-on-header-size) | `headers.maxRequestHeaderLimit` | `60Ki` |

Keep these defaults, or a lower header limit. `escapedSlashesAction: RejectRequest` suits gRPC clients, and `withUnderscoresAction: DropHeader` drops such a header before tessera sees it. Normalization keeps the case of the path: `/Admin/users` reaches tessera as it is ([Normalize the path](./connect-envoy.md#normalize-the-path)).

## Encrypt the connection with TLS

With [`server.tls`](../reference/configuration.md#server-tls), tessera speaks TLS on its gRPC listener, and requires the client certificate of the proxies. A `BackendTLSPolicy` makes the proxies speak TLS to tessera and check its certificate. An `EnvoyProxy` gives them the client certificate.

1. Make the test certificates of step 1 of [Encrypt the connection with TLS](./connect-envoy.md#encrypt-the-connection-with-tls), in the directory `tls`. The certificate of tessera is for the name `tessera.example.com`, which the proxies check. tessera accepts every client certificate that `ca.crt` signs: in production, use an authority that signs only the client certificates of the proxies.

2. Store them in the cluster:

   ```sh
   kubectl create secret generic tessera-tls --namespace tessera --from-file=tls/tls.crt --from-file=tls/tls.key --from-file=tls/ca.crt
   kubectl create configmap tessera-ca --namespace tessera --from-file=tls/ca.crt
   kubectl create secret tls envoy-client --namespace envoy-gateway-system --cert=tls/envoy.crt --key=tls/envoy.key
   ```

   ```text
   secret/tessera-tls created
   configmap/tessera-ca created
   secret/envoy-client created
   ```

   - The Secret `tessera-tls` holds the files of tessera: its certificate, its key, and the authority that signs the client certificate.
   - The ConfigMap `tessera-ca` holds the authority that the proxies check the certificate of tessera against.
   - The Secret `envoy-client` holds the client certificate of the proxies, and its key.

3. In `central/config.yaml`, add `server.tls`:

   ```yaml [config.yaml]
   server:
     listen: ":9001"
     max_connection_age: 5m
     drain_delay: 20s
     tls:
       cert_file: /etc/tessera-tls/tls.crt
       key_file: /etc/tessera-tls/tls.key
       client_ca_file: /etc/tessera-tls/ca.crt
   ```

   In `central/tessera.yaml`, mount the Secret in the container `tessera`, next to the other volumes:

   ```yaml [tessera.yaml]
   volumeMounts:
     - name: tls
       mountPath: /etc/tessera-tls
       readOnly: true
   ```

   ```yaml [tessera.yaml]
   volumes:
     - name: tls
       secret:
         secretName: tessera-tls
   ```

   [Rotate the certificate](./deployment.md#rotate-the-certificate) explains how a renewed certificate reaches the proxies.

4. Write the policies of the proxies:

   ```yaml [backendtlspolicy.yaml]
   apiVersion: gateway.networking.k8s.io/v1
   kind: BackendTLSPolicy
   metadata:
     name: tessera
     namespace: tessera
   spec:
     targetRefs:
       - group: ""
         kind: Service
         name: tessera
         sectionName: grpc
     validation:
       caCertificateRefs:
         - group: ""
           kind: ConfigMap
           name: tessera-ca
       hostname: tessera.example.com
   ```

   ```yaml [envoyproxy.yaml]
   apiVersion: gateway.envoyproxy.io/v1alpha1
   kind: EnvoyProxy
   metadata:
     name: tessera-client
     namespace: envoy-gateway-system
   spec:
     backendTLS:
       clientCertificateRef:
         kind: Secret
         name: envoy-client
         namespace: envoy-gateway-system
   ```

   - The `BackendTLSPolicy` applies to the port `grpc` of the Service `tessera`. The proxies send `tessera.example.com` in the handshake, and check that the certificate of tessera has that name and that `tessera-ca` signs it.
   - The `EnvoyProxy` gives the client certificate to the proxies of the GatewayClass that names it. They present it to every backend that they reach over TLS.
   - The proxies offer TLS 1.2 and TLS 1.3, so tessera accepts them with [`server.tls.min_version: "1.3"`](../reference/configuration.md#server-tls-min-version) too.

5. Apply the changes of tessera, then those of the proxies, and name the `EnvoyProxy` in the GatewayClass `eg`. Between the two, the calls fail, and the proxies answer 503. The patch replaces the `parametersRef` of the GatewayClass: when your GatewayClass already names an `EnvoyProxy`, add `backendTLS.clientCertificateRef` to that one instead.

   ```sh
   kubectl apply --kustomize central --namespace tessera
   kubectl rollout status deployment/tessera --namespace tessera
   kubectl apply --filename backendtlspolicy.yaml --filename envoyproxy.yaml
   kubectl patch gatewayclass eg --type merge --patch '{"spec":{"parametersRef":{"group":"gateway.envoyproxy.io","kind":"EnvoyProxy","name":"tessera-client","namespace":"envoy-gateway-system"}}}'
   ```

   ```text
   serviceaccount/tessera unchanged
   configmap/tessera-config-mh5m489dkd created
   service/tessera unchanged
   deployment.apps/tessera configured
   poddisruptionbudget.policy/tessera configured
   networkpolicy.networking.k8s.io/tessera configured
   Waiting for deployment "tessera" rollout to finish: 1 out of 2 new replicas have been updated...
   Waiting for deployment "tessera" rollout to finish: 1 out of 2 new replicas have been updated...
   Waiting for deployment "tessera" rollout to finish: 1 out of 2 new replicas have been updated...
   Waiting for deployment "tessera" rollout to finish: 1 old replicas are pending termination...
   Waiting for deployment "tessera" rollout to finish: 1 old replicas are pending termination...
   deployment "tessera" successfully rolled out
   backendtlspolicy.gateway.networking.k8s.io/tessera created
   envoyproxy.gateway.envoyproxy.io/tessera-client created
   gatewayclass.gateway.networking.k8s.io/eg patched
   ```

6. Check that Envoy Gateway accepts the `BackendTLSPolicy`:

   ```sh
   kubectl get backendtlspolicy tessera --namespace tessera --output jsonpath='{.status.ancestors[*].conditions[*].message}'
   ```

   ```text
   Resolved all the Object references. Policy has been accepted.
   ```

   tessera writes a [`certificate_loaded`](../reference/logs.md#certificate-loaded) event at startup:

   ```sh
   kubectl logs --namespace tessera deployment/tessera --container tessera | grep certificate_loaded
   ```

   ```text
   Found 2 pods, using pod/tessera-7fd5c64b4b-mktgl
   ts=2026-12-03T07:09:47.534Z level=info msg=certificate_loaded not_after=2027-03-03T07:09:45Z duration_ms=0.213
   ```

   When the proxies answer every request with 503 after this step, see [Envoy cannot complete the TLS handshake](./troubleshooting.md#envoy-cannot-complete-the-tls-handshake).

## Verify it

With `kubectl port-forward` of [Create a Gateway and a test upstream](#create-a-gateway-and-a-test-upstream) still running, send a request that the policy allows. It reaches the echo server:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8888/
```

```text
HTTP/1.1 200 OK
content-type: application/json
x-content-type-options: nosniff
date: Thu, 03 Dec 2026 07:10:03 GMT
content-length: 485

{
 "path": "/",
 "host": "www.example.com",
 "method": "GET",
 ...
```

A request for the admin pages gets the response of the rule `admin`, and so does one whose path reaches them through `..`:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8888/admin/users
curl -i --path-as-is -H 'Host: www.example.com' http://127.0.0.1:8888/public/../admin/users
```

```text
HTTP/1.1 404 Not Found
date: Thu, 03 Dec 2026 07:10:03 GMT
content-length: 0

HTTP/1.1 404 Not Found
date: Thu, 03 Dec 2026 07:10:03 GMT
content-length: 0
```

tessera writes a [`decision`](../reference/logs.md#decision) event for each denial. The proxies normalize the second path before they ask tessera:

```sh
kubectl logs --namespace tessera --selector app.kubernetes.io/name=tessera --container tessera | grep msg=decision
```

```text
ts=2026-12-03T07:10:03.924Z level=warn msg=decision request_id=637f2842-bdf9-4f6e-9d11-a681a84d8ee5 host=www.example.com method=GET path=/admin/users client_ip=127.0.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.057
ts=2026-12-03T07:10:03.975Z level=warn msg=decision request_id=508da8fd-d67c-4502-87a8-ba7c8618f164 host=www.example.com method=GET path=/admin/users client_ip=127.0.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.059
```

The client address is `127.0.0.1`, since `kubectl port-forward` reaches the proxies from the loopback interface of their pod. Then stop tessera, and send the first request again:

```sh
kubectl scale deployment/tessera --namespace tessera --replicas 0
kubectl wait --namespace tessera --for=delete pod --selector app.kubernetes.io/name=tessera
curl -i -H 'Host: www.example.com' http://127.0.0.1:8888/
kubectl get securitypolicy tessera --namespace default --output jsonpath='{.status.ancestors[*].conditions[*].message}'
```

```text
deployment.apps/tessera scaled
pod/tessera-7fd5c64b4b-5zkfg condition met
pod/tessera-7fd5c64b4b-mktgl condition met
HTTP/1.1 500 Internal Server Error
date: Thu, 03 Dec 2026 07:10:14 GMT
content-length: 0

ExtAuth: no ready endpoints for the related Service tessera/tessera.
```

The proxies deny the request, as [Deny when tessera does not answer](#deny-when-tessera-does-not-answer) describes. Envoy Gateway can take a few seconds to change the status and the proxies. Meanwhile, a request can get 503: the call to a stopped pod fails, as in the first case of that section. Start tessera again:

```sh
kubectl scale deployment/tessera --namespace tessera --replicas 2
kubectl rollout status deployment/tessera --namespace tessera
```

```text
deployment.apps/tessera scaled
Waiting for deployment "tessera" rollout to finish: 0 out of 2 new replicas have been updated...
Waiting for deployment "tessera" rollout to finish: 0 of 2 updated replicas are available...
Waiting for deployment "tessera" rollout to finish: 1 of 2 updated replicas are available...
deployment "tessera" successfully rolled out
```

Envoy Gateway accepts the policy again once a pod is ready, and the proxies ask tessera again:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8888/admin/users
```

```text
HTTP/1.1 404 Not Found
date: Thu, 03 Dec 2026 07:10:20 GMT
content-length: 0
```

When you are done, delete the cluster:

```sh
kind delete cluster --name tessera-envoy-gateway
```

```text
Deleting cluster "tessera-envoy-gateway" ...
Deleted nodes: ["tessera-envoy-gateway-control-plane"]
```

## Next steps

- [Deploy on Kubernetes](./kubernetes.md): the manifests of tessera, its probes, its memory and its network policies.
- [Set the client address](./client-address.md): read the client address behind your load balancer.
- [Monitor with Prometheus](./monitoring.md): scrape the admin port of tessera, and alert on what matters.
- [Security model](../architecture/security.md): what tessera trusts, and what Envoy must do.
