// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package infrastructure

import (
	"context"
	"testing"

	extensionsv1alpha1 "github.com/gardener/gardener/pkg/apis/extensions/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const terraformerFinalizer = "gardener.cloud/terraformer"

func TestCleanupTerraformerResources(t *testing.T) {
	ctx := context.Background()
	infra := &extensionsv1alpha1.Infrastructure{ObjectMeta: metav1.ObjectMeta{Namespace: "shoot--test--alicloud", Name: "infrastructure"}}

	for _, tc := range []struct {
		name       string
		finalizers []string
		deleting   bool
	}{
		{name: "with Terraformer finalizer", finalizers: []string{terraformerFinalizer}},
		{name: "without finalizer"},
		{name: "already marked for deletion", finalizers: []string{terraformerFinalizer}, deleting: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			artifacts := legacyTerraformerArtifacts(infra, tc.finalizers)
			c := newTerraformerCleanupTestClient(t, artifacts...)
			if tc.deleting {
				for _, obj := range artifacts {
					if err := c.Delete(ctx, obj); err != nil {
						t.Fatalf("failed to mark artifact for deletion: %v", err)
					}
				}
			}

			a := &actuator{client: c}
			if err := a.cleanupTerraformerResources(ctx, infra); err != nil {
				t.Fatalf("cleanup failed: %v", err)
			}
			for _, obj := range artifacts {
				if err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj); !apierrors.IsNotFound(err) {
					t.Fatalf("expected artifact %s to be deleted, got %v", client.ObjectKeyFromObject(obj), err)
				}
			}
			if err := a.cleanupTerraformerResources(ctx, infra); err != nil {
				t.Fatalf("repeated cleanup must be idempotent: %v", err)
			}
		})
	}

	t.Run("preserves unrelated finalizers", func(t *testing.T) {
		const otherFinalizer = "example.com/other-controller"
		artifacts := legacyTerraformerArtifacts(infra, []string{terraformerFinalizer, otherFinalizer})
		c := newTerraformerCleanupTestClient(t, artifacts...)
		a := &actuator{client: c}

		if err := a.cleanupTerraformerResources(ctx, infra); err != nil {
			t.Fatalf("cleanup failed: %v", err)
		}
		for _, obj := range artifacts {
			if err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
				t.Fatalf("artifact protected by unrelated finalizer should remain: %v", err)
			}
			if len(obj.GetFinalizers()) != 1 || obj.GetFinalizers()[0] != otherFinalizer {
				t.Fatalf("unexpected finalizers for %s: %v", client.ObjectKeyFromObject(obj), obj.GetFinalizers())
			}
			if obj.GetDeletionTimestamp().IsZero() {
				t.Fatalf("artifact %s should be marked for deletion", client.ObjectKeyFromObject(obj))
			}
		}
	})

	t.Run("does not touch unrelated resources", func(t *testing.T) {
		unrelated := []client.Object{
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: infra.Namespace, Name: "other.infra.tf-state", Finalizers: []string{terraformerFinalizer}}},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: infra.Namespace, Name: "infrastructure.other.tf-vars", Finalizers: []string{terraformerFinalizer}}},
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "other-namespace", Name: "infrastructure.infra.tf-config", Finalizers: []string{terraformerFinalizer}}},
		}
		c := newTerraformerCleanupTestClient(t, unrelated...)
		a := &actuator{client: c}

		if err := a.cleanupTerraformerResources(ctx, infra); err != nil {
			t.Fatalf("cleanup failed: %v", err)
		}
		for _, obj := range unrelated {
			if err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
				t.Fatalf("unrelated resource was modified or deleted: %v", err)
			}
			if len(obj.GetFinalizers()) != 1 || obj.GetFinalizers()[0] != terraformerFinalizer {
				t.Fatalf("unexpected finalizers for unrelated resource %s: %v", client.ObjectKeyFromObject(obj), obj.GetFinalizers())
			}
		}
	})
}

func legacyTerraformerArtifacts(infra *extensionsv1alpha1.Infrastructure, finalizers []string) []client.Object {
	return []client.Object{
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: infra.Namespace, Name: infra.Name + ".infra.tf-state", Finalizers: finalizers}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: infra.Namespace, Name: infra.Name + ".infra.tf-vars", Finalizers: finalizers}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: infra.Namespace, Name: infra.Name + ".infra.tf-config", Finalizers: finalizers}},
	}
}

func newTerraformerCleanupTestClient(t *testing.T, objects ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add core API to scheme: %v", err)
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}
