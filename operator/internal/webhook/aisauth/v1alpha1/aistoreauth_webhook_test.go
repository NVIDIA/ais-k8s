/*
 * Copyright (c) 2026, NVIDIA CORPORATION. All rights reserved.
 */

package v1alpha1

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	aisapc "github.com/NVIDIA/aistore/api/apc"
	authv1alpha1 "github.com/ais-operator/api/aisauth/v1alpha1"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const testNamespace = "ais"

func secretRef(name string) *corev1.LocalObjectReference {
	return &corev1.LocalObjectReference{Name: name}
}

// newValidator builds a validator whose cached client already holds the named Secrets and
// answers every SubjectAccessReview with the given decision.
func newValidator(allowed bool, existing ...string) *AIStoreAuthCustomValidator {
	objs := make([]client.Object, 0, len(existing))
	for _, n := range existing {
		objs = append(objs, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: n}})
	}
	return newValidatorWithObjects(allowed, objs...)
}

func newValidatorWithObjects(allowed bool, objs ...client.Object) *AIStoreAuthCustomValidator {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		panic(err)
	}
	if err := certmanagerv1.AddToScheme(scheme); err != nil {
		panic(err)
	}
	if err := authorizationv1.AddToScheme(scheme); err != nil {
		panic(err)
	}
	b := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(sarInterceptor(allowed)).WithObjects(objs...)
	return &AIStoreAuthCustomValidator{Client: b.Build()}
}

func newAuthN(admin, hmac, rsa *corev1.LocalObjectReference) *authv1alpha1.AIStoreAuth {
	return &authv1alpha1.AIStoreAuth{
		ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: "authn"},
		Spec:       authv1alpha1.AIStoreAuthSpec{AdminSecret: admin, HMACSecret: hmac, RSAPassphraseSecret: rsa},
	}
}

// invalidFields returns the spec field paths named by an Invalid admission error.
func invalidFields(err error) []string {
	statusErr := &apierrors.StatusError{}
	if !errors.As(err, &statusErr) || statusErr.ErrStatus.Details == nil {
		return nil
	}
	fields := make([]string, 0, len(statusErr.ErrStatus.Details.Causes))
	for _, c := range statusErr.ErrStatus.Details.Causes {
		fields = append(fields, c.Field)
	}
	return fields
}

// assertResult admits when wantFields is empty, otherwise requires an Invalid admission error.
func assertResult(t *testing.T, err error, wantFields []string) {
	t.Helper()
	if len(wantFields) == 0 {
		if err != nil {
			t.Fatalf("expected admission, got error: %v", err)
		}
		return
	}
	if !apierrors.IsInvalid(err) {
		t.Fatalf("expected an Invalid error, got %v", err)
	}
	got := invalidFields(err)
	slices.Sort(got)
	want := slices.Clone(wantFields)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("fields: got %v want %v", got, want)
	}
}

