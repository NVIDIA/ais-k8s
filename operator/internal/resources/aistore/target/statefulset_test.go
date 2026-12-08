/*
 * Copyright (c) 2025, NVIDIA CORPORATION. All rights reserved.
 */

package target

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"github.com/NVIDIA/aistore/api/apc"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	"github.com/ais-operator/internal/resources/aistore/cmn"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var (
	sampleMatchExpressions = func(operator metav1.LabelSelectorOperator, values []string) []metav1.LabelSelectorRequirement {
		return []metav1.LabelSelectorRequirement{{
			Key:      "baz",
			Operator: operator,
			Values:   values,
		}}
	}
)

var _ = Describe("Statefulset Target Volumes and Mounts", Label("short"), func() {
	selector := &metav1.LabelSelector{MatchExpressions: sampleMatchExpressions(metav1.LabelSelectorOpIn, []string{"hostname"})}
	size := resource.MustParse("1Gi")
	aisSpec := &aisv1.AIStore{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-ais",
			Namespace: "test-namespace",
		},
		Spec: aisv1.AIStoreSpec{
			Size: apc.Ptr(int32(1)),
			StateStorage: &aisv1.StateStorage{
				PVC: &aisv1.StatePVCConfig{StorageClass: "stateStorageClass"},
			},
			TargetSpec: aisv1.TargetSpec{},
		},
	}
	Describe("New Target with storageClass", func() {
		It("should return with VolumeClaimTemplates for state and data", func() {
			specCopy := aisSpec.DeepCopy()
			specCopy.Spec.TargetSpec.Mounts = []aisv1.Mount{{
				Path:         "/data/test",
				Size:         &size,
				StorageClass: apc.Ptr("dataStorageClass"),
				Selector:     selector,
			}}
			result := NewTargetSS(specCopy, *specCopy.Spec.Size)
			Expect(result).To(Not(BeNil()))
			Expect(result.Spec.VolumeClaimTemplates).To(HaveLen(2))
			Expect(result.Spec.VolumeClaimTemplates[0].Name).To(Equal(aisSpec.Name + "-data-test"))
			Expect(*result.Spec.VolumeClaimTemplates[0].Spec.StorageClassName).To(Equal("dataStorageClass"))
			Expect(result.Spec.VolumeClaimTemplates[0].Spec.Selector).To(Equal(selector))
			Expect(result.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests.Storage().String()).To(Equal(size.String()))
			Expect(result.Spec.VolumeClaimTemplates[1].Name).To(Equal(fmt.Sprintf("%s-%s-%s", aisSpec.Namespace, aisSpec.Name, "state")))
			Expect(*result.Spec.VolumeClaimTemplates[1].Spec.StorageClassName).To(Equal("stateStorageClass"))
			Expect(result.Spec.VolumeClaimTemplates[1].Spec.Resources.Requests.Storage().String()).To(Equal("1Gi"))

			// config-mount,logs,state,data
			Expect(result.Spec.Template.Spec.Containers[0].VolumeMounts).To(HaveLen(4))
		})
		It("should return with VolumeClaimTemplates for state and multiple for data", func() {
			specCopy := aisSpec.DeepCopy()
			moreDataSize := resource.MustParse("1000Gi")
			specCopy.Spec.TargetSpec.Mounts = []aisv1.Mount{
				{
					Path:         "/data/test",
					Size:         &size,
					StorageClass: apc.Ptr("dataStorageClass"),
					Selector:     selector,
				},
				{
					Path:         "/mount/largeDisk",
					Size:         &moreDataSize,
					StorageClass: apc.Ptr("largeDataStorageClass"),
					Selector:     selector,
				},
			}
			result := NewTargetSS(specCopy, *specCopy.Spec.Size)
			Expect(result).To(Not(BeNil()))
			// data mount 1
			Expect(result.Spec.VolumeClaimTemplates).To(HaveLen(3))
			Expect(result.Spec.VolumeClaimTemplates[0].Name).To(Equal(aisSpec.Name + "-data-test"))
			Expect(*result.Spec.VolumeClaimTemplates[0].Spec.StorageClassName).To(Equal("dataStorageClass"))
			Expect(result.Spec.VolumeClaimTemplates[0].Spec.Selector).To(Equal(selector))
			Expect(result.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests.Storage().String()).To(Equal(size.String()))
			// data mount 2
			Expect(result.Spec.VolumeClaimTemplates[1].Name).To(Equal(aisSpec.Name + "-mount-largeDisk"))
			Expect(*result.Spec.VolumeClaimTemplates[1].Spec.StorageClassName).To(Equal("largeDataStorageClass"))
			Expect(result.Spec.VolumeClaimTemplates[1].Spec.Selector).To(Equal(selector))
			// state
			Expect(result.Spec.VolumeClaimTemplates[1].Spec.Resources.Requests.Storage().String()).To(Equal(moreDataSize.String()))
			Expect(result.Spec.VolumeClaimTemplates[2].Name).To(Equal(fmt.Sprintf("%s-%s-%s", aisSpec.Namespace, aisSpec.Name, "state")))
			Expect(*result.Spec.VolumeClaimTemplates[2].Spec.StorageClassName).To(Equal("stateStorageClass"))
			Expect(result.Spec.VolumeClaimTemplates[2].Spec.Resources.Requests.Storage().String()).To(Equal("1Gi"))

			// config-mount,logs,state,data,data
			Expect(result.Spec.Template.Spec.Containers[0].VolumeMounts).To(HaveLen(5))
		})
	})
	Describe("New Target with hostMount", func() {
		It("should return no VolumeClaimTemplates but with volume mounts", func() {
			hostPathData := "/node/data"
			testHostMount := []aisv1.Mount{
				{
					Path:        hostPathData,
					UseHostPath: apc.Ptr(true),
				},
			}

			specCopy := aisSpec.DeepCopy()

			specCopy.Spec.StateStorage = &aisv1.StateStorage{
				HostPath: &aisv1.StateHostPathConfig{Prefix: "/etc/ais"},
			}

			specCopy.Spec.TargetSpec.Mounts = testHostMount
			result := NewTargetSS(specCopy, *specCopy.Spec.Size)
			Expect(result).To(Not(BeNil()))
			Expect(result.Spec.VolumeClaimTemplates).To(HaveLen(0))
			Expect(result.Spec.Template.Spec.Volumes).To(HaveLen(6))

			var dataVolume *v1.Volume
			// Expect the host path data mount to be created with a fixed volume name
			expectedName := "host-data-mount-0"
			expectedHostPath := path.Join(hostPathData, specCopy.Namespace, specCopy.Name, apc.Target)
			for _, dv := range result.Spec.Template.Spec.Volumes {
				if dv.Name == expectedName {
					dataVolume = &dv
				}
			}
			// Check that we found the expected data volume in the result with the right properties
			Expect(dataVolume).To(Not(BeNil()))
			Expect(dataVolume.Name).To(Equal(expectedName))
			Expect(dataVolume.HostPath).To(Not(BeNil()))
			Expect(dataVolume.HostPath.Path).To(Equal(expectedHostPath))
			Expect(*dataVolume.HostPath.Type).To(Equal(v1.HostPathDirectoryOrCreate))

			Expect(result.Spec.Template.Spec.Containers[0].VolumeMounts).To(HaveLen(4))
		})
	})

	Describe("PVCRetentionPolicy", func() {
		It("should not set PersistentVolumeClaimRetentionPolicy when nil", func() {
			specCopy := aisSpec.DeepCopy()
			specCopy.Spec.TargetSpec.Mounts = []aisv1.Mount{{
				Path:         "/data/test",
				Size:         &size,
				StorageClass: apc.Ptr("dataStorageClass"),
			}}
			result := NewTargetSS(specCopy, *specCopy.Spec.Size)
			Expect(result.Spec.PersistentVolumeClaimRetentionPolicy).To(BeNil())
		})

		It("should set PersistentVolumeClaimRetentionPolicy when specified", func() {
			specCopy := aisSpec.DeepCopy()
			specCopy.Spec.TargetSpec.Mounts = []aisv1.Mount{{
				Path:         "/data/test",
				Size:         &size,
				StorageClass: apc.Ptr("dataStorageClass"),
			}}
			specCopy.Spec.TargetSpec.PVCRetentionPolicy = &appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
				WhenDeleted: appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
				WhenScaled:  appsv1.RetainPersistentVolumeClaimRetentionPolicyType,
			}
			result := NewTargetSS(specCopy, *specCopy.Spec.Size)
			Expect(result.Spec.PersistentVolumeClaimRetentionPolicy).ToNot(BeNil())
			Expect(result.Spec.PersistentVolumeClaimRetentionPolicy.WhenDeleted).To(Equal(appsv1.DeletePersistentVolumeClaimRetentionPolicyType))
			Expect(result.Spec.PersistentVolumeClaimRetentionPolicy.WhenScaled).To(Equal(appsv1.RetainPersistentVolumeClaimRetentionPolicyType))
		})
	})

	Describe("New Target with emptyDir metadata", func() {
		It("should not create a state PVC and should use an emptyDir state volume", func() {
			specCopy := aisSpec.DeepCopy()
			specCopy.Spec.StateStorage = &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}
			specCopy.Spec.TargetSpec.Mounts = []aisv1.Mount{{
				Path:         "/data/test",
				Size:         &size,
				StorageClass: apc.Ptr("dataStorageClass"),
			}}

			result := NewTargetSS(specCopy, *specCopy.Spec.Size)
			Expect(result).ToNot(BeNil())

			// Only one VCT for data; no state PVC
			Expect(result.Spec.VolumeClaimTemplates).To(HaveLen(1))
			Expect(result.Spec.VolumeClaimTemplates[0].Name).To(Equal(specCopy.Name + "-data-test"))

			// State volume should be emptyDir in pod volumes
			var stateVol *v1.Volume
			for i := range result.Spec.Template.Spec.Volumes {
				if result.Spec.Template.Spec.Volumes[i].Name == "state-mount" {
					stateVol = &result.Spec.Template.Spec.Volumes[i]
				}
			}
			Expect(stateVol).ToNot(BeNil(), "state-mount volume must be present")
			Expect(stateVol.EmptyDir).ToNot(BeNil(), "state-mount must be emptyDir")
			Expect(stateVol.HostPath).To(BeNil(), "state-mount must not be a HostPath")

			// State VolumeMount must point to StateDir with no SubPathExpr
			var stateMount *v1.VolumeMount
			for i := range result.Spec.Template.Spec.Containers[0].VolumeMounts {
				if result.Spec.Template.Spec.Containers[0].VolumeMounts[i].Name == "state-mount" {
					stateMount = &result.Spec.Template.Spec.Containers[0].VolumeMounts[i]
				}
			}
			Expect(stateMount).ToNot(BeNil(), "state-mount VolumeMount must be present")
			Expect(stateMount.MountPath).To(Equal(cmn.StateDir))
			Expect(stateMount.SubPathExpr).To(BeEmpty(), "emptyDir mount must not use SubPathExpr")

			// config-mount, logs, state, data
			Expect(result.Spec.Template.Spec.Containers[0].VolumeMounts).To(HaveLen(4))
		})
	})

	Describe("PVC resource requests", func() {
		It("should round down fractional byte quantities to avoid exceeding PV capacity", func() {
			// 5.8Ti = 6,377,167,441,100.8 bytes — must round DOWN to 6,377,167,441,100
			fractionalSize := resource.MustParse("5.8Ti")
			specCopy := aisSpec.DeepCopy()
			specCopy.Spec.TargetSpec.Mounts = []aisv1.Mount{{
				Path:         "/data/test",
				Size:         &fractionalSize,
				StorageClass: apc.Ptr("dataStorageClass"),
				Selector:     selector,
			}}
			result := NewTargetSS(specCopy, *specCopy.Spec.Size)
			Expect(result.Spec.VolumeClaimTemplates).To(HaveLen(2))
			pvcSize := result.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests.Storage()
			// Value() returns ceil, so check the actual stored quantity is <= the original
			Expect(pvcSize.Cmp(fractionalSize)).To(BeNumerically("<=", 0),
				"PVC request must not exceed the original size (must round down, not up)")
			Expect(pvcSize.Value()).To(Equal(int64(6377167441100)),
				"5.8Ti should round down to 6377167441100 bytes")
		})
		It("should not modify whole-number quantities", func() {
			wholeSize := resource.MustParse("1Gi")
			specCopy := aisSpec.DeepCopy()
			specCopy.Spec.TargetSpec.Mounts = []aisv1.Mount{{
				Path:         "/data/test",
				Size:         &wholeSize,
				StorageClass: apc.Ptr("dataStorageClass"),
			}}
			result := NewTargetSS(specCopy, *specCopy.Spec.Size)
			pvcSize := result.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests.Storage()
			Expect(pvcSize.Value()).To(Equal(int64(1073741824)),
				"1Gi (whole bytes) should be unchanged")
		})
	})
})

