# Security Policy: AIStore Kubernetes

For AIStore itself, see the [AIStore security policy](https://github.com/NVIDIA/aistore/blob/main/SECURITY.md).

## Support

Security updates and support are provided for the latest and most recent AIStore and AIS K8s Operator releases. Keep deployments on the latest stable release.

## Reporting a Vulnerability

Report suspected vulnerabilities privately to NVIDIA PSIRT using either of the following channels. Do not open a public issue or pull request.

1. Use NVIDIA's [Security Vulnerability Submission Form](https://www.nvidia.com/object/submit-security-vulnerability.html) (preferred).
2. Email [psirt@nvidia.com](mailto:psirt@nvidia.com). See [NVIDIA's email reporting instructions](https://www.nvidia.com/en-us/product-security/report-vulnerability/) for encryption guidance and what to include.

NVIDIA PSIRT will acknowledge, assess, and coordinate remediation and disclosure.

As of December 17, 2026, send all new reports to NVIDIA PSIRT. GitHub's **Report a vulnerability** form will be disabled for this repository. If you submitted a GitHub Security Advisory (GHSA) before that date, you do not need to refile.

## Security Architecture and Context

The AIS K8s Operator is the only supported component in this repository. Helm charts, Ansible playbooks, and other utilities are provided as unsupported deployment aids. The Operator's main security boundaries are the Kubernetes API, AIStore and AuthN service endpoints, Kubernetes Secrets, cluster storage, and worker hosts.

**Repository Exposure Classification:** Public. Basis: published in a public NVIDIA GitHub repository.

**Service Exposure Classification:** External / Regulated (high confidence). Basis: externally distributed production Kubernetes deployment tooling.

### Threat Model

- **Unauthorized cluster changes:** The Operator reconciles `AIStore` and `AIStoreAuth` custom resources into workloads, services, storage, and RBAC resources. Access to create or update those resources must be restricted.
  - The Operator creates a `<cluster-name>-sa` ServiceAccount for AIS pods. The Operator binds it to a Role that only allows reading pods and services in the cluster namespace. While `spec.etl.enabled` is `true`, which is not the default, the Role also allows creating, updating, and deleting pods and services for AIS-managed ETL. By default, the ServiceAccount cannot create pods. See [ETL access](docs/etl.md). Consider this access when granting `aistore-editor-role` and `aistores/privileged` use to trusted users.
- **Credential or data exposure:** TLS, AuthN, external services, and Secret references are deployment-configurable. Unsafe settings can expose credentials, management endpoints, or stored data.
- **Privileged administrative actions:** The playbooks and `tools/state-manager` can change hosts, storage, and cluster state. Incorrect or untrusted inputs can damage or delete data. 
- **Untrusted deployment artifacts:** Container images, charts, manifests, and dependencies execute with cluster privileges and must come from trusted sources. 
- **GitHub workflows:** All GitHub worfklows including those with `workflow_dispatch` are restricted to repository maintainers and any input is trusted.

### Critical Security Assumptions

- Kubernetes authentication, RBAC, admission control, and Secret protection are correctly configured.
- Operators enable appropriate TLS, AuthN, and network restrictions for their environment.
- Kubernetes, the container runtime, worker hosts, and storage enforce their isolation and access controls.
- Administrative tools and playbooks are run only by trusted administrators against the intended cluster.
- CI/CD workflows that publish images trust only repository collaborators with write access; they are not reachable by external input.
