# Changelog

All notable changes to the AIStore K8s Operator project are documented in this file, starting with version v2.2.0.

Note: Changes to Helm charts, Ansible playbooks, and other deployment tools are not included.

We structure this changelog in accordance with [Keep a Changelog](https://keepachangelog.com/) guidelines, and this project follows [Semantic Versioning](https://semver.org/).

---

## Unreleased

>**IMPORTANT**: This release drops support for AIStore releases prior to v5.0.
> Upgrade your AIStore deployment to at least v5.0, preferably the latest version, before upgrading to this operator version. 

### Changed

- The `AIStore` webhook rejects `spec.stateStorage.hostPath` on create and on spec updates. Use `spec.stateStorage.emptyDir` or `spec.stateStorage.pvc`.
  - Existing clusters keep running, and a spec update that migrates to `emptyDir` is allowed. See [Migrate from hostPath to emptyDir](../docs/state_storage.md#migrate-from-hostpath-to-emptydir).

### Removed

- `spec.hostpathPrefix` and `spec.stateStorageClass`, rejected since v4.0.0. Use `spec.stateStorage.emptyDir` or `spec.stateStorage.pvc`.
  - Any AIStore cluster deployed with an older operator (<v4.0.0) that still sets these options must update to set `spec.stateStorage` before upgrading to this operator version.

---

## v4.6.0

>**IMPORTANT**: Clusters using data volumes with `useHostPath` that already run a post-v5.2 AIStore build with pod-derived IDs must redeploy.
> See [Compatibility](../docs/COMPATIBILITY.md#pod-derived-node-ids-and-host-path-data-mounts).

### Added

- `spec.backend` with three options: `gcp`, `aws`, and `oci`.
  - An empty block enables a backend. Each block takes `secretName` to name the credentials Secret.
    - With `secretName` set, the operator sets these variables, as it does for the deprecated fields:
      - `GOOGLE_APPLICATION_CREDENTIALS=/var/gcp/gcp.json` for `gcp`
      - `OCI_CLI_CONFIG_FILE=/root/.oci/config` for `oci`
    - An empty block without `secretName` does not auto-populate these. To read an injected file, set the variable in `targetSpec.env`.

### Changed

- Reject managed TLS `Secret` name collisions on admission and reconciliation for `AIStore` and `AIStoreAuth`.
- The `AIStore` webhook rejects turning on `spec.shutdownCluster` with `hostPath` state storage.
- The operator no longer changes or deletes a same-named object that the `AIStore` does not control. See [Resource Ownership](README.md#resource-ownership).
- For clusters using data volumes with `useHostPath`, skip applying and remove the env var `AIS_DAEMON_ID_SOURCE=k8s-pod` and the annotation `aistore.nvidia.com/pod-derived-node-ids: "true"`
    - Existing pods roll once to drop the env var.
    - See [Host Path Data Mounts](README.md#host-path-data-mounts) for details.
- Scale the proxy and target `StatefulSet` up together when a cluster resumes from `spec.shutdownCluster`. A shutdown canceled while in progress now completes before the cluster resumes.
- Admission rejects `AIStore` spec changes other than `spec.shutdownCluster` and the cleanup options until a shut-down cluster resumes.

#### AIStoreAuth

- Cleanup leaves in place a same-named AuthN `Service` or TLS `Certificate` that the `AIStoreAuth` does not control.

### Deprecated

- `spec.stateStorage.hostPath`. Use `spec.stateStorage.emptyDir`.
  - A running cluster can migrate to `emptyDir` without a rebuild. See [Migrate from hostPath to emptyDir](../docs/state_storage.md#migrate-from-hostpath-to-emptydir).
- `spec.gcpSecretName`, `spec.awsSecretName`, and `spec.ociSecretName`. Use `spec.backend.gcp.secretName`, `spec.backend.aws.secretName`, and `spec.backend.oci.secretName`.
  - The webhook warns on create and on spec updates. The CRD rejects a spec that sets both a deprecated field and its replacement.
  - Existing clusters keep reconciling with the value they already have. Moving it to `spec.backend` does not roll pods.

### Acknowledgments

- Thanks to **Brian Taylor** ([@brianwtaylor](https://github.com/brianwtaylor)) for reporting the following resource ownership issues:
  - Cleanup of an `AIStore` deleted the `ServiceAccount`, `Role`, and `RoleBinding` at its derived names, even when the `AIStore` did not control them ([1d0997a2](https://github.com/NVIDIA/ais-k8s/commit/1d0997a2))
  - The operator could have cert-manager replace a TLS `Secret` it did not control ([0afdefb6](https://github.com/NVIDIA/ais-k8s/commit/0afdefb6))

---

## v4.5.0

### Added 

- `spec.etl.enabled` controls whether the cluster ServiceAccount Role allows the elevated K8s access needed for AIS-managed ETL. See [ETL access](../docs/etl.md).
  - Defaults to `false`. The Role then only allows `get` on pods and services.
  - Setting `true` requires `use` on `aistores/privileged`.
  - **Migration:** Clusters that run AIS-managed ETL must set `spec.etl.enabled: true`. ETL fails until the field is set.
- New AIStores get `AIS_DAEMON_ID_SOURCE=k8s-pod` on all pods, so a rescheduled pod rejoins with its original node ID. This needs AIS v5.3 or later.
  - See the following links for more details:
    - [Operator Stable Node IDs](README.md#stable-node-ids).
    - [AIStore Node ID Sources](https://github.com/NVIDIA/aistore/blob/main/docs/lifecycle_node.md#node-id-sources).

### Changed

- With `spec.nodeJoin.secretName` set, the operator writes `auth.intra_cluster.node_join_secret_path` to the AIS config. Previously, when `configToUpdate.auth.intra_cluster` was not set, the config carried an empty `auth.cluster_key` section instead, and options set under the deprecated `auth.cluster_key` were dropped. They now move to `auth.intra_cluster`.
- Webhook rejects a create or update by a user without `use` on `aistores/privileged` when the spec's pods violate the baseline Pod Security Standard. Previously it only warned. See [privileged access](../docs/privileged_access.md).
  - Editors of specs with `spec.etl.enabled: true` must also hold this privilege. See [ETL access](../docs/etl.md).
- Proxy autoscale scale-down keeps up to `proxySpec.autoScale.maxUnavailable` proxies above the desired size while a proxy within the desired size is unavailable, instead of waiting or shrinking to the desired size.
- Target scale-down finishes removing a target that AIS already started to remove when the desired size grows back, instead of leaving it in maintenance or decommissioned.

## v4.4.0

### Added

- `aistore-privileged-role` ClusterRole that grants `use` on `aistores/privileged`. See [privileged access](../docs/privileged_access.md).

### Changed

- Allow enabling `spec.proxySpec.externalAccess` on an existing cluster when its LoadBalancer Service is absent or controlled by that AIStore resource.
- Target scale-down with `scaleDownMode` `retain` puts all outgoing targets in maintenance in one request on AIS v5.0 or later, instead of one request per target.
  - On AIS older than v5.0, it puts outgoing targets in maintenance one at a time.
- Target autoscale scale-down keeps up to `targetSpec.autoScale.maxUnavailable` targets above the desired size while a target within the desired size is unavailable, instead of waiting or shrinking to the desired size.
- Webhook warns when a user without `use` on `aistores/privileged` creates or updates a spec whose pods violate the baseline Pod Security Standard, for example through `hostNetwork`, `mounts[*].useHostPath`, `stateStorage.hostPath`, `logsDir`, or a privileged `securityContext`.
  - A future release will reject these requests. Grant `aistore-privileged-role`, or any role with this access, to every user who edits such a cluster.
- Rebuilt `aistorage/ais-operator-helper` image on Go 1.27.3 and updated image reference for cleanup jobs to `v1.1.0`.

#### AIStoreAuth

- The AuthN pod and container always use a fixed restricted security context, see [AuthN](../docs/authn.md#security-context).
  - Existing AuthN pods roll out with the new context. The `aistorage/authn` image must be `v4.3` or later, which runs as user `65532`.
  - The AuthN container root filesystem is read-only.

### Deprecated

- `spec.networkAttachment`. Set the `k8s.v1.cni.cncf.io/networks` annotation in `spec.targetSpec.annotations` instead.

#### AIStoreAuth

- `spec.deployment.container.securityContext` and `spec.deployment.pod.securityContext` are ignored.

---

## v4.3.0


### Added

- `targetSpec.scaleDownMode` `discard` to decommission outgoing targets without a rebalance and delete their on-disk data.

#### AIStoreAuth

- `spec.tls.caConfigMapRef` sets the CA ConfigMap in the auto-created admin `AIStoreAuthProfile`.

### Changed

- Updated AIS library reference to [AIStore v5.2](https://github.com/NVIDIA/aistore/releases/tag/v1.5.2).
- Updated all minor dependency versions.
- Targets with `targetSpec.externalAccess.dns` now also set `AIS_PUBLIC_HOSTNAME_OVERRIDE` to `<pod-name>.<domain>`.
  - Only read by AIStore v5.2.0 or later.
- Fixed a bug where a recreated StatefulSet in OnDelete mode, or one updated to OnDelete mode, would not re-trigger pod rollout on a reverted upgrade.
- Fixed a bug where target StatefulSets created before v2.7.0 kept the `RollingUpdate` update strategy, letting target rollouts skip maintenance.
- Proxy StatefulSet uses the `OnDelete` update strategy, so an unschedulable proxy pod no longer stalls a proxy rollout.

#### AIStoreAuth

- Unchanged spec updates always skip validation to allow finalizer and annotation patches.

---

## v4.2.0

>**IMPORTANT**: AIStore specs setting the optional `spec.configToUpdate.auth.required_claims.aud` must include the cluster's `<namespace>/<name>` **before** upgrading to this version. 
> This is enforced on any changed spec in the `v4.1.0` webhook, but prior operator versions used the config field directly to determine the operator's included token audience.
> Clusters upgraded without this must revert to an older operator version or set the `required_claims.aud` config manually via AIS CLI. 

### Added

- `spec.nodeJoin.secretName` to mount a Secret for AIS's node-join authentication. The operator points `auth.intra_cluster.node_join_secret_path` at the mounted credential automatically.
- `spec.tls.public` to configure a separate TLS certificate for the public interface on which AIStore listens. Requires `serverName` and one of `secretName` or `certificate`.
  - The operator verifies the public certificate against `spec.tls.public.serverName`. This must be set to a SAN contained in a user-provided public certificate.
  - If using `spec.tls.public.certificate`, the operator includes `spec.tls.public.serverName` in the provisioned certificate's SAN list.
  - If provided, no node or LoadBalancer host SANs will be included in the cluster certificate, except for target hosts in `hostNetwork` mode with `publicNetDNSMode: IP`.
- `spec.configToUpdate.net.l4.sndrcv_buf_size`. A change to it restarts the cluster pods. Requires AIStore v5.1.0 or later.
- `targetSpec.externalAccess.dns` to make each target advertise `<pod-name>.<domain>` instead of its LoadBalancer IP.
  - `externalDNSAnnotation: true` adds the external-dns hostname annotation to each target's external Service.
  - Webhook rejects the option on `proxySpec` and with `spec.tls` unless `spec.tls.public` is set.
  - If using `spec.tls.public.certificate`, the operator includes `*.<domain>` in the provisioned certificate's SAN list.


#### AIStoreAuth
  - Operator creates the admin `AIStoreAuthProfile` `<namespace>.<name>-admin` when `spec.adminSecret` is set.
    - Deletion of the `AIStoreAuth` waits until no `AIStore` references the profile in `spec.auth.profileRef`.

### Changed

- Updated the `github.com/NVIDIA/aistore` dependency to v1.5.1 ([AIStore v5.1.0](https://github.com/NVIDIA/aistore/releases/tag/v1.5.1)).
- Operator now only includes the cluster's `<namespace>/<name>` in the AIStore token audience when using token exchange, if an audience is required by the AIS cluster.
- All user-provided secret references must pass a SubjectAccessReview.
- A change in the order of `ais-node` container env vars no longer triggers a rollout unless an env var references another.
- Operator caps auth service response reads (OAuth login and token exchange) at 1MiB.
- Operator always calls the AIS API through the proxy headless Service, even when `proxySpec.externalAccess` is set.
- Operator no longer overwrites an existing object that its `AIStore` or `AIStoreAuth` CR does not control, and fails the reconcile instead.
  - Upgrades from an operator older than v2.18.0 must first go through a version from v2.18.0 to v4.1.0, which adds the missing controller reference to existing resources.
- Cleanup Jobs now reference a pinned `ais-operator-helper:v1.0.0` image, instead of the unversioned `latest` tag.

#### TLS

- Cluster TLS certificate includes LoadBalancer endpoints for `externalAccess` with `publicNetDNSMode: Pod`, unless `spec.tls.public` is set.
- Removed unused SANs from cluster TLS certificate when `spec.tls.public` is omitted. See `spec.tls.public` above for behavior when set.
  - Hosts of target pods are added to the SAN list only with `hostPort` or `hostNetwork`, and with `externalAccess` only for `hostNetwork` in `publicNetDNSMode: IP`.
  - Hosts of proxy pods are added to the SAN list only when `hostPort` is set.
- `spec.tls.certificate.additionalDNSNames` and `spec.tls.public.certificate.additionalDNSNames`
  - Webhook rejects newly added entries that are not valid DNS names, including IP addresses. A leading `*.` wildcard is allowed.

#### Target Scaling
- Target scale-down with `scaleDownMode` `decommission` or `safe_decommission` decommissions a target only after its maintenance rebalance finishes, to keep any data that has not been confirmed as migrated off the target. See [Target Scale-Down](../docs/scaling.md#target-scale-down).
  - A target in maintenance without the post-rebalance flag blocks scale-down until it is taken out of maintenance. See [Incomplete Transitions](https://github.com/NVIDIA/aistore/blob/main/docs/lifecycle_node.md#incomplete-transitions).
  - A target with bound data PVCs that left the cluster map before the operator decommissioned it blocks scale-down until it rejoins or `scaleDownMode` is set to `retain`.
- Target scale-down with `scaleDownMode` `decommission` or `safe_decommission` batches all outgoing targets into one rebalance on AIS v5.0 or later, instead of one rebalance per target.
- Target scale-down with `scaleDownMode` `decommission` or `safe_decommission` waits while `spec.configToUpdate.rebalance.enabled` is `false`.
- Target scale-down does not start removing an outgoing target while its pod is missing, starting, not ready, or still joining the cluster map.
- `targetSpec.autoScale.maxUnavailable` counts only the targets that the StatefulSet keeps after the scale-down.

#### AIStoreAuth
  - An `AIStoreAuth` adopts an existing AuthN data PVC that has no controller. A new `AIStoreAuth` with the same name reuses the PVC that an earlier one retained.

---

## v4.1.0

### Added

- `AIStoreAuthProfile`
  - Support for `spec.tokenExchange.scope`.

### Changed

- Updated dependency minor versions.
- Host-cleanup Jobs now carry an owner reference to their `AIStore` CR, and only owned Jobs are waited on or deleted on cluster deletion.
  - Avoid upgrading mid host-cleanup; pre-upgrade Jobs lack the owner reference and may need manual deletion.
- When using token exchange for acquiring an auth token, the Operator will always include an `aud` field in the subject token to prevent it from being used for K8s API server requests if intercepted.
- Drop SubjectAccessReview skip for unchanged `spec.auth.profileRef` -- every spec change re-submits it. 
- `spec.configToUpdate.auth.required_claims.aud`
  - Webhook requires any spec with a `required_claims.aud` list to include the cluster's `<namespace>/<name>` when using a profileRef that specifies token exchange.
  - Webhook will reject a `required_claims.aud` entry in `<namespace>/<name>` form that is not the cluster's own.
- When the `AIStoreAuthProfile` referenced by an AIStore spec does not provide CA details, the operator searches the fallback directory `"/etc/ssl/certs/auth-ca"` for any statically mounted certificates, including both `pem` and `crt` format.
- Authentication service clients no longer cache TLS configuration.
  - Each AIS API client caches its fetched token until invalid or expired, so new token requests rebuild the TLS client from the latest `AIStoreAuthProfile` information.
- Fixed a bug where a cluster failing health check with `apiMode: public` would cause the operator to acquire a new auth token on every reconcile.
  - With `apiMode: public`, a cached AIS API client now updates its endpoint in place when the operator selects a different ready proxy pod.
- AIS API client
  - Clients detect a token that AIS rejects with 401 or 403 from the response itself, rather than from the error of each API call.
  - Rejected or expired tokens are refreshed at most once per reconcile, keeping the cached API client when other parameters are still valid.
  - Clients invalidate the cached token and refetch if the referenced `AIStoreAuthProfile` spec changes, including a profile recreated under the same name.
  - Clusters referencing a deleted profile will fail to reconcile rather than continuing with the cached token.
    - A cluster whose profile is force-deleted will fail decommission API calls and fail deletion. Recreate the profile to finish decommission.
  - Clients are replaced when the cluster's TLS settings change, including `spec.operatorSkipVerifyCrt` and `spec.configToUpdate.net.http.client_auth_tls`.
  - Clients reload the CA from disk on the next reconcile when presented with an AIS certificate that the loaded CA cannot verify.

- `AIStoreAuthProfile`
  - Webhook validation is skipped only for updates that leave `spec` unchanged, so finalizers and annotations can still be patched on a profile whose referenced Secret or ConfigMap is gone.
  - Webhook validation now rejects deletion of a profile that any `AIStore` still references. Clear `spec.auth.profileRef` on the referencing clusters first.
    - Deleting a profile now requires a reachable webhook. To remove one while the operator is down, set `failurePolicy: Ignore` on the `vaistoreauthprofile.kb.io` entry of the operator's `ValidatingWebhookConfiguration` first.

- `AIStoreAuth`
  - Webhook validates secret access for all secrets defined in spec before determining existence.
  - Service links are disabled on the AuthN Deployment pod template, fixing AuthN crash looping on startup when the resource is named `ais-authn`.

### Removed

- `OPERATOR_AUTH_TLS_CACHE_TTL` is now ignored and can be removed from operator deployment.

---

## v4.0.0

### Added 

- `AIS_CLUSTER_NAME` as an environment variable to all AIS pods, set to the AIStore resource name. 
- `spec.configToUpdate.auth.oidc.jwks_cache` to tune JWKS cache refresh intervals.
- All `spec.configToUpdate` fields included in [AIStore v5.0.0](https://github.com/NVIDIA/aistore/releases/tag/v1.5.0).
- `externalAccess.loadBalancer.port` to specify the port for proxy LoadBalancer services used for external access. 
 - Note that customizing the port for target LB services is not yet supported, because proxies redirect requests to the target's public port. 
- Webhook and AIStore type validation ensures consistency between `spec.auth.profileRef` and `spec.configToUpdate.auth` options.


- `AIStoreAuthProfile`
  - Webhook validation rejects requests with user info in `spec.serviceURL`


- `AIStoreAuth`
  - Support for `spec.deployment.pod.annotations` to set custom annotations on the AuthN Deployment pod template.
  - Webhook validation rejects specs when neither `spec.adminSecret` nor `spec.deployment.pod.annotations` are set.

### Changed

- Clusters created before v3.3.0 **will roll proxy and target pods once on upgrade** to apply the `app.kubernetes.io/managed-by` label.
- Fixed operator AIS API URL construction with IPv6 hosts, affecting apiMode: public and proxy LoadBalancer access.
- Updated all existing `spec.configToUpdate` fields to match AIStore v5.0.0 config.


- **Authentication**
  - `spec.authNSecretName` is no longer used to determine operator client token inclusion. 
    - This is now driven only by `spec.auth.profileRef`.
  - OAuth password-grant tokens are no longer treated as expired when the provider omits `expires_in`.
  - Tokens with a lifetime at or below the default 5 minute refresh margin are no longer refreshed on every reconcile.
  - Clarified client config logging for authentication service and AIS API requests.
    - `auth.enabled` is deprecated in favor of `auth.client_auth_required`.
  - `auth.cluster_key` is deprecated in favor of `auth.intra_cluster`.
  - Setting `spec.authNSecretName` sets the AIStore auth config to use the HMAC signing method when no signing method is configured.
    - This sets `spec.configToUpdate.auth.signature.method: HMAC`
    - The webhook now rejects `spec.authNSecretName` alongside allowed OIDC issuers in `spec.configToUpdate`.
  - Setting `spec.auth` to configure operator token provisioning no longer implicitly enables AIS client auth.
  - No spec option outside of `configToUpdate` enables AIStore to enforce valid tokens with all client requests.
    - Set `spec.configToUpdate.auth.enabled` for AIStore versions before v5.0.0.
    - Set `spec.configToUpdate.auth.client_auth_required` for AIStore versions v5.0.0 and newer.


- **Port mapping**
  - The `containerPort` set for both proxies and targets is now derived from `portPublic` rather than `servicePort`. This matches the port written to the AIS config and listened to by the AIS process.
  - Port values now receive the following defaults if not provided in spec:
    - Proxy `portPublic: 51080`
    - Target `portPublic: 51081`
    - `portIntraControl: 51082`
    - `portIntraData: 51083`
    - `servicePort` -- None, previous callers use `externalAccess.loadBalancer.port` or `portPublic`
    - The types of each of these in `ServiceSpec` are now pointers, which is a breaking change for any direct Go importers.
  - When using `targetSpec.hostNetwork`, setting `targetSpec.hostPort` to a value other than `targetSpec.portPublic` (or the default) is invalid and is now rejected by the webhook.

### Deprecated

- `stateStorageClass` and `hostpathPrefix`, deprecated in v3.0.0, are rejected on cluster creation and on any spec update.
  - Use `stateStorage.pvc.storageClass` and `stateStorage.hostPath.prefix`, respectively.
  - Existing clusters keep reconciling with the value they already have, and moving it to `stateStorage` does not roll pods. Migrate before editing anything else in the spec.
  - Both options will be removed in a later release.

- `spec.proxySpec.servicePort` and `spec.targetSpec.servicePort`, warned on cluster creation and on any spec update.
  - Use `proxySpec.externalAccess.loadBalancer.port` for the port a proxy LoadBalancer publishes.
  - See `Port mapping changes` above for other usages.
  - Existing clusters keep reconciling with the value they already have, and clearing it does not roll pods.
  - When set, `servicePort` still provides the default for `externalAccess.loadBalancer.port` so existing LoadBalancers keep their published port.
  - Changing `servicePort` to a non-empty value will be rejected, only removal is allowed.

### Removed

- `spec.auth` individual options. See [compatibility doc](../docs/COMPATIBILITY.md#migrating-aistore-custom-resources-with-auth) for migration instructions to use `spec.auth.profileRef`.
- `OPERATOR_SKIP_VERIFY_CRT` env var. 
  - Use `spec.operatorSkipVerifyCrt` to control TLS certificate verification. 
  - Note this defaults to false unlike the removed default Helm value for `OPERATOR_SKIP_VERIFY_CRT`. 
- Cleanup of the StatsD ConfigMap left behind by deployments predating v3.0.0.
  - Delete any remaining `<cluster>-statsd` ConfigMap manually.
- `spec.proxySpec.capabilities` and `spec.targetSpec.capabilities`, deprecated in v3.0.0.
  - Use `aisContainerSecurityContext` on the same specs.
- `spec.enableExternalLB`, deprecated in v3.1.0.
  - Use `spec.proxySpec.externalAccess` and/or `spec.targetSpec.externalAccess`.
- `spec.clusterDomain`, deprecated in v3.4.0. 
  - AIS clusters will always use the cluster domain the operator is configured with or discovers at startup.
- Go import path `github.com/ais-operator/api/v1beta1`. Import `github.com/ais-operator/api/aistore/v1beta1` instead.

---

## v3.4.0

### Added 

- `AIStoreAuthProfile`
  - Support for `spec.tokenExchange.subjectTokenAudience` to be used when the auth provider requires an audience in the subject token.
  - Support for user-provided OAuth 2.0 password-grant token endpoints.
- Admin clients project a dedicated service account token for token-exchange profiles.

### Changed

- Operator will now discover K8s cluster domain on startup. 
  - Helm value `kubernetesClusterDomain` still sets `KUBERNETES_CLUSTER_DOMAIN` if configured, but the default value is now empty.
  - `KUBERNETES_CLUSTER_DOMAIN` was previously ignored, but now takes precedence if set -- an empty value leads to Operator discovery from its own DNS config. 
  - This becomes the new default cluster domain if not configured on custom resources. On AIStore resources, `spec.clusterDomain` still applies.
  - The operator exits at startup if the domain is neither configured nor discoverable.
- Operator will do a `SelfSubjectReview` on startup; errors will cause operator pod to exit and restart.
  - This requires the `SelfSubjectReview` API, which was added to K8s GA in 1.28.
- Operator token exchange with authentication providers mints a new subject token for exchange instead of passing its own projected ServiceAccount token.
  - This requires an included new `subject-token-role` to allow for `serviceaccounts/token` creation in the operator namespace.

### Deprecated

- `spec.clusterDomain`-- When removed, AIS clusters will always use the cluster domain the operator is configured with or discovers at startup.

--

## v3.3.0

### Added

- `AIStoreAuth` reconciliation
  - Adds shared conversion support for translating Kubernetes API types into server-side apply configurations.
  - Applies optional container resource requirements, security context, and liveness/readiness probes to managed Deployments from `spec.deployment.container`.
  - Applies optional pod security context, node selector, tolerations, affinity, and image pull secrets to managed Deployments from `spec.deployment.pod`.
  - Reconciles an always-present in-cluster ClusterIP Service with optional NodePort and LoadBalancer Services from `spec.externalAccess`, and publishes the endpoint in `status.serviceURL`.
  - Configures cert-manager TLS for AuthN through `spec.tls.certificate`. The default `secret` mode reconciles a `Certificate` and mounts its generated Secret, while `mode: csi` requests and mounts a per-pod certificate through the cert-manager CSI driver. CSI mode omits resolved LoadBalancer endpoints from certificate SANs to avoid status-driven Deployment rollouts. Add externally used hostnames to `spec.tls.certificate.additionalDNSNames`.
  - Reports the `Ready` status condition and manages the `status.observedGeneration` field. `Ready` is the aggregate state of the resource (the observed generation is applied and the AuthN deployment is available).
  - Adds a finalizer that retains the AuthN data PVC on deletion. The `spec.persistence.deletionPolicy` option is introduced to enable the deletion of the PVC with the CR instead. The `Certificate` from `spec.tls.certificate` is deleted with the CR, but the TLS Secret it generated is only removed automatically when cert-manager runs with certificate owner references enabled (`--enable-certificate-owner-ref`).

- New `AIStoreAuthProfile` resource 
  - Provides RBAC-controlled configuration for client logins
  - ClusterRoles for `AIStoreAuthProfile` access: 
    - `aisauthprofile-editor-role` (manage profiles)
      - Bound to the operator ServiceAccount to allow reading profile references and modifying profiles when reconciling `AIStoreAuth`
    - `aisauthprofile-viewer-role` (read profiles)
    - `aisauthprofile-user-role` (reference a profile via the `use` verb without reading it).
    - Each covers all profiles in the cluster; use a role with `resourceNames` to grant a subset.
  - See `config/samples/aisauthprofile_rbac.yaml` for binding examples with a sample ServiceAccount.

- `spec.auth.profileRef` on `AIStore` selects the `AIStoreAuthProfile` the operator uses for AIStore authentication.
  - The submitting user's `use` access on the referenced profile is verified with a `SubjectAccessReview`.
  - Takes precedence over the remaining `spec.auth` fields, which will be deprecated.

### Changed

- **BREAKING** Default value for `spec.auth.serviceURL` is now the `https` authN internal service name rather than `http`.
- Removed automatic injection of admin credentials into the admin client pod.
- AIStore TLS certificate SANs are now sorted and deduplicated before populating Certificate resources and CSI volume attributes.
- AIStore TLS certificates are now provisioned consistently across `mode: secret` and `mode: csi` (both modes set the same key usages and apply `tls.certificate.duration` and `tls.certificate.renewBefore` when specified).
  - When those lifetime fields are unset, both modes use cert-manager's own defaults (the operator no longer substitutes an 8760h lifetime and a 720h renewal window in `mode: secret`).
  - Existing clusters in `mode: secret` that leave those fields unset **will have their certificates re-issued once on upgrade** under cert-manager's shorter default lifetime (set `tls.certificate.duration` and `tls.certificate.renewBefore` to explicitly keep the previous values).
  - Existing clusters in `mode: csi` **will roll proxy and target pods once on upgrade** (added key usages attribute changes the pod template).
- Host state cleanup jobs now target a cluster's own scoped directory (`prefix/namespace/name`) instead of the shared hostpath prefix, so tearing down one cluster no longer removes state belonging to other clusters that might share the prefix.
- Operator-managed admin clients now use the namespace's default ServiceAccount without mounting its token.
- Operator helm chart generation drops API-server managed `status` field from generated CRDs.
- Proxy controller now requires primary proxy candidates to be fully ready and on the latest revision before re-assigning the primary ahead of scale down. 
- When autoscaling is enabled, the desired cluster size is now computed based on the union of (nodes where AIStore is currently running) and (nodes where AIStore is schedulable). This fixes an issue where marking a node unschedulable but not evicting the AIStore pods on it would cause the cluster to scale 
down unnecessarily. Note that this will only take effect once a rollout to proxy and target statefulsets happens.

### Deprecated

- Deprecated individual `spec.auth` options in favor of the new `spec.auth.profileRef`. See [auth_profile](../docs/auth_profile.md)
  - These will be removed in the next major release.

---

## v3.2.0

### Added

- `AIStoreAuth` reconciliation 
  - Generates a `{name}-config` ConfigMap containing a fully rendered `authn.json`.
  - Provisions a `{name}-storage` PersistentVolumeClaim for AuthN state. Persistence supports dynamic provisioning via `spec.persistence.storageClass` or binding to a pre-provisioned PV via `spec.persistence.volumeName`.
  - Validating webhook now enforces that referenced `spec.adminSecret`, `spec.hmacSecret`, and `spec.rsaPassphraseSecret` Secrets already exist, and that `spec.hmacSecret` and `spec.rsaPassphraseSecret` are not set together.
  - Creates a Deployment that mounts the rendered configurations, persistent volumes, referenced Secrets, and rolls out pods when the rendered configuration changes.
- Operator-provisioned certificates via `tls.certificate` will include service external endpoints in the SAN list when using `externalAccess` options.
- `spec.stateStorage.emptyDir` option to use an `emptyDir` volume for state storage. This is a Kubernetes-native way to manage state that works well if a cluster is expected to always be active.
- `spec.targetSpec.scaleDownMode` option to control target scale-down behavior:
  - `safe_decommission` (default): Rebalances data off the node and removes the target while keeping its on-disk data, and warns when rebalance is disabled since data is migrated only when rebalance is enabled (recommended for local AIS buckets, whose data cannot be recovered if lost).
  - `decommission`: Rebalances data off the node, then removes the target and deletes its on-disk data (the data is deleted without migrating when rebalance is disabled).
  - `retain`: Keeps data on the node via maintenance mode, for use when a replacement pod is expected to reschedule there immediately.

### Changed

- Migrated AIS API TLS certificate verification toggle to `spec.operatorSkipVerifyCrt`.
- Proxy statefulset will set `AIS_PUBLIC_HOSTNAME` on pods regardless of `proxySpec.externalAccess`.
  - Previously, if `externalAccess` was enabled and `AIS_PUBLIC_HOSTNAME` was omitted, pods would resolve the pod IP as the public hostname. These IPs are not included in provisioned certificates and will fail verification in keepalive or health check fallback scenarios.
- If defining operator auth access via `spec.auth.usernamePassword`, the submitting user's access to the referenced Secret is verified with a `SubjectAccessReview`.

### Deprecated

- `OPERATOR_SKIP_VERIFY_CRT` env option. Use `spec.operatorSkipVerifyCrt`; env is used only as fallback when the spec field is unset.

---

## v3.1.0

### Added

- Added `maxUnavailable` to `proxySpec.autoScale` and `targetSpec.autoScale` to prevent autoscale scale-down while a cluster has unavailable pods within the configured budget.
- `AIStoreAuth` custom resource (`auth.ais.nvidia.com/v1alpha1`), served by the existing operator. This addition also introduces API types, a validating webhook, and a no-op reconciler for `AIStoreAuth` as the foundation for managing AuthN deployments via the operator.
- Added `spec.proxySpec.externalAccess` and `spec.targetSpec.externalAccess` for additional control of external services to expose pod access; currently limited to LoadBalancers. 

### Changed

- Deprecated `enableExternalLB`. Use `spec.proxySpec.externalAccess` and `spec.targetSpec.externalAccess` for equivalent and extended config.

---

## v3.0.0

This release will result in an AIStore cluster rollout to sync pod templates.

### Added

- Default pod-level security context applied when `securityContext` is unset, with runtime-default seccomp profiles.
- AIS-container security context spec option `aisContainerSecurityContext` to replace `capabilities`. Keeps the same underlying K8s type.
  - Default when `aisContainerSecurityContext` is unset: drop all capabilities and disallow privilege escalation.

### Changed

- Admission webhook
  - Rejects specs that set both `spec.tls` and any of `configToUpdate.net.http.{server_crt,server_key,client_ca_tls}`. The operator owns these paths (`/var/certs/{tls.crt,tls.key,ca.crt}`) whenever `spec.tls` is configured.
  - Allows updates to both proxy and target `capabilities`, mapped to container security context.
- Target rollouts now tolerate Kubernetes-unschedulable pending pods.

- Container spec comparison and sync are now unified across init, primary, and sidecar containers, with a per-kind rollout-trigger policy:
  - **Sidecars** (e.g. `ais-logs`): `resources` and `securityContext` diffs now trigger a rollout in addition to `image`.
  - **Init containers**: all init containers are compared. `securityContext` diffs now trigger a rollout in addition to `image`; `env` and probe diffs no longer trigger.
  - Renaming a container at the same index now triggers a rollout.
- Pod template field removals cause a rollout to sync (previously only `env` respected removals).
- All label-based selection will use prefixed labels `app.kubernetes.io/name` and `app.kubernetes.io/component` 
  - Labels applied to pods are NOT changed.
  - Newly-created StatefulSets select only on prefixed labels. Existing StatefulSets continue to select on all labels and are not updated in place. 
  - Replaces selector usage of `app` and `component`. Legacy labels remain on pods and StatefulSets for compatibility with existing selectors.
  - User labels cannot override `app.kubernetes.io/name` and `app.kubernetes.io/component`.
- Deprecated the `capabilities` spec option, replaced with a more accurate `aisContainerSecurityContext`.
- Deprecated the `stateStorageClass` and `hostpathPrefix` root-level spec options. Use `stateStorage.pvc.storageClass` and `stateStorage.hostPath.prefix`, respectively.
- Updated default manager args set by the operator kustomize overlay and resulting helm chart:
  - Enable leader election by default.
  - Set explicit bind addresses for health probe and metrics.
  - Metrics server will now use the certificate from the `metrics-server-cert` secret.

### Removed

- Removed StatsD ConfigMap, volume, and mounts
  - StatsD support was deprecated in AIStore in v3.28 and dropped in v4.0
- Deprecated TLS spec fields: `spec.tlsCertificate`, `spec.tlsSecretName`, `spec.tlsCertManagerIssuerName`.
  - Migrate to `spec.tls.certificate`, `spec.tls.secretName`, or `spec.tls.certificate` with `mode: csi` respectively before upgrading. Existing CRs that still use the old fields will be rejected by the new schema.
- Deprecated log-sidecar spec fields: `spec.logSidecarImage`, `spec.logSidecarResources`.
  - Migrate to `spec.logSidecar.image` and `spec.logSidecar.resources` before upgrading.
- Backwards-compatible env-var rollout skips: `AIS_PUBLIC_HOSTNAME` removals on the AIS container and `AIS_PUBLIC_DNS_MODE`/`HOST_IPS` additions on the init container will now trigger a rollout instead of being ignored.
- Rollout-skip for adding `resources.requests.ephemeral-storage`; resource diffs are now compared in full.

---

## v2.19.0

- Updated default image for adminClient deployment to use fully qualified registry `docker.io/aistorage/ais-util`
- `tls.certificate.mode: secret` certificates now include cluster-node hosts as SANs (per `publicNetDNSMode`) regardless of autoscaling.
- `tls.certificate.mode: csi` no longer auto-includes node-derived SANs in autoscale-enabled clusters; specify hosts via `additionalDNSNames` or `hostnameMap`.
  - Prior behavior injected the autoscale node list into per-pod CSI cert SANs, forcing a pod rollout on every node change.

## v2.18.0

### Changed

- Fixed a bug where API calls to specific AIS nodes could select the incorrect nodes. Cluster map lookup used the pod name prefix, but could previously falsely match an entry with hostname `ais-target-10.ais.svc.cluster.local` when using `ais-target-1` as a prefix.
- Skip creating unused cert-manager Certificate in CSI TLS mode.
- Fixed a bug where a slow StatefulSet controller could result in delayed ObservedGeneration update, causing a re-enable of rebalance during rollout
- Migrated reconciliation of resources to server-side apply:
  - ConfigMaps
  - RBAC (ServiceAccount, Role, RoleBinding)
  - cert-manager Certificate
  - proxy/target Services (headless and LoadBalancer)

## v2.17.0

### Changed

- Updated Go version to 1.26.
- Updated AIStore API to v4.4 along with other dependencies.
- Make volume spec sync ignore order.
  - For deployments created prior to 2.12, an update to 2.15.0 would cause an AIS rollout because of an added sync on volumes if both cloud credentials and TLS volumes existed in a deployment.
  - This order was changed in v2.12.0 but not synced until v2.15.0

## v2.16.1

### Changed

- Fixed a bug where requested storage capacity with non-integer byte conversions (e.g. `5.8Ti`) would round up in PVCs and fail to bind to PVs.  

## v2.16.0

### Changed

- Respect explicit `configToUpdate.auth.enabled: false` when `spec.auth` is configured, instead of unconditionally forcing `true`.
- Fixed syncPodTemplate not syncing env var removals when the desired env slice was a prefix of the current, causing rollout loops on config changes such as clearing `authNSecretName`.
- Invalidate the AIStore API client on authentication failure, not just on failure to acquire initial token.
- Mount path size is now optional to better support hostPath data mounts.
- On cluster decommission, data PVCs are now deleted whenever `cleanupMetadata` is enabled, regardless of `cleanupData`.
    - Clarifies the purpose of `cleanupData` as an API option to AIS for cleaning data on disk.
    - Use node selectors for host path cleanup jobs rather than querying existing pods by label.
    - Validate CRD only allows `cleanupData` if `cleanupMetadata` is enabled.

## v2.15.0

### Changed

- Restore rebalance config before decommissioning targets during scale-down, as it may still be disabled from a prior rollout.
- Separated rollout (pod template updates) and scaling (replica count changes) into explicitly guarded operations that cannot overlap
- Target decommission now checks pod status when a node is absent from the cluster map, skipping pods that are NotFound, Unschedulable, or in CrashLoopBackOff and waiting for others to register.
- Replaced `ClusterScaling` CR state with predicates inferred from StatefulSet status fields; reconciliation decisions are no longer driven by CR state
- Admin client reconciliation
  - Skips externally-managed deployments (e.g. deployed via Helm) to avoid conflicts
  - Uses K8s patch API to avoid update conflicts
  - Fixed a bug causing API calls every reconcile due to K8s default fields

### Added

- AuthN support for operator-managed admin client when `spec.auth.usernamePassword` is configured
- Restricted security context for init and logSidecar containers
- Native support for arm64 hosts with multi-arch container image build targets
- Added `operator_state.md` documenting the cluster lifecycle states
- `spec.proxySpec.pvcRetentionPolicy` and `spec.targetSpec.pvcRetentionPolicy` for configuring retention policies for persistent volume claims.
- Default init container resources set to 1 CPU / 1Gi memory (requests == limits) to support Guaranteed QoS
  - Applied on spec sync to avoid forced rollout
- Reconciliation for volumes and priority class name.
- Sync primary container securityContext from spec
- `spec.proxySpec.probes` and `spec.targetSpec.probes` for configuring health probe timing parameters (liveness, readiness, startup) per daemon role

## v2.14.0

### Changed

- Helm chart will now be persistent in the repository at `operator/helm` and allow additional customization and overrides of manifests
- Updated all tool versions and minor dependencies
- Updated target pod rollout strategy to search for lowest pod ordinal not on new revision instead of relying on `UpdatedReplicas`
- Fixed a bug where readiness check against target count would deadlock when scaling up by >1 replica

### Added

- `spec.logSidecar` option to consolidate log sidecar configuration
- `namespaceScope` helm value takes an optional list of namespaces the operator can access and watch
  - Disables the ClusterRoleBinding for the operator ServiceAccount to the ClusterRole
  - Templates a RoleBinding for each namespace provided to the operator ServiceAccount
  - Templates a ClusterRole and binding for specific cluster-wide resource watches (nodes, storage classes)
  - Adds the list of namespaces as a comma-separated arg `--watch-namespaces` to the manager command to restrict watched namespaces 
- `spec.tls` option to consolidate TLS configuration under a single field.
  - `tls.secretName` for using an existing Kubernetes TLS secret.
  - `tls.certificate` for cert-manager managed certificates with `mode: secret` (Certificate CR) or `mode: csi` (CSI driver).

### Deprecated

- `spec.tlsCertificate` - use `spec.tls.certificate` instead.
- `spec.tlsSecretName` - use `spec.tls.secretName` instead.
- `spec.tlsCertManagerIssuerName` - use `spec.tls.certificate` with `mode: csi` instead.
- `spec.logSidecarResources` - use `spec.logSidecar.resources` instead.
- `spec.logSidecarImage` - use `spec.logSidecar.image` instead.

### Removed

- Cleanup code for legacy cluster-specific ClusterRoles and ClusterRoleBindings, along with associated permissions

## v2.13.0

### Changed

- TLS options (`tlsCertificate`, `tlsSecretName`, `tlsCertManagerIssuerName`) now automatically set AIS TLS config to use auto-mounted certificates at `/var/certs`.
- Fixed a missing RBAC rule for job creation, required to run host path cleanup jobs. 
- Updated `ConfigToUpdate` to bring config options to parity with AIS version 4.2.

### Added

- `spec.tlsCertificate` option to generate TLS certificates via cert-manager.
- Operator deployments will now create a ServiceAccount `ais-operator-controller-manager` and bind only that ServiceAccount to the `ais-operator-manager-role` ClusterRole. 
- `priorityClassName` spec option to set a priority class for AIS pods
- `logSidecarResources` spec option to set K8s resource options for the logging sidecar

## v2.12.2

### Changed

- Updated helm chart generation scripts to use new `helm` overlay for better templating.
- Operator now correctly detects endpoint changes in AIS clusters and recreates the client when the URL (including ports) changes.  
- Removed limitations on path length for HostPath volume mounts by using a constant, indexed volume name for HostPath volumes within pods.
- Fixed a bug where if all cluster nodes and state are lost but the CR is persisted in K8s, clusterID in status would not update to new cluster.
- Reduced scope of ClusterRole `manager-role`
- Tightened default securityContext for manager pod and container


### Added

- `spec.targetSpec.pdb` option to configure a PodDisruptionBudget for target pods.

## v2.11.0

### Added

- `spec.adminClient` option to deploy an AIS admin client auto-configured to connect to the cluster.
  - Supports custom CA trust via `caConfigMap` for TLS-enabled clusters.
- Host cleanup jobs use all tolerations provided to proxy and target pods.

### Removed

- `AIS_AUTHN_CM` operator deployment environment variable and kustomize patch
- All references to deprecated ConfigMap-based cluster authentication info for the operator. Use the `auth` option from spec.
- Deprecated option `enableNodeNameHost`. Use `publicNetDNSMode: Node` for equivalent behavior.

## v2.10.0

### Added

- Add support for OAuth compatible 3rd party auth services with password-based login. Set `auth.serviceURL` to the token login endpoint and configure `auth.usernamePassword.loginConf.clientID`
- Add `publicNetDNSMode` option. Supports `IP`, `Node`, or `Pod` values to determine what AIS uses for public network DNS. `IP` is the current default and matches existing deployments. `Pod` can be used with host networking to use pod DNS to resolve the host IP, allowing for more granular TLS certificates.
- Add `HOST_IPS` env var to init containers with field ref `status.hostIPs`. Used for future init containers to use to determine public host based on other options without an explicit variable from the operator.

### Changed

- Deprecate `enableNodeNameHost` added in v2.9.1 in favor of `publicNetDNSMode == Node`

## v2.9.3

### Changed

- Updated dependencies including AIS to latest `v4.1-rc1` commit to include latest `cluster_key` config

## v2.9.2

### Changed

- Avoid checking for removed env var `AIS_PUBLIC_HOSTNAME` for AIS container that would cause rollout on upgrade

## v2.9.1

### Added

- Add `enableNodeNameHost` to allow using K8s node hostnames for public interface. Uses K8s environment `spec.nodeName` instead of `status.hostIP` if enabled.

### Changed

- Fixed a bug where an empty `net.http.client_auth_tls` in AIS spec would cause an exception if TLS enabled

## v2.9.0

### Added

- Auth
  - Support for new AIS config options under `configToUpdate.auth.cluster_key` for configuring target validation of proxy-signed requests
  - TLS support for operator-to-auth service communication with `spec.auth.tls.caCertPath` configuration 
  - Fallback to default CA bundle path (`/etc/ssl/certs/auth-ca/ca.crt`) when `spec.auth.tls.caCertPath` is not configured
  - TLS config caching (6 hour TTL) to minimize disk I/O when loading CA certificates
  - `truststore` package for CA certificate loading and TLS configuration management
  - TLS certificate verification for the auth service can be disabled via `spec.auth.tls.insecureSkipVerify` (not recommended for production)
  - Operator mounts `ais-operator-auth-ca` ConfigMap to `/etc/ssl/certs/auth-ca` for Auth CA certificates when `authCAConfigmapName` is specified in the helm chart
  - OIDC issuer CA configuration via `spec.issuerCAConfigMap` for automatic certificate mounting and `auth.oidc.issuer_ca_bundle` configuration

- Autoscaling cluster size can now be limited by `spec.proxySpec.autoScale.sizeLimit` and `spec.targetSpec.autoScale.sizeLimit`

### Changed

- Auth
  - TLS configuration only applied for HTTPS URLs; HTTP connections skip
  - Return errors on TLS failures instead of silently falling back to insecure connections
  - Operator uses required audiences from AIStore cluster's `spec.configToUpdate.auth.required_claims.aud` to requests tokens with matching audiences during token exchange
  - Configurable Helm values (`authCAConfigmapName` and `aisCAConfigmapName`) for auth service and AIStore custom CA bundle configmaps
- Fixed a bug where resuming from shutdown state would become stuck on target scale up due to failing API calls
- Build: `mockgen` now installed to `LOCALBIN` with versioned suffix to prevent version mismatches that cause unnecessary diffs in generated mock files
- Use a common statefulset ready check for better enforcement of proxy rollout before starting target rollout
- Removed deprecation notice for `hostPathPrefix` option, with `stateStorageClass` still recommended for easier host cleanup

### Deprecated

- Defining the location of the admin credentials secret via `AIS_AUTHN_CM` ConfigMap
  - Use `spec.auth.usernamePassword.secretName` and `spec.auth.usernamePassword.secretNamespace` for static secrets
  - Use `spec.auth.tokenExchange` options for token exchange

## v2.8.0

### Added

- Helm chart: AIStore CRD now includes `helm.sh/resource-policy: keep` annotation to prevent CRD deletion during `helm uninstall`, protecting AIStore clusters from cascade deletion
- Add `clusterID` field in AIStore status to track the unique identifier for the cluster
- Operator to check cluster map proxy/target counts match the spec before setting the CR `Ready` condition to `True`
- Auth
  - RFC 8693 OAuth 2.0 Token Exchange support for AuthN token exchange with proper form-encoded requests
  - `TokenInfo` struct to track both token and expiration time returned from AuthN
  - Support for RFC 8693 standard response fields (`access_token`, `issued_token_type`, `token_type`, `expires_in`)
  - Backward compatibility with legacy `token` field in token exchange responses
  - AuthN configuration can now be specified directly in the AIStore CRD via `spec.auth` field with support for multiple authentication methods (username/password and token exchange) using CEL validation

### Changed

- Updated Go version to 1.25 and updated direct dependencies
- Reduced requeues and set specific requeue delays instead of exponential backoff
- Set `publishNotReadyAddresses: true` on headless SVCs for proxies and targets to enable pre-readiness peer discovery

- Auth
  - Token exchange now implements RFC 8693 specification with `application/x-www-form-urlencoded` content type
  - AuthN client methods now return `*TokenInfo` instead of plain string to include expiration metadata
  - Token exchange requests use RFC 8693 required fields: `grant_type`, `subject_token`, and `subject_token_type`
  - Operator AuthN configuration prioritizes CRD `spec.auth` over ConfigMap (ConfigMap approach is deprecated but supported for backward compatibility)
  - TLS configuration is now only applied for HTTPS URLs (HTTP connections no longer attempt TLS setup)
  - Updated CRD `configToUpdate.auth` options to match latest changes to AIS config including RSA key support, required audience claims, and OIDC issuer lookup

## v2.7.0

### Added

- Auto-scaling mode: Set `size: -1` to automatically scale proxy/target pods based on node selectors and tolerations
- Host path mounting: Use `useHostPath: true` in mount spec to bypass PV/PVC provisioning for direct host storage
- Auto-scale status tracking: New `AutoScaleStatus` field in cluster status tracks expected nodes for autoScaling clusters
- Token exchange authentication support to allow operators to exchange tokens (e.g., Kubernetes service account tokens or OIDC tokens) with authentication services for AIS JWT tokens
- Token expiration tracking: Support for OAuth `expires_in` field in token exchange responses with automatic token refresh
- Efficient token refresh: In-place token updates without rebuilding HTTP clients when tokens expire

### Changed

- Size validation: Allow `size: -1` for autoScaling mode
- Update target StatefulSet update strategy changed from RollingUpdate to OnDelete.
- Set maintenance mode before pod deletion during target rollouts.
- Reverse target rollout order to start from lowest ordinal (0 to N-1).

##  v2.6.0

### Added

- Read authN configuration and secret location from ConfigMap defined by `AIS_AUTHN_CM`

### Changed

- Fix cleanup job loop to skip deleted jobs and avoid unnecessary requeues during cluster cleanup.
- Enforce primary proxy reassignment, if required, during proxy scaledown (was previously best-effort).
- Refactor proxy scaledown handling to improve primary proxy reassignment and node decommissioning with better logging.

### Removed

- All AuthN environment variables from operator deployment
  - `AIS_AUTHN_SU_NAME`
  - `AIS_AUTHN_SU_PASS`
  - `AIS_AUTHN_SERVICE_HOST`
  - `AIS_AUTHN_SERVICE_PORT`
  - `AIS_AUTHN_USE_HTTPS`
##  v2.5.0

### Changed

- Allow configured cloud backends via `spec.configToUpdate.backend` in the absence of K8s secrets -- supports alternative secret injection
- Use statefulset status to simplify proxy rollout
- Update direct dependencies including AIS

## v2.4.0

### Added

- Add support for `labels` in `AIStore` CRD to allow users to specify custom labels that will be applied to either proxies or targets Pods.
- Add support for `AIS_TEST_API_MODE` environment variable to specify API mode for non-external LB clusters.
- Add support for `TEST_EPHEMERAL_CLUSTER` environment variable to skip cleanup/teardown when testing on ephemeral clusters (e.g. in CI).
- Add optional mount for `operator-tls` for supplying the operator with a certificate for client authentication.
- Add `ais-client-cert-path` for defining specific location of operator AIS client certificates.
- Add `ais-client-cert-per-cluster` to support separate certificate locations for each AIS cluster.
- Add `OPERATOR_SKIP_VERIFY_CRT` option to deployment, which will initially default to `True` to match previous deployments.
- Add TLS configuration to AIS API client, supporting additional CA trust and client Auth.
- Add kustomize patch to mount a configMap `ais-operator-ais-ca` for trusting specific AIS CAs.


### Changed

- Apply `imagePullSecrets` for image pull authentication to service account instead of individual proxy/target pod specs.
- Update RBAC rule in AIS service account to remove access to secrets and configmaps.
- Update kustomize structure to support overlays with different patch options on top of a common base.
- Remove kustomize usage of deprecated 'vars'.

## v2.3.0

### Added

- Support for the following env vars for testing
  - AIS_TEST_NODE_IMAGE
  - AIS_TEST_PREV_NODE_IMAGE
  - AIS_TEST_INIT_IMAGE
  - AIS_TEST_PREV_INIT_IMAGE

### Changed

- **COMPATIBILITY CHANGE**: Removed creation of a ServiceAccount with ClusterRole. ClusterRoles for existing clusters will be deleted.
  - Since ClusterRole is not namespaced, this allowed a creation of a namespaced AIS custom resource to result in a service account with cluster-wide access,
    which could then be impersonated.
  - This operator version will ONLY support AIS versions v3.28 or later.
  - Older AIS versions will error when trying to use the removed ClusterRole.
  - Related AIS change: https://github.com/NVIDIA/aistore/commit/160626c8fa44fc43ba7e9d42561dfbfe4216745e
