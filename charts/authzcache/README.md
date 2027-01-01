# authzcache Helm chart

Runs the [Descope FGA cache](https://docs.descope.com/authorization/fga-cache) in your
Kubernetes cluster.

## Install

1. Create a Secret with a Descope management key that has FGA read/write permissions. This
   reads the key from a file, so it stays out of your shell history:

   ```bash
   kubectl create secret generic descope-management-key --from-file=management-key=./management-key.txt
   ```

   The file must hold only the key, with no trailing newline.

2. Install the chart from a checkout of this repository:

   ```bash
   helm install authzcache ./charts/authzcache --set managementKey.existingSecret=descope-management-key
   ```

3. Set the FGA cache URL in your Descope SDK to
   `http://authzcache.<namespace>.svc.cluster.local:8189`, then run one FGA check. The pod
   reports ready even if the key is wrong, so this check is what confirms the setup.

## Before production

- **Limit who can connect.** Treat network access to the cache as access to your FGA data.
  Set `networkPolicy.allowedFrom` to the workloads that need it, and do not put the cache
  behind an Ingress or a load balancer. Put Prometheus in `networkPolicy.metricsAllowedFrom`,
  which opens only the metrics port. The policy works only if your
  cluster enforces NetworkPolicy (on GKE: Dataplane V2 or network policy enforcement).
- **Choose the replica count.** Each replica has its own cache. With more than one, a
  permission revoked through one replica can still be allowed by another until its next poll
  (15 seconds by default). With one, the cache is briefly unavailable if its node is lost.
- **Size the memory.** The defaults fit one project with full caches. See `resources` in
  [values.yaml](values.yaml).

## Rotate the management key

Update the Secret, then restart the pods, which read the key only at startup:

```bash
kubectl rollout restart deployment/authzcache
```

All settings are documented in [values.yaml](values.yaml).
