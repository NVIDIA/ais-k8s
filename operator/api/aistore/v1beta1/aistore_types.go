/*
 * Copyright (c) 2021-2026, NVIDIA CORPORATION. All rights reserved.
 */

package v1beta1

import (
	"crypto/tls"
	"fmt"
	"strings"

	aisapc "github.com/NVIDIA/aistore/api/apc"
	"gopkg.in/inf.v0"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
)

type (
	// ClusterState represents the various states a cluster can be in during its
	// lifecycle, such as Created, Ready, or ShuttingDown.
	ClusterState string
	// ClusterConditionType is a valid value for Condition.Type
	ClusterConditionType string
	// ClusterConditionReason is a valid value for Condition.Reason
	ClusterConditionReason string
)

// Cluster state constants represent various stages in the cluster lifecycle.
const (
	// ClusterInitialized indicates the cluster is initialized but not yet provisioned.
	ClusterInitialized ClusterState = "Initialized"
	// ClusterCreated means the cluster is created with basic resources but not yet fully operational.
	ClusterCreated ClusterState = "Created"
	// ClusterReady indicates the cluster is fully operational and ready for workloads.
	ClusterReady ClusterState = "Ready"
	// ClusterInitializingLBService means the cluster is setting up the load-balancer service.
	ClusterInitializingLBService ClusterState = "InitializingLoadBalancerService"
	// ClusterPendingLBService indicates the cluster is waiting for the load-balancer to become operational.
	ClusterPendingLBService ClusterState = "PendingLoadBalancerService"
	// ClusterUpgrading signifies the cluster is undergoing an upgrade process.
	ClusterUpgrading ClusterState = "Upgrading"
	// ClusterShuttingDown means the cluster is in the process of shutting down.
	ClusterShuttingDown ClusterState = "ShuttingDown"
	// ClusterShutdown indicates the cluster is fully shut down and not operational.
	ClusterShutdown ClusterState = "Shutdown"
	// ClusterDecommissioning means the cluster is being dismantled and resources are being reclaimed.
	ClusterDecommissioning ClusterState = "Decommissioning"
	// ClusterCleanup indicates the cluster is cleaning up residual resources.
	ClusterCleanup ClusterState = "CleaningResources"
	// HostCleanup indicates jobs are running to clean up the hosts, e.g. hostpath state mounts.
	HostCleanup ClusterState = "HostCleanup"
	// ClusterFinalized indicates the cluster is fully decommissioned and cleaned up
	ClusterFinalized ClusterState = "Finalized"
)

// These are built-in cluster conditions.
// Applications can define custom conditions as needed.
const (
	// ConditionInitialized indicates the cluster has been initialized.
	ConditionInitialized ClusterConditionType = "Initialized"
	// ConditionCreated means the cluster has been successfully created.
	ConditionCreated ClusterConditionType = "Created"
	// ConditionReady indicates the cluster is fully operational and ready for use.
	ConditionReady ClusterConditionType = "Ready"
	// ConditionReadyRebalance indicates whether the cluster should allow rebalance as determined by spec or default config.
	ConditionReadyRebalance ClusterConditionType = "ReadyRebalance"
)

// These are reasons for a AIStore's transition to a condition.
const (
	ReasonUpgrading ClusterConditionReason = "Upgrading"
	ReasonScaling   ClusterConditionReason = "Scaling"
	ReasonShutdown  ClusterConditionReason = "Shutdown"
)

// Helper constants.
const (
	azureStorageAccount = "AZURE_STORAGE_ACCOUNT"
	azureStorageKey     = "AZURE_STORAGE_KEY"
	aisAzureURL         = "AIS_AZURE_URL"
)

// ExternalAccessSpec configures services for external client access.
// On proxies this creates one shared LoadBalancer; on targets one LoadBalancer per pod ordinal.
// +kubebuilder:validation:XValidation:rule="!(self.?dns.?externalDNSAnnotation.orValue(false) && 'external-dns.kubernetes.io/hostname' in self.?annotations.orValue({}))",message="annotations cannot set external-dns.kubernetes.io/hostname when dns.externalDNSAnnotation is true"
type ExternalAccessSpec struct {
	// Annotations are merged onto the created service(s)
	// (for example cloud provider or external-dns annotations).
	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`

	// LoadBalancer tunes the LoadBalancer services. Omit it to accept the defaults.
	// +optional
	LoadBalancer *LoadBalancerSpec `json:"loadBalancer,omitempty"`

	// DNS sets a public DNS name for each externally accessible target service. Supported on targets only.
	// +optional
	DNS *ExternalDNSSpec `json:"dns,omitempty"`
}

// ExternalDNSHostnameAnnotation is the Service annotation external-dns reads the DNS name from.
const ExternalDNSHostnameAnnotation = "external-dns.kubernetes.io/hostname"

// ExternalDNSSpec configures the public DNS names targets advertise to clients.
type ExternalDNSSpec struct {
	// Domain is the DNS domain under which each target is published as <pod-name>.<domain>.
	// +kubebuilder:validation:MinLength=1
	Domain string `json:"domain"`

	// ExternalDNSAnnotation adds the external-dns hostname annotation to each target's external Service.
	// +optional
	ExternalDNSAnnotation bool `json:"externalDNSAnnotation,omitempty"`
}

// LoadBalancerSpec configures external access through a LoadBalancer service.
type LoadBalancerSpec struct {
	// Port is the port the LoadBalancer service listens on. Defaults to the daemon's portPublic.
	// Supported on proxies only.
	// Proxies redirect requests to the target's public port, so the target load balancer port
	// must remain equal to the target's public port.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +optional
	Port *int32 `json:"port,omitempty"`
}

// PubNetDNSMode defines allowed values for publicNetDNSMode spec option
type PubNetDNSMode string

const (
	PubNetDNSModeIP   PubNetDNSMode = "IP"
	PubNetDNSModeNode PubNetDNSMode = "Node"
	PubNetDNSModePod  PubNetDNSMode = "Pod"
)

// NOTE: json tags are required. Any new fields you add must have json tags for the fields to be serialized.
// IMPORTANT: Run "make" to regenerate code after modifying this file

// AuthSpec configures access to the auth service for this AIS cluster
type AuthSpec struct {
	// ProfileRef references the AIStoreAuthProfile holding the auth provider
	// configuration the operator is allowed to authenticate against.
	// Operator resolves the token request information for the provider from the profile.
	// The submitting user must have "use" access to the referenced profile
	ProfileRef *AuthProfileRef `json:"profileRef"`
}

// AuthProfileRef references a cluster-scoped AIStoreAuthProfile
type AuthProfileRef struct {
	// Name of the AIStoreAuthProfile to use for fetching AIS tokens
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// AdminClientSpec defines the optional admin client
type AdminClientSpec struct {
	// Enabled controls whether the admin client deployment is created.
	// When AdminClient is specified without this field, it defaults to true.
	// Set false to disable the admin client while preserving other configuration.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// Image is the container image for the admin client
	// Defaults to "docker.io/aistorage/ais-util:latest"
	// +optional
	Image *string `json:"image,omitempty"`

	// ImagePullPolicy for the admin client container
	// +optional
	ImagePullPolicy *corev1.PullPolicy `json:"imagePullPolicy,omitempty"`

	// Resources for the admin client container
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`

	// Annotations to apply to the admin client
	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`

	// Labels to apply to the admin client in addition to the default labels
	// +optional
	Labels map[string]string `json:"labels,omitempty"`

	// NodeSelector for admin client scheduling
	// +optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`

	// Affinity scheduling rules for the admin client
	// +optional
	Affinity *corev1.Affinity `json:"affinity,omitempty"`

	// Tolerations for the admin client
	// +optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`

	// Env allows specifying additional environment variables for the admin client container
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// CAConfigMap specifies the ConfigMap containing the CA bundle for TLS trust
	// When specified, the ConfigMap is mounted and AIS_CLIENT_CA is set
	// +optional
	CAConfigMap *CAConfigMapRef `json:"caConfigMap,omitempty"`
}

