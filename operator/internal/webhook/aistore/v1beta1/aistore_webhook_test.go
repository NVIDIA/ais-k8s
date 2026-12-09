/*
 * Copyright (c) 2025-2026, NVIDIA CORPORATION. All rights reserved.
 */

package v1beta1

import (
	"context"
	"errors"
	"strings"
	"testing"

	aisapc "github.com/NVIDIA/aistore/api/apc"
	authv1alpha1 "github.com/ais-operator/api/aisauth/v1alpha1"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	"github.com/ais-operator/internal/resources/aistore/cmn"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	. "github.com/onsi/gomega"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// runTolerationUpdateScenarios exercises add/remove/modify toleration paths for proxy or target updates.
func runTolerationUpdateScenarios(
	t *testing.T,
	component string,
	validate func(prev, ais *aisv1.AIStore) error,
	setTolerations func(a *aisv1.AIStore, tols []corev1.Toleration),
) {
	t.Helper()

	toleration := corev1.Toleration{Key: "gpu", Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule}

	t.Run("adding toleration to "+component+" spec is allowed", func(subT *testing.T) {
		g := NewWithT(subT)
		prev := &aisv1.AIStore{}
		ais := &aisv1.AIStore{}
		setTolerations(ais, []corev1.Toleration{toleration})
		g.Expect(validate(prev, ais)).To(Succeed())
	})

	t.Run("removing toleration from "+component+" spec is allowed", func(subT *testing.T) {
		g := NewWithT(subT)
		prev := &aisv1.AIStore{}
		setTolerations(prev, []corev1.Toleration{toleration})
		ais := &aisv1.AIStore{}
		g.Expect(validate(prev, ais)).To(Succeed())
	})

	t.Run("modifying toleration in "+component+" spec is allowed", func(subT *testing.T) {
		g := NewWithT(subT)
		prev := &aisv1.AIStore{}
		setTolerations(prev, []corev1.Toleration{toleration})
		ais := &aisv1.AIStore{}
		modified := toleration
		modified.Effect = corev1.TaintEffectNoExecute
		setTolerations(ais, []corev1.Toleration{modified})
		g.Expect(validate(prev, ais)).To(Succeed())
	})
}

func TestValidateProxyUpdateTolerations(t *testing.T) {
	runTolerationUpdateScenarios(t, aisapc.Proxy, validateProxyUpdate, func(a *aisv1.AIStore, tols []corev1.Toleration) {
		a.Spec.ProxySpec.Tolerations = tols
	})
}

func TestValidateTargetUpdateTolerations(t *testing.T) {
	runTolerationUpdateScenarios(t, aisapc.Target, validateTargetUpdate, func(a *aisv1.AIStore, tols []corev1.Toleration) {
		a.Spec.TargetSpec.Tolerations = tols
	})
}

func TestValidateDeprecatedStateStorage(t *testing.T) {
	tests := []struct {
		name    string
		ais     *aisv1.AIStore
		wantErr string
	}{
		{
			name: "no deprecated options",
			ais:  &aisv1.AIStore{},
		},
		{
			name: "migrated to stateStorage",
			ais: &aisv1.AIStore{Spec: aisv1.AIStoreSpec{
				StateStorage: &aisv1.StateStorage{HostPath: &aisv1.StateHostPathConfig{Prefix: "/mnt"}},
			}},
		},
		{
			name:    "hostpathPrefix",
			ais:     &aisv1.AIStore{Spec: aisv1.AIStoreSpec{HostpathPrefix: aisapc.Ptr("/mnt")}},
			wantErr: "spec.hostpathPrefix is no longer accepted, use spec.stateStorage.emptyDir",
		},
		{
			name:    "stateStorageClass",
			ais:     &aisv1.AIStore{Spec: aisv1.AIStoreSpec{StateStorageClass: aisapc.Ptr("my-sc")}},
			wantErr: "spec.stateStorageClass is no longer accepted, use spec.stateStorage.pvc.storageClass",
		},
		{
			name: "both",
			ais: &aisv1.AIStore{Spec: aisv1.AIStoreSpec{
				HostpathPrefix:    aisapc.Ptr("/mnt"),
				StateStorageClass: aisapc.Ptr("my-sc"),
			}},
			wantErr: "spec.hostpathPrefix is no longer accepted, use spec.stateStorage.emptyDir; " +
				"spec.stateStorageClass is no longer accepted, use spec.stateStorage.pvc.storageClass",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(subT *testing.T) {
			g := NewWithT(subT)
			err := validateDeprecatedStateStorage(tt.ais)
			if tt.wantErr == "" {
				g.Expect(err).ToNot(HaveOccurred())
				return
			}
			g.Expect(err).To(MatchError(ContainSubstring(tt.wantErr)))
		})
	}
}

func TestValidateSpecRejectsDeprecatedStateStorage(t *testing.T) {
	tests := []struct {
		name    string
		spec    aisv1.AIStoreSpec
		wantErr string
	}{
		{
			name:    "hostpathPrefix",
			spec:    aisv1.AIStoreSpec{HostpathPrefix: aisapc.Ptr("/mnt")},
			wantErr: "spec.hostpathPrefix is no longer accepted",
		},
		{
			name:    "stateStorageClass",
			spec:    aisv1.AIStoreSpec{StateStorageClass: aisapc.Ptr("my-sc")},
			wantErr: "spec.stateStorageClass is no longer accepted",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(subT *testing.T) {
			g := NewWithT(subT)
			aisw := &AIStoreWebhook{}
			prev := &aisv1.AIStore{Spec: tt.spec}
			ais := prev.DeepCopy()
			ais.Spec.Size = aisapc.Ptr[int32](3)

			_, err := aisw.validateSpec(context.Background(), prev, ais)
			g.Expect(err).To(MatchError(ContainSubstring(tt.wantErr)))
		})
	}
}

// An unchanged spec must be admitted even when it would no longer pass validation, so that the
// operator can still patch metadata on a cluster deployed under an older release.
func TestValidateSpecUnchangedSpec(t *testing.T) {
	// missing size fails AIStore.ValidateSpec
	legacy := &aisv1.AIStore{Spec: aisv1.AIStoreSpec{HostpathPrefix: aisapc.Ptr("/mnt")}}

	t.Run("metadata-only update is admitted with a warning", func(subT *testing.T) {
		g := NewWithT(subT)
		aisw := &AIStoreWebhook{}
		ais := legacy.DeepCopy()
		ais.Finalizers = []string{"finalize.ais"}

		warnings, err := aisw.validateSpec(context.Background(), legacy, ais)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(warnings).To(HaveLen(1))
	})

	t.Run("changed spec is still validated", func(subT *testing.T) {
		g := NewWithT(subT)
		aisw := &AIStoreWebhook{}

		_, err := aisw.validateSpec(context.Background(), legacy, &aisv1.AIStore{})
		g.Expect(err).To(MatchError(ContainSubstring("cluster size is not specified")))
	})
}

func TestValidateAddedDNSNames(t *testing.T) {
	tests := []struct {
		name         string
		prev         []string
		current      []string
		wantRejected []string
	}{
		{name: "hostnames and wildcards are accepted", current: []string{"ais.example.com", "*.Example.com", "localhost"}},
		{name: "empty name", current: []string{""}, wantRejected: []string{""}},
		{name: "whitespace", current: []string{"a.com", " "}, wantRejected: []string{" "}},
		{name: "underscore", current: []string{"a_b.com"}, wantRejected: []string{"a_b.com"}},
		{name: "trailing dot", current: []string{"a.com."}, wantRejected: []string{"a.com."}},
		{name: "IPv4 address", current: []string{"10.0.0.1"}, wantRejected: []string{"10.0.0.1"}},
		{name: "IPv6 address", current: []string{"fd00::1"}, wantRejected: []string{"fd00::1"}},
		{name: "bare wildcard", current: []string{"*."}, wantRejected: []string{"*."}},
		{name: "wildcard past the first label", current: []string{"a.*.com"}, wantRejected: []string{"a.*.com"}},
		{name: "over 253 characters", current: []string{strings.Repeat("a.", 127) + "a"}, wantRejected: []string{strings.Repeat("a.", 127) + "a"}},
		{name: "every invalid name is reported", current: []string{"a_b.com", "ok.com", "c d.com"}, wantRejected: []string{"a_b.com", "c d.com"}},
		{name: "invalid names already listed are accepted", prev: []string{"a_b.com"}, current: []string{"a_b.com", "new.example.com"}},
		{name: "invalid names added to a list are rejected", prev: []string{"a_b.com"}, current: []string{"a_b.com", "c_d.com"}, wantRejected: []string{"c_d.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(subT *testing.T) {
			g := NewWithT(subT)
			errs := validateAddedDNSNames(certificateDNSNamesPath, tt.prev, tt.current)

			rejected := make([]string, 0, len(errs))
			for _, err := range errs {
				rejected = append(rejected, err.BadValue.(string))
			}
			g.Expect(rejected).To(ConsistOf(tt.wantRejected))
		})
	}
}

func TestValidateCertConfigDNSNames(t *testing.T) {
	regularCert := func(names ...string) *aisv1.AIStore {
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{TLS: &aisv1.TLSSpec{
			Certificate: &aisv1.TLSCertificateConfig{AdditionalDNSNames: names},
		}}}
	}
	publicCert := func(names ...string) *aisv1.AIStore {
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{TLS: &aisv1.TLSSpec{
			Public: &aisv1.PublicTLSSpec{Certificate: &aisv1.TLSCertificateConfig{AdditionalDNSNames: names}},
		}}}
	}

	t.Run("no TLS is accepted", func(subT *testing.T) {
		NewWithT(subT).Expect(validateCertConfigDNSNames(nil, &aisv1.AIStore{})).To(Succeed())
	})

	t.Run("regular certificate names are validated", func(subT *testing.T) {
		g := NewWithT(subT)
		err := validateCertConfigDNSNames(nil, regularCert("a_b.com"))
		g.Expect(err).To(MatchError(ContainSubstring(certificateDNSNamesPath.String())))
		g.Expect(err).ToNot(MatchError(ContainSubstring(publicCertificateDNSNamesPath.String())))
	})

	t.Run("public certificate names are validated", func(subT *testing.T) {
		g := NewWithT(subT)
		err := validateCertConfigDNSNames(nil, publicCert("a_b.com"))
		g.Expect(err).To(MatchError(ContainSubstring(publicCertificateDNSNamesPath.String())))
	})

	t.Run("names are compared against the same certificate", func(subT *testing.T) {
		g := NewWithT(subT)
		// A name listed on the regular certificate is not grandfathered on the public one.
		err := validateCertConfigDNSNames(regularCert("a_b.com"), publicCert("a_b.com"))
		g.Expect(err).To(MatchError(ContainSubstring(publicCertificateDNSNamesPath.String())))
	})
}

