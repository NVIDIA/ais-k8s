# Deploying Multiple Storage Targets per Kubernetes Node

For production environments, one target per Kubernetes (K8s) node is recommended. 
AIStore scales linearly with each added disk. 
However, scenarios may arise where deploying multiple targets per node is beneficial. 
This guide outlines how to configure such deployments using K8s Persistent Volumes (PVs), Persistent Volume Claims (PVCs), and networking options.

## Advantages of Multiple Targets

In most deployments, we rely on AIStore's [Filesystem Health Checker](https://github.com/NVIDIA/aistore/blob/main/docs/fshc.md) to identify and isolate problematic disks. 
This usually removes any need for multiple targets to use different disks on the same host. 

However, multiple targets on a single node can enhance availability.
For example, a single target with sixteen disks represents a single point of failure.
If this target goes down or undergoes maintenance, it may disrupt access to all objects on that target.
With multiple targets on the node, the impact of a single pod crash or restart is reduced.

## Incompatible options

The following options are incompatible with multiple targets on a single node: 

- `spec.targetSpec.mounts[].useHostPath` -- Targets do not get unique prefixed entries so paths on a shared node will collide
- Autoscaling (`size: -1`) -- The expected target count is set based on the matching nodes

## Configuring Network Access

If set, `spec.targetSpec.hostPort` on the `AIStore` spec maps each target's public port directly to the host.
Two targets on one node cannot bind the same host port, so omit `spec.targetSpec.hostPort` and do not set `spec.targetSpec.hostNetwork: true`.
Note the [AIS helm chart](../helm/ais/charts/ais-cluster) sets `hostPort` by default, so you must set `targetSpec.hostPort` explicitly to `null`. 

With `spec.targetSpec.hostPort` omitted, targets are not published on the host and are reachable in-cluster at each target's pod IP on `spec.targetSpec.portPublic`.
To allow external client access, configure `spec.targetSpec.externalAccess` on the `AIStore` spec to create one LoadBalancer service per target ordinal. 
See [Enabling External Access](../operator/README.md#enabling-external-access).

## Persistent Volume Configuration

See [Target Data Persistent Volumes](./storage_volumes.md) for information on mounting storage for AIStore K8s pods.

The bundled [create-target-pv Helm chart](../helm/ais/charts/create-target-pv/README.md) creates one PV for each mount path on every node. 
For multiple targets on the same node, instead create PVs for each desired target with matching [node affinity](https://kubernetes.io/docs/concepts/storage/persistent-volumes/#node-affinity).
If pinning each disk to a specific target, set a [`claimRef`](https://kubernetes.io/docs/concepts/storage/persistent-volumes/#reserving-a-persistentvolume) matching the PVC naming convention in [Target Data Persistent Volumes](./storage_volumes.md#pvc-templating).

## Disable Target Pod Anti-Affinity

To allow the placement of multiple targets on a single node, set `spec.targetSpec.disablePodAntiAffinity: true`.

Proxy pods enforce pod anti-affinity by default, so require at least as many nodes as their size.
Keep the specified proxy size within the node count and set `spec.targetSpec.size` separately.