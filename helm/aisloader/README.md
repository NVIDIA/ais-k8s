# AIS Loader

This Helmfile runs distributed [AISLoader](https://github.com/NVIDIA/aistore/blob/main/docs/aisloader.md) benchmarks on Kubernetes with [Argo Workflows](https://argoproj.github.io/workflows/).
You submit one AISLoader config, the workflow runs it on several loader pods, and then it combines their stats into one report.

It installs two releases in the `argo` namespace:

| Release               | Description                        |
|-----------------------|------------------------------------|
| `argo-workflows`      | Argo Workflows controller          |
| `aisloader-templates` | `aisloader-bench` WorkflowTemplate |

The commands below use [Helmfile](https://helmfile.readthedocs.io/), the [Argo CLI](https://argo-workflows.readthedocs.io/en/latest/walk-through/argo-cli/), and the [AIS CLI](https://github.com/NVIDIA/aistore/blob/main/docs/cli.md).

## Install

1. Install Argo Workflows and the `aisloader-bench` WorkflowTemplate. This also creates the `argo` namespace.

    ```bash
    $ helmfile sync -e default
    ```

2. If the AIS certificate is not publicly trusted, add its CA to the `argo` namespace as the ConfigMap named by `tls.caConfigMap`.

3. If the AIS cluster has AuthN enabled, create the Secret named by `authn.secretName` with the credentials of an AuthN user:

    ```bash
    $ kubectl -n argo create secret generic aisloader-authn-creds \
        --type=kubernetes.io/basic-auth \
        --from-literal=username=<user> --from-literal=password=<password>
    ```

### Values

The [Helm values](charts/workflow-templates/values.yaml) tell the workflow how to reach AIS.
The defaults expect an AIS cluster in the `ais` namespace with [HTTPS](../../docs/tls.md) and [AuthN](../../docs/authn.md) enabled, so set the values in a Helmfile environment when your cluster differs.

For HTTPS, the workflow pods trust the `ca.crt` key of the `aistore.nvidia.com` ConfigMap in the workflow namespace.
To use a different ConfigMap and key, set `tls.caConfigMap` and `tls.bundleFile`.
Leave `tls.caConfigMap` empty when the certificate is publicly trusted.
For a cluster that serves HTTP, set `tls.enabled` to `false` and use `http://` in `ais.endpoint` and `authn.serviceURL`.

With AuthN, each workflow pod logs in as the user in the `authn.secretName` Secret.
That user needs access to every bucket the workflow uses: the benchmark bucket, the `listOut` bucket, and the stats bucket.

## Run a Benchmark

A submission takes an AISLoader config in the `config` parameter, plus the [workflow parameters](#parameters).
The example below fills a bucket with PUTs and then reads each object once with GETs.

First, create the buckets that hold the object list and the stats:

```bash
$ ais create ais://lists ais://stats
```

This config has three loaders write 1 MiB objects to `ais://bench` for 30 seconds:

```bash
$ cat > put.yaml <<'EOF'
bucket: ais://bench
loadernum: 3
pctput: 100
duration: 30s
minsize: 1MB
maxsize: 1MB
cleanup: false
EOF
```

This command runs the PUT benchmark and creates `ais://bench` if it does not exist:

```bash
$ argo -n argo submit --from workflowtemplate/aisloader-bench \
    -p config="$(cat put.yaml)" -p statsPrefix=ais://stats --wait
```

For the GET benchmark, this config splits one pass over the objects across the three loaders:

```bash
$ cat > get.yaml <<'EOF'
bucket: ais://bench
loadernum: 3
pctput: 0
split-reads: true
epochs: 1
duration: 0s
cleanup: false
EOF
```

With `listOut` set, this command first lists `ais://bench` into `ais://lists/bench.txt`, and the loaders then read from that list:

```bash
$ argo -n argo submit --from workflowtemplate/aisloader-bench \
    -p config="$(cat get.yaml)" -p listOut=ais://lists/bench.txt -p statsPrefix=ais://stats --wait
```

When the workflow finishes, the combined results are at the end of its logs:

```bash
$ argo -n argo logs @latest
```

> **Note:** To run a failed benchmark again, use `argo -n argo resubmit <workflow-name>`. An `argo retry` can run against a bucket that the failed run already destroyed, or destroy a new bucket with the same name.

## Parameters

| Parameter     | Default  | Description                                                              |
|---------------|----------|--------------------------------------------------------------------------|
| `config`      | required | AISLoader config file contents, passed with `-config`.                   |
| `listOut`     | `""`     | Object URI to write a shared [object list](#object-lists) to.            |
| `evict`       | `false`  | Set to `true` to [evict cached objects](#eviction) before the benchmark. |
| `statsPrefix` | required | Object URI prefix for the JSON [stats](#loaders) of each loader.         |

## Buckets

The `ensure-bucket` step creates the bucket in `config` if it does not exist.
If the workflow created the bucket and `config` sets `cleanup: true`, the workflow destroys it on exit, even after a failure.

> **Note:** Keep the object list and the stats in a different bucket, so that this cleanup does not delete them.

## Object Lists

Set `listOut` to list the benchmark bucket once and save the names, so that each loader reads the saved list instead of listing the bucket itself.
The listing options in `config` select the objects, as described in [writing an object-name list](https://github.com/NVIDIA/aistore/blob/main/docs/aisloader.md#writing-an-object-name-list).
The `listOut` bucket must already exist, and the `list` step overwrites an existing object at `listOut`.

> **Note:** To reuse a saved list, set `filelist-obj` in `config` and leave `listOut` unset. The workflow rejects the two together.

## Eviction

Set `-p evict=true` when the loaders must read from the remote backend instead of the AIS cache, such as for a cold GET benchmark.
Before the loaders start, the `evict` step evicts the remote bucket in `config`, or only the objects under `subdir` when `config` sets it.
An object is cold only on its first read, so set `epochs: 1`, `duration: 0s`, and `split-reads: true` to read each object exactly once.
With `arch.list`, a resubmission with the same `listOut` while the shards are evicted can write a partial or empty list, so prefetch the shards with `ais prefetch --wait` first.

## Loaders

The `run` step starts one pod per loader, and by default places at most one loader on each node (`benchmark.affinity`).

> **Note:** Loaders beyond the number of nodes wait for a free node and run late, which skews the results. To generate more load on each node, raise `numworkers` in `config` rather than adding loaders.

Each loader writes its stats to `<statsPrefix>/<workflow-name>/stats-<loaderid>.json`, and the `aggregate-stats` step then combines the files of that workflow into the report at the end of its logs.
Set `statsPrefix` to a prefix in an existing AIS bucket.