func TestValidatePublicServerName(t *testing.T) {
	withServerName := func(name string) *aisv1.AIStore {
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{TLS: &aisv1.TLSSpec{
			Public: &aisv1.PublicTLSSpec{ServerName: name},
		}}}
	}

	t.Run("unset public TLS is accepted", func(subT *testing.T) {
		NewWithT(subT).Expect(validatePublicServerName(&aisv1.AIStore{})).To(Succeed())
	})

	t.Run("hostname is accepted", func(subT *testing.T) {
		NewWithT(subT).Expect(validatePublicServerName(withServerName("ais.example.com"))).To(Succeed())
	})

	for _, name := range []string{"a_b.com", "10.0.0.1", "*.example.com"} {
		t.Run("rejects "+name, func(subT *testing.T) {
			err := validatePublicServerName(withServerName(name))
			NewWithT(subT).Expect(err).To(MatchError(ContainSubstring(publicServerNamePath.String())))
		})
	}
}

func TestValidateSpecRejectsInvalidDNSNames(t *testing.T) {
	tests := []struct {
		name string
		tls  *aisv1.TLSSpec
		path *field.Path
	}{
		{
			name: "certificate additionalDNSNames",
			tls: &aisv1.TLSSpec{
				Certificate: &aisv1.TLSCertificateConfig{AdditionalDNSNames: []string{"a_b.com"}},
			},
			path: certificateDNSNamesPath,
		},
		{
			name: "public serverName",
			tls:  &aisv1.TLSSpec{Public: &aisv1.PublicTLSSpec{ServerName: "a_b.com"}},
			path: publicServerNamePath,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(subT *testing.T) {
			ais := &aisv1.AIStore{Spec: aisv1.AIStoreSpec{TLS: tt.tls}}

			_, err := (&AIStoreWebhook{}).validateSpec(context.Background(), nil, ais)
			NewWithT(subT).Expect(err).To(MatchError(ContainSubstring(tt.path.String())))
		})
	}
}

func TestValidateUpdatePorts(t *testing.T) {
	proxyAIS := func(spec aisv1.ServiceSpec) *aisv1.AIStore {
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{ProxySpec: aisv1.DaemonSpec{ServiceSpec: spec}}}
	}
	targetAIS := func(spec aisv1.ServiceSpec) *aisv1.AIStore {
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{
			TargetSpec: aisv1.TargetSpec{DaemonSpec: aisv1.DaemonSpec{ServiceSpec: spec}},
		}}
	}

	daemons := []struct {
		name string
		// otherPublic is the peer daemon's public default, which must not satisfy this daemon's
		otherPublic int32
		public      int32
		newAIS      func(aisv1.ServiceSpec) *aisv1.AIStore
		validate    func(prev, ais *aisv1.AIStore) error
	}{
		{"proxy", 51081, 51080, proxyAIS, validateProxyUpdate},
		{"target", 51080, 51081, targetAIS, validateTargetUpdate},
	}

	for _, d := range daemons {
		explicitDefaults := aisv1.ServiceSpec{
			PublicPort:       aisapc.Ptr(intstr.FromInt32(d.public)),
			IntraControlPort: aisapc.Ptr(intstr.FromInt32(51082)),
			IntraDataPort:    aisapc.Ptr(intstr.FromInt32(51083)),
		}
		legacy := explicitDefaults
		legacy.ServicePort = aisapc.Ptr(intstr.FromInt32(d.public))
		tests := []struct {
			name    string
			prev    *aisv1.AIStore
			ais     *aisv1.AIStore
			wantErr bool
		}{
			{
				name: "dropping ports that match the defaults is allowed",
				prev: d.newAIS(explicitDefaults),
				ais:  d.newAIS(aisv1.ServiceSpec{}),
			},
			{
				name:    "changing the deprecated servicePort is rejected",
				prev:    d.newAIS(legacy),
				ais:     d.newAIS(aisv1.ServiceSpec{ServicePort: aisapc.Ptr(intstr.FromInt(51090))}),
				wantErr: true,
			},
			{
				name: "dropping the deprecated servicePort is allowed",
				prev: d.newAIS(legacy),
				ais:  d.newAIS(aisv1.ServiceSpec{}),
			},
			{
				name:    "changing the public port is rejected",
				prev:    d.newAIS(explicitDefaults),
				ais:     d.newAIS(aisv1.ServiceSpec{PublicPort: aisapc.Ptr(intstr.FromInt32(51099))}),
				wantErr: true,
			},
			{
				name:    "dropping a public port matching the peer daemon default is rejected",
				prev:    d.newAIS(aisv1.ServiceSpec{PublicPort: aisapc.Ptr(intstr.FromInt32(d.otherPublic))}),
				ais:     d.newAIS(aisv1.ServiceSpec{}),
				wantErr: true,
			},
			{
				name:    "changing the intra-control port is rejected",
				prev:    d.newAIS(explicitDefaults),
				ais:     d.newAIS(aisv1.ServiceSpec{IntraControlPort: aisapc.Ptr(intstr.FromInt32(51099))}),
				wantErr: true,
			},
			{
				name:    "dropping an intra-data port that does not match the default is rejected",
				prev:    d.newAIS(aisv1.ServiceSpec{IntraDataPort: aisapc.Ptr(intstr.FromInt32(51099))}),
				ais:     d.newAIS(aisv1.ServiceSpec{}),
				wantErr: true,
			},
		}
		for _, tt := range tests {
			t.Run(d.name+"/"+tt.name, func(subT *testing.T) {
				g := NewWithT(subT)
				err := d.validate(tt.prev, tt.ais)
				if tt.wantErr {
					g.Expect(err).To(HaveOccurred())
					return
				}
				g.Expect(err).ToNot(HaveOccurred())
			})
		}
	}
}

