/*
 * Copyright (c) 2026, NVIDIA CORPORATION. All rights reserved.
 */

package certificates_test

import (
	"testing"

	"github.com/ais-operator/internal/resources/certificates"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSecretMatchesCertificate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*certmanagerv1.Certificate, *corev1.Secret)
		matches bool
	}{
		{name: "owned Secret", matches: true},
		{name: "legacy Secret", prepare: func(_ *certmanagerv1.Certificate, s *corev1.Secret) { s.OwnerReferences = nil }, matches: true},
		{name: "unowned Secret", prepare: func(_ *certmanagerv1.Certificate, s *corev1.Secret) { s.OwnerReferences = nil; s.Annotations = nil }},
		{name: "another Certificate", prepare: func(_ *certmanagerv1.Certificate, s *corev1.Secret) { s.OwnerReferences[0].UID = "other-cert-uid" }},
		{name: "non-controller reference", prepare: func(_ *certmanagerv1.Certificate, s *corev1.Secret) { s.OwnerReferences[0].Controller = nil }},
		{name: "another legacy Certificate", prepare: func(_ *certmanagerv1.Certificate, s *corev1.Secret) {
			s.OwnerReferences = nil
			s.Annotations[certmanagerv1.CertificateNameKey] = "other-cert"
		}},
		{name: "annotation without Certificate", prepare: func(c *certmanagerv1.Certificate, s *corev1.Secret) { c.UID = ""; s.OwnerReferences = nil }},
		{name: "another Secret name", prepare: func(c *certmanagerv1.Certificate, _ *corev1.Secret) { c.Spec.SecretName = "another-secret" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cert := &certmanagerv1.Certificate{
				ObjectMeta: metav1.ObjectMeta{Name: "ais-tls-cert", Namespace: "ais", UID: "cert-uid"},
				Spec:       certmanagerv1.CertificateSpec{SecretName: "ais-tls"},
			}
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
				Name: "ais-tls", Namespace: "ais",
				OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(cert, certmanagerv1.SchemeGroupVersion.WithKind("Certificate"))},
				Annotations:     map[string]string{certmanagerv1.CertificateNameKey: cert.Name},
			}}
			if tc.prepare != nil {
				tc.prepare(cert, secret)
			}
			NewWithT(t).Expect(certificates.SecretMatchesCertificate(secret, cert)).To(Equal(tc.matches))
		})
	}
}
