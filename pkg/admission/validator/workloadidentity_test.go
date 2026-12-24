// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package validator_test

import (
	"context"
	"encoding/json"

	securityv1alpha1 "github.com/gardener/gardener/pkg/apis/security/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/gardener/gardener-extension-provider-alicloud/pkg/admission/validator"
	alicloudv1alpha1 "github.com/gardener/gardener-extension-provider-alicloud/pkg/apis/alicloud/v1alpha1"
)

var _ = Describe("WorkloadIdentity validator", func() {
	var wi *securityv1alpha1.WorkloadIdentity

	BeforeEach(func() {
		config, err := json.Marshal(&alicloudv1alpha1.WorkloadIdentityConfig{
			TypeMeta: metav1.TypeMeta{
				APIVersion: alicloudv1alpha1.SchemeGroupVersion.String(),
				Kind:       "WorkloadIdentityConfig",
			},
			OIDCProviderARN: "acs:ram::123456789012:oidc-provider/test",
			RoleARN:         "acs:ram::123456789012:role/testrole",
		})
		Expect(err).NotTo(HaveOccurred())
		wi = &securityv1alpha1.WorkloadIdentity{
			Spec: securityv1alpha1.WorkloadIdentitySpec{
				TargetSystem: securityv1alpha1.TargetSystem{
					ProviderConfig: &runtime.RawExtension{Raw: config},
				},
			},
		}
	})

	It("should accept valid configuration on creation and update", func() {
		v := validator.NewWorkloadIdentityValidator()
		Expect(v.Validate(context.Background(), wi, nil)).To(Succeed())
		Expect(v.Validate(context.Background(), wi, wi.DeepCopy())).To(Succeed())
	})

	It("should return an object type error without a configuration field path", func() {
		err := validator.ValidateWorkloadIdentity(&corev1.Secret{}, nil)
		Expect(err).To(MatchError("expected *securityv1alpha1.WorkloadIdentity, got *v1.Secret"))
	})

	It("should reject an invalid old object type without panicking", func() {
		err := validator.ValidateWorkloadIdentity(wi, &corev1.Secret{})
		Expect(err).To(MatchError("expected *securityv1alpha1.WorkloadIdentity for old object, got *v1.Secret"))
	})

	It("should report missing configuration at the providerConfig path", func() {
		wi.Spec.TargetSystem.ProviderConfig = nil
		err := validator.ValidateWorkloadIdentity(wi, nil)
		Expect(err).To(MatchError(ContainSubstring("spec.targetSystem.providerConfig: Required value")))
	})

	It("should return a contextual error for malformed configuration", func() {
		wi.Spec.TargetSystem.ProviderConfig.Raw = []byte("{")
		err := validator.ValidateWorkloadIdentity(wi, nil)
		Expect(err).To(MatchError(ContainSubstring("cannot decode target system configuration:")))
	})

	It("should return a contextual error for malformed old configuration", func() {
		oldWI := wi.DeepCopy()
		oldWI.Spec.TargetSystem.ProviderConfig.Raw = []byte("{")
		err := validator.ValidateWorkloadIdentity(wi, oldWI)
		Expect(err).To(MatchError(ContainSubstring("cannot decode old target system configuration:")))
	})

	It("should validate the new configuration when the old configuration is missing", func() {
		oldWI := wi.DeepCopy()
		oldWI.Spec.TargetSystem.ProviderConfig = nil
		Expect(validator.ValidateWorkloadIdentity(wi, oldWI)).To(Succeed())
	})

	It("should retain configuration field paths and all ARN errors on creation and update", func() {
		oldWI := wi.DeepCopy()
		wi.Spec.TargetSystem.ProviderConfig.Raw = []byte(`{"apiVersion":"alicloud.provider.extensions.gardener.cloud/v1alpha1","kind":"WorkloadIdentityConfig","oidcProviderARN":"","roleARN":""}`)
		for _, oldObj := range []client.Object{nil, oldWI} {
			err := validator.ValidateWorkloadIdentity(wi, oldObj)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("spec.targetSystem.providerConfig.oidcProviderARN"))
			Expect(err.Error()).To(ContainSubstring("spec.targetSystem.providerConfig.roleARN"))
		}
	})
})