func TestValidateProxyUpdateExternalAccess(t *testing.T) {
	proxy := func(ea *aisv1.ExternalAccessSpec) *aisv1.AIStore {
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{ProxySpec: aisv1.DaemonSpec{ExternalAccess: ea}}}
	}

	t.Run("retuning an enabled LoadBalancer is allowed", func(subT *testing.T) {
		g := NewWithT(subT)
		g.Expect(validateProxyUpdate(
			proxy(&aisv1.ExternalAccessSpec{}),
			proxy(&aisv1.ExternalAccessSpec{
				LoadBalancer: &aisv1.LoadBalancerSpec{Port: aisapc.Ptr[int32](443)},
			}),
		)).To(Succeed())
	})

	t.Run("removing the LoadBalancer block is allowed", func(subT *testing.T) {
		g := NewWithT(subT)
		g.Expect(validateProxyUpdate(
			proxy(&aisv1.ExternalAccessSpec{
				LoadBalancer: &aisv1.LoadBalancerSpec{Port: aisapc.Ptr[int32](443)},
			}),
			proxy(&aisv1.ExternalAccessSpec{}),
		)).To(Succeed())
	})

	t.Run("enabling external access is allowed", func(subT *testing.T) {
		g := NewWithT(subT)
		g.Expect(validateProxyUpdate(proxy(nil), proxy(&aisv1.ExternalAccessSpec{}))).To(Succeed())
	})

	t.Run("enabling with annotations and a load balancer port is allowed", func(subT *testing.T) {
		g := NewWithT(subT)
		g.Expect(validateProxyUpdate(proxy(nil), proxy(&aisv1.ExternalAccessSpec{
			Annotations:  map[string]string{"example.com/internal": "true"},
			LoadBalancer: &aisv1.LoadBalancerSpec{Port: aisapc.Ptr[int32](443)},
		}))).To(Succeed())
	})

	t.Run("enabling does not allow changing the proxy host port", func(subT *testing.T) {
		g := NewWithT(subT)
		prev, ais := proxy(nil), proxy(&aisv1.ExternalAccessSpec{})
		prev.Spec.ProxySpec.HostPort = aisapc.Ptr[int32](51080)
		ais.Spec.ProxySpec.HostPort = aisapc.Ptr[int32](51090)
		g.Expect(validateProxyUpdate(prev, ais)).To(HaveOccurred())
	})

	t.Run("disabling external access is rejected", func(subT *testing.T) {
		g := NewWithT(subT)
		g.Expect(validateProxyUpdate(proxy(&aisv1.ExternalAccessSpec{}), proxy(nil))).To(HaveOccurred())
	})
}

func TestValidateUpdateProxyServiceOwnership(t *testing.T) {
	base := &aisv1.AIStore{ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: "test", UID: "ais-uid"}}
	base.Spec.Size = aisapc.Ptr[int32](1)
	base.Spec.StateStorage = &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}
	for _, tt := range []struct {
		name, ownerUID string
		exists, apiErr bool
		wantInvalid    bool
	}{
		{name: "missing service"},
		{name: "owned service", exists: true, ownerUID: "ais-uid"},
		{name: "Helm service", exists: true, wantInvalid: true},
		{name: "different owner", exists: true, ownerUID: "other-uid", wantInvalid: true},
		{name: "API error", apiErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			var objects []client.Object
			if tt.exists {
				svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "ais-proxy-lb", Namespace: "test"}}
				if tt.ownerUID != "" {
					owner := base.DeepCopy()
					owner.UID = types.UID(tt.ownerUID)
					svc.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(owner, aisv1.GroupVersion.WithKind("AIStore"))}
				}
				objects = append(objects, svc)
			}
			webhook, _ := newSARWebhook(t, true, objects...)
			if tt.apiErr {
				webhook.Client = interceptor.NewClient(webhook.Client.(client.WithWatch), interceptor.Funcs{
					Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
						return errors.New("apiserver unavailable")
					},
				})
			}
			ais := base.DeepCopy()
			ais.Spec.ProxySpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
			_, err := webhook.ValidateUpdate(context.Background(), base.DeepCopy(), ais)
			switch {
			case tt.apiErr:
				g.Expect(apierrors.IsInternalError(err)).To(BeTrue())
			case tt.wantInvalid:
				g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
			default:
				g.Expect(err).To(Succeed())
			}
		})
	}
}

func TestProxyServiceOwnershipOnlyChecksEnablement(t *testing.T) {
	webhook := &AIStoreWebhook{} // A lookup through the nil client would panic.
	prev, ais := &aisv1.AIStore{}, &aisv1.AIStore{}
	g := NewWithT(t)
	g.Expect(webhook.validateProxyServiceOwnership(context.Background(), prev, ais)).To(Succeed())
	prev.Spec.ProxySpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
	g.Expect(webhook.validateProxyServiceOwnership(context.Background(), prev, ais)).To(Succeed())
	ais.Spec.ProxySpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
	g.Expect(webhook.validateProxyServiceOwnership(context.Background(), prev, ais)).To(Succeed())
}

func TestValidateTargetUpdateExternalAccess(t *testing.T) {
	target := func(ea *aisv1.ExternalAccessSpec) *aisv1.AIStore {
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{TargetSpec: aisv1.TargetSpec{DaemonSpec: aisv1.DaemonSpec{ExternalAccess: ea}}}}
	}
	t.Run("enabling is rejected", func(subT *testing.T) {
		NewWithT(subT).Expect(validateTargetUpdate(target(nil), target(&aisv1.ExternalAccessSpec{}))).To(HaveOccurred())
	})
	t.Run("disabling is rejected", func(subT *testing.T) {
		NewWithT(subT).Expect(validateTargetUpdate(target(&aisv1.ExternalAccessSpec{}), target(nil))).To(HaveOccurred())
	})
}

