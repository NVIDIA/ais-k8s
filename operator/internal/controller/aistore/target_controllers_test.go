/*
 * Copyright (c) 2026, NVIDIA CORPORATION. All rights reserved.
 */

package aistore

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/NVIDIA/aistore/api/apc"
	"github.com/NVIDIA/aistore/cmn/cos"
	aismeta "github.com/NVIDIA/aistore/core/meta"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	aisclient "github.com/ais-operator/internal/client"
	"github.com/ais-operator/internal/resources/aistore/cmn"
	"github.com/ais-operator/internal/resources/aistore/target"
	mocks "github.com/ais-operator/internal/services/mocks"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	gomegatypes "github.com/onsi/gomega/types"
	"go.uber.org/mock/gomock"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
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
)

var _ = Describe("prepareTargetForRollout", func() {
	var (
		r         *Reconciler
		ais       *aisv1.AIStore
		mockCtrl  *gomock.Controller
		namespace string
		ctx       = context.TODO()
	)

	BeforeEach(func() {
		namespace = "ais-test-" + rand.String(10)
		Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})).To(Succeed())

		ais = &aisv1.AIStore{ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: namespace}}

		tmpClient := aisclient.NewClient(k8sClient, k8sClient.Scheme())
		mockCtrl = gomock.NewController(GinkgoT())
		// No GetClient expectation: the controller fails the test if maintenance is attempted.
		clientManager := mocks.NewMockAISClientManagerInterface(mockCtrl)
		r = NewReconciler(tmpClient, &events.FakeRecorder{}, ctrl.Log, clientManager)
	})

	AfterEach(func() {
		mockCtrl.Finish()
	})

	It("skips maintenance for an unschedulable pod", func() {
		podName := target.PodName(ais, 0)
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: podName, Namespace: namespace},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: "aisnode", Image: "aisnode:test"}},
			},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())

		pod.Status.Conditions = []corev1.PodCondition{
			{
				Type:   corev1.PodScheduled,
				Status: corev1.ConditionFalse,
				Reason: corev1.PodReasonUnschedulable,
			},
		}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())

		requeue, err := r.prepareTargetForRollout(ctx, ais, podName)
		Expect(err).NotTo(HaveOccurred())
		Expect(requeue).To(BeFalse())
	})
})

var _ = Describe("target removal wait reasons", func() {
	var (
		startingPod      = &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: cmn.AISContainerName, Started: apc.Ptr(false)}}}}
		startedPod       = &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: cmn.AISContainerName, Started: apc.Ptr(true)}}}}
		readyPod         = &corev1.Pod{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}, ContainerStatuses: []corev1.ContainerStatus{{Name: cmn.AISContainerName, Started: apc.Ptr(true)}}}}
		unschedulablePod = &corev1.Pod{Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable}}}}
		crashLoopPod     = &corev1.Pod{Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: cmn.AISContainerName, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}}}
		decommissioned   = metav1.ObjectMeta{Annotations: map[string]string{decommissionedAnnotation: "t3"}}
		decommStartedPod = &corev1.Pod{ObjectMeta: decommissioned, Status: startedPod.Status}
		decommCrashPod   = &corev1.Pod{ObjectMeta: decommissioned, Status: crashLoopPod.Status}
	)

	DescribeTable("memberWaitReason",
		func(mode aisv1.ScaleDownMode, flags cos.BitFlags, pod *corev1.Pod, wait bool) {
			ais := &aisv1.AIStore{Spec: aisv1.AIStoreSpec{TargetSpec: aisv1.TargetSpec{ScaleDownMode: mode}}}
			node := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, Flags: flags}
			Expect(memberWaitReason(ais, node, pod) != "").To(Equal(wait))
		},
		Entry("ready pod", aisv1.ScaleDownModeDecommission, cos.BitFlags(0), readyPod, false),
		Entry("starting pod", aisv1.ScaleDownModeDecommission, cos.BitFlags(0), startingPod, true),
		Entry("started but unready pod", aisv1.ScaleDownModeDecommission, cos.BitFlags(0), startedPod, true),
		Entry("unschedulable pod", aisv1.ScaleDownModeDecommission, cos.BitFlags(0), unschedulablePod, false),
		Entry("CrashLoopBackOff pod", aisv1.ScaleDownModeDecommission, cos.BitFlags(0), crashLoopPod, false),
		Entry("maintenance without post-rebalance", aisv1.ScaleDownModeDecommission, aismeta.SnodeMaint, readyPod, true),
		Entry("maintenance with post-rebalance and starting pod", aisv1.ScaleDownModeDecommission, aismeta.SnodeMaint|aismeta.SnodeMaintPostReb, startingPod, false),
		Entry("retain, maintenance with starting pod", aisv1.ScaleDownModeRetain, aismeta.SnodeMaint, startingPod, false),
		Entry("retain, not in maintenance with starting pod", aisv1.ScaleDownModeRetain, cos.BitFlags(0), startingPod, true),
		Entry("discard, maintenance without post-rebalance", aisv1.ScaleDownModeDiscard, aismeta.SnodeMaint, readyPod, false),
		Entry("discard, not in maintenance with starting pod", aisv1.ScaleDownModeDiscard, cos.BitFlags(0), startingPod, true),
	)

	DescribeTable("nonMemberWaitReason",
		func(mode aisv1.ScaleDownMode, pod *corev1.Pod, wait bool) {
			ais := &aisv1.AIStore{Spec: aisv1.AIStoreSpec{TargetSpec: aisv1.TargetSpec{ScaleDownMode: mode}}}
			Expect(nonMemberWaitReason(ais, pod) != "").To(Equal(wait))
		},
		Entry("starting pod", aisv1.ScaleDownModeDecommission, startingPod, true),
		Entry("started pod not yet in the cluster map", aisv1.ScaleDownModeDecommission, startedPod, true),
		Entry("unschedulable pod", aisv1.ScaleDownModeDecommission, unschedulablePod, true),
		Entry("CrashLoopBackOff pod", aisv1.ScaleDownModeSafeDecommission, crashLoopPod, true),
		Entry("decommissioned started pod", aisv1.ScaleDownModeDecommission, decommStartedPod, false),
		Entry("decommissioned CrashLoopBackOff pod", aisv1.ScaleDownModeSafeDecommission, decommCrashPod, false),
		Entry("retain, unschedulable pod", aisv1.ScaleDownModeRetain, unschedulablePod, false),
		Entry("retain, CrashLoopBackOff pod", aisv1.ScaleDownModeRetain, crashLoopPod, false),
		Entry("retain, started pod not yet in the cluster map", aisv1.ScaleDownModeRetain, startedPod, true),
		Entry("discard, CrashLoopBackOff pod", aisv1.ScaleDownModeDiscard, crashLoopPod, false),
		Entry("discard, started pod not yet in the cluster map", aisv1.ScaleDownModeDiscard, startedPod, true),
		Entry("discard, decommissioned started pod", aisv1.ScaleDownModeDiscard, decommStartedPod, false),
	)
})

