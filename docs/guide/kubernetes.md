---
description: "Deploy tessera on Kubernetes from tested manifests, as a central service or next to Envoy in its pod, with probes, limits, NetworkPolicies and fresh databases."
---

# Deploy on Kubernetes

Deploy **tessera** on Kubernetes from the example manifests, as a central service or next to Envoy in its pod. At the end, the pods are ready, Envoy asks tessera about every request, and only Envoy and Prometheus reach its ports.

The manifests are in the [`docs/examples/kubernetes/` directory](https://github.com/gtriggiano/tessera/tree/v{{VERSION}}/docs/examples/kubernetes) of each release, and name the image of that release. Copy the directory, and adapt the files as this page describes. The manifests of a release candidate name the latest release instead: to try the candidate, change the image to its tag.

::: tip What the tests of tessera run
The continuous integration of tessera applies both directories to a [kind](https://kind.sigs.k8s.io/) cluster, and sends requests through each Envoy. It does not download the databases from MaxMind, which needs an account: it copies the example databases of the repository in place of the two `geoipupdate` containers. The outputs on this page come from a run on kind, with the same replacement.
:::

## Prerequisites

- A cluster that runs Kubernetes 1.29 or later, which the [sidecar containers](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/) of the topology next to Envoy need.
- `kubectl`, with access to the cluster. `kubectl apply --kustomize` reads the manifests with [Kustomize](https://kubernetes.io/docs/tasks/manage-kubernetes-objects/kustomization/), which `kubectl` includes.
- A network plugin that enforces NetworkPolicy. Without one, the policies of the manifests have no effect.
- A MaxMind account ID and license key ([Get an account and a license key](./enrichments.md#get-an-account-and-a-license-key)).

## Choose a topology

| Topology | Directory | Envoy reaches tessera | Choose it when |
| --- | --- | --- | --- |
| Central service | `central/` | Through the Service `tessera`, on port `9001` | Several Envoy deployments share the policy, or Envoy belongs to a gateway or a mesh. tessera scales apart from Envoy. |
| Next to Envoy | `sidecar/` | On the loopback interface of its pod, at `127.0.0.1:9001` | You run Envoy in a Deployment of your own. The calls never leave the pod, and each pod holds its own copy of the databases. |

Both topologies read the same databases, GeoLite2 City and GeoLite2 ASN, which `geoipupdate` downloads in each pod ([Keep the databases up to date](./enrichments.md#keep-the-databases-up-to-date)).

## Store the MaxMind account in a Secret

The `geoipupdate` containers read your account ID and license key from a Secret named `maxmind`, in the namespace of the pods. Write them to the files `account-id.txt` and `license-key.txt`, then create the namespace and the Secret. The central service runs in the namespace `tessera` here:

```sh
kubectl create namespace tessera
kubectl create secret generic maxmind --namespace tessera --from-file=account-id=account-id.txt --from-file=license-key=license-key.txt
```

```text
namespace/tessera created
secret/maxmind created
```

Keep the two files out of any repository: the license key authenticates the downloads of your account.

## Deploy tessera as a central service

The directory `central/` holds three files. `config.yaml` is the tessera configuration:

<<< @/examples/kubernetes/central/config.yaml{yaml}

- [`server.listen`](../reference/configuration.md#server-listen) and [`admin.listen`](../reference/configuration.md#admin-listen) listen on every interface of the pod, so that Envoy, the kubelet and Prometheus reach them.
- Envoy reaches every replica through the one address of the Service. [`server.max_connection_age`](../reference/configuration.md#server-max-connection-age) makes Envoy open new connections from time to time, which spread across the replicas ([Run several instances](./deployment.md#run-several-instances)).
- The databases are the files that `geoipupdate` writes to the volume `geoip`.
- The policy has the rules `admin` and `public-site` of the [Quickstart](./quickstart.md#write-a-policy), a rule on [`asn`](../reference/expressions.md#asn) and an upstream header from [`geo`](../reference/expressions.md#geo). Replace it with yours.

`tessera.yaml` holds the Kubernetes objects:

<<< @/examples/kubernetes/central/tessera.yaml{yaml}

- **Replicas.** The Deployment runs two replicas, on different nodes when the cluster has room. A rolling update starts a new pod before it stops an old one, and the PodDisruptionBudget keeps one replica running while a node drains.
- **Probes.** The liveness probe reads `/livez` and the readiness probe `/readyz`, on the admin port ([Probes](./deployment.md#probes)). tessera reads its databases before it opens its listeners, so it needs no startup probe.
- **Shutdown.** `terminationGracePeriodSeconds` is longer than [`server.drain_delay`](../reference/configuration.md#server-drain-delay) and [`server.shutdown_timeout`](../reference/configuration.md#server-shutdown-timeout) together. A pod that stops leaves the Service at once, and finishes the calls in progress ([Shut down without cutting requests](./deployment.md#shut-down-without-cutting-requests)).
- **Resources.** Each container has requests and a memory limit. tessera has no CPU limit: a CPU limit throttles the process, and delays its decisions. Its memory limit must hold two copies of each database while tessera reads a new release ([What an instance needs](./deployment.md#what-an-instance-needs)).
- **Security context.** Every container runs as the user `65532` of the image, with a read-only root file system, no capabilities and the `RuntimeDefault` seccomp profile. The pods get no service account token: tessera never calls the Kubernetes API.
- **Databases.** The init container `geoipupdate-first` downloads the databases before tessera starts, since tessera does not start without them. Its image writes its log under `/tmp`, which the volume `geoipupdate-tmp` keeps writable. The container `geoipupdate` then downloads each new release, once a day. tessera checks the files every [`enrichment.geo.refresh`](../reference/configuration.md#enrichment-geo-refresh) and [`enrichment.asn.refresh`](../reference/configuration.md#enrichment-asn-refresh), and uses a new release without a restart.
- **A failed download.** When MaxMind cannot be reached, or refuses your license key, the container `geoipupdate` writes `geoipupdate failed: the databases in use stay`, and tries again the next day. The pod stays ready, and tessera keeps the databases it has. The alert `TesseraDatabaseOld` reports databases that stopped changing ([Alerts](./monitoring.md#alerts)).
- **Network.** The Service `tessera` has the gRPC port, for Envoy. It has the admin port too, for a Prometheus that finds its targets through a Service, as a ServiceMonitor does. Prometheus still scrapes each pod. The NetworkPolicy `tessera` admits Envoy to the first port and Prometheus to the second ([Restrict the network](#restrict-the-network)).

`kustomization.yaml` puts `config.yaml` in the ConfigMap `tessera-config`. The Deployment mounts it at `/etc/tessera`, where the image reads `config.yaml` ([Container image](../reference/container-image.md#contents)):

<<< @/examples/kubernetes/central/kustomization.yaml{yaml}

Apply the directory in the namespace of the Secret, and wait for the pods:

```sh
kubectl apply --kustomize central --namespace tessera
kubectl rollout status deployment/tessera --namespace tessera
kubectl get pods --namespace tessera
```

```text
serviceaccount/tessera created
configmap/tessera-config-kthctdkcb2 created
service/tessera created
deployment.apps/tessera created
poddisruptionbudget.policy/tessera created
networkpolicy.networking.k8s.io/tessera created
Waiting for deployment "tessera" rollout to finish: 0 of 2 updated replicas are available...
Waiting for deployment "tessera" rollout to finish: 1 of 2 updated replicas are available...
deployment "tessera" successfully rolled out
NAME                       READY   STATUS    RESTARTS   AGE
tessera-5c8b7446d6-84x5v   2/2     Running   0          12s
tessera-5c8b7446d6-rq96g   2/2     Running   0          12s
```

Each pod runs two containers: tessera and `geoipupdate`. When `geoipupdate-first` cannot download the databases, the pods stay in `Init:Error` or `Init:CrashLoopBackOff`. Its log gives the cause:

```sh
kubectl logs --namespace tessera deployment/tessera --container geoipupdate-first
```

```text
Found 2 pods, using pod/tessera-6c895758-dds2w
# STATE: Running geoipupdate
Error retrieving updates: downloading editions: unexpected HTTP status code: received HTTP status code: 401: {"code":"AUTHORIZATION_INVALID","error":"Your account ID or license key could not be authenticated."}
```

`AUTHORIZATION_INVALID` means a wrong account ID or license key: create the Secret again with the right values, then delete the pods.

### Connect Envoy to the central service

Envoy reaches the central service at the DNS name of the Service, `tessera.tessera.svc.cluster.local`, on port `9001`. Give that address to the cluster `tessera` of [Connect Envoy](./connect-envoy.md#add-the-cluster):

```yaml [envoy.yaml]
clusters:
  - name: tessera
    type: STRICT_DNS
    typed_extension_protocol_options:
      envoy.extensions.upstreams.http.v3.HttpProtocolOptions:
        "@type": type.googleapis.com/envoy.extensions.upstreams.http.v3.HttpProtocolOptions
        explicit_http_config:
          http2_protocol_options: {}
    load_assignment:
      cluster_name: tessera
      endpoints:
        - lb_endpoints:
            - endpoint:
                address:
                  socket_address: { address: tessera.tessera.svc.cluster.local, port_value: 9001 }
```

Run Envoy in the namespace `envoy`, with the label `app.kubernetes.io/name: envoy` on its pods: the NetworkPolicy `tessera` admits only those pods to the gRPC port. When your Envoy runs elsewhere, change the selectors of the policy to match its pods.

## Deploy tessera next to Envoy

Create the namespace and the Secret, here `edge`:

```sh
kubectl create namespace edge
kubectl create secret generic maxmind --namespace edge --from-file=account-id=account-id.txt --from-file=license-key=license-key.txt
```

```text
namespace/edge created
secret/maxmind created
```

The directory `sidecar/` holds four files. `config.yaml` is the tessera configuration:

<<< @/examples/kubernetes/sidecar/config.yaml{yaml}

- [`server.listen`](../reference/configuration.md#server-listen) is on the loopback interface of the pod, which only the containers of the pod reach. A Unix socket would need a volume that outlives the container. After tessera is killed, its socket file stays there, and stops the next start.
- [`server.drain_delay`](../reference/configuration.md#server-drain-delay) is `0s`: the kubelet stops tessera after Envoy, so no call arrives during the delay.
- The rest is as in the central service.

`envoy.yaml` is the Envoy configuration, with the settings of [A complete example](./connect-envoy.md#a-complete-example). It calls tessera at `127.0.0.1:9001`, and sends the allowed requests to the Service `upstream`, on port `8081`: replace it with your application. Its admin interface listens on the loopback interface of the pod, for the `preStop` hook.

<<< @/examples/kubernetes/sidecar/envoy.yaml{yaml}

`proxy.yaml` holds the Kubernetes objects:

<<< @/examples/kubernetes/sidecar/proxy.yaml{yaml}

- **Sidecar container.** tessera is an init container with `restartPolicy: Always`, which makes it a [sidecar container](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/). The kubelet starts Envoy once the startup probe of tessera passes, so Envoy never calls a tessera that does not listen yet. At shutdown, the kubelet stops Envoy first, and tessera once Envoy has exited.
- **Shutdown of Envoy.** Envoy stops at once on SIGTERM. Its `preStop` hook first drains it for 5 seconds, through the admin interface, while the Service stops sending it new connections. During the [drain](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/operations/draining), Envoy asks every client to close its connection: with `connection: close` on the next response in HTTP/1.1, and with GOAWAY in HTTP/2. The client opens a new one, to another pod. `terminationGracePeriodSeconds` is longer than the drain and [`server.shutdown_timeout`](../reference/configuration.md#server-shutdown-timeout) together.
- **Probes.** tessera has a startup, a liveness and a readiness probe on its admin port. Envoy is ready once its listener accepts connections.
- **Ports.** The Service `envoy` has the port of Envoy only. The tessera gRPC listener and the Envoy admin interface are on the loopback interface. The tessera admin listener is on a port of the pod, for the kubelet and Prometheus.
- **Replicas, resources, security context and databases** are as in the central service. Each pod downloads its own copy of the databases.
- **Network.** The NetworkPolicy `envoy` admits every client to Envoy, and Prometheus to the admin port of tessera. It names the admin port by number: some network plugins do not find the name of a port of a sidecar container, and then admit nothing.

`kustomization.yaml` puts `config.yaml` and `envoy.yaml` in the ConfigMaps `tessera-config` and `envoy-config`:

<<< @/examples/kubernetes/sidecar/kustomization.yaml{yaml}

Apply the directory in the namespace of the Secret, and wait for the pods:

```sh
kubectl apply --kustomize sidecar --namespace edge
kubectl rollout status deployment/envoy --namespace edge
kubectl get pods --namespace edge --selector app.kubernetes.io/name=envoy
```

```text
serviceaccount/envoy created
configmap/envoy-config-d5cd854297 created
configmap/tessera-config-bcbgh64575 created
service/envoy created
deployment.apps/envoy created
poddisruptionbudget.policy/envoy created
networkpolicy.networking.k8s.io/envoy created
Waiting for deployment "envoy" rollout to finish: 0 of 2 updated replicas are available...
Waiting for deployment "envoy" rollout to finish: 1 of 2 updated replicas are available...
deployment "envoy" successfully rolled out
NAME                     READY   STATUS    RESTARTS   AGE
envoy-784d9ffc66-bp26h   3/3     Running   0          3s
envoy-784d9ffc66-k7dc7   3/3     Running   0          3s
```

Each pod runs three containers: tessera, Envoy and `geoipupdate`. Expose the Service `envoy` as your cluster exposes an entry point, such as a Service of type `LoadBalancer` or an ingress. Then choose the source of the client address that matches the path of the requests ([Set the client address](./client-address.md)).

## Restrict the network

The NetworkPolicies of the manifests admit:

| Port | Clients |
| --- | --- |
| The gRPC listener of the central service, `9001` | The pods with the label `app.kubernetes.io/name: envoy` in the namespace `envoy` |
| The tessera admin listener, `9090`, in both topologies | The pods of the namespace `monitoring` |
| Envoy next to tessera, `8080` | Every client |

By default, neither listener of tessera has authentication, so nothing else should reach them ([Expose each port to its clients only](./deployment.md#expose-each-port-to-its-clients-only)). The kubelet probes come from the node, which a NetworkPolicy does not block. Run Prometheus in the namespace `monitoring`, or change the policies to admit its namespace, and let it scrape the port `admin` of each pod ([Monitor with Prometheus](./monitoring.md)).

Check that your network plugin enforces the policies, from a namespace that they do not admit:

```sh
kubectl run check --namespace default --rm --stdin --quiet --restart Never --image curlimages/curl:8.17.0 -- curl -sS -m 3 http://tessera.tessera.svc.cluster.local:9090/readyz
```

```text
curl: (28) Connection timed out after 3003 milliseconds
pod default/check terminated (Error)
```

The same command with `--namespace monitoring` prints `ready`. When the first command prints `ready` too, the network plugin does not enforce the policies.

## Change the configuration

tessera reads its configuration once, at startup ([Change the configuration](./deployment.md#change-the-configuration)). The name of each ConfigMap that `kustomization.yaml` makes ends with a hash of its file. A changed `config.yaml` gives a new ConfigMap, and a new name in the Deployment, which rolls out new pods. Apply the directory again:

```sh
kubectl apply --kustomize central --namespace tessera
```

```text
serviceaccount/tessera unchanged
configmap/tessera-config-68mm852c4b created
service/tessera unchanged
deployment.apps/tessera configured
poddisruptionbudget.policy/tessera configured
networkpolicy.networking.k8s.io/tessera configured
```

The rollout replaces one pod at a time. The previous ConfigMap stays: delete it once the rollout has finished.

## Verify it

Forward a local port to Envoy next to tessera, and keep the command running:

```sh
kubectl port-forward --namespace edge service/envoy 8080:80
```

```text
Forwarding from 127.0.0.1:8080 -> 8080
Forwarding from [::1]:8080 -> 8080
```

From a second terminal, send a request that the policy allows. It reaches your application, which writes the rest of the response:

```sh
curl -i -H 'Host: www.example.com' http://127.0.0.1:8080/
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
date: Tue, 01 Dec 2026 17:08:44 GMT
server: envoy
content-length: 0
```

tessera writes a [`decision`](../reference/logs.md#decision) event for the denial:

```sh
kubectl logs --namespace edge deployment/envoy --container tessera --tail 1
```

```text
Found 2 pods, using pod/envoy-784d9ffc66-bp26h
ts=2026-12-01T17:08:45.105Z level=warn msg=decision request_id=f9e64bbe-a9bf-4422-8765-77e54fec9e5e host=www.example.com method=GET path=/admin/users client_ip=127.0.0.1 action=deny enforced=true rule=admin reason=rule duration_ms=0.037
```

Through `kubectl port-forward`, the request reaches Envoy from the loopback interface of the pod, so the client address is `127.0.0.1`. For the central service, send the same requests through your Envoy, and read the log of `deployment/tessera` in the namespace `tessera`.

## Next steps

- [Deploy and shut down](./deployment.md): what an instance needs, and how it stops without cutting requests.
- [Monitor with Prometheus](./monitoring.md): scrape the admin port, and alert on what matters.
- [Set the client address](./client-address.md): read the client address behind your load balancer.
- [Enrich requests](./enrichments.md): the databases that `geoipupdate` downloads, and the rules that read them.
