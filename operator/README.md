# AIS Kubernetes Operator

## Overview
AIStore is designed to run natively on Kubernetes.
This folder contains the **AIS Operator** for managing the resources and lifecycle of AIS clusters on Kubernetes.
The project extends the native Kubernetes API to deploy, scale, upgrade, decommission, and otherwise automate management of all aspects of the AIStore lifecycle.

> **WARNING:** The AIS K8s Operator is currently undergoing active development. Please see the [compatibility docs](../docs/COMPATIBILITY.md) for info on upgrades and deprecations.

### Production Deployments

See our guide for deploying [AIStore on Kubernetes](../docs/README.md).

## Resource Ownership

The operator records which custom resource manages the Kubernetes objects it creates.
Namespaced resources use controller owner references; cluster-scoped `AIStoreAuthProfile` resources use ownership labels.
When a managed custom resource is deleted, the operator deletes only the objects that resource controls.
The operator does not delete objects controlled by another resource or without a recorded owner or specific operator labels (see [PVC and PV Cleanup](../docs/redeployment.md#pvc-and-pv-cleanup)).
An `AIStoreAuth` adopts an existing PVC with its AuthN data PVC name if that PVC has no controller owner reference.

## Deploying AIS
### Prerequisites

To deploy the operator, only a K8s cluster, `kubectl`, and a certificate provider (see below) are required. 
Check out our [prerequisites doc](../docs/prerequisites.md) for production deployment requirements. 

### Operator Deployment Options

AIS operator employs [admission webhooks](https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/) to enforce the validity of the managed AIS cluster.
AIS operator runs a webhook server with `tls` enabled, responsible for validating each AIS cluster resource being created or updated.
[Operator-SDK](https://sdk.operatorframework.io/) recommends using [cert-manager](https://github.com/jetstack/cert-manager) for provisioning the certificates required by the webhook server.
However, any solution which can provide certificates to the AIS operator pod should work.
The operator loads from the `webhook-cert-path` arg which defaults to `/tmp/k8s-webhook-server/serving-certs/`.

For quick deployment, the `deploy` command provides an option to deploy a basic version of `cert-manager`.
However, for more advanced deployments it's recommended to follow [cert-manager documentation](https://cert-manager.io/docs/installation/kubernetes/).

### Configure Operator TLS and mTLS

For the overall picture of how TLS fits together across AIS, AuthN, and the operator, refer to the [TLS guide](../docs/tls.md). This section covers the operator-side configuration.

The operator communicates with the deployed AIS clusters over the AIS API.

#### Enabling TLS Certificate Verification

Certificate verification for Operator to AIS API calls is controlled by `spec.operatorSkipVerifyCrt` on the AIStore CR, which you can set through the ais-cluster Helm chart's `operatorSkipVerifyCrt` value.
Set `false` to verify certificates or `true` to skip verification:

```yaml
spec:
  operatorSkipVerifyCrt: false
```

By default, the CR field is unset and the operator verifies all certificates.

#### Configuring Custom CA Certificates for AIS Clusters (Optional)

If your AIS cluster uses an untrusted CA (not in the system trust store), you need to provide the CA certificate.
Configure this using Helm chart values:

```yaml
controllerManager:
  manager:
    aisCAConfigmapName: my-ca-bundle  # Name of ConfigMap with CA certificates
```

The ConfigMap should contain `.crt` or `.pem` files with your CA certificates. The operator will automatically mount it to `/etc/ais/ca`.

For kustomize-based deployments, you can apply a patch to override the ConfigMap name. 
See [manager_ca_configmap_patch.yaml](config/overlays/default/manager_ca_configmap_patch.yaml) for reference and the example below:

```yaml
# config/overlays/custom/manager_ca_patch.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: controller-manager
  namespace: system
spec:
  template:
    spec:
      containers:
        - name: manager
          volumeMounts:
            - name: ais-ca
              mountPath: /etc/ais/ca
              readOnly: true
      volumes:
        - name: ais-ca
          configMap:
            name: my-ca-bundle  # Your CA bundle ConfigMap name
            optional: true
```

#### Configure Operator API Access to Authenticated AIStore

See the [authentication doc](../docs/authentication.md) for configuring Operator access to the AIStore API for admin control on a per-cluster basis.  

#### Auth Service TLS Configuration

When using auth services with HTTPS, TLS certificate verification is enabled automatically.
By default, the operator uses the system CA trust store. 

If your auth service uses an untrusted CA (not in the system trust store), there are two options to add trust: 
1. Provide the CA certificate reference via the [AIStoreAuthProfile spec.tls.caConfigMapRef](../docs/auth_profile.md) (preferred). 
1. Provide the CA certificate using Helm chart values:

```yaml
controllerManager:
  manager:
    authCAConfigmapName: my-auth-ca-bundle  # Name of ConfigMap with auth service CA certificates
```

In both cases, the ConfigMap should contain `.crt` or `.pem` files with your CA certificates.
The operator will automatically mount it to `/etc/ssl/certs/auth-ca` and use it for auth service connections.

**Note**: The operator reads the CA certificates each time it builds an auth service client.
If you update an existing ConfigMap mounted at `/etc/ssl/certs/auth-ca`, changes propagate to running pods within ~60 seconds (kubelet sync).
A ConfigMap referenced by `spec.tls.caConfigMapRef` takes effect as soon as the operator observes the update.

#### Mutual TLS / Client Auth

To enable mutual TLS (mTLS) between the operator and an AIS cluster, first create a certificate with `usage: client auth` defined (see [cert-manager docs](https://cert-manager.io/docs/usage/certificate/)).

You can mount this into the pod with a tool such as the [Vault agent](https://developer.hashicorp.com/vault/docs/agent-and-proxy/agent), or you can create a secret `operator-tls` in the operator namespace.
This secret will be mounted by default at `/etc/operator/tls`. 
The operator will use the client certificate at this location when communicating with AIS clusters.

To configure the location of the operator's client cert, use the `ais-client-cert-path` when running the manager. 

If the `ais-client-cert-per-cluster` arg is provided, the operator will load the value from `ais-client-cert-path` and append the values from each cluster's namespace and name when loading certificates.
For example, `/etc/operator/tls/aisNamespace/aisCluster`.

See the linked [certificates diagram](../docs/diagrams/certificates.jpg) for a visualization of the TLS options.

#### Webhook and Metrics TLS (Internal)

The operator's admission webhook and metrics endpoints are served over TLS using certificates that the install provisions on its own. This is internal to the operator and needs no configuration.

A self-signed `Issuer` (`selfsigned-issuer`) issues a `serving-cert` Certificate (secret `webhook-server-cert`) for the webhook service, along with a separate certificate for the metrics endpoint. The `ValidatingWebhookConfiguration` is annotated with `cert-manager.io/inject-ca-from`, so cert-manager's CA injector populates its `caBundle`. Both the Helm chart and the kustomize overlays create these resources, which is why `cert-manager` is a prerequisite for installing the operator.

### Deploy AIS Operator

First, install the AIS CRD:

```console
make install
```

Then run the deployment with `make deploy`.
This will apply the [default kustomization](./config/overlays/default/kustomization.yaml) configuration. 
```console
$ IMG=aistorage/ais-operator:latest make deploy
```

### Ensure the operator is ready
```console
$ kubectl get pods -n ais-operator-system
NAME                                               READY   STATUS    RESTARTS   AGE
ais-operator-controller-manager-64c8c86f7b-8g8pj   1/1     Running   0          18s
```

### Deploy sample AIS Cluster
**Note: If you are testing on minikube with multiple mounts, each mount defined in the AIS spec must have the same label**
```console
$ kubectl create namespace ais
$ kubectl apply -f config/samples/ais_v1beta1_aistore.yaml -n ais
$ kubectl get pods -n ais
NAME                                                  READY   STATUS    RESTARTS   AGE
aistore-sample-proxy-0                                1/1     Running   0          2m8s
aistore-sample-target-0                               1/1     Running   0          2m21s
```

### Deploying an admin client

The operator can optionally deploy an admin client pre-configured with the cluster endpoint.
The default [image](https://hub.docker.com/r/aistorage/ais-util) includes the AIStore [CLI](https://github.com/NVIDIA/aistore/blob/main/docs/cli.md) and [Python SDK](https://pypi.org/project/aistore/), as well as [aisloader](https://github.com/NVIDIA/aistore/blob/main/docs/aisloader.md).

```yaml
spec:
  adminClient: {}
```

For TLS-enabled clusters, provide the CA bundle as a ConfigMap so the client trusts the cluster certificate.
Refer to [Trusting a self-signed CA](../docs/tls.md#trusting-a-self-signed-ca) for where this ConfigMap comes from:

```yaml
spec:
  adminClient:
    caConfigMap:
      name: my-ca-bundle
```

For clusters with a configured auth profile reference `spec.auth.profileRef`, the admin client is pre-configured with the environment variable `AIS_AUTHN_URL` set to the auth service URL.
Token-exchange profiles also create a dedicated service account and project its token at `/var/run/secrets/ais/auth/token`.

Export credentials:

```bash
export AIS_AUTHN_USERNAME=admin
export AIS_AUTHN_PASSWORD=<your-password>
```

Log in from the client pod:

```bash
ais auth login "$AIS_AUTHN_USERNAME" -p "$AIS_AUTHN_PASSWORD"
```

Open a shell in the client:

```console
$ kubectl exec -it -n ais deploy/aistore-sample-client -- /bin/bash
```

Or, run a one-off command:

```console
$ kubectl exec -it -n ais deploy/aistore-sample-client -- ais show cluster
```

### Enabling External Access

This section discusses AIStore accessibility by external clients - the clients **outside the Kubernetes cluster**.

By default, each AIS pod will deploy with a `HostPort` configuration, allowing any client with access to the host to communicate to the pod directly over the specified port. 

The AIStore custom resource supports per-role external access via `spec.proxySpec.externalAccess` (one shared proxy LoadBalancer) and `spec.targetSpec.externalAccess` (one LoadBalancer per target ordinal). 
External access relies on the K8s cluster assigning an external IP or hostname to these `LoadBalancer` services.

Proxy external access can be enabled on an existing cluster without changing the proxies' advertised addresses.
Disabling proxy external access remains unsupported.
When migrating from Helm `proxyLB`, disable `proxyLB` first and remove or transfer ownership of its existing Service before enabling `proxySpec.externalAccess`.
Admission rejects enablement if the same-named Service is not controlled by this AIStore resource.
Disabling `proxyLB` normally deletes its Service; preserve it through an explicit ownership handoff if the existing LB IP must be retained.

> **NOTE**: Currently, enabling target external access for an existing cluster is not yet supported.
> See the [redeployment](../docs/redeployment.md) guide for redeploying an existing cluster.

#### Setting up External IPs

The cluster must support provisioning enough external IPs to enable the external LoadBalancers.

`proxySpec.externalAccess` creates one shared proxy LoadBalancer, so it needs a single external IP.

`targetSpec.externalAccess` creates one LoadBalancer per target, so it needs N external IPs for a cluster of N targets.

- **Bare-Metal On-Premises Deployments**: For these setups, we recommend using [MetalLB](https://metallb.universe.tf/), a popular solution for on-premises Kubernetes environments.
- **Cloud-Based Deployments**: If your AIStore is running in a cloud environment, you can utilize standard HTTP load balancer services provided by the cloud provider.

External access can be tested locally on `minikube` using the `minikube tunnel` command; for more details, see [this link](https://minikube.sigs.k8s.io/docs/commands/tunnel/).
For testing with KinD, see [cloud-provider-kind](https://github.com/kubernetes-sigs/cloud-provider-kind).

#### Publishing Targets Under a DNS Domain

By default, each target advertises the external IP of its LoadBalancer, and proxies redirect clients to that IP.
Set `targetSpec.externalAccess.dns.domain` to make each target advertise `<pod-name>.<domain>` instead:

```yaml
spec:
  targetSpec:
    externalAccess:
      dns:
        domain: ais.example.com
        externalDNSAnnotation: true
```

- This option is for targets only. For the proxy LoadBalancer, set a DNS name through `proxySpec.externalAccess.annotations`.
- Each `<pod-name>.<domain>` name must resolve to that target's external endpoint, both inside and outside the K8s cluster. Proxies redirect in-cluster clients to the same names.
- `externalDNSAnnotation: true` adds the [external-dns](https://github.com/kubernetes-sigs/external-dns) annotation `external-dns.kubernetes.io/hostname: <pod-name>.<domain>` to each target's external Service. Without it, you must create the DNS records yourself.
  - Note this annotation is supported starting with [external-dns v0.22.0](https://kubernetes-sigs.github.io/external-dns/latest/docs/annotations/annotations/#annotation-prefix).
- `publicNetDNSMode` does not apply to targets with this option.
- The provided `dns.domain` cannot be added, removed, or changed on an existing cluster.
- With `spec.tls`, this option also requires `spec.tls.public`. With `spec.tls.public.certificate`, the operator includes `*.<domain>` in the public certificate. With `spec.tls.public.secretName`, the certificate must cover `*.<domain>`.

#### Waiting for External Services

A target with external access enabled cannot join the cluster until its external service has a resolved external IP or DNS record.
- When using an external service with an external IP only, AIS targets will wait for the IP to resolve before attempting to start.
- When using a published DNS record, versions prior to AIS v5.2 will restart if they fail to join the cluster due to an unresolved DNS record.
  - Starting with AIS v5.2, each target waits for its DNS record before it starts.

On a new cluster, the primary proxy also restarts if no target joins within `timeout.startup_time`.
The cluster recovers without intervention after the records resolve, but users will see restarted containers and potentially `CrashLoopBackOff` errors.
To reduce restarts, increase `spec.configToUpdate.timeout.startup_time`, and set `join_startup_time` to at least twice that value.

### Stable Node IDs

For a new AIStore, the operator sets `AIS_DAEMON_ID_SOURCE=k8s-pod` on all pods, so each AIS node derives its ID from the pod name and namespace.
This means a pod rescheduled to a new K8s node without its old state rejoins the cluster with the same ID.
This requires AIStore v5.3 or later to take effect.
Older versions ignore the variable.
See [Node ID sources](https://github.com/NVIDIA/aistore/blob/main/docs/lifecycle_node.md#node-id-sources) and [Pod Derived IDs](https://github.com/NVIDIA/aistore/blob/main/docs/lifecycle_node.md#pod-derived-ids) for more information.

The operator records the choice in the `aistore.nvidia.com/pod-derived-node-ids: "true"` annotation when it first reconciles an AIStore.
The webhook rejects any other value and any later change to the annotation, except its removal from an AIStore with a hostPath target mount.
An AIStore that exists before this annotation was introduced does not receive the new annotation or environment variable.
A new AIStore that uses a hostPath target mount (`useHostPath`) does not receive them either.
See [Host Path Data Mounts](#host-path-data-mounts).

#### Host Path Data Mounts

Pod-derived IDs are not compatible with `useHostPath` data mounts.
These mounts allow the target node ID to persist on a K8s node while also allowing pods to reschedule to other nodes.
With pod-derived IDs, this may result in ID collisions when target pods reschedule.

We recommend [local PVs](https://github.com/NVIDIA/ais-k8s/tree/main/helm/ais/charts/create-target-pv) over direct host mounts.

The operator removes the annotation and the environment variable from an existing AIStore that uses a hostPath target mount.
See [Compatibility](../docs/COMPATIBILITY.md#pod-derived-node-ids-and-host-path-data-mounts) for clusters that already run an AIStore build that supports pod-derived IDs.

#### Updating From v5.2

For clusters created with the annotation and variable on versions prior to AIStore v5.3, pods contain `AIS_DAEMON_ID_SOURCE=k8s-pod` but do not actively update their IDs.
This section covers how these clusters handle an update to v5.3 or later.

Targets always store persisted state on their data volumes, even when `stateStorage.emptyDir` is used.
Only new targets with no existing state will use pod-derived IDs.
All existing targets will load their persisted ID.

Existing proxies also continue to use their persisted IDs if state is preserved.
However, proxies do not always maintain state (e.g. `stateStorage.emptyDir` or `stateStorage.hostPath` on a fresh node).
If no state exists, a new proxy pod will use a new pod-derived ID.

### Deploying cluster with shared or no disks

In a development/testing K8s setup, the `mountpaths` attached to storage target pods may either be block devices (no disks) or share a disk. 
This will result in target pod errors such as `has no disks` or `filesystem sharing is not allowed`.
To deploy AIStore cluster in such K8s environments, set a shared label for each mountpath as follows:

```yaml
# config/samples/ais_v1beta1_aistore.yaml
apiVersion: ais.nvidia.com/v1beta1
kind: AIStore
metadata:
  name: aistore-sample
spec:
  targetSpec:
    mounts:
      - path: "/ais1"
        size: 10Gi
        label: "disk1"
      - path: "/ais2"
        size: 10Gi
        label: "disk1"
...
```

The above spec will tell AIS to allow both mounts to share a single disk as long as the `label` is the same. If the `label` does not exist as an actual disk, the target pod will accept it and run in diskless mode without disk statistics. 

### Deploying cluster with distributed tracing enabled

AIS Operator supports deploying AIStore with distributed tracing enabled. To get started, below instructions demonstrate how to enable distributed tracing and export traces to [Lightstep](https://docs.lightstep.com/).

#### Prerequisites
- **Create a Lightstep Freemium Account**  
  Sign up for a Lightstep account if you haven't already: [Lightstep Sign-Up](https://info.servicenow.com/developersignup.html).

- **Obtain an Access Token**
  Follow the instructions to generate an access token: [Lightstep Access Token Guide](https://docs.lightstep.com/docs/create-and-manage-access-tokens).


```console
kubectl create ns ais
kubectl create secret generic -n ais lightstep-token --from-literal=token=<YOUR-LIGHTSTEP-TOKEN>
kubectl apply -f config/samples/ais_v1beta1_aistore_tracing.yaml
```

After a successful deployment, traces will be available in the Lightstep dashboard.

While Lightstep is used in the example for simplicity, AIStore supports exporting traces to any OpenTelemetry (OTEL)-compatible tracing solution.

Refer to the [AIStore distributed-tracing](https://github.com/NVIDIA/aistore/blob/main/docs/distributed-tracing.md) doc for more details.

### Locally testing multi-node AIS cluster

By default, AIS operator restricts having more than one AIS target per K8s node.
In other words, if AIS custom resource spec has a `size` greater than the number of K8s nodes, additional target pods will remain pending until we add a new K8s node.

However, this constraint can be relaxed for local testing using the `disablePodAntiAffinity` property as follows:

```yaml
# config/samples/ais_v1beta1_aistore.yaml
apiVersion: ais.nvidia.com/v1beta1
kind: AIStore
metadata:
  name: aistore-sample
spec:
  size: 4 # > number of K8s nodes
  disablePodAntiAffinity: true
...
```

### Configure Cloud Providers 

AIS operator supports configuring cloud providers for buckets.
To enable the config for these providers, you need to create a secret with the corresponding credential file.

#### Helm
Helm deployments include a [chart](../helm/ais/charts/cloud-secrets/Chart.yaml) for generating these secrets based on local config and credentials. 
See the [Helm AIS README](../helm/ais/README.md#cloud-credentials) for instructions.

#### Ansible
For ansible deployments, see the [ais_aws_config](../playbooks/cloud/ais_aws_config.yml) and [ais_gcp_config](../playbooks/cloud/ais_gcp_config.yml) playbooks and the associated [README](../playbooks/cloud/README.md).

#### Manual
You can also create the secrets manually:

```bash
kubectl create secret -n ais-operator-system generic aws-creds \
  --from-file=config=$HOME/.aws/config \
  --from-file=credentials=$HOME/.aws/credentials

kubectl create secret -n ais-operator-system generic gcp-creds \
  --from-file=gcp.json=<path-to-gcp-credential-file>.json
```

Once the secrets are created, update the AIS config yaml to reference the secrets:

```yaml
# config/samples/ais_v1beta1_aistore.yaml
apiVersion: ais.nvidia.com/v1beta1
kind: AIStore
metadata:
  name: aistore-sample
spec:
  backend:
    gcp:
      secretName: "gcp-creds" # corresponding secret name just created for GCP credential
    aws:
      secretName: "aws-creds" # corresponding secret name just created for AWS credential
...
```

For **GCP** configs, the environment variable for the location may be provided through the `targetSpec.Env` section.
By default, this will be `/var/gcp/gcp.json`
As of writing, the operator will always mount the provided secret to `/var/gcp`, so for a secret with `data.gcp.json` the resulting file location in the pod will be `var/gcp/gcp.json`. 
This is the default value for the `GOOGLE_APPLICATION_CREDENTIALS` environment variable in the container. 

### AIS HTTPS Deployment

Refer to the [TLS guide](../docs/tls.md#ais-cluster) for enabling cluster HTTPS and the certificate-supply modes (secret mount, operator-managed, or CSI driver).

Two operator-specific details apply. When `spec.tls` is set, the operator mounts certificates at `/var/certs/{tls.crt,tls.key,ca.crt}` and writes those paths into the AIS config automatically. The admission webhook rejects any spec that also sets `server_crt`, `server_key`, or `client_ca_tls` under `configToUpdate.net.http`.

## Development

AIS Operator leverages [operator-sdk](https://github.com/operator-framework/operator-sdk), which provides high-level APIs, scaffolding, and code generation utilities.

The [operator/api/](./api) directory contains Custom Resource Definitions (CRDs) used by the operator.
Any modifications to these type definitions requires updating of the auto-generated code (e.g. [operator/api/aistore/v1beta1/zz_generated.deepcopy.go](./api/aistore/v1beta1/zz_generated.deepcopy.go)) and the YAML manifests used for deploying operator-related K8s resources to the cluster.
We use the following commands to achieve this:

```console
# Update the auto-generated code
make generate

# Update the YAML base manifests in `config/base`
make manifests

# Apply kustomize to the base manifests to generate an installer manifest
VERSION=2.19.0 make build-installer

# Apply kustomize, then helmify, then our custom templating
# This updates the helm chart in operator/helm
VERSION=2.19.0 make build-installer-helm
```

For building and pushing the operator container images, use the following commands.
Currently, `docker` and `podman` are explicitly supported.
To use a different tool, we expect it to be aliased to one of these commands and compatible with their arguments.

```console
# Define a release version; IMG defaults to docker.io/aistorage/ais-operator:v$VERSION
export VERSION=2.19.0

# To use a different image, set IMG explicitly
export IMG=<REPOSITORY>/<IMAGE_TAG>

# Build and push the image:
# For the current platform, with docker
make docker-build docker-push

# For the current platform, with podman
make podman-build podman-push

# For $TARGET_PLATFORMS (default linux/amd64, linux/arm64), with docker buildx
make docker-buildx-push

# For $TARGET_PLATFORMS (default linux/amd64, linux/arm64), with podman
make podman-build-multiarch podman-push
```

## Testing

For comprehensive testing documentation including unit tests, E2E tests, cluster setup, and test configuration options, see [tests/README.md](tests/README.md).