func TestValidateTargetUpdateExternalDNS(t *testing.T) {
	target := func(dns *aisv1.ExternalDNSSpec) *aisv1.AIStore {
		ea := &aisv1.ExternalAccessSpec{DNS: dns}
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{TargetSpec: aisv1.TargetSpec{DaemonSpec: aisv1.DaemonSpec{ExternalAccess: ea}}}}
	}
	dns := func(domain string, annotate bool) *aisv1.ExternalDNSSpec {
		return &aisv1.ExternalDNSSpec{Domain: domain, ExternalDNSAnnotation: annotate}
	}

	tests := []struct {
		name      string
		prev, new *aisv1.ExternalDNSSpec
		wantErr   bool
	}{
		{name: "toggling the annotation is allowed", prev: dns("a.example.com", false), new: dns("a.example.com", true)},
		{name: "adding dns is rejected", prev: nil, new: dns("a.example.com", false), wantErr: true},
		{name: "removing dns is rejected", prev: dns("a.example.com", false), new: nil, wantErr: true},
		{name: "changing the domain is rejected", prev: dns("a.example.com", false), new: dns("b.example.com", false), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(subT *testing.T) {
			g := NewWithT(subT)
			err := validateTargetUpdate(target(tt.prev), target(tt.new))
			if tt.wantErr {
				g.Expect(err).To(HaveOccurred())
				return
			}
			g.Expect(err).ToNot(HaveOccurred())
		})
	}
}

func TestValidateShutdownUpdate(t *testing.T) {
	newAIS := func(shutdown bool, state aisv1.ClusterState, size int32) *aisv1.AIStore {
		return &aisv1.AIStore{
			Spec: aisv1.AIStoreSpec{
				ShutdownCluster: aisapc.Ptr(shutdown),
				Size:            aisapc.Ptr(size),
				StateStorage:    &aisv1.StateStorage{PVC: &aisv1.StatePVCConfig{StorageClass: "my-sc"}},
			},
			Status: aisv1.AIStoreStatus{State: state},
		}
	}
	shutdown := func(mutate func(*aisv1.AIStore)) *aisv1.AIStore {
		ais := newAIS(true, aisv1.ClusterShutdown, 3)
		mutate(ais)
		return ais
	}
	proxyPort := func(port int32) func(*aisv1.AIStore) {
		return func(ais *aisv1.AIStore) { ais.Spec.ProxySpec.PublicPort = aisapc.Ptr(intstr.FromInt32(port)) }
	}
	legacyClass := func(class string) func(*aisv1.AIStore) {
		return func(ais *aisv1.AIStore) {
			ais.Spec.StateStorage, ais.Spec.StateStorageClass = nil, aisapc.Ptr(class)
		}
	}
	pvcClass := func(class string) func(*aisv1.AIStore) {
		return func(ais *aisv1.AIStore) {
			ais.Spec.StateStorage = &aisv1.StateStorage{PVC: &aisv1.StatePVCConfig{StorageClass: class}}
		}
	}

	tests := []struct {
		name    string
		prev    *aisv1.AIStore
		ais     *aisv1.AIStore
		wantErr bool
	}{
		{
			name: "a spec change on a running cluster is allowed",
			prev: newAIS(false, aisv1.ClusterReady, 3),
			ais:  newAIS(false, aisv1.ClusterReady, 2),
		},
		{
			name: "starting a shutdown is allowed",
			prev: newAIS(false, aisv1.ClusterReady, 3),
			ais:  newAIS(true, aisv1.ClusterReady, 3),
		},
		{
			name:    "starting a shutdown with another spec change is rejected",
			prev:    newAIS(false, aisv1.ClusterReady, 3),
			ais:     newAIS(true, aisv1.ClusterReady, 2),
			wantErr: true,
		},
		{
			name:    "a spec change while shut down is rejected",
			prev:    newAIS(true, aisv1.ClusterShutdown, 3),
			ais:     newAIS(true, aisv1.ClusterShutdown, 2),
			wantErr: true,
		},
		{
			name: "resuming is allowed",
			prev: newAIS(true, aisv1.ClusterShutdown, 3),
			ais:  newAIS(false, aisv1.ClusterShutdown, 3),
		},
		{
			name:    "resuming with another spec change is rejected",
			prev:    newAIS(true, aisv1.ClusterShutdown, 3),
			ais:     newAIS(false, aisv1.ClusterShutdown, 2),
			wantErr: true,
		},
		{
			name:    "a spec change after a canceled shutdown is rejected until the cluster resumes",
			prev:    newAIS(false, aisv1.ClusterShuttingDown, 3),
			ais:     newAIS(false, aisv1.ClusterShuttingDown, 2),
			wantErr: true,
		},
		{
			name: "setting the cleanup options while shut down is allowed",
			prev: shutdown(func(*aisv1.AIStore) {}),
			ais: shutdown(func(ais *aisv1.AIStore) {
				ais.Spec.CleanupMetadata, ais.Spec.CleanupData = aisapc.Ptr(true), aisapc.Ptr(true)
			}),
		},
		{
			name: "dropping a port that matches the default while shut down is allowed",
			prev: shutdown(proxyPort(aisv1.DefaultProxyPublicPort)),
			ais:  shutdown(func(*aisv1.AIStore) {}),
		},
		{
			name:    "changing a port while shut down is rejected",
			prev:    shutdown(proxyPort(aisv1.DefaultProxyPublicPort)),
			ais:     shutdown(proxyPort(51099)),
			wantErr: true,
		},
		{
			name: "moving the deprecated state storage class to stateStorage while shut down is allowed",
			prev: shutdown(legacyClass("my-sc")),
			ais:  shutdown(pvcClass("my-sc")),
		},
		{
			name:    "changing the state storage class while shut down is rejected",
			prev:    shutdown(legacyClass("my-sc")),
			ais:     shutdown(pvcClass("other-sc")),
			wantErr: true,
		},
	}
	webhook, _ := newSARWebhook(t, true, &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "my-sc"}})
	for _, tt := range tests {
		t.Run(tt.name, func(subT *testing.T) {
			g := NewWithT(subT)
			_, err := webhook.ValidateUpdate(context.Background(), tt.prev, tt.ais)
			if tt.wantErr {
				g.Expect(err).To(MatchError(ContainSubstring("can change while shutdownCluster is true")))
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}
		})
	}
}

func TestValidateStateStorageUpdate(t *testing.T) {
	legacyClass := func(class string) *aisv1.AIStore {
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{StateStorageClass: aisapc.Ptr(class)}}
	}
	statePVC := func(class string) *aisv1.AIStore {
		return &aisv1.AIStore{Spec: aisv1.AIStoreSpec{
			StateStorage: &aisv1.StateStorage{PVC: &aisv1.StatePVCConfig{StorageClass: class}},
		}}
	}

	tests := []struct {
		name    string
		prev    *aisv1.AIStore
		ais     *aisv1.AIStore
		wantErr bool
	}{
		{
			name: "moving the deprecated storage class to stateStorage is allowed",
			prev: legacyClass("my-sc"),
			ais:  statePVC("my-sc"),
		},
		{
			name:    "changing the storage class while migrating is rejected",
			prev:    legacyClass("my-sc"),
			ais:     statePVC("other-sc"),
			wantErr: true,
		},
		{
			name:    "changing the storage class is rejected",
			prev:    statePVC("my-sc"),
			ais:     statePVC("other-sc"),
			wantErr: true,
		},
		{
			name:    "migrating from emptyDir to a pvc is rejected",
			prev:    &aisv1.AIStore{Spec: aisv1.AIStoreSpec{StateStorage: &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}}},
			ais:     statePVC("my-sc"),
			wantErr: true,
		},
		{
			name: "migrating from a pvc to emptyDir is allowed",
			prev: statePVC("my-sc"),
			ais:  &aisv1.AIStore{Spec: aisv1.AIStoreSpec{StateStorage: &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}}},
		},
		{
			name: "migrating from hostPath to emptyDir is allowed",
			prev: &aisv1.AIStore{Spec: aisv1.AIStoreSpec{StateStorage: &aisv1.StateStorage{HostPath: &aisv1.StateHostPathConfig{Prefix: "/mnt"}}}},
			ais:  &aisv1.AIStore{Spec: aisv1.AIStoreSpec{StateStorage: &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}}},
		},
		{
			name: "moving the deprecated hostpath prefix to stateStorage is allowed",
			prev: &aisv1.AIStore{Spec: aisv1.AIStoreSpec{HostpathPrefix: aisapc.Ptr("/mnt")}},
			ais: &aisv1.AIStore{Spec: aisv1.AIStoreSpec{
				StateStorage: &aisv1.StateStorage{HostPath: &aisv1.StateHostPathConfig{Prefix: "/mnt"}},
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(subT *testing.T) {
			g := NewWithT(subT)
			err := validateStateStorageUpdate(tt.prev, tt.ais)
			if tt.wantErr {
				g.Expect(err).To(HaveOccurred())
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}
		})
	}
}