func TestValidateSecretRefs(t *testing.T) {
	tests := []struct {
		name             string
		admin, hmac, rsa *corev1.LocalObjectReference
		podAnnotations   map[string]string
		existingSecrets  []string
		denyAccess       bool
		wantFields       []string // empty means the spec is admitted
	}{
		{
			name:            "rsa mode with existing admin and passphrase secrets is admitted",
			admin:           secretRef("admin"),
			rsa:             secretRef("rsa-pass"),
			existingSecrets: []string{"admin", "rsa-pass"},
		},
		{
			name:            "hmac mode with existing admin and signing secrets is admitted",
			admin:           secretRef("admin"),
			hmac:            secretRef("hmac"),
			existingSecrets: []string{"admin", "hmac"},
		},
		{
			name:            "setting both hmac and rsa passphrase secrets is rejected",
			admin:           secretRef("admin"),
			hmac:            secretRef("hmac"),
			rsa:             secretRef("rsa-pass"),
			existingSecrets: []string{"admin", "hmac", "rsa-pass"},
			wantFields:      []string{"spec.rsaPassphraseSecret"},
		},
		{
			name:            "neither signing secret is admitted (external or unprotected RSA key)",
			admin:           secretRef("admin"),
			existingSecrets: []string{"admin"},
		},
		{
			name:            "missing admin secret is rejected",
			admin:           secretRef("admin"),
			hmac:            secretRef("hmac"),
			existingSecrets: []string{"hmac"},
			wantFields:      []string{"spec.adminSecret"},
		},
		{
			name:           "empty-name references are treated as unset and admitted via pod annotations",
			admin:          secretRef(""),
			hmac:           secretRef(""),
			rsa:            secretRef(""),
			podAnnotations: map[string]string{"vault.hashicorp.com/agent-inject": "true"},
		},
		{
			name:       "missing admin and passphrase secrets are reported together",
			admin:      secretRef("admin"),
			rsa:        secretRef("rsa-pass"),
			wantFields: []string{"spec.adminSecret", "spec.rsaPassphraseSecret"},
		},
		{
			name:       "missing admin and HMAC secrets are reported together",
			admin:      secretRef("admin"),
			hmac:       secretRef("hmac"),
			wantFields: []string{"spec.adminSecret", "spec.hmacSecret"},
		},
		{
			name:       "no admin secret and no pod annotations is rejected",
			wantFields: []string{"spec.adminSecret"},
		},
		{
			name:           "empty pod annotations map does not satisfy the admin credential requirement",
			podAnnotations: map[string]string{},
			wantFields:     []string{"spec.adminSecret"},
		},
		{
			name:            "a user without get access to the referenced Secrets is rejected",
			admin:           secretRef("admin"),
			hmac:            secretRef("hmac"),
			existingSecrets: []string{"admin", "hmac"},
			denyAccess:      true,
			wantFields:      []string{"spec.adminSecret", "spec.hmacSecret"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			authn := newAuthN(tc.admin, tc.hmac, tc.rsa)
			if tc.podAnnotations != nil {
				authn.Spec.Deployment.Pod = &authv1alpha1.PodSpec{Annotations: tc.podAnnotations}
			}
			v := newValidator(!tc.denyAccess, tc.existingSecrets...)
			_, err := v.ValidateCreate(authorContext(), authn)
			assertResult(t, err, tc.wantFields)
		})
	}
}

// TestValidateNonCredentialSecretRefs covers the Secret references that are access-reviewed
// but not required to exist, unlike the credential Secrets.
func TestValidateNonCredentialSecretRefs(t *testing.T) {
	tests := []struct {
		name        string
		tls         *authv1alpha1.TLSSpec
		pullSecrets []corev1.LocalObjectReference
		denyAccess  bool
		wantFields  []string // empty means the spec is admitted
	}{
		{
			name:        "empty names are treated as unset and admitted",
			tls:         &authv1alpha1.TLSSpec{SecretName: aisapc.Ptr("")},
			pullSecrets: []corev1.LocalObjectReference{{}},
			denyAccess:  true,
		},
		{
			name: "a cert-manager certificate names no secret and is admitted",
			tls: &authv1alpha1.TLSSpec{Certificate: &authv1alpha1.TLSCertificateConfig{
				IssuerRef: authv1alpha1.CertIssuerRef{Name: "issuer"},
			}},
			denyAccess: true,
		},
		{
			name:        "references the user may get are admitted even though the secrets do not exist",
			tls:         &authv1alpha1.TLSSpec{SecretName: aisapc.Ptr("authn-tls")},
			pullSecrets: []corev1.LocalObjectReference{{Name: "registry-a"}, {Name: "registry-b"}},
		},
		{
			name:        "references the user may not get are rejected together",
			tls:         &authv1alpha1.TLSSpec{SecretName: aisapc.Ptr("authn-tls")},
			pullSecrets: []corev1.LocalObjectReference{{Name: "registry-a"}, {Name: "registry-b"}},
			denyAccess:  true,
			wantFields: []string{
				"spec.tls.secretName",
				"spec.deployment.pod.imagePullSecrets[0].name",
				"spec.deployment.pod.imagePullSecrets[1].name",
			},
		},
		{
			name:        "a name shared with another field is reported once, under that field",
			tls:         &authv1alpha1.TLSSpec{SecretName: aisapc.Ptr("shared")},
			pullSecrets: []corev1.LocalObjectReference{{Name: "shared"}},
			denyAccess:  true,
			wantFields:  []string{"spec.tls.secretName"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// pod annotations carry the admin credentials so that no credential Secret is reviewed
			authn := newAuthN(nil, nil, nil)
			authn.Spec.Deployment.Pod = &authv1alpha1.PodSpec{
				Annotations:      map[string]string{"vault.hashicorp.com/agent-inject": "true"},
				ImagePullSecrets: tc.pullSecrets,
			}
			authn.Spec.TLS = tc.tls
			v := newValidator(!tc.denyAccess)
			_, err := v.ValidateCreate(authorContext(), authn)
			assertResult(t, err, tc.wantFields)
		})
	}
}

