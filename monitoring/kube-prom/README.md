# Kube-prometheus-stack
- [Prometheus stack](https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack)
- Includes
   - [Prometheus](https://prometheus.io/) and the [Prometheus Operator](https://github.com/prometheus-operator/prometheus-operator)
   - [AlertManager](https://prometheus.io/docs/alerting/latest/alertmanager/)
   - [Grafana](https://grafana.com/)
   - [Node Exporter](https://github.com/prometheus/node_exporter)

### General Config

All the provided values are applied to the kube-prometheus-stack chart ([default values here](https://github.com/prometheus-community/helm-charts/blob/main/charts/kube-prometheus-stack/values.yaml)). 

The values for each environment are provided separately in the [environments](./environments/) directory as `values.yaml.gotmpl`. 
These are loaded first so that they can be reused by the generic value overrides for each component, found in [./values](./values/).

### Alerting

[AlertManager](https://prometheus.io/docs/alerting/latest/alertmanager/) supports various receivers, and you can configure them as needed.
We include an example slack alert config in the [alertmanager values file](./values/alertmanager.yaml.gotmpl).
Refer to the [Prometheus Alerting Configuration](https://prometheus.io/docs/alerting/latest/configuration/#general-receiver-related-settings) for details on each receiver's config.

The alert rules live in a separate local Helm chart at [./alert-rules](./alert-rules/), released independently of `kube-prometheus-stack`. 
The chart renders `PrometheusRule` resources and exposes environment-specific config via [./alert-rules/values.yaml](./alert-rules/values.yaml). 
Set `disk.type` to `nvme` (queue-depth/latency node_exporter alerts) or `hdd` (`ais_target_disk_util` saturation). 
Use `disk.regex` to scope device matchers (e.g. `nvme.*` for NVMe clusters).
The `release: prometheus` label on the rendered `PrometheusRule` marks it for loading by the `kube-prometheus-stack` deployment.

The [scripts/convert.py](./scripts/convert.py) helper renders the chart via `helm template` and emits per-alert YAML files for the downstream Grafana provisioning pipeline. 
Pass `--values <file>` to override the defaults for a particular environment.

# Usage

Export `GRAFANA_PASSWORD`, `ALERTMANAGER_SLACK_WEBHOOK`, and
`ALERTMANAGER_SLACK_CHANNEL` for the deployment before running Helmfile.

Render the production manifests:

```sh
helmfile -e prod template
```

Apply the production manifests to the selected Kubernetes context:

```sh
helmfile -e prod sync
```
