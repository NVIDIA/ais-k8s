/*
 * Copyright (c) 2024-2026, NVIDIA CORPORATION. All rights reserved.
 */

package aistore

import (
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/NVIDIA/aistore/api/apc"
	"github.com/NVIDIA/aistore/cmn/cos"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	aisclient "github.com/ais-operator/internal/client"
	"github.com/ais-operator/internal/resources/aistore/adminclient"
	"github.com/ais-operator/internal/resources/aistore/cmn"
	"github.com/ais-operator/internal/resources/aistore/proxy"
	"github.com/ais-operator/internal/resources/aistore/target"
	"github.com/ais-operator/internal/resources/ownerref"
	mocks "github.com/ais-operator/internal/services/mocks"
	"github.com/ais-operator/tests/tutils"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	jsoniter "github.com/json-iterator/go"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

var _ = Describe("AIStoreController", func() {
	const (
		aisName   = "ais"
		namespace = "ais-ns"
		nodeName  = "node-1"
		nodeIP    = "10.0.0.1"
	)

	Describe("Reconcile", func() {
		var (
			r         *Reconciler
			c         client.Client
			apiClient *mocks.MockAIStoreClientInterface

			namespace string
			ctx       = context.TODO()
		)

		BeforeEach(func() {
			namespace = "ais-test-" + rand.String(10)
			By(fmt.Sprintf("Using %q namespace", namespace))
			c = k8sClient

			// Setup initial resources.
			err := c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})
			Expect(err).NotTo(HaveOccurred())

			tmpClient := aisclient.NewClient(c, c.Scheme())
			Expect(tmpClient).NotTo(BeNil())

			// Mock the client for AIS API calls
			mockCtrl := gomock.NewController(GinkgoT())
			apiClient = mocks.NewMockAIStoreClientInterface(mockCtrl)
			// Mock the client manager to return the mock client
			clientManager := mocks.NewMockAISClientManagerInterface(mockCtrl)
			clientManager.EXPECT().GetClient(gomock.Any(), gomock.Any()).Return(apiClient, nil).AnyTimes()

			r = NewReconciler(tmpClient, &events.FakeRecorder{}, ctrl.Log, clientManager)
		})

		Describe("Reconcile", func() {
			var (
				ais *aisv1.AIStore
			)

			BeforeEach(func() {
				ais = &aisv1.AIStore{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "ais",
						Namespace: namespace,
					},
					Spec: aisv1.AIStoreSpec{
						InitImage: tutils.DefaultInitImage,
						NodeImage: tutils.DefaultNodeImage,
						ProxySpec: aisv1.DaemonSpec{
							Size: apc.Ptr[int32](1),
							ServiceSpec: aisv1.ServiceSpec{
								PublicPort:       apc.Ptr(intstr.FromInt32(51081)),
								IntraControlPort: apc.Ptr(intstr.FromInt32(51082)),
								IntraDataPort:    apc.Ptr(intstr.FromInt32(51083)),
							},
						},
						TargetSpec: aisv1.TargetSpec{
							DaemonSpec: aisv1.DaemonSpec{
								Size: apc.Ptr[int32](1),
								ServiceSpec: aisv1.ServiceSpec{
									PublicPort:       apc.Ptr(intstr.FromInt32(51081)),
									IntraControlPort: apc.Ptr(intstr.FromInt32(51082)),
									IntraDataPort:    apc.Ptr(intstr.FromInt32(51083)),
								},
							},
							Mounts: []aisv1.Mount{
								{Path: "/data", Size: apc.Ptr(resource.MustParse("10Gi"))},
							},
						},
						StateStorage: &aisv1.StateStorage{
							HostPath: &aisv1.StateHostPathConfig{Prefix: "/ais"},
						},
						ConfigToUpdate: &aisv1.ConfigToUpdate{
							Log: &aisv1.LogConfToUpdate{
								ToStderr: apc.Ptr(true),
							},
						},
					},
				}
				err := c.Create(ctx, ais)
				Expect(err).ToNot(HaveOccurred())
			})

			Describe("Without existing cluster", func() {
				It("should properly sync external edits to owned resources", func() {
					_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: "ais", Namespace: namespace}})
					Expect(err).ToNot(HaveOccurred())

					By("Ensure that the node ID source annotation has been set")
					var reconciled aisv1.AIStore
					err = c.Get(ctx, types.NamespacedName{Name: "ais", Namespace: namespace}, &reconciled)
					Expect(err).ToNot(HaveOccurred())
					Expect(reconciled.Annotations).To(HaveKeyWithValue(cmn.PodDerivedNodeIDsAnnotation, "true"))

					By("Ensure that the RBAC, ConfigMaps, and headless Services have been created")
					for _, obj := range []client.Object{cmn.ServiceAccount(ais), cmn.Role(ais), cmn.RoleBinding(ais)} {
						Expect(c.Get(ctx, client.ObjectKeyFromObject(obj), obj)).To(Succeed())
					}
					for nsName, obj := range map[types.NamespacedName]client.Object{
						proxy.ConfigMapNSName(ais):    &corev1.ConfigMap{},
						target.ConfigMapNSName(ais):   &corev1.ConfigMap{},
						ais.ProxyHeadlessSVCNSName():  &corev1.Service{},
						ais.TargetHeadlessSVCNSName(): &corev1.Service{},
					} {
						Expect(c.Get(ctx, nsName, obj)).To(Succeed(), "%s", nsName)
					}

					By("Ensure that proxy Service has been created")
					var proxyService corev1.Service
					err = c.Get(ctx, types.NamespacedName{Name: "ais-proxy", Namespace: namespace}, &proxyService)
					Expect(err).ToNot(HaveOccurred())
					Expect(proxyService.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP))
					Expect(proxyService.Spec.ClusterIP).To(Equal(corev1.ClusterIPNone))
					Expect(proxyService.Spec.Ports).To(HaveLen(3))

					By("Delete proxy Service")
					err = c.Delete(ctx, &proxyService)
					Expect(err).NotTo(HaveOccurred())

					By("Ensure that Service is gone")
					err = c.Get(ctx, types.NamespacedName{Name: "ais-proxy", Namespace: namespace}, &proxyService)
					Expect(err).To(HaveOccurred())
					Expect(k8serrors.IsNotFound(err)).To(BeTrue())

					By("Reconcile to recreate Service")
					_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: "ais", Namespace: namespace}})
					Expect(err).ToNot(HaveOccurred())

					By("Ensure that proxy Service has been recreated")
					err = c.Get(ctx, types.NamespacedName{Name: "ais-proxy", Namespace: namespace}, &proxyService)
					Expect(err).ToNot(HaveOccurred())
					Expect(proxyService.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP))
					Expect(proxyService.Spec.ClusterIP).To(Equal(corev1.ClusterIPNone))
					Expect(proxyService.Spec.Ports).To(HaveLen(3))
				})

				It("should create proxy StatefulSet when it was removed", func() {
					var ss appsv1.StatefulSet

					By("Check that proxy StatefulSet does not exist")
					err := c.Get(ctx, types.NamespacedName{Name: "ais-proxy", Namespace: namespace}, &ss)
					Expect(err).To(HaveOccurred())

					By("Reconcile to create proxy StatefulSet")
					reconcileProxy(ctx, ais, r)

					By("Ensure that proxy StatefulSet has been created")
					getStatefulSet(ctx, ais, c, "ais-proxy")
				})

				It("should create target StatefulSet when it was removed", func() {
					var ss appsv1.StatefulSet

					By("Check that target StatefulSet does not exist")
					err := c.Get(ctx, types.NamespacedName{Name: "ais-target", Namespace: namespace}, &ss)
					Expect(err).To(HaveOccurred())

					By("Reconcile to create target StatefulSet")
					reconcileTarget(ctx, ais, r)

					By("Ensure that target StatefulSet has been created")
					getStatefulSet(ctx, ais, c, "ais-target")
				})

				It("should properly handle config update", func() {
					By("Update CRD")
					ais.Spec.ConfigToUpdate.Features = apc.Ptr("2568")
					expectedConfig, err := cmn.GenerateGlobalConfig(ais)
					Expect(err).ToNot(HaveOccurred())
					expectedData, err := cmn.MarshalGlobalConfig(ais, expectedConfig)
					Expect(err).ToNot(HaveOccurred())
					expectedHash := cmn.HashGlobalConfig(expectedData)
					err = c.Update(ctx, ais)
					Expect(err).ToNot(HaveOccurred())

					By("Reconcile to propagate config")
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Times(1)
					err = r.handleConfigState(ctx, ais, true /*force*/)
					Expect(err).ToNot(HaveOccurred())

					By("Ensure that config update is propagated to proxies/targets")
					err = c.Get(ctx, types.NamespacedName{Name: ais.Name, Namespace: namespace}, ais)
					Expect(err).ToNot(HaveOccurred())
					Expect(ais.Annotations[cmn.ConfigHashAnnotation]).To(Equal(expectedHash))

					By("Ensure that a repeat with the same config does not result in an API call")
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Times(0)
					err = r.handleConfigState(ctx, ais, false /*force*/)
					Expect(err).ToNot(HaveOccurred())

					By("Ensure that a repeat with the same config and force DOES result in an API call")
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Times(1)
					err = r.handleConfigState(ctx, ais, true /*force*/)
					Expect(err).ToNot(HaveOccurred())
				})

				It("should send the API the same config bytes it writes to the config map", func() {
					By("Set an auth option AIS renamed in v5.0.0")
					ais.Spec.ConfigToUpdate.Auth = &aisv1.AuthConfToUpdate{
						ClusterKey: &aisv1.ClusterKeyConfToUpdate{Enabled: apc.Ptr(true)},
					}
					Expect(c.Update(ctx, ais)).To(Succeed())

					var sent []byte
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).
						DoAndReturn(func(conf jsoniter.RawMessage) error {
							sent = conf
							return nil
						}).Times(1)
					Expect(r.handleConfigState(ctx, ais, true /*force*/)).To(Succeed())

					By("Expect the config map to hold those exact bytes")
					cm, err := cmn.NewGlobalCM(ais)
					Expect(err).ToNot(HaveOccurred())
					Expect(string(sent)).To(Equal(cm.Data[cmn.AISGlobalConfigName]))

					By("Expect the deprecated name in both")
					Expect(string(sent)).To(ContainSubstring(`"cluster_key"`))
					Expect(string(sent)).ToNot(ContainSubstring("intra_cluster"))
				})

				It("should reconcile new init image in spec", func() {
					newImg := "testInitImage"
					createStatefulSets(ctx, c, ais, r)

					By("Update init image in spec and reconcile")
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil).Times(1)
					ais.Spec.InitImage = newImg
					err := c.Update(ctx, ais)
					Expect(err).ToNot(HaveOccurred())
					reconcileProxy(ctx, ais, r)
					reconcileTarget(ctx, ais, r)

					By("Expect statefulset spec to update")
					Eventually(statefulSetsImagesLatest(ctx, c, ais), 30*time.Second, 2*time.Second).Should(Succeed())
				})

				It("should reconcile new aisnode image in spec", func() {
					newImg := "testNodeImage"
					createStatefulSets(ctx, c, ais, r)

					By("Update node image in spec and reconcile")
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil).Times(1)
					ais.Spec.NodeImage = newImg
					err := c.Update(ctx, ais)
					Expect(err).ToNot(HaveOccurred())
					reconcileProxy(ctx, ais, r)
					reconcileTarget(ctx, ais, r)

					By("Expect statefulset spec to update")
					Eventually(statefulSetsImagesLatest(ctx, c, ais), 30*time.Second, 2*time.Second).Should(Succeed())
				})

				It("should reconcile changed container resources", func() {
					createStatefulSets(ctx, c, ais, r)

					By("Update container resources and reconcile")
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil).Times(1)
					expStorage := cmn.DefaultLogsStorageReq + cmn.DefaultConfigStorageReq + cmn.DefaultMiscStorageReq
					ais.Spec.ProxySpec.Resources = corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:              resource.MustParse("100m"),
							corev1.ResourceMemory:           resource.MustParse("100Mi"),
							corev1.ResourceEphemeralStorage: *resource.NewQuantity(expStorage, resource.BinarySI),
						},
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("200Mi"),
						},
					}
					ais.Spec.TargetSpec.Resources = corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:              resource.MustParse("100m"),
							corev1.ResourceMemory:           resource.MustParse("100Mi"),
							corev1.ResourceEphemeralStorage: *resource.NewQuantity(expStorage, resource.BinarySI),
						},
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("200Mi"),
						},
					}
					err := c.Update(ctx, ais)
					Expect(err).ToNot(HaveOccurred())
					reconcileProxy(ctx, ais, r)
					reconcileTarget(ctx, ais, r)

					By("Expect statefulset spec to update")
					Eventually(func(g Gomega) {
						for _, stsType := range []string{"ais-proxy", "ais-target"} {
							ss := getStatefulSet(ctx, ais, c, stsType)
							g.Expect(ss.Spec.Template.Spec.Containers[0].Resources.Requests).To(HaveLen(3))
							g.Expect(ss.Spec.Template.Spec.Containers[0].Resources.Limits).To(HaveLen(2))
						}
					}, 30*time.Second, 2*time.Second).Should(Succeed())
				})

				It("should reconcile changed security context", func() {
					createStatefulSets(ctx, c, ais, r)

					By("Update security context in spec and reconcile")
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil).Times(1)
					ais.Spec.ProxySpec.SecurityContext = &corev1.PodSecurityContext{
						RunAsUser: apc.Ptr(int64(1000)),
					}
					ais.Spec.TargetSpec.SecurityContext = &corev1.PodSecurityContext{
						RunAsUser: apc.Ptr(int64(1000)),
					}
					err := c.Update(ctx, ais)
					Expect(err).ToNot(HaveOccurred())

					reconcileProxy(ctx, ais, r)
					reconcileTarget(ctx, ais, r)

					By("Expect statefulset specs to update")
					Eventually(func(g Gomega) {
						ss := getStatefulSet(ctx, ais, c, "ais-proxy")
						g.Expect(ss.Spec.Template.Spec.SecurityContext.RunAsUser).To(Equal(apc.Ptr(int64(1000))))
					}, 10*time.Second, 2*time.Second).Should(Succeed())
					Eventually(func(g Gomega) {
						ss := getStatefulSet(ctx, ais, c, "ais-target")
						g.Expect(ss.Spec.Template.Spec.SecurityContext.RunAsUser).To(Equal(apc.Ptr(int64(1000))))
					}, 10*time.Second, 2*time.Second).Should(Succeed())
				})

				It("should reconcile cleared security context", func() {
					ais.Spec.ProxySpec.SecurityContext = &corev1.PodSecurityContext{
						RunAsUser: apc.Ptr(int64(1000)),
					}
					ais.Spec.TargetSpec.SecurityContext = &corev1.PodSecurityContext{
						RunAsUser: apc.Ptr(int64(1000)),
					}
					createStatefulSets(ctx, c, ais, r)

					By("Update security context in spec and reconcile")
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil).Times(1)
					ais.Spec.ProxySpec.SecurityContext = nil
					ais.Spec.TargetSpec.SecurityContext = nil
					err := c.Update(ctx, ais)
					Expect(err).ToNot(HaveOccurred())

					reconcileProxy(ctx, ais, r)
					reconcileTarget(ctx, ais, r)

					By("Expect statefulset specs to update to use default pod security context")
					Eventually(func(g Gomega) {
						ss := getStatefulSet(ctx, ais, c, "ais-proxy")
						g.Expect(ss.Spec.Template.Spec.SecurityContext).To(Equal(cmn.DefaultPodSecurityContext()))
					}, 10*time.Second, 2*time.Second).Should(Succeed())
					Eventually(func(g Gomega) {
						ss := getStatefulSet(ctx, ais, c, "ais-target")
						g.Expect(ss.Spec.Template.Spec.SecurityContext).To(Equal(cmn.DefaultPodSecurityContext()))
					}, 10*time.Second, 2*time.Second).Should(Succeed())
				})

				DescribeTable("should reconcile on changed field", func(setField func(ais *aisv1.AIStore), checkField func(g Gomega, podTemplate corev1.PodTemplateSpec)) {
					createStatefulSets(ctx, c, ais, r)

					By("Update field in spec and reconcile")
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil).Times(1)
					setField(ais)
					err := c.Update(ctx, ais)
					Expect(err).ToNot(HaveOccurred())

					reconcileProxy(ctx, ais, r)
					reconcileTarget(ctx, ais, r)

					By("Expect StatefulSet specs to be updated")
					Eventually(func(g Gomega) {
						ss := getStatefulSet(ctx, ais, c, "ais-proxy")
						checkField(g, ss.Spec.Template)
					}, 10*time.Second, 2*time.Second).Should(Succeed())
					Eventually(func(g Gomega) {
						ss := getStatefulSet(ctx, ais, c, "ais-target")
						checkField(g, ss.Spec.Template)
					}, 10*time.Second, 2*time.Second).Should(Succeed())
				},
					Entry("annotations",
						func(ais *aisv1.AIStore) {
							ais.Spec.ProxySpec.Annotations = map[string]string{"key": "value"}
							ais.Spec.TargetSpec.Annotations = map[string]string{"key": "value"}
						},
						func(g Gomega, podTemplate corev1.PodTemplateSpec) {
							g.ExpectWithOffset(1, podTemplate.Annotations["key"]).To(Equal("value"))
						},
					),
					Entry("labels",
						func(ais *aisv1.AIStore) {
							ais.Spec.ProxySpec.Labels = map[string]string{"key": "value"}
							ais.Spec.TargetSpec.Labels = map[string]string{"key": "value"}
						},
						func(g Gomega, podTemplate corev1.PodTemplateSpec) {
							g.ExpectWithOffset(1, podTemplate.Labels["key"]).To(Equal("value"))
						},
					),
					Entry("env",
						func(ais *aisv1.AIStore) {
							ais.Spec.ProxySpec.Env = []corev1.EnvVar{{Name: "key", Value: "value"}}
							ais.Spec.TargetSpec.Env = []corev1.EnvVar{{Name: "key", Value: "value"}}
						},
						func(g Gomega, podTemplate corev1.PodTemplateSpec) {
							g.ExpectWithOffset(1, podTemplate.Spec.Containers[0].Env[0].Name).To(Equal("key"))
						},
					),
				)
			})

			Describe("With existing cluster", func() {
				BeforeEach(func() {
					if existingCluster, _ := cos.ParseBool(os.Getenv("USE_EXISTING_CLUSTER")); !existingCluster {
						Skip("Skipping tests which require existing cluster")
					}
				})

				It("should properly reconcile basic AIStore cluster", func() {
					_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: "ais", Namespace: namespace}})
					Expect(err).ToNot(HaveOccurred())

					var ais aisv1.AIStore
					err = c.Get(ctx, types.NamespacedName{Name: "ais", Namespace: namespace}, &ais)
					Expect(err).ToNot(HaveOccurred())
					Expect(ais.GetFinalizers()).To(HaveLen(1))
					Expect(ais.Annotations).To(HaveKeyWithValue(cmn.PodDerivedNodeIDsAnnotation, "true"))
					Expect(ais.Status.State).To(Equal(aisv1.ClusterInitialized))

					By("Ensure that proxy Service has been created")
					var proxyService corev1.Service
					err = c.Get(ctx, types.NamespacedName{Name: "ais-proxy", Namespace: namespace}, &proxyService)
					Expect(err).ToNot(HaveOccurred())
					Expect(proxyService.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP))
					Expect(proxyService.Spec.ClusterIP).To(Equal(corev1.ClusterIPNone))
					Expect(proxyService.Spec.Ports).To(HaveLen(3))

					By("Ensure that proxy StatefulSet has been created")
					proxySS := getStatefulSet(ctx, &ais, c, "ais-proxy")
					Expect(*proxySS.Spec.Replicas).To(BeEquivalentTo(1))

					By("Waiting for proxies to come up")
					Eventually(proxiesReady(ctx, c, &ais), 2*time.Minute, 5*time.Second).Should(Succeed())

					result, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: "ais", Namespace: namespace}})
					Expect(err).ToNot(HaveOccurred())
					Expect(result.RequeueAfter).To(Not(BeZero()))

					By("Ensure that target Service has been created")
					var targetService corev1.Service
					err = c.Get(ctx, types.NamespacedName{Name: "ais-target", Namespace: namespace}, &targetService)
					Expect(err).ToNot(HaveOccurred())
					Expect(targetService.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP))
					Expect(targetService.Spec.ClusterIP).To(Equal(corev1.ClusterIPNone))
					Expect(targetService.Spec.Ports).To(HaveLen(3))

					By("Ensure that target StatefulSet has been created")
					targetSS := getStatefulSet(ctx, &ais, c, "ais-target")
					Expect(*targetSS.Spec.Replicas).To(BeEquivalentTo(1))

					By("Waiting for targets to come up")
					Eventually(targetsReady(ctx, c, &ais), 2*time.Minute, 5*time.Second).Should(Succeed())

					result, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: "ais", Namespace: namespace}})
					Expect(err).ToNot(HaveOccurred())
					Expect(result.RequeueAfter).To(BeZero())
				})
			})
		})
	})

	Describe("shouldUpdatePodTemplate & syncPodTemplate", func() {
		DescribeTable("should correctly compare pod templates", func(desiredPodTemplate, currentPodTemplate *corev1.PodTemplateSpec, expectedTrigger, expectedSync bool) {
			needsUpdate, _ := shouldUpdatePodTemplate(desiredPodTemplate, currentPodTemplate)
			Expect(needsUpdate).To(Equal(expectedTrigger))

			// Also make sure that when syncing we will correctly update the template.
			synced := syncPodTemplate(desiredPodTemplate, currentPodTemplate)
			Expect(synced).To(Equal(expectedSync))
			equal := equality.Semantic.DeepEqual(desiredPodTemplate, currentPodTemplate)
			Expect(equal).To(BeTrue())
		},
			Entry("different init image",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:old"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
					},
				},
				true,
				true,
			),
			Entry("different node image",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:old"}},
					},
				},
				true,
				true,
			),
			Entry("different resources (empty vs non-empty)",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Name: cmn.AISContainerName, Image: "test:latest"}},
					},
				},
				true,
				true,
			),
			Entry("init container: adding resources when current has none does not trigger sync",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{
							Image: "test:latest",
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU: resource.MustParse("100m"),
								},
							},
						}},
						Containers: []corev1.Container{{Image: "test:latest"}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
					},
				},
				false,
				true,
			),
			Entry("different resources (different values)",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("200m"),
							}},
						}},
					},
				},
				true,
				true,
			),
			Entry("different resources (different types)",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceMemory: resource.MustParse("100m"),
							}},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("200m"),
							}},
						}},
					},
				},
				true,
				true,
			),
			Entry("different env",
				&corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Annotations: map[string]string{
							"key": "value",
						},
					},
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							Env:   []corev1.EnvVar{{Name: "key", Value: "value"}},
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Annotations: map[string]string{
							"key": "value",
						},
					},
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
					},
				},
				true,
				true,
			),
			Entry("different annotations", //nolint:dupl // For now it is okay to duplicate, maybe in the future we will fix it.
				&corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Annotations: map[string]string{
							"key": "value",
						},
					},
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Image: "test:latest",
							Env:   []corev1.EnvVar{{Name: "key", Value: "value"}},
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Image: "test:latest",
							Env:   []corev1.EnvVar{{Name: "key", Value: "value"}},
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
					},
				},
				true,
				true,
			),
			Entry("different labels", //nolint:dupl // For now it is okay to duplicate, maybe in the future we will fix it.
				&corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Labels: map[string]string{
							"key": "value",
						},
					},
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Image: "test:latest",
							Env:   []corev1.EnvVar{{Name: "key", Value: "value"}},
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Image: "test:latest",
							Env:   []corev1.EnvVar{{Name: "key", Value: "value"}},
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
					},
				},
				true,
				true,
			),
			Entry("different security context (empty vs non-empty)",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
						SecurityContext: &corev1.PodSecurityContext{
							RunAsUser: apc.Ptr(int64(1000)),
						},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
					},
				},
				true,
				true,
			),
			Entry("different security context (different values)",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
						SecurityContext: &corev1.PodSecurityContext{
							RunAsUser: apc.Ptr(int64(1000)),
						},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
						SecurityContext: &corev1.PodSecurityContext{
							RunAsUser: apc.Ptr(int64(2000)),
						},
					},
				},
				true,
				true,
			),
			Entry("different container security context (empty vs non-empty)",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							SecurityContext: &corev1.SecurityContext{
								RunAsNonRoot: apc.Ptr(true),
							},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Name: cmn.AISContainerName, Image: "test:latest"}},
					},
				},
				true,
				true,
			),
			Entry("different container security context (different values)",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							SecurityContext: &corev1.SecurityContext{
								RunAsNonRoot: apc.Ptr(true),
							},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							SecurityContext: &corev1.SecurityContext{
								RunAsNonRoot: apc.Ptr(false),
							},
						}},
					},
				},
				true,
				true,
			),
			Entry("different priority class name",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers:    []corev1.Container{{Image: "test:latest"}},
						Containers:        []corev1.Container{{Image: "test:latest"}},
						PriorityClassName: "test-name-1",
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers:    []corev1.Container{{Image: "test:latest"}},
						Containers:        []corev1.Container{{Image: "test:latest"}},
						PriorityClassName: "test-name-2",
					},
				},
				true,
				true,
			),
			Entry("different liveness probe",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							LivenessProbe: &corev1.Probe{
								InitialDelaySeconds: 120,
								PeriodSeconds:       10,
								FailureThreshold:    20,
								TimeoutSeconds:      5,
							},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							LivenessProbe: &corev1.Probe{
								InitialDelaySeconds: 60,
								PeriodSeconds:       5,
								FailureThreshold:    10,
								TimeoutSeconds:      5,
							},
						}},
					},
				},
				true,
				true,
			),
			Entry("different readiness probe",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							ReadinessProbe: &corev1.Probe{
								PeriodSeconds:    15,
								FailureThreshold: 3,
								TimeoutSeconds:   10,
							},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							ReadinessProbe: &corev1.Probe{
								PeriodSeconds:    5,
								FailureThreshold: 5,
								TimeoutSeconds:   5,
							},
						}},
					},
				},
				true,
				true,
			),
			Entry("different startup probe",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							StartupProbe: &corev1.Probe{
								PeriodSeconds:    10,
								FailureThreshold: 60,
								TimeoutSeconds:   5,
							},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							StartupProbe: &corev1.Probe{
								PeriodSeconds:    5,
								FailureThreshold: 30,
								TimeoutSeconds:   5,
							},
						}},
					},
				},
				true,
				true,
			),
			Entry("different volumes",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
						Volumes: []corev1.Volume{
							{
								Name: "configmap",
								VolumeSource: corev1.VolumeSource{
									ConfigMap: &corev1.ConfigMapVolumeSource{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: "name-1",
										},
									},
								},
							},
						},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers:     []corev1.Container{{Image: "test:latest"}},
						Volumes: []corev1.Volume{
							{
								Name: "configmap",
								VolumeSource: corev1.VolumeSource{
									ConfigMap: &corev1.ConfigMapVolumeSource{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: "name-2",
										},
									},
								},
							},
						},
					},
				},
				true,
				true,
			),
			Entry("no update needed",
				&corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Annotations: map[string]string{
							"key": "value",
						},
						Labels: map[string]string{
							"key": "value",
						},
					},
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Image: "test:latest",
							Env:   []corev1.EnvVar{{Name: "key", Value: "value"}},
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
						PriorityClassName: "priority-class-name",
						SecurityContext: &corev1.PodSecurityContext{
							RunAsUser: apc.Ptr(int64(0)),
						},
						Volumes: []corev1.Volume{
							{
								Name: "configmap",
								VolumeSource: corev1.VolumeSource{
									ConfigMap: &corev1.ConfigMapVolumeSource{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: "name",
										},
									},
								},
							},
						},
					},
				},
				&corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Annotations: map[string]string{
							"key": "value",
						},
						Labels: map[string]string{
							"key": "value",
						},
					},
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Image: "test:latest",
							Env:   []corev1.EnvVar{{Name: "key", Value: "value"}},
							Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("100m"),
							}},
						}},
						PriorityClassName: "priority-class-name",
						SecurityContext: &corev1.PodSecurityContext{
							RunAsUser: apc.Ptr(int64(0)),
						},
						Volumes: []corev1.Volume{
							{
								Name: "configmap",
								VolumeSource: corev1.VolumeSource{
									ConfigMap: &corev1.ConfigMapVolumeSource{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: "name",
										},
									},
								},
							},
						},
					},
				},
				false,
				false,
			),
			Entry("env var removed from slice",
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							Env:   []corev1.EnvVar{{Name: "MY_NODE", Value: "node1"}, {Name: "MY_POD", Value: "pod1"}},
						}},
					},
				},
				&corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						InitContainers: []corev1.Container{{Image: "test:latest"}},
						Containers: []corev1.Container{{
							Name:  cmn.AISContainerName,
							Image: "test:latest",
							Env:   []corev1.EnvVar{{Name: "MY_NODE", Value: "node1"}, {Name: "MY_POD", Value: "pod1"}, {Name: "REMOVED_ENV", Value: "val"}},
						}},
					},
				},
				true,
				true,
			),
		)
	})
	Describe("cluster certificate hosts", func() {
		const (
			targetLBIP  = "203.0.113.10"
			proxyLBHost = "proxy-lb.example.com"
			autoNode    = "auto-node"
		)

		lbService := func(lbLabel string, ingress corev1.LoadBalancerIngress) *corev1.Service {
			return &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      aisName + "-" + lbLabel,
					Namespace: namespace,
					Labels:    cmn.NewServiceLabels(aisName, lbLabel),
				},
				Status: corev1.ServiceStatus{LoadBalancer: corev1.LoadBalancerStatus{
					Ingress: []corev1.LoadBalancerIngress{ingress},
				}},
			}
		}
		publicTLS := func() *aisv1.TLSSpec {
			return &aisv1.TLSSpec{Public: &aisv1.PublicTLSSpec{SecretName: apc.Ptr("pub")}}
		}

		node := newTestNode(nodeName, nodeIP)

		DescribeTable("adds only the hosts that the spec advertises",
			func(ctx SpecContext, mode aisv1.PubNetDNSMode, configure func(*aisv1.AIStore), want ...string) {
				c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(
					node,
					lbService(target.ServiceLabelLB, corev1.LoadBalancerIngress{IP: targetLBIP}),
					lbService(proxy.ServiceLabelLB, corev1.LoadBalancerIngress{Hostname: proxyLBHost}),
				).Build()
				r := &Reconciler{k8sClient: aisclient.NewClient(c, scheme.Scheme)}
				ais := &aisv1.AIStore{
					ObjectMeta: metav1.ObjectMeta{Name: aisName, Namespace: namespace},
					Spec:       aisv1.AIStoreSpec{PublicNetDNSMode: &mode},
				}
				configure(ais)
				if ais.Spec.TLS == nil {
					ais.Spec.TLS = &aisv1.TLSSpec{}
				}
				ais.Spec.TLS.Certificate = &aisv1.TLSCertificateConfig{}

				hosts, err := r.clusterCertHosts(ctx, ais)
				Expect(err).ToNot(HaveOccurred())
				slices.Sort(hosts)
				Expect(slices.Compact(hosts)).To(ConsistOf(want))

				hasNodeHosts := slices.ContainsFunc(want, func(h string) bool { return h != targetLBIP && h != proxyLBHost })
				Expect(r.nodeAffectsTLSCertificate(ctx, node, ais)).To(Equal(hasNodeHosts))
			},
			Entry("no host networking, host port, or external access", aisv1.PubNetDNSModeIP,
				func(*aisv1.AIStore) {}),
			Entry("target host port in IP mode", aisv1.PubNetDNSModeIP,
				func(a *aisv1.AIStore) { a.Spec.TargetSpec.HostPort = apc.Ptr[int32](51081) }, nodeIP),
			Entry("target host port in Node mode", aisv1.PubNetDNSModeNode,
				func(a *aisv1.AIStore) { a.Spec.TargetSpec.HostPort = apc.Ptr[int32](51081) }, nodeName),
			Entry("target host port in Pod mode", aisv1.PubNetDNSModePod,
				func(a *aisv1.AIStore) { a.Spec.TargetSpec.HostPort = apc.Ptr[int32](51081) }),
			Entry("autoscaled target host port in Node mode", aisv1.PubNetDNSModeNode,
				func(a *aisv1.AIStore) {
					a.Spec.TargetSpec.HostPort = apc.Ptr[int32](51081)
					a.Spec.TargetSpec.Size = apc.Ptr[int32](-1)
					a.Status.AutoScaleStatus.ExpectedTargetNodes = []string{autoNode}
				}, autoNode),
			Entry("target host networking in IP mode", aisv1.PubNetDNSModeIP,
				func(a *aisv1.AIStore) { a.Spec.TargetSpec.HostNetwork = apc.Ptr(true) }, nodeIP),
			Entry("target host networking in IP mode with public TLS", aisv1.PubNetDNSModeIP,
				func(a *aisv1.AIStore) {
					a.Spec.TargetSpec.HostNetwork = apc.Ptr(true)
					a.Spec.TLS = publicTLS()
				}, nodeIP),
			Entry("target host networking and external access in IP mode", aisv1.PubNetDNSModeIP,
				func(a *aisv1.AIStore) {
					a.Spec.TargetSpec.HostNetwork = apc.Ptr(true)
					a.Spec.TargetSpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
				}, nodeIP, targetLBIP),
			Entry("target host networking with a public domain in IP mode", aisv1.PubNetDNSModeIP,
				func(a *aisv1.AIStore) {
					a.Spec.TargetSpec.HostNetwork = apc.Ptr(true)
					a.Spec.TargetSpec.ExternalAccess = &aisv1.ExternalAccessSpec{DNS: &aisv1.ExternalDNSSpec{Domain: "ais.example.com"}}
					a.Spec.TLS = publicTLS()
				}),
			Entry("target host port with public TLS", aisv1.PubNetDNSModeIP,
				func(a *aisv1.AIStore) {
					a.Spec.TargetSpec.HostPort = apc.Ptr[int32](51081)
					a.Spec.TLS = publicTLS()
				}),
			Entry("target external access", aisv1.PubNetDNSModeIP,
				func(a *aisv1.AIStore) {
					a.Spec.TargetSpec.HostPort = apc.Ptr[int32](51081)
					a.Spec.TargetSpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
				}, targetLBIP),
			Entry("target and proxy external access in Pod mode", aisv1.PubNetDNSModePod,
				func(a *aisv1.AIStore) {
					a.Spec.TargetSpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
					a.Spec.ProxySpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
				}, targetLBIP, proxyLBHost),
			Entry("proxy host port and external access", aisv1.PubNetDNSModeIP,
				func(a *aisv1.AIStore) {
					a.Spec.ProxySpec.HostPort = apc.Ptr[int32](51080)
					a.Spec.ProxySpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
				}, nodeIP, proxyLBHost),
			Entry("proxy host port and external access with public TLS", aisv1.PubNetDNSModeIP,
				func(a *aisv1.AIStore) {
					a.Spec.ProxySpec.HostPort = apc.Ptr[int32](51080)
					a.Spec.TargetSpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
					a.Spec.ProxySpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
					a.Spec.TLS = publicTLS()
				}),
		)

		It("excludes nodes that do not match the node selector", func(ctx SpecContext) {
			selected := newTestNode(nodeName, nodeIP)
			selected.Labels = map[string]string{"ais-node": "true"}
			other := newTestNode("node-2", "10.0.0.2")
			c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(selected, other).Build()
			r := &Reconciler{k8sClient: aisclient.NewClient(c, scheme.Scheme)}
			ais := &aisv1.AIStore{
				ObjectMeta: metav1.ObjectMeta{Name: aisName, Namespace: namespace},
				Spec: aisv1.AIStoreSpec{
					PublicNetDNSMode: apc.Ptr(aisv1.PubNetDNSModeIP),
					TLS:              &aisv1.TLSSpec{Certificate: &aisv1.TLSCertificateConfig{}},
					TargetSpec: aisv1.TargetSpec{DaemonSpec: aisv1.DaemonSpec{
						HostPort:     apc.Ptr[int32](51081),
						NodeSelector: map[string]string{"ais-node": "true"},
					}},
				},
			}

			hosts, err := r.clusterCertHosts(ctx, ais)
			Expect(err).ToNot(HaveOccurred())
			Expect(hosts).To(ConsistOf(nodeIP))
			Expect(r.nodeAffectsTLSCertificate(ctx, selected, ais)).To(BeTrue())
			Expect(r.nodeAffectsTLSCertificate(ctx, other, ais)).To(BeFalse())
		})
	})

	Describe("Reconcile with a fake client", func() {
		var (
			c   client.Client
			r   *Reconciler
			key = types.NamespacedName{Name: aisName, Namespace: namespace}
		)

		BeforeEach(func(ctx SpecContext) {
			c = fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(newTestNode(nodeName, nodeIP)).
				WithStatusSubresource(&aisv1.AIStore{}).Build()
			mockCtrl := gomock.NewController(GinkgoT())
			clientManager := mocks.NewMockAISClientManagerInterface(mockCtrl)
			clientManager.EXPECT().GetClient(gomock.Any(), gomock.Any()).
				Return(mocks.NewMockAIStoreClientInterface(mockCtrl), nil).AnyTimes()
			r = NewReconciler(aisclient.NewClient(c, scheme.Scheme), &events.FakeRecorder{}, ctrl.Log, clientManager)

			Expect(c.Create(ctx, &aisv1.AIStore{
				ObjectMeta: metav1.ObjectMeta{Name: aisName, Namespace: namespace},
				Spec: aisv1.AIStoreSpec{
					InitImage:    "init:test",
					NodeImage:    "node:test",
					StateStorage: &aisv1.StateStorage{HostPath: &aisv1.StateHostPathConfig{Prefix: "/ais"}},
					TLS:          &aisv1.TLSSpec{Certificate: &aisv1.TLSCertificateConfig{}},
					ProxySpec:    aisv1.DaemonSpec{Size: apc.Ptr[int32](1)},
					TargetSpec: aisv1.TargetSpec{
						DaemonSpec: aisv1.DaemonSpec{Size: apc.Ptr[int32](1), HostPort: apc.Ptr[int32](51081)},
						Mounts:     []aisv1.Mount{{Path: "/data"}},
					},
				},
			})).To(Succeed())
		})

		// updateAndReconcile applies `mutate` to the stored AIStore and reconciles it. The first pass only
		// adds the finalizer, so it reconciles twice.
		updateAndReconcile := func(ctx SpecContext, mutate func(*aisv1.AIStore)) *aisv1.AIStore {
			ais := &aisv1.AIStore{}
			Expect(c.Get(ctx, key, ais)).To(Succeed())
			mutate(ais)
			Expect(c.Update(ctx, ais)).To(Succeed())
			for range 2 {
				_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
				Expect(err).ToNot(HaveOccurred())
			}
			return ais
		}

		DescribeTable("keeps the pod-derived node ID annotation only without a hostPath target mount",
			func(ctx SpecContext, mutate func(*aisv1.AIStore), wantAnnotation bool) {
				updateAndReconcile(ctx, mutate)

				ais := &aisv1.AIStore{}
				Expect(c.Get(ctx, key, ais)).To(Succeed())
				if wantAnnotation {
					Expect(ais.Annotations).To(HaveKeyWithValue(cmn.PodDerivedNodeIDsAnnotation, "true"))
				} else {
					Expect(ais.Annotations).ToNot(HaveKey(cmn.PodDerivedNodeIDsAnnotation))
				}
			},
			Entry("hostPath target mount", func(a *aisv1.AIStore) {
				a.Spec.TargetSpec.Mounts[0].UseHostPath = apc.Ptr(true)
			}, false),
			Entry("hostPath state without hostPath target mount", func(*aisv1.AIStore) {}, true),
			Entry("existing annotation with hostPath target mount", func(a *aisv1.AIStore) {
				a.Annotations = map[string]string{cmn.PodDerivedNodeIDsAnnotation: "true"}
				a.Spec.TargetSpec.Mounts[0].UseHostPath = apc.Ptr(true)
			}, false),
			Entry("existing annotation without hostPath target mount", func(a *aisv1.AIStore) {
				a.Annotations = map[string]string{cmn.PodDerivedNodeIDsAnnotation: "true"}
			}, true),
		)

		It("removes the pod-derived node ID annotation from a running cluster with a hostPath target mount", func(ctx SpecContext) {
			ais := &aisv1.AIStore{}
			Expect(c.Get(ctx, key, ais)).To(Succeed())
			ais.Annotations = map[string]string{cmn.PodDerivedNodeIDsAnnotation: "true"}
			ais.Spec.TargetSpec.Mounts[0].UseHostPath = apc.Ptr(true)
			// Shutdown makes the reconcile return before it reaches the AIS client.
			ais.Spec.ShutdownCluster = apc.Ptr(true)
			Expect(c.Update(ctx, ais)).To(Succeed())
			ais.Status.State = aisv1.ClusterShutdown
			Expect(c.Status().Update(ctx, ais)).To(Succeed())

			_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
			Expect(err).ToNot(HaveOccurred())

			Expect(c.Get(ctx, key, ais)).To(Succeed())
			Expect(ais.Annotations).ToNot(HaveKey(cmn.PodDerivedNodeIDsAnnotation))
		})

		Describe("shutdown and resume", func() {
			// setUp stores a cluster in `state` that should run, with both StatefulSets at 0 replicas.
			setUp := func(ctx SpecContext, state aisv1.ClusterState) *aisv1.AIStore {
				ais := &aisv1.AIStore{}
				Expect(c.Get(ctx, key, ais)).To(Succeed())
				controllerutil.AddFinalizer(ais, aisFinalizer)
				ais.Spec.ShutdownCluster = apc.Ptr(false)
				ais.Spec.ProxySpec.Size = apc.Ptr[int32](3)
				ais.Spec.TargetSpec.Size = apc.Ptr[int32](2)
				Expect(c.Update(ctx, ais)).To(Succeed())
				ais.Status.State = state
				Expect(c.Status().Update(ctx, ais)).To(Succeed())
				Expect(c.Create(ctx, controlledBy(ais, proxy.NewProxyStatefulSet(ais, 0)))).To(Succeed())
				Expect(c.Create(ctx, controlledBy(ais, target.NewTargetSS(ais, 0)))).To(Succeed())
				return ais
			}
			getSS := func(ctx SpecContext, name types.NamespacedName) *appsv1.StatefulSet {
				ss := &appsv1.StatefulSet{}
				Expect(c.Get(ctx, name, ss)).To(Succeed())
				return ss
			}

			DescribeTable("scales the proxy and target StatefulSets up together on resume",
				func(ctx SpecContext, targetMissing bool) {
					ais := setUp(ctx, aisv1.ClusterShutdown)
					if targetMissing {
						Expect(c.Delete(ctx, getSS(ctx, target.StatefulSetNSName(ais)))).To(Succeed())
					}

					_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
					Expect(err).ToNot(HaveOccurred())

					Expect(*getSS(ctx, proxy.StatefulSetNSName(ais)).Spec.Replicas).To(Equal(ais.GetProxySize()))
					Expect(*getSS(ctx, target.StatefulSetNSName(ais)).Spec.Replicas).To(Equal(ais.GetTargetSize()))
					Expect(c.Get(ctx, key, ais)).To(Succeed())
					Expect(ais.HasState(aisv1.ClusterUpgrading)).To(BeTrue())
				},
				Entry("with both StatefulSets present", false),
				Entry("with the target StatefulSet missing", true),
			)

			DescribeTable("completes a canceled shutdown before resuming",
				func(ctx SpecContext, targetMissing bool) {
					ais := setUp(ctx, aisv1.ClusterShuttingDown)
					if targetMissing {
						Expect(c.Delete(ctx, getSS(ctx, target.StatefulSetNSName(ais)))).To(Succeed())
					}

					_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
					Expect(err).ToNot(HaveOccurred())
					Expect(*getSS(ctx, proxy.StatefulSetNSName(ais)).Spec.Replicas).To(BeZero())
					Expect(c.Get(ctx, key, ais)).To(Succeed())
					Expect(ais.HasState(aisv1.ClusterShutdown)).To(BeTrue())

					_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: key})
					Expect(err).ToNot(HaveOccurred())
					Expect(*getSS(ctx, proxy.StatefulSetNSName(ais)).Spec.Replicas).To(Equal(ais.GetProxySize()))
					Expect(*getSS(ctx, target.StatefulSetNSName(ais)).Spec.Replicas).To(Equal(ais.GetTargetSize()))
				},
				Entry("with both StatefulSets present", false),
				Entry("with the target StatefulSet missing", true),
			)
		})

		It("rewrites the Certificate SANs as the public network DNS mode changes", func(ctx SpecContext) {
			for _, step := range []struct {
				mode                 aisv1.PubNetDNSMode
				wantName, wantIPAddr bool
			}{
				{aisv1.PubNetDNSModeNode, true, false},
				{aisv1.PubNetDNSModeIP, false, true},
			} {
				ais := updateAndReconcile(ctx, func(a *aisv1.AIStore) { a.Spec.PublicNetDNSMode = apc.Ptr(step.mode) })

				cert := &certmanagerv1.Certificate{}
				Expect(c.Get(ctx, client.ObjectKeyFromObject(cmn.TLSCertificate(ais)), cert)).To(Succeed())
				Expect(slices.Contains(cert.Spec.DNSNames, nodeName)).To(Equal(step.wantName), "mode %s", step.mode)
				Expect(slices.Contains(cert.Spec.IPAddresses, nodeIP)).To(Equal(step.wantIPAddr), "mode %s", step.mode)
			}
		})

		It("records schedulable and pod-running nodes as the autoscale target nodes", func(ctx SpecContext) {
			newLabeledNode := func(name string, taints ...corev1.Taint) *corev1.Node {
				node := newTestNode(name, "10.0.1.1")
				node.Labels = map[string]string{"ais-node": "true"}
				node.Spec.Taints = taints
				return node
			}
			noSchedule := corev1.Taint{Key: "dedicated", Effect: corev1.TaintEffectNoSchedule}
			// node-1 from BeforeEach has no label. node-c is tainted and runs no pod.
			for _, node := range []*corev1.Node{
				newLabeledNode("node-a"), newLabeledNode("node-b", noSchedule), newLabeledNode("node-c", noSchedule),
			} {
				Expect(c.Create(ctx, node)).To(Succeed())
			}
			// node-b is tainted but still runs a target pod, so it stays in the expected nodes.
			podLabels := target.SelectorLabels(&aisv1.AIStore{ObjectMeta: metav1.ObjectMeta{Name: aisName}})
			podLabels[ownerref.ManagedByLabel] = ownerref.ManagedByValue
			Expect(c.Create(ctx, &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "ais-target-0", Namespace: namespace, Labels: podLabels},
				Spec:       corev1.PodSpec{NodeName: "node-b"},
			})).To(Succeed())

			updateAndReconcile(ctx, func(a *aisv1.AIStore) {
				a.Spec.TargetSpec.Size = apc.Ptr[int32](-1)
				a.Spec.TargetSpec.NodeSelector = map[string]string{"ais-node": "true"}
			})

			ais := &aisv1.AIStore{}
			Expect(c.Get(ctx, key, ais)).To(Succeed())
			Expect(ais.Status.AutoScaleStatus.ExpectedTargetNodes).To(Equal([]string{"node-a", "node-b"}))
		})

		It("creates the admin client Deployment when enabled and removes it when disabled", func(ctx SpecContext) {
			for _, enabled := range []bool{true, false} {
				ais := updateAndReconcile(ctx, func(a *aisv1.AIStore) {
					a.Spec.AdminClient = &aisv1.AdminClientSpec{Enabled: apc.Ptr(enabled)}
				})

				err := c.Get(ctx, adminclient.DeploymentNSName(ais), &appsv1.Deployment{})
				Expect(k8serrors.IsNotFound(err)).To(Equal(!enabled))
			}
		})
	})

	Describe("client ServiceAccount lifecycle", func() {
		newAIS := func() *aisv1.AIStore {
			return &aisv1.AIStore{ObjectMeta: metav1.ObjectMeta{
				Name: aisName, Namespace: namespace, UID: "ais-uid",
			}}
		}
		newServiceAccount := func(ais *aisv1.AIStore) *corev1.ServiceAccount {
			nsName := adminclient.DeploymentNSName(ais)
			return &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
				Name: nsName.Name, Namespace: nsName.Namespace,
			}}
		}

		reconcilerWithSA := func(sa *corev1.ServiceAccount) *Reconciler {
			builder := fake.NewClientBuilder().WithScheme(scheme.Scheme)
			if sa != nil {
				builder = builder.WithObjects(sa)
			}
			return &Reconciler{k8sClient: aisclient.NewClient(builder.Build(), scheme.Scheme)}
		}

		It("deletes an account owned by the CR", func(ctx SpecContext) {
			ais := newAIS()
			sa := newServiceAccount(ais)
			Expect(controllerutil.SetControllerReference(ais, sa, scheme.Scheme)).To(Succeed())
			r := reconcilerWithSA(sa)

			deleted, err := r.removeClientServiceAccount(ctx, ais)
			Expect(err).ToNot(HaveOccurred())
			Expect(deleted).To(BeTrue())

			err = r.k8sClient.Get(ctx, adminclient.DeploymentNSName(ais), &corev1.ServiceAccount{})
			Expect(k8serrors.IsNotFound(err)).To(BeTrue())
		})

		It("preserves a same-named account the CR does not own", func(ctx SpecContext) {
			ais := newAIS()
			r := reconcilerWithSA(newServiceAccount(ais))

			deleted, err := r.removeClientServiceAccount(ctx, ais)
			Expect(err).ToNot(HaveOccurred())
			Expect(deleted).To(BeFalse())

			err = r.k8sClient.Get(ctx, adminclient.DeploymentNSName(ais), &corev1.ServiceAccount{})
			Expect(err).ToNot(HaveOccurred())
		})

		It("rejects a same-named account when reconciling the admin client", func(ctx SpecContext) {
			ais := newAIS()
			r := reconcilerWithSA(newServiceAccount(ais))

			err := r.reconcileClientServiceAccount(ctx, ais, adminclient.Config{SubjectTokenAudience: "token-service"})

			Expect(err).To(MatchError(ContainSubstring("exists but is not managed by this AIStore CR")))
		})

		It("reconciles labels on an owned account", func(ctx SpecContext) {
			ais := newAIS()
			sa := newServiceAccount(ais)
			Expect(controllerutil.SetControllerReference(ais, sa, scheme.Scheme)).To(Succeed())
			r := reconcilerWithSA(sa)

			err := r.reconcileClientServiceAccount(ctx, ais, adminclient.Config{SubjectTokenAudience: "token-service"})
			Expect(err).ToNot(HaveOccurred())

			updated := &corev1.ServiceAccount{}
			Expect(r.k8sClient.Get(ctx, adminclient.DeploymentNSName(ais), updated)).To(Succeed())
			Expect(updated.Labels).To(HaveKeyWithValue(ownerref.ManagedByLabel, ownerref.ManagedByValue))
			Expect(updated.Labels).To(HaveKeyWithValue(cmn.LabelComponentPrefixed, adminclient.ComponentLabelValue))
		})

		It("reports nothing deleted when no account exists", func(ctx SpecContext) {
			deleted, err := reconcilerWithSA(nil).removeClientServiceAccount(ctx, newAIS())
			Expect(err).ToNot(HaveOccurred())
			Expect(deleted).To(BeFalse())
		})
	})

	Describe("ETL RBAC", func() {
		It("grants only read access to the Role until ETL is enabled", func(ctx SpecContext) {
			ais := &aisv1.AIStore{ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: "ais-ns", UID: "ais-uid"}}
			r := &Reconciler{k8sClient: aisclient.NewClient(fake.NewClientBuilder().WithScheme(scheme.Scheme).Build(), scheme.Scheme)}
			rules := func() []rbacv1.PolicyRule {
				role := cmn.Role(ais)
				Expect(r.k8sClient.Get(ctx, client.ObjectKeyFromObject(role), role)).To(Succeed())
				return role.Rules
			}
			readOnly := []rbacv1.PolicyRule{
				{APIGroups: []string{""}, Resources: []string{"pods", "services"}, Verbs: []string{"get"}},
			}
			etl := []rbacv1.PolicyRule{
				{
					APIGroups: []string{""},
					Resources: []string{"pods", "services"},
					Verbs:     []string{"get", "list", "watch", "create", "update", "delete"},
				},
				{APIGroups: []string{""}, Resources: []string{"pods/log"}, Verbs: []string{"get"}},
			}

			Expect(r.createOrUpdateRBACResources(ctx, ais)).To(Succeed())
			Expect(r.k8sClient.Get(ctx, client.ObjectKeyFromObject(cmn.RoleBinding(ais)), cmn.RoleBinding(ais))).To(Succeed())
			Expect(rules()).To(Equal(readOnly))

			ais.Spec.ETL = &aisv1.ETLSpec{Enabled: true}
			Expect(r.createOrUpdateRBACResources(ctx, ais)).To(Succeed())
			Expect(rules()).To(Equal(etl))

			ais.Spec.ETL.Enabled = false
			Expect(r.createOrUpdateRBACResources(ctx, ais)).To(Succeed())
			Expect(rules()).To(Equal(readOnly))
		})
	})

	Describe("shouldUpdatePVCRetentionPolicy", func() {
		DescribeTable("should correctly compare PVC retention policy", func(desiredSyncPolicy, currentSyncPolicy *appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy, expectedResult bool) {
			needsUpdate := shouldUpdatePVCRetentionPolicy(desiredSyncPolicy, currentSyncPolicy)
			Expect(needsUpdate).To(Equal(expectedResult))
		},
			Entry("desired policy nil, current policy nil",
				nil,
				nil,
				false,
			),
			Entry("desired policy nil, current policy default value",
				nil,
				&appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
					WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
					WhenScaled:  appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
				},
				false,
			),
			Entry("desired policy set, current policy nil",
				&appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
					WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
					WhenScaled:  appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
				},
				nil,
				// This case happens if the kubernetes control plane is too old to support StatefulSet PVC retention policies.
				// We'll still try to set the field in this case, which will cause an error and make it apparent to the user that
				// they need to update kubernetes.
				true,
			),
			Entry("desired policy == current policy",
				&appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
					WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
					WhenScaled:  appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
				},
				&appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
					WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
					WhenScaled:  appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
				},
				false,
			),
			Entry("desired policy != current policy",
				&appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
					WhenDeleted: appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
					WhenScaled:  appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
				},
				&appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
					WhenDeleted: appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
					WhenScaled:  appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
				},
				true,
			),
		)
	})
})