var _ = Describe("Target NewInitContainerEnv", Label("short"), func() {
	newAIS := func(ea *aisv1.ExternalAccessSpec) *aisv1.AIStore {
		return &aisv1.AIStore{
			ObjectMeta: metav1.ObjectMeta{Name: "test-ais", Namespace: "test-ns"},
			Spec: aisv1.AIStoreSpec{
				PublicNetDNSMode: apc.Ptr(aisv1.PubNetDNSModePod),
				TargetSpec:       aisv1.TargetSpec{DaemonSpec: aisv1.DaemonSpec{ExternalAccess: ea}},
			},
		}
	}
	envNames := func(env []v1.EnvVar) []string {
		names := make([]string, len(env))
		for i := range env {
			names[i] = env[i].Name
		}
		return names
	}

	It("should advertise <pod>.<domain> instead of the LoadBalancer IP when a domain is set, even with hostNetwork", func() {
		ais := newAIS(&aisv1.ExternalAccessSpec{DNS: &aisv1.ExternalDNSSpec{Domain: "ais.example.com"}})
		ais.Spec.TargetSpec.HostNetwork = apc.Ptr(true)
		env := NewInitContainerEnv(ais)
		Expect(env).To(ContainElements(
			cmn.EnvFromValue(cmn.EnvEnableExternalAccess, "false"),
			cmn.EnvFromValue(cmn.EnvPublicDNSMode, string(aisv1.PubNetDNSModeIP)),
			cmn.EnvFromValue(cmn.EnvPublicHostname, "$(MY_POD).ais.example.com"),
			cmn.EnvFromValue(cmn.EnvPublicHostnameOverride, "$(MY_POD).ais.example.com"),
		))
		names := envNames(env)
		podIdx := slices.Index(names, cmn.EnvPodName)
		Expect(podIdx).To(And(BeNumerically(">=", 0), BeNumerically("<", slices.Index(names, cmn.EnvPublicHostname)), BeNumerically("<", slices.Index(names, cmn.EnvPublicHostnameOverride))))
		// aisinit discards the public hostname of targets on the host network in IP mode.
		Expect(names).NotTo(ContainElement(cmn.EnvHostNetwork))
	})

	It("should keep LoadBalancer IP discovery and the spec DNS mode without a domain", func() {
		env := NewInitContainerEnv(newAIS(&aisv1.ExternalAccessSpec{}))
		Expect(env).To(ContainElements(
			cmn.EnvFromValue(cmn.EnvEnableExternalAccess, "true"),
			cmn.EnvFromValue(cmn.EnvPublicDNSMode, string(aisv1.PubNetDNSModePod)),
		))
		names := envNames(env)
		Expect(names).NotTo(ContainElement(cmn.EnvPublicHostname))
		Expect(names).NotTo(ContainElement(cmn.EnvPublicHostnameOverride))
	})

	It("should advertise the host IP for hostPort without external access", func() {
		ais := newAIS(nil)
		ais.Spec.TargetSpec.HostPort = apc.Ptr(int32(51080))
		Expect(NewInitContainerEnv(ais)).To(ContainElements(
			cmn.EnvFromValue(cmn.EnvEnableExternalAccess, "false"),
			cmn.EnvFromFieldPath(cmn.EnvPublicHostname, "status.hostIP"),
		))
	})

	It("should pass hostNetwork to aisinit without a domain", func() {
		ais := newAIS(nil)
		ais.Spec.TargetSpec.HostNetwork = apc.Ptr(true)
		Expect(NewInitContainerEnv(ais)).To(ContainElements(
			cmn.EnvFromValue(cmn.EnvEnableExternalAccess, "false"),
			cmn.EnvFromValue(cmn.EnvHostNetwork, "true"),
		))
	})
})

