/*
 * Copyright (c) 2026, NVIDIA CORPORATION. All rights reserved.
 */

// Package v1beta1 contains admission webhooks for the ais.nvidia.com/v1beta1 API group.
package v1beta1

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"

	aisapc "github.com/NVIDIA/aistore/api/apc"
	authv1alpha1 "github.com/ais-operator/api/aisauth/v1alpha1"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	"github.com/ais-operator/internal/resources/aistore/cmn"
	"github.com/ais-operator/internal/resources/aistore/proxy"
	webhookcmn "github.com/ais-operator/internal/webhook"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	"github.com/go-test/deep"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/validation/field"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

const stateStorageDocURL = "https://github.com/NVIDIA/ais-k8s/blob/main/docs/state_storage.md#hostpath-and-pod-derived-node-ids"

// webhooklog is for logging in this package.
var webhooklog = logf.Log.WithName("aistore-resource")

// +kubebuilder:object:generate=false

// AIStoreWebhook validates AIStore resources on admission.
type AIStoreWebhook struct {
	Client client.Client
}

// change verbs to "verbs=create;update;delete" if you want to enable deletion validation.
// +kubebuilder:webhook:path=/validate-ais-nvidia-com-v1beta1-aistore,mutating=false,failurePolicy=fail,sideEffects=None,groups=ais.nvidia.com,resources=aistores,verbs=create;update,versions=v1beta1,name=vaistore.kb.io,admissionReviewVersions={v1,v1beta1}
// +kubebuilder:rbac:groups=authorization.k8s.io,resources=subjectaccessreviews,verbs=create

var _ admission.Validator[*aisv1.AIStore] = &AIStoreWebhook{}

// ValidateCreate implements admission.Validator.
func (aisw *AIStoreWebhook) ValidateCreate(ctx context.Context, ais *aisv1.AIStore) (admission.Warnings, error) {
	webhooklog.WithValues("name", ais.Name, "namespace", ais.Namespace).Info("Validate create")
	if err := validatePodDerivedNodeIDsValue(ais); err != nil {
		return nil, err
	}
	warnings, err := aisw.validateSpec(ctx, nil, ais)
	if err != nil {
		return warnings, err
	}
	return append(warnings, hostPathStateWarnings(ais)...), nil
}

// ValidateUpdate implements admission.Validator.
func (aisw *AIStoreWebhook) ValidateUpdate(ctx context.Context, prev, ais *aisv1.AIStore) (admission.Warnings, error) {
	webhooklog.WithValues("name", ais.Name, "namespace", ais.Namespace).Info("Validate update")
	if err := validatePodDerivedNodeIDsValue(ais); err != nil {
		return nil, err
	}
	// Runs first because the proxy and target update checks modify prev.
	if err := validateShutdownUpdate(prev, ais); err != nil {
		return nil, err
	}
	warnings, err := aisw.validateSpec(ctx, prev, ais)
	if err != nil {
		return warnings, err
	}

	if err := aisw.validateProxyServiceOwnership(ctx, prev, ais); err != nil {
		return warnings, err
	}

	// TODO: better validation, maybe using AIS IterFields?
	err = validateProxyUpdate(prev, ais)
	if err != nil {
		return warnings, err
	}
	// same
	err = validateTargetUpdate(prev, ais)
	if err != nil {
		return warnings, err
	}

	if storageErr := validateStateStorageUpdate(prev, ais); storageErr != nil {
		return warnings, storageErr
	}

	if idErr := validatePodDerivedNodeIDsUpdate(prev, ais); idErr != nil {
		return warnings, idErr
	}
	return warnings, nil
}

// ValidateDelete implements admission.Validator.
func (*AIStoreWebhook) ValidateDelete(_ context.Context, ais *aisv1.AIStore) (admission.Warnings, error) {
	webhooklog.WithValues("name", ais.Name, "namespace", ais.Namespace).Info("Validate delete")
	return nil, nil
}