func statefulSetsImagesLatest(ctx context.Context, c client.Client, ais *aisv1.AIStore) func(g Gomega) {
	return func(g Gomega) {
		for _, stsType := range []string{"ais-proxy", "ais-target"} {
			ss := getStatefulSet(ctx, ais, c, stsType)
			g.Expect(ss.Spec.Template.Spec.InitContainers[0].Image).To(BeEquivalentTo(ais.Spec.InitImage))
			g.Expect(ss.Spec.Template.Spec.Containers[0].Image).To(BeEquivalentTo(ais.Spec.NodeImage))
		}
	}
}

func proxiesReady(ctx context.Context, c client.Client, ais *aisv1.AIStore) func(g Gomega) {
	return func(g Gomega) {
		ss := getStatefulSet(ctx, ais, c, "ais-proxy")
		g.Expect(ss.Spec.Template.Spec.InitContainers[0].Image).To(BeEquivalentTo(ais.Spec.InitImage))
		g.Expect(ss.Spec.Template.Spec.Containers[0].Image).To(BeEquivalentTo(ais.Spec.NodeImage))
		g.Expect(ss.Status.Replicas).To(BeEquivalentTo(1))
		g.Expect(ss.Status.ReadyReplicas).To(BeEquivalentTo(1), "%v", ss.Status.Conditions)
	}
}

