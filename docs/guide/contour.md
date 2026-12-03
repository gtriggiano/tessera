---
description: "Install Contour on a kind cluster, deploy tessera as a central service, and make Contour's Envoy ask tessera about every request of an HTTPProxy."
---

# Use tessera with Contour

Configure [Contour](https://projectcontour.io/) so that its Envoy asks **tessera** about every request of an HTTPProxy, on a local kind cluster. At the end, tessera allows and denies requests through Contour, and Envoy denies a request that it gets no decision for.

::: tip What this page runs
This page uses Contour 1.33.8, with its Envoy 1.38.9. Contour tests this release on Kubernetes 1.35 to 1.37. The outputs come from a run on [kind](https://kind.sigs.k8s.io/), with the example databases in place of the MaxMind download, as in [Deploy on Kubernetes](./kubernetes.md).
:::

## Prerequisites

- Docker, and kind 0.33.0, which creates nodes with Kubernetes 1.37.
- `kubectl`, OpenSSL 3 and `curl`.
- The directory `central/` of the [Kubernetes examples](https://github.com/gtriggiano/tessera/tree/v{{VERSION}}/docs/examples/kubernetes), copied to your working directory. [Deploy tessera as a central service](./kubernetes.md#deploy-tessera-as-a-central-service) explains its files.
- A MaxMind account ID and license key, in the files `account-id.txt` and `license-key.txt` ([Store the MaxMind account in a Secret](./kubernetes.md#store-the-maxmind-account-in-a-secret)).

## Create a kind cluster

Contour's [kind guide](https://projectcontour.io/docs/1.33/guides/kind/) creates a cluster of two nodes. Contour's Envoy receives requests on ports 80 and 443 of the worker node, and that guide maps them to the same ports on your machine. This page maps them to ports `9080` and `9443` on your loopback interface, which are less often in use. Save the configuration as `kind-config.yaml`:

```yaml [kind-config.yaml]
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
  - role: worker
    extraPortMappings:
      - containerPort: 80
        hostPort: 9080
        listenAddress: 127.0.0.1
      - containerPort: 443
        hostPort: 9443
        listenAddress: 127.0.0.1
```

Create the cluster:

```sh
kind create cluster --name tessera-contour --config kind-config.yaml
```

kind ends with `Set kubectl context to "kind-tessera-contour"`: `kubectl` now uses the new cluster. Wait for its nodes:

```sh
kubectl wait --for condition=Ready nodes --all --timeout 2m
kubectl get nodes
```

```text
node/tessera-contour-control-plane condition met
node/tessera-contour-worker condition met
NAME                            STATUS   ROLES           AGE   VERSION
tessera-contour-control-plane   Ready    control-plane   28s   v1.37.0
tessera-contour-worker          Ready    <none>          12s   v1.37.0
```

## Install Contour

Apply Contour's quickstart manifest, version 1.33.8. It creates the namespace `projectcontour`, with the Contour Deployment, and Envoy as a DaemonSet on ports 80 and 443 of the worker node:

```sh
kubectl apply -f https://raw.githubusercontent.com/projectcontour/contour/v1.33.8/examples/render/contour.yaml
```

```text
namespace/projectcontour created
serviceaccount/contour created
serviceaccount/envoy created
...
deployment.apps/contour created
daemonset.apps/envoy created
```

Wait for Contour and Envoy:

```sh
kubectl rollout status deployment/contour --namespace projectcontour
kubectl rollout status daemonset/envoy --namespace projectcontour
kubectl get pods --namespace projectcontour
```

```text
Waiting for deployment "contour" rollout to finish: 0 of 2 updated replicas are available...
Waiting for deployment "contour" rollout to finish: 1 of 2 updated replicas are available...
deployment "contour" successfully rolled out
Waiting for daemon set "envoy" rollout to finish: 0 of 1 updated pods are available...
daemon set "envoy" successfully rolled out
NAME                            READY   STATUS      RESTARTS   AGE
contour-certgen-v1-33-8-4q6cl   0/1     Completed   0          18s
contour-f547bff6b-74mf8         1/1     Running     0          18s
contour-f547bff6b-xm987         1/1     Running     0          18s
envoy-4n8mq                     2/2     Running     0          18s
```

The job `contour-certgen` makes the certificates that Contour and Envoy use between them, then ends.

## Deploy tessera

Create the namespace `tessera`, and the Secret with the MaxMind account:

```sh
kubectl create namespace tessera
kubectl create secret generic maxmind --namespace tessera --from-file=account-id=account-id.txt --from-file=license-key=license-key.txt
```

```text
namespace/tessera created
secret/maxmind created
```

In the manifests, the NetworkPolicy `tessera` admits only the Envoy pods of the namespace `envoy` to the gRPC listener. Contour's Envoy pods are in the namespace `projectcontour`, with the label `app: envoy`. Change the policy at the end of `central/tessera.yaml` to admit them:

```yaml [tessera.yaml]
# The gRPC listener only from the Envoy pods of Contour, and the admin
# listener only from the namespace monitoring. The kubelet probes come from
# the node, which a NetworkPolicy does not block.
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: tessera
  labels:
    app.kubernetes.io/name: tessera
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: tessera
  policyTypes: [Ingress]
  ingress:
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: projectcontour
          podSelector:
            matchLabels:
              app: envoy
      ports:
        - port: grpc
    - from:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: monitoring
      ports:
        - port: admin
```

Envoy calls each pod of tessera at its own address, so the policy applies to every call. Apply the directory, and wait for the pods:

```sh
kubectl apply --kustomize central --namespace tessera
kubectl rollout status deployment/tessera --namespace tessera
kubectl get pods --namespace tessera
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
NAME                       READY   STATUS    RESTARTS   AGE
tessera-7ccbf6bcf5-j54b6   2/2     Running   0          5s
tessera-7ccbf6bcf5-tk7c6   2/2     Running   0          5s
```

## Register tessera with Contour

Contour sends the authorization checks of a virtual host to an [`ExtensionService`](https://projectcontour.io/docs/1.33/config/api/#projectcontour.io/v1alpha1.ExtensionService), which names the Services that answer them. Save this one as `extensionservice.yaml`:

```yaml [extensionservice.yaml]
apiVersion: projectcontour.io/v1alpha1
kind: ExtensionService
metadata:
  name: tessera
  namespace: tessera
spec:
  protocol: h2c
  services:
    - name: tessera
      port: 9001
  loadBalancerPolicy:
    strategy: RoundRobin
```

- The ExtensionService is in the namespace `tessera`. Contour requires it in the namespace of the Services it names.
- `protocol: h2c` is gRPC over HTTP/2 without TLS. The default, `h2`, is over TLS ([Encrypt the connection with TLS](#encrypt-the-connection-with-tls)).
- `services` names the Service `tessera` and its gRPC port. Envoy reads the endpoints of the Service, and calls the ready pods at their own addresses.
- `loadBalancerPolicy` spreads the calls across the pods. `RoundRobin`, one pod after the other, is the default, written here to show where to change it.

Envoy spreads the calls itself, so it does not need [`server.max_connection_age`](../reference/configuration.md#server-max-connection-age) of the manifests to reach every pod. Keep it for [TLS](#encrypt-the-connection-with-tls): a renewed certificate reaches Envoy on a new connection.

Apply it, and wait for Contour to accept it:

```sh
kubectl apply -f extensionservice.yaml
kubectl wait --for condition=Valid extensionservice/tessera --namespace tessera
```

```text
extensionservice.projectcontour.io/tessera created
extensionservice.projectcontour.io/tessera condition met
```

## Deploy a test upstream

The upstream on this page is [whoami](https://github.com/traefik/whoami), which answers each request with the request it received. Save it as `whoami.yaml`:

```yaml [whoami.yaml]
apiVersion: apps/v1
kind: Deployment
metadata:
  name: whoami
  namespace: app
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: whoami
  template:
    metadata:
      labels:
        app.kubernetes.io/name: whoami
    spec:
      automountServiceAccountToken: false
      containers:
        - name: whoami
          image: traefik/whoami:v1.12.0@sha256:c4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44
          args: [--port, "8080"]
          ports:
            - name: http
              containerPort: 8080
          securityContext:
            runAsNonRoot: true
            runAsUser: 65532
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: [ALL]
---
apiVersion: v1
kind: Service
metadata:
  name: whoami
  namespace: app
spec:
  selector:
    app.kubernetes.io/name: whoami
  ports:
    - name: http
      port: 80
      targetPort: http
```

Create its namespace, apply it, and wait for its pod:

```sh
kubectl create namespace app
kubectl apply -f whoami.yaml
kubectl rollout status deployment/whoami --namespace app
```

```text
namespace/app created
deployment.apps/whoami created
service/whoami created
Waiting for deployment "whoami" rollout to finish: 0 of 1 updated replicas are available...
deployment "whoami" successfully rolled out
```

## Ask tessera about the requests of an HTTPProxy

Contour accepts `authorization` only on a virtual host with TLS. Make a certificate for `www.example.com`, valid for 30 days, and store it in a Secret:

```sh
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 30 -subj '/CN=www.example.com' -addext 'subjectAltName=DNS:www.example.com' -keyout www.key -out www.crt
kubectl create secret tls www --namespace app --cert www.crt --key www.key
```

```text
-----
secret/www created
```

Save the HTTPProxy as `httpproxy.yaml`:

```yaml [httpproxy.yaml]
apiVersion: projectcontour.io/v1
kind: HTTPProxy
metadata:
  name: www
  namespace: app
spec:
  virtualhost:
    fqdn: www.example.com
    tls:
      secretName: www
    authorization:
      extensionRef:
        name: tessera
        namespace: tessera
      failOpen: false
      responseTimeout: 1s
  routes:
    - services:
        - name: whoami
          port: 80
```

- `tls.secretName` names the Secret with the certificate of the virtual host.
- `authorization.extensionRef` names tessera's ExtensionService. Envoy asks tessera about every request of the virtual host, before it routes the request.
- `failOpen: false` is the default: Envoy denies a request that it gets no decision for ([Deny when tessera does not answer](#deny-when-tessera-does-not-answer)).
- `responseTimeout` bounds how long Envoy waits for a decision. Without it, Envoy waits for the `timeoutPolicy.response` of the ExtensionService, and without that for 200 ms, Envoy's default.
- `withRequestBody` stays unset, so that Envoy does not send the body ([Leave the request body out](./connect-envoy.md#leave-the-request-body-out)).

Apply it, and check its status:

```sh
kubectl apply -f httpproxy.yaml
kubectl get httpproxy --namespace app
```

```text
httpproxy.projectcontour.io/www created
NAME   FQDN              TLS SECRET   STATUS   STATUS DESCRIPTION
www    www.example.com   www          valid    Valid HTTPProxy
```

Contour configures Envoy a few seconds after each change on this page, such as a new HTTPProxy, a restart of Contour or a rollout of tessera. When a command gives another output than the one shown, run it again.

A virtual host without TLS cannot have `authorization`. For such hosts, Contour offers a [global external authorization](https://projectcontour.io/docs/1.33/guides/external-authorization/#global-external-authorization) in its configuration file, which this page does not use.

## Send requests through Contour

In the commands below, `--resolve` sends the requests for `www.example.com` to port `9443` of your machine, and `--cacert` trusts the certificate you made. A request that the policy allows reaches the upstream, whoami, which writes the request it received:

```sh
curl -sS -i --cacert www.crt --resolve www.example.com:9443:127.0.0.1 https://www.example.com:9443/
```

```text
HTTP/2 200 
date: Thu, 03 Dec 2026 07:11:11 GMT
content-length: 431
content-type: text/plain; charset=utf-8
x-envoy-upstream-service-time: 1
vary: Accept-Encoding
server: envoy

Hostname: whoami-76449969f9-8hvbj
IP: 127.0.0.1
IP: ::1
IP: 10.244.1.8
IP: fe80::e8e1:caff:fe33:fcb
RemoteAddr: 10.244.1.5:48428
GET / HTTP/1.1
Host: www.example.com:9443
User-Agent: curl/8.7.1
Accept: */*
X-Envoy-Expected-Rq-Timeout-Ms: 15000
X-Envoy-External-Address: 172.21.0.1
X-Forwarded-For: 172.21.0.1
X-Forwarded-Proto: https
X-Request-Id: 8b9d72f3-c338-4018-88d6-9ef911d846a9
X-Request-Start: t=1796281871.871
```

A request for the admin pages gets the response of the rule `admin`:

```sh
curl -sS -i --cacert www.crt --resolve www.example.com:9443:127.0.0.1 https://www.example.com:9443/admin/users
```

```text
HTTP/2 404 
vary: Accept-Encoding
date: Thu, 03 Dec 2026 07:11:11 GMT
server: envoy
```

tessera writes a [`decision`](../reference/logs.md#decision) event for the denial. Read the events of both pods:

```sh
kubectl logs --namespace tessera --selector app.kubernetes.io/name=tessera --container tessera | grep msg=decision
```

```text
ts=2026-12-03T07:11:11.913Z level=warn msg=decision request_id=29fe2efa-8e4d-40fe-ad65-0b3fb4042865 host=www.example.com method=GET path=/admin/users client_ip=172.21.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.369
```

The client address, `client_ip`, is the address that Envoy received the connection from: in kind, the Docker network's gateway ([Set the client address](#set-the-client-address)).

## Keep tessera in front of every route

Every route of the HTTPProxy inherits its `authorization`. These settings let requests reach the upstream without a decision:

- `authPolicy.disabled: true` on a route makes Envoy skip tessera for that route ([Client authorization](https://projectcontour.io/docs/1.33/config/client-authorization/)). Keep it for paths that every client may reach, such as a health check. An HTTPProxy that this one includes, from any namespace, can set it on its own routes.
- `authorization.authPolicy.disabled: true` on the virtual host makes every route skip tessera, the included routes too, unless a route sets `authPolicy.disabled: false`.
- `tcpproxy` on the HTTPProxy makes Envoy send the decrypted connection to a Service, without its HTTP filters. tessera sees none of its requests, though Contour accepts the `authorization`.
- `permitInsecure: true` makes the route answer over HTTP too, on port 80. Envoy asks tessera on its HTTP listener only when the global external authorization is on, so the requests over HTTP reach the upstream undecided.
- Another HTTPProxy, an Ingress or a Gateway API route to the same Service reaches it without this `authorization`. Give each of them its own, or use the [global external authorization](https://projectcontour.io/docs/1.33/guides/external-authorization/#global-external-authorization).

::: danger permitInsecure bypasses tessera
A route with `permitInsecure: true` sends its requests over HTTP to the upstream, and tessera never sees them. A client then chooses HTTP to get past your rules.
:::

`disablePermitInsecure: true` in the Contour configuration makes Contour ignore `permitInsecure` in every HTTPProxy. The quickstart keeps that configuration in the ConfigMap `contour`, with every setting at its default. In a cluster with its own Contour configuration, add `disablePermitInsecure: true` to it instead. Here, replace the ConfigMap with this one, saved as `contour-config.yaml`:

```yaml [contour-config.yaml]
apiVersion: v1
kind: ConfigMap
metadata:
  name: contour
  namespace: projectcontour
data:
  contour.yaml: |
    disablePermitInsecure: true
```

Contour reads its configuration at startup. Apply the ConfigMap, then restart Contour:

```sh
kubectl apply -f contour-config.yaml
kubectl rollout restart deployment/contour --namespace projectcontour
kubectl rollout status deployment/contour --namespace projectcontour
```

```text
configmap/contour configured
deployment.apps/contour restarted
Waiting for deployment "contour" rollout to finish: 1 out of 2 new replicas have been updated...
Waiting for deployment "contour" rollout to finish: 1 out of 2 new replicas have been updated...
Waiting for deployment "contour" rollout to finish: 1 out of 2 new replicas have been updated...
Waiting for deployment "contour" rollout to finish: 1 old replicas are pending termination...
Waiting for deployment "contour" rollout to finish: 1 old replicas are pending termination...
Waiting for deployment "contour" rollout to finish: 1 old replicas are pending termination...
deployment "contour" successfully rolled out
```

Over HTTP, every route answers with a redirect to HTTPS, without asking tessera:

```sh
curl -sS -i -H 'Host: www.example.com' http://127.0.0.1:9080/admin/users
```

```text
HTTP/1.1 301 Moved Permanently
location: https://www.example.com/admin/users
vary: Accept-Encoding
date: Thu, 03 Dec 2026 07:11:20 GMT
server: envoy
content-length: 0
```

## Deny when tessera does not answer

With `failOpen: false`, Envoy denies a request that it gets no decision for: when tessera is unreachable, too slow, or ends the call with an error. Contour sets the status of such a denial, `status_on_error`, to `403`, and offers no setting for it. A `403` from Envoy can then be a denial by tessera or a failed call.

::: danger Leave failOpen at false
With `failOpen: true`, Envoy allows every request that it gets no decision for. A client that makes tessera slow or unreachable gets through.
:::

Stop tessera, and send the request that the policy allows:

```sh
kubectl scale deployment/tessera --namespace tessera --replicas 0
kubectl wait --for delete pod --selector app.kubernetes.io/name=tessera --namespace tessera --timeout 2m
curl -sS -i --cacert www.crt --resolve www.example.com:9443:127.0.0.1 https://www.example.com:9443/
```

```text
deployment.apps/tessera scaled
pod/tessera-7ccbf6bcf5-j54b6 condition met
pod/tessera-7ccbf6bcf5-tk7c6 condition met
HTTP/2 403 
vary: Accept-Encoding
date: Thu, 03 Dec 2026 07:11:26 GMT
server: envoy
```

Envoy counts the failed calls apart from the denials. Its admin interface listens on port `9001` on its pod's loopback interface, with read-only endpoints. Forward port `19001` on your machine to it, and keep the command running:

```sh
kubectl port-forward --namespace projectcontour daemonset/envoy 19001:9001
```

```text
Forwarding from 127.0.0.1:19001 -> 9001
Forwarding from [::1]:19001 -> 9001
```

From a second terminal, read the counters of the HTTPS listener's `ext_authz` filter:

```sh
curl -s http://127.0.0.1:19001/stats | grep -E '^http.ingress_https.ext_authz.(ok|denied|error):'
```

```text
http.ingress_https.ext_authz.denied: 1
http.ingress_https.ext_authz.error: 1
http.ingress_https.ext_authz.ok: 1
```

`error` counts the calls that failed, `denied` the denials of tessera, and `ok` the requests it allowed. Start tessera again:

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

## Set the client address

Contour configures Envoy with `use_remote_address: true`, so Envoy appends the address of each connection to `X-Forwarded-For`. In kind, no proxy stands in front of Envoy: keep the default source of tessera, `peer`.

Behind a load balancer or other proxies that append to `X-Forwarded-For`, give Contour and tessera the same number of proxies, here one:

1. Set `network.num-trusted-hops` in the Contour configuration, which Envoy gets as `xff_num_trusted_hops` ([Network configuration](https://projectcontour.io/docs/1.33/configuration/#network-configuration)). Apply the ConfigMap, and restart Contour, as in [Keep tessera in front of every route](#keep-tessera-in-front-of-every-route):

   ```yaml [contour-config.yaml]
   data:
     contour.yaml: |
       disablePermitInsecure: true
       network:
         num-trusted-hops: 1
   ```

2. Set [`client_ip.trusted_hops`](../reference/configuration.md#client-ip-trusted-hops) in `central/config.yaml`, and apply the directory again:

   ```yaml [config.yaml]
   client_ip:
     from: x_forwarded_for
     trusted_hops: 1
   ```

With `peer`, tessera reads the address of the connection, whatever `num-trusted-hops` says. [Set the client address](./client-address.md) explains each source, and why the count of proxies must be exact. Behind a load balancer that sends the PROXY protocol, enable it in Contour with the flag `--use-proxy-protocol` of `contour serve` ([PROXY protocol](https://projectcontour.io/docs/1.33/guides/proxy-proto/)), and keep `peer`.

## Normalize the path

Contour configures Envoy to normalize the path before tessera sees it, with two of the settings that [Normalize the path](./connect-envoy.md#normalize-the-path) recommends:

- `normalize_path` resolves the `.` and `..` segments, always.
- `merge_slashes` merges adjacent slashes, unless the configuration of Contour sets `disableMergeSlashes: true`.

`--path-as-is` makes `curl` send the `..` segment as it is. Envoy resolves it, and tessera denies `/admin/users`:

```sh
curl -sS -i --path-as-is --cacert www.crt --resolve www.example.com:9443:127.0.0.1 https://www.example.com:9443/public/../admin/users
```

```text
HTTP/2 404 
vary: Accept-Encoding
date: Thu, 03 Dec 2026 07:11:32 GMT
server: envoy
```

Contour does not set `path_with_escaped_slashes_action`, and offers no setting for it. Envoy then sends the encoded slashes `%2F` and `%5C` as they are, to tessera and to the upstream. This request passes the rules, since its path does not start with `/admin`:

```sh
curl -sS --cacert www.crt --resolve www.example.com:9443:127.0.0.1 https://www.example.com:9443/public%2F..%2Fadmin/users | grep '^GET'
```

```text
GET /public%2F..%2Fadmin/users HTTP/1.1
```

An upstream that decodes `%2F` before it resolves `..` serves `/admin/users`. Deny such paths with a rule ([Add rules for what Contour lets through](#add-rules-for-what-contour-lets-through)).

Normalization keeps the case of the path. When your upstream ignores case, write the conditions on the path as [Normalize the path](./connect-envoy.md#normalize-the-path) describes.

## Reject header names with underscores

Contour does not set `headers_with_underscores_action`, and offers no setting for it. Envoy keeps its default, `ALLOW`, and sends on a header such as `x_client_country`. tessera does not replace it, since it is not the upstream header `x-client-country` of the manifests:

```sh
curl -sS --cacert www.crt --resolve www.example.com:9443:127.0.0.1 -H 'x_client_country: IT' https://www.example.com:9443/ | grep -i '^x_client'
```

```text
X_client_country: IT
```

An upstream that reads headers as CGI meta-variables takes this header for the upstream header ([Reject header names with underscores](./connect-envoy.md#reject-header-names-with-underscores)). Contour does not set `max_request_headers_kb` either: Envoy keeps its default of 60 KiB, as [Keep the limit on header size](./connect-envoy.md#keep-the-limit-on-header-size) recommends.

## Add rules for what Contour lets through

Two rules of tessera deny what Envoy lets through under Contour, with the status `400`. Add them at the top of `policy.rules` in `central/config.yaml`, before any rule that allows:

```yaml [config.yaml]
policy:
  rules:
    - name: encoded-slashes
      description: Encoded slashes and backslashes, which Contour sends on as they are.
      action: deny
      when: request.path.matches("(?i)%(2f|5c)")
      response:
        status: 400

    - name: underscore-headers
      description: Header names with an underscore, which Contour sends on.
      action: deny
      when: request.headers.exists(name, name.contains("_"))
      response:
        status: 400
```

- `encoded-slashes` denies a path with `%2F` or `%5C`, in either case. `request.path` ends at the first `?`, so a query can hold them.
- `underscore-headers` denies a request with an underscore in a header name, as `REJECT_REQUEST` does in Envoy.

Some upstreams accept an encoded slash in a path segment, and some clients or outer proxies send header names with an underscore. Try each rule first with `mode: audit`, and check what it would deny ([Audit a rule](./policy-rules.md#audit-a-rule)).

Apply the directory again, which rolls out new pods ([Change the configuration](./kubernetes.md#change-the-configuration)):

```sh
kubectl apply --kustomize central --namespace tessera
kubectl rollout status deployment/tessera --namespace tessera
```

```text
serviceaccount/tessera unchanged
configmap/tessera-config-6km9k4h9mf created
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
```

Both requests now get `400`:

```sh
curl -sS -i --cacert www.crt --resolve www.example.com:9443:127.0.0.1 https://www.example.com:9443/public%2F..%2Fadmin/users
curl -sS -i --cacert www.crt --resolve www.example.com:9443:127.0.0.1 -H 'x_client_country: IT' https://www.example.com:9443/
```

```text
HTTP/2 400 
vary: Accept-Encoding
date: Thu, 03 Dec 2026 07:11:37 GMT
server: envoy
HTTP/2 400 
vary: Accept-Encoding
date: Thu, 03 Dec 2026 07:11:37 GMT
server: envoy
```

## Encrypt the connection with TLS

With `protocol: h2`, Envoy calls tessera over TLS, and `validation` makes it check tessera's certificate. With a client certificate in the Contour configuration, Envoy presents it, and [`server.tls.client_ca_file`](../reference/configuration.md#server-tls-client-ca-file) makes tessera require it.

1. Make a directory `tls`, and run in it the commands of step 1 in [Encrypt the connection with TLS](./connect-envoy.md#encrypt-the-connection-with-tls). tessera's certificate has the name `tessera.example.com`.

2. Store them in Secrets. tessera gets its certificate, its key and the authority of the client certificate. Contour gets the authority alone, in the namespace `tessera`, and Envoy's client certificate, in the namespace `projectcontour`:

   ```sh
   kubectl create secret generic tessera-tls --namespace tessera --from-file=tls/tls.crt --from-file=tls/tls.key --from-file=tls/ca.crt
   kubectl create secret generic tessera-ca --namespace tessera --from-file=tls/ca.crt
   kubectl create secret tls envoy-client --namespace projectcontour --cert tls/envoy.crt --key tls/envoy.key
   ```

   ```text
   secret/tessera-tls created
   secret/tessera-ca created
   secret/envoy-client created
   ```

3. Name the client certificate in `contour-config.yaml`, with `tls.envoy-client-certificate` ([Envoy client certificate](https://projectcontour.io/docs/1.33/configuration/#envoy-client-certificate)). Envoy presents it to every service that it reaches over TLS, tessera included:

   ```yaml [contour-config.yaml]
   apiVersion: v1
   kind: ConfigMap
   metadata:
     name: contour
     namespace: projectcontour
   data:
     contour.yaml: |
       disablePermitInsecure: true
       tls:
         envoy-client-certificate:
           name: envoy-client
           namespace: projectcontour
   ```

   Apply it, and restart Contour, as in [Keep tessera in front of every route](#keep-tessera-in-front-of-every-route).

4. In `extensionservice.yaml`, change the protocol to `h2`, and add `validation`:

   ```yaml [extensionservice.yaml]
   apiVersion: projectcontour.io/v1alpha1
   kind: ExtensionService
   metadata:
     name: tessera
     namespace: tessera
   spec:
     protocol: h2
     validation:
       caSecret: tessera-ca
       subjectName: tessera.example.com
     services:
       - name: tessera
         port: 9001
     loadBalancerPolicy:
       strategy: RoundRobin
   ```

   - `caSecret` names the Secret of the authority, with the key `ca.crt`, in the namespace of the ExtensionService.
   - `subjectName` is the name that Envoy checks in tessera's certificate. Envoy sends it in the handshake too, as SNI.

5. Add [`server.tls`](../reference/configuration.md#server-tls) to the `server` block of `central/config.yaml`:

   ```yaml [config.yaml]
   server:
     listen: ":9001"
     max_connection_age: 5m
     drain_delay: 20s
     tls:
       cert_file: /run/secrets/tls/tls.crt
       key_file: /run/secrets/tls/tls.key
       client_ca_file: /run/secrets/tls/ca.crt
   ```

   In `central/tessera.yaml`, add the Secret `tessera-tls` as a volume of the pod, and mount it in the container `tessera`. Add this item to the `volumeMounts` of the container:

   ```yaml [tessera.yaml]
   volumeMounts:
     - name: tls
       mountPath: /run/secrets/tls
       readOnly: true
   ```

   Then add this item to the `volumes` of the pod:

   ```yaml [tessera.yaml]
   volumes:
     - name: tls
       secret:
         secretName: tessera-tls
   ```

6. Apply the ExtensionService and the directory, and wait for the pods:

   ```sh
   kubectl apply -f extensionservice.yaml
   kubectl apply --kustomize central --namespace tessera
   kubectl rollout status deployment/tessera --namespace tessera
   ```

   ```text
   extensionservice.projectcontour.io/tessera configured
   serviceaccount/tessera unchanged
   configmap/tessera-config-4799h2d9d9 created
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
   ```

   Until the rollout ends, Envoy calls over TLS the pods that still answer without it, and denies those requests with `403`.

::: warning Envoy offers TLS 1.2 at most to tessera
Contour does not apply its `cluster.upstream-tls` settings to an ExtensionService, so Envoy offers TLS 1.2 at most. Keep [`server.tls.min_version`](../reference/configuration.md#server-tls-min-version) at its default, `"1.2"`. With `"1.3"`, every handshake fails, and Envoy denies every request.
:::

## Verify it

Check that Contour accepts the HTTPProxy:

```sh
kubectl get httpproxy --namespace app
```

```text
NAME   FQDN              TLS SECRET   STATUS   STATUS DESCRIPTION
www    www.example.com   www          valid    Valid HTTPProxy
```

Send a request that the policy allows. Envoy now calls tessera over TLS:

```sh
curl -sS -i --cacert www.crt --resolve www.example.com:9443:127.0.0.1 https://www.example.com:9443/
```

```text
HTTP/2 200 
...
```

Send one that the policy denies:

```sh
curl -sS -i --cacert www.crt --resolve www.example.com:9443:127.0.0.1 https://www.example.com:9443/admin/users
```

```text
HTTP/2 404 
vary: Accept-Encoding
date: Thu, 03 Dec 2026 07:11:46 GMT
server: envoy
```

Each new tessera pod writes a [`certificate_loaded`](../reference/logs.md#certificate-loaded) event at startup. One of them writes the `decision` event of the denial:

```sh
kubectl logs --namespace tessera --selector app.kubernetes.io/name=tessera --container tessera | grep -E 'msg=certificate_loaded|path=/admin/users'
```

```text
ts=2026-12-03T07:11:42.936Z level=info msg=certificate_loaded not_after=2027-03-03T07:11:38Z duration_ms=0.213
ts=2026-12-03T07:11:47.215Z level=warn msg=decision request_id=071f7e2b-535f-42bd-ad04-16e326bc2c96 host=www.example.com method=GET path=/admin/users client_ip=172.21.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.052
ts=2026-12-03T07:11:43.923Z level=info msg=certificate_loaded not_after=2027-03-03T07:11:38Z duration_ms=0.16
```

With the port forward of [Deny when tessera does not answer](#deny-when-tessera-does-not-answer) still running, Envoy counts its handshakes with tessera by TLS version:

```sh
curl -s http://127.0.0.1:19001/stats | grep '^cluster.extension_tessera_tessera.ssl.versions'
```

```text
cluster.extension_tessera_tessera.ssl.versions.TLSv1.2: 2
```

When you are done, stop the port forward, and delete the cluster:

```sh
kind delete cluster --name tessera-contour
```

```text
Deleting cluster "tessera-contour" ...
Deleted nodes: ["tessera-contour-worker" "tessera-contour-control-plane"]
```

## Next steps

- [Connect Envoy](./connect-envoy.md): every setting that tessera needs from Envoy, and why.
- [Deploy on Kubernetes](./kubernetes.md): the manifests of the central service, and the memory to give tessera.
- [Set the client address](./client-address.md): read the client address behind your load balancer.
- [Monitor with Prometheus](./monitoring.md): scrape the admin listener, and alert on what matters.