type StateHostPathConfig struct {
	// Prefix is the path on each host used for AIStore state.
	// +kubebuilder:validation:MinLength=1
	Prefix string `json:"prefix"`
}

type StatePVCConfig struct {
	// StorageClass is used for dynamically provisioning AIStore state volumes.
	// +kubebuilder:validation:MinLength=1
	StorageClass string `json:"storageClass"`
}

// StateEmptyDirConfig configures an ephemeral emptyDir volume for AIStore state.
type StateEmptyDirConfig struct{}

// StateStorage configures AIStore state storage.
// Exactly one of HostPath, PVC, or EmptyDir must be set.
// +kubebuilder:validation:XValidation:rule="[has(self.hostPath), has(self.pvc), has(self.emptyDir)].filter(x, x).size() == 1",message="exactly one of hostPath, pvc, or emptyDir must be set"
type StateStorage struct {
	// Deprecated: use stateStorage.emptyDir.
	// HostPath stores AIStore state in directories on each host.
	// Setting it requires the `use` verb on `aistores/privileged`.
	// An existing AIStore can migrate from hostPath to emptyDir.
	// +optional
	HostPath *StateHostPathConfig `json:"hostPath,omitempty"`
	// PVC stores AIStore state in dynamically provisioned volumes.
	// +optional
	PVC *StatePVCConfig `json:"pvc,omitempty"`
	// EmptyDir stores AIStore state in an ephemeral emptyDir volume.
	// +optional
	EmptyDir *StateEmptyDirConfig `json:"emptyDir,omitempty"`
}

// CAConfigMapRef references a ConfigMap containing a CA certificate bundle
type CAConfigMapRef struct {
	// Name of the ConfigMap containing the CA bundle
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Key within the ConfigMap containing the CA certificate bundle in PEM format
	// Defaults to "trust-bundle.pem"
	// +optional
	Key *string `json:"key,omitempty"`
}

// TLSCertificateMode defines the certificate delivery mechanism
type TLSCertificateMode string

const (
	// TLSCertificateModeSecret uses a shared Secret mounted to all pods. SANs
	// include service DNS names and request redirect addresses based on publicNetDNSMode.
	TLSCertificateModeSecret TLSCertificateMode = "secret"
	// TLSCertificateModeCSI uses cert-manager CSI driver for per-pod certificates.
	// Node-derived SANs are not auto-included; use additionalDNSNames or hostnameMap.
	TLSCertificateModeCSI TLSCertificateMode = "csi"
)

// TLSSpec configures TLS certificate provisioning
// +kubebuilder:validation:XValidation:rule="[has(self.secretName), has(self.certificate)].filter(x, x).size() <= 1",message="specify only one: secretName or certificate"
// +kubebuilder:validation:XValidation:rule="!has(self.public) || has(self.secretName) || has(self.certificate)",message="public requires secretName or certificate"
type TLSSpec struct {
	// SecretName references an existing TLS secret
	// +optional
	SecretName *string `json:"secretName,omitempty"`

	// Certificate configures cert-manager certificate generation
	// +optional
	Certificate *TLSCertificateConfig `json:"certificate,omitempty"`

	// Public overrides the certificate AIS serves on the public network. Every client
	// reaching a daemon on its public port is served this certificate.
	// +optional
	Public *PublicTLSSpec `json:"public,omitempty"`
}

// PublicTLSSpec configures provisioning of the public network certificate
// +kubebuilder:validation:XValidation:rule="[has(self.secretName), has(self.certificate)].filter(x, x).size() == 1",message="specify exactly one: secretName or certificate"
type PublicTLSSpec struct {
	// SecretName references an existing TLS secret
	// +kubebuilder:validation:MinLength=1
	// +optional
	SecretName *string `json:"secretName,omitempty"`

	// Certificate configures cert-manager certificate generation.
	// +optional
	Certificate *TLSCertificateConfig `json:"certificate,omitempty"`

	// ServerName is the DNS name clients use to reach AIS on the public network.
	// It is the name the operator verifies the public certificate against when calling the AIS API.
	// With the 'certificate' option, the operator includes it in the certificate SANs.
	// +kubebuilder:validation:MinLength=1
	ServerName string `json:"serverName"`
}

// TLSCertificateConfig configures cert-manager certificate generation
type TLSCertificateConfig struct {
	// IssuerRef references a cert-manager issuer
	IssuerRef CertIssuerRef `json:"issuerRef"`

	// AdditionalDNSNames are extra DNS names to include in the certificate
	// +optional
	AdditionalDNSNames []string `json:"additionalDNSNames,omitempty"`

	// Duration is the lifetime of the certificate.
	// When unset, cert-manager's own default applies in both secret and csi modes.
	// +optional
	Duration *metav1.Duration `json:"duration,omitempty"`

	// RenewBefore is when to start renewing.
	// When unset, cert-manager's own default applies in both secret and csi modes.
	// +optional
	RenewBefore *metav1.Duration `json:"renewBefore,omitempty"`

	// Mode specifies how certificates are delivered: "secret" (default) or "csi"
	// +kubebuilder:validation:Enum=secret;csi
	// +kubebuilder:default:=secret
	// +optional
	Mode TLSCertificateMode `json:"mode,omitempty"`
}

// CertIssuerRef references a cert-manager Issuer or ClusterIssuer
type CertIssuerRef struct {
	// Name of the issuer
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Kind is Issuer or ClusterIssuer (default: ClusterIssuer)
	// +kubebuilder:validation:Enum=Issuer;ClusterIssuer
	// +kubebuilder:default:=ClusterIssuer
	// +optional
	Kind string `json:"kind,omitempty"`
}

// NodeJoinSpec configures AIS node-join authentication, available in AIStore v5.0 and later.
// More info: https://github.com/NVIDIA/aistore/blob/main/docs/auth_node_join.md
type NodeJoinSpec struct {
	// SecretName names a Secret containing the node-join credential in a data key named
	// "node_join_secret". The operator automatically updates "node_join_secret_path" in the
	// AIStore config to use this value.
	// +optional
	SecretName *string `json:"secretName,omitempty"`
}

// BackendSpec configures the remote storage backends of the cluster.
// A provider that is set here, even as an empty block, is enabled in the AIS config.
type BackendSpec struct {
	// +optional
	GCP *GCPBackendSpec `json:"gcp,omitempty"`
	// +optional
	AWS *AWSBackendSpec `json:"aws,omitempty"`
	// +optional
	OCI *OCIBackendSpec `json:"oci,omitempty"`
}

// GCPBackendSpec configures the GCP backend.
type GCPBackendSpec struct {
	// SecretName names a Secret containing the GCP credentials file in the key "gcp.json".
	// +kubebuilder:validation:MinLength=1
	// +optional
	SecretName *string `json:"secretName,omitempty"`
}

// AWSBackendSpec configures the AWS backend.
type AWSBackendSpec struct {
	// SecretName names a Secret containing the AWS config and credentials in the keys "config" and "credentials".
	// +kubebuilder:validation:MinLength=1
	// +optional
	SecretName *string `json:"secretName,omitempty"`
}

// OCIBackendSpec configures the OCI backend.
type OCIBackendSpec struct {
	// SecretName names a Secret containing the OCI config and credentials.
	// +kubebuilder:validation:MinLength=1
	// +optional
	SecretName *string `json:"secretName,omitempty"`
}

