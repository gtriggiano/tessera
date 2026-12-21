---
description: "Run tessera in production: what an instance needs, which ports to expose, the probes, a shutdown that cuts no request, and configuration changes."
---

# Deploy and shut down

Run **tessera** next to Envoy in production, and stop it without cutting the calls it is answering. At the end, your orchestrator knows when an instance is ready, and gives it the time it needs to stop.

## Prerequisites

- tessera installed, or its container image ([Installation](./installation.md)), and a configuration that passes `tessera config validate`.
- Envoy configured to ask tessera about each request ([Connect Envoy](./connect-envoy.md)).
- A supervisor or an orchestrator that stops a process with SIGTERM, and kills it after a grace period.

## What an instance needs

- **Its configuration file.** tessera reads it once, at startup ([Configuration file](../reference/cli.md#configuration-file)). The container image reads `/etc/tessera/config.yaml`.
- **Its set files and databases**, and the files of its certificate with [`server.tls`](../reference/configuration.md#server-tls). The user that runs tessera must be able to read them: in the image, the user `65532` ([Container image](../reference/container-image.md#contents)).
- **Memory for the databases and the sets.** tessera reads each database whole into memory, and holds two copies while it reads a new version ([Database files](../reference/configuration.md#database-files)). [`sets.<name>.max_entries`](../reference/configuration.md#sets-name-max-entries) bounds each set, and [`enrichment.user_agent.cache_entries`](../reference/configuration.md#enrichment-user-agent-cache-entries) the cache of the user-agent analysis. [Size the memory](./kubernetes.md#size-the-memory) shows how to compute a memory limit from them.
- **No writable disk.** tessera writes nothing to disk, so a read-only root file system works. The only exception is a Unix socket in [`server.listen`](../reference/configuration.md#server-listen), which tessera creates at startup.
- **A reader for standard output.** tessera writes its [log events](../reference/logs.md) there, one per line. An error found before tessera has read its configuration, its sets and its databases goes to standard error instead ([Output](../reference/cli.md#output)).

## Expose each port to its clients only

tessera has two listeners:

- The gRPC listener, at [`server.listen`](../reference/configuration.md#server-listen), port `9001` by default, answers Envoy. Let only Envoy reach it. When Envoy runs on the same host, a Unix socket keeps it off the network. By default, it has no TLS and no authentication. With [`server.tls`](../reference/configuration.md#server-tls), it speaks TLS, and with [`server.tls.client_ca_file`](../reference/configuration.md#server-tls-client-ca-file) it accepts only a client with a certificate that your authority signs ([Encrypt the connection with TLS](./connect-envoy.md#encrypt-the-connection-with-tls)).
- The admin listener, at [`admin.listen`](../reference/configuration.md#admin-listen), port `9090` by default, serves the probes and the metrics. It has no TLS and no authentication. Let only your orchestrator and Prometheus reach it.

::: danger Both listeners default to every interface
`:9001` and `:9090` listen on every address of the host or the container. Publish neither port to the internet. In Docker, publish the admin port on a private or loopback address, and do not publish the gRPC port when Envoy reaches tessera on a container network.
:::

## Probes

The admin listener answers two probes ([Admin endpoints](../reference/admin-endpoints.md)):

- `/livez` answers 200 for as long as the process runs. Use it for liveness.
- `/readyz` answers 200 once both listeners are open, and 503 from the start of a shutdown. Use it for readiness.

There is no startup period to wait for. tessera loads every set, every database and its certificate before it opens its listeners, and exits with status 2 when one cannot be loaded. A probe never sees an instance that is open but not ready. Envoy can use the [gRPC health service](../reference/grpc-api.md#health-service), which reports the same state.

The image has no shell, so a probe cannot run a command in it: use HTTP probes. The manifests of [Deploy on Kubernetes](./kubernetes.md) set both probes, and the grace period of the next section.

## Shut down without cutting requests

On SIGTERM or SIGINT, tessera stops in three steps ([Signals of `serve`](../reference/cli.md#signals-of-serve)):

1. It reports not ready: `/readyz` answers 503.
2. For [`server.drain_delay`](../reference/configuration.md#server-drain-delay), `5s` by default, it keeps answering, so that Envoy and the orchestrator stop sending it requests.
3. It closes the gRPC listener, and lets the calls in progress finish within [`server.shutdown_timeout`](../reference/configuration.md#server-shutdown-timeout), `20s` by default.

Give your supervisor a grace period longer than the sum of the two, 25 seconds with the defaults. A kill before the end cuts the calls in progress, and loses the `decision` events still queued. Docker and Docker Compose wait 10 seconds by default: in Compose, set `stop_grace_period`.

```yaml [compose.yaml]
services:
  tessera:
    image: ghcr.io/gtriggiano/tessera:{{VERSION}}
    read_only: true
    stop_grace_period: 30s
```

Kubernetes waits `terminationGracePeriodSeconds`, 30 seconds by default. Raise it, and the grace period of any other supervisor, when you raise `server.drain_delay` or `server.shutdown_timeout`.

Send the signal once. A second signal during the shutdown cuts the calls in progress at once.

## Change the configuration

tessera reads its configuration file once, at startup. To apply a change, restart the instances:

1. Check the new file with `tessera config validate`, in the place where it will run, so that tessera reads the same set files and databases.
2. Try the requests that matter to you with [`tessera eval`](../reference/cli.md#tessera-eval).
3. Restart the instances one at a time, and wait for each one to report ready before you stop the next.

[`tessera_config_info`](../reference/metrics.md#tessera-config-info) shows which configuration each instance runs, as a hash that you can compute from the file.

Sets and databases do not need a restart. tessera checks their files in the background, and uses new valid content at once ([Use sets](./sets.md#update-the-file-of-a-set), [Enrich requests](./enrichments.md#keep-the-databases-up-to-date)). Nor does the certificate of the gRPC listener ([Rotate the certificate](#rotate-the-certificate)).

## Rotate the certificate

With [`server.tls`](../reference/configuration.md#server-tls), tessera checks the files of its certificate in the handshake of each new connection, and uses new valid files without a restart. Invalid files leave the certificate in use. A connection keeps the certificate of its handshake: set [`server.max_connection_age`](../reference/configuration.md#server-max-connection-age) so that Envoy opens new connections, which get the new certificate.

On Kubernetes, cert-manager can issue the certificate of tessera into a Secret, and renew it before it expires. It writes the certificate in `tls.crt`, and its key in `tls.key`:

```yaml [certificate.yaml]
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: tessera
spec:
  secretName: tessera-tls
  duration: 2160h
  renewBefore: 720h
  dnsNames:
    - tessera.example.com
  privateKey:
    algorithm: ECDSA
    size: 256
  usages:
    - digital signature
    - server auth
  issuerRef:
    name: internal-ca
    kind: Issuer
```

Mount the Secret as a volume. The kubelet replaces its files together when the Secret changes, and tessera reads them at the next new connection. Mount the certificate of the authority that signs the client certificates of Envoy too, here from a Secret `envoy-client-ca`:

```yaml [deployment.yaml]
spec:
  template:
    spec:
      containers:
        - name: tessera
          image: ghcr.io/gtriggiano/tessera:{{VERSION}}
          volumeMounts:
            - name: tls
              mountPath: /etc/tessera/tls
              readOnly: true
            - name: envoy-ca
              mountPath: /etc/tessera/envoy-ca
              readOnly: true
      volumes:
        - name: tls
          secret:
            secretName: tessera-tls
        - name: envoy-ca
          secret:
            secretName: envoy-client-ca
```

```yaml [config.yaml]
server:
  max_connection_age: 1h
  tls:
    cert_file: /etc/tessera/tls/tls.crt
    key_file: /etc/tessera/tls/tls.key
    client_ca_file: /etc/tessera/envoy-ca/ca.crt
```

- The files of a Secret volume are readable by every user by default, `65532` included. With another `defaultMode`, such as `0440`, give the pod `fsGroup: 65532`.
- tessera accepts every client certificate that the authority of `client_ca_file` signs ([`server.tls.client_ca_file`](../reference/configuration.md#server-tls-client-ca-file)). Name an authority that signs only the client certificates of Envoy, not the `ca.crt` of a shared issuer. cert-manager issues certificates without an extended key usage by default, which tessera accepts as client certificates: every workload with a certificate of that issuer could call tessera.
- Envoy needs a client certificate of its own, with the usage `client auth`, from the authority of `client_ca_file`. cert-manager can issue it with an issuer of that authority.

::: warning A file mounted with subPath does not change
The kubelet never updates a file of a Secret that a `volumeMount` with `subPath` mounts. Mount the whole Secret in a directory, as above.
:::

Outside Kubernetes, replace each file by renaming a new file over it, in the same directory, and replace the certificate and the key together. After a renewal, the next new connection writes a [`certificate_loaded`](../reference/logs.md#certificate-loaded) event with the new expiry:

```text
ts=2026-12-01T12:52:54.620Z level=info msg=certificate_loaded not_after=2027-03-31T12:52:52Z duration_ms=0.981
```

[`tessera_tls_certificate_not_after_timestamp_seconds`](../reference/metrics.md#tessera-tls-certificate-not-after-timestamp-seconds) has the same time: alert on it before the certificate expires ([Monitor with Prometheus](./monitoring.md#alerts)).

## Run several instances

Instances share nothing. Each one reads its own copies of the sets and databases, keeps its own metrics and writes its own logs. Give every instance the same configuration and the same files, and sum their metrics in Prometheus.

Give Envoy the address of every instance. With the cluster type `STRICT_DNS`, a DNS name that resolves to every instance is enough: Envoy spreads the calls across the addresses.

When Envoy reaches the instances through one address, such as a load balancer, each connection stays on the instance it reached first. [`server.max_connection_age`](../reference/configuration.md#server-max-connection-age) then closes connections after an age that you choose, so that Envoy opens new ones and the calls spread.

## Roll out a new policy

Deploy a new policy in audit mode first. With [`policy.mode: audit`](../reference/configuration.md#policy-mode), tessera decides and records every request, and allows them all. When the denials it reports are the ones you expect, switch to `enforce` ([Audit a policy](./policy-rules.md#audit-a-policy)).

## Security checklist

The [security model](../architecture/security.md) explains what tessera trusts, and why each item matters.

- Every listener of Envoy whose requests tessera must decide has the `ext_authz` filter ([Add the filter](./connect-envoy.md#add-the-filter)).
- Envoy denies a request when it gets no decision: [`failure_mode_allow: false`](./connect-envoy.md#deny-when-tessera-does-not-answer).
- Envoy applies the denials, with `shadow_mode` off, and sends tessera every header ([Keep shadow mode off](./connect-envoy.md#keep-shadow-mode-off), [Send every header to tessera](./connect-envoy.md#send-every-header-to-tessera)).
- Only Envoy reaches the gRPC listener ([The listener](../reference/grpc-api.md#the-listener)). On a network that others share, the listener requires TLS with a client certificate ([Encrypt the connection with TLS](./connect-envoy.md#encrypt-the-connection-with-tls)).
- Only your probes and Prometheus reach the admin listener ([Admin endpoints](../reference/admin-endpoints.md)).
- tessera reads the client address from a source that you trust ([Set the client address](./client-address.md)).
- Clients reach Envoy only through the proxies that [`client_ip`](../reference/configuration.md#client-ip) counts ([Set the client address](./client-address.md)).
- Envoy normalizes the path, and rejects header names with underscores ([Normalize the path](./connect-envoy.md#normalize-the-path), [Reject header names with underscores](./connect-envoy.md#reject-header-names-with-underscores)).
- Headers that carry secrets are declared in [`secret_headers`](../reference/configuration.md#secret-headers), and never logged.
- Only you can write the configuration file, the set files and the databases ([Data files](../architecture/security.md#data-files)).
- The image or the archive that you run has passed `gh attestation verify` ([Verify a release](./installation.md#verify-a-release)).

## Verify it

Check readiness from a host that reaches the admin listener:

```sh
curl -i http://127.0.0.1:9090/readyz
```

```text
HTTP/1.1 200 OK
Cache-Control: no-store
Content-Length: 6
Content-Type: text/plain; charset=utf-8
X-Content-Type-Options: nosniff
Date: Mon, 30 Nov 2026 15:44:05 GMT

ready
```

Then stop the instance with your supervisor, for example `docker compose stop tessera`. During `server.drain_delay`, the same request from a second terminal gets 503:

```text
HTTP/1.1 503 Service Unavailable
Cache-Control: no-store
Content-Length: 25
Content-Type: text/plain; charset=utf-8
X-Content-Type-Options: nosniff
Date: Mon, 30 Nov 2026 15:44:06 GMT

not ready: shutting down
```

The last events of tessera show a shutdown that cut no call:

```text
ts=2026-11-30T15:44:05.378Z level=info msg=shutdown_started reason=signal
ts=2026-11-30T15:44:05.378Z level=info msg=not_ready
ts=2026-11-30T15:44:10.383Z level=info msg=shutdown_complete outcome=drained
```

With no call in progress, the stop takes about `server.drain_delay`, 5 seconds.

`outcome=forced` means that the shutdown cut calls or dropped events, and `forced_by` names the cause ([`shutdown_complete`](../reference/logs.md#shutdown-complete)). A log that ends without `shutdown_complete` means that the process was killed.

## Next steps

- [Deploy on Kubernetes](./kubernetes.md): manifests for a central service, and for tessera next to Envoy.
- [Monitor with Prometheus](./monitoring.md): scrape the admin listener, and alert on what matters.
- [Troubleshooting](./troubleshooting.md): from a symptom to its cause.
- [Container image](../reference/container-image.md): the tags to deploy, and what the image contains.
