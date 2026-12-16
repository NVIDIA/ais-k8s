# Replacing a Node

This document covers moving an AIStore proxy and target off a Kubernetes node onto a replacement.

Helm does not drive this, as it only manages the AIStore custom resource.
Rather, Kubernetes manages [assigning Pods to Nodes](https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/) based on labels, affinity, and requested resources.
AIStore deploys both proxies and targets as [StatefulSets](https://kubernetes.io/docs/concepts/workloads/controllers/statefulset/).
Migrating a pod with a given ordinal in a StatefulSet requires a sequence of label and resource changes, including PersistentVolume re-provisioning as outlined below.
Note that proxy and target ordinals are independent, so one node commonly hosts a mix of ordinals: e.g. `ais-proxy-1` alongside `ais-target-0`.

## PersistentVolumes Per Role

See [Node State Storage](./state_storage.md) for information on how state volumes are determined from the `stateStorage` spec.

In addition to any state volume, every target contains a [PersistentVolumeClaim](https://kubernetes.io/docs/concepts/storage/persistent-volumes/#lifecycle-of-a-volume-and-claim) for each data mount path (besides any that use `useHostPath`).

### stateStorage.pvc

Only `stateStorage.pvc` mode creates a PersistentVolumeClaim with a [StorageClass](https://kubernetes.io/docs/concepts/storage/storage-classes/) that dynamically provisions a [PersistentVolume](https://kubernetes.io/docs/concepts/storage/persistent-volumes/).
Other `stateStorage` modes do not create any PersistentVolumeClaim for state.
If using `stateStorage.pvc`, each proxy and target has one state PersistentVolumeClaim.

### Other `stateStorage` Modes

Under `hostPath` or `emptyDir` nothing pins a proxy to a node.
To move a proxy, only these steps apply:

1. [Update node selection](#2-update-node-selection) so the old node no longer schedules it.
2. [Delete the proxy pod](#3-delete-pods).
3. [Restore node selection](#6-restore-node-selection) so the new node schedules it.

The remaining steps concern the target alone.

## Procedure

Replacing `<old-node>` with `<new-node>`, for a proxy at ordinal `<m>` and a target at ordinal `<n>` in namespace `<namespace>`.

### 1. Drain the Target

Find the target's AIS daemon ID (different from the Kubernetes node name):

```console
ais show cluster target
```

If the target is not listed, it already left the cluster, so skip the rest of this step.

Put that target in maintenance:

```console
ais cluster add-remove-nodes start-maintenance <node-id>
```

The command starts a [rebalance](https://github.com/NVIDIA/aistore/blob/main/docs/rebalance.md) that moves the target's data onto the remaining targets and prints its ID, such as `g47`.
Replace `REB_ID` with that ID and rerun the command until the rebalance reports that it finished without errors:

```console
ais show rebalance REB_ID --all
```

If the target was already in maintenance, the command prints no ID.
Run `ais show rebalance` instead, and confirm that the latest rebalance finished without errors.

> **Warning:** Steps 4 and 5 delete the target's Persistent Volumes and Persistent Volume Claims.
> Objects that exist only on those volumes are lost from the AIS cluster if the rebalance did not finish, or if the node failed before the rebalance could move them.
> Depending on the PV's [persistentVolumeReclaimPolicy](https://kubernetes.io/docs/concepts/storage/persistent-volumes/#reclaiming), the data on disk may or may not survive.

See [Node lifecycle](https://github.com/NVIDIA/aistore/blob/main/docs/lifecycle_node.md#putting-a-node-in-maintenance) for maintenance, shutdown, and decommission in AIS.
See [Checking Removal Status](https://github.com/NVIDIA/aistore/blob/main/docs/lifecycle_node.md#checking-removal-status) for the rebalance checks.

### 2. Update Node Selection

The [ais-cluster](../helm/ais/charts/ais-cluster) Helm chart's default `nodeSelector` for each AIS StatefulSet uses labels for scheduling.
Every supported PV provisioning method uses them to find target nodes.
Removing them removes the node from scheduling consideration for both proxies and targets.

The following script will remove the default node labels applied by the Helm chart:

```console
helm/ais/scripts/label-nodes.sh --remove <cluster> <old-node>
```

If the AIStore spec defines a different `nodeSelector`, then the outgoing node must otherwise be updated to no longer allow AIStore pod scheduling.

### 3. Delete Pods

```console
kubectl delete pod -n <namespace> ais-proxy-<m> ais-target-<n>
```

If `ais-proxy-<m>` is the primary proxy, AIS [elects a new primary](https://github.com/NVIDIA/aistore/blob/main/docs/ha.md#election) automatically.
To avoid election, manually [set a new primary](https://github.com/NVIDIA/aistore/blob/main/docs/cli/cluster.md) before deleting a primary proxy.

The StatefulSet recreates each pod under the same ordinal, so it picks up the same `volumeClaimTemplates` PVCs.
Those are still bound to PersistentVolumes on the old node, each carrying a `nodeAffinity` for it, so a pod holding one comes back `Pending`.
The scheduler records why as a `FailedScheduling` event, shown under `Events` in `kubectl describe pod`:

```text
0/3 nodes are available: 1 node(s) didn't match PersistentVolume's node affinity,
1 node(s) were unschedulable.
```

### 4. Delete the PVCs

A bound PVC's spec is immutable, so it cannot be changed to use a volume elsewhere.
Deleting it lets the StatefulSet create a new one, which binds on the replacement node.

Read the claim names off the pod spec so the state PVC is not missed:

```console
kubectl get pod ais-target-<n> -n <namespace> \
  -o jsonpath='{.spec.volumes[*].persistentVolumeClaim.claimName}' \
  | xargs -r -n1 kubectl delete pvc -n <namespace>
```

If using [stateStorage.pvc](./state_storage.md), repeat for `ais-proxy-<m>`.

### 5. Delete the Old Node's Data PVs

A PersistentVolume outlives its claim according to its `persistentVolumeReclaimPolicy`.
Under `Delete` it goes away with the claim and this step does not apply.
Both PV charts use `Retain`, which leaves the PV `Released` with the deleted claim still recorded, and a `Released` PV will not accept a new claim.

How they are deleted depends on where they came from:

- [create-target-pv](../helm/ais/charts/create-target-pv/README.md) templates its PVs, so a node that is no longer discovered drops out of the rendered release and its PVs are deleted on the next sync.
- [create-target-pv-job](../helm/ais/charts/create-target-pv-job/README.md) creates its PVs from a Job, outside Helm's ownership. They must be deleted directly, which is also what frees the node's target index.
- [local-static-provisioner](https://github.com/kubernetes-sigs/sig-storage-local-static-provisioner) creates its PVs from the disks it discovers on each node, and since a retired node no longer runs the provisioner DaemonSet, its `Released` PVs are not recreated and are deleted directly with `kubectl delete pv`.
- PVs provisioned outside these charts are deleted directly with `kubectl delete pv`.

### 6. Restore Node Selection

If using the standard labels, use the script to enable scheduling the replacement node:

```console
helm/ais/scripts/label-nodes.sh <cluster> <new-node>
```

Label before recreating PVs, since target nodes are discovered at runtime.

As in step #2, if using a different method or set of labels for node selection, update the new node appropriately to enable scheduling. 

### 7. Recreate the PVs

If using `local-static-provisioner`, skip this manual PV creation step.
The provisioner's DaemonSet schedules onto the replacement node once the node joins the cluster, discovers the data disks mounted under its discovery directory, and creates one PV per disk.

Provision volumes for the replacement node the same way the existing ones were created.
If neither Helm chart manages them, apply the PV manifests the cluster was built with.

Both of our [provided PV Helm charts](../helm/ais/charts) name PVs `<node>-pv-<mount-path>` and provision for every labeled target node.

`create-target-pv` runs as the `ais-create-target-pv` release, which the [Helmfile](../helm/ais/helmfile.yaml) gates on `createTargetPV.enabled`.
Set it for your environment before syncing:

```console
cd helm/ais && helmfile sync --environment <your-env> --selector name=ais-create-target-pv
```

`create-target-pv-job` is a legacy chart with no Helmfile release and may be managed directly with `helm`.

> Note: The `create-target-pv` chart fails on PVs that `create-target-pv-job` created, because Helm does not adopt PVs it did not create.
> Use the same chart for the whole cluster.

### 8. Clean Up Old Target

If step 1 did not find the target in the cluster, skip this step.

The replacement target joins the cluster when its pod starts.
If [global rebalance is enabled](https://github.com/NVIDIA/aistore/blob/main/docs/rebalance.md#show-current-rebalance-configuration), the join starts a rebalance that moves data onto it.
It only keeps the old AIS daemon ID if [stable node IDs](../operator/README.md#stable-node-ids) are enabled.
Without those, the target joins under a [new ID](https://github.com/NVIDIA/aistore/blob/main/docs/lifecycle_node.md#node-id-sources).

When the old pod stops in step 3, the target normally removes itself from the cluster, which also clears its maintenance state.
The removal can fail or never start, for example if the node died.
The old entry then stays in the cluster in `maintenance`.

Look for the old target's ID in the cluster:

```console
ais show cluster target
```

If the old ID is not listed, the self-removal finished and nothing else is needed.

If the old ID is listed and is the new target's ID, take it out of maintenance once any running rebalance finishes:

```console
ais cluster add-remove-nodes stop-maintenance <node-id>
```

If the old ID is listed and the new target has a different ID, remove the orphaned entry.
AIS rejects the removal while a rebalance runs, so wait for it to finish first:

```console
ais cluster add-remove-nodes decommission <node-id>
```

### 9. Verify

```console
kubectl get pods -n <namespace> -o wide
kubectl get pvc -n <namespace>
ais show cluster
```

Both pods should be `Running` on the replacement node with their PVCs `Bound`.
The target should not show `maintenance`.
