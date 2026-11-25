/*
 * Copyright (c) 2021-2026, NVIDIA CORPORATION. All rights reserved.
 */

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	authv1alpha1 "github.com/ais-operator/api/aisauth/v1alpha1"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	aisclient "github.com/ais-operator/internal/client"
	authcontroller "github.com/ais-operator/internal/controller/aisauth"
	aiscontroller "github.com/ais-operator/internal/controller/aistore"
	"github.com/ais-operator/internal/services"
	"github.com/ais-operator/tests/tutils"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	_ "k8s.io/client-go/plugin/pkg/client/auth/gcp"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
)

type WorkerConfig struct {
	K8sClient       *aisclient.K8sClient // Worker namespace-scoped client (from manager)
	TestNSName      string
	TestNSOtherName string
	TestNS          *corev1.Namespace
	PreexistingNS   bool
}

var (
	testEnv    *envtest.Environment
	AISTestCfg *tutils.AISTestCfg   // Global test config shared across all workers
	K8sClient  *aisclient.K8sClient // Non-namespace-scoped client for global cleanup on process #1
	WorkerCfg  *WorkerConfig        // Worker-specific config
)

const AfterSuiteTimeout = 90 * time.Second

// These tests use Ginkgo (BDD-style Go testing framework). Refer to
// http://onsi.github.io/ginkgo/ to learn more about Ginkgo.
func TestAPIs(t *testing.T) {
	RegisterFailHandler(Fail)
	if testing.Short() {
		fmt.Fprintf(os.Stdout, "Running tests in short mode")
	}
	RunSpecs(t, "Controller Suite")
}

var _ = SynchronizedBeforeSuite(
	// --- Run only once (process #1) ---
	func(ctx context.Context) []byte {
		defer GinkgoRecover()
		logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

		By("Bootstrapping test environment")
		testEnv = &envtest.Environment{
			CRDDirectoryPaths: []string{filepath.Join("..", "..", "config", "base", "crd")},
		}
		cfg, err := testEnv.Start()
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg).NotTo(BeNil())

		Expect(scheme.AddToScheme(scheme.Scheme)).To(Succeed())
		Expect(aisv1.AddToScheme(scheme.Scheme)).To(Succeed())
		Expect(authv1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())
		Expect(certmanagerv1.AddToScheme(scheme.Scheme)).To(Succeed())

		// Cache K8s client and AISTestCfg for "run only once" cleanup on process #1
		K8sClient, err = tutils.GetK8sClient()
		Expect(err).NotTo(HaveOccurred())
		AISTestCfg, err = tutils.NewAISTestCfg(ctx, K8sClient)
		Expect(err).NotTo(HaveOccurred())

		if AISTestCfg.Ephemeral {
			tutils.CleanupOldTestClusters(ctx, K8sClient)
		}

		// Serialize AISTestCfg to pass to all workers
		data, err := json.Marshal(AISTestCfg)
		Expect(err).NotTo(HaveOccurred())
		return data
	},
	// --- Run in every worker ---
	func(ctx context.Context, data []byte) {
		defer GinkgoRecover()
		logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

		By("Bootstrapping per-process test environment")
		Expect(scheme.AddToScheme(scheme.Scheme)).To(Succeed())
		Expect(aisv1.AddToScheme(scheme.Scheme)).To(Succeed())
		Expect(authv1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())
		Expect(certmanagerv1.AddToScheme(scheme.Scheme)).To(Succeed())

		// Deserialize AISTestCfg from process #1
		err := json.Unmarshal(data, &AISTestCfg)
		Expect(err).NotTo(HaveOccurred())

		cfg := ctrl.GetConfigOrDie()

		// Worker-specific namespace names for manager scoping
		workerTestNS := fmt.Sprintf("%s-%d", tutils.TestNSBase, GinkgoParallelProcess())
		workerTestNSOther := fmt.Sprintf("%s-%d", tutils.TestNSOtherBase, GinkgoParallelProcess())

		// Each worker creates its own manager with namespace-scoped cache
		// This prevents all reconcilers from watching all clusters
		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme: scheme.Scheme,
			Cache: cache.Options{
				DefaultNamespaces: map[string]cache.Config{
					workerTestNS:      {},
					workerTestNSOther: {},
				},
			},
			Metrics: metricsserver.Options{
				BindAddress: "0", // Disable metrics endpoint
			},
			HealthProbeBindAddress: "0", // Disable health probe endpoint
			WebhookServer: webhook.NewServer(webhook.Options{
				Port: 0, // Disable webhook server
			}),
		})
		Expect(err).NotTo(HaveOccurred())

		tlsOpts := services.AISClientTLSOpts{
			CertPath:       "my/cert/path",
			CertPerCluster: false,
		}

		Expect(aiscontroller.NewReconcilerFromMgr(
			mgr,
			tlsOpts,
			ctrl.Log.WithName("controllers").WithName("AIStore"),
		).SetupWithManager(mgr)).To(Succeed())

		Expect(authcontroller.NewReconcilerFromMgr(
			mgr,
			ctrl.Log.WithName("controllers").WithName("AIStoreAuth"),
		).SetupWithManager(mgr)).To(Succeed())

		go func() {
			err = mgr.Start(ctrl.SetupSignalHandler())
			Expect(err).ToNot(HaveOccurred())
		}()

		// Give some time for client cache to start
		mgr.GetCache().WaitForCacheSync(ctx)

		workerK8sClient := aisclient.NewClientFromMgr(mgr)
		testNS, preexistingNS := tutils.CreateNSIfNotExists(ctx, workerK8sClient, workerTestNS)

		WorkerCfg = &WorkerConfig{
			K8sClient:       workerK8sClient, // Namespace-scoped client
			TestNSName:      workerTestNS,
			TestNSOtherName: workerTestNSOther,
			TestNS:          testNS,
			PreexistingNS:   preexistingNS,
		}
	},
)