// validateSpec runs the spec-only validations defined on the AIStore type along with
// webhook-only validations that require admission or cluster context.
func (aisw *AIStoreWebhook) validateSpec(ctx context.Context, prev, ais *aisv1.AIStore) (admission.Warnings, error) {
	// Writes with no changes must not invalidate the spec so the operator can still patch finalizers and annotations.
	if prev != nil && equality.Semantic.DeepEqual(&prev.Spec, &ais.Spec) {
		warnings, _ := ais.ValidateSpec(ctx)
		return warnings, nil
	}

	if err := validateDeprecatedStateStorage(ais); err != nil {
		return nil, err
	}

	if err := validateShutdownStateStorage(prev, ais); err != nil {
		return nil, err
	}

	if err := validateCertConfigDNSNames(prev, ais); err != nil {
		return nil, err
	}

	if err := validatePublicServerName(ais); err != nil {
		return nil, err
	}

	allWarnings, err := ais.ValidateSpec(ctx)
	if err != nil {
		return allWarnings, err
	}

	if err = aisw.validatePrivilegedAccess(ctx, ais); err != nil {
		return allWarnings, err
	}

	warnings, err := aisw.verifyNodesAvailable(ctx, ais, aisapc.Proxy)
	if err != nil {
		return allWarnings, err
	}
	allWarnings = append(allWarnings, warnings...)

	warnings, err = aisw.verifyNodesAvailable(ctx, ais, aisapc.Target)
	if err != nil {
		return allWarnings, err
	}
	allWarnings = append(allWarnings, warnings...)

	err = aisw.verifyRequiredStorageClasses(ctx, ais)
	if err != nil {
		return allWarnings, err
	}

	err = validateRequiredAudiences(ais)
	if err != nil {
		return allWarnings, err
	}

	err = aisw.validateSecretRefs(ctx, ais)
	if err != nil {
		return allWarnings, err
	}
	if err = aisw.validateTLSSecretOwnership(ctx, ais); err != nil {
		return allWarnings, err
	}

	err = aisw.validateAuthProfile(ctx, ais)
	return allWarnings, err
}

func (aisw *AIStoreWebhook) validateTLSSecretOwnership(ctx context.Context, ais *aisv1.AIStore) error {
	for _, ref := range []struct {
		enabled bool
		cert    *certmanagerv1.Certificate
		secret  string
		path    *field.Path
	}{
		{ais.UseTLSCertificate(), cmn.TLSCertificate(ais), ais.GetTLSSecretName(), field.NewPath("spec", "tls", "certificate")},
		{ais.UsePublicTLSCertificate(), cmn.PublicTLSCertificate(ais), ais.GetPublicTLSSecretName(), field.NewPath("spec", "tls", "public", "certificate")},
	} {
		if !ref.enabled {
			continue
		}
		fieldErr, err := webhookcmn.ValidateCertificateSecret(ctx, aisw.Client, ais, ref.cert, ref.secret, ref.path)
		if err != nil {
			return err
		}
		if fieldErr != nil {
			return apiInvalidError(ais, fieldErr)
		}
	}
	return nil
}

// secretRef pairs a referenced Secret name with the spec field that names it.
type secretRef struct {
	path *field.Path
	name string
}

// userSecretRefs lists the user-provided Secrets that the spec references in the AIStore namespace.
// Each Secret appears once, under the first field that names it.
func userSecretRefs(ais *aisv1.AIStore) []secretRef {
	candidates := append(namedSecretRefs(ais), envSecretRefs(ais)...)
	refs := make([]secretRef, 0, len(candidates))
	// Reviewing a name once keeps a Secret that many fields share from costing an API call each.
	seen := make(map[string]bool)
	for _, ref := range candidates {
		if ref.name == "" || seen[ref.name] {
			continue
		}
		seen[ref.name] = true
		refs = append(refs, ref)
	}
	return refs
}