// AIStoreSpec defines the desired state of AIStore
// +kubebuilder:validation:XValidation:rule="(has(self.targetSpec.size) && has(self.proxySpec.size)) || has(self.size)",message="Invalid cluster size, it is either not specified or value is not valid"
// +kubebuilder:validation:XValidation:rule="!has(self.cleanupData) || !self.cleanupData || (has(self.cleanupMetadata) && self.cleanupMetadata)",message="cleanupData requires cleanupMetadata to be enabled"
// +kubebuilder:validation:XValidation:rule="!(has(self.gcpSecretName) && has(self.backend) && has(self.backend.gcp) && has(self.backend.gcp.secretName))",message="gcpSecretName cannot be set together with backend.gcp.secretName"
// +kubebuilder:validation:XValidation:rule="!(has(self.awsSecretName) && has(self.backend) && has(self.backend.aws) && has(self.backend.aws.secretName))",message="awsSecretName cannot be set together with backend.aws.secretName"
// +kubebuilder:validation:XValidation:rule="!(has(self.ociSecretName) && has(self.backend) && has(self.backend.oci) && has(self.backend.oci.secretName))",message="ociSecretName cannot be set together with backend.oci.secretName"
type AIStoreSpec struct {
	// Size of the cluster i.e. number of proxies and number of targets.
	// This can be changed by specifying size in either `proxySpec` or `targetSpec`.
	// +kubebuilder:validation:Minimum=-1
	// +optional
	Size *int32 `json:"size,omitempty"`
	// Container image used for `aisnode` container.
	// +kubebuilder:validation:MinLength=1
	NodeImage string `json:"nodeImage"`
	// Container image used for `ais-init` container.
	// +kubebuilder:validation:MinLength=1
	InitImage string `json:"initImage"`
	// LogSidecar defines the details for a logging sidecar container deployed within each AIS pod
	// +kubebuilder:validation:Optional
	LogSidecar *LogSidecarSpec `json:"logSidecar"`

	// +optional
	StateStorage *StateStorage `json:"stateStorage,omitempty"`
	// Deprecated: use stateStorage.emptyDir. Rejected on create and on spec updates.
	// An existing AIStore can migrate from hostPath to emptyDir.
	// +optional
	HostpathPrefix *string `json:"hostpathPrefix,omitempty"`
	// Deprecated: use stateStorage.pvc.storageClass. Rejected on create and on spec updates.
	// +optional
	StateStorageClass *string         `json:"stateStorageClass,omitempty"`
	ConfigToUpdate    *ConfigToUpdate `json:"configToUpdate,omitempty"`

	// IssuerCAConfigMap is the name of a ConfigMap containing the CA certificate bundle
	// for verifying OIDC issuer certificates. When set, the ConfigMap will be mounted
	// to proxy pods at /etc/ais/oidc-ca and spec.configToUpdate.auth.oidc.issuer_ca_bundle
	// will be automatically configured to reference it.
	// The ConfigMap must contain a key named "ca.crt" with the CA bundle in PEM format.
	// +kubebuilder:validation:MinLength=1
	// +optional
	IssuerCAConfigMap *string `json:"issuerCAConfigMap,omitempty"`

	// Map of primary host to comma-separated string of all hosts for multi-home
	// +optional
	HostnameMap map[string]string `json:"hostnameMap,omitempty"`
	// Which mode to use when communicating with the deployed AIS cluster's API
	// Defaults to use internal headless proxy service if not provided
	// +optional
	APIMode *string `json:"apiMode,omitempty"`
	// Deprecated: set the k8s.v1.cni.cncf.io/networks annotation in spec.targetSpec.annotations.
	// More info: https://github.com/NVIDIA/ais-k8s/blob/main/docs/multihome.md
	// +optional
	NetAttachment *string `json:"networkAttachment,omitempty"`

	// Proxy deployment specification.
	ProxySpec DaemonSpec `json:"proxySpec"`
	// Target deployment specification.
	TargetSpec TargetSpec `json:"targetSpec"`

	// ShutdownCluster can be set true if the desired state of the cluster is shutdown with a future restart expected
	// Cannot be enabled with emptyDir or hostPath state storage
	// When enabled, the operator will gracefully shut down the AIS cluster and scale cluster size to 0
	// No data or configuration will be deleted
	// Scaling the StatefulSets to 0 applies pvcRetentionPolicy.whenScaled
	// The operator rejects other spec changes, except cleanupMetadata and cleanupData, until the cluster resumes
	// +optional
	ShutdownCluster *bool `json:"shutdownCluster,omitempty"`

	// CleanupMetadata determines whether to clean up cluster and bucket metadata when the cluster is decommissioned.
	// When enabled, the cluster will fully decommission, removing metadata and optionally deleting user data according to the CleanupData option.
	// When disabled, the operator will call the AIS shutdown API to preserve metadata before deleting other k8s resources.
	// State cleanup:
	//  - All state PVCs will be deleted and cleaned up according to the storage class
	//  - Any state host paths will be cleaned with operator-managed jobs
	// Data cleanup:
	//  - Data PVCs will be deleted but data on disk will remain unless specified by CleanupData
	//  - The reclamation behavior for PVs bound to the PVCs depends on the PVC's reclaim policy, or, if the PV was dynamically provisioned, on the reclaim policy of the associated StorageClass.
	// +optional
	CleanupMetadata *bool `json:"cleanupMetadata,omitempty"`

	// CleanupData determines whether to clean up user data (including buckets and objects) when the cluster is decommissioned.
	// This field is relevant only if CleanupMetadata is true when deleting the AIStore CR (leading to decommissioning of the cluster).
	// If this option is enabled, AIStore itself will delete user data on cluster decommission.
	// If not enabled, user data cleanup will be left to the PV reclaim policy.
	// +optional
	CleanupData *bool `json:"cleanupData,omitempty"`

	// Backend configures the remote storage backends of the cluster.
	// +optional
	Backend *BackendSpec `json:"backend,omitempty"`

	// Deprecated: use backend.gcp.secretName.
	// +optional
	GCPSecretName *string `json:"gcpSecretName,omitempty"`

	// Deprecated: use backend.aws.secretName.
	// +optional
	AWSSecretName *string `json:"awsSecretName,omitempty"`

	// Deprecated: use backend.oci.secretName.
	// +optional
	OCISecretName *string `json:"ociSecretName,omitempty"`

	// Logs directory on host to store AIS logs.
	// Setting it requires the `use` verb on `aistores/privileged`.
	// +optional
	LogsDirectory string `json:"logsDir,omitempty"`

	// TLS configures TLS certificate provisioning
	// +optional
	TLS *TLSSpec `json:"tls,omitempty"`

	// Secret name containing OTEL trace-exporter token.
	TracingTokenSecretName *string `json:"tracingTokenSecretName,omitempty"`

	// NodeJoin configures AIS node-join authentication, available in AIStore v5.0 and later.
	// More info: https://github.com/NVIDIA/aistore/blob/main/docs/auth_node_join.md
	// +optional
	NodeJoin *NodeJoinSpec `json:"nodeJoin,omitempty"`

	// Secret name containing AuthN's JWT signing key
	// +optional
	AuthNSecretName *string `json:"authNSecretName,omitempty"`

	// Auth specifies the Auth service configuration for admin client authentication
	// This is used by admins such as the operator or adminClient
	// +optional
	Auth *AuthSpec `json:"auth,omitempty"`

	// OperatorSkipVerifyCrt controls TLS verification for Operator -> AIS API HTTPS calls.
	// When false, the operator verifies certificates using trusted CAs.
	// When true, certificate verification is disabled.
	// Default behavior is to verify certificates.
	// +optional
	OperatorSkipVerifyCrt *bool `json:"operatorSkipVerifyCrt,omitempty"`

	// ImagePullSecrets is an optional list of references to secrets in the same namespace to pull container images of AIS Daemons
	// Applied to the service account so all pods inherit authentication automatically
	// More info: https://kubernetes.io/docs/tasks/configure-pod-container/configure-service-account/#add-imagepullsecrets-to-a-service-account
	// +optional
	ImagePullSecrets []corev1.LocalObjectReference `json:"imagePullSecrets,omitempty"`

	// PublicNetDNSMode Defines the public network DNS name to use with hostPort or hostNetwork.
	// It does not apply to targets with targetSpec.externalAccess.dns.
	// Defaults to 'IP' to use the host IP.
	// Other options include:
	//  'Node' to use the K8s node DNS name
	//  'Pod' to use the pod DNS name (resolves to host IP when used with host networking)
	// +kubebuilder:validation:Enum=IP;Node;Pod
	// +kubebuilder:default:=IP
	// +optional
	PublicNetDNSMode *PubNetDNSMode `json:"publicNetDNSMode,omitempty"`

	// AdminClient specifies the optional admin client deployment
	// The deployment is automatically configured to connect to this AIS cluster
	// +optional
	AdminClient *AdminClientSpec `json:"adminClient,omitempty"`

	// PriorityClassName specifies the priority class name for AIS daemon pods (proxy and target).
	// Setting a high priority class prevents pods from being evicted during node pressure events.
	// See: https://kubernetes.io/docs/concepts/scheduling-eviction/pod-priority-preemption/
	// +optional
	PriorityClassName *string `json:"priorityClassName,omitempty"`

	// ETL configures access for AIS-managed ETL.
	// More info: https://github.com/NVIDIA/ais-k8s/blob/main/docs/etl.md
	// +optional
	ETL *ETLSpec `json:"etl,omitempty"`
}

