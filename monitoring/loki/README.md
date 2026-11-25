# Loki
- [Main docs](https://grafana.com/docs/loki/latest/)
- [Chart source](https://github.com/grafana/loki/tree/main/production/helm/loki)
- [Additional values options](https://grafana.com/docs/loki/latest/setup/install/helm/reference/)

# Usage

Render the production manifests:

```sh
helmfile -e prod template
```

Apply the production manifests to the selected Kubernetes context:

```sh
helmfile -e prod sync
```