// namedSecretRefs lists the Secrets that a spec field names directly.
func namedSecretRefs(ais *aisv1.AIStore) []secretRef {
	specPath := field.NewPath("spec")
	refs := make([]secretRef, 0, 11+len(ais.Spec.ImagePullSecrets))
	add := func(path *field.Path, name *string) {
		if name != nil {
			refs = append(refs, secretRef{path: path, name: *name})
		}
	}
	add(specPath.Child("backend", "gcp", "secretName"), ais.Spec.Backend.GCPSecretName())
	add(specPath.Child("backend", "aws", "secretName"), ais.Spec.Backend.AWSSecretName())
	add(specPath.Child("backend", "oci", "secretName"), ais.Spec.Backend.OCISecretName())
	add(specPath.Child("gcpSecretName"), ais.Spec.GCPSecretName) //nolint:staticcheck // deprecated option still applies
	add(specPath.Child("awsSecretName"), ais.Spec.AWSSecretName) //nolint:staticcheck // deprecated option still applies
	add(specPath.Child("ociSecretName"), ais.Spec.OCISecretName) //nolint:staticcheck // deprecated option still applies
	add(specPath.Child("tracingTokenSecretName"), ais.Spec.TracingTokenSecretName)
	add(specPath.Child("nodeJoin", "secretName"), ais.Spec.NodeJoinSecretName())
	add(specPath.Child("authNSecretName"), ais.Spec.AuthNSecretName)
	if ais.Spec.TLS != nil {
		add(specPath.Child("tls", "secretName"), ais.Spec.TLS.SecretName)
		if ais.Spec.TLS.Public != nil {
			add(specPath.Child("tls", "public", "secretName"), ais.Spec.TLS.Public.SecretName)
		}
	}
	pullPath := specPath.Child("imagePullSecrets")
	for i := range ais.Spec.ImagePullSecrets {
		add(pullPath.Index(i).Child("name"), &ais.Spec.ImagePullSecrets[i].Name)
	}
	return refs
}

// envSecretRefs lists the Secrets that a container environment variable sources its value from.
func envSecretRefs(ais *aisv1.AIStore) []secretRef {
	specPath := field.NewPath("spec")
	var refs []secretRef
	addEnv := func(path *field.Path, env []corev1.EnvVar) {
		for i := range env {
			if src := env[i].ValueFrom; src != nil && src.SecretKeyRef != nil {
				refs = append(refs, secretRef{
					path: path.Index(i).Child("valueFrom", "secretKeyRef", "name"),
					name: src.SecretKeyRef.Name,
				})
			}
		}
	}
	addEnv(specPath.Child("proxySpec", "env"), ais.Spec.ProxySpec.Env)
	addEnv(specPath.Child("targetSpec", "env"), ais.Spec.TargetSpec.Env)
	if ais.Spec.AdminClient != nil {
		addEnv(specPath.Child("adminClient", "env"), ais.Spec.AdminClient.Env)
	}
	return refs
}