var _ = Describe("scaleDownMode", func() {
	var (
		r         *Reconciler
		ais       *aisv1.AIStore
		mockCtrl  *gomock.Controller
		apiClient *mocks.MockAIStoreClientInterface
		recorder  *events.FakeRecorder
		namespace string
		ctx       = context.TODO()
	)

	BeforeEach(func() {
		namespace = "ais-test-" + rand.String(10)
		Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})).To(Succeed())

		ais = &aisv1.AIStore{
			ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: namespace},
			Spec: aisv1.AIStoreSpec{
				InitImage: "init:latest",
				NodeImage: "node:latest",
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
						Size: apc.Ptr[int32](2),
						ServiceSpec: aisv1.ServiceSpec{
							PublicPort:       apc.Ptr(intstr.FromInt32(51081)),
							IntraControlPort: apc.Ptr(intstr.FromInt32(51082)),
							IntraDataPort:    apc.Ptr(intstr.FromInt32(51083)),
						},
					},
					Mounts: []aisv1.Mount{{Path: "/data"}},
				},
				StateStorage: &aisv1.StateStorage{
					HostPath: &aisv1.StateHostPathConfig{Prefix: "/ais"},
				},
			},
		}
		Expect(k8sClient.Create(ctx, ais)).To(Succeed())

		tmpClient := aisclient.NewClient(k8sClient, k8sClient.Scheme())
		mockCtrl = gomock.NewController(GinkgoT())
		apiClient = mocks.NewMockAIStoreClientInterface(mockCtrl)
		clientManager := mocks.NewMockAISClientManagerInterface(mockCtrl)
		clientManager.EXPECT().GetClient(gomock.Any(), gomock.Any()).Return(apiClient, nil).AnyTimes()
		recorder = events.NewFakeRecorder(8)
		r = NewReconciler(tmpClient, recorder, ctrl.Log, clientManager)
	})

	AfterEach(func() {
		mockCtrl.Finish()
	})

	Describe("outgoingTargetsSettled", func() {
		targetPod := func(started bool, ready corev1.ConditionStatus) *corev1.Pod {
			return &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "ais-target-2", Namespace: namespace},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}},
				},
				Status: corev1.PodStatus{
					Conditions:        []corev1.PodCondition{{Type: corev1.PodReady, Status: ready}},
					ContainerStatuses: []corev1.ContainerStatus{{Name: cmn.AISContainerName, Started: apc.Ptr(started)}},
				},
			}
		}
		t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}}

		DescribeTable("for an outgoing target that is a cluster member",
			func(pods map[string]*corev1.Pod, wantSettled bool) {
				settled, err := r.outgoingTargetsSettled(ctx, ais, &aismeta.Smap{Tmap: aismeta.NodeMap{"t3": t3}}, pods, []int32{2})
				Expect(err).NotTo(HaveOccurred())
				Expect(settled).To(Equal(wantSettled))
			},
			Entry("waits when the pod is missing", map[string]*corev1.Pod{}, false),
			Entry("waits when the pod is starting", map[string]*corev1.Pod{"ais-target-2": targetPod(false, corev1.ConditionFalse)}, false),
			Entry("proceeds when the pod is ready", map[string]*corev1.Pod{"ais-target-2": targetPod(true, corev1.ConditionTrue)}, true),
		)

		DescribeTable("for an unschedulable target that left the cluster map without a decommission",
			func(pvcPhases []corev1.PersistentVolumeClaimPhase, boundStatePVC, hostPath, wantSettled bool, wantEvent string) {
				pod := &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "ais-target-2", Namespace: namespace},
					Spec: corev1.PodSpec{
						Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}},
					},
				}
				addPVC := func(volumeName string, phase corev1.PersistentVolumeClaimPhase) {
					pvc := &corev1.PersistentVolumeClaim{
						ObjectMeta: metav1.ObjectMeta{Name: volumeName + "-ais-target-2", Namespace: namespace},
						Spec: corev1.PersistentVolumeClaimSpec{
							AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
							Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}},
						},
					}
					Expect(k8sClient.Create(ctx, pvc)).To(Succeed())
					pvc.Status.Phase = phase
					Expect(k8sClient.Status().Update(ctx, pvc)).To(Succeed())
					pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{
						Name:         volumeName,
						VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: pvc.Name}},
					})
				}
				for i, phase := range pvcPhases {
					addPVC(fmt.Sprintf("data%d", i), phase)
				}
				if boundStatePVC {
					addPVC(cmn.StatePVCName(ais), corev1.ClaimBound)
				}
				pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable}}
				ais.Spec.TargetSpec.Mounts[0].UseHostPath = &hostPath

				settled, err := r.outgoingTargetsSettled(ctx, ais, &aismeta.Smap{Tmap: aismeta.NodeMap{}}, map[string]*corev1.Pod{pod.Name: pod}, []int32{2})
				Expect(err).NotTo(HaveOccurred())
				Expect(settled).To(Equal(wantSettled))
				if wantEvent == "" {
					Expect(recorder.Events).To(BeEmpty())
				} else {
					Expect(recorder.Events).To(Receive(ContainSubstring("Warning " + wantEvent)))
				}
			},
			Entry("waits with a bound PVC", []corev1.PersistentVolumeClaimPhase{corev1.ClaimBound}, false, false, false, EventReasonWaiting),
			Entry("waits with a bound PVC beside a pending PVC",
				[]corev1.PersistentVolumeClaimPhase{corev1.ClaimPending, corev1.ClaimBound}, false, false, false, EventReasonWaiting),
			Entry("proceeds with a PVC that never bound", []corev1.PersistentVolumeClaimPhase{corev1.ClaimPending}, false, false, true, ""),
			Entry("proceeds with a warning on hostPath mounts", nil, false, true, true, EventReasonUnconfirmedRemoval),
			Entry("proceeds with a warning on hostPath mounts beside a bound state PVC", nil, true, true, true, EventReasonUnconfirmedRemoval),
		)
	})

	Describe("targetsReadyForScaleDown", func() {
		targetNode := func(idx int32) *aismeta.Snode {
			return &aismeta.Snode{DaeID: fmt.Sprintf("t%d", idx+1), DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: fmt.Sprintf("ais-target-%d", idx)}}
		}
		expectClusterMap := func(nodes ...*aismeta.Snode) {
			smap := &aismeta.Smap{Tmap: aismeta.NodeMap{}}
			for _, node := range nodes {
				smap.Tmap[node.ID()] = node
			}
			apiClient.EXPECT().GetClusterMap().Return(smap, nil)
		}

		Context("when scaleDownMode is decommission", func() {
			BeforeEach(func() {
				ais.Spec.TargetSpec.ScaleDownMode = aisv1.ScaleDownModeDecommission
				Expect(k8sClient.Update(ctx, ais)).To(Succeed())
			})

			It("scales when all targets are ready", func() {
				expectClusterMap(targetNode(0), targetNode(1))

				// 2 targets in smap but specReplicas is 3, so safe to scale down by 1.
				ready, err := r.targetsReadyForScaleDown(ctx, ais, []int32{2})
				Expect(err).NotTo(HaveOccurred())
				Expect(ready).To(BeTrue())
			})

			It("delays scaling when all targets are still active", func() {
				expectClusterMap(targetNode(0), targetNode(1), targetNode(2))

				ready, err := r.targetsReadyForScaleDown(ctx, ais, []int32{2})
				Expect(err).NotTo(HaveOccurred())
				Expect(ready).To(BeFalse())
			})

			It("delays scaling until every target being removed has left the cluster map", func() {
				expectClusterMap(targetNode(0), targetNode(1), targetNode(2))

				// Scaling from 4 to 2, so ais-target-2 leaving is not enough.
				ready, err := r.targetsReadyForScaleDown(ctx, ais, []int32{3, 2})
				Expect(err).NotTo(HaveOccurred())
				Expect(ready).To(BeFalse())
			})

			It("scales when an unrelated target lingers in the cluster map", func() {
				// Left in maintenance by an earlier retain-mode scale-down, so it never leaves the map.
				t4 := targetNode(3)
				t4.Flags = aismeta.SnodeMaint
				expectClusterMap(targetNode(0), targetNode(1), t4)

				ready, err := r.targetsReadyForScaleDown(ctx, ais, []int32{2})
				Expect(err).NotTo(HaveOccurred())
				Expect(ready).To(BeTrue())
			})
		})

		Context("when scaleDownMode is retain", func() {
			BeforeEach(func() {
				ais.Spec.TargetSpec.ScaleDownMode = aisv1.ScaleDownModeRetain
				Expect(k8sClient.Update(ctx, ais)).To(Succeed())
			})

			It("scales when the target being removed is in maintenance", func() {
				t3 := targetNode(2)
				t3.Flags = aismeta.SnodeMaint
				expectClusterMap(targetNode(0), targetNode(1), t3)
				ready, err := r.targetsReadyForScaleDown(ctx, ais, []int32{2})
				Expect(err).NotTo(HaveOccurred())
				Expect(ready).To(BeTrue())
			})

			It("delays scaling when the target being removed is not yet in maintenance", func() {
				expectClusterMap(targetNode(0), targetNode(1), targetNode(2))
				ready, err := r.targetsReadyForScaleDown(ctx, ais, []int32{2})
				Expect(err).NotTo(HaveOccurred())
				Expect(ready).To(BeFalse())
			})

			It("scales when the target being removed is absent from the cluster map", func() {
				expectClusterMap(targetNode(0), targetNode(1))
				ready, err := r.targetsReadyForScaleDown(ctx, ais, []int32{2})
				Expect(err).NotTo(HaveOccurred())
				Expect(ready).To(BeTrue())
			})
		})
	})

	Describe("prepareTargetsForScaleDown", func() {
		BeforeEach(func() {
			// Pre-set rebalance condition so enableRebalanceCondition is a no-op
			ais.SetCondition(aisv1.ConditionReadyRebalance)
			Expect(k8sClient.Status().Update(ctx, ais)).To(Succeed())
		})

		// expectMaintenanceAnnotations asserts that, of ais-target-2 (t3) and ais-target-3 (t4), only the pods of wantIDs have the maintenance annotation.
		expectMaintenanceAnnotations := func(wantIDs ...string) {
			for name, id := range map[string]string{"ais-target-2": "t3", "ais-target-3": "t4"} {
				pod := &corev1.Pod{}
				Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, pod)).To(Succeed())
				if slices.Contains(wantIDs, id) {
					Expect(pod.Annotations).To(HaveKeyWithValue(maintenanceAnnotation, id))
				} else {
					Expect(pod.Annotations).NotTo(HaveKey(maintenanceAnnotation))
				}
			}
		}

		DescribeTable("with one outgoing target",
			func(mode aisv1.ScaleDownMode, rebalanceEnabled *bool, flags cos.BitFlags, wantMaintenance bool, wantRmUserData *bool) {
				ais.Spec.TargetSpec.ScaleDownMode = mode
				if rebalanceEnabled != nil {
					ais.Spec.ConfigToUpdate = &aisv1.ConfigToUpdate{}
					ais.Spec.ConfigToUpdate.UpdateRebalanceEnabled(rebalanceEnabled)
				}
				Expect(k8sClient.Update(ctx, ais)).To(Succeed())

				apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)
				t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}, Flags: flags}
				smap := &aismeta.Smap{Tmap: aismeta.NodeMap{"t3": t3}}
				if wantMaintenance || wantRmUserData != nil {
					apiClient.EXPECT().IsRebalancing().Return(false, nil)
				}
				if wantMaintenance {
					apiClient.EXPECT().StartMaintenance(gomock.Any()).DoAndReturn(func(act *apc.ActValRmNode) (string, error) {
						Expect(act.DaemonID).To(Equal("t3"))
						Expect(act.SkipRebalance).To(BeFalse())
						return "xid", nil
					})
				}
				pod := &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{Name: "ais-target-2", Namespace: namespace},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}}},
				}
				Expect(k8sClient.Create(ctx, pod)).To(Succeed())
				if wantRmUserData != nil {
					apiClient.EXPECT().DecommissionNode(gomock.Any()).DoAndReturn(func(act *apc.ActValRmNode) (string, error) {
						Expect(act.DaemonID).To(Equal("t3"))
						Expect(act.RmUserData).To(Equal(*wantRmUserData))
						Expect(k8sClient.Get(ctx, types.NamespacedName{Name: pod.Name, Namespace: namespace}, pod)).To(Succeed())
						Expect(pod.Annotations).To(HaveKeyWithValue(decommissionedAnnotation, "t3"))
						return "xid", nil
					})
				}
				Expect(r.prepareTargetsForScaleDown(ctx, ais, smap, []int32{2})).To(Succeed())
				if wantRmUserData == nil {
					Expect(k8sClient.Get(ctx, types.NamespacedName{Name: pod.Name, Namespace: namespace}, pod)).To(Succeed())
					Expect(pod.Annotations).NotTo(HaveKey(decommissionedAnnotation))
				}
				if !wantMaintenance && wantRmUserData == nil {
					Expect(recorder.Events).To(Receive(ContainSubstring("Warning " + EventReasonWaiting)))
				} else {
					Expect(recorder.Events).To(BeEmpty())
				}
			},
			Entry("decommission mode puts an active target in maintenance with rebalance",
				aisv1.ScaleDownModeDecommission, nil, cos.BitFlags(0), true, nil),
			Entry("safe_decommission mode puts an active target in maintenance with rebalance",
				aisv1.ScaleDownModeSafeDecommission, nil, cos.BitFlags(0), true, nil),
			Entry("defers an active target while the spec disables rebalance",
				aisv1.ScaleDownModeSafeDecommission, apc.Ptr(false), cos.BitFlags(0), false, nil),
			Entry("decommission mode decommissions a target that finished maintenance rebalance with RmUserData=true",
				aisv1.ScaleDownModeDecommission, nil, aismeta.SnodeMaint|aismeta.SnodeMaintPostReb, false, apc.Ptr(true)),
			Entry("safe_decommission mode decommissions a target that finished maintenance rebalance with RmUserData=false",
				aisv1.ScaleDownModeSafeDecommission, nil, aismeta.SnodeMaint|aismeta.SnodeMaintPostReb, false, apc.Ptr(false)),
			Entry("decommissions a target that finished maintenance rebalance while the spec disables rebalance",
				aisv1.ScaleDownModeSafeDecommission, apc.Ptr(false), aismeta.SnodeMaint|aismeta.SnodeMaintPostReb, false, apc.Ptr(false)),
		)

		It("refuses to decommission a target in maintenance without the post-rebalance flag", func() {
			ais.Spec.TargetSpec.ScaleDownMode = aisv1.ScaleDownModeDecommission
			Expect(k8sClient.Update(ctx, ais)).To(Succeed())

			apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)
			t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}, Flags: aismeta.SnodeMaint}
			smap := &aismeta.Smap{Tmap: aismeta.NodeMap{"t3": t3}}
			err := r.prepareTargetsForScaleDown(ctx, ais, smap, []int32{2})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("post-rebalance"))
		})

		errUnavailable := errors.New("unavailable")
		DescribeTable("with two outgoing targets",
			func(highestFlags cos.BitFlags, rebalancing *bool, rebalancingErr error, wantMaintenance string) {
				ais.Spec.TargetSpec.ScaleDownMode = aisv1.ScaleDownModeDecommission
				Expect(k8sClient.Update(ctx, ais)).To(Succeed())
				apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)
				t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}}
				t4 := &aismeta.Snode{DaeID: "t4", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-3"}, Flags: highestFlags}
				primary := &aismeta.Snode{DaeID: "p1", DaeType: apc.Proxy}
				smap := &aismeta.Smap{Tmap: aismeta.NodeMap{"t3": t3, "t4": t4}, Primary: primary}
				if rebalancing != nil {
					apiClient.EXPECT().IsRebalancing().Return(*rebalancing, rebalancingErr)
				}
				for _, name := range []string{"ais-target-2", "ais-target-3"} {
					Expect(k8sClient.Create(ctx, &corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
						Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}}},
					})).To(Succeed())
				}
				if wantMaintenance != "" {
					apiClient.EXPECT().GetSoftwareVersion(primary).Return("4.4", nil)
					apiClient.EXPECT().StartMaintenance(gomock.Any()).DoAndReturn(func(act *apc.ActValRmNode) (string, error) {
						Expect(act.DaemonID).To(Equal(wantMaintenance))
						return "xid", nil
					})
				}
				err := r.prepareTargetsForScaleDown(ctx, ais, smap, []int32{3, 2})
				if rebalancingErr != nil {
					Expect(err).To(MatchError(rebalancingErr))
				} else {
					Expect(err).NotTo(HaveOccurred())
				}
			},
			Entry("puts only the highest target in maintenance before AIS v5.0", cos.BitFlags(0), apc.Ptr(false), nil, "t4"),
			Entry("defers while the highest target is still decommissioning", aismeta.SnodeDecomm, nil, nil, ""),
			Entry("defers while the highest target has maintenance and decommission flags", aismeta.SnodeMaint|aismeta.SnodeDecomm, nil, nil, ""),
			Entry("defers while a rebalance is running", cos.BitFlags(0), apc.Ptr(true), nil, ""),
			Entry("returns the error when the rebalance status is unavailable", cos.BitFlags(0), apc.Ptr(false), errUnavailable, ""),
		)

		postReb := aismeta.SnodeMaint | aismeta.SnodeMaintPostReb
		DescribeTable("with two outgoing targets and a reachable primary",
			func(version string, versionErr error, t3Flags, t4Flags cos.BitFlags, wantMaintenance, wantDecommission []string, wantErr string) {
				ais.Spec.TargetSpec.ScaleDownMode = aisv1.ScaleDownModeDecommission
				Expect(k8sClient.Update(ctx, ais)).To(Succeed())
				apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)
				primary := &aismeta.Snode{DaeID: "p1", DaeType: apc.Proxy}
				t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}, Flags: t3Flags}
				t4 := &aismeta.Snode{DaeID: "t4", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-3"}, Flags: t4Flags}
				smap := &aismeta.Smap{Tmap: aismeta.NodeMap{"t3": t3, "t4": t4}, Primary: primary}
				for _, name := range []string{"ais-target-2", "ais-target-3"} {
					Expect(k8sClient.Create(ctx, &corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
						Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}}},
					})).To(Succeed())
				}
				if wantErr == "" {
					apiClient.EXPECT().IsRebalancing().Return(false, nil)
					apiClient.EXPECT().GetSoftwareVersion(primary).Return(version, versionErr)
				}
				// AIS before v5.0 reads only DaemonID, so one node must not use DaemonIDs.
				removedIDs := func(act *apc.ActValRmNode) []string {
					if act.DaemonID != "" {
						Expect(act.DaemonIDs).To(BeEmpty())
						return []string{act.DaemonID}
					}
					Expect(len(act.DaemonIDs)).To(BeNumerically(">", 1))
					return act.DaemonIDs
				}
				if wantMaintenance != nil {
					apiClient.EXPECT().StartMaintenance(gomock.Any()).DoAndReturn(func(act *apc.ActValRmNode) (string, error) {
						Expect(removedIDs(act)).To(ConsistOf(wantMaintenance))
						Expect(act.SkipRebalance).To(BeFalse())
						expectMaintenanceAnnotations(wantMaintenance...)
						return "xid", nil
					})
				}
				if wantDecommission != nil {
					apiClient.EXPECT().DecommissionNode(gomock.Any()).DoAndReturn(func(act *apc.ActValRmNode) (string, error) {
						Expect(removedIDs(act)).To(ConsistOf(wantDecommission))
						Expect(act.RmUserData).To(BeTrue())
						for name, id := range map[string]string{"ais-target-2": "t3", "ais-target-3": "t4"} {
							pod := &corev1.Pod{}
							Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, pod)).To(Succeed())
							Expect(pod.Annotations).To(HaveKeyWithValue(decommissionedAnnotation, id))
						}
						return "xid", nil
					})
				}
				err := r.prepareTargetsForScaleDown(ctx, ais, smap, []int32{3, 2})
				if wantErr != "" {
					Expect(err).To(MatchError(ContainSubstring(wantErr)))
				} else {
					Expect(err).NotTo(HaveOccurred())
				}
			},
			Entry("puts every active target in maintenance in one request on AIS v5.0+",
				"5.0.abc", nil, cos.BitFlags(0), cos.BitFlags(0), []string{"t3", "t4"}, nil, ""),
			Entry("puts only the active target in maintenance on AIS v5.0+",
				"5.1", nil, cos.BitFlags(0), postReb, []string{"t3"}, nil, ""),
			Entry("decommissions every target in one request once all finish maintenance rebalance on AIS v5.0+",
				"5.0", nil, postReb, postReb, nil, []string{"t3", "t4"}, ""),
			Entry("refuses to decommission while a target in maintenance lacks the post-rebalance flag on AIS v5.0+",
				"5.0", nil, aismeta.SnodeMaint, postReb, nil, nil, "post-rebalance"),
			Entry("puts only the highest target in maintenance when the primary version is unavailable",
				"", errors.New("unavailable"), cos.BitFlags(0), cos.BitFlags(0), []string{"t4"}, nil, ""),
		)

		Context("when scaleDownMode is retain", func() {
			BeforeEach(func() {
				ais.Spec.TargetSpec.ScaleDownMode = aisv1.ScaleDownModeRetain
				Expect(k8sClient.Update(ctx, ais)).To(Succeed())
			})

			DescribeTable("puts targets in maintenance with SkipRebalance=true",
				func(outgoing []int32, version string, t3Flags, t4Flags cos.BitFlags, wantMaintenance []string) {
					primary := &aismeta.Snode{DaeID: "p1", DaeType: apc.Proxy}
					t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}, Flags: t3Flags}
					t4 := &aismeta.Snode{DaeID: "t4", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-3"}, Flags: t4Flags}
					smap := &aismeta.Smap{Tmap: aismeta.NodeMap{"t3": t3, "t4": t4}, Primary: primary}
					for _, name := range []string{"ais-target-2", "ais-target-3"} {
						Expect(k8sClient.Create(ctx, &corev1.Pod{
							ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
							Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}}},
						})).To(Succeed())
					}
					if version != "" {
						apiClient.EXPECT().GetSoftwareVersion(primary).Return(version, nil)
					}
					if wantMaintenance != nil {
						apiClient.EXPECT().StartMaintenance(gomock.Any()).DoAndReturn(func(act *apc.ActValRmNode) (string, error) {
							Expect(act.SkipRebalance).To(BeTrue())
							// AIS before v5.0 reads only DaemonID, so one node must not use DaemonIDs.
							if len(wantMaintenance) == 1 {
								Expect(act.DaemonID).To(Equal(wantMaintenance[0]))
								Expect(act.DaemonIDs).To(BeEmpty())
							} else {
								Expect(act.DaemonIDs).To(ConsistOf(wantMaintenance))
							}
							expectMaintenanceAnnotations(wantMaintenance...)
							return "xid", nil
						})
					}
					Expect(r.prepareTargetsForScaleDown(ctx, ais, smap, outgoing)).To(Succeed())
				},
				Entry("puts one outgoing target in maintenance", []int32{2}, "", cos.BitFlags(0), cos.BitFlags(0), []string{"t3"}),
				Entry("puts every outgoing target in maintenance in one request on AIS v5.0+",
					[]int32{3, 2}, "5.0", cos.BitFlags(0), cos.BitFlags(0), []string{"t3", "t4"}),
				Entry("puts only the highest target in maintenance before AIS v5.0",
					[]int32{3, 2}, "4.4", cos.BitFlags(0), cos.BitFlags(0), []string{"t4"}),
				Entry("skips a target already in maintenance", []int32{3, 2}, "", cos.BitFlags(0), aismeta.SnodeMaint, []string{"t3"}),
				Entry("does nothing when every outgoing target is in maintenance",
					[]int32{3, 2}, "", aismeta.SnodeMaint, aismeta.SnodeMaint, nil),
			)
		})

		Context("when scaleDownMode is discard", func() {
			BeforeEach(func() {
				ais.Spec.TargetSpec.ScaleDownMode = aisv1.ScaleDownModeDiscard
			})

			DescribeTable("decommissions the target without a rebalance",
				func(rebalanceEnabled *bool, flags cos.BitFlags) {
					if rebalanceEnabled != nil {
						ais.Spec.ConfigToUpdate = &aisv1.ConfigToUpdate{}
						ais.Spec.ConfigToUpdate.UpdateRebalanceEnabled(rebalanceEnabled)
					}
					Expect(k8sClient.Update(ctx, ais)).To(Succeed())

					t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}, Flags: flags}
					smap := &aismeta.Smap{Tmap: aismeta.NodeMap{"t3": t3}}
					pod := &corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{Name: "ais-target-2", Namespace: namespace},
						Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}}},
					}
					Expect(k8sClient.Create(ctx, pod)).To(Succeed())
					apiClient.EXPECT().IsRebalancing().Return(false, nil)
					apiClient.EXPECT().DecommissionNode(gomock.Any()).DoAndReturn(func(act *apc.ActValRmNode) (string, error) {
						Expect(act.DaemonID).To(Equal("t3"))
						Expect(act.SkipRebalance).To(BeTrue())
						Expect(act.RmUserData).To(BeTrue())
						Expect(k8sClient.Get(ctx, types.NamespacedName{Name: pod.Name, Namespace: namespace}, pod)).To(Succeed())
						Expect(pod.Annotations).To(HaveKeyWithValue(decommissionedAnnotation, "t3"))
						return "xid", nil
					})

					Expect(r.prepareTargetsForScaleDown(ctx, ais, smap, []int32{2})).To(Succeed())
					Expect(recorder.Events).To(BeEmpty())
				},
				Entry("for an active target", nil, cos.BitFlags(0)),
				Entry("while the spec disables rebalance", apc.Ptr(false), cos.BitFlags(0)),
				Entry("for a target in maintenance without post-rebalance", nil, aismeta.SnodeMaint),
			)
		})
	})

	Describe("scaleDownTargets", func() {
		var ss *appsv1.StatefulSet

		readyStatus := func() corev1.PodStatus {
			return corev1.PodStatus{
				Conditions:        []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
				ContainerStatuses: []corev1.ContainerStatus{{Name: cmn.AISContainerName, Started: apc.Ptr(true)}},
			}
		}
		unreadyStatus := func() corev1.PodStatus {
			return corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{{Name: cmn.AISContainerName, Started: apc.Ptr(true)}},
			}
		}
		crashLoopStatus := func() corev1.PodStatus {
			return corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{{
					Name:  cmn.AISContainerName,
					State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
				}},
			}
		}
		setTargetPodStatus := func(idx int32, status corev1.PodStatus) {
			pod := &corev1.Pod{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: target.PodName(ais, idx), Namespace: namespace}, pod)).To(Succeed())
			pod.Status = status
			Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
		}
		createTargetPod := func(idx int32, status corev1.PodStatus) {
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: target.PodName(ais, idx), Namespace: namespace, Labels: target.SelectorLabels(ais)},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}}},
			}
			Expect(k8sClient.Create(ctx, pod)).To(Succeed())
			setTargetPodStatus(idx, status)
		}
		annotateTargetPod := func(idx int32, key, nodeID string) {
			pod := &corev1.Pod{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: target.PodName(ais, idx), Namespace: namespace}, pod)).To(Succeed())
			pod.Annotations = map[string]string{key: nodeID}
			Expect(k8sClient.Update(ctx, pod)).To(Succeed())
		}

		BeforeEach(func() {
			ais.Spec.TargetSpec.Size = apc.Ptr[int32](-1)
			ais.Spec.TargetSpec.AutoScaleConf = &aisv1.AutoScaleConf{
				SizeLimit:      apc.Ptr[int32](3),
				MaxUnavailable: apc.Ptr[int32](1),
			}
			Expect(k8sClient.Update(ctx, ais)).To(Succeed())
			ais.Status.AutoScaleStatus.ExpectedTargetNodes = []string{"n0", "n1"}

			ss = controlledBy(ais, &appsv1.StatefulSet{
				ObjectMeta: metav1.ObjectMeta{Name: ais.TargetStatefulSetName(), Namespace: namespace},
				Spec: appsv1.StatefulSetSpec{
					Replicas:    apc.Ptr[int32](3),
					ServiceName: ais.TargetStatefulSetName(),
					Selector:    &metav1.LabelSelector{MatchLabels: target.SelectorLabels(ais)},
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: target.SelectorLabels(ais)},
						Spec: corev1.PodSpec{
							Containers: []corev1.Container{{Name: "aisnode", Image: "node:latest"}},
						},
					},
				},
			})
			Expect(k8sClient.Create(ctx, ss)).To(Succeed())
			ss.Status.Replicas = 3
			ss.Status.ReadyReplicas = 2
			ss.Status.ObservedGeneration = ss.Generation
			Expect(k8sClient.Status().Update(ctx, ss)).To(Succeed())
			Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), ss)).To(Succeed())

			createTargetPod(0, readyStatus())
			createTargetPod(1, readyStatus())
		})

		It("shrinks the StatefulSet once outgoing targets have left the cluster map", func() {
			ais.SetCondition(aisv1.ConditionReadyRebalance)
			Expect(k8sClient.Status().Update(ctx, ais)).To(Succeed())
			ais.Status.AutoScaleStatus.ExpectedTargetNodes = []string{"n0", "n1"}
			createTargetPod(2, crashLoopStatus())
			annotateTargetPod(2, decommissionedAnnotation, "t3")

			t1 := &aismeta.Snode{DaeID: "t1", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-0"}}
			t2 := &aismeta.Snode{DaeID: "t2", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-1"}}
			apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: aismeta.NodeMap{"t1": t1, "t2": t2}}, nil).Times(2)
			apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)

			result, err := r.handleTargetScaling(ctx, ais, ss)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).NotTo(BeZero())

			updated := &appsv1.StatefulSet{}
			Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), updated)).To(Succeed())
			Expect(*updated.Spec.Replicas).To(Equal(int32(2)))
		})

		DescribeTable("removes a target that the operator started to remove even when a target within the desired size becomes unavailable",
			func(mode aisv1.ScaleDownMode, annotation string, smapT3 *aismeta.Snode) {
				ais.Spec.TargetSpec.ScaleDownMode = mode
				Expect(k8sClient.Update(ctx, ais)).To(Succeed())
				ais.SetCondition(aisv1.ConditionReadyRebalance)
				Expect(k8sClient.Status().Update(ctx, ais)).To(Succeed())
				ais.Status.AutoScaleStatus.ExpectedTargetNodes = []string{"n0", "n1"}
				setTargetPodStatus(1, unreadyStatus())
				createTargetPod(2, crashLoopStatus())
				annotateTargetPod(2, annotation, "t3")

				t1 := &aismeta.Snode{DaeID: "t1", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-0"}}
				t2 := &aismeta.Snode{DaeID: "t2", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-1"}}
				tmap := aismeta.NodeMap{"t1": t1, "t2": t2}
				if smapT3 != nil {
					tmap["t3"] = smapT3
				}
				apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: tmap}, nil).Times(2)
				if ais.Spec.TargetSpec.RebalanceOnScaleDown() {
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)
				}

				result, err := r.handleTargetScaling(ctx, ais, ss)
				Expect(err).NotTo(HaveOccurred())
				Expect(result.RequeueAfter).NotTo(BeZero())

				updated := &appsv1.StatefulSet{}
				Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), updated)).To(Succeed())
				Expect(*updated.Spec.Replicas).To(Equal(int32(2)))
				Expect(recorder.Events).To(BeEmpty())
			},
			Entry("after a decommission", aisv1.ScaleDownModeDecommission, decommissionedAnnotation, nil),
			Entry("after retain-mode maintenance", aisv1.ScaleDownModeRetain, maintenanceAnnotation,
				&aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}, Flags: aismeta.SnodeMaint}),
		)

		DescribeTable("keeps every target when the maxUnavailable budget covers all targets above the desired size",
			func(unready []int32) {
				ss.Status.ReadyReplicas = 3 - int32(len(unready))
				Expect(k8sClient.Status().Update(ctx, ss)).To(Succeed())
				for _, idx := range unready {
					setTargetPodStatus(idx, unreadyStatus())
				}
				createTargetPod(2, readyStatus())

				result, err := r.handleTargetScaling(ctx, ais, ss)
				Expect(err).NotTo(HaveOccurred())
				Expect(result.IsZero()).To(BeTrue())

				updated := &appsv1.StatefulSet{}
				Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), updated)).To(Succeed())
				Expect(*updated.Spec.Replicas).To(Equal(int32(3)))
				Expect(recorder.Events).To(Receive(ContainSubstring("Normal " + EventReasonWaiting)))
			},
			Entry("with unavailable targets within maxUnavailable", []int32{1}),
			Entry("with more unavailable targets than maxUnavailable", []int32{0, 1}),
		)

		It("decides from the live StatefulSet status instead of the caller's snapshot", func() {
			snapshot := ss.DeepCopy()
			// The live StatefulSet still has a terminating pod.
			ss.Status.Replicas = 4
			Expect(k8sClient.Status().Update(ctx, ss)).To(Succeed())
			createTargetPod(2, readyStatus())

			result, err := r.handleTargetScaling(ctx, ais, snapshot)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.IsZero()).To(BeTrue())

			updated := &appsv1.StatefulSet{}
			Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), updated)).To(Succeed())
			Expect(*updated.Spec.Replicas).To(Equal(int32(3)))
			Expect(recorder.Events).To(Receive(ContainSubstring("settling")))
		})

		It("keeps no targets above the desired size when maxUnavailable is 0", func() {
			ais.Spec.TargetSpec.AutoScaleConf.MaxUnavailable = apc.Ptr[int32](0)
			setTargetPodStatus(1, unreadyStatus())
			createTargetPod(2, readyStatus())

			pods, err := r.podsByNameDirect(ctx, ais, target.SelectorLabels(ais))
			Expect(err).NotTo(HaveOccurred())
			size, _, err := r.targetScaleDownSize(ctx, ais, ss, pods, 2)
			Expect(err).NotTo(HaveOccurred())
			Expect(size).To(Equal(int32(2)))
		})

		It("shrinks only to the maxUnavailable budget while a target within the desired size is unavailable", func() {
			ais.SetCondition(aisv1.ConditionReadyRebalance)
			Expect(k8sClient.Status().Update(ctx, ais)).To(Succeed())
			ais.Status.AutoScaleStatus.ExpectedTargetNodes = []string{"n0", "n1"}

			// Desired size is 2 and maxUnavailable is 1, so the StatefulSet keeps 3 of its 4 targets.
			ss.Spec.Replicas = apc.Ptr[int32](4)
			Expect(k8sClient.Update(ctx, ss)).To(Succeed())
			ss.Status.Replicas = 4
			ss.Status.ReadyReplicas = 2
			ss.Status.ObservedGeneration = ss.Generation
			Expect(k8sClient.Status().Update(ctx, ss)).To(Succeed())
			Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), ss)).To(Succeed())
			setTargetPodStatus(1, unreadyStatus())
			createTargetPod(2, readyStatus())
			createTargetPod(3, crashLoopStatus())
			annotateTargetPod(3, decommissionedAnnotation, "t4")

			t1 := &aismeta.Snode{DaeID: "t1", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-0"}}
			t2 := &aismeta.Snode{DaeID: "t2", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-1"}}
			t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}}
			apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: aismeta.NodeMap{"t1": t1, "t2": t2, "t3": t3}}, nil).Times(2)
			apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)

			result, err := r.handleTargetScaling(ctx, ais, ss)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).NotTo(BeZero())

			updated := &appsv1.StatefulSet{}
			Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), updated)).To(Succeed())
			Expect(*updated.Spec.Replicas).To(Equal(int32(3)))
		})

		It("puts the next outgoing target in maintenance when only outgoing targets are unavailable", func() {
			ais.SetCondition(aisv1.ConditionReadyRebalance)
			Expect(k8sClient.Status().Update(ctx, ais)).To(Succeed())
			ais.Status.AutoScaleStatus.ExpectedTargetNodes = []string{"n0", "n1"}

			// The scale-down goes from 4 to 2 targets. ais-target-3 left the cluster map, and ais-target-2 is next.
			ss.Spec.Replicas = apc.Ptr[int32](4)
			Expect(k8sClient.Update(ctx, ss)).To(Succeed())
			ss.Status.Replicas = 4
			ss.Status.ReadyReplicas = 3
			ss.Status.ObservedGeneration = ss.Generation
			Expect(k8sClient.Status().Update(ctx, ss)).To(Succeed())
			Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), ss)).To(Succeed())
			createTargetPod(2, readyStatus())
			createTargetPod(3, crashLoopStatus())
			annotateTargetPod(3, decommissionedAnnotation, "t4")

			t1 := &aismeta.Snode{DaeID: "t1", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-0"}}
			t2 := &aismeta.Snode{DaeID: "t2", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-1"}}
			t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}}
			apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: aismeta.NodeMap{"t1": t1, "t2": t2, "t3": t3}}, nil).Times(2)
			apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)
			apiClient.EXPECT().IsRebalancing().Return(false, nil)
			apiClient.EXPECT().StartMaintenance(gomock.Any()).DoAndReturn(func(act *apc.ActValRmNode) (string, error) {
				Expect(act.DaemonID).To(Equal("t3"))
				return "xid", nil
			})

			result, err := r.handleTargetScaling(ctx, ais, ss)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).NotTo(BeZero())
		})

		It("shrinks in the same reconcile once retain-mode removal starts", func() {
			ais.Spec.TargetSpec.ScaleDownMode = aisv1.ScaleDownModeRetain
			Expect(k8sClient.Update(ctx, ais)).To(Succeed())
			ais.Status.AutoScaleStatus.ExpectedTargetNodes = []string{"n0", "n1"}
			ss.Status.ReadyReplicas = 3
			Expect(k8sClient.Status().Update(ctx, ss)).To(Succeed())

			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "ais-target-2", Namespace: namespace, Labels: target.SelectorLabels(ais)},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}},
				},
			}
			Expect(k8sClient.Create(ctx, pod)).To(Succeed())
			pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: cmn.AISContainerName, Started: apc.Ptr(true)}}
			Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())

			t1 := &aismeta.Snode{DaeID: "t1", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-0"}}
			t2 := &aismeta.Snode{DaeID: "t2", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-1"}}
			t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}}
			t3Maint := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}, Flags: aismeta.SnodeMaint}
			gomock.InOrder(
				apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: aismeta.NodeMap{"t1": t1, "t2": t2, "t3": t3}}, nil),
				apiClient.EXPECT().StartMaintenance(gomock.Any()).Return("xid", nil),
				apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: aismeta.NodeMap{"t1": t1, "t2": t2, "t3": t3Maint}}, nil),
			)

			_, err := r.handleTargetScaling(ctx, ais, ss)
			Expect(err).NotTo(HaveOccurred())

			updated := &appsv1.StatefulSet{}
			Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), updated)).To(Succeed())
			Expect(*updated.Spec.Replicas).To(Equal(int32(2)))
		})

		Context("when the desired size grows back during a scale-down", func() {
			var t1, t2 *aismeta.Snode

			BeforeEach(func() {
				ais.Spec.TargetSpec.Size = apc.Ptr[int32](3)
				ais.Spec.TargetSpec.AutoScaleConf = nil
				Expect(k8sClient.Update(ctx, ais)).To(Succeed())
				ais.SetCondition(aisv1.ConditionReadyRebalance)
				Expect(k8sClient.Status().Update(ctx, ais)).To(Succeed())
				t1 = &aismeta.Snode{DaeID: "t1", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-0"}}
				t2 = &aismeta.Snode{DaeID: "t2", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-1"}}
			})

			DescribeTable("finishes the removal of a decommissioned target before it scales up",
				func(size int32) {
					ais.Spec.TargetSpec.Size = apc.Ptr(size)
					ais.Spec.TargetSpec.ExternalAccess = &aisv1.ExternalAccessSpec{}
					Expect(k8sClient.Update(ctx, ais)).To(Succeed())
					Expect(r.addTargetLoadBalancers(ctx, ais)).To(Succeed())
					createTargetPod(2, crashLoopStatus())
					annotateTargetPod(2, decommissionedAnnotation, "t3")
					apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: aismeta.NodeMap{"t1": t1, "t2": t2}}, nil).AnyTimes()
					apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)

					result, err := r.handleTargetScaling(ctx, ais, ss)
					Expect(err).NotTo(HaveOccurred())
					Expect(result.RequeueAfter).NotTo(BeZero())

					updated := &appsv1.StatefulSet{}
					Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), updated)).To(Succeed())
					Expect(*updated.Spec.Replicas).To(Equal(int32(2)))
					Expect(recorder.Events).To(Receive(ContainSubstring("Normal " + EventReasonWaiting)))
					// The scale-up reuses the load balancer of each target that the desired size includes.
					Expect(k8sClient.Get(ctx, target.LoadBalancerSVCNSName(ais, 2), &corev1.Service{})).To(Succeed())
				},
				Entry("when the desired size equals the replica count", int32(3)),
				Entry("when the desired size is above the replica count", int32(4)),
			)

			DescribeTable("drops the removal annotation of a target only while AIS lists the target as active",
				func(status corev1.PodStatus, flags cos.BitFlags, matcher gomegatypes.GomegaMatcher) {
					createTargetPod(2, status)
					annotateTargetPod(2, maintenanceAnnotation, "t3")
					t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, Flags: flags, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}}
					apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: aismeta.NodeMap{"t1": t1, "t2": t2, "t3": t3}}, nil).AnyTimes()

					_, err := r.handleTargetScaling(ctx, ais, ss)
					Expect(err).NotTo(HaveOccurred())

					pod := &corev1.Pod{}
					Expect(k8sClient.Get(ctx, types.NamespacedName{Name: target.PodName(ais, 2), Namespace: namespace}, pod)).To(Succeed())
					Expect(pod.Annotations).To(matcher)
				},
				Entry("an active target", readyStatus(), cos.BitFlags(0), Not(HaveKey(maintenanceAnnotation))),
				Entry("a target in maintenance", unreadyStatus(), aismeta.SnodeMaint, HaveKey(maintenanceAnnotation)),
			)

			It("scales up past an active target that has a removal annotation", func() {
				ais.Spec.TargetSpec.Size = apc.Ptr[int32](4)
				createTargetPod(2, readyStatus())
				annotateTargetPod(2, maintenanceAnnotation, "t3")
				t3 := &aismeta.Snode{DaeID: "t3", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-2"}}
				apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: aismeta.NodeMap{"t1": t1, "t2": t2, "t3": t3}}, nil)

				_, err := r.handleTargetScaling(ctx, ais, ss)
				Expect(err).NotTo(HaveOccurred())

				updated := &appsv1.StatefulSet{}
				Expect(k8sClient.Get(ctx, target.StatefulSetNSName(ais), updated)).To(Succeed())
				Expect(*updated.Spec.Replicas).To(Equal(int32(4)))
			})

			DescribeTable("reports a pending removal only while a target is unready",
				func(status corev1.PodStatus, readyReplicas int32, expected bool) {
					createTargetPod(2, status)
					annotateTargetPod(2, maintenanceAnnotation, "t3")
					ss.Status.ReadyReplicas = readyReplicas
					Expect(r.targetRemovalPending(ctx, ais, ss)).To(Equal(expected))
				},
				Entry("when every target is ready", readyStatus(), int32(3), false),
				Entry("when a target is unready", unreadyStatus(), int32(2), true),
			)
		})
	})

	Describe("isTargetScalingNeeded", func() {
		It("is true for an autoscale shrink even when unavailable replicas are within maxUnavailable", func() {
			ais.Spec.TargetSpec.Size = apc.Ptr[int32](-1)
			ais.Spec.TargetSpec.AutoScaleConf = &aisv1.AutoScaleConf{
				SizeLimit:      apc.Ptr[int32](3),
				MaxUnavailable: apc.Ptr[int32](1),
			}
			ais.Status.AutoScaleStatus.ExpectedTargetNodes = []string{"n0", "n1"}
			ss := &appsv1.StatefulSet{
				Spec:   appsv1.StatefulSetSpec{Replicas: apc.Ptr[int32](3)},
				Status: appsv1.StatefulSetStatus{Replicas: 3, ReadyReplicas: 2},
			}
			Expect(isTargetScalingNeeded(ais, ss)).To(BeTrue())
		})
	})
})

