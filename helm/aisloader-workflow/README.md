# AIS Loader Workflows

Helm charts for running [aisloader](https://github.com/NVIDIA/aistore/blob/main/docs/aisloader.md) benchmarks as [Argo Workflows](https://argoproj.github.io/workflows/).

This Helmfile manages two releases in the `argo` namespace:

| Release                        | Description                        |
|--------------------------------|------------------------------------|
| `argo-workflows`               | Argo Workflows controller          |
| `aisloader-workflow-templates` | `aisloader-bench` WorkflowTemplate |

Settings for a benchmark live in three places:

- [Helm values](charts/workflow-templates/values.yaml) describe the environment, such as the AIS endpoint, TLS, and AuthN. Set them once at install.
- The `config` parameter holds the aisloader config for each submission.
- The other workflow parameters decide which steps run. Set them for each submit.

## Usage

### Install

1. Install Argo Workflows and the `aisloader-bench` WorkflowTemplate. This also creates the `argo` namespace.

    ```bash
    $ helmfile sync
    ```

2. If the AIS cluster serves HTTPS and additional CA trust must be configured, add the AIS CA to the `argo` namespace as the ConfigMap named by `tls.caConfigMap`.

3. If the AIS cluster has authentication enabled, create the AuthN Secret the workflow can use to log in:

    ```bash
    $ kubectl -n argo create secret generic aisloader-authn-creds \
        --type=kubernetes.io/basic-auth \
        --from-literal=username=<user> --from-literal=password=<password>
    ```

### TLS and AuthN

The TLS and AuthN values must match how the AIS cluster is deployed, with or without [HTTPS](../../docs/tls.md) and [authentication](../../docs/authentication.md).

When the AIS cluster serves HTTPS, the workflow pods verify it with the `ca.crt` key of the `aistore.nvidia.com` ConfigMap in the workflow namespace.
The pods use the same CA to verify AuthN.
Set `tls.caConfigMap` and `tls.bundleFile` to use a different ConfigMap and key.
Set `tls.enabled` to `false` when the cluster serves HTTP.
Leave `tls.caConfigMap` empty when the cluster uses a publicly trusted certificate.

When `authn.enabled` is `true` (default), each workflow pod logs in to [AuthN](../../docs/authn.md) before it runs.
The pods log in as the user in the Secret named by `authn.secretName`.
That user needs access to every bucket the workflow uses, such as the benchmark bucket, the bucket the list is written to, and the stats bucket.

### Submit

Run `aisloader-bench` and write the names of the objects in `ais://get-test` to `ais://lists/run-1.txt`:

```bash
$ printf 'bucket: ais://get-test\ncleanup: false' > conf.yaml
$ argo -n argo submit --from workflowtemplate/aisloader-bench \
    -p config="$(cat conf.yaml)" -p listOut=ais://lists/run-1.txt -p statsPrefix=ais://stats --wait
```

For example, to split one read epoch across three loaders, save this config.

```bash
$ cat > conf.yaml <<'EOF'
bucket: ais://get-test
loadernum: 3
filelist-obj: ais://lists/run-1.txt
split-reads: true
epochs: 1
duration: 0
cleanup: false
EOF
```

This command runs the benchmark and saves each loader's stats in the existing `ais://stats` bucket.

```bash
$ argo -n argo submit --from workflowtemplate/aisloader-bench \
    -p config="$(cat conf.yaml)" -p statsPrefix=ais://stats --wait
```

Do not use `argo retry` for a failed benchmark.
If the workflow created the bucket with `cleanup: true`, `on-exit` destroys it when the run fails.
Retrying skips `ensure-bucket` and retains the saved cleanup bucket name, so retried steps can run against a deleted bucket or delete a new bucket created with that name after cleanup.

Resubmit the workflow instead to start a fresh run that checks whether the bucket exists and recreates it if needed:

```bash
$ argo -n argo resubmit <workflow-name>
```

[`samples/`](samples) has configs for a cold-GET run (submitted with `-p listOut=ais://lists/bench.txt -p evict=true`) followed by a warm-GET run on the same bucket.

## Parameters

| Parameter     | Default  | Description                                                                   |
|---------------|----------|-------------------------------------------------------------------------------|
| `config`      | required | aisloader config file contents, passed to aisloader with `-config`.           |
| `listOut`     | `""`     | Object URI to write the object list to. Runs the [list step](#list) when set. |
| `evict`       | `false`  | Set to `true` to [evict cached objects](#evict) before the benchmark.         |
| `statsPrefix` | required | Destination for aisloader to write JSON [stats](#run).                        |

## Steps

On each submission, `aisloader-bench` runs `aisloader -dry-run` to validate the parameters in `config`.
The `require-bucket` step requires `config` to specify a named bucket.

The `ensure-bucket` step creates the bucket if it doesn't exist in the local or remote AIS cluster.
Cloud buckets must already exist.

If the workflow creates the bucket and `cleanup: true` is set, the loaders will not perform cleanup.
The workflow will destroy the bucket on exit even if a later step fails.
Otherwise, each loader uses `cleanup` from the config.
Store `listOut` and the stats objects in another bucket so bucket destruction does not delete them.

### List

The list step runs aisloader with `-list-out` and writes the object names to `listOut`.
In the [run step](#run), each loader reads the list from `listOut`.
The `listOut` bucket must already exist, and the list step overwrites an existing `listOut` object.

The listing options in `config` decide which objects are in the list.
See [Writing an object-name list](https://github.com/NVIDIA/aistore/blob/main/docs/aisloader.md#writing-an-object-name-list) for which options apply.
When `listOut` is set, `config` cannot set `filelist` or `filelist-obj`.
To reuse a saved list, omit `listOut` and set `filelist-obj` in `config`.
This requires [eviction](#evict) to be disabled.
For PUT-only workloads (`pctput: 100`), leave `listOut` unset to avoid listing objects the loaders never read.

### Evict

For cold GETs, pass `-p evict=true` to evict cached objects from the remote bucket named in `config`.
When `listOut` is set, the list step runs first so `arch.list` can read cached shards before eviction.
To evict a subset of objects, set `subdir` to a plain object-name prefix.
The workflow passes the resolved prefix to [`ais evict --prefix`](https://github.com/NVIDIA/aistore/blob/main/docs/cli/evicting_buckets_andor_data.md#example-evict-by-prefix).
An empty `subdir` evicts the whole bucket and preserves its properties.
The workflow rejects `evict=true` when `config` sets `filelist-obj`.
Eviction fails for a local AIS bucket.

With `arch.list` enabled, resubmitting with the same `listOut` can overwrite the original list with a partial or empty list if shards remain evicted.
To rebuild the list, prefetch the intended shards with `ais prefetch` and `--wait`, then resubmit with the same `listOut`.
For example, `ais prefetch s3://training-data --prefix shards/ --wait` caches all shards under `shards/` before resubmission.

### Run

Argo starts one pod per loader in the validated config and assigns IDs starting at zero.
Set `loadernum: 1` in the config to run a single loader; a zero or omitted `loadernum` skips the run step.
Set `statsPrefix` to a prefix in an existing local AIS bucket without a trailing slash.
Each loader writes to `<statsPrefix>/<workflow-name>/stats-<loaderid>.json`.
For example, with `statsPrefix=ais://stats/mixed`, loader 0 in workflow `aisloader-bench-x7k9p` writes to `ais://stats/mixed/aisloader-bench-x7k9p/stats-0.json`.
By default, `benchmark.affinity` schedules at most one loader per node.
Set `loadernum` to no more than the number of schedulable nodes so all loaders run concurrently; extra loaders will skew the results.

Argo sets `-stats-output-obj` for each loader, overriding `stats-output-obj` in the aisloader config.
To partition GETs, set `split-reads: true` in the config.
If one of the loaders fails, the workflow fails.

### Aggregate stats

Once all loaders upload their stats, `download-stats` downloads the files with [`ais get --prefix`](https://github.com/NVIDIA/aistore/blob/main/docs/cli/object.md#get-multiple-objects).
The download selects only `stats-` objects under the current workflow name, so submissions can reuse the same `statsPrefix`.
The [`consolidate_results.py`](https://github.com/NVIDIA/aistore/blob/main/bench/tools/aisloader-composer/consolidate_results.py) script uses the final cumulative record from each loader.
The `aggregate-stats` pod logs one section per operation with requests or errors.