func targetsReady(ctx context.Context, c client.Client, ais *aisv1.AIStore) func(g Gomega) {
	return func(g Gomega) {
		ss := getStatefulSet(ctx, ais, c, "ais-target")
		g.Expect(ss.Spec.Template.Spec.InitContainers[0].Image).To(BeEquivalentTo(ais.Spec.InitImage))
		g.Expect(ss.Spec.Template.Spec.Containers[0].Image).To(BeEquivalentTo(ais.Spec.NodeImage))
		g.Expect(ss.Status.Replicas).To(BeEquivalentTo(1))
		g.Expect(ss.Status.ReadyReplicas).To(BeEquivalentTo(1), "%v", ss.Status.Conditions)
	}
}

func createStatefulSets(ctx context.Context, c client.Client, ais *aisv1.AIStore, r *Reconciler) {
	By("Reconcile to create StatefulSets")
	reconcileProxy(ctx, ais, r)
	reconcileTarget(ctx, ais, r)

	By("Ensure that StatefulSets have been created and set status replicas to match spec")
	for _, ssName := range []string{"ais-proxy", "ais-target"} {
		ss := getStatefulSet(ctx, ais, c, ssName)
		ss.Status.Replicas = *ss.Spec.Replicas
		ss.Status.ObservedGeneration = ss.Generation
		Expect(c.Status().Update(ctx, &ss)).To(Succeed())
	}
}