// validateSecretRefs checks the editor has access to every user-provided Secret the spec references.
func (aisw *AIStoreWebhook) validateSecretRefs(ctx context.Context, ais *aisv1.AIStore) error {
	for _, ref := range userSecretRefs(ais) {
		err := aisw.authorize(ctx, ais, "get", ref.path, &authorizationv1.ResourceAttributes{
			Resource:  "secrets",
			Namespace: ais.Namespace,
			Name:      ref.name,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// requiredAudiencesPath locates auth.required_claims.aud in an AIStore spec.
func requiredAudiencesPath() *field.Path {
	return field.NewPath("spec", "configToUpdate", "auth", "required_claims", "aud")
}

// isClusterAudience reports whether aud has the <namespace>/<name> form the operator uses to
// identify an AIStore cluster.
func isClusterAudience(aud string) bool {
	ns, name, found := strings.Cut(aud, "/")
	return found && len(validation.IsDNS1123Label(ns)) == 0 && len(validation.IsDNS1123Subdomain(name)) == 0
}

// validateRequiredAudiences rejects an audience that could potentially identify an AIStore cluster
// other than this one.
func validateRequiredAudiences(ais *aisv1.AIStore) error {
	own := ais.TokenAudience()
	for i, aud := range ais.Spec.ConfigToUpdate.RequiredAudiences() {
		if aud == own || !isClusterAudience(aud) {
			continue
		}
		return apiInvalidError(ais, field.Invalid(requiredAudiencesPath().Index(i), aud,
			fmt.Sprintf("an audience in <namespace>/<name> form identifies an AIStore cluster. Only %q is allowed", own)))
	}
	return nil
}

// validateAuthProfile fetches and validates the referenced authentication profile
func (aisw *AIStoreWebhook) validateAuthProfile(ctx context.Context, ais *aisv1.AIStore) error {
	profRefPath := field.NewPath("spec", "auth", "profileRef")
	ref := ais.GetAuthProfileRef()
	if ref == nil {
		return nil
	}
	if err := aisw.validateAuthProfileRef(ctx, ais, profRefPath, ref.Name); err != nil {
		return err
	}
	prof, err := aisw.getAuthProfile(ctx, ais, profRefPath, ref.Name)
	if err != nil {
		return err
	}
	return validateTokenExchangeAud(ais, prof)
}

// validateAuthProfileRef checks the editor has access to the referenced spec.auth.profileRef
func (aisw *AIStoreWebhook) validateAuthProfileRef(ctx context.Context, ais *aisv1.AIStore, path *field.Path, refName string) error {
	// Requires "use" on the referenced AIStoreAuthProfile
	return aisw.authorize(ctx, ais, "use", path,
		&authorizationv1.ResourceAttributes{
			Group:    authv1alpha1.GroupVersion.Group,
			Version:  authv1alpha1.GroupVersion.Version,
			Resource: "aistoreauthprofiles",
			Name:     refName,
		})
}

// getAuthProfile fetches the referenced AIStoreAuthProfile using operator permissions
func (aisw *AIStoreWebhook) getAuthProfile(ctx context.Context, ais *aisv1.AIStore, path *field.Path, refName string) (*authv1alpha1.AIStoreAuthProfile, error) {
	prof := &authv1alpha1.AIStoreAuthProfile{}
	if err := aisw.Client.Get(ctx, client.ObjectKey{Name: refName}, prof); err != nil {
		if apierrors.IsNotFound(err) {
			apiErr := field.Invalid(path, refName, "referenced AIStoreAuthProfile does not exist")
			return nil, apiInvalidError(ais, apiErr)
		}
		return nil, apierrors.NewInternalError(
			fmt.Errorf("checking AIStoreAuthProfile %q: %w", refName, err),
		)
	}
	return prof, nil
}

// validateTokenExchangeAud requires the cluster's own token audience in auth.required_claims.aud
// when the referenced profile uses token exchange.
func validateTokenExchangeAud(ais *aisv1.AIStore, prof *authv1alpha1.AIStoreAuthProfile) error {
	if prof.Spec.TokenExchange == nil {
		return nil
	}
	// AIS only validates the claim when at least one audience is listed
	required := ais.Spec.ConfigToUpdate.RequiredAudiences()
	if len(required) == 0 {
		return nil
	}
	if slices.Contains(required, ais.TokenAudience()) {
		return nil
	}
	apiErr := field.Invalid(requiredAudiencesPath(), required, fmt.Sprintf(
		"must include %q when the referenced AIStoreAuthProfile uses token exchange", ais.TokenAudience()))
	return apiInvalidError(ais, apiErr)
}

func (aisw *AIStoreWebhook) authorize(
	ctx context.Context,
	ais *aisv1.AIStore,
	verb string,
	path *field.Path,
	attrs *authorizationv1.ResourceAttributes,
) error {
	fieldErr, err := webhookcmn.Authorize(ctx, aisw.Client, verb, path, attrs)
	if err != nil || fieldErr == nil {
		return err
	}
	return apiInvalidError(ais, fieldErr)
}

// allowDaemonSpecUpdates copies fields from `ais` onto `prev` that are allowed
// to change on an existing cluster. Any field not copied here will cause the
// update to be rejected if it differs from the previous value.
func allowDaemonSpecUpdates(prev, spec *aisv1.DaemonSpec) {
	prev.Size = spec.Size
	prev.Annotations = spec.Annotations
	prev.Labels = spec.Labels
	prev.Env = spec.Env
	prev.Resources = spec.Resources
	prev.SecurityContext = spec.SecurityContext
	prev.AISContainerSecurityContext = spec.AISContainerSecurityContext
	prev.AutoScaleConf = spec.AutoScaleConf
	prev.PVCRetentionPolicy = spec.PVCRetentionPolicy
	prev.Probes = spec.Probes
	prev.Tolerations = spec.Tolerations
	if spec.ServicePort == nil { //nolint:staticcheck // clearing the deprecated option must be allowed
		prev.ServicePort = nil //nolint:staticcheck // clearing the deprecated option must be allowed
	}
	// Keep transitions restricted here; proxies can enable external access separately.
	if prev.ExternalAccess != nil && spec.ExternalAccess != nil {
		ea := *spec.ExternalAccess
		ea.DNS = allowExternalDNSUpdates(prev.ExternalAccess.DNS, spec.ExternalAccess.DNS)
		prev.ExternalAccess = &ea
	}
}

// allowExternalDNSUpdates keeps the published domain fixed, since running targets only pick up a new
// public hostname on restart.
func allowExternalDNSUpdates(prev, spec *aisv1.ExternalDNSSpec) *aisv1.ExternalDNSSpec {
	if prev == nil || spec == nil {
		return prev
	}
	dns := *prev
	dns.ExternalDNSAnnotation = spec.ExternalDNSAnnotation
	return &dns
}

// syncProxyPortUpdates copies proxy port fields whose port number is unchanged once defaults are
// applied, so an existing cluster can drop port fields that already match the defaults.
func syncProxyPortUpdates(prev, ais *aisv1.AIStore) {
	prevSpec, spec := &prev.Spec.ProxySpec.ServiceSpec, &ais.Spec.ProxySpec.ServiceSpec
	if samePort(prev.ProxyPublicPort(), ais.ProxyPublicPort()) {
		prevSpec.PublicPort = spec.PublicPort
	}
	if samePort(prev.ProxyIntraControlPort(), ais.ProxyIntraControlPort()) {
		prevSpec.IntraControlPort = spec.IntraControlPort
	}
	if samePort(prev.ProxyIntraDataPort(), ais.ProxyIntraDataPort()) {
		prevSpec.IntraDataPort = spec.IntraDataPort
	}
}

// syncTargetPortUpdates copies target port fields whose port number is unchanged once defaults are
// applied, so an existing cluster can drop port fields that already match the defaults.
func syncTargetPortUpdates(prev, ais *aisv1.AIStore) {
	prevSpec, spec := &prev.Spec.TargetSpec.ServiceSpec, &ais.Spec.TargetSpec.ServiceSpec
	if samePort(prev.TargetPublicPort(), ais.TargetPublicPort()) {
		prevSpec.PublicPort = spec.PublicPort
	}
	if samePort(prev.TargetIntraControlPort(), ais.TargetIntraControlPort()) {
		prevSpec.IntraControlPort = spec.IntraControlPort
	}
	if samePort(prev.TargetIntraDataPort(), ais.TargetIntraDataPort()) {
		prevSpec.IntraDataPort = spec.IntraDataPort
	}
}

func samePort(a, b intstr.IntOrString) bool {
	return a.IntValue() == b.IntValue()
}

// syncEffectiveStateStorage copies the state storage options from ais onto prev when both specs
// configure the same storage, so a deprecated option can move to spec.stateStorage.
func syncEffectiveStateStorage(prev, ais *aisv1.AIStore) {
	prevSpec, spec := &prev.Spec, &ais.Spec
	if !equality.Semantic.DeepEqual(prevSpec.StateStoragePVCStorageClass(), spec.StateStoragePVCStorageClass()) ||
		!equality.Semantic.DeepEqual(prevSpec.StateStorageHostPathPrefix(), spec.StateStorageHostPathPrefix()) ||
		prevSpec.UsesStateEmptyDir() != spec.UsesStateEmptyDir() {
		return
	}
	//nolint:staticcheck // moving the deprecated options must be allowed
	prevSpec.StateStorage, prevSpec.StateStorageClass, prevSpec.HostpathPrefix = spec.StateStorage, spec.StateStorageClass, spec.HostpathPrefix
}

// syncEffectiveSpec copies fields from ais onto prev when the change leaves the effective spec
// unchanged, so a comparison of prev and ais reports only changes in effect.
func syncEffectiveSpec(prev, ais *aisv1.AIStore) {
	syncProxyPortUpdates(prev, ais)
	syncTargetPortUpdates(prev, ais)
	syncEffectiveStateStorage(prev, ais)
}

// validateProxyServiceOwnership rejects enabling external access over a non-owned Service.
func (aisw *AIStoreWebhook) validateProxyServiceOwnership(ctx context.Context, prev, ais *aisv1.AIStore) error {
	if prev.ProxyExternalAccessEnabled() || !ais.ProxyExternalAccessEnabled() {
		return nil
	}
	name := proxy.LoadBalancerSVCNSName(ais)
	svc := &corev1.Service{}
	if err := aisw.Client.Get(ctx, name, svc); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return apierrors.NewInternalError(fmt.Errorf("checking proxy LoadBalancer Service %q: %w", name.String(), err))
	}
	if !metav1.IsControlledBy(svc, ais) {
		return apiInvalidError(ais, field.Forbidden(field.NewPath("spec", "proxySpec", "externalAccess"),
			fmt.Sprintf("Service %q exists but is not controlled by this AIStore; migrate or remove it before enabling proxy external access", name.String())))
	}
	return nil
}

func validateProxyUpdate(prev, ais *aisv1.AIStore) error {
	allowDaemonSpecUpdates(&prev.Spec.ProxySpec, &ais.Spec.ProxySpec)
	// Proxy public addresses do not depend on the shared LoadBalancer.
	if prev.Spec.ProxySpec.ExternalAccess == nil {
		prev.Spec.ProxySpec.ExternalAccess = ais.Spec.ProxySpec.ExternalAccess
	}
	syncEffectiveSpec(prev, ais)
	if !equality.Semantic.DeepEqual(ais.Spec.ProxySpec, prev.Spec.ProxySpec) {
		diff := deep.Equal(ais.Spec.ProxySpec, prev.Spec.ProxySpec)
		webhooklog.Info(fmt.Sprintf("Differences found in proxy spec: [%s]", strings.Join(diff, ", ")))
		return errCannotUpdateSpec("proxySpec", diff...)
	}
	return nil
}

func validateTargetUpdate(prev, ais *aisv1.AIStore) error {
	allowDaemonSpecUpdates(&prev.Spec.TargetSpec.DaemonSpec, &ais.Spec.TargetSpec.DaemonSpec)
	syncEffectiveSpec(prev, ais)
	prev.Spec.TargetSpec.PodDisruptionBudget = ais.Spec.TargetSpec.PodDisruptionBudget
	prev.Spec.TargetSpec.ScaleDownMode = ais.Spec.TargetSpec.ScaleDownMode
	if !equality.Semantic.DeepEqual(ais.Spec.TargetSpec, prev.Spec.TargetSpec) {
		diff := deep.Equal(ais.Spec.TargetSpec, prev.Spec.TargetSpec)
		webhooklog.Info(fmt.Sprintf("Differences found in target spec: [%s]", strings.Join(diff, ", ")))
		return errCannotUpdateSpec("targetSpec", diff...)
	}
	return nil
}

func (aisw *AIStoreWebhook) verifyNodesAvailable(ctx context.Context, ais *aisv1.AIStore, daeType string) (admission.Warnings, error) {
	var (
		requiredSize int
		nodeSelector map[string]string
		nodes        = &corev1.NodeList{}
	)
	switch daeType {
	case aisapc.Proxy:
		requiredSize = int(ais.GetProxySize())
		nodeSelector = ais.Spec.ProxySpec.NodeSelector
	case aisapc.Target:
		if ais.AllowTargetSharedNodes() {
			return nil, nil
		}
		requiredSize = int(ais.GetTargetSize())
		nodeSelector = ais.Spec.TargetSpec.NodeSelector
	default:
		return nil, fmt.Errorf("invalid daemon type: %s", daeType)
	}

	// Check that desired nodes matching this selector does not exceed available K8s cluster nodes
	err := aisw.Client.List(ctx, nodes, &client.ListOptions{LabelSelector: labels.SelectorFromSet(nodeSelector)})
	if err != nil {
		return nil, err
	}
	if len(nodes.Items) >= requiredSize {
		return nil, nil
	}
	return admission.Warnings{
		fmt.Sprintf("spec for AIS %s requires more K8s nodes matching the given selector: expected '%d' but found '%d'", daeType, requiredSize, len(nodes.Items)),
	}, nil
}

// Ensure all storage classes requested by the AIS resource are available in the cluster
func (aisw *AIStoreWebhook) verifyRequiredStorageClasses(ctx context.Context, ais *aisv1.AIStore) error {
	requiredClass := ais.Spec.StateStoragePVCStorageClass()
	if requiredClass == nil {
		return nil
	}
	err := aisw.Client.Get(ctx, client.ObjectKey{Name: *requiredClass}, &storagev1.StorageClass{})
	if apierrors.IsNotFound(err) {
		return fmt.Errorf("required storage class '%s' not found", *requiredClass)
	}
	return err
}

// validateDeprecatedStateStorage rejects the state storage options that were replaced by
// spec.stateStorage.
func validateDeprecatedStateStorage(ais *aisv1.AIStore) error {
	if msgs := ais.Spec.DeprecatedStateStorageMessages(); len(msgs) > 0 {
		return errors.New(strings.Join(msgs, "; "))
	}
	return nil
}

var (
	certificateDNSNamesPath       = field.NewPath("spec", "tls", "certificate", "additionalDNSNames")
	publicCertificateDNSNamesPath = field.NewPath("spec", "tls", "public", "certificate", "additionalDNSNames")
	publicServerNamePath          = field.NewPath("spec", "tls", "public", "serverName")
)

// validateCertConfigDNSNames rejects invalid DNS names in the certificate configs that prev does not already list.
func validateCertConfigDNSNames(prev, ais *aisv1.AIStore) error {
	if prev == nil {
		prev = &aisv1.AIStore{}
	}
	allErrs := validateAddedDNSNames(certificateDNSNamesPath,
		prev.GetTLSCertificate().GetAdditionalDNSNames(),
		ais.GetTLSCertificate().GetAdditionalDNSNames())
	allErrs = append(allErrs, validateAddedDNSNames(publicCertificateDNSNamesPath,
		prev.GetPublicTLSCertificate().GetAdditionalDNSNames(),
		ais.GetPublicTLSCertificate().GetAdditionalDNSNames())...)
	if len(allErrs) == 0 {
		return nil
	}
	return apiInvalidError(ais, allErrs...)
}

// validatePublicServerName rejects a public serverName that is not a plain DNS name.
func validatePublicServerName(ais *aisv1.AIStore) error {
	name := ais.GetPublicTLSServerName()
	if name == "" {
		return nil
	}
	if err := validateDNSName(publicServerNamePath, name, false); err != nil {
		return apiInvalidError(ais, err)
	}
	return nil
}

// validateAddedDNSNames validates the names in current that are absent from prev.
func validateAddedDNSNames(path *field.Path, prev, current []string) field.ErrorList {
	var allErrs field.ErrorList
	for i, name := range current {
		if slices.Contains(prev, name) {
			continue
		}
		if err := validateDNSName(path.Index(i), name, true); err != nil {
			allErrs = append(allErrs, err)
		}
	}
	return allErrs
}

// validateDNSName accepts a DNS name, prefixed by a single "*." wildcard label only if allowWildcard is set.
// IP addresses are rejected: a certificate needs them as IP SANs, not DNS SANs.
func validateDNSName(path *field.Path, name string, allowWildcard bool) *field.Error {
	host := name
	if allowWildcard {
		host = strings.TrimPrefix(host, "*.")
	}
	host = strings.ToLower(host)
	if net.ParseIP(host) != nil {
		return field.Invalid(path, name, "must be a DNS name, not an IP address")
	}
	if problems := validation.IsDNS1123Subdomain(host); len(problems) > 0 {
		return field.Invalid(path, name, strings.Join(problems, "; "))
	}
	return nil
}

func validateStateStorageUpdate(prev, ais *aisv1.AIStore) error {
	// We can't change volumeClaimTemplates in the statefulset, and therefore can't migrate to a state storage PVC
	// or change the storage class of an existing PVC. However, we can migrate to and from other storage methods.
	if !equality.Semantic.DeepEqual(ais.Spec.StateStoragePVCStorageClass(), prev.Spec.StateStoragePVCStorageClass()) && ais.Spec.StateStoragePVCStorageClass() != nil {
		return errCannotUpdateSpec("stateStorage.pvc.storageClass")
	}
	return nil
}

// validateShutdownUpdate rejects spec changes other than shutdownCluster and the cleanup options
// while the cluster is shut down or shutting down.
func validateShutdownUpdate(prev, ais *aisv1.AIStore) error {
	if !prev.ShouldBeShutdown() && !ais.ShouldBeShutdown() &&
		!prev.HasState(aisv1.ClusterShuttingDown) && !prev.HasState(aisv1.ClusterShutdown) {
		return nil
	}
	// Changes made now apply only on resume, which scales up without the normal scale-down.
	prevCopy, newCopy := prev.DeepCopy(), ais.DeepCopy()
	syncEffectiveSpec(prevCopy, newCopy)
	prevSpec, newSpec := &prevCopy.Spec, &newCopy.Spec
	for _, spec := range []*aisv1.AIStoreSpec{prevSpec, newSpec} {
		spec.ShutdownCluster, spec.CleanupMetadata, spec.CleanupData = nil, nil, nil
	}
	if equality.Semantic.DeepEqual(prevSpec, newSpec) {
		return nil
	}
	diff := deep.Equal(newSpec, prevSpec)
	return fmt.Errorf("only shutdownCluster, cleanupMetadata, and cleanupData can change while shutdownCluster is true "+
		"or the cluster is shutting down or shut down; set shutdownCluster to false in its own update and wait for the cluster to resume before other changes, "+
		"diff: [%s]", strings.Join(diff, ", "))
}

func validatePodDerivedNodeIDsValue(ais *aisv1.AIStore) error {
	value, ok := ais.Annotations[cmn.PodDerivedNodeIDsAnnotation]
	if !ok || value == "true" {
		return nil
	}
	return fmt.Errorf("annotation %q must be \"true\" when set, got %q", cmn.PodDerivedNodeIDsAnnotation, value)
}

// validateShutdownStateStorage rejects turning on shutdownCluster with emptyDir or hostPath state storage.
func validateShutdownStateStorage(prev, ais *aisv1.AIStore) error {
	if !ais.ShouldBeShutdown() || (prev != nil && prev.ShouldBeShutdown()) {
		return nil
	}
	if ais.Spec.UsesStateEmptyDir() || ais.Spec.UsesStateHostPath() {
		return errors.New("shutdownCluster cannot be enabled with emptyDir or hostPath state storage; use stateStorage.pvc")
	}
	return nil
}

// hostPathStateWarnings warns when a new cluster gets pod-derived node IDs while keeping proxy state on the host.
func hostPathStateWarnings(ais *aisv1.AIStore) admission.Warnings {
	if !ais.Spec.UsesStateHostPath() || ais.HasTargetHostPathMount() {
		return nil
	}
	return admission.Warnings{
		"pod-derived node IDs are enabled, so a proxy rescheduled onto leftover hostPath state can fail to start. " +
			"Prefer stateStorage.emptyDir. See " + stateStorageDocURL,
	}
}

// validatePodDerivedNodeIDsUpdate rejects a change of the node ID source after the operator first reconciles the AIStore.
func validatePodDerivedNodeIDsUpdate(prev, ais *aisv1.AIStore) error {
	// The operator records the annotation while the state is still empty.
	if prev.HasState("") || cmn.PodDerivedNodeIDs(prev) == cmn.PodDerivedNodeIDs(ais) {
		return nil
	}
	// Pod-derived IDs are unsupported with hostPath data mounts, so removing the annotation is allowed there.
	if cmn.PodDerivedNodeIDs(prev) && ais.HasTargetHostPathMount() {
		return nil
	}
	return fmt.Errorf("cannot change annotation %q for an existing cluster", cmn.PodDerivedNodeIDsAnnotation)
}

// SetupAIStoreWebhookWithManager registers the AIStore validating webhook with the manager.
func SetupAIStoreWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &aisv1.AIStore{}).
		WithValidator(&AIStoreWebhook{
			Client: mgr.GetClient(),
		}).
		Complete()
}

// errors
func errCannotUpdateSpec(specName string, diff ...string) error {
	if len(diff) > 0 {
		return fmt.Errorf("cannot update spec %q for an existing cluster, diff: [%s]", specName, strings.Join(diff, ", "))
	}
	return fmt.Errorf("cannot update spec %q for an existing cluster", specName)
}

func apiInvalidError(ais *aisv1.AIStore, errs ...*field.Error) *apierrors.StatusError {
	return apierrors.NewInvalid(
		aisv1.GroupVersion.WithKind("AIStore").GroupKind(),
		ais.Name,
		errs,
	)
}
