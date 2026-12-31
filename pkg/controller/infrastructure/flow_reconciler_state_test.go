// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package infrastructure

import (
	"strings"
	"testing"

	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestGetFlowStateFromInfraStatus(t *testing.T) {
	reconciler := &FlowReconciler{}

	t.Run("accepts an empty state for a new Infrastructure", func(t *testing.T) {
		state, err := reconciler.getFlowStateFromInfraStatus(&extensionsv1alpha1.Infrastructure{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if state != nil {
			t.Fatalf("expected nil state, got %#v", state)
		}
	})

	t.Run("accepts Flow state", func(t *testing.T) {
		infra := &extensionsv1alpha1.Infrastructure{}
		infra.Status.State = &runtime.RawExtension{Raw: []byte(`{"apiVersion":"alicloud.provider.extensions.gardener.cloud/v1alpha1","kind":"FlowState","data":{"VPC":"vpc-1"}}`)}

		state, err := reconciler.getFlowStateFromInfraStatus(infra)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if state == nil || state.Data["VPC"] != "vpc-1" {
			t.Fatalf("unexpected Flow state: %#v", state)
		}
	})

	t.Run("rejects state without a FlowState kind", func(t *testing.T) {
		infra := &extensionsv1alpha1.Infrastructure{}
		infra.Status.State = &runtime.RawExtension{Raw: []byte(`{"data":"legacy","encoding":"none"}`)}

		_, err := reconciler.getFlowStateFromInfraStatus(infra)
		if err == nil || !strings.Contains(err.Error(), "infrastructure state without a FlowState kind is not supported") {
			t.Fatalf("expected unsupported state error, got %v", err)
		}
	})

	t.Run("rejects malformed state", func(t *testing.T) {
		infra := &extensionsv1alpha1.Infrastructure{}
		infra.Status.State = &runtime.RawExtension{Raw: []byte("{")}

		if _, err := reconciler.getFlowStateFromInfraStatus(infra); err == nil {
			t.Fatal("expected malformed state error")
		}
	})
}