var _ = DescribeTable("Target NewAISContainerEnv cloud credentials", Label("short"),
	func(spec aisv1.AIStoreSpec, wantGCP, wantOCI bool) {
		env := NewAISContainerEnv(&aisv1.AIStore{Spec: spec})
		for _, tt := range []struct {
			want bool
			env  v1.EnvVar
		}{
			{wantGCP, cmn.EnvFromValue(cmn.EnvGoogleCreds, filepath.Join(DefaultGCPDir, DefaultGCPConfig))},
			{wantOCI, cmn.EnvFromValue(cmn.EnvOCIConfig, filepath.Join(DefaultOCIDir, DefaultOCIConfig))},
		} {
			if tt.want {
				Expect(env).To(ContainElement(tt.env))
			} else {
				Expect(env).NotTo(ContainElement(HaveField("Name", tt.env.Name)))
			}
		}
	},
	Entry("without a backend", aisv1.AIStoreSpec{}, false, false),
	Entry("with the deprecated secret names", aisv1.AIStoreSpec{
		GCPSecretName: apc.Ptr("gcp-creds"), OCISecretName: apc.Ptr("oci-creds"),
	}, true, true),
	Entry("with backend secret names", aisv1.AIStoreSpec{Backend: &aisv1.BackendSpec{
		GCP: &aisv1.GCPBackendSpec{SecretName: apc.Ptr("gcp-creds")},
		OCI: &aisv1.OCIBackendSpec{SecretName: apc.Ptr("oci-creds")},
	}}, true, true),
	Entry("with empty backend blocks", aisv1.AIStoreSpec{Backend: &aisv1.BackendSpec{
		GCP: &aisv1.GCPBackendSpec{}, OCI: &aisv1.OCIBackendSpec{},
	}}, false, false),
	Entry("with the providers in configToUpdate.backend", aisv1.AIStoreSpec{
		ConfigToUpdate: &aisv1.ConfigToUpdate{Backend: &map[string]aisv1.Empty{apc.GCP: {}, apc.OCI: {}}},
	}, true, true),
)