func TestValidateShutdownStateStorage(t *testing.T) {
	withShutdown := func(spec aisv1.AIStoreSpec, shutdown bool) *aisv1.AIStore {
		spec.ShutdownCluster = aisapc.Ptr(shutdown)
		return &aisv1.AIStore{Spec: spec}
	}
	emptyDir := aisv1.AIStoreSpec{StateStorage: &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}}
	hostPath := aisv1.AIStoreSpec{StateStorage: &aisv1.StateStorage{HostPath: &aisv1.StateHostPathConfig{Prefix: "/mnt"}}}
	pvc := aisv1.AIStoreSpec{StateStorage: &aisv1.StateStorage{PVC: &aisv1.StatePVCConfig{StorageClass: "my-sc"}}}

	tests := []struct {
		name    string
		prev    *aisv1.AIStore
		ais     *aisv1.AIStore
		wantErr bool
	}{
		{name: "creating emptyDir with shutdown is rejected", ais: withShutdown(emptyDir, true), wantErr: true},
		{name: "creating hostPath with shutdown is rejected", ais: withShutdown(hostPath, true), wantErr: true},
		{name: "creating pvc with shutdown is allowed", ais: withShutdown(pvc, true)},
		{name: "creating emptyDir without shutdown is allowed", ais: withShutdown(emptyDir, false)},
		{
			name:    "turning on shutdown with hostPath is rejected",
			prev:    withShutdown(hostPath, false),
			ais:     withShutdown(hostPath, true),
			wantErr: true,
		},
		{name: "updating hostPath that is already shut down is allowed", prev: withShutdown(hostPath, true), ais: withShutdown(hostPath, true)},
		{name: "turning off shutdown with hostPath is allowed", prev: withShutdown(hostPath, true), ais: withShutdown(hostPath, false)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(subT *testing.T) {
			g := NewWithT(subT)
			err := validateShutdownStateStorage(tt.prev, tt.ais)
			if tt.wantErr {
				g.Expect(err).To(HaveOccurred())
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}
		})
	}

	t.Run("validateSpec rejects turning on shutdown with hostPath", func(subT *testing.T) {
		g := NewWithT(subT)
		_, err := (&AIStoreWebhook{}).validateSpec(context.Background(), withShutdown(hostPath, false), withShutdown(hostPath, true))
		g.Expect(err).To(MatchError(ContainSubstring("shutdownCluster cannot be enabled")))
	})
}

func newAISWithNodeIDs(state aisv1.ClusterState, value string) *aisv1.AIStore {
	ais := &aisv1.AIStore{Status: aisv1.AIStoreStatus{State: state}}
	if value != "" {
		ais.Annotations = map[string]string{cmn.PodDerivedNodeIDsAnnotation: value}
	}
	return ais
}

func TestValidatePodDerivedNodeIDsValue(t *testing.T) {
	g := NewWithT(t)
	g.Expect(validatePodDerivedNodeIDsValue(newAISWithNodeIDs("", ""))).To(Succeed())
	g.Expect(validatePodDerivedNodeIDsValue(newAISWithNodeIDs("", "true"))).To(Succeed())
	g.Expect(validatePodDerivedNodeIDsValue(newAISWithNodeIDs("", "false"))).ToNot(Succeed())
}

func TestValidatePodDerivedNodeIDsUpdate(t *testing.T) {
	g := NewWithT(t)
	ready := aisv1.ClusterReady
	// The operator records the annotation while the state is still empty.
	g.Expect(validatePodDerivedNodeIDsUpdate(newAISWithNodeIDs("", ""), newAISWithNodeIDs("", "true"))).To(Succeed())
	g.Expect(validatePodDerivedNodeIDsUpdate(newAISWithNodeIDs(ready, "true"), newAISWithNodeIDs(ready, "true"))).To(Succeed())
	g.Expect(validatePodDerivedNodeIDsUpdate(newAISWithNodeIDs(ready, ""), newAISWithNodeIDs(ready, "true"))).ToNot(Succeed())
	g.Expect(validatePodDerivedNodeIDsUpdate(newAISWithNodeIDs(ready, "true"), newAISWithNodeIDs(ready, ""))).ToNot(Succeed())

	withHostPath := func(ais *aisv1.AIStore) *aisv1.AIStore {
		ais.Spec.TargetSpec.Mounts = []aisv1.Mount{{UseHostPath: aisapc.Ptr(true)}}
		return ais
	}
	// Removal is allowed with hostPath data mounts, but adding the annotation is not.
	g.Expect(validatePodDerivedNodeIDsUpdate(withHostPath(newAISWithNodeIDs(ready, "true")), withHostPath(newAISWithNodeIDs(ready, "")))).To(Succeed())
	g.Expect(validatePodDerivedNodeIDsUpdate(withHostPath(newAISWithNodeIDs(ready, "")), withHostPath(newAISWithNodeIDs(ready, "true")))).ToNot(Succeed())
}

func TestHostPathStateWarnings(t *testing.T) {
	state := func(s *aisv1.StateStorage, hostPathMount bool) *aisv1.AIStore {
		ais := &aisv1.AIStore{Spec: aisv1.AIStoreSpec{StateStorage: s}}
		if hostPathMount {
			ais.Spec.TargetSpec.Mounts = []aisv1.Mount{{UseHostPath: aisapc.Ptr(true)}}
		}
		return ais
	}
	hostPath := &aisv1.StateStorage{HostPath: &aisv1.StateHostPathConfig{Prefix: "/mnt"}}
	emptyDir := &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}

	g := NewWithT(t)
	g.Expect(hostPathStateWarnings(state(hostPath, false))).To(ConsistOf(
		And(ContainSubstring("pod-derived node IDs"), ContainSubstring("stateStorage.emptyDir"), ContainSubstring(stateStorageDocURL))))
	g.Expect(hostPathStateWarnings(state(emptyDir, false))).To(BeEmpty())
	g.Expect(hostPathStateWarnings(state(hostPath, true))).To(BeEmpty())
}

func TestValidateTargetUpdateToScaleDownMode(t *testing.T) {
	g := NewWithT(t)
	prev := &aisv1.AIStore{}
	ais := &aisv1.AIStore{}
	ais.Spec.TargetSpec.ScaleDownMode = aisv1.ScaleDownModeRetain
	g.Expect(validateTargetUpdate(prev, ais)).To(Succeed())
}

