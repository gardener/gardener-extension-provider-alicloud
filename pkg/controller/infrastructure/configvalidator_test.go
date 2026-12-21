// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package infrastructure_test

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/gardener/gardener/extensions/pkg/controller/infrastructure"
	gardencorev1beta1 "github.com/gardener/gardener/pkg/apis/core/v1beta1"
	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	testutils "github.com/gardener/gardener/pkg/utils/test"
	. "github.com/gardener/gardener/pkg/utils/test/matchers"
	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
	"go.uber.org/mock/gomock"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/gardener/gardener-extension-provider-alicloud/pkg/alicloud"
	apisalicloud "github.com/gardener/gardener-extension-provider-alicloud/pkg/apis/alicloud"
	apisalicloudv1alpha1 "github.com/gardener/gardener-extension-provider-alicloud/pkg/apis/alicloud/v1alpha1"
	. "github.com/gardener/gardener-extension-provider-alicloud/pkg/controller/infrastructure"
	"github.com/gardener/gardener-extension-provider-alicloud/pkg/controller/infrastructure/infraflow/aliclient"
	mockaliclient "github.com/gardener/gardener-extension-provider-alicloud/pkg/controller/infrastructure/infraflow/aliclient/mock"
)

const (
	name      = "infrastructure"
	namespace = "shoot--foobar--alicloud"
	region    = "eu-central-1"
	vpcID     = "vpc-123456"
	eipID     = "eip-123456"

	accessKeyID     = "accessKeyID"
	secretAccessKey = "secretAccessKey"
	credentialsFile = "credentialsFile"
)