var _ = SynchronizedAfterSuite(
	// --- Run in every worker ---
	func() {
		if !AISTestCfg.Ephemeral {
			By("Tearing down worker-specific test namespace")
			ctx := context.Background()
			if !WorkerCfg.PreexistingNS && WorkerCfg.TestNS != nil {
				tutils.CleanNamespace(ctx, WorkerCfg.K8sClient, WorkerCfg.TestNS, AfterSuiteTimeout)
			}
		}
	},
	// --- Run only once ---
	func() {
		if !AISTestCfg.Ephemeral {
			By("Tearing down the test environment")
			ctx := context.Background()
			tutils.CleanupOldTestClusters(ctx, K8sClient)
			tutils.CleanPVHostPath(ctx, K8sClient, AISTestCfg.StorageHostPath)
			err := testEnv.Stop()
			Expect(err).NotTo(HaveOccurred())
		}
	},
)

// createSelfSignedIssuer creates a cert-manager Issuer that the spec deletes on exit.
func createSelfSignedIssuer(ctx context.Context, name, namespace string) *certmanagerv1.Issuer {
	issuer := &certmanagerv1.Issuer{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: certmanagerv1.IssuerSpec{
			IssuerConfig: certmanagerv1.IssuerConfig{SelfSigned: &certmanagerv1.SelfSignedIssuer{}},
		},
	}
	exists, err := WorkerCfg.K8sClient.CreateResourceIfNotExists(ctx, nil, issuer)
	Expect(err).To(BeNil())
	if exists {
		Expect(WorkerCfg.K8sClient.Get(ctx, client.ObjectKeyFromObject(issuer), issuer)).To(Succeed())
		Expect(issuer.Spec.SelfSigned).NotTo(BeNil(), "existing Issuer %q is not self-signed", name)
		return issuer
	}
	DeferCleanup(func() {
		_, delErr := WorkerCfg.K8sClient.DeleteResourceIfExists(context.Background(), issuer)
		Expect(delErr).To(BeNil())
	})
	return issuer
}
