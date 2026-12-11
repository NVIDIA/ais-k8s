/*
 * Copyright (c) 2026, NVIDIA CORPORATION. All rights reserved.
 */

package client

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/NVIDIA/aistore/api/apc"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmapiv1ac "github.com/cert-manager/cert-manager/pkg/client/applyconfigurations/certmanager/v1"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/managedfields"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestApplyCertificateSecretOwnership(t *testing.T) {
	ctx := context.Background()
	ac := cmapiv1ac.Certificate("ais-tls-cert", "ais").
		WithSpec(cmapiv1ac.CertificateSpec().WithSecretName("ais-tls")).
		WithOwnerReferences(metav1ac.OwnerReference().WithAPIVersion(aisv1.GroupVersion.String()).
			WithKind("AIStore").WithName("ais").WithUID("ais-uid").WithController(true))
	tests := []struct {
		name     string
		prepare  func(*certmanagerv1.Certificate, *corev1.Secret)
		noCert   bool
		noSecret bool
		readErr  bool
		allowed  bool
	}{
		{name: "new certificate", noCert: true, noSecret: true, allowed: true},
		{name: "missing secret", noSecret: true, allowed: true},
		{name: "owned secret", allowed: true},
		{name: "unowned secret", prepare: func(_ *certmanagerv1.Certificate, s *corev1.Secret) { s.OwnerReferences = nil; s.Annotations = nil }},
		{name: "collision before certificate creation", noCert: true},
		{name: "secret read fails", readErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			scheme := runtime.NewScheme()
			g.Expect(corev1.AddToScheme(scheme)).To(Succeed())
			g.Expect(certmanagerv1.AddToScheme(scheme)).To(Succeed())
			cert := &certmanagerv1.Certificate{}
			data, err := json.Marshal(ac)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(json.Unmarshal(data, cert)).To(Succeed())
			cert.UID = "cert-uid"
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name: cert.Spec.SecretName, Namespace: cert.Namespace,
					OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(cert, certmanagerv1.SchemeGroupVersion.WithKind("Certificate"))},
					Annotations:     map[string]string{certmanagerv1.CertificateNameKey: cert.Name},
				},
				Type: corev1.SecretTypeTLS,
				Data: map[string][]byte{corev1.TLSCertKey: []byte("existing-cert"), corev1.TLSPrivateKeyKey: []byte("existing-key")},
			}
			if tt.prepare != nil {
				tt.prepare(cert, secret)
			}
			objects := []client.Object{}
			if !tt.noCert {
				objects = append(objects, cert)
			}
			if !tt.noSecret {
				objects = append(objects, secret)
			}
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
				WithTypeConverters(managedfields.NewDeducedTypeConverter()).Build()
			k8s := NewClient(c, scheme)
			readFailure := errors.New("secret read unavailable")
			if tt.readErr {
				k8s.client = interceptor.NewClient(c, interceptor.Funcs{Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, ok := obj.(*corev1.Secret); ok {
						return readFailure
					}
					return c.Get(ctx, key, obj, opts...)
				}})
			}
			if !tt.noSecret {
				g.Expect(c.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
			}
			if !tt.noCert {
				g.Expect(c.Get(ctx, client.ObjectKeyFromObject(cert), cert)).To(Succeed())
			}
			before := secret.DeepCopy()
			beforeCert := cert.DeepCopy()
			desired := &cmapiv1ac.CertificateApplyConfiguration{}
			g.Expect(json.Unmarshal(data, desired)).To(Succeed())
			desired.Spec.WithDNSNames("ais.example.invalid")
			err = k8s.ApplyCertificate(ctx, desired)
			if tt.allowed {
				g.Expect(err).NotTo(HaveOccurred())
			} else if tt.readErr {
				g.Expect(err).To(MatchError(readFailure))
			} else {
				g.Expect(errors.Is(err, errNotOwned)).To(BeTrue())
				g.Expect(err.Error()).To(ContainSubstring(cert.Namespace + "/"))
			}
			if !tt.noSecret {
				g.Expect(c.Get(ctx, client.ObjectKeyFromObject(secret), secret)).To(Succeed())
				g.Expect(secret).To(Equal(before))
			}
			stored := &certmanagerv1.Certificate{}
			err = c.Get(ctx, client.ObjectKeyFromObject(cert), stored)
			if !tt.allowed && tt.noCert {
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
			} else {
				g.Expect(err).NotTo(HaveOccurred())
				if tt.allowed {
					g.Expect(stored.Spec.DNSNames).To(Equal(desired.Spec.DNSNames))
				} else {
					g.Expect(stored).To(Equal(beforeCert))
				}
			}
		})
	}
}

func TestUpdateStatefulSetReplicasOwnership(t *testing.T) {
	ctx := context.Background()
	ais := &aisv1.AIStore{ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: "ais", UID: "ais-uid"}}
	other := &aisv1.AIStore{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "ais", UID: "other-uid"}}
	tests := []struct {
		name       string
		controller *aisv1.AIStore
		allowed    bool
	}{
		{name: "owned", controller: ais, allowed: true},
		{name: "no controller"},
		{name: "other controller", controller: other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			scheme := runtime.NewScheme()
			g.Expect(appsv1.AddToScheme(scheme)).To(Succeed())
			ss := &appsv1.StatefulSet{
				ObjectMeta: metav1.ObjectMeta{Name: "ais-proxy", Namespace: ais.Namespace},
				Spec:       appsv1.StatefulSetSpec{Replicas: apc.Ptr[int32](1)},
			}
			if tt.controller != nil {
				ss.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(tt.controller, aisv1.GroupVersion.WithKind("AIStore"))}
			}
			c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ss).Build()
			updated, err := NewClient(c, scheme).UpdateStatefulSetReplicas(ctx, client.ObjectKeyFromObject(ss), ais, 3)
			stored := &appsv1.StatefulSet{}
			g.Expect(c.Get(ctx, client.ObjectKeyFromObject(ss), stored)).To(Succeed())
			if tt.allowed {
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(updated).To(BeTrue())
				g.Expect(*stored.Spec.Replicas).To(Equal(int32(3)))
			} else {
				g.Expect(errors.Is(err, errNotOwned)).To(BeTrue())
				g.Expect(*stored.Spec.Replicas).To(Equal(int32(1)))
			}
		})
	}
}
