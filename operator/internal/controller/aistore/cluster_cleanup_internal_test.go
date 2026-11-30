/*
 * Copyright (c) 2026, NVIDIA CORPORATION. All rights reserved.
 */

package aistore

import (
	"context"
	"testing"

	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	aisclient "github.com/ais-operator/internal/client"
	"github.com/ais-operator/internal/resources/aistore/cmn"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestCleanupRBAC(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, rbacv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name       string
		ownerUID   types.UID
		controller bool
		missing    bool
		changed    bool
	}{
		{name: "missing", missing: true},
		{name: "unowned"},
		{name: "another AIStore", ownerUID: "other-uid", controller: true},
		{name: "older same-name AIStore", ownerUID: "old-uid", controller: true},
		{name: "non-controller reference", ownerUID: "ais-uid"},
		{name: "owned", ownerUID: "ais-uid", controller: true},
		{name: "ownership changes before deletion", ownerUID: "ais-uid", controller: true, changed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ais := &aisv1.AIStore{ObjectMeta: metav1.ObjectMeta{Name: "ais", Namespace: "test", UID: "ais-uid"}}
			objects := []client.Object{cmn.RoleBinding(ais), cmn.Role(ais), cmn.ServiceAccount(ais)}
			builder := fake.NewClientBuilder().WithScheme(scheme)
			for _, obj := range objects {
				obj.SetUID(types.UID(obj.GetName()))
				obj.SetResourceVersion("1")
				if tt.ownerUID != "" {
					name := ais.Name
					if tt.ownerUID == "other-uid" {
						name = "other"
					}
					obj.SetOwnerReferences([]metav1.OwnerReference{{
						APIVersion: aisv1.GroupVersion.String(), Kind: "AIStore", Name: name,
						UID: tt.ownerUID, Controller: &tt.controller,
					}})
				}
				if !tt.missing {
					builder.WithObjects(obj)
				}
			}
			c := builder.WithInterceptorFuncs(interceptor.Funcs{
				Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
					options := (&client.DeleteOptions{}).ApplyOptions(opts)
					if options.Preconditions == nil || options.Preconditions.UID == nil || options.Preconditions.ResourceVersion == nil {
						t.Fatal("deletion must have UID and resource-version preconditions")
					}
					if *options.Preconditions.UID != obj.GetUID() || *options.Preconditions.ResourceVersion != obj.GetResourceVersion() {
						t.Fatal("deletion preconditions must match the object checked for ownership")
					}
					if tt.changed {
						changed := obj.DeepCopyObject().(client.Object)
						changed.SetOwnerReferences(nil)
						if err := c.Update(ctx, changed); err != nil {
							return err
						}
					}
					return c.Delete(ctx, obj, opts...)
				},
			}).Build()
			r := &Reconciler{k8sClient: aisclient.NewClient(c, scheme)}
			updated, err := r.cleanupRBAC(ctx, ais)
			wantDeleted := tt.ownerUID == ais.UID && tt.controller && !tt.changed
			if tt.changed {
				if !apierrors.IsConflict(err) || updated {
					t.Fatalf("cleanup = (%v, %v), want (false, Conflict)", updated, err)
				}
			} else if err != nil || updated != wantDeleted {
				t.Fatalf("cleanup = (%v, %v), want (%v, nil)", updated, err, wantDeleted)
			}
			for _, obj := range objects {
				err := c.Get(ctx, client.ObjectKeyFromObject(obj), obj)
				if tt.missing || wantDeleted {
					if !apierrors.IsNotFound(err) {
						t.Fatalf("%T %s: expected NotFound, got %v", obj, obj.GetName(), err)
					}
				} else if err != nil {
					t.Fatalf("%T %s should survive: %v", obj, obj.GetName(), err)
				}
			}
		})
	}
}