func sarInterceptor(allowed bool, reviews *[]*authorizationv1.SubjectAccessReview) interceptor.Funcs {
	return interceptor.Funcs{
		Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
			sar, ok := obj.(*authorizationv1.SubjectAccessReview)
			if !ok {
				return nil
			}
			*reviews = append(*reviews, sar.DeepCopy())
			sar.Status.Allowed = allowed
			sar.Status.Denied = !allowed
			return nil
		},
	}
}

// newSARWebhook returns a webhook whose SubjectAccessReviews all resolve to allowed, along with
// the reviews it submitted. Optional objs are seeded into the fake client (e.g. AIStoreAuthProfiles).
func newSARWebhook(t *testing.T, allowed bool, objs ...client.Object) (*AIStoreWebhook, *[]*authorizationv1.SubjectAccessReview) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := authorizationv1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add authorization scheme: %v", err)
	}
	if err := authv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add aisauth scheme: %v", err)
	}
	// validateSpec lists Nodes and StorageClasses before it reaches the Secret references
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add core scheme: %v", err)
	}
	if err := certmanagerv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := storagev1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add storage scheme: %v", err)
	}
	reviews := &[]*authorizationv1.SubjectAccessReview{}
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(objs...).
		WithInterceptorFuncs(sarInterceptor(allowed, reviews)).
		Build()
	return &AIStoreWebhook{Client: c}, reviews
}

const (
	tenantNS    = "tenant"
	profileName = "prod-authn"
	// The audience of the cluster built by profileAIS
	ownAud = tenantNS + "/cluster"
)

func admissionCtx() context.Context {
	return admission.NewContextWithRequest(context.Background(), admission.Request{
		AdmissionRequest: admissionv1.AdmissionRequest{
			UserInfo: authenticationv1.UserInfo{Username: "alice"},
		},
	})
}

func authProfile(name string) *authv1alpha1.AIStoreAuthProfile {
	return &authv1alpha1.AIStoreAuthProfile{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}
}

func tokenExchangeProfile() *authv1alpha1.AIStoreAuthProfile {
	prof := authProfile(profileName)
	prof.Spec.TokenExchange = &authv1alpha1.AuthProfileTokenExchange{}
	return prof
}

func profileAIS() *aisv1.AIStore {
	ais := &aisv1.AIStore{}
	ais.Name = "cluster"
	ais.Namespace = tenantNS
	ais.Spec.Auth = &aisv1.AuthSpec{
		ProfileRef: &aisv1.AuthProfileRef{Name: profileName},
	}
	return ais
}

// audAIS returns a profileAIS cluster with auth.required_claims.aud set, leaving the
// enclosing config unset when aud is nil.
func audAIS(aud *[]string) *aisv1.AIStore {
	ais := profileAIS()
	if aud != nil {
		ais.Spec.ConfigToUpdate = &aisv1.ConfigToUpdate{
			Auth: &aisv1.AuthConfToUpdate{
				RequiredClaims: &aisv1.RequiredClaimsConfToUpdate{Aud: aud},
			},
		}
	}
	return ais
}

// profileObjs returns seeded AIStoreAuthProfile objects for any profileRef on ais.
func profileObjs(ais *aisv1.AIStore) []client.Object {
	if ais == nil || ais.Spec.Auth == nil || ais.Spec.Auth.ProfileRef == nil {
		return nil
	}
	return []client.Object{authProfile(ais.Spec.Auth.ProfileRef.Name)}
}

func TestValidateAuthProfile(t *testing.T) {
	ctx := admissionCtx()

	profileAttrs := func(name string) *authorizationv1.ResourceAttributes {
		return &authorizationv1.ResourceAttributes{
			Verb:     "use",
			Group:    "auth.ais.nvidia.com",
			Version:  "v1alpha1",
			Resource: "aistoreauthprofiles",
			Name:     name,
		}
	}

	for _, tt := range []struct {
		name       string
		ais        *aisv1.AIStore
		wantReview *authorizationv1.ResourceAttributes
	}{
		{
			name: "no auth",
			ais:  &aisv1.AIStore{},
		},
		{
			name:       "profile ref",
			ais:        profileAIS(),
			wantReview: profileAttrs(profileName),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			webhook, reviews := newSARWebhook(t, true, profileObjs(tt.ais)...)
			g.Expect(webhook.validateAuthProfile(ctx, tt.ais)).To(Succeed())
			if tt.wantReview == nil {
				g.Expect(*reviews).To(BeEmpty())
				return
			}
			g.Expect(*reviews).To(HaveLen(1))
			g.Expect((*reviews)[0].Spec.ResourceAttributes).To(Equal(tt.wantReview))
		})
	}

	t.Run("profile ref is rejected when unauthorized", func(t *testing.T) {
		g := NewWithT(t)
		webhook, reviews := newSARWebhook(t, false)
		err := webhook.validateAuthProfile(ctx, profileAIS())
		g.Expect(*reviews).To(HaveLen(1))
		g.Expect((*reviews)[0].Spec.ResourceAttributes).To(Equal(profileAttrs(profileName)))
		g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
		g.Expect(err).To(MatchError(ContainSubstring(`is not authorized to use aistoreauthprofiles resource "prod-authn"`)))
	})
}

func secretGetAttrs(name string) *authorizationv1.ResourceAttributes {
	return &authorizationv1.ResourceAttributes{
		Verb:      "get",
		Resource:  "secrets",
		Namespace: tenantNS,
		Name:      name,
	}
}

// secretEnv returns an env var sourced from the named Secret.
func secretEnv(secretName string) corev1.EnvVar {
	return corev1.EnvVar{
		Name: "SECRET_VALUE",
		ValueFrom: &corev1.EnvVarSource{
			SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
				Key:                  "token",
			},
		},
	}
}

// nonSecretEnv returns env vars that reference no Secret, covering every other way to set
// valueFrom so that reading one cannot dereference a nil SecretKeyRef.
func nonSecretEnv() []corev1.EnvVar {
	return []corev1.EnvVar{
		{Name: "LITERAL_VALUE", Value: "plain"},
		{Name: "CONFIGMAP_VALUE", ValueFrom: &corev1.EnvVarSource{
			ConfigMapKeyRef: &corev1.ConfigMapKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: "settings"},
				Key:                  "token",
			},
		}},
		{Name: "FIELD_VALUE", ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.name"},
		}},
		{Name: "RESOURCE_VALUE", ValueFrom: &corev1.EnvVarSource{
			ResourceFieldRef: &corev1.ResourceFieldSelector{Resource: "limits.memory"},
		}},
	}
}

// paddedSecretEnv returns env vars whose only Secret reference is the last entry.
func paddedSecretEnv(secretName string) []corev1.EnvVar {
	return append(nonSecretEnv(), secretEnv(secretName))
}

// secretEnvPath names the field of the Secret entry that paddedSecretEnv appends.
func secretEnvPath(component string) string {
	return field.NewPath("spec", component, "env").
		Index(len(nonSecretEnv())).
		Child("valueFrom", "secretKeyRef", "name").String()
}