var _ = Describe("handleTargetState", func() {
	var (
		r         *Reconciler
		ais       *aisv1.AIStore
		namespace string
		ctx       = context.TODO()
	)

	BeforeEach(func() {
		namespace = "ais-test-" + rand.String(10)
		Expect(k8sClient.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})).To(Succeed())

		ais = &aisv1.AIStore{
			ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: namespace},
			Spec: aisv1.AIStoreSpec{
				InitImage: "init:latest",
				NodeImage: "node:latest",
				ProxySpec: aisv1.DaemonSpec{Size: apc.Ptr[int32](1)},
				TargetSpec: aisv1.TargetSpec{
					DaemonSpec: aisv1.DaemonSpec{
						Size: apc.Ptr[int32](1),
						ServiceSpec: aisv1.ServiceSpec{
							PublicPort:       apc.Ptr(intstr.FromInt32(51081)),
							IntraControlPort: apc.Ptr(intstr.FromInt32(51082)),
							IntraDataPort:    apc.Ptr(intstr.FromInt32(51083)),
						},
					},
					Mounts: []aisv1.Mount{{Path: "/data"}},
				},
				StateStorage: &aisv1.StateStorage{
					HostPath: &aisv1.StateHostPathConfig{Prefix: "/ais"},
				},
			},
		}
		Expect(k8sClient.Create(ctx, ais)).To(Succeed())

		mockCtrl := gomock.NewController(GinkgoT())
		clientManager := mocks.NewMockAISClientManagerInterface(mockCtrl)
		r = NewReconciler(aisclient.NewClient(k8sClient, k8sClient.Scheme()), events.NewFakeRecorder(8), ctrl.Log, clientManager)
	})

	It("should switch a RollingUpdate target statefulset to OnDelete before it updates the pod template", func() {
		expectOnDeleteBeforeTemplateUpdate(ctx, ais, r, "ais-target", reconcileTarget)
	})

	It("should leave a target statefulset that the AIStore does not control unchanged", func() {
		expectUnownedStatefulSetUnchanged(ctx, ais, target.NewTargetSS(ais, 2), r.handleTargetState)
	})

	It("should finish a started target removal when the desired size equals the replica count", func() {
		ais.Spec.TargetSpec.Size = apc.Ptr[int32](2)
		Expect(k8sClient.Update(ctx, ais)).To(Succeed())
		mockCtrl := gomock.NewController(GinkgoT())
		apiClient := mocks.NewMockAIStoreClientInterface(mockCtrl)
		clientManager := mocks.NewMockAISClientManagerInterface(mockCtrl)
		clientManager.EXPECT().GetClient(gomock.Any(), gomock.Any()).Return(apiClient, nil).AnyTimes()
		r = NewReconciler(aisclient.NewClient(k8sClient, k8sClient.Scheme()), events.NewFakeRecorder(8), ctrl.Log, clientManager)
		reconcileTarget(ctx, ais, r)

		ss := getStatefulSet(ctx, ais, k8sClient, "ais-target")
		ss.Status.Replicas = 2
		ss.Status.ObservedGeneration = ss.Generation
		Expect(k8sClient.Status().Update(ctx, &ss)).To(Succeed())
		for idx := range int32(2) {
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: target.PodName(ais, idx), Namespace: namespace, Labels: target.SelectorLabels(ais)},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: cmn.AISContainerName, Image: "aisnode:test"}}},
			}
			if idx == 1 {
				pod.Annotations = map[string]string{decommissionedAnnotation: "t2"}
			}
			Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		}
		t1 := &aismeta.Snode{DaeID: "t1", DaeType: apc.Target, ControlNet: aismeta.NetInfo{Hostname: "ais-target-0"}}
		apiClient.EXPECT().GetClusterMap().Return(&aismeta.Smap{Tmap: aismeta.NodeMap{"t1": t1}}, nil).AnyTimes()
		apiClient.EXPECT().SetClusterConfigUsingMsg(gomock.Any()).Return(nil)

		_, err := r.handleTargetState(ctx, ais)
		Expect(err).NotTo(HaveOccurred())

		ss = getStatefulSet(ctx, ais, k8sClient, "ais-target")
		Expect(*ss.Spec.Replicas).To(Equal(int32(1)))
	})
})