// ETLSpec configures the Kubernetes access that AIS-managed ETL needs.
type ETLSpec struct {
	// Enabled controls whether the cluster ServiceAccount can create, update, and delete pods and services
	// in the cluster namespace, which AIS-managed ETL requires.
	// Defaults to false.
	// Setting true requires the `use` verb on `aistores/privileged`.
	// More info: https://github.com/NVIDIA/ais-k8s/blob/main/docs/etl.md
	// +optional
	Enabled bool `json:"enabled,omitempty"`
}

// AIStoreStatus defines the observed state of AIStore
type AIStoreStatus struct {
	// The state of a AIStore is a simple, high-level summary of where the cluster is in its lifecycle.
	// The conditions array field contain more detail about the cluster's status.
	// +optional
	State ClusterState `json:"state"`

	// AutoScaleStatus is used to track what nodes the controller
	// has discovered for the cluster
	// this is only used for clusters that are set to auto-scale
	// +optional
	AutoScaleStatus AutoScaleStatus `json:"autoscaleStatus"`

	// IntraClusterURL is the in cluster url for the AIS cluster
	// +optional
	IntraClusterURL string `json:"intraClusterURL"`
	// ClusterID is a unique identifier for the cluster.
	// +optional
	ClusterID string `json:"clusterID,omitempty"`
	// Represents the observations of a AIStores's current state.
	// Known condition types are: "Initialized", "Created", and "Ready".
	// +patchMergeKey=type
	// +patchStrategy=merge
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions"`
}

type AutoScaleStatus struct {
	// ProxyNodes is a list of nodes that have matched the node selector
	// this is only used for auto-scaling clusters
	// +optional
	ExpectedProxyNodes []string `json:"expectedProxyNodes"`

	// TargetNodes is a list of nodes that have matched the node selector
	// this is only used for auto-scaling clusters
	// +optional
	ExpectedTargetNodes []string `json:"expectedTargetNodes"`
}

// ServiceSpec defines the specs of AIS Gateways
type ServiceSpec struct {
	// Deprecated: use portPublic for the port the daemon binds, and
	// externalAccess.loadBalancer.port for the port a proxy LoadBalancer publishes.
	// +optional
	ServicePort *intstr.IntOrString `json:"servicePort,omitempty"`
	// PublicPort is the container port the AIS proxy or target process listens on for the public network.
	// Defaults to 51080 on proxies and 51081 on targets.
	// +optional
	PublicPort *intstr.IntOrString `json:"portPublic,omitempty"`
	// IntraControlPort is the container port the AIS proxy or target process listens on for the
	// intra-cluster control network.
	// Defaults to 51082.
	// +optional
	IntraControlPort *intstr.IntOrString `json:"portIntraControl,omitempty"`
	// IntraDataPort is the container port the AIS proxy or target process listens on for the
	// intra-cluster data network.
	// Defaults to 51083.
	// +optional
	IntraDataPort *intstr.IntOrString `json:"portIntraData,omitempty"`
}

// NodeSpec defines the specs for AIS Daemon pods/containers
type DaemonSpec struct {
	ServiceSpec `json:",inline"`
	// SecurityContext defines pod-level security attributes and common container settings for AIS proxy and target pods.
	// Values that the Pod Security Standards baseline policy forbids require the `use` verb on `aistores/privileged`.
	// +optional
	SecurityContext *corev1.PodSecurityContext `json:"securityContext,omitempty"`

	// Size holds number of AIS Daemon (proxy/target) replicas.
	// Overrides value present in `AIStore` spec.
	// +kubebuilder:validation:Minimum=-1
	// +optional
	Size *int32 `json:"size,omitempty"`

	// AutoScaleConf contains additional configuration for auto-scaling (size == -1)
	// +optional
	AutoScaleConf *AutoScaleConf `json:"autoScale,omitempty"`

	// Annotations holds additional pod annotations for AIStore daemon pods.
	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`

	// Labels holds additional pod labels for AIStore daemon pods.
	// +optional
	Labels map[string]string `json:"labels,omitempty"`

	// Compute Resources required by AIStore daemon pods.
	// More info: https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/
	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`

	// AISContainerSecurityContext defines the security context for the primary AIS container.
	// Values defined here can override the overall SecurityContext.
	// Values that the Pod Security Standards baseline policy forbids require the `use` verb on `aistores/privileged`.
	AISContainerSecurityContext *corev1.SecurityContext `json:"aisContainerSecurityContext,omitempty"`

	// List of additional environment variables to set in the AIS Daemon container.
	// Overrides any default envs set by operator.
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// Affinity  - AIS Daemon pod's scheduling constraints
	// +optional
	Affinity *corev1.Affinity `json:"affinity,omitempty"`
	// NodeSelector -  which must match a node's labels for the AIS Daemon pod to be scheduled on that node.
	// +optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// Tolerations - list of tolerations for AIS Daemon pod
	// +optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
	// HostPort - Port to bind directly to a specific port on the host
	// +optional
	HostPort *int32 `json:"hostPort,omitempty"`

	// PVCRetentionPolicy defines the PVC retention policy for the StatefulSet.
	// Controls whether PVCs are retained or deleted when pods are scaled down or the StatefulSet is deleted.
	// Requires Kubernetes 1.32+.
	// +optional
	PVCRetentionPolicy *appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy `json:"pvcRetentionPolicy,omitempty"`

	// Probes allows overriding the default health probe timing parameters for AIS daemon containers.
	// HTTP endpoints and ports are managed by the operator and cannot be overridden.
	// +optional
	Probes *ProbeConfSpec `json:"probes,omitempty"`

	// ExternalAccess configures services for cluster-external access to AIS.
	// +optional
	ExternalAccess *ExternalAccessSpec `json:"externalAccess,omitempty"`
}

// ScaleDownMode defines the behavior when scaling down targets.
type ScaleDownMode string

const (
	ScaleDownModeDecommission     ScaleDownMode = "decommission"
	ScaleDownModeDiscard          ScaleDownMode = "discard"
	ScaleDownModeRetain           ScaleDownMode = "retain"
	ScaleDownModeSafeDecommission ScaleDownMode = "safe_decommission"
)

// ProbeSpec defines optional overrides for Kubernetes probe timing parameters.
// All fields are optional; unset fields use operator defaults.
// SuccessThreshold is intentionally omitted: Kubernetes requires it to be 1 for liveness
// and startup probes, and the default of 1 is appropriate for readiness probes.
// +kubebuilder:validation:MinProperties=1
type ProbeSpec struct {
	// +kubebuilder:validation:Minimum=1
	// +optional
	PeriodSeconds *int32 `json:"periodSeconds,omitempty"`
	// +kubebuilder:validation:Minimum=1
	// +optional
	TimeoutSeconds *int32 `json:"timeoutSeconds,omitempty"`
	// +kubebuilder:validation:Minimum=1
	// +optional
	FailureThreshold *int32 `json:"failureThreshold,omitempty"`
	// +kubebuilder:validation:Minimum=0
	// +optional
	InitialDelaySeconds *int32 `json:"initialDelaySeconds,omitempty"`
}