// secretAIS returns a cluster in tenantNS with every user-provided Secret field set.
func secretAIS() *aisv1.AIStore {
	ais := &aisv1.AIStore{}
	ais.Namespace = tenantNS
	ais.Spec.Backend = &aisv1.BackendSpec{
		GCP: &aisv1.GCPBackendSpec{SecretName: aisapc.Ptr("gcp-creds")},
		AWS: &aisv1.AWSBackendSpec{SecretName: aisapc.Ptr("aws-creds")},
		OCI: &aisv1.OCIBackendSpec{SecretName: aisapc.Ptr("oci-creds")},
	}
	ais.Spec.TracingTokenSecretName = aisapc.Ptr("tracing-token")
	ais.Spec.NodeJoin = &aisv1.NodeJoinSpec{SecretName: aisapc.Ptr("node-join-creds")}
	ais.Spec.AuthNSecretName = aisapc.Ptr("authn-signing-key")
	ais.Spec.TLS = &aisv1.TLSSpec{
		SecretName: aisapc.Ptr("tls-cert"),
		Public:     &aisv1.PublicTLSSpec{SecretName: aisapc.Ptr("pub-tls-cert")},
	}
	ais.Spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: "registry-a"}, {Name: "registry-b"}}
	ais.Spec.ProxySpec.Env = []corev1.EnvVar{secretEnv("proxy-env-creds")}
	ais.Spec.TargetSpec.Env = []corev1.EnvVar{secretEnv("target-env-creds")}
	ais.Spec.AdminClient = &aisv1.AdminClientSpec{Env: []corev1.EnvVar{secretEnv("admin-env-creds")}}
	return ais
}

func TestValidateSecretRefs(t *testing.T) {
	ctx := admissionCtx()

	for _, tt := range []struct {
		name        string
		ais         *aisv1.AIStore
		wantReviews []*authorizationv1.ResourceAttributes
	}{
		{
			// spec.tls stays unset to exercise its nil guard
			name: "references without a secret name are not reviewed",
			ais: &aisv1.AIStore{Spec: aisv1.AIStoreSpec{
				Backend:          &aisv1.BackendSpec{AWS: &aisv1.AWSBackendSpec{SecretName: aisapc.Ptr("")}},
				ImagePullSecrets: []corev1.LocalObjectReference{{}},
				ProxySpec:        aisv1.DaemonSpec{Env: nonSecretEnv()},
			}},
		},
		{
			name: "a repeated secret name is reviewed once",
			ais: &aisv1.AIStore{
				ObjectMeta: metav1.ObjectMeta{Namespace: tenantNS},
				Spec: aisv1.AIStoreSpec{
					Backend:   &aisv1.BackendSpec{AWS: &aisv1.AWSBackendSpec{SecretName: aisapc.Ptr("shared-creds")}},
					ProxySpec: aisv1.DaemonSpec{Env: []corev1.EnvVar{secretEnv("shared-creds")}},
					TargetSpec: aisv1.TargetSpec{
						DaemonSpec: aisv1.DaemonSpec{Env: []corev1.EnvVar{secretEnv("shared-creds")}},
					},
				},
			},
			wantReviews: []*authorizationv1.ResourceAttributes{secretGetAttrs("shared-creds")},
		},
		{
			name: "every secret ref is reviewed",
			ais:  secretAIS(),
			wantReviews: []*authorizationv1.ResourceAttributes{
				secretGetAttrs("gcp-creds"),
				secretGetAttrs("aws-creds"),
				secretGetAttrs("oci-creds"),
				secretGetAttrs("tracing-token"),
				secretGetAttrs("node-join-creds"),
				secretGetAttrs("authn-signing-key"),
				secretGetAttrs("tls-cert"),
				secretGetAttrs("pub-tls-cert"),
				secretGetAttrs("registry-a"),
				secretGetAttrs("registry-b"),
				secretGetAttrs("proxy-env-creds"),
				secretGetAttrs("target-env-creds"),
				secretGetAttrs("admin-env-creds"),
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			webhook, reviews := newSARWebhook(t, true)
			g.Expect(webhook.validateSecretRefs(ctx, tt.ais)).To(Succeed())
			g.Expect(*reviews).To(HaveLen(len(tt.wantReviews)))
			for i, want := range tt.wantReviews {
				g.Expect((*reviews)[i].Spec.ResourceAttributes).To(Equal(want))
			}
		})
	}

	t.Run("an unauthorized secret ref is rejected", func(t *testing.T) {
		g := NewWithT(t)
		webhook, reviews := newSARWebhook(t, false)
		err := webhook.validateSecretRefs(ctx, secretAIS())
		g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
		g.Expect(err).To(MatchError(ContainSubstring(
			`spec.backend.gcp.secretName: Forbidden: user "alice" is not authorized to get secrets resource "gcp-creds" in namespace "tenant"`)))
		// the remaining references are not reviewed after the first denial
		g.Expect(*reviews).To(HaveLen(1))
	})

	for _, tt := range []struct {
		name     string
		setRef   func(spec *aisv1.AIStoreSpec)
		wantPath string
	}{
		{
			name: "an unauthorized image pull secret names its index",
			setRef: func(spec *aisv1.AIStoreSpec) {
				spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: "registry-a"}}
			},
			wantPath: "spec.imagePullSecrets[0].name",
		},
		{
			name:     "an unauthorized proxy env secret names its index",
			setRef:   func(spec *aisv1.AIStoreSpec) { spec.ProxySpec.Env = paddedSecretEnv("proxy-env-creds") },
			wantPath: secretEnvPath("proxySpec"),
		},
		{
			name:     "an unauthorized target env secret names its index",
			setRef:   func(spec *aisv1.AIStoreSpec) { spec.TargetSpec.Env = paddedSecretEnv("target-env-creds") },
			wantPath: secretEnvPath("targetSpec"),
		},
		{
			name: "an unauthorized admin client env secret names its index",
			setRef: func(spec *aisv1.AIStoreSpec) {
				spec.AdminClient = &aisv1.AdminClientSpec{Env: paddedSecretEnv("admin-env-creds")}
			},
			wantPath: secretEnvPath("adminClient"),
		},
		{
			name: "a repeated secret name reports its first field path",
			setRef: func(spec *aisv1.AIStoreSpec) {
				spec.Backend = &aisv1.BackendSpec{AWS: &aisv1.AWSBackendSpec{SecretName: aisapc.Ptr("shared-creds")}}
				spec.ProxySpec.Env = []corev1.EnvVar{secretEnv("shared-creds")}
			},
			wantPath: "spec.backend.aws.secretName",
		},
		{
			name:     "an unauthorized deprecated backend secret is rejected",
			setRef:   func(spec *aisv1.AIStoreSpec) { spec.OCISecretName = aisapc.Ptr("oci-creds") },
			wantPath: "spec.ociSecretName",
		},
		{
			name: "an unauthorized node join secret is rejected",
			setRef: func(spec *aisv1.AIStoreSpec) {
				spec.NodeJoin = &aisv1.NodeJoinSpec{SecretName: aisapc.Ptr("node-join-creds")}
			},
			wantPath: "spec.nodeJoin.secretName",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			ais := &aisv1.AIStore{}
			tt.setRef(&ais.Spec)
			webhook, reviews := newSARWebhook(t, false)
			err := webhook.validateSecretRefs(ctx, ais)
			g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
			g.Expect(err).To(MatchError(ContainSubstring(tt.wantPath)))
			g.Expect(*reviews).To(HaveLen(1))
		})
	}
}

// The references must be reviewed on admission, not only when validateSecretRefs is called directly.
func TestValidateSpecReviewsSecretRefs(t *testing.T) {
	g := NewWithT(t)
	ais := secretAIS()
	ais.Spec.Size = aisapc.Ptr[int32](1)
	ais.Spec.StateStorage = &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}
	webhook, reviews := newSARWebhook(t, false)
	_, err := webhook.validateSpec(admissionCtx(), nil, ais)

	g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
	g.Expect(err).To(MatchError(ContainSubstring("spec.backend.gcp.secretName")))
	g.Expect(*reviews).To(HaveLen(1))
}