var _ = Describe("handleTargetState PodDisruptionBudget", func() {
	It("creates the PodDisruptionBudget when enabled and removes it when disabled", func(ctx SpecContext) {
		ais := &aisv1.AIStore{ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: "ais-ns", UID: "ais-uid"}}
		// A stale status makes handleTargetState return right after it reconciles the PDB.
		ss := controlledBy(ais, &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{
			Name: target.StatefulSetNSName(ais).Name, Namespace: "ais-ns", Generation: 1,
		}})
		c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(ss).Build()
		r := &Reconciler{k8sClient: aisclient.NewClient(c, scheme.Scheme)}
		pdb := &policyv1.PodDisruptionBudget{}

		ais.Spec.TargetSpec.PodDisruptionBudget = &aisv1.PDBSpec{Enabled: true}
		_, err := r.handleTargetState(ctx, ais)
		Expect(err).ToNot(HaveOccurred())
		Expect(c.Get(ctx, target.PDBNSName(ais), pdb)).To(Succeed())
		Expect(metav1.IsControlledBy(pdb, ais)).To(BeTrue())

		ais.Spec.TargetSpec.PodDisruptionBudget.Enabled = false
		_, err = r.handleTargetState(ctx, ais)
		Expect(err).ToNot(HaveOccurred())
		Expect(k8serrors.IsNotFound(c.Get(ctx, target.PDBNSName(ais), pdb))).To(BeTrue())
	})
})