// ProbeConfSpec defines optional overrides for health probe timing on AIS daemon containers.
// +kubebuilder:validation:MinProperties=1
type ProbeConfSpec struct {
	// Liveness probe overrides
	// +optional
	Liveness *ProbeSpec `json:"liveness,omitempty"`
	// Readiness probe overrides
	// +optional
	Readiness *ProbeSpec `json:"readiness,omitempty"`
	// Startup probe overrides
	// +optional
	Startup *ProbeSpec `json:"startup,omitempty"`
}

type TargetSpec struct {
	DaemonSpec `json:",inline"`
	Mounts     []Mount `json:"mounts"`
	// DisablePodAntiAffinity allows more than one target pod to be scheduled on same K8s node.
	// +optional
	DisablePodAntiAffinity *bool `json:"disablePodAntiAffinity,omitempty"`

	// hostNetwork - if set to true, the AIS Daemon pods for target are created in the host's network namespace (used for multihoming)
	// Setting it requires the `use` verb on `aistores/privileged`.
	// +optional
	HostNetwork *bool `json:"hostNetwork,omitempty"`

	// PodDisruptionBudget specifies the PDB configuration for target pods.
	// When enabled, a PodDisruptionBudget is created to protect target pods from voluntary evictions
	// during node drain or cluster scale-down operations by cloud providers.
	// +optional
	PodDisruptionBudget *PDBSpec `json:"pdb,omitempty"`

	// ScaleDownMode controls how targets are scaled down.
	// "safe_decommission" (default) and "decommission" put each target into maintenance mode, which rebalances data off
	// the node, and remove the target only after the rebalance succeeds. "safe_decommission" keeps the on-disk data of
	// the target, and "decommission" deletes it. While the spec disables rebalance, both modes wait to remove targets.
	// Both modes also wait on a target with a bound data PVC that leaves the cluster before the operator decommissions it.
	// "retain" leaves data on the node by putting the target into maintenance mode. This is useful when you expect
	// another pod to be immediately scheduled on the node. Note that if this is not the case then any data on the node
	// will become inaccessible.
	// "discard" decommissions each target without a rebalance and deletes its on-disk data. Data that exists only on
	// the target, such as objects in local AIS buckets, is lost.
	// +kubebuilder:validation:Enum=decommission;discard;retain;safe_decommission
	// +kubebuilder:default:=safe_decommission
	// +optional
	ScaleDownMode ScaleDownMode `json:"scaleDownMode,omitempty"`
}

// LogSidecarSpec defines a sidecar container to expose AIS logs to K8s
// AIS buffers and writes logs to files rather than directly to stdout
// This sidecar is intended to tail those files in parallel to view via K8s-native tooling
type LogSidecarSpec struct {
	// Image defines the image to use for the sidecar container in the AIS pod
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Image string `json:"image"`
	// Resources specifies resource requirements for the sidecar container in the AIS pod
	// Setting requests equal to limits gives the pod Guaranteed QoS, protecting it from eviction.
	// If not specified, the sidecar runs with no resource constraints (BestEffort for that container).
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`
}

// PDBSpec defines the PodDisruptionBudget configuration for target pods
type PDBSpec struct {
	// Enabled controls whether a PodDisruptionBudget is created for target pods.
	// When true, the operator will create and manage a PDB for the target StatefulSet.
	// Defaults to false if not specified.
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// MaxUnavailable specifies the maximum number of target pods that can be unavailable
	// during voluntary disruptions. It can be represented as an absolute number (e.g. 1)
	// or a percentage (e.g. "10%"). Setting to 0 prevents any voluntary evictions.
	// Defaults to 0 if not specified.
	// +optional
	MaxUnavailable *intstr.IntOrString `json:"maxUnavailable,omitempty"`
}

type Mount struct {
	Path string `json:"path"`
	// +optional
	Size *resource.Quantity `json:"size,omitempty"`
	// +optional
	StorageClass *string `json:"storageClass,omitempty"` // storage class for volume resource
	// UseHostPath mounts the path directly on the host and skips PVs.
	// Setting it requires the `use` verb on `aistores/privileged`.
	// +optional
	UseHostPath *bool                 `json:"useHostPath,omitempty"`
	Selector    *metav1.LabelSelector `json:"selector,omitempty"` // selector for choosing PVs
	// Mountpath labels can be used for mapping mountpaths to disks, enabling disk sharing,
	// defining storage classes for bucket-specific storage, and allowing user-defined mountpath
	// grouping for capacity and storage class differentiation
	Label *string `json:"label,omitempty"`
}

type AutoScaleConf struct {
	// Maximum size of a given node type when auto-scaling is enabled
	// +kubebuilder:validation:Minimum=1
	// +optional
	SizeLimit *int32 `json:"sizeLimit,omitempty"`

	// Maximum number of pods that can be unavailable when auto-scaling is enabled (defaults to 0 if not specified).
	// A scale-down also keeps up to this many pods above the desired size while a pod within the desired size is unavailable.
	// +kubebuilder:validation:Minimum=0
	// +optional
	MaxUnavailable *int32 `json:"maxUnavailable,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// AIStore is the Schema for the aistores API.
//
// +kubebuilder:printcolumn:name="State",type="string",JSONPath=".status.state",description="The current state of the resource"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type AIStore struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   AIStoreSpec   `json:"spec,omitempty"`
	Status AIStoreStatus `json:"status,omitempty"`
}

// AddOrUpdateCondition is used to add a new/update an existing condition type.
func (ais *AIStore) AddOrUpdateCondition(c *metav1.Condition) {
	c.ObservedGeneration = ais.GetGeneration()
	meta.SetStatusCondition(&ais.Status.Conditions, *c)
}

func (ais *AIStore) IsConditionTrue(conditionType ClusterConditionType) bool {
	return meta.IsStatusConditionTrue(ais.Status.Conditions, string(conditionType))
}

// SetCondition add a new condition and sets it to `True`.
func (ais *AIStore) SetCondition(conditionType ClusterConditionType) {
	var msg string
	switch conditionType {
	case ConditionInitialized:
		msg = "Success initializing cluster"
	case ConditionCreated:
		msg = "Success creating AIS cluster"
	case ConditionReady:
		msg = "Cluster is ready"
	case ConditionReadyRebalance:
		msg = "Cluster is ready to rebalance"
	}
	ais.AddOrUpdateCondition(&metav1.Condition{
		Type:    string(conditionType),
		Status:  metav1.ConditionTrue,
		Reason:  string(conditionType),
		Message: msg,
	})
}

// SetConditionFalse updates the given condition's status to `False`
//   - `reason` - tag why the condition is being set to `False`.
//   - `msg` - a human-readable message indicating details about state change.
func (ais *AIStore) SetConditionFalse(conditionType ClusterConditionType, reason ClusterConditionReason, msg string) {
	ais.AddOrUpdateCondition(&metav1.Condition{
		Type:    string(conditionType),
		Status:  metav1.ConditionFalse,
		Reason:  string(reason),
		Message: msg,
	})
}

func (ais *AIStore) SetState(state ClusterState) {
	ais.Status.State = state
}

func (ais *AIStore) HasState(state ClusterState) bool {
	return ais.Status.State == state
}

func (ais *AIStore) NamespacedName() types.NamespacedName {
	return types.NamespacedName{
		Name:      ais.Name,
		Namespace: ais.Namespace,
	}
}

func (ais *AIStore) ProxyStatefulSetName() string {
	return ais.Name + "-" + aisapc.Proxy
}

func (ais *AIStore) TargetStatefulSetName() string {
	return ais.Name + "-" + aisapc.Target
}

func (ais *AIStore) DefaultPrimaryName() string {
	return ais.ProxyStatefulSetName() + "-0"
}

func (ais *AIStore) ProxyHeadlessSVCNSName() types.NamespacedName {
	return types.NamespacedName{
		Name:      ais.ProxyStatefulSetName(),
		Namespace: ais.Namespace,
	}
}