func newTestNode(name, ip string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{
			{Type: corev1.NodeInternalIP, Address: ip},
		}},
	}
}

func getStatefulSet(ctx context.Context, ais *aisv1.AIStore, c client.Client, ssName string) (ss appsv1.StatefulSet) {
	err := c.Get(ctx, types.NamespacedName{Name: ssName, Namespace: ais.Namespace}, &ss)
	Expect(err).ToNot(HaveOccurred())
	return
}

func reconcileTarget(ctx context.Context, ais *aisv1.AIStore, r *Reconciler) {
	By("Reconcile targets")
	result, err := r.handleTargetState(ctx, ais)
	Expect(err).ToNot(HaveOccurred())
	Expect(result.RequeueAfter).To(Not(BeNil()))
}

func reconcileProxy(ctx context.Context, ais *aisv1.AIStore, r *Reconciler) {
	By("Reconcile proxies")
	result, err := r.handleProxyState(ctx, ais)
	Expect(err).ToNot(HaveOccurred())
	Expect(result.RequeueAfter).To(Not(BeNil()))
}

func expectOnDeleteBeforeTemplateUpdate(ctx context.Context, ais *aisv1.AIStore, r *Reconciler, ssName string,
	reconcile func(context.Context, *aisv1.AIStore, *Reconciler),
) {
	reconcile(ctx, ais, r)
	oldImg := ais.Spec.NodeImage

	By("Set the statefulset to RollingUpdate")
	ss := getStatefulSet(ctx, ais, k8sClient, ssName)
	ss.Spec.UpdateStrategy = appsv1.StatefulSetUpdateStrategy{Type: appsv1.RollingUpdateStatefulSetStrategyType}
	Expect(k8sClient.Update(ctx, &ss)).To(Succeed())
	ss.Status.Replicas = *ss.Spec.Replicas
	ss.Status.ObservedGeneration = ss.Generation
	Expect(k8sClient.Status().Update(ctx, &ss)).To(Succeed())

	By("Update node image in spec and reconcile")
	ais.Spec.NodeImage = "testNodeImage"
	Expect(k8sClient.Update(ctx, ais)).To(Succeed())
	reconcile(ctx, ais, r)

	By("Expect the update strategy to change before the pod template")
	ss = getStatefulSet(ctx, ais, k8sClient, ssName)
	Expect(ss.Spec.UpdateStrategy.Type).To(Equal(appsv1.OnDeleteStatefulSetStrategyType))
	Expect(ss.Spec.Template.Spec.Containers[0].Image).To(Equal(oldImg))
}

func expectUnownedStatefulSetUnchanged(ctx context.Context, ais *aisv1.AIStore, ss *appsv1.StatefulSet,
	handle func(context.Context, *aisv1.AIStore) (ctrl.Result, error),
) {
	ss.Spec.UpdateStrategy = appsv1.StatefulSetUpdateStrategy{Type: appsv1.RollingUpdateStatefulSetStrategyType}
	Expect(k8sClient.Create(ctx, ss)).To(Succeed())
	ss.Status.Replicas = *ss.Spec.Replicas
	ss.Status.ObservedGeneration = ss.Generation
	Expect(k8sClient.Status().Update(ctx, ss)).To(Succeed())
	before := getStatefulSet(ctx, ais, k8sClient, ss.Name)

	_, err := handle(ctx, ais)
	Expect(err).To(HaveOccurred())
	after := getStatefulSet(ctx, ais, k8sClient, ss.Name)
	Expect(after.Spec).To(Equal(before.Spec))
}
