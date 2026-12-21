# Compatibility Matrix for AIStore on ais-operator

> **WARNING:** Upgrading the operator version from < v2.0 to any version v2.0 or later WILL cause an AIS cluster restart.

When possible, the operator maintains backwards compatibility for previous AIStore versions to allow upgrades, but each aisnode version requires a certain operator version. 
The following matrices show the compatible versions of AIStore ([aisnode](https://hub.docker.com/r/aistorage/aisnode/tags)) with [ais-operator](https://hub.docker.com/r/aistorage/ais-operator/tags).


| AIStore Version | Required Operator Version            | Compatibility Notes                                                                                                                                                                                                                      | Release Notes                                                                                                                                                                                                     |
|-----------------|--------------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| v3.21 and below | v0.x                                 |                                                                                                                                                                                                                                          | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.3.21), [operator](https://github.com/NVIDIA/ais-k8s/releases/tag/v0.98)                                                                                   |
| v3.22           | v1.0.0                               |                                                                                                                                                                                                                                          | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.3.22), [operator](https://github.com/NVIDIA/ais-k8s/releases/tag/v1.0.0)                                                                                  |
| v3.23           | v1.1.0                               |                                                                                                                                                                                                                                          | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.3.23), [operator](https://github.com/NVIDIA/ais-k8s/releases/tag/v1.1.0)                                                                                  |
| v3.24           | v1.4.1                               | Operator > v1.4.x required to transition from AIS v3.23 to v3.24                                                                                                                                                                         | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.3.24), [operator v1.4.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v1.4.0), [operator v1.4.1](https://github.com/NVIDIA/ais-k8s/releases/tag/v1.4.1) |
| v3.25           | v1.4.1                               | Operator transitioning to init-managed config, see below                                                                                                                                                                                 | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.3.25), [operator v1.5.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v1.5.0)                                                                           |
| v3.26           | v1.6.0 (latest >v2.0 recommended)    | Requires init container compatible with v3.26                                                                                                                                                                                            | [operator v1.6.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v1.6.0)                                                                                                                                          |
| v3.27           | v1.6.0                               |                                                                                                                                                                                                                                          | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.3.27),[operator v2.2.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v2.2.0)                                                                            |
| v3.28           | v1.6.0                               | Operator >= v2.3.0 **NOT** compatible with AIS < v3.28 <br/>(recommend upgrade to > v3.28 BEFORE operator > v2.3.0)                                                                                                                      | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.3.28)                                                                                                                                                     |
| v4.1            | v2.8.0                               | AIS ≥ v4.1 is **NOT** compatible with operator < v2.8.0 (upgrade operator to > v2.8.0 first); AIS now gates readiness on cluster join, requiring `publishNotReadyAddresses: true` on headless SVCs for peer discovery during startup     | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.4.1), [operator v2.8.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v2.8.0)                                                                            |
| v4.2            | v2.8.0                               |                                                                                                                                                                                                                                          | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.4.2), [operator v2.14.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v2.14.0)                                                                          |
| v4.3-v4.9       | v2.8.0                               |                                                                                                                                                                                                                                          | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.4.9), [operator v2.19.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v2.19.0)                                                                          |
| v5.0            | v4.0.0                               | Operator v4.0.0 updates `spec.configToUpdate` to the AIS v5.0 config and auth option names                                                                                                                                               | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.5.0), [operator v4.0.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v4.0.0)                                                                            |
| v5.1            | v4.0.0 (v4.2.0 or later recommended) | `spec.configToUpdate.net.l4.sndrcv_buf_size` requires operator v4.2.0 or later                                                                                                                                                           | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.5.1), [operator v4.2.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v4.2.0)                                                                            |
| v5.2            | v4.0.0 (v4.3.0 or later recommended) | Operator v4.3.0 or later sets `AIS_PUBLIC_HOSTNAME_OVERRIDE` for targets with `externalAccess.dns`                                                                                                                                       | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.5.2), [operator v4.3.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v4.3.0)                                                                            |
| v5.3            | v4.6.0                               | Operator v4.5.0 clusters with `useHostPath` data mounts must upgrade the operator to v4.6.0 or later before upgrading to AIS v5.3; see [Pod-derived node IDs and host path data mounts](#pod-derived-node-ids-and-host-path-data-mounts) |                                                                                                                                                                                                                   |


| Operator Version | Required AIStore Version | Compatibility Notes                                                                                              | Release Notes                                                |
|------------------|--------------------------|------------------------------------------------------------------------------------------------------------------|--------------------------------------------------------------|
| v5.0.0           | v5.0                     | Dropped backwards-compatible support for iterative scaling API calls. Only v5.0 and above support batched calls. | [AIS](https://github.com/NVIDIA/aistore/releases/tag/v1.5.0) |

>**NOTE:** We recommend and support only the latest versions of AIStore and the AIS K8s Operator.

## Operator v5.0.0

Operator release v5.0.0 drops support for any AIStore clusters still running versions prior to v5.0.
Upgrade your AIStore cluster before upgrading to operator v5.0.0.
See the operator [CHANGELOG.md](../operator/CHANGELOG.md) for details.

## Operator v3.0.0

This major release drops support for several deprecated features. 
See the operator [CHANGELOG.md](../operator/CHANGELOG.md) for details.

Removed:
- StatsD support
- Deprecated options for TLS configuration
- Deprecated options for logSidecar
- Selection by [deprecated pod labels](#pod-labels)

### Pod Labels

Starting with operator version [v2.1.1](https://github.com/NVIDIA/ais-k8s/releases/tag/v2.1.1), the operator uses [K8s-standard prefixed labels](https://kubernetes.io/docs/concepts/overview/working-with-objects/common-labels/).
For releases deployed with prior versions, `v3.0.0` drops support for pod selection based solely on the old `app` and `component` labels.

This will result in rollout and cleanup failures if a `v3.0.0` operator tries to manage a statefulset deployed with a version prior to `v2.1.1`.

To check an existing cluster for compatibility with operator versions `v3.0.0` and above, you can use the following to check for modern labels on AIS pods:

```console
# Update as needed to match your cluster name and namespace
kubectl get pod -n ais -l 'app.kubernetes.io/component=proxy' \
  -o jsonpath='{.items[0].metadata.labels.app\.kubernetes\.io/name}{"\n"}'
  
kubectl get pod -n ais -l 'app.kubernetes.io/component=target' \
  -o jsonpath='{.items[0].metadata.labels.app\.kubernetes\.io/name}{"\n"}'
```

If both of these queries return the cluster name, then the operator can be safely upgraded.
If no label exists, first upgrade to an operator version >= `v2.1.1`, then apply any change to the spec to sync the modern label syntax to the K8s resources.

## Pod-derived node IDs and host path data mounts

Pod-derived node IDs are incompatible with data volumes that use `useHostPath`.
The operator removes `AIS_DAEMON_ID_SOURCE` and the `aistore.nvidia.com/pod-derived-node-ids` annotation from these clusters on its first reconcile, which rolls the pods once.
See [Host Path Data Mounts](../operator/README.md#host-path-data-mounts) for details.

Clusters that already run an AIStore build with pod-derived IDs must [redeploy](./redeployment.md) with `cleanupMetadata: true` on operator v4.6.0 or later, so that state from the old deployment is not reused.
Redeploying on an earlier operator version sets the annotation again.
Only AIStore builds newer than v5.2 use pod-derived IDs when enabled by the operator.
Before upgrading to operator v4.6.0, check for the `aistore.nvidia.com/pod-derived-node-ids` annotation to determine if pod-derived IDs are enabled:

```console
kubectl get aistore <name> -n <namespace> -o jsonpath='{.metadata.annotations.aistore\.nvidia\.com/pod-derived-node-ids}{"\n"}'
```

## Migrating AIStore Custom Resources with Auth

Operator [v3.3.0](https://github.com/NVIDIA/ais-k8s/releases/tag/v3.3.0) added support for [AIStoreAuthProfiles](./auth_profile.md) and deprecated individual `spec.auth` options in the AIStore custom resource spec.
These `spec.auth` options will be removed in major release `4.0.0`.

To perform live migration of a cluster using authentication from a previous AIStore CR version, you **must** upgrade through the `3.3.0` or `3.4.0` operator releases and transition your config to use the new auth profiles.
The `AIStoreAuthProfile` resource supports the same functionality, but must be managed as a separate resource and referenced via `spec.auth.profileRef`.

While running `3.3.0` or `3.4.0`:

1. Create an `AIStoreAuthProfile` holding the auth provider configuration currently in `spec.auth`.
2. Grant the `use` verb on that profile to whoever applies the `AIStore` resource.
3. Set `spec.auth.profileRef.name` on every `AIStore` and drop the old `spec.auth.*` fields.

The only notable removal is `spec.auth.tokenExchange.tokenPath`, which will be removed without a replacement.
The addition of `AIStoreAuthProfile` `spec.tokenExchange.subjectTokenAudience` field allows for custom `aud` fields in the provisioned JWT, which was the primary reasoning for supporting custom token injection.

See the [AIStoreAuthProfile doc](./auth_profile.md) for details and examples.

## Init container compatibility
Starting with operator version `1.6.0`, we have begun to move the generation of AIS config from the operator to the init container.

These init containers will now be versioned alongside `aisnode` and should be updated alongside aisnode and kept in sync. 

Older clusters can be upgraded to an operator with version `1.6.0`, however `1.6.0` can **NOT** deploy new clusters with an init container using the old versioning system.

As of version 2.0, support of any `v1.*` init container has been dropped and the init container version must match the aisnode version. 

We recommend upgrading to the latest compatible init version directly after upgrading the operator to `1.6.0`.

| Operator Version | Init Container Version | AISNode Version |
|------------------|------------------------|-----------------|
| 1.5.0            | v1.2.0, v3.25          | v3.25           |
| 1.6.0            | v3.25                  | v3.25           |
| 1.6.0            | v3.26                  | v3.26           |
| 2.0 or later     | ...                    | ...             |


## Updating the AIS K8s Operator

The AIS Operator container image should generally be updated in sync with the rest of the manifest.

Follow the [deployment steps](README.md#operator-deployment) with a new version to automatically update the existing deployment. 

## Updating the AIS version

> Make sure to update the operator _before_ updating the AIS deployment

Follow the [AIS deployment guides](README.md#aistore-deployment) for your deployment type to update the `nodeImage.tag` in the AIStore custom resource.