func (ais *AIStore) TargetHeadlessSVCNSName() types.NamespacedName {
	return types.NamespacedName{
		Name:      ais.TargetStatefulSetName(),
		Namespace: ais.Namespace,
	}
}

func (ais *AIStore) GetProxySize() int32 {
	if ais.IsProxyAutoScaling() {
		proxyNodes := int32(len(ais.Status.AutoScaleStatus.ExpectedProxyNodes))
		autoScaleConf := ais.Spec.ProxySpec.AutoScaleConf
		if autoScaleConf != nil && autoScaleConf.SizeLimit != nil {
			return min(proxyNodes, *autoScaleConf.SizeLimit)
		}
		return proxyNodes
	}
	if ais.Spec.ProxySpec.Size != nil {
		return *ais.Spec.ProxySpec.Size
	}
	return *ais.Spec.Size
}

func (ais *AIStore) GetMinReadyProxies() int32 {
	proxySize := ais.GetProxySize()
	if ais.IsProxyAutoScaling() {
		return max(1, proxySize-ais.GetProxyMaxUnavailable())
	}
	return proxySize
}

func (ais *AIStore) GetProxyMaxUnavailable() int32 {
	return ais.Spec.ProxySpec.autoScaleMaxUnavailable()
}

func (ais *AIStore) GetTargetSize() int32 {
	if ais.IsTargetAutoScaling() {
		targetNodes := int32(len(ais.Status.AutoScaleStatus.ExpectedTargetNodes))
		autoScaleConf := ais.Spec.TargetSpec.AutoScaleConf
		if autoScaleConf != nil && autoScaleConf.SizeLimit != nil {
			return min(targetNodes, *autoScaleConf.SizeLimit)
		}
		return targetNodes
	}
	if ais.Spec.TargetSpec.Size != nil {
		return *ais.Spec.TargetSpec.Size
	}
	return *ais.Spec.Size
}

func (ais *AIStore) GetMinReadyTargets() int32 {
	targetSize := ais.GetTargetSize()
	if ais.IsTargetAutoScaling() {
		return max(1, targetSize-ais.GetTargetMaxUnavailable())
	}
	return targetSize
}

func (ais *AIStore) GetTargetMaxUnavailable() int32 {
	return ais.Spec.TargetSpec.autoScaleMaxUnavailable()
}

// GetPublicNetDNSMode returns the configured public network DNS mode,
// defaulting to PubNetDNSModeIP when unset.
func (ais *AIStore) GetPublicNetDNSMode() PubNetDNSMode {
	if ais.Spec.PublicNetDNSMode == nil {
		return PubNetDNSModeIP
	}
	return *ais.Spec.PublicNetDNSMode
}

func (ais *AIStore) UseNodeNameForPublicNet() bool {
	return ais.GetPublicNetDNSMode() == PubNetDNSModeNode
}

func (ais *AIStore) ProxyExternalAccessEnabled() bool {
	return ais.Spec.ProxySpec.ExternalAccess != nil
}

func (ais *AIStore) TargetExternalAccessEnabled() bool {
	return ais.Spec.TargetSpec.ExternalAccess != nil
}

// TargetPublicDNS returns the target public DNS configuration, or nil when unset.
func (ais *AIStore) TargetPublicDNS() *ExternalDNSSpec {
	if ais.Spec.TargetSpec.ExternalAccess == nil {
		return nil
	}
	return ais.Spec.TargetSpec.ExternalAccess.DNS
}

// TargetPublicDomain returns the domain targets publish their public hostnames under, or "" when unset.
func (ais *AIStore) TargetPublicDomain() string {
	if dns := ais.TargetPublicDNS(); dns != nil {
		return dns.Domain
	}
	return ""
}

func (ais *AIStore) ShouldStartShutdown() bool {
	return ais.ShouldBeShutdown() && ais.HasState(ClusterReady)
}

func (ais *AIStore) ShouldBeShutdown() bool {
	return ais.Spec.ShutdownCluster != nil && *ais.Spec.ShutdownCluster
}

func (ais *AIStore) UseHostNetwork() bool {
	return ais.Spec.TargetSpec.HostNetwork != nil && *ais.Spec.TargetSpec.HostNetwork
}

func (ais *AIStore) ShouldSkipVerifyCrt() bool {
	return ais.Spec.OperatorSkipVerifyCrt != nil && *ais.Spec.OperatorSkipVerifyCrt
}

func (ais *AIStore) ShouldIncludeClientCert() bool {
	if ais.Spec.ConfigToUpdate == nil ||
		ais.Spec.ConfigToUpdate.Net == nil ||
		ais.Spec.ConfigToUpdate.Net.HTTP == nil ||
		ais.Spec.ConfigToUpdate.Net.HTTP.ClientAuthTLS == nil {
		return false
	}
	return tls.ClientAuthType(*ais.Spec.ConfigToUpdate.Net.HTTP.ClientAuthTLS) > tls.NoClientCert
}

// RebalanceEnabled reports whether the spec config leaves rebalance enabled.
func (ais *AIStore) RebalanceEnabled() bool {
	config := ais.Spec.ConfigToUpdate
	return config == nil || !config.IsRebalanceEnabledSet() || *config.Rebalance.Enabled
}

func (ais *AIStore) IsTargetAutoScaling() bool {
	if ais.Spec.Size != nil {
		if *ais.Spec.Size == -1 {
			return true
		}
	}
	if ais.Spec.TargetSpec.Size != nil && *ais.Spec.TargetSpec.Size == -1 {
		return true
	}
	return false
}

func (ais *AIStore) IsProxyAutoScaling() bool {
	if ais.Spec.Size != nil {
		if *ais.Spec.Size == -1 {
			return true
		}
	}
	if ais.Spec.ProxySpec.Size != nil && *ais.Spec.ProxySpec.Size == -1 {
		return true
	}
	return false
}

func (ais *AIStore) GetLogSidecarImage() string {
	if ais.Spec.LogSidecar == nil {
		return ""
	}
	return ais.Spec.LogSidecar.Image
}

func (ais *AIStore) GetLogSidecarResources() *corev1.ResourceRequirements {
	if ais.Spec.LogSidecar == nil {
		return nil
	}
	return ais.Spec.LogSidecar.Resources
}

// DeprecatedStateStorageMessages returns a message for each deprecated state storage option set.
func (s *AIStoreSpec) DeprecatedStateStorageMessages() []string {
	var msgs []string
	if s.HostpathPrefix != nil {
		msgs = append(msgs, "spec.hostpathPrefix is no longer accepted, use spec.stateStorage.emptyDir")
	}
	if s.StateStorageClass != nil {
		msgs = append(msgs, "spec.stateStorageClass is no longer accepted, use spec.stateStorage.pvc.storageClass")
	}
	return msgs
}

func (s *AIStoreSpec) StateStoragePVCStorageClass() *string {
	if s.StateStorage != nil {
		if s.StateStorage.PVC != nil {
			return &s.StateStorage.PVC.StorageClass
		}
		return nil
	}
	return s.StateStorageClass
}

func (s *AIStoreSpec) StateStorageHostPathPrefix() *string {
	if s.StateStorage != nil && s.StateStorage.HostPath != nil {
		return &s.StateStorage.HostPath.Prefix
	}
	if s.StateStorage == nil && s.StateStorageClass == nil {
		return s.HostpathPrefix
	}
	return nil
}

func (s *AIStoreSpec) UsesStatePVC() bool {
	return s.StateStoragePVCStorageClass() != nil
}

func (s *AIStoreSpec) UsesStateHostPath() bool {
	return s.StateStorageHostPathPrefix() != nil
}

func (s *AIStoreSpec) UsesStateEmptyDir() bool {
	return s.StateStorage != nil && s.StateStorage.EmptyDir != nil
}

