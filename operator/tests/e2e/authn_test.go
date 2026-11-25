/*
 * Copyright (c) 2026, NVIDIA CORPORATION. All rights reserved.
 */

package e2e

import (
	"context"

	authnres "github.com/ais-operator/internal/resources/aisauth"
	"github.com/ais-operator/tests/tutils"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

var _ = Describe("Run AIStoreAuth Controller", func() {
	var authnArgs *tutils.AuthNSpecArgs

	BeforeEach(func() {
		authnArgs = tutils.NewAuthNSpecArgs(AISTestCfg, WorkerCfg.TestNSName)
	})

	It("Should garbage collect owned resources, keep the data PVC, and re-adopt it on re-creation", func(ctx context.Context) {
		as := newAuthNServer(AISTestCfg, WorkerCfg.K8sClient, authnArgs)
		defer as.destroyAndCleanup()
		// The pods are gone after a successful destroy, so only dump logs for an earlier failure.
		defer func() {
			if CurrentSpecReport().Failed() {
				as.printLogs(ctx)
			}
		}()
		as.create(ctx)

		as.destroy(ctx)
		By("Verifying owned resources are garbage collected")
		as.waitForResourceDeletion(ctx)

		By("Verifying the data PVC survives, released from the deleted AIStoreAuth")
		released := &corev1.PersistentVolumeClaim{}
		Expect(as.k8sClient.Get(ctx, authnres.PVCNSName(as.authn), released)).To(Succeed())
		Expect(metav1.GetControllerOf(released)).To(BeNil())

		By("Verifying a new AIStoreAuth with the same name adopts the released PVC")
		as.authn = tutils.NewAIStoreAuth(authnArgs)
		Expect(as.k8sClient.Create(ctx, as.authn)).To(Succeed())
		as.waitForReady(ctx)
		adopted := &corev1.PersistentVolumeClaim{}
		Expect(as.k8sClient.Get(ctx, authnres.PVCNSName(as.authn), adopted)).To(Succeed())
		Expect(adopted.UID).To(Equal(released.UID))
		Expect(metav1.IsControlledBy(adopted, as.authn)).To(BeTrue())
	})

	It("Should serve AuthN over TLS from an operator-managed certificate", func(ctx context.Context) {
		issuer := &certmanagerv1.Issuer{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-authn-selfsigned-issuer",
				Namespace: authnArgs.Namespace,
			},
			Spec: certmanagerv1.IssuerSpec{
				IssuerConfig: certmanagerv1.IssuerConfig{
					SelfSigned: &certmanagerv1.SelfSignedIssuer{},
				},
			},
		}
		_, err := WorkerCfg.K8sClient.CreateResourceIfNotExists(ctx, nil, issuer)
		Expect(err).To(BeNil())
		defer func() {
			_, delErr := WorkerCfg.K8sClient.DeleteResourceIfExists(context.Background(), issuer)
			Expect(delErr).To(BeNil())
		}()

		authnArgs.TLS = &tutils.TLSArgs{IssuerName: issuer.Name, IssuerKind: "Issuer"}
		as := newAuthNServer(AISTestCfg, WorkerCfg.K8sClient, authnArgs)
		defer as.destroyAndCleanup()
		defer as.printLogs(ctx)
		as.create(ctx)

		By("Verifying cert-manager issued the Secret for the managed Certificate")
		secretName := types.NamespacedName{
			Name:      as.authn.GetTLSSecretName(),
			Namespace: as.authn.Namespace,
		}
		tutils.EventuallySecretExists(ctx, as.k8sClient, secretName, BeTrue(), authnUpdateTimeout, authnUpdateInterval)

		By("Verifying the AuthN pod mounts the issued certificate and the service URL is https")
		Eventually(as.tlsVolumeSecret, authnUpdateTimeout, authnUpdateInterval).
			WithContext(ctx).Should(Equal(secretName.Name))
		as.fetchLatest(ctx)
		Expect(as.authn.Status.ServiceURL).To(Equal(authnres.ServiceURL(as.authn)))
	})
})