var _ = Describe("handleTargetState with an unavailable autoscale target", func() {
	It("keeps every target while a target within the desired size stays unavailable", func(ctx SpecContext) {
		ais := &aisv1.AIStore{
			ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: "ais-ns", UID: "ais-uid"},
			Spec: aisv1.AIStoreSpec{
				InitImage:    "init:test",
				NodeImage:    "node:test",
				StateStorage: &aisv1.StateStorage{HostPath: &aisv1.StateHostPathConfig{Prefix: "/ais"}},
				TargetSpec: aisv1.TargetSpec{
					DaemonSpec: aisv1.DaemonSpec{Size: apc.Ptr[int32](-1)},
					Mounts:     []aisv1.Mount{{Path: "/data"}},
				},
			},
		}
		ais.Spec.TargetSpec.AutoScaleConf = &aisv1.AutoScaleConf{
			SizeLimit:      apc.Ptr[int32](3),
			MaxUnavailable: apc.Ptr[int32](1),
		}
		// The desired size is 2 while the StatefulSet holds 3 targets and target 1 is unavailable.
		ais.Status.AutoScaleStatus.ExpectedTargetNodes = []string{"n0", "n1"}

		ss := controlledBy(ais, target.NewTargetSS(ais, 3))
		ss.Generation = 1
		ss.Spec.UpdateStrategy.Type = appsv1.OnDeleteStatefulSetStrategyType
		ss.Status = appsv1.StatefulSetStatus{ObservedGeneration: 1, Replicas: 3, ReadyReplicas: 2}
		objs := make([]client.Object, 0, 4)
		objs = append(objs, ss)
		for idx := range int32(3) {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
				Name: target.PodName(ais, idx), Namespace: ais.Namespace, Labels: target.SelectorLabels(ais),
			}}
			if idx != 1 {
				pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
			}
			objs = append(objs, pod)
		}
		c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(objs...).Build()
		r := &Reconciler{k8sClient: aisclient.NewClient(c, scheme.Scheme), recorder: events.NewFakeRecorder(8)}

		// A zero result keeps the cluster Ready instead of requeueing it as Upgrading.
		for range 2 {
			result, err := r.handleTargetState(ctx, ais)
			Expect(err).ToNot(HaveOccurred())
			Expect(result.IsZero()).To(BeTrue())
			Expect(*getStatefulSet(ctx, ais, c, ss.Name).Spec.Replicas).To(Equal(int32(3)))
		}
	})
})