func (ais *AIStore) HasTargetHostPathMount() bool {
	for i := range ais.Spec.TargetSpec.Mounts {
		if ais.Spec.TargetSpec.Mounts[i].IsHostPath() {
			return true
		}
	}
	return false
}

func (m *Mount) IsHostPath() bool {
	return m.UseHostPath != nil && *m.UseHostPath
}

// GetPVCName returns the associated PVC name we expect to mount for a given MountPath
// This must follow the same convention as our existing automation for PVC creation
func (m *Mount) GetPVCName(aisName string) string {
	return aisName + strings.ReplaceAll(m.Path, "/", "-")
}

// GetPVCResources determines the PVC spec resources field for a given AIS mount
func (m *Mount) GetPVCResources() *corev1.VolumeResourceRequirements {
	var reqs corev1.VolumeResourceRequirements
	if m.Size == nil {
		return &reqs
	}
	// resource.NewQuantity requires whole number bytes, so round (down!) the provided quantity from CRD
	rounded := new(inf.Dec).Round(m.Size.AsDec(), 0, inf.RoundDown)
	bytes := rounded.UnscaledBig().Int64()
	if bytes > 0 {
		size := *resource.NewQuantity(bytes, m.Size.Format)
		reqs.Requests = corev1.ResourceList{corev1.ResourceStorage: size}
	}
	return &reqs
}

func (m *Mount) BuildPVC(aisName string) *corev1.PersistentVolumeClaim {
	// For backwards compatibility, this PVC naming convention must stay the same
	// When used in a Statefulset volume claim template, the actual PVC created will be:
	//   <pvcTemplateName>-<statefulsetName>-<ordinal>
	// The path /ais/nvme0n1 with a cluster named `ais` will produce a PVC for pod ais-target-0:
	//   ais-ais-nvme0n1-ais-target-0
	return &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name: m.GetPVCName(aisName),
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{
				corev1.ReadWriteOnce,
			},
			StorageClassName: m.StorageClass,
			Selector:         m.Selector,
			Resources:        *m.GetPVCResources(),
		},
	}
}

func (ais *AIStore) GetTargetDNSPolicy() corev1.DNSPolicy {
	if ais.UseHostNetwork() {
		return corev1.DNSClusterFirstWithHostNet
	}
	return corev1.DNSClusterFirst
}

// ShouldDecommission Determines if we should begin decommissioning the cluster
func (ais *AIStore) ShouldDecommission() bool {
	// We should only begin decommissioning if
	// 1. CR is marked for deletion
	// 2. We aren't already in the decommission or final cleanup stages
	return !ais.IsDecommissioningOrCleaning() && ais.IsMarkedForDeletion()
}

func (ais *AIStore) IsDecommissioningOrCleaning() bool {
	return ais.HasState(ClusterDecommissioning) ||
		ais.HasState(ClusterCleanup) ||
		ais.HasState(HostCleanup) ||
		ais.HasState(ClusterFinalized)
}

func (ais *AIStore) IsMarkedForDeletion() bool {
	return !ais.GetDeletionTimestamp().IsZero()
}

// ShouldCleanupMetadata Determines if we are doing a full decommission -- unrecoverable, including metadata
func (ais *AIStore) ShouldCleanupMetadata() bool {
	return ais.Spec.CleanupMetadata != nil && *ais.Spec.CleanupMetadata
}

// GetAllTolerations returns tolerations for all proxy and target pods
func (ais *AIStore) GetAllTolerations() []corev1.Toleration {
	return mergeTolerationsUnique(ais.Spec.ProxySpec.Tolerations, ais.Spec.TargetSpec.Tolerations)
}

func mergeTolerationsUnique(a, b []corev1.Toleration) []corev1.Toleration {
	out := make([]corev1.Toleration, 0, len(a)+len(b))
	out = append(out, a...)

	for i := range b {
		tb := &b[i]
		exists := false
		for j := range out {
			if out[j].MatchToleration(tb) {
				exists = true
				break
			}
		}
		if !exists {
			out = append(out, *tb)
		}
	}
	return out
}

func (ais *AIStore) AllowTargetSharedNodes() bool {
	return ais.Spec.TargetSpec.DisablePodAntiAffinity != nil && *ais.Spec.TargetSpec.DisablePodAntiAffinity
}

func (ais *AIStore) TargetPDBEnabled() bool {
	pdb := ais.Spec.TargetSpec.PodDisruptionBudget
	return pdb != nil && pdb.Enabled
}

func (ais *AIStore) GetTargetPDBMaxUnavailable() intstr.IntOrString {
	pdb := ais.Spec.TargetSpec.PodDisruptionBudget
	if pdb != nil && pdb.MaxUnavailable != nil {
		return *pdb.MaxUnavailable
	}
	return intstr.FromInt32(0)
}

// AdminClientEnabled returns true if the admin client should be deployed
func (ais *AIStore) AdminClientEnabled() bool {
	if ais.Spec.AdminClient == nil {
		return false
	}
	// Enabled defaults to true when AdminClient is specified
	return ais.Spec.AdminClient.Enabled == nil || *ais.Spec.AdminClient.Enabled
}

// ETLEnabled returns true if the cluster ServiceAccount should get ETL access.
func (ais *AIStore) ETLEnabled() bool {
	return ais.Spec.ETL != nil && ais.Spec.ETL.Enabled
}

// AdminClientName returns the name for the admin client deployment
func (ais *AIStore) AdminClientName() string {
	return ais.Name + "-client"
}

func (b *BackendSpec) GCPSecretName() *string {
	if b == nil || b.GCP == nil {
		return nil
	}
	return b.GCP.SecretName
}

func (b *BackendSpec) AWSSecretName() *string {
	if b == nil || b.AWS == nil {
		return nil
	}
	return b.AWS.SecretName
}

func (b *BackendSpec) OCISecretName() *string {
	if b == nil || b.OCI == nil {
		return nil
	}
	return b.OCI.SecretName
}

// GCPSecret returns the GCP credentials Secret name, or nil if unset.
func (s *AIStoreSpec) GCPSecret() *string {
	if name := s.Backend.GCPSecretName(); name != nil {
		return name
	}
	return s.GCPSecretName
}

// AWSSecret returns the AWS credentials Secret name, or nil if unset.
func (s *AIStoreSpec) AWSSecret() *string {
	if name := s.Backend.AWSSecretName(); name != nil {
		return name
	}
	return s.AWSSecretName
}

// OCISecret returns the OCI credentials Secret name, or nil if unset.
func (s *AIStoreSpec) OCISecret() *string {
	if name := s.Backend.OCISecretName(); name != nil {
		return name
	}
	return s.OCISecretName
}

// DeprecatedBackendMessages returns a message for each deprecated backend Secret option set.
func (s *AIStoreSpec) DeprecatedBackendMessages() []string {
	var msgs []string
	for _, b := range []struct {
		provider   string
		deprecated *string
	}{
		{"gcp", s.GCPSecretName},
		{"aws", s.AWSSecretName},
		{"oci", s.OCISecretName},
	} {
		if b.deprecated != nil {
			msgs = append(msgs, fmt.Sprintf("spec.%sSecretName is deprecated, use spec.backend.%s.secretName", b.provider, b.provider))
		}
	}
	return msgs
}

func (s *AIStoreSpec) hasAWSBackend() bool {
	return s.AWSSecret() != nil || (s.Backend != nil && s.Backend.AWS != nil) || s.isProviderInConf(aisapc.AWS)
}

func (s *AIStoreSpec) HasGCPBackend() bool {
	return s.GCPSecret() != nil || (s.Backend != nil && s.Backend.GCP != nil) || s.isProviderInConf(aisapc.GCP)
}

// UsesGCPCredentialsFile reports whether the operator points GOOGLE_APPLICATION_CREDENTIALS at the
// credentials file location. An empty spec.backend.gcp leaves the variable unset.
func (s *AIStoreSpec) UsesGCPCredentialsFile() bool {
	return s.GCPSecret() != nil || s.isProviderInConf(aisapc.GCP)
}

