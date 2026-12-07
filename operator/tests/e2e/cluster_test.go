/*
 * Copyright (c) 2021-2026, NVIDIA CORPORATION. All rights reserved.
 */

package e2e

import (
	"context"
	"fmt"
	"time"

	aisapi "github.com/NVIDIA/aistore/api"
	aisapc "github.com/NVIDIA/aistore/api/apc"
	aiscmn "github.com/NVIDIA/aistore/cmn"
	"github.com/NVIDIA/aistore/cmn/cos"
	aistutils "github.com/NVIDIA/aistore/tools"
	aisxact "github.com/NVIDIA/aistore/xact"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	"github.com/ais-operator/internal/resources/aistore/proxy"
	"github.com/ais-operator/internal/resources/aistore/target"
	"github.com/ais-operator/tests/tutils"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Run Controller", func() {
	var cluArgs *tutils.ClusterSpecArgs

	BeforeEach(func() {
		cluArgs = tutils.NewClusterSpecArgs(AISTestCfg, WorkerCfg.TestNSName)
	})

	Context("Deploy and Destroy cluster with externalLB", func() {
		It("Should successfully create an AIS Cluster with required K8s objects", func(ctx context.Context) {
			cluArgs.ProxyExternalAccess = true
			cluArgs.TargetExternalAccess = true
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			cc.createAndDestroyWithWait(ctx)
		})

		It("Should successfully create a hetero-sized AIS Cluster", func(ctx context.Context) {
			// If we have multiple targets on the same node we need a way to reach each of them
			// Require an LB since we can't specify different host ports for each target in a statefulset
			cluArgs.TargetSize = 2
			cluArgs.ProxySize = 1
			cluArgs.DisableTargetAntiAffinity = true
			cluArgs.ProxyExternalAccess = true
			cluArgs.TargetExternalAccess = true
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			cc.createAndDestroyWithWait(ctx)
		})
	})

	It("Should become ready with an operator-managed certificate", func(ctx context.Context) {
		issuer := createSelfSignedIssuer(ctx, "test-selfsigned-issuer", cluArgs.Namespace)

		cluArgs.TLS = &tutils.TLSArgs{IssuerName: issuer.Name, IssuerKind: "Issuer"}
		cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
		// cert-manager keeps the certificate Secret after the Certificate is deleted, so skip the deletion wait.
		cc.createAndDestroyCluster(ctx, func() { cc.waitForResources(ctx) }, nil)
	})

	Context("Multiple Deployments", func() {
		// Running multiple clusters in the same cluster
		for _, variant := range []struct {
			text    string
			otherNS bool
		}{
			{text: "Should allow running two clusters in the same namespace"},
			{text: "Should allow two clusters with same name in different namespaces", otherNS: true},
		} {
			It(variant.text, func(ctx context.Context) {
				cluArgs2 := tutils.NewClusterSpecArgs(AISTestCfg, WorkerCfg.TestNSName)
				if variant.otherNS {
					namespace := WorkerCfg.TestNSOtherName
					cluArgs2.Namespace = namespace
					cluArgs2.Name = cluArgs.Name
					newNS, nsExists := tutils.CreateNSIfNotExists(ctx, WorkerCfg.K8sClient, namespace)
					if !nsExists {
						defer func() {
							_, err := WorkerCfg.K8sClient.DeleteResourceIfExists(ctx, newNS)
							Expect(err).To(BeNil())
						}()
					}
				}
				cc1 := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
				cc2 := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs2)
				cc2.applyHostPortOffset(int32(5))
				defer func() {
					cc1.printLogs(ctx)
					cc2.printLogs(ctx)
					cc2.destroyAndCleanup()
					cc1.destroyAndCleanup()
				}()
				createClusters(ctx, []*clientCluster{cc1, cc2})
				cc1.waitForReadyCluster(ctx)
				cc2.waitForReadyCluster(ctx)
			})
		}
	})

	Context("Upgrade existing cluster", func() {
		It("Should upgrade cluster (without rebalance) if aisnode image changes", func(ctx context.Context) {
			cluArgs.NodeImage = AISTestCfg.PreviousNodeImage
			cluArgs.InitImage = AISTestCfg.PreviousInitImage
			cluArgs.Size = 2
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)
			cc.patchImagesToCurrent(ctx)
			cc.verifyPodImages(ctx)

			// Check we didn't rebalance at all (nothing else should trigger it on this test)
			args := aisxact.ArgsMsg{Kind: aisapc.ActRebalance}
			jobs, err := aisapi.GetAllXactionStatus(cc.getBaseParams(ctx), &args)
			Expect(err).To(BeNil())
			Expect(len(jobs)).To(BeZero())
		})

		It("Should successfully upgrade cluster with target PDB enabled", func(ctx context.Context) {
			cluArgs.NodeImage = AISTestCfg.PreviousNodeImage
			cluArgs.InitImage = AISTestCfg.PreviousInitImage
			cluArgs.Size = 2
			cluArgs.EnableTargetPDB = true
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)
			cc.verifyTargetPDBExists(ctx)
			cc.patchImagesToCurrent(ctx)
			cc.verifyPodImages(ctx)
		})

		It("Should allow reverting a broken upgrade", func(ctx context.Context) {
			cluArgs.Size = 3
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)

			By("Upgrade w/ non-existent images")
			cc.patchImagesToBroken(ctx)

			By("Wait for lowest index proxy pod to be stuck in ImagePullBackOff")
			stuckPodName := proxy.PodName(cc.cluster, 0)
			Eventually(func(ctx context.Context) bool {
				return cc.podHasImagePullError(ctx, stuckPodName)
			}, 60*time.Second, 2*time.Second).WithContext(ctx).Should(BeTrue(), "Pod %s should be stuck in ImagePullBackOff", stuckPodName)

			By("Revert and verify cluster recovers")
			cc.patchImagesToCurrent(ctx)
			cc.verifyPodImages(ctx)
		})

		It("Should allow upgrading when a pod is unschedulable", func(ctx context.Context) {
			cluArgs.NodeImage = AISTestCfg.PreviousNodeImage
			cluArgs.InitImage = AISTestCfg.PreviousInitImage
			cluArgs.Size = 3
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)

			By("Making target-1 unschedulable")
			cc.makeTargetUnschedulable(ctx, 1)

			By("Upgrading images without waiting for the unschedulable target to become Ready")
			cc.fetchLatestCluster(ctx)
			newSpec := cc.cluster.Spec.DeepCopy()
			newSpec.NodeImage = AISTestCfg.NodeImage
			newSpec.InitImage = AISTestCfg.InitImage
			cc.patchClusterSpecNoWait(ctx, newSpec)

			By("Waiting for the target StatefulSet to finish rolling out the new revision")
			Eventually(func(ctx context.Context) bool {
				ss, err := cc.k8sClient.GetStatefulSet(ctx, target.StatefulSetNSName(cc.cluster))
				if err != nil {
					return false
				}
				return ss.Status.UpdateRevision != ss.Status.CurrentRevision &&
					ss.Status.UpdatedReplicas == *ss.Spec.Replicas
			}, clusterUpdateTimeout, clusterUpdateInterval).WithContext(ctx).Should(BeTrue())

			By("Verifying every pod picked up the new image")
			cc.verifyPodImages(ctx)
		})
	})

	for _, variant := range []struct {
		name        string
		configure   func(args *tutils.ClusterSpecArgs)
		checkPDB    bool
		targetsOnly bool
	}{
		{
			name:        "Scale without LB",
			targetsOnly: true,
		},
		{
			name: "Scale with LB",
			configure: func(args *tutils.ClusterSpecArgs) {
				args.ProxyExternalAccess = true
				args.TargetExternalAccess = true
			},
		},
		{
			name:      "Scale with PDB",
			configure: func(args *tutils.ClusterSpecArgs) { args.EnableTargetPDB = true },
			checkPDB:  true,
		},
	} {
		Context(variant.name, Ordered, func() {
			var cc *clientCluster

			BeforeAll(func(ctx context.Context) {
				cluArgs.MaxTargets = 2
				if variant.configure != nil {
					variant.configure(cluArgs)
				}
				cc = newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
				cc.create(ctx)
			})

			AfterAll(func(ctx context.Context) {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			})

			if variant.checkPDB {
				It("Should have target PDB", func(ctx context.Context) {
					cc.verifyTargetPDBExists(ctx)
				})
			}

			It("Should be able to scale-up existing cluster", func(ctx context.Context) {
				cc.scale(ctx, false, 1)
			})

			It("Should be able to scale-down existing cluster", func(ctx context.Context) {
				cc.scale(ctx, false, -1)
			})

			if variant.targetsOnly {
				It("Should be able to scale-up targets only", func(ctx context.Context) {
					cc.scale(ctx, true, 1)
				})

				It("Should be able to scale-down targets only", func(ctx context.Context) {
					cc.scale(ctx, true, -1)
				})
			}
		})
	}

	Context("Scale error recovery", func() {
		It("Should allow reverting a broken scale-up", func(ctx context.Context) {
			// MaxTargets=1 means PVs only created for 1 target
			// Scaling to 2 targets means target-1 has no PV and will be stuck Pending
			cluArgs.MaxTargets = 1
			cluArgs.DisableTargetAntiAffinity = true
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)

			By("Scale up targets beyond available PVs")
			cc.attemptScale(ctx, true, 1)

			By("Wait for target pod to be stuck in Pending")
			Eventually(func(ctx context.Context) bool {
				return cc.hasPendingTargetPod(ctx, 1)
			}, 60*time.Second, 2*time.Second).WithContext(ctx).Should(BeTrue(), "Should have target pod stuck in Pending")

			By("Verify target pod stays stuck in Pending state")
			Consistently(func(ctx context.Context) bool {
				return cc.hasPendingTargetPod(ctx, 1)
			}, 10*time.Second, 2*time.Second).WithContext(ctx).Should(BeTrue(), "Target pod should remain stuck in Pending")

			By("Revert scale back to original size")
			cc.scale(ctx, true, -1)
		})
	})

	Describe("Data-safety tests", func() {
		DescribeTable("Restarting cluster must retain data", func(ctx context.Context, stateStorage *aisv1.StateStorage) {
			if stateStorage != nil {
				cluArgs.StateStorage = stateStorage
			}
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)
			// put objects
			var (
				bck       = aiscmn.Bck{Name: "TEST_BCK_DATA_SAFETY", Provider: aisapc.AIS}
				objPrefix = "test-opr/"
				baseParam = cc.getBaseParams(ctx)
			)
			err := aisapi.CreateBucket(baseParam, bck, nil)
			Expect(err).ShouldNot(HaveOccurred())
			names, failCnt, err := aistutils.PutRandObjs(aistutils.PutObjectsArgs{
				Context:   ctx,
				ProxyURL:  cc.proxyURL,
				Bck:       bck,
				ObjPath:   objPrefix,
				ObjCnt:    10,
				ObjSize:   10 * cos.KiB,
				FixedSize: true,
				CksumType: cos.ChecksumOneXxh,
				IgnoreErr: false,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(failCnt).To(Equal(0))
			tutils.ObjectsShouldExist(cc.getBaseParams(ctx), bck, names...)
			// Restart cluster
			cc.restart(ctx)
			tutils.ObjectsShouldExist(cc.getBaseParams(ctx), bck, names...)
		},
			Entry("with default state storage", nil),
			Entry("with emptyDir state storage", &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}),
		)

		// scaleDownShouldRetainData fills a cluster of cluArgs.Size with objects, scales it down
		// by delta targets, and verifies every object survives.
		scaleDownShouldRetainData := func(ctx context.Context, bckName string, delta int32) {
			By(fmt.Sprintf("Deploy new cluster of size %d", cluArgs.Size))
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)
			By("Create a bucket and put objects")
			var (
				bck        = aiscmn.Bck{Name: bckName, Provider: aisapc.AIS}
				objPrefix  = "test-opr/"
				baseParams = cc.getBaseParams(ctx)
			)
			// TODO: Remove once K8s cluster readiness is tightened to ensure operational readiness.
			Eventually(func() error { return aisapi.CreateBucket(baseParams, bck, nil) }, 5*time.Second).Should(Succeed())
			names, failCnt, err := aistutils.PutRandObjs(aistutils.PutObjectsArgs{
				Context:   ctx,
				ProxyURL:  cc.proxyURL,
				Bck:       bck,
				ObjPath:   objPrefix,
				ObjCnt:    10,
				ObjSize:   10 * cos.KiB,
				FixedSize: true,
				CksumType: cos.ChecksumOneXxh,
				IgnoreErr: false,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(failCnt).To(Equal(0))
			By("Validate the objects exist")
			tutils.ObjectsShouldExist(baseParams, bck, names...)
			By(fmt.Sprintf("Scale down cluster to size %d", cluArgs.Size-delta))
			cc.scale(ctx, false, -delta)
			By("Validate objects exist after scaling")
			tutils.ObjectsShouldExist(cc.getBaseParams(ctx), bck, names...)
		}

		It("Cluster scale down should ensure data safety", func(ctx context.Context) {
			cluArgs.Size = 2
			scaleDownShouldRetainData(ctx, "TEST_BCK_SCALE_DOWN", 1)
		})

		It("Cluster multi-node scale down should ensure data safety in pre-v5.0", func(ctx context.Context) {
			cluArgs.NodeImage = "docker.io/aistorage/aisnode:v4.9"
			cluArgs.InitImage = "docker.io/aistorage/ais-init:v4.9"
			cluArgs.Size = 3
			scaleDownShouldRetainData(ctx, "TEST_BCK_MULTI_SCALE_DOWN", 2)
		})

		It("Upgrade and scale-down in same patch should succeed and retain data", func(ctx context.Context) {
			cluArgs.NodeImage = AISTestCfg.PreviousNodeImage
			cluArgs.InitImage = AISTestCfg.PreviousInitImage
			cluArgs.Size = 3
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)

			By("Create a bucket and put objects")
			var (
				bck       = aiscmn.Bck{Name: "TEST_BCK_UPGRADE_SCALE_DOWN", Provider: aisapc.AIS}
				objPrefix = "test-opr/"
			)
			Eventually(func(ctx context.Context) error { return aisapi.CreateBucket(cc.getBaseParams(ctx), bck, nil) }, 5*time.Second).WithContext(ctx).Should(Succeed())
			names, failCnt, err := aistutils.PutRandObjs(aistutils.PutObjectsArgs{
				Context:   ctx,
				ProxyURL:  cc.proxyURL,
				Bck:       bck,
				ObjPath:   objPrefix,
				ObjCnt:    10,
				ObjSize:   10 * cos.KiB,
				FixedSize: true,
				CksumType: cos.ChecksumOneXxh,
				IgnoreErr: false,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(failCnt).To(Equal(0))
			tutils.ObjectsShouldExist(cc.getBaseParams(ctx), bck, names...)

			By("Simultaneously upgrade images and scale down")
			cc.patchImagesAndScale(ctx, -1)
			cc.verifyPodImages(ctx)
			cc.verifyPodCounts(ctx)

			By("Validate objects exist after upgrade and scale down")
			tutils.ObjectsShouldExist(cc.getBaseParams(ctx), bck, names...)
		})

		It("Upgrade and scale-up in same patch should succeed", func(ctx context.Context) {
			cluArgs.NodeImage = AISTestCfg.PreviousNodeImage
			cluArgs.InitImage = AISTestCfg.PreviousInitImage
			cluArgs.MaxTargets = 2
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)

			By("Simultaneously upgrade images and scale up")
			cc.patchImagesAndScale(ctx, 1)
			cc.verifyPodImages(ctx)
			cc.verifyPodCounts(ctx)
		})

		It("Re-deploying with CleanupData should wipe out all data", func(ctx context.Context) {
			// Default sets CleanupData to true -- wipe when we destroy the cluster
			By("Deploy with CleanupData true")
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)
			By("Create AIS bucket")
			bck := aiscmn.Bck{Name: "TEST_BCK_CLEANUP", Provider: aisapc.AIS}
			err := aisapi.CreateBucket(cc.getBaseParams(ctx), bck, nil)
			Expect(err).ShouldNot(HaveOccurred())
			By("Test putting objects")
			_, failCnt, err := aistutils.PutRandObjs(aistutils.PutObjectsArgs{
				Context:   ctx,
				ProxyURL:  cc.proxyURL,
				Bck:       bck,
				ObjPath:   "test-opr/",
				ObjCnt:    10,
				ObjSize:   10 * cos.KiB,
				FixedSize: true,
				CksumType: cos.ChecksumOneXxh,
				IgnoreErr: false,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(failCnt).To(Equal(0))
			By("Destroy cluster and delete PVs")
			cc.destroy(true /*cleanupPVs*/)
			cc.waitForResourceDeletion(ctx)
			By("Create new cluster with new PVs on the same host mount")
			cluArgs.CleanupMetadata = true
			cc = newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			cc.create(ctx)
			// All data including metadata should be deleted -- bucket should not exist in new cluster
			By("Expect error getting bucket -- all data deleted")
			_, err = aisapi.HeadBucket(cc.getBaseParams(ctx), bck, true)
			Expect(aiscmn.IsStatusNotFound(err)).To(BeTrue())
		})

		It("Re-deploying with CleanupMetadata disabled should recover cluster", func(ctx context.Context) {
			cluArgs.CleanupMetadata = false
			cluArgs.CleanupData = false
			By("Deploy with cleanupMetadata false")
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)
			By("Create AIS bucket")
			bck := aiscmn.Bck{Name: "TEST_BCK_DECOMM", Provider: aisapc.AIS}
			err := aisapi.CreateBucket(cc.getBaseParams(ctx), bck, nil)
			Expect(err).ShouldNot(HaveOccurred())
			By("Test putting objects")
			names, failCnt, err := aistutils.PutRandObjs(aistutils.PutObjectsArgs{
				Context:   ctx,
				ProxyURL:  cc.proxyURL,
				Bck:       bck,
				ObjPath:   "test-opr/",
				ObjCnt:    10,
				ObjSize:   10 * cos.KiB,
				FixedSize: true,
				CksumType: cos.ChecksumOneXxh,
				IgnoreErr: false,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(failCnt).To(Equal(0))
			By("Destroy initial cluster but leave PVs")
			cc.destroyClusterOnly()
			// Cleanup metadata to remove PVCs so we can destroyAndCleanup PVs at the end
			cluArgs.CleanupMetadata = true
			cluArgs.CleanupData = true
			// Same cluster should recover all the same data and metadata
			By("Redeploy with cleanupMetadata true")
			cc.recreate(ctx, cluArgs)
			By("Validate objects from previous cluster still exist")
			tutils.ObjectsShouldExist(cc.getBaseParams(ctx), bck, names...)
		})

		It("Should detect port change when cluster is redeployed with different port", func(ctx context.Context) {
			cluArgs.CleanupMetadata = false
			cluArgs.CleanupData = false
			By("Deploy initial cluster with default ports")
			cc := newClientCluster(ctx, AISTestCfg, WorkerCfg.K8sClient, cluArgs)
			defer func() {
				cc.printLogs(ctx)
				// Ensure final cleanup has CleanupMetadata enabled
				cluArgs.CleanupMetadata = true
				cluArgs.CleanupData = true
				cc.destroyAndCleanup()
			}()
			cc.create(ctx)
			initialURL := cc.getProxyURL(ctx)

			By("Re-deploy cluster with different port")
			cc.destroyClusterOnly()
			cc.cluster = tutils.NewAISClusterNoPV(cluArgs)
			cc.applyDefaultHostPortOffset(cluArgs)
			cc.applyHostPortOffset(int32(5))
			cc.createCluster(ctx, cc.getTimeout(), clusterCreateInterval)
			cc.waitForReadyCluster(ctx)

			newURL := cc.getProxyURL(ctx)
			Expect(newURL).NotTo(Equal(initialURL))
			cc.initClientAccess(ctx)
		})
	})

})