func TestGetAuthProfile(t *testing.T) {
	ctx := context.Background()
	path := field.NewPath("spec", "auth", "profileRef")
	ais := profileAIS()

	t.Run("existing profile is returned", func(t *testing.T) {
		g := NewWithT(t)
		webhook, _ := newSARWebhook(t, true, authProfile(profileName))
		prof, err := webhook.getAuthProfile(ctx, ais, path, profileName)
		g.Expect(err).To(Succeed())
		g.Expect(prof.Name).To(Equal("prod-authn"))
	})

	t.Run("missing profile is rejected with a field error", func(t *testing.T) {
		g := NewWithT(t)
		webhook, _ := newSARWebhook(t, true)
		_, err := webhook.getAuthProfile(ctx, ais, path, "missing-authn")
		g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
		g.Expect(err).To(MatchError(ContainSubstring("spec.auth.profileRef")))
		g.Expect(err).To(MatchError(ContainSubstring("referenced AIStoreAuthProfile does not exist")))
		g.Expect(err).To(MatchError(ContainSubstring("missing-authn")))
	})

	t.Run("get failure is an internal error", func(t *testing.T) {
		g := NewWithT(t)
		scheme := runtime.NewScheme()
		g.Expect(authv1alpha1.AddToScheme(scheme)).To(Succeed())
		c := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return errors.New("apiserver unavailable")
			},
		}).Build()
		webhook := &AIStoreWebhook{Client: c}
		_, err := webhook.getAuthProfile(ctx, ais, path, profileName)
		g.Expect(apierrors.IsInternalError(err)).To(BeTrue())
		g.Expect(err).To(MatchError(ContainSubstring(`checking AIStoreAuthProfile "prod-authn"`)))
	})
}

func TestValidateTokenExchangeAud(t *testing.T) {
	for _, tt := range []struct {
		name string
		aud  *[]string
		prof *authv1alpha1.AIStoreAuthProfile
	}{
		{
			name: "no token exchange",
			aud:  &[]string{"other-ns/other"},
			prof: authProfile(profileName),
		},
		{
			name: "aud unset",
			prof: tokenExchangeProfile(),
		},
		{
			name: "aud empty",
			aud:  &[]string{},
			prof: tokenExchangeProfile(),
		},
		{
			name: "aud is the cluster's own",
			aud:  &[]string{ownAud},
			prof: tokenExchangeProfile(),
		},
		{
			name: "aud includes the cluster's own",
			aud:  &[]string{"other-ns/other", ownAud},
			prof: tokenExchangeProfile(),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			g.Expect(validateTokenExchangeAud(audAIS(tt.aud), tt.prof)).To(Succeed())
		})
	}

	t.Run("aud without the cluster's own is rejected", func(t *testing.T) {
		g := NewWithT(t)
		ais := audAIS(&[]string{"other-ns/other"})
		err := validateTokenExchangeAud(ais, tokenExchangeProfile())
		g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
		g.Expect(err).To(MatchError(ContainSubstring("spec.configToUpdate.auth.required_claims.aud")))
		g.Expect(err).To(MatchError(ContainSubstring(`must include "tenant/cluster"`)))
		g.Expect(err).To(MatchError(ContainSubstring("other-ns/other")))
	})

	t.Run("a profile using token exchange rejects a non-compliant spec on admission", func(t *testing.T) {
		g := NewWithT(t)
		ais := audAIS(&[]string{"other-ns/other"})
		webhook, _ := newSARWebhook(t, true, tokenExchangeProfile())
		err := webhook.validateAuthProfile(admissionCtx(), ais)
		g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
		g.Expect(err).To(MatchError(ContainSubstring(`must include "tenant/cluster"`)))
	})
}

func TestValidateRequiredAudiences(t *testing.T) {
	for _, tt := range []struct {
		name string
		aud  *[]string
	}{
		{name: "aud unset"},
		{name: "aud empty", aud: &[]string{}},
		{name: "aud is the cluster's own", aud: &[]string{ownAud}},
		{name: "aud has no namespace", aud: &[]string{ownAud, "shared-fleet"}},
		{name: "aud is a URL", aud: &[]string{ownAud, "https://idp.example.com/tenant/cluster"}},
		{name: "aud is not a namespaced name", aud: &[]string{ownAud, "Other_NS/other"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			g.Expect(validateRequiredAudiences(audAIS(tt.aud))).To(Succeed())
		})
	}

	// No cluster exists under either audience, so admission cannot report whether one does.
	t.Run("an audience in another namespace is rejected", func(t *testing.T) {
		g := NewWithT(t)
		err := validateRequiredAudiences(audAIS(&[]string{ownAud, "other-ns/other"}))
		g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
		g.Expect(err).To(MatchError(ContainSubstring("spec.configToUpdate.auth.required_claims.aud[1]")))
		g.Expect(err).To(MatchError(ContainSubstring(`Only "tenant/cluster" is allowed`)))
	})

	t.Run("an audience in the cluster's own namespace is rejected", func(t *testing.T) {
		g := NewWithT(t)
		err := validateRequiredAudiences(audAIS(&[]string{tenantNS + "/other"}))
		g.Expect(apierrors.IsInvalid(err)).To(BeTrue())
		g.Expect(err).To(MatchError(ContainSubstring("tenant/other")))
	})
}

func TestAIStoreTLSSecretAdmission(t *testing.T) {
	for _, public := range []bool{false, true} {
		for _, tc := range []struct {
			name                          string
			update, csi, explicit, denied bool
		}{
			{name: "collision on create", denied: true},
			{name: "collision on spec update", update: true, denied: true},
			{name: "CSI mode", csi: true},
			{name: "user-provided Secret", explicit: true},
		} {
			name := "cluster/" + tc.name
			if public {
				name = "public/" + tc.name
			}
			t.Run(name, func(t *testing.T) {
				g := NewWithT(t)
				ais := &aisv1.AIStore{
					ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: tenantNS, UID: "ais-uid"},
					Spec: aisv1.AIStoreSpec{
						Size: aisapc.Ptr[int32](1), NodeImage: "new-image",
						StateStorage: &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}},
						TLS:          &aisv1.TLSSpec{Certificate: &aisv1.TLSCertificateConfig{}},
					},
				}
				config := ais.Spec.TLS.Certificate
				path := "spec.tls.certificate"
				secretName := ais.GetTLSSecretName()
				if public {
					ais.Spec.TLS = &aisv1.TLSSpec{SecretName: aisapc.Ptr("internal-tls"), Public: &aisv1.PublicTLSSpec{
						Certificate: config, ServerName: "ais.example.com",
					}}
					path = "spec.tls.public.certificate"
					secretName = ais.GetPublicTLSSecretName()
				}
				secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: tenantNS, Name: secretName}}
				if tc.csi {
					config.Mode = aisv1.TLSCertificateModeCSI
				}
				if tc.explicit {
					if public {
						ais.Spec.TLS.Public.Certificate = nil
						ais.Spec.TLS.Public.SecretName = &secretName
					} else {
						ais.Spec.TLS.Certificate = nil
						ais.Spec.TLS.SecretName = &secretName
					}
				}
				webhook, _ := newSARWebhook(t, true, secret)
				var err error
				if tc.update {
					previous := ais.DeepCopy()
					previous.Spec.NodeImage = "old-image"
					_, err = webhook.ValidateUpdate(admissionCtx(), previous, ais)
				} else {
					_, err = webhook.ValidateCreate(admissionCtx(), ais)
				}
				if tc.denied {
					g.Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%v", err)
					g.Expect(err).To(MatchError(ContainSubstring(path)))
					g.Expect(err).To(MatchError(ContainSubstring(secretName)))
				} else {
					g.Expect(err).NotTo(HaveOccurred())
				}
			})
		}
	}
}