// UsesOCIConfigFile reports whether the operator points OCI_CLI_CONFIG_FILE at the config file
// location. An empty spec.backend.oci leaves the variable unset.
func (s *AIStoreSpec) UsesOCIConfigFile() bool {
	return s.OCISecret() != nil || s.isProviderInConf(aisapc.OCI)
}

func (s *AIStoreSpec) HasOCIBackend() bool {
	return s.OCISecret() != nil || (s.Backend != nil && s.Backend.OCI != nil) || s.isProviderInConf(aisapc.OCI)
}

func (s *AIStoreSpec) hasAzureBackend() bool {
	return s.HasAzureConfig() || s.isProviderInConf(aisapc.Azure)
}

func (s *AIStoreSpec) HasAzureConfig() bool {
	var azureEnvVars = []string{
		azureStorageAccount,
		azureStorageKey,
		aisAzureURL,
	}
	for _, env := range s.TargetSpec.Env {
		for _, key := range azureEnvVars {
			if env.Name == key {
				return true
			}
		}
	}
	return false
}

func (s *AIStoreSpec) isProviderInConf(provider string) bool {
	if backend := s.GetBackendConfig(); backend != nil {
		_, exists := backend[provider]
		return exists
	}
	return false
}

func (s *AIStoreSpec) GetBackendConfig() map[string]Empty {
	if s.ConfigToUpdate == nil || s.ConfigToUpdate.Backend == nil {
		return nil
	}
	return *s.ConfigToUpdate.Backend
}

func (s *AIStoreSpec) HasCloudBackend() bool {
	return s.hasAWSBackend() || s.HasGCPBackend() || s.HasOCIBackend() || s.hasAzureBackend()
}

func (ais *AIStore) UseHTTPS() bool {
	return ais.Spec.ConfigToUpdate != nil && ais.Spec.ConfigToUpdate.Net != nil && ais.Spec.ConfigToUpdate.Net.HTTP != nil && ais.Spec.ConfigToUpdate.Net.HTTP.UseHTTPS != nil && *ais.Spec.ConfigToUpdate.Net.HTTP.UseHTTPS
}

// HasTLSEnabled returns true if any TLS configuration is specified
func (ais *AIStore) HasTLSEnabled() bool {
	return ais.Spec.TLS != nil
}

// NodeJoinSecretName returns the configured node-join credential Secret name, or nil if unset.
func (s *AIStoreSpec) NodeJoinSecretName() *string {
	if s.NodeJoin == nil {
		return nil
	}
	return s.NodeJoin.SecretName
}

// GetTLSCertificate returns the TLS certificate config if present
func (ais *AIStore) GetTLSCertificate() *TLSCertificateConfig {
	if ais.Spec.TLS != nil {
		return ais.Spec.TLS.Certificate
	}
	return nil
}

// GetAdditionalDNSNames returns the extra DNS names of the certificate, or nil if c is nil.
func (c *TLSCertificateConfig) GetAdditionalDNSNames() []string {
	if c == nil {
		return nil
	}
	return c.AdditionalDNSNames
}

func (ais *AIStore) UseTLSSecret() bool {
	return ais.Spec.TLS != nil && ais.Spec.TLS.SecretName != nil && *ais.Spec.TLS.SecretName != ""
}

func (ais *AIStore) UseTLSCertificate() bool {
	certConfig := ais.GetTLSCertificate()
	if certConfig == nil {
		return false
	}
	return certConfig.Mode != TLSCertificateModeCSI
}

func (ais *AIStore) UseTLSCSI() bool {
	certConfig := ais.GetTLSCertificate()
	if certConfig == nil {
		return false
	}
	return certConfig.Mode == TLSCertificateModeCSI
}

// UsePublicTLS returns true if the spec defines a public network certificate to mount.
func (ais *AIStore) UsePublicTLS() bool {
	return ais.UsePublicTLSCSI() || ais.GetPublicTLSSecretName() != ""
}

// UsePublicTLSCertificate returns true if cert-manager writes the public network certificate to a secret
func (ais *AIStore) UsePublicTLSCertificate() bool {
	certConfig := ais.GetPublicTLSCertificate()
	if certConfig == nil {
		return false
	}
	return certConfig.Mode != TLSCertificateModeCSI
}

// UsePublicTLSCSI returns true if the cert-manager CSI driver delivers the public network certificate
func (ais *AIStore) UsePublicTLSCSI() bool {
	certConfig := ais.GetPublicTLSCertificate()
	if certConfig == nil {
		return false
	}
	return certConfig.Mode == TLSCertificateModeCSI
}

// GetPublicTLSSecretName returns the secret holding the public network certificate
func (ais *AIStore) GetPublicTLSSecretName() string {
	if ais.Spec.TLS == nil || ais.Spec.TLS.Public == nil {
		return ""
	}
	if ais.UsePublicTLSCertificate() {
		// Secret name is fixed if using operator-controlled certificate
		return fmt.Sprintf("%s-tls-pub", ais.Name)
	}
	if secretName := ais.Spec.TLS.Public.SecretName; secretName != nil && *secretName != "" {
		return *secretName
	}
	return ""
}

// GetPublicTLSCertificate returns the public network certificate config if present
func (ais *AIStore) GetPublicTLSCertificate() *TLSCertificateConfig {
	if ais.Spec.TLS == nil || ais.Spec.TLS.Public == nil {
		return nil
	}
	return ais.Spec.TLS.Public.Certificate
}

// GetPublicTLSServerName returns the name AIS serves the public certificate under
func (ais *AIStore) GetPublicTLSServerName() string {
	if ais.Spec.TLS == nil || ais.Spec.TLS.Public == nil {
		return ""
	}
	return ais.Spec.TLS.Public.ServerName
}

func (ais *AIStore) GetTLSSecretName() string {
	if ais.UseTLSSecret() {
		return *ais.Spec.TLS.SecretName
	}
	if ais.UseTLSCertificate() {
		return fmt.Sprintf("%s-tls", ais.Name)
	}
	return ""
}

func (ais *AIStore) GetAPIMode() string {
	if ais.Spec.APIMode != nil {
		return *ais.Spec.APIMode
	}
	return ""
}

func (ais *AIStore) MaxLogTotal() *SizeIEC {
	if ais.Spec.ConfigToUpdate == nil || ais.Spec.ConfigToUpdate.Log == nil {
		return nil
	}
	return ais.Spec.ConfigToUpdate.Log.MaxTotal
}

func (ais *AIStore) GetAuthProfileRef() *AuthProfileRef {
	if ais.Spec.Auth == nil {
		return nil
	}
	return ais.Spec.Auth.ProfileRef
}

// TokenAudience returns the audience identifying this cluster in the tokens the operator obtains for it.
func (ais *AIStore) TokenAudience() string {
	return ais.NamespacedName().String()
}

func (s *DaemonSpec) autoScaleMaxUnavailable() int32 {
	if s.AutoScaleConf == nil || s.AutoScaleConf.MaxUnavailable == nil {
		return 0
	}
	return *s.AutoScaleConf.MaxUnavailable
}

// RetainOnScaleDown reports whether targets should be retained (put into
// maintenance mode) instead of decommissioned on scale down.
func (t *TargetSpec) RetainOnScaleDown() bool {
	return t.ScaleDownMode == ScaleDownModeRetain
}

// RebalanceOnScaleDown reports whether target scale-down rebalances the data of each outgoing target onto the
// remaining targets.
func (t *TargetSpec) RebalanceOnScaleDown() bool {
	return t.ScaleDownMode != ScaleDownModeRetain && t.ScaleDownMode != ScaleDownModeDiscard
}

// SafeDecommissionOnScaleDown reports whether targets use the safe_decommission scale-down mode.
func (t *TargetSpec) SafeDecommissionOnScaleDown() bool {
	return t.ScaleDownMode == ScaleDownModeSafeDecommission
}

// +kubebuilder:object:root=true

// AIStoreList contains a list of AIStore
type AIStoreList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []AIStore `json:"items"`
}