var _ = DescribeTable("Target cloud Secret volumes and mounts", Label("short"),
	func(spec aisv1.AIStoreSpec, wantMounts map[string]string) {
		spec.Size = apc.Ptr(int32(1))
		spec.StateStorage = &aisv1.StateStorage{EmptyDir: &aisv1.StateEmptyDirConfig{}}
		ss := NewTargetSS(&aisv1.AIStore{
			ObjectMeta: metav1.ObjectMeta{Name: "test-ais", Namespace: "test-namespace"},
			Spec:       spec,
		}, 1)
		podSpec := ss.Spec.Template.Spec

		// Maps each Secret volume to the Secret it names, then each Secret to its mount path.
		secretOfVolume := map[string]string{}
		for _, vol := range podSpec.Volumes {
			if vol.Secret != nil {
				secretOfVolume[vol.Name] = vol.Secret.SecretName
			}
		}
		gotMounts := map[string]string{}
		for _, mount := range podSpec.Containers[0].VolumeMounts {
			if secret, ok := secretOfVolume[mount.Name]; ok {
				gotMounts[secret] = mount.MountPath
			}
		}
		Expect(gotMounts).To(Equal(wantMounts))
		Expect(secretOfVolume).To(HaveLen(len(wantMounts)))
	},
	Entry("without a backend", aisv1.AIStoreSpec{}, map[string]string{}),
	Entry("with an empty backend block", aisv1.AIStoreSpec{
		Backend: &aisv1.BackendSpec{GCP: &aisv1.GCPBackendSpec{}},
	}, map[string]string{}),
	Entry("with the deprecated secret names", aisv1.AIStoreSpec{
		GCPSecretName: apc.Ptr("gcp-old"), AWSSecretName: apc.Ptr("aws-old"), OCISecretName: apc.Ptr("oci-old"),
	}, map[string]string{"gcp-old": DefaultGCPDir, "aws-old": DefaultAWSDir, "oci-old": DefaultOCIDir}),
	Entry("with backend secret names", aisv1.AIStoreSpec{Backend: &aisv1.BackendSpec{
		GCP: &aisv1.GCPBackendSpec{SecretName: apc.Ptr("gcp-new")},
		AWS: &aisv1.AWSBackendSpec{SecretName: apc.Ptr("aws-new")},
		OCI: &aisv1.OCIBackendSpec{SecretName: apc.Ptr("oci-new")},
	}}, map[string]string{"gcp-new": DefaultGCPDir, "aws-new": DefaultAWSDir, "oci-new": DefaultOCIDir}),
)