var _ = Describe("ConfigValidator", func() {
	var (
		ctrl        *gomock.Controller
		c           client.Client
		ctx         context.Context
		logger      logr.Logger
		actor       *mockaliclient.MockActor
		actorFactor *mockaliclient.MockFactory
		cv          infrastructure.ConfigValidator
		infra       *extensionsv1alpha1.Infrastructure
		secret      *corev1.Secret

		mgr *testutils.FakeManager
	)

	BeforeEach(func() {
		ctrl = gomock.NewController(GinkgoT())
		ctx = context.TODO()
		logger = log.Log.WithName("test")

		actorFactor = mockaliclient.NewMockFactory(ctrl)
		actor = mockaliclient.NewMockActor(ctrl)

		infra = &extensionsv1alpha1.Infrastructure{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
			},
			Spec: extensionsv1alpha1.InfrastructureSpec{
				DefaultSpec: extensionsv1alpha1.DefaultSpec{
					Type: alicloud.Type,
					ProviderConfig: &runtime.RawExtension{
						Raw: encode(&apisalicloud.InfrastructureConfig{
							Networks: apisalicloud.Networks{
								VPC: apisalicloud.VPC{
									ID: ptr.To(vpcID),
								},
							},
						}),
					},
				},
				Region: region,
				SecretRef: corev1.SecretReference{
					Name:      name,
					Namespace: namespace,
				},
			},
		}
		secret = &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{
				alicloud.AccessKeyID:     []byte(accessKeyID),
				alicloud.AccessKeySecret: []byte(secretAccessKey),
				alicloud.CredentialsFile: []byte(credentialsFile),
			},
		}

		scheme := runtime.NewScheme()
		Expect(corev1.AddToScheme(scheme)).To(Succeed())
		Expect(extensionsv1alpha1.AddToScheme(scheme)).To(Succeed())
		c = fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(secret).Build()
		mgr = &testutils.FakeManager{Client: c}
		cv = NewConfigValidator(mgr, logger, actorFactor)

		actorFactor.EXPECT().NewActorFromAuthConfig(gomock.Any(), region, gomock.Any()).Return(actor, nil)
	})

	AfterEach(func() {
		ctrl.Finish()
	})

	It("should forbid when provide vpc id but call get VPC failed", func() {
		actor.EXPECT().GetVpc(ctx, vpcID).Return(nil, fmt.Errorf("not found"))
		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ConsistOfFields(Fields{
			"Type":  Equal(field.ErrorTypeInternal),
			"Field": Equal("networks.vpc.id"),
		}))
	})

	It("should forbid when provide vpc id but VPC doesn't exist", func() {
		actor.EXPECT().GetVpc(ctx, vpcID).Return(nil, nil)
		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ConsistOfFields(Fields{
			"Type":  Equal(field.ErrorTypeNotFound),
			"Field": Equal("networks.vpc.id"),
		}))
	})

	It("should forbid when provide vpc id and gardenerManagedNATGateway is false or null but call ListNatGatewaysByVPC failed", func() {
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{}, fmt.Errorf("not found"))

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ConsistOfFields(Fields{
			"Type":  Equal(field.ErrorTypeInternal),
			"Field": Equal("networks.vpc.id"),
		}))
	})

	It("should forbid when provide vpc id and gardenerManagedNATGateway is false or null but no natgateway found in the vpc", func() {
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(nil, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ConsistOfFields(Fields{
			"Type":   Equal(field.ErrorTypeInvalid),
			"Field":  Equal("networks.vpc.id"),
			"Detail": Equal("no user natgateway found"),
		}))
	})

	It("should forbid when provide vpc id and gardenerManagedNATGateway is false or null but more than one natgateway in the vpc", func() {
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{
			{NatGatewayId: "ngw-1"},
			{NatGatewayId: "ngw-2"},
		}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{
			"ngw-1": {},
			"ngw-2": {},
		}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ConsistOfFields(Fields{
			"Type":   Equal(field.ErrorTypeInvalid),
			"Field":  Equal("networks.vpc.id"),
			"Detail": Equal("more than one user natgateway found"),
		}))
	})

	It("should filter out Gardener-managed NAT Gateways from other shoots when checking user NatGateway", func() {
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{
			{NatGatewayId: "ngw-user"},
			{NatGatewayId: "ngw-other-shoot"},
		}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{
			"ngw-user":        {},
			"ngw-other-shoot": {"kubernetes.io/cluster/other-ns": "1"},
		}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(BeEmpty())
	})

	It("should succeed when provide vpc exist and natgateway exist", func() {
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{
			{NatGatewayId: "ngw-1"},
		}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{
			"ngw-1": {},
		}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(BeEmpty())
	})

	It("should forbid when gardenerManagedNATGateway is true and another shoot exists in the VPC but useCustomRouteTable is not set", func() {
		infra.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeCreate}
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{
					ID:                        ptr.To(vpcID),
					GardenerManagedNATGateway: ptr.To(true),
					UseCustomRouteTable:       ptr.To(false),
				},
				Zones: []apisalicloud.Zone{
					{Name: "zone_1"},
				},
			},
		})
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().FindVSwitchesByVPC(ctx, vpcID).Return([]*aliclient.VSwitch{
			{VSwitchId: "vsw-other", Tags: aliclient.Tags{"kubernetes.io/cluster/other-shoot": "1"}},
		}, nil)
		actor.EXPECT().ListEnhanhcedNatGatewayAvailableZones(ctx, region).Return([]string{"zone_1", "zone_2"}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
			"Type":  Equal(field.ErrorTypeRequired),
			"Field": Equal("networks.vpc.useCustomRouteTable"),
		}))))
	})

	It("should succeed when creating a shoot in a shared VPC with both gardenerManagedNATGateway and useCustomRouteTable set", func() {
		infra.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeCreate}
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{
					ID:                        ptr.To(vpcID),
					GardenerManagedNATGateway: ptr.To(true),
					UseCustomRouteTable:       ptr.To(true),
				},
				Zones: []apisalicloud.Zone{
					{Name: "zone_1"},
				},
			},
		})
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().FindVSwitchesByVPC(ctx, vpcID).Return([]*aliclient.VSwitch{
			{VSwitchId: "vsw-other", Tags: aliclient.Tags{"kubernetes.io/cluster/other-shoot": "1"}},
		}, nil)
		actor.EXPECT().ListEnhanhcedNatGatewayAvailableZones(ctx, region).Return([]string{"zone_1", "zone_2"}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(BeEmpty())
	})

	It("should not be tripped by own VSwitches when retrying a failed create", func() {
		infra.Status.LastOperation = &gardencorev1beta1.LastOperation{
			Type:  gardencorev1beta1.LastOperationTypeCreate,
			State: gardencorev1beta1.LastOperationStateError,
		}
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
		actor.EXPECT().FindVSwitchesByVPC(ctx, vpcID).Return([]*aliclient.VSwitch{
			{VSwitchId: "vsw-own", Tags: aliclient.Tags{fmt.Sprintf("kubernetes.io/cluster/%s", namespace): "1"}},
		}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(BeEmpty())
	})

	It("should skip multi-shoot check when LastOperation.Type is Reconcile", func() {
		infra.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeReconcile}
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
		// FindVSwitchesByVPC must NOT be called for reconcile operations

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(BeEmpty())
	})

	It("should forbid when provide eip id but call get EIP failed", func() {
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{},
				Zones: []apisalicloud.Zone{
					{
						Name: "zone_1",
						NatGateway: &apisalicloud.NatGatewayConfig{
							EIPAllocationID: ptr.To(eipID),
						},
					},
				},
			},
		})
		actor.EXPECT().ListEnhanhcedNatGatewayAvailableZones(ctx, region).Return([]string{
			"zone_1",
			"zone_2",
		}, nil)
		actor.EXPECT().GetEIP(ctx, eipID).Return(nil, fmt.Errorf("not found"))

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ConsistOfFields(Fields{
			"Type":  Equal(field.ErrorTypeInternal),
			"Field": Equal("networks.zones[].natGateway.eipAllocationID"),
		}))
	})

	It("should forbid when provide eip id but EIP doesn't exist", func() {
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{},
				Zones: []apisalicloud.Zone{
					{
						Name: "zone_1",
						NatGateway: &apisalicloud.NatGatewayConfig{
							EIPAllocationID: ptr.To(eipID),
						},
					},
				},
			},
		})
		actor.EXPECT().ListEnhanhcedNatGatewayAvailableZones(ctx, region).Return([]string{
			"zone_1",
			"zone_2",
		}, nil)
		actor.EXPECT().GetEIP(ctx, eipID).Return(nil, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ConsistOfFields(Fields{
			"Type":  Equal(field.ErrorTypeNotFound),
			"Field": Equal("networks.zones[].natGateway.eipAllocationID"),
		}))
	})

	It("should forbid when provide eip id duplicated", func() {
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{},
				Zones: []apisalicloud.Zone{
					{
						Name: "zone_1",
						NatGateway: &apisalicloud.NatGatewayConfig{
							EIPAllocationID: ptr.To(eipID),
						},
					},
					{
						Name: "zone_2",
						NatGateway: &apisalicloud.NatGatewayConfig{
							EIPAllocationID: ptr.To(eipID),
						},
					},
				},
			},
		})
		actor.EXPECT().ListEnhanhcedNatGatewayAvailableZones(ctx, region).Return([]string{
			"zone_1",
			"zone_2",
		}, nil)
		actor.EXPECT().GetEIP(ctx, eipID).Return(&aliclient.EIP{}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ConsistOfFields(Fields{
			"Type":  Equal(field.ErrorTypeForbidden),
			"Field": Equal("networks.zones[].natGateway.eipAllocationID"),
		}))
	})

	It("should forbid when the zone is not EnhanhcedNatGateway available zone", func() {
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{},
				Zones: []apisalicloud.Zone{
					{
						Name: "zone_invalid",
					},
				},
			},
		})
		actor.EXPECT().ListEnhanhcedNatGatewayAvailableZones(ctx, region).Return([]string{
			"zone_1",
			"zone_2",
		}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ConsistOfFields(Fields{
			"Type":  Equal(field.ErrorTypeForbidden),
			"Field": Equal("networks.zones[0].name"),
		}))
	})

	It("should succeed when provide EIP exist and natgateway zone valid", func() {
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{},
				Zones: []apisalicloud.Zone{
					{
						Name: "zone_1",
						NatGateway: &apisalicloud.NatGatewayConfig{
							EIPAllocationID: ptr.To(eipID),
						},
					},
				},
			},
		})
		actor.EXPECT().ListEnhanhcedNatGatewayAvailableZones(ctx, region).Return([]string{
			"zone_1",
			"zone_2",
		}, nil)
		actor.EXPECT().GetEIP(ctx, eipID).Return(&aliclient.EIP{}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(BeEmpty())
	})

	It("should skip CIDR conflict check when LastOperation is not Create", func() {
		infra.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeReconcile}
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{
					ID: ptr.To(vpcID),
				},
				Zones: []apisalicloud.Zone{{Name: "zone_1", Workers: "192.168.1.0/24"}},
			},
		})
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
		// FindVSwitchesByVPC must NOT be called on reconcile

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(BeEmpty())
	})

	It("should return field.Invalid when a zone worker CIDR conflicts with a foreign vswitch on create", func() {
		infra.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeCreate}
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{
					ID: ptr.To(vpcID),
				},
				Zones: []apisalicloud.Zone{{Name: "zone_1", Workers: "192.168.1.0/24"}},
			},
		})
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
		actor.EXPECT().FindVSwitchesByVPC(ctx, vpcID).Return([]*aliclient.VSwitch{
			{VSwitchId: "vsw-foreign", Name: "user-vsw", CidrBlock: "192.168.1.0/24"},
		}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
			"Type":   Equal(field.ErrorTypeInvalid),
			"Field":  Equal("networks.zones[0].workers"),
			"Detail": ContainSubstring("conflicts with existing vswitch vsw-foreign"),
		}))))
	})

	It("should pass when a zone worker CIDR matches only this shoot's own vswitch on create retry", func() {
		infra.Status.LastOperation = &gardencorev1beta1.LastOperation{
			Type:  gardencorev1beta1.LastOperationTypeCreate,
			State: gardencorev1beta1.LastOperationStateError,
		}
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{
					ID: ptr.To(vpcID),
				},
				Zones: []apisalicloud.Zone{{Name: "zone_1", Workers: "192.168.1.0/24"}},
			},
		})
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
		// vswitch name starts with "<namespace>-" — treated as own, must not trigger conflict
		actor.EXPECT().FindVSwitchesByVPC(ctx, vpcID).Return([]*aliclient.VSwitch{
			{VSwitchId: "vsw-own", Name: namespace + "-zone_1-vsw", CidrBlock: "192.168.1.0/24"},
		}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(BeEmpty())
	})

	It("should pass when no foreign vswitches have overlapping CIDRs on create", func() {
		infra.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeCreate}
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
			Networks: apisalicloud.Networks{
				VPC: apisalicloud.VPC{
					ID: ptr.To(vpcID),
				},
				Zones: []apisalicloud.Zone{{Name: "zone_1", Workers: "192.168.1.0/24"}},
			},
		})
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
		actor.EXPECT().FindVSwitchesByVPC(ctx, vpcID).Return([]*aliclient.VSwitch{
			{VSwitchId: "vsw-other", Name: "user-vsw", CidrBlock: "192.168.2.0/24"},
		}, nil)

		errorList := cv.Validate(ctx, infra)
		Expect(errorList).To(BeEmpty())
	})

	Context("BYO VSwitch", func() {
		const (
			vswID0 = "vsw-workers-a"
			vswID1 = "vsw-workers-b"
			sgID   = "sg-byo-nodes"
		)

		BeforeEach(func() {
			infra.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeCreate}
			infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
				Networks: apisalicloud.Networks{
					VPC: apisalicloud.VPC{ID: ptr.To(vpcID)},
					Zones: []apisalicloud.Zone{
						{Name: "zone_1", WorkersVSwitchID: ptr.To(vswID0)},
						{Name: "zone_2", WorkersVSwitchID: ptr.To(vswID1)},
					},
				},
			})
		})

		It("should succeed with valid BYO VSwitches", func() {
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
				VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
			}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID1).Return(&aliclient.VSwitch{
				VSwitchId: vswID1, VpcId: ptr.To(vpcID), ZoneId: "zone_2",
			}, nil)

			Expect(cv.Validate(ctx, infra)).To(BeEmpty())
		})

		It("should forbid when VSwitch does not exist", func() {
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID0).Return(nil, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID1).Return(&aliclient.VSwitch{
				VSwitchId: vswID1, VpcId: ptr.To(vpcID), ZoneId: "zone_2",
			}, nil)

			errorList := cv.Validate(ctx, infra)
			Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeNotFound),
				"Field": Equal("networks.zones[0].workersVSwitchID"),
			}))))
		})

		It("should forbid when VSwitch belongs to a different VPC", func() {
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
				VSwitchId: vswID0, VpcId: ptr.To("vpc-other"), ZoneId: "zone_1",
			}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID1).Return(&aliclient.VSwitch{
				VSwitchId: vswID1, VpcId: ptr.To(vpcID), ZoneId: "zone_2",
			}, nil)

			errorList := cv.Validate(ctx, infra)
			Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeInvalid),
				"Field":  Equal("networks.zones[0].workersVSwitchID"),
				"Detail": ContainSubstring("does not belong to VPC"),
			}))))
		})

		It("should forbid when VSwitch is in a different zone than zone.name", func() {
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
				VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_99",
			}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID1).Return(&aliclient.VSwitch{
				VSwitchId: vswID1, VpcId: ptr.To(vpcID), ZoneId: "zone_2",
			}, nil)

			errorList := cv.Validate(ctx, infra)
			Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":   Equal(field.ErrorTypeInvalid),
				"Field":  Equal("networks.zones[0].workersVSwitchID"),
				"Detail": ContainSubstring("zone_99"),
			}))))
		})

		It("should skip NAT Gateway check in BYO mode", func() {
			// ListNatGatewaysByVPC must NOT be called; FindVSwitchesByVPC must NOT be called
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
				VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
			}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID1).Return(&aliclient.VSwitch{
				VSwitchId: vswID1, VpcId: ptr.To(vpcID), ZoneId: "zone_2",
			}, nil)

			Expect(cv.Validate(ctx, infra)).To(BeEmpty())
		})

		It("should skip CIDR conflict check in BYO mode (FindVSwitchesByVPC not called)", func() {
			// FindVSwitchesByVPC must NOT be called in BYO mode
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
				VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
			}, nil)
			actor.EXPECT().GetVSwitch(ctx, vswID1).Return(&aliclient.VSwitch{
				VSwitchId: vswID1, VpcId: ptr.To(vpcID), ZoneId: "zone_2",
			}, nil)

			Expect(cv.Validate(ctx, infra)).To(BeEmpty())
		})

		Context("BYO VSwitch + nodesSecurityGroupID", func() {
			BeforeEach(func() {
				infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
					Networks: apisalicloud.Networks{
						VPC:                  apisalicloud.VPC{ID: ptr.To(vpcID)},
						NodesSecurityGroupID: ptr.To(sgID),
						Zones: []apisalicloud.Zone{
							{Name: "zone_1", WorkersVSwitchID: ptr.To(vswID0)},
						},
					},
				})
			})

			It("should succeed when security group exists and belongs to VPC", func() {
				actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
				actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
					VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)
				actor.EXPECT().GetSecurityGroup(ctx, sgID).Return(&aliclient.SecurityGroup{
					SecurityGroupId: sgID, VpcId: vpcID,
				}, nil)

				Expect(cv.Validate(ctx, infra)).To(BeEmpty())
			})

			It("should forbid when security group does not exist", func() {
				actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
				actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
					VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)
				actor.EXPECT().GetSecurityGroup(ctx, sgID).Return(nil, nil)

				errorList := cv.Validate(ctx, infra)
				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":  Equal(field.ErrorTypeNotFound),
					"Field": Equal("networks.nodesSecurityGroupID"),
				}))))
			})

			It("should forbid when security group belongs to a different VPC", func() {
				actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
				actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
					VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)
				actor.EXPECT().GetSecurityGroup(ctx, sgID).Return(&aliclient.SecurityGroup{
					SecurityGroupId: sgID, VpcId: "vpc-other",
				}, nil)

				errorList := cv.Validate(ctx, infra)
				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("networks.nodesSecurityGroupID"),
					"Detail": ContainSubstring("does not belong to VPC"),
				}))))
			})
		})

		Context("BYO VSwitch + dualStack", func() {
			BeforeEach(func() {
				infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
					DualStack: &apisalicloud.DualStack{Enabled: true},
					Networks: apisalicloud.Networks{
						VPC: apisalicloud.VPC{ID: ptr.To(vpcID)},
						Zones: []apisalicloud.Zone{
							{Name: "zone_1", WorkersVSwitchID: ptr.To(vswID0)},
						},
					},
				})
				// VPC IPv6 check required for dualStack
				actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
				actor.EXPECT().GetVpcIpv6Info(ctx, vpcID).Return("2408:xxxx::/56", nil)
				actor.EXPECT().FindIpv6GatewayByVPC(ctx, vpcID).Return(&aliclient.IPv6Gateway{Ipv6GatewayId: "ipv6gw-1"}, nil)
			})

			It("should succeed when VSwitch has IPv6 CIDR configured", func() {
				actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
					VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)
				actor.EXPECT().GetVSwitchIpv6CidrBlock(ctx, vswID0).Return("2408:xxxx:0:1::/64", nil)

				Expect(cv.Validate(ctx, infra)).To(BeEmpty())
			})

			It("should forbid when VSwitch has no IPv6 CIDR", func() {
				actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
					VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)
				actor.EXPECT().GetVSwitchIpv6CidrBlock(ctx, vswID0).Return("", nil)

				errorList := cv.Validate(ctx, infra)
				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeInvalid),
					"Field":  Equal("networks.zones[0].workersVSwitchID"),
					"Detail": ContainSubstring("IPv6 CIDR"),
				}))))
			})
		})

		Context("BYO VSwitch change detection", func() {
			const newVswID = "vsw-workers-new"

			BeforeEach(func() {
				infra.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeReconcile}
				infra.Status.ProviderStatus = &runtime.RawExtension{
					Raw: encodeStatus(&apisalicloudv1alpha1.InfrastructureStatus{
						VPC: apisalicloudv1alpha1.VPCStatus{
							VSwitches: []apisalicloudv1alpha1.VSwitch{
								{Purpose: apisalicloudv1alpha1.PurposeNodes, ID: vswID0, Zone: "zone_1"},
							},
						},
					}),
				}
				infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
					Networks: apisalicloud.Networks{
						VPC: apisalicloud.VPC{ID: ptr.To(vpcID)},
						Zones: []apisalicloud.Zone{
							{Name: "zone_1", WorkersVSwitchID: ptr.To(newVswID)},
						},
					},
				})
			})

			It("should forbid when WorkersVSwitchID changed and old VSwitch still exists and zone is used by workers", func() {
				actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
				actor.EXPECT().GetVSwitch(ctx, newVswID).Return(&aliclient.VSwitch{
					VSwitchId: newVswID, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)
				actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
					VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)

				shootJSON, err := json.Marshal(&gardencorev1beta1.Shoot{
					TypeMeta: metav1.TypeMeta{APIVersion: "core.gardener.cloud/v1beta1", Kind: "Shoot"},
					Spec: gardencorev1beta1.ShootSpec{
						Provider: gardencorev1beta1.Provider{
							Workers: []gardencorev1beta1.Worker{{Name: "worker1", Zones: []string{"zone_1"}}},
						},
					},
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(c.Create(ctx, &extensionsv1alpha1.Cluster{
					ObjectMeta: metav1.ObjectMeta{Name: namespace},
					Spec:       extensionsv1alpha1.ClusterSpec{Shoot: runtime.RawExtension{Raw: shootJSON}},
				})).To(Succeed())

				errorList := cv.Validate(ctx, infra)
				Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
					"Type":   Equal(field.ErrorTypeForbidden),
					"Field":  Equal("networks.zones[0].workersVSwitchID"),
					"Detail": ContainSubstring(vswID0),
				}))))
			})

			It("should allow when WorkersVSwitchID changed and old VSwitch still exists but zone is not referenced by workers", func() {
				actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
				actor.EXPECT().GetVSwitch(ctx, newVswID).Return(&aliclient.VSwitch{
					VSwitchId: newVswID, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)
				actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
					VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)

				// Cluster with workers in a different zone — zone_1 is unused
				shootJSON, err := json.Marshal(&gardencorev1beta1.Shoot{
					TypeMeta: metav1.TypeMeta{APIVersion: "core.gardener.cloud/v1beta1", Kind: "Shoot"},
					Spec: gardencorev1beta1.ShootSpec{
						Provider: gardencorev1beta1.Provider{
							Workers: []gardencorev1beta1.Worker{{Name: "worker1", Zones: []string{"zone_2"}}},
						},
					},
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(c.Create(ctx, &extensionsv1alpha1.Cluster{
					ObjectMeta: metav1.ObjectMeta{Name: namespace},
					Spec:       extensionsv1alpha1.ClusterSpec{Shoot: runtime.RawExtension{Raw: shootJSON}},
				})).To(Succeed())

				Expect(cv.Validate(ctx, infra)).To(BeEmpty())
			})

			It("should allow when WorkersVSwitchID changed and old VSwitch is gone", func() {
				actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
				actor.EXPECT().GetVSwitch(ctx, newVswID).Return(&aliclient.VSwitch{
					VSwitchId: newVswID, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)
				actor.EXPECT().GetVSwitch(ctx, vswID0).Return(nil, nil)

				Expect(cv.Validate(ctx, infra)).To(BeEmpty())
			})

			It("should allow when WorkersVSwitchID is unchanged", func() {
				infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
					Networks: apisalicloud.Networks{
						VPC: apisalicloud.VPC{ID: ptr.To(vpcID)},
						Zones: []apisalicloud.Zone{
							{Name: "zone_1", WorkersVSwitchID: ptr.To(vswID0)},
						},
					},
				})
				actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
				actor.EXPECT().GetVSwitch(ctx, vswID0).Return(&aliclient.VSwitch{
					VSwitchId: vswID0, VpcId: ptr.To(vpcID), ZoneId: "zone_1",
				}, nil)

				Expect(cv.Validate(ctx, infra)).To(BeEmpty())
			})
		})
	})

	Context("UPDATE with new zones (non-BYO)", func() {
		BeforeEach(func() {
			infra.Status.LastOperation = &gardencorev1beta1.LastOperation{Type: gardencorev1beta1.LastOperationTypeReconcile}
			infra.Status.ProviderStatus = &runtime.RawExtension{
				Raw: encodeStatus(&apisalicloudv1alpha1.InfrastructureStatus{
					VPC: apisalicloudv1alpha1.VPCStatus{
						VSwitches: []apisalicloudv1alpha1.VSwitch{
							{Purpose: apisalicloudv1alpha1.PurposeNodes, ID: "vsw-zone1", Zone: "zone_1"},
						},
					},
				}),
			}
			infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
				Networks: apisalicloud.Networks{
					VPC: apisalicloud.VPC{ID: ptr.To(vpcID)},
					Zones: []apisalicloud.Zone{
						{Name: "zone_1", Workers: "192.168.1.0/24"},
						{Name: "zone_2", Workers: "192.168.2.0/24"},
					},
				},
			})
		})

		It("should pass when new zone CIDR does not conflict with foreign vswitches", func() {
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
			actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
			actor.EXPECT().FindVSwitchesByVPC(ctx, vpcID).Return([]*aliclient.VSwitch{
				{VSwitchId: "vsw-zone1", Name: namespace + "-zone1", CidrBlock: "192.168.1.0/24"},
			}, nil)

			Expect(cv.Validate(ctx, infra)).To(BeEmpty())
		})

		It("should forbid when new zone CIDR conflicts with a foreign vswitch", func() {
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
			actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
			actor.EXPECT().FindVSwitchesByVPC(ctx, vpcID).Return([]*aliclient.VSwitch{
				{VSwitchId: "vsw-foreign", Name: "foreign-vsw", CidrBlock: "192.168.2.0/24"},
			}, nil)

			errorList := cv.Validate(ctx, infra)
			Expect(errorList).To(ContainElement(PointTo(MatchFields(IgnoreExtras, Fields{
				"Type":  Equal(field.ErrorTypeInvalid),
				"Field": Equal("networks.zones[1].workers"),
			}))))
		})

		It("should not query VSwitches for a retired zone omitted from status", func() {
			infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
				Networks: apisalicloud.Networks{
					VPC: apisalicloud.VPC{ID: ptr.To(vpcID)},
					Zones: []apisalicloud.Zone{
						{Name: "zone_1", Workers: "192.168.1.0/24"},
						{Name: "zone_retired", Workers: "192.168.2.0/24", Retired: true},
					},
				},
			})
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
			actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)

			Expect(cv.Validate(ctx, infra)).To(BeEmpty())
		})

		DescribeTable("should report the original index of a new active zone alongside a retired zone",
			func(retiredBeforeNew bool, expectedField string) {
				zones := []apisalicloud.Zone{
					{Name: "zone_1", Workers: "192.168.1.0/24"},
					{Name: "zone_retired", Workers: "192.168.2.0/24", Retired: true},
					{Name: "zone_new", Workers: "192.168.2.0/24"},
				}
				if !retiredBeforeNew {
					zones[1], zones[2] = zones[2], zones[1]
				}
				infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
					Networks: apisalicloud.Networks{VPC: apisalicloud.VPC{ID: ptr.To(vpcID)}, Zones: zones},
				})
				actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
				actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
				actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
				actor.EXPECT().FindVSwitchesByVPC(ctx, vpcID).Return([]*aliclient.VSwitch{
					{VSwitchId: "vsw-existing", Name: "foreign-existing", CidrBlock: "192.168.1.0/24"},
					{VSwitchId: "vsw-new", Name: "foreign-new", CidrBlock: "192.168.2.0/24"},
				}, nil)

				errs := cv.Validate(ctx, infra)
				Expect(errs).To(HaveLen(1))
				Expect(errs[0].Type).To(Equal(field.ErrorTypeInvalid))
				Expect(errs[0].Field).To(Equal(expectedField))
			},
			Entry("retired zone before new zone", true, "networks.zones[2].workers"),
			Entry("retired zone after new zone", false, "networks.zones[1].workers"),
		)

		It("should not call FindVSwitchesByVPC when all zones already exist in status", func() {
			infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{
				Networks: apisalicloud.Networks{
					VPC: apisalicloud.VPC{ID: ptr.To(vpcID)},
					Zones: []apisalicloud.Zone{
						{Name: "zone_1", Workers: "192.168.1.0/24"},
					},
				},
			})
			actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{}, nil)
			actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-1"}}, nil)
			actor.EXPECT().GetNatGatewayTags(ctx, gomock.Any()).Return(map[string]aliclient.Tags{"ngw-1": {}}, nil)
			// FindVSwitchesByVPC must NOT be called

			Expect(cv.Validate(ctx, infra)).To(BeEmpty())
		})
	})

	It("skips retired BYO VSwitches and preserves active zone error indices", func() {
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{Networks: apisalicloud.Networks{
			VPC: apisalicloud.VPC{ID: ptr.To(vpcID)},
			Zones: []apisalicloud.Zone{
				{Name: "zone_old", WorkersVSwitchID: ptr.To("vsw-retired"), Retired: true},
				{Name: "zone_active", WorkersVSwitchID: ptr.To("vsw-active")},
			},
		}})
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{VpcId: vpcID}, nil)
		actor.EXPECT().GetVSwitch(ctx, "vsw-active").Return(nil, nil)
		// Retired VSwitch absence must not block reconcile; the active absence still does.
		errs := cv.Validate(ctx, infra)
		Expect(errs).To(HaveLen(1))
		Expect(errs[0].Field).To(Equal("networks.zones[1].workersVSwitchID"))
	})

	It("skips configured EIPs of retired managed zones", func() {
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{Networks: apisalicloud.Networks{
			VPC: apisalicloud.VPC{CIDR: ptr.To("10.0.0.0/16")},
			Zones: []apisalicloud.Zone{
				{Name: "zone_active", NatGateway: &apisalicloud.NatGatewayConfig{EIPAllocationID: ptr.To("eip-active")}},
				{Name: "zone_old", Retired: true, NatGateway: &apisalicloud.NatGatewayConfig{EIPAllocationID: ptr.To("eip-retired")}},
			},
		}})
		actor.EXPECT().ListEnhanhcedNatGatewayAvailableZones(ctx, region).Return([]string{"zone_active"}, nil)
		actor.EXPECT().GetEIP(ctx, "eip-active").Return(&aliclient.EIP{}, nil)
		Expect(cv.Validate(ctx, infra)).To(BeEmpty())
	})

	It("does not validate enhanced NGW zone placement when user NGW first zone is retired", func() {
		infra.Spec.ProviderConfig.Raw = encode(&apisalicloud.InfrastructureConfig{Networks: apisalicloud.Networks{
			VPC:   apisalicloud.VPC{ID: ptr.To(vpcID)},
			Zones: []apisalicloud.Zone{{Name: "zone_old", Retired: true}, {Name: "zone_active"}},
		}})
		actor.EXPECT().GetVpc(ctx, vpcID).Return(&aliclient.VPC{VpcId: vpcID}, nil)
		actor.EXPECT().ListNatGatewaysByVPC(ctx, vpcID).Return([]*aliclient.NatGateway{{NatGatewayId: "ngw-user"}}, nil)
		actor.EXPECT().GetNatGatewayTags(ctx, []string{"ngw-user"}).Return(map[string]aliclient.Tags{"ngw-user": {}}, nil)
		Expect(cv.Validate(ctx, infra)).To(BeEmpty())
	})

})

func encode(obj runtime.Object) []byte {
	data, _ := json.Marshal(obj)
	return data
}

func encodeStatus(s *apisalicloudv1alpha1.InfrastructureStatus) []byte {
	s.TypeMeta = metav1.TypeMeta{
		Kind:       "InfrastructureStatus",
		APIVersion: apisalicloudv1alpha1.SchemeGroupVersion.String(),
	}
	data, _ := json.Marshal(s)
	return data
}