func TestValidateCAConfigMapRef(t *testing.T) {
	tests := []struct {
		name         string
		configMap    map[string]string // nil means the ConfigMap does not exist
		noTLS        bool
		denyAccess   bool
		getFails     bool
		wantFields   []string
		wantWarnings int
	}{
		{name: "existing ConfigMap and key is admitted without warning", configMap: map[string]string{"ca.crt": "pem"}},
		{name: "missing ConfigMap is admitted with a warning", wantWarnings: 1},
		{name: "missing key is admitted with a warning", configMap: map[string]string{"other": "pem"}, wantWarnings: 1},
		{name: "empty key is admitted with a warning", configMap: map[string]string{"ca.crt": ""}, wantWarnings: 1},
		{
			name:         "reference without AuthN TLS is admitted with a warning",
			configMap:    map[string]string{"ca.crt": "pem"},
			noTLS:        true,
			wantWarnings: 1,
		},
		{
			name:       "a user without get access is rejected before the ConfigMap is looked up",
			denyAccess: true,
			wantFields: []string{"spec.tls.caConfigMapRef"},
		},
		{name: "failed lookup is rejected", getFails: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// pod annotations carry the admin credentials so that no Secret is reviewed
			authn := newAuthN(nil, nil, nil)
			authn.Spec.Deployment.Pod = &authv1alpha1.PodSpec{Annotations: map[string]string{"vault.hashicorp.com/agent-inject": "true"}}
			authn.Spec.TLS = &authv1alpha1.TLSSpec{CAConfigMapRef: &authv1alpha1.CAConfigMapKeyRef{Name: "authn-ca", Key: "ca.crt"}}
			if !tc.noTLS {
				authn.Spec.TLS.Certificate = &authv1alpha1.TLSCertificateConfig{IssuerRef: authv1alpha1.CertIssuerRef{Name: "issuer"}}
			}
			var objs []client.Object
			if tc.configMap != nil {
				objs = append(objs, &corev1.ConfigMap{
					ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: "authn-ca"},
					Data:       tc.configMap,
				})
			}
			v := newValidatorWithObjects(!tc.denyAccess, objs...)
			if tc.getFails {
				funcs := sarInterceptor(true)
				funcs.Get = func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return errors.New("boom")
				}
				v.Client = fake.NewClientBuilder().WithInterceptorFuncs(funcs).Build()
			}
			warnings, err := v.ValidateCreate(authorContext(), authn)
			if tc.getFails != apierrors.IsInternalError(err) {
				t.Fatalf("internal error: got %v want %t", err, tc.getFails)
			}
			if !tc.getFails {
				assertResult(t, err, tc.wantFields)
			}
			if len(warnings) != tc.wantWarnings {
				t.Fatalf("warnings: got %v want %d", warnings, tc.wantWarnings)
			}
		})
	}
}

func TestWarnIgnoredSecurityContext(t *testing.T) {
	tests := []struct {
		name         string
		container    *corev1.SecurityContext
		pod          *corev1.PodSecurityContext
		wantWarnings int
	}{
		{name: "no securityContext is admitted without warning"},
		{name: "container securityContext warns", container: &corev1.SecurityContext{}, wantWarnings: 1},
		{name: "pod securityContext warns", pod: &corev1.PodSecurityContext{}, wantWarnings: 1},
		{
			name: "both securityContext fields warn", container: &corev1.SecurityContext{},
			pod: &corev1.PodSecurityContext{}, wantWarnings: 2,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// pod annotations carry the admin credentials so that no Secret is reviewed
			authn := newAuthN(nil, nil, nil)
			authn.Spec.Deployment.Container.SecurityContext = tc.container
			authn.Spec.Deployment.Pod = &authv1alpha1.PodSpec{
				Annotations:     map[string]string{"vault.hashicorp.com/agent-inject": "true"},
				SecurityContext: tc.pod,
			}
			warnings, err := newValidator(true).ValidateCreate(authorContext(), authn)
			if err != nil {
				t.Fatalf("expected admission, got error: %v", err)
			}
			if len(warnings) != tc.wantWarnings {
				t.Fatalf("warnings: got %v want %d", warnings, tc.wantWarnings)
			}
		})
	}
}

