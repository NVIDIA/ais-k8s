/*
 * Copyright (c) 2024-2026, NVIDIA CORPORATION. All rights reserved.
 */

package v1beta1

import (
	"context"

	aisapc "github.com/NVIDIA/aistore/api/apc"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/rand"
)

// minimalSpec returns the smallest spec the OpenAPI schema accepts.
func minimalSpec() AIStoreSpec {
	return AIStoreSpec{
		InitImage: "init-image:tag",
		NodeImage: "node-image:tag",
		ProxySpec: DaemonSpec{
			Size: aisapc.Ptr[int32](1),
		},
		TargetSpec: TargetSpec{
			DaemonSpec: DaemonSpec{
				Size: aisapc.Ptr[int32](1),
			},
			Mounts: []Mount{{Path: "/mnt"}},
		},
	}
}

var _ = Describe("AIStore", func() {
	Describe("Validation", func() {
		Describe("OpenAPI", func() {
			var namespace string

			BeforeEach(func() {
				namespace = "ais-test-" + rand.String(10)

				err := k8sClient.Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})
				Expect(err).ToNot(HaveOccurred())
			})

			DescribeTable("should reject AIStore definition", func(ais *AIStore, expectedMessage string) {
				// Extra setup.
				ais.ObjectMeta = metav1.ObjectMeta{
					Name:      "ais",
					Namespace: namespace,
				}

				err := k8sClient.Create(context.Background(), ais)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring(expectedMessage))
			},
				Entry(
					"not defined nodeImage",
					&AIStore{Spec: AIStoreSpec{InitImage: "", NodeImage: ""}},
					"spec.initImage in body should be at least 1 chars long",
				),
				Entry(
					"not defined initImage",
					&AIStore{Spec: AIStoreSpec{InitImage: "init-image:tag", NodeImage: ""}},
					"spec.nodeImage in body should be at least 1 chars long",
				),
				Entry(
					"not defined targetSpec.mounts",
					&AIStore{Spec: AIStoreSpec{
						InitImage: "init-image:tag",
						NodeImage: "node-image:tag",
					}},
					"spec.targetSpec.mounts: Required value",
				),
				Entry(
					"not defined size",
					&AIStore{Spec: AIStoreSpec{
						InitImage: "init-image:tag",
						NodeImage: "node-image:tag",
						ProxySpec: DaemonSpec{},
						TargetSpec: TargetSpec{
							Mounts: []Mount{{Path: "/mnt"}},
						},
					}},
					"Invalid cluster size, it is either not specified or value is not valid",
				),
				Entry(
					"not defined targetSpec.size",
					&AIStore{Spec: AIStoreSpec{
						InitImage: "init-image:tag",
						NodeImage: "node-image:tag",
						ProxySpec: DaemonSpec{
							Size: aisapc.Ptr[int32](1),
						},
						TargetSpec: TargetSpec{
							Mounts: []Mount{{Path: "/mnt"}},
						},
					}},
					"Invalid cluster size, it is either not specified or value is not valid",
				),
				Entry(
					"not defined proxySpec.size",
					&AIStore{Spec: AIStoreSpec{
						InitImage: "init-image:tag",
						NodeImage: "node-image:tag",
						ProxySpec: DaemonSpec{},
						TargetSpec: TargetSpec{
							DaemonSpec: DaemonSpec{
								Size: aisapc.Ptr[int32](1),
							},
							Mounts: []Mount{{Path: "/mnt"}},
						},
					}},
					"Invalid cluster size, it is either not specified or value is not valid",
				),
				Entry(
					"invalid value for size",
					&AIStore{Spec: AIStoreSpec{
						InitImage: "init-image:tag",
						NodeImage: "node-image:tag",
						Size:      aisapc.Ptr[int32](-2),
						ProxySpec: DaemonSpec{},
						TargetSpec: TargetSpec{
							Mounts: []Mount{{Path: "/mnt"}},
						},
					}},
					"Invalid value: -2: spec.size in body should be greater than or equal to -1",
				),
				Entry(
					"invalid value for targetSize.size",
					&AIStore{Spec: AIStoreSpec{
						InitImage: "init-image:tag",
						NodeImage: "node-image:tag",
						Size:      aisapc.Ptr[int32](1),
						ProxySpec: DaemonSpec{},
						TargetSpec: TargetSpec{
							DaemonSpec: DaemonSpec{
								Size: aisapc.Ptr[int32](-2),
							},
							Mounts: []Mount{{Path: "/mnt"}},
						},
					}},
					"spec.targetSpec.size in body should be greater than or equal to -1",
				),
				Entry(
					"invalid value for proxySize.size",
					&AIStore{Spec: AIStoreSpec{
						InitImage: "init-image:tag",
						NodeImage: "node-image:tag",
						ProxySpec: DaemonSpec{
							Size: aisapc.Ptr[int32](-2),
						},
						TargetSpec: TargetSpec{
							DaemonSpec: DaemonSpec{
								Size: aisapc.Ptr[int32](1),
							},
							Mounts: []Mount{{Path: "/mnt"}},
						},
					}},
					"Invalid value: -2: spec.proxySpec.size in body should be greater than or equal to -1",
				),
			)

			It("should pass AIStore definition", func() {
				ais := &AIStore{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "ais",
						Namespace: namespace,
					},
					Spec: minimalSpec(),
				}

				err := k8sClient.Create(context.Background(), ais)
				Expect(err).ToNot(HaveOccurred())
			})

			DescribeTable("auth", func(auth *AuthSpec, expectedMessage string) {
				spec := minimalSpec()
				spec.Auth = auth
				ais := &AIStore{
					ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: namespace},
					Spec:       spec,
				}

				err := k8sClient.Create(context.Background(), ais)
				if expectedMessage == "" {
					Expect(err).ToNot(HaveOccurred())
					return
				}
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring(expectedMessage))
			},
				Entry(
					"accepts a profile reference on its own",
					&AuthSpec{ProfileRef: &AuthProfileRef{Name: "prod-authn"}},
					"",
				),
				Entry(
					"rejects an empty profile name",
					&AuthSpec{ProfileRef: &AuthProfileRef{}},
					"spec.auth.profileRef.name in body should be at least 1 chars long",
				),
				Entry(
					"rejects auth without a profile reference",
					&AuthSpec{},
					"spec.auth.profileRef: Required value",
				),
			)

			DescribeTable("tls", func(tls *TLSSpec, expectedMessage string) {
				spec := minimalSpec()
				spec.TLS = tls
				ais := &AIStore{
					ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: namespace},
					Spec:       spec,
				}

				err := k8sClient.Create(context.Background(), ais)
				if expectedMessage == "" {
					Expect(err).ToNot(HaveOccurred())
					return
				}
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring(expectedMessage))
			},
				Entry(
					"accepts a public certificate with a server name",
					&TLSSpec{
						SecretName: aisapc.Ptr("tls-cert"),
						Public: &PublicTLSSpec{
							ServerName:  "ais.example.com",
							Certificate: &TLSCertificateConfig{IssuerRef: CertIssuerRef{Name: "test-issuer"}},
						},
					},
					"",
				),
				Entry(
					"accepts a public secret with a server name",
					&TLSSpec{
						SecretName: aisapc.Ptr("tls-cert"),
						Public: &PublicTLSSpec{
							SecretName: aisapc.Ptr("pub-tls-cert"),
							ServerName: "ais.example.com",
						},
					},
					"",
				),
				Entry(
					"rejects a public section with an empty server name",
					&TLSSpec{
						SecretName: aisapc.Ptr("tls-cert"),
						Public:     &PublicTLSSpec{SecretName: aisapc.Ptr("pub-tls-cert")},
					},
					"spec.tls.public.serverName in body should be at least 1 chars long",
				),
				Entry(
					"rejects a public section without a source",
					&TLSSpec{SecretName: aisapc.Ptr("tls-cert"), Public: &PublicTLSSpec{ServerName: "ais.example.com"}},
					"specify exactly one: secretName or certificate",
				),
				Entry(
					"rejects a public section without a cluster certificate",
					&TLSSpec{Public: &PublicTLSSpec{SecretName: aisapc.Ptr("pub-tls-cert"), ServerName: "ais.example.com"}},
					"public requires secretName or certificate",
				),
			)

			DescribeTable("target externalAccess", func(ea *ExternalAccessSpec, expectedMessage string) {
				spec := minimalSpec()
				spec.TargetSpec.ExternalAccess = ea
				ais := &AIStore{
					ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: namespace},
					Spec:       spec,
				}

				err := k8sClient.Create(context.Background(), ais)
				if expectedMessage == "" {
					Expect(err).ToNot(HaveOccurred())
					return
				}
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring(expectedMessage))
			},
				Entry(
					"accepts the external-dns hostname annotation without dns.externalDNSAnnotation",
					&ExternalAccessSpec{
						Annotations: map[string]string{ExternalDNSHostnameAnnotation: "x.example.com"},
						DNS:         &ExternalDNSSpec{Domain: "ais.example.com"},
					},
					"",
				),
				Entry(
					"rejects the external-dns hostname annotation with dns.externalDNSAnnotation",
					&ExternalAccessSpec{
						Annotations: map[string]string{ExternalDNSHostnameAnnotation: "x.example.com"},
						DNS:         &ExternalDNSSpec{Domain: "ais.example.com", ExternalDNSAnnotation: true},
					},
					"annotations cannot set "+ExternalDNSHostnameAnnotation,
				),
			)

			DescribeTable("backend", func(mutate func(*AIStoreSpec), expectedMessage string) {
				spec := minimalSpec()
				mutate(&spec)
				ais := &AIStore{
					ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: namespace},
					Spec:       spec,
				}

				err := k8sClient.Create(context.Background(), ais)
				if expectedMessage == "" {
					Expect(err).ToNot(HaveOccurred())
					return
				}
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring(expectedMessage))
			},
				Entry("accepts an empty provider block", func(s *AIStoreSpec) {
					s.Backend = &BackendSpec{GCP: &GCPBackendSpec{}}
				}, ""),
				Entry("accepts a deprecated secret name beside an empty provider block", func(s *AIStoreSpec) {
					s.GCPSecretName = aisapc.Ptr("creds")
					s.Backend = &BackendSpec{GCP: &GCPBackendSpec{}}
				}, ""),
				Entry("rejects an empty secret name", func(s *AIStoreSpec) {
					s.Backend = &BackendSpec{AWS: &AWSBackendSpec{SecretName: aisapc.Ptr("")}}
				}, "spec.backend.aws.secretName in body should be at least 1 chars long"),
				Entry("rejects a GCP secret name set in both fields", func(s *AIStoreSpec) {
					s.GCPSecretName = aisapc.Ptr("old")
					s.Backend = &BackendSpec{GCP: &GCPBackendSpec{SecretName: aisapc.Ptr("new")}}
				}, "gcpSecretName cannot be set together with backend.gcp.secretName"),
				Entry("rejects an AWS secret name set in both fields", func(s *AIStoreSpec) {
					s.AWSSecretName = aisapc.Ptr("old")
					s.Backend = &BackendSpec{AWS: &AWSBackendSpec{SecretName: aisapc.Ptr("new")}}
				}, "awsSecretName cannot be set together with backend.aws.secretName"),
				Entry("rejects an OCI secret name set in both fields", func(s *AIStoreSpec) {
					s.OCISecretName = aisapc.Ptr("old")
					s.Backend = &BackendSpec{OCI: &OCIBackendSpec{SecretName: aisapc.Ptr("new")}}
				}, "ociSecretName cannot be set together with backend.oci.secretName"),
			)
		})

		Describe("Custom validation", func() {
			DescribeTable("should fail AIStore validation", func(ais AIStore, expectedMessage string) {
				_, err := ais.ValidateSpec(context.Background())
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring(expectedMessage))
			},
				Entry(
					"empty size",
					AIStore{},
					"cluster size is not specified",
				),
				Entry(
					"invalid size",
					AIStore{Spec: AIStoreSpec{Size: aisapc.Ptr[int32](-2)}},
					"invalid cluster size -2, should be at least 1 or -1 for autoScaling",
				),
				Entry(
					"stateStorage unset",
					AIStore{Spec: AIStoreSpec{Size: aisapc.Ptr[int32](1)}},
					"AIS spec does not define stateStorage",
				),
				Entry(
					"stateStorage without a mode",
					AIStore{Spec: AIStoreSpec{Size: aisapc.Ptr[int32](1), StateStorage: &StateStorage{}}},
					"stateStorage must define exactly one of hostPath, pvc, or emptyDir",
				),
				Entry(
					"invalid proxy serviceSpec",
					AIStore{
						Spec: AIStoreSpec{
							Size: aisapc.Ptr[int32](1),
							StateStorage: &StateStorage{
								HostPath: &StateHostPathConfig{Prefix: "/mnt"},
							},
							ProxySpec: DaemonSpec{
								ServiceSpec: ServiceSpec{
									ServicePort: aisapc.Ptr(intstr.FromInt32(0)),
								},
							},
						},
					},
					"spec.proxySpec.servicePort: Invalid value: 0: must be between 1 and 65535",
				),
				Entry(
					"invalid target serviceSpec",
					AIStore{
						Spec: AIStoreSpec{
							Size: aisapc.Ptr[int32](1),
							StateStorage: &StateStorage{
								HostPath: &StateHostPathConfig{Prefix: "/mnt"},
							},
							ProxySpec: DaemonSpec{
								ServiceSpec: ServiceSpec{
									PublicPort:       aisapc.Ptr(intstr.FromInt32(51080)),
									IntraControlPort: aisapc.Ptr(intstr.FromInt32(51081)),
									IntraDataPort:    aisapc.Ptr(intstr.FromInt32(51082)),
								},
							},
							TargetSpec: TargetSpec{
								DaemonSpec: DaemonSpec{
									ServiceSpec: ServiceSpec{
										ServicePort: aisapc.Ptr(intstr.FromInt32(0)),
									},
								},
							},
						},
					},
					"spec.targetSpec.servicePort: Invalid value: 0: must be between 1 and 65535",
				),
				Entry(
					"proxy portPublic explicitly set to zero",
					AIStore{
						Spec: AIStoreSpec{
							Size: aisapc.Ptr[int32](1),
							StateStorage: &StateStorage{
								HostPath: &StateHostPathConfig{Prefix: "/mnt"},
							},
							ProxySpec: DaemonSpec{
								ServiceSpec: ServiceSpec{
									PublicPort: aisapc.Ptr(intstr.FromInt32(0)),
								},
							},
						},
					},
					"spec.proxySpec.portPublic: Invalid value: 0: must be between 1 and 65535",
				),
				Entry(
					"target LoadBalancer port",
					AIStore{
						Spec: AIStoreSpec{
							Size: aisapc.Ptr[int32](1),
							StateStorage: &StateStorage{
								HostPath: &StateHostPathConfig{Prefix: "/mnt"},
							},
							TargetSpec: TargetSpec{
								DaemonSpec: DaemonSpec{
									ExternalAccess: &ExternalAccessSpec{
										LoadBalancer: &LoadBalancerSpec{Port: aisapc.Ptr[int32](443)},
									},
								},
							},
						},
					},
					"spec.targetSpec.externalAccess.loadBalancer.port: Invalid value: 443: not supported",
				),
				Entry(
					"target hostPort mismatch with publicPort when using hostNetwork",
					AIStore{
						Spec: AIStoreSpec{
							Size: aisapc.Ptr[int32](1),
							StateStorage: &StateStorage{
								HostPath: &StateHostPathConfig{Prefix: "/mnt"},
							},
							TargetSpec: TargetSpec{
								HostNetwork: aisapc.Ptr(true),
								DaemonSpec: DaemonSpec{
									HostPort: aisapc.Ptr[int32](51090),
								},
							},
						},
					},
					"spec.targetSpec.hostPort: Invalid value: 51090: "+
						"must match spec.targetSpec.portPublic when hostNetwork is enabled",
				),
			)

			It("should pass AIStore validation", func() {
				ais := AIStore{
					Spec: AIStoreSpec{
						Size: aisapc.Ptr[int32](1),
						StateStorage: &StateStorage{
							HostPath: &StateHostPathConfig{Prefix: "/mnt"},
						},
						ProxySpec: DaemonSpec{
							ServiceSpec: ServiceSpec{
								PublicPort:       aisapc.Ptr(intstr.FromInt32(51080)),
								IntraControlPort: aisapc.Ptr(intstr.FromInt32(51081)),
								IntraDataPort:    aisapc.Ptr(intstr.FromInt32(51082)),
							},
						},
						TargetSpec: TargetSpec{
							DaemonSpec: DaemonSpec{
								ServiceSpec: ServiceSpec{
									PublicPort:       aisapc.Ptr(intstr.FromInt32(51080)),
									IntraControlPort: aisapc.Ptr(intstr.FromInt32(51081)),
									IntraDataPort:    aisapc.Ptr(intstr.FromInt32(51082)),
								},
							},
						},
					},
				}

				_, err := ais.ValidateSpec(context.Background())
				Expect(err).ToNot(HaveOccurred())
			})

			It("should pass with a target hostPort matching publicPort when using hostNetwork", func() {
				ais := AIStore{
					Spec: AIStoreSpec{
						Size: aisapc.Ptr[int32](1),
						StateStorage: &StateStorage{
							HostPath: &StateHostPathConfig{Prefix: "/mnt"},
						},
						TargetSpec: TargetSpec{
							HostNetwork: aisapc.Ptr(true),
							DaemonSpec: DaemonSpec{
								HostPort: aisapc.Ptr[int32](51090),
								ServiceSpec: ServiceSpec{
									PublicPort: aisapc.Ptr(intstr.FromInt32(51090)),
								},
							},
						},
					},
				}

				_, err := ais.ValidateSpec(context.Background())
				Expect(err).ToNot(HaveOccurred())
			})

			It("should not warn when servicePort is unset", func() {
				ais := AIStore{
					Spec: AIStoreSpec{
						Size: aisapc.Ptr[int32](1),
						StateStorage: &StateStorage{
							HostPath: &StateHostPathConfig{Prefix: "/mnt"},
						},
					},
				}

				warnings, err := ais.ValidateSpec(context.Background())
				Expect(err).ToNot(HaveOccurred())
				Expect(warnings).ToNot(ContainElement(ContainSubstring("servicePort")))
			})

			It("should warn when servicePort is set", func() {
				ais := AIStore{
					Spec: AIStoreSpec{
						Size: aisapc.Ptr[int32](1),
						StateStorage: &StateStorage{
							HostPath: &StateHostPathConfig{Prefix: "/mnt"},
						},
						ProxySpec: DaemonSpec{
							ServiceSpec: ServiceSpec{
								ServicePort: aisapc.Ptr(intstr.FromInt32(51080)),
							},
						},
						TargetSpec: TargetSpec{
							DaemonSpec: DaemonSpec{
								ServiceSpec: ServiceSpec{
									ServicePort: aisapc.Ptr(intstr.FromInt32(51081)),
								},
							},
						},
					},
				}

				warnings, err := ais.ValidateSpec(context.Background())
				Expect(err).ToNot(HaveOccurred())
				Expect(warnings).To(ContainElement(ContainSubstring("spec.proxySpec.servicePort is deprecated")))
				Expect(warnings).To(ContainElement(ContainSubstring("spec.targetSpec.servicePort is deprecated")))
			})

			It("should warn when networkAttachment is set", func() {
				ais := AIStore{
					Spec: AIStoreSpec{
						Size:          aisapc.Ptr[int32](1),
						NetAttachment: aisapc.Ptr("macvlan-conf"),
						StateStorage: &StateStorage{
							HostPath: &StateHostPathConfig{Prefix: "/mnt"},
						},
					},
				}

				warnings, err := ais.ValidateSpec(context.Background())
				Expect(err).ToNot(HaveOccurred())
				Expect(warnings).To(ContainElement(ContainSubstring("spec.networkAttachment is deprecated")))
			})

			DescribeTable("stateStorage.hostPath warning", func(stateStorage *StateStorage, wantWarn bool) {
				ais := AIStore{Spec: AIStoreSpec{Size: aisapc.Ptr[int32](1), StateStorage: stateStorage}}
				warnings, err := ais.ValidateSpec(context.Background())
				Expect(err).ToNot(HaveOccurred())
				if wantWarn {
					Expect(warnings).To(ContainElement(And(
						ContainSubstring("spec.stateStorage.hostPath is deprecated"), ContainSubstring("spec.stateStorage.emptyDir"))))
				} else {
					Expect(warnings).ToNot(ContainElement(ContainSubstring("stateStorage.hostPath")))
				}
			},
				Entry("warns when hostPath is set", &StateStorage{HostPath: &StateHostPathConfig{Prefix: "/mnt"}}, true),
				Entry("does not warn when emptyDir is set", &StateStorage{EmptyDir: &StateEmptyDirConfig{}}, false),
			)
		})
	})

	Describe("External access", func() {
		DescribeTable("ProxyExternalAccessEnabled", func(ais AIStore, want bool) {
			Expect(ais.ProxyExternalAccessEnabled()).To(Equal(want))
		},
			Entry("proxy externalAccess", AIStore{Spec: AIStoreSpec{
				ProxySpec: DaemonSpec{ExternalAccess: &ExternalAccessSpec{}},
			}}, true),
			Entry("target only", AIStore{Spec: AIStoreSpec{
				TargetSpec: TargetSpec{DaemonSpec: DaemonSpec{ExternalAccess: &ExternalAccessSpec{}}},
			}}, false),
			Entry("disabled", AIStore{Spec: AIStoreSpec{}}, false),
		)

		DescribeTable("TargetExternalAccessEnabled", func(ais AIStore, want bool) {
			Expect(ais.TargetExternalAccessEnabled()).To(Equal(want))
		},
			Entry("target externalAccess", AIStore{Spec: AIStoreSpec{
				TargetSpec: TargetSpec{DaemonSpec: DaemonSpec{ExternalAccess: &ExternalAccessSpec{}}},
			}}, true),
			Entry("proxy only", AIStore{Spec: AIStoreSpec{
				ProxySpec: DaemonSpec{ExternalAccess: &ExternalAccessSpec{}},
			}}, false),
			Entry("disabled", AIStore{Spec: AIStoreSpec{}}, false),
		)

		DescribeTable("RetainOnScaleDown", func(spec TargetSpec, want bool) {
			Expect(spec.RetainOnScaleDown()).To(Equal(want))
		},
			Entry("unset defaults to decommission", TargetSpec{}, false),
			Entry("decommission", TargetSpec{ScaleDownMode: ScaleDownModeDecommission}, false),
			Entry("retain", TargetSpec{ScaleDownMode: ScaleDownModeRetain}, true),
		)

		DescribeTable("RebalanceOnScaleDown", func(spec TargetSpec, want bool) {
			Expect(spec.RebalanceOnScaleDown()).To(Equal(want))
		},
			Entry("unset", TargetSpec{}, true),
			Entry("decommission", TargetSpec{ScaleDownMode: ScaleDownModeDecommission}, true),
			Entry("safe_decommission", TargetSpec{ScaleDownMode: ScaleDownModeSafeDecommission}, true),
			Entry("retain", TargetSpec{ScaleDownMode: ScaleDownModeRetain}, false),
			Entry("discard", TargetSpec{ScaleDownMode: ScaleDownModeDiscard}, false),
		)
	})

	DescribeTable("RebalanceEnabled", func(enabled *bool, want bool) {
		ais := AIStore{Spec: AIStoreSpec{ConfigToUpdate: &ConfigToUpdate{}}}
		ais.Spec.ConfigToUpdate.UpdateRebalanceEnabled(enabled)
		Expect(ais.RebalanceEnabled()).To(Equal(want))
	},
		Entry("unset", nil, true),
		Entry("enabled", aisapc.Ptr(true), true),
		Entry("disabled", aisapc.Ptr(false), false),
	)

	DescribeTable("GetMinReadyTargets and GetMinReadyProxies", func(daemon DaemonSpec, nodes []string, wantSize, wantMinReady int32) {
		ais := AIStore{
			Spec: AIStoreSpec{ProxySpec: daemon, TargetSpec: TargetSpec{DaemonSpec: daemon}},
			Status: AIStoreStatus{AutoScaleStatus: AutoScaleStatus{
				ExpectedTargetNodes: nodes,
				ExpectedProxyNodes:  nodes,
			}},
		}
		Expect(ais.GetTargetSize()).To(Equal(wantSize))
		Expect(ais.GetMinReadyTargets()).To(Equal(wantMinReady))
		Expect(ais.GetProxySize()).To(Equal(wantSize))
		Expect(ais.GetMinReadyProxies()).To(Equal(wantMinReady))
	},
		Entry("fixed size requires every daemon", DaemonSpec{Size: aisapc.Ptr[int32](3)}, nil, int32(3), int32(3)),
		Entry("autoscaling tolerates maxUnavailable", DaemonSpec{
			Size:          aisapc.Ptr[int32](-1),
			AutoScaleConf: &AutoScaleConf{MaxUnavailable: aisapc.Ptr[int32](1)},
		}, []string{"n0", "n1", "n2"}, int32(3), int32(2)),
		Entry("autoscaling shrinks with the size limit", DaemonSpec{
			Size:          aisapc.Ptr[int32](-1),
			AutoScaleConf: &AutoScaleConf{SizeLimit: aisapc.Ptr[int32](2), MaxUnavailable: aisapc.Ptr[int32](1)},
		}, []string{"n0", "n1", "n2"}, int32(2), int32(1)),
		Entry("autoscaling keeps at least one daemon ready", DaemonSpec{
			Size:          aisapc.Ptr[int32](-1),
			AutoScaleConf: &AutoScaleConf{MaxUnavailable: aisapc.Ptr[int32](5)},
		}, []string{"n0", "n1"}, int32(2), int32(1)),
	)
})