// A Secret that a credential field shares with a review-only field must still exist.
func TestValidateSharedSecretMustExist(t *testing.T) {
	authn := newAuthN(secretRef("shared"), nil, nil)
	authn.Spec.TLS = &authv1alpha1.TLSSpec{SecretName: aisapc.Ptr("shared")}

	_, err := newValidator(true).ValidateCreate(authorContext(), authn)
	assertResult(t, err, []string{"spec.adminSecret"})

	_, err = newValidator(true, "shared").ValidateCreate(authorContext(), authn)
	assertResult(t, err, nil)
}

// TestValidateConfig covers the AuthN config constraints the CRD schema cannot express.
func TestValidateConfig(t *testing.T) {
	tests := []struct {
		name       string
		config     *authv1alpha1.ConfigSpec
		wantFields []string // empty means the spec is admitted
	}{
		{
			name: "resource without config is admitted",
		},
		{
			name: "token lifetime within the maximum token age is admitted",
			config: &authv1alpha1.ConfigSpec{
				Auth: &authv1alpha1.ServerConfSpec{
					ExpirationTime: &metav1.Duration{Duration: 24 * time.Hour},
					MaxTokenAge:    &metav1.Duration{Duration: 72 * time.Hour},
				},
			},
		},
		{
			name: "token lifetime beyond the maximum token age is rejected",
			config: &authv1alpha1.ConfigSpec{
				Auth: &authv1alpha1.ServerConfSpec{
					ExpirationTime: &metav1.Duration{Duration: 48 * time.Hour},
					MaxTokenAge:    &metav1.Duration{Duration: 24 * time.Hour},
				},
			},
			wantFields: []string{"spec.config"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			authn := newAuthN(secretRef("admin"), nil, nil)
			authn.Spec.Config = tc.config
			_, err := newValidator(true, "admin").ValidateCreate(authorContext(), authn)
			assertResult(t, err, tc.wantFields)
		})
	}
}

// TestValidateUpdateAndDelete locks in that a spec change reuses create's validation,
// that a write with no spec change is admitted, and that delete is a no-op.
func TestValidateUpdateAndDelete(t *testing.T) {
	authn := newAuthN(nil, secretRef("hmac"), nil) // referenced Secret does not exist
	v := newValidator(true)
	ctx := authorContext()

	previous := newAuthN(nil, nil, nil)
	previous.Spec.Deployment.Pod = &authv1alpha1.PodSpec{Annotations: map[string]string{"vault.hashicorp.com/agent-inject": "true"}}
	_, err := v.ValidateUpdate(ctx, previous, authn)
	assertResult(t, err, []string{"spec.adminSecret", "spec.hmacSecret"})

	metadataOnly := authn.DeepCopy()
	metadataOnly.Finalizers = []string{"example.com/finalizer"}
	_, err = v.ValidateUpdate(ctx, authn, metadataOnly)
	assertResult(t, err, nil)

	if _, err := v.ValidateDelete(ctx, authn); err != nil {
		t.Errorf("expected delete to be a no-op, got %v", err)
	}
}

func TestAIStoreAuthTLSSecretAdmission(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		update, csi, explicit, denied bool
	}{
		{name: "collision on create", denied: true},
		{name: "collision on spec update", update: true, denied: true},
		{name: "CSI mode", csi: true},
		{name: "user-provided Secret", explicit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authn := newAuthN(nil, nil, nil)
			authn.UID = "authn-uid"
			authn.Spec.Deployment.Pod = &authv1alpha1.PodSpec{Annotations: map[string]string{"inject": "credentials"}}
			authn.Spec.TLS = &authv1alpha1.TLSSpec{Certificate: &authv1alpha1.TLSCertificateConfig{}}
			secretName := authn.GetTLSSecretName()
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: secretName}}
			if tc.csi {
				authn.Spec.TLS.Certificate.Mode = authv1alpha1.TLSCertificateModeCSI
			}
			if tc.explicit {
				authn.Spec.TLS = &authv1alpha1.TLSSpec{SecretName: &secretName}
			}
			v := newValidatorWithObjects(true, secret)
			var err error
			if tc.update {
				previous := authn.DeepCopy()
				previous.Spec.Deployment.Pod.Annotations["inject"] = "old"
				_, err = v.ValidateUpdate(authorContext(), previous, authn)
			} else {
				_, err = v.ValidateCreate(authorContext(), authn)
			}
			var fields []string
			if tc.denied {
				fields = []string{"spec.tls.certificate"}
			}
			assertResult(t, err, fields)
		})
	}
}
