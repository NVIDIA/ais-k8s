/*
 * Copyright (c) 2021-2026, NVIDIA CORPORATION. All rights reserved.
 */

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	authv1alpha1 "github.com/ais-operator/api/aisauth/v1alpha1"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	certres "github.com/ais-operator/internal/resources/certificates"
	"github.com/ais-operator/internal/resources/ownerref"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmapiv1ac "github.com/cert-manager/cert-manager/pkg/client/applyconfigurations/certmanager/v1"
	appsv1 "k8s.io/api/apps/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	policyv1ac "k8s.io/client-go/applyconfigurations/policy/v1"
	rbacv1ac "k8s.io/client-go/applyconfigurations/rbac/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

// FieldOwner is the field manager used by the operator's Server-Side Apply calls.
const FieldOwner = "ais-operator"

type (
	K8sClient struct {
		client    client.Client
		apiReader client.Reader
		scheme    *runtime.Scheme
	}
)

func NewClient(c client.Client, s *runtime.Scheme) *K8sClient {
	return &K8sClient{
		client:    c,
		apiReader: c,
		scheme:    s,
	}
}

func NewClientFromMgr(mgr manager.Manager) *K8sClient {
	return &K8sClient{
		client:    mgr.GetClient(),
		apiReader: mgr.GetAPIReader(),
		scheme:    mgr.GetScheme(),
	}
}

/////////////////////////////////////////
//             Get resources           //
/////////////////////////////////////////

func (c *K8sClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	return c.client.List(ctx, list, opts...)
}

func (c *K8sClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object) error {
	return c.client.Get(ctx, key, obj)
}

func (c *K8sClient) GetAIStoreCR(ctx context.Context, name types.NamespacedName) (*aisv1.AIStore, error) {
	aistore := &aisv1.AIStore{}
	err := c.client.Get(ctx, name, aistore)
	return aistore, err
}

// GetAuthProfile reads a cluster-scoped AIStoreAuthProfile from the informer cache.
// Namespace-scoped watching still caches cluster-scoped objects via the multi-namespace clusterCache.
func (c *K8sClient) GetAuthProfile(ctx context.Context, name string) (*authv1alpha1.AIStoreAuthProfile, error) {
	return getResource[*authv1alpha1.AIStoreAuthProfile](c.client, ctx, types.NamespacedName{Name: name})
}

// GetReferencedAuthProfile reads the AIStoreAuthProfile the given cluster references.
// It returns a nil profile for a cluster that defines no auth.
func (c *K8sClient) GetReferencedAuthProfile(ctx context.Context,
	ais *aisv1.AIStore,
) (*authv1alpha1.AIStoreAuthProfile, error) {
	if ais.Spec.Auth == nil {
		return nil, nil
	}
	ref := ais.GetAuthProfileRef()
	if ref == nil {
		return nil, errors.New("no profileRef specified")
	}
	profile, err := c.GetAuthProfile(ctx, ref.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to get AIStoreAuthProfile %q: %w", ref.Name, err)
	}
	return profile, nil
}

func (c *K8sClient) ListAIStoreCR(ctx context.Context, namespace string) (*aisv1.AIStoreList, error) {
	list := &aisv1.AIStoreList{}
	err := c.client.List(ctx, list, client.InNamespace(namespace))
	return list, err
}

func (c *K8sClient) ListPods(ctx context.Context, ais *aisv1.AIStore, labels map[string]string) (*corev1.PodList, error) {
	podList := &corev1.PodList{}
	err := c.client.List(ctx, podList, client.InNamespace(ais.Namespace), client.MatchingLabels(labels))
	return podList, err
}

// ListPodsDirect reads the pods from the API server and does not use the informer cache.
func (c *K8sClient) ListPodsDirect(ctx context.Context, ais *aisv1.AIStore, labels map[string]string) (*corev1.PodList, error) {
	podList := &corev1.PodList{}
	err := c.apiReader.List(ctx, podList, client.InNamespace(ais.Namespace), client.MatchingLabels(labels))
	return podList, err
}

func (c *K8sClient) ListReadyPods(ctx context.Context, ais *aisv1.AIStore, labels map[string]string) (*corev1.PodList, error) {
	allPods, err := c.ListPods(ctx, ais, labels)
	if err != nil {
		return nil, err
	}
	readyPods := &corev1.PodList{}
	readyPods.Items = make([]corev1.Pod, 0, len(allPods.Items))
	for i := range allPods.Items {
		conditions := allPods.Items[i].Status.Conditions
		for j := range conditions {
			if conditions[j].Type == corev1.PodReady && conditions[j].Status == corev1.ConditionTrue {
				readyPods.Items = append(readyPods.Items, allPods.Items[i])
				break
			}
		}
	}
	return readyPods, nil
}

func (c *K8sClient) ListJobsInNamespace(ctx context.Context, namespace string) (*batchv1.JobList, error) {
	jobList := &batchv1.JobList{}
	err := c.client.List(ctx, jobList, client.InNamespace(namespace))
	return jobList, err
}

func (c *K8sClient) GetStatefulSet(ctx context.Context, name types.NamespacedName) (*appsv1.StatefulSet, error) {
	return getResource[*appsv1.StatefulSet](c.client, ctx, name)
}

// GetOwnedStatefulSet returns the named StatefulSet. It fails when owner does not control the StatefulSet.
func (c *K8sClient) GetOwnedStatefulSet(ctx context.Context, name types.NamespacedName, owner client.Object) (*appsv1.StatefulSet, error) {
	ss, err := c.GetStatefulSet(ctx, name)
	if err != nil {
		return nil, err
	}
	if !c.isOwnedBy(ss, owner) {
		return nil, fmt.Errorf("%s %w", name, errNotOwned)
	}
	return ss, nil
}

// GetStatefulSetDirect bypasses the informer cache, reading straight from the API server.
// Use only where cache staleness would be unsafe (e.g. confirming an autoscale scale-down).
func (c *K8sClient) GetStatefulSetDirect(ctx context.Context, name types.NamespacedName) (*appsv1.StatefulSet, error) {
	return getResource[*appsv1.StatefulSet](c.apiReader, ctx, name)
}

func (c *K8sClient) GetDeployment(ctx context.Context, name types.NamespacedName) (*appsv1.Deployment, error) {
	return getResource[*appsv1.Deployment](c.client, ctx, name)
}

func (c *K8sClient) GetService(ctx context.Context, name types.NamespacedName) (*corev1.Service, error) {
	return getResource[*corev1.Service](c.client, ctx, name)
}

func (c *K8sClient) GetServiceEndpoints(ctx context.Context, svcName types.NamespacedName) (*discoveryv1.EndpointSliceList, error) {
	sliceList := &discoveryv1.EndpointSliceList{}
	err := c.client.List(ctx, sliceList,
		client.InNamespace(svcName.Namespace),
		client.MatchingLabels{"kubernetes.io/service-name": svcName.Name})
	return sliceList, err
}

func (c *K8sClient) GetConfigMap(ctx context.Context, name types.NamespacedName) (*corev1.ConfigMap, error) {
	return getResource[*corev1.ConfigMap](c.client, ctx, name)
}

func (c *K8sClient) GetSecret(ctx context.Context, name types.NamespacedName) (*corev1.Secret, error) {
	return getResource[*corev1.Secret](c.client, ctx, name)
}

func (c *K8sClient) GetPod(ctx context.Context, name types.NamespacedName) (*corev1.Pod, error) {
	return getResource[*corev1.Pod](c.client, ctx, name)
}

func (c *K8sClient) Status() client.StatusWriter { return c.client.Status() }

// ListNodesMatchingSelector returns a NodeList matching the given node selector
func (c *K8sClient) ListNodesMatchingSelector(ctx context.Context, nodeSelector map[string]string) (*corev1.NodeList, error) {
	nodeList := &corev1.NodeList{}
	listOpts := &client.ListOptions{LabelSelector: labels.SelectorFromSet(nodeSelector)}
	err := c.client.List(ctx, nodeList, listOpts)
	return nodeList, err
}

// ListNodesMatchingAISSelectors returns the union of node names matching
// the proxy or target NodeSelector specs. A nil/empty selector matches all nodes.
func (c *K8sClient) ListNodesMatchingAISSelectors(ctx context.Context, ais *aisv1.AIStore) ([]string, error) {
	nodeNames := sets.New[string]()
	for _, selector := range []map[string]string{
		ais.Spec.TargetSpec.NodeSelector,
		ais.Spec.ProxySpec.NodeSelector,
	} {
		nodes, err := c.ListNodesMatchingSelector(ctx, selector)
		if err != nil {
			return nil, err
		}
		for i := range nodes.Items {
			nodeNames.Insert(nodes.Items[i].Name)
		}
	}
	return nodeNames.UnsortedList(), nil
}

// NodePrimaryIP returns the node's InternalIP, falling back to ExternalIP.
// Returns "" when neither is set.
func NodePrimaryIP(node *corev1.Node) string {
	for _, t := range []corev1.NodeAddressType{corev1.NodeInternalIP, corev1.NodeExternalIP} {
		for _, addr := range node.Status.Addresses {
			if addr.Type == t && addr.Address != "" {
				return addr.Address
			}
		}
	}
	return ""
}

//////////////////////////////////////
//      Create/Update resources     //
//////////////////////////////////////

func (c *K8sClient) ApplyConfigMap(ctx context.Context, cm *corev1ac.ConfigMapApplyConfiguration) error {
	return c.applyOwned(ctx, &corev1.ConfigMap{}, cm, cm.ObjectMetaApplyConfiguration)
}

func (c *K8sClient) ApplyService(ctx context.Context, svc *corev1ac.ServiceApplyConfiguration) error {
	return c.applyOwned(ctx, &corev1.Service{}, svc, svc.ObjectMetaApplyConfiguration)
}

func (c *K8sClient) ApplyServiceAccount(ctx context.Context, sa *corev1ac.ServiceAccountApplyConfiguration) error {
	return c.applyOwned(ctx, &corev1.ServiceAccount{}, sa, sa.ObjectMetaApplyConfiguration)
}

func (c *K8sClient) ApplyOrAdoptPVC(ctx context.Context, pvc *corev1ac.PersistentVolumeClaimApplyConfiguration) error {
	existing := &corev1.PersistentVolumeClaim{}
	err := c.applyOwned(ctx, existing, pvc, pvc.ObjectMetaApplyConfiguration)
	if errors.Is(err, errNotOwned) && metav1.GetControllerOfNoCopy(existing) == nil {
		return c.applyAtVersion(ctx, pvc, pvc.ObjectMetaApplyConfiguration, existing.GetResourceVersion())
	}
	return err
}

func (c *K8sClient) ApplyRole(ctx context.Context, role *rbacv1ac.RoleApplyConfiguration) error {
	return c.applyOwned(ctx, &rbacv1.Role{}, role, role.ObjectMetaApplyConfiguration)
}

func (c *K8sClient) ApplyRoleBinding(ctx context.Context, rb *rbacv1ac.RoleBindingApplyConfiguration) error {
	return c.applyOwned(ctx, &rbacv1.RoleBinding{}, rb, rb.ObjectMetaApplyConfiguration)
}

func (c *K8sClient) ApplyDeployment(ctx context.Context, deployment *appsv1ac.DeploymentApplyConfiguration) error {
	return c.applyOwned(ctx, &appsv1.Deployment{}, deployment, deployment.ObjectMetaApplyConfiguration)
}

func (c *K8sClient) ApplyPDB(ctx context.Context, pdb *policyv1ac.PodDisruptionBudgetApplyConfiguration) error {
	return c.applyOwned(ctx, &policyv1.PodDisruptionBudget{}, pdb, pdb.ObjectMetaApplyConfiguration)
}

func (c *K8sClient) ApplyCertificate(ctx context.Context, cert *cmapiv1ac.CertificateApplyConfiguration) error {
	existing := &certmanagerv1.Certificate{}
	key := types.NamespacedName{Name: *cert.Name, Namespace: *cert.Namespace}
	rv, err := c.ownedResourceVersion(ctx, key, existing, declaredController(cert.OwnerReferences))
	if err != nil {
		return err
	}
	secretKey := types.NamespacedName{Name: *cert.Spec.SecretName, Namespace: key.Namespace}
	secret := &corev1.Secret{}
	err = c.client.Get(ctx, secretKey, secret)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil && !certres.SecretMatchesCertificate(secret, existing) {
		return fmt.Errorf("TLS Secret %s %w", secretKey, errNotOwned)
	}
	return c.applyAtVersion(ctx, cert, cert.ObjectMetaApplyConfiguration, rv)
}

// ApplyAuthProfile performs a Server-Side Apply of profile under the operator's field manager.
// It fails for an existing profile that does not match the ownership labels defined in the provided profile.
func (c *K8sClient) ApplyAuthProfile(ctx context.Context, profile *authv1alpha1.AIStoreAuthProfile) error {
	recorded, _ := ownerref.GetLabeledOwner(profile)
	owner := &metav1.PartialObjectMetadata{
		Kind:      recorded.Kind,
		Namespace: recorded.Namespace, Name: recorded.Name,
	}
	rv, err := c.ownedResourceVersion(ctx, client.ObjectKeyFromObject(profile), &authv1alpha1.AIStoreAuthProfile{}, owner)
	if err != nil {
		return err
	}
	profile.ResourceVersion = rv
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(profile)
	if err != nil {
		return fmt.Errorf("convert AIStoreAuthProfile %q to unstructured: %w", profile.Name, err)
	}
	ac := client.ApplyConfigurationFromUnstructured(&unstructured.Unstructured{Object: content})
	// Ownership is checked above. Kubernetes does not resolve an OwnerReference
	// from the cluster-scoped profile to its namespaced AIStoreAuth, so applyOwned cannot check it.
	return c.client.Apply(ctx, ac, client.FieldOwner(FieldOwner), client.ForceOwnership)
}

// DeleteAuthProfile deletes the named AIStoreAuthProfile if owner owns it.
func (c *K8sClient) DeleteAuthProfile(ctx context.Context, name string, owner client.Object) error {
	_, err := c.deleteOwned(ctx, types.NamespacedName{Name: name}, &authv1alpha1.AIStoreAuthProfile{}, owner)
	return err
}

// DeleteOwnedService deletes the named Service if owner owns it.
func (c *K8sClient) DeleteOwnedService(ctx context.Context, name types.NamespacedName, owner client.Object) (bool, error) {
	return c.deleteOwned(ctx, name, &corev1.Service{}, owner)
}

// DeleteOwnedConfigMap deletes the named ConfigMap if owner controls it.
func (c *K8sClient) DeleteOwnedConfigMap(ctx context.Context, name types.NamespacedName, owner client.Object) (bool, error) {
	return c.deleteOwned(ctx, name, &corev1.ConfigMap{}, owner)
}

// DeleteOwnedStatefulSet deletes the named StatefulSet if owner controls it.
func (c *K8sClient) DeleteOwnedStatefulSet(ctx context.Context, name types.NamespacedName, owner client.Object) (bool, error) {
	return c.deleteOwned(ctx, name, &appsv1.StatefulSet{}, owner)
}

// DeleteOwnedDeployment deletes the named Deployment if owner controls it.
func (c *K8sClient) DeleteOwnedDeployment(ctx context.Context, name types.NamespacedName, owner client.Object) (bool, error) {
	return c.deleteOwned(ctx, name, &appsv1.Deployment{}, owner)
}

// DeleteOwnedPDB deletes the named PodDisruptionBudget if owner controls it.
func (c *K8sClient) DeleteOwnedPDB(ctx context.Context, name types.NamespacedName, owner client.Object) (bool, error) {
	return c.deleteOwned(ctx, name, &policyv1.PodDisruptionBudget{}, owner)
}

// DeleteOwnedCertificate deletes cert if owner controls it.
func (c *K8sClient) DeleteOwnedCertificate(ctx context.Context, cert *certmanagerv1.Certificate, owner client.Object) (bool, error) {
	return c.deleteOwned(ctx, client.ObjectKeyFromObject(cert), cert, owner)
}

// DeleteOwnedRoleBinding deletes rb if owner controls it.
func (c *K8sClient) DeleteOwnedRoleBinding(ctx context.Context, rb *rbacv1.RoleBinding, owner client.Object) (bool, error) {
	return c.deleteOwned(ctx, client.ObjectKeyFromObject(rb), rb, owner)
}

// DeleteOwnedRole deletes role if owner controls it.
func (c *K8sClient) DeleteOwnedRole(ctx context.Context, role *rbacv1.Role, owner client.Object) (bool, error) {
	return c.deleteOwned(ctx, client.ObjectKeyFromObject(role), role, owner)
}

// DeleteOwnedServiceAccount deletes sa if owner controls it.
func (c *K8sClient) DeleteOwnedServiceAccount(ctx context.Context, sa *corev1.ServiceAccount, owner client.Object) (bool, error) {
	return c.deleteOwned(ctx, client.ObjectKeyFromObject(sa), sa, owner)
}

func (c *K8sClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	return c.client.Update(ctx, obj, opts...)
}

func (c *K8sClient) UpdateIfExists(ctx context.Context, res client.Object) error {
	err := c.client.Update(ctx, res)
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (c *K8sClient) UpdateStatefulSetReplicas(ctx context.Context, name types.NamespacedName, owner client.Object, size int32) (updated bool, err error) {
	logger := logf.FromContext(ctx).WithValues("statefulset", name.String())
	ss, err := c.GetOwnedStatefulSet(ctx, name, owner)
	if err != nil {
		return
	}
	updated = *ss.Spec.Replicas != size
	if !updated {
		return
	}
	logger = logger.WithValues("before", *ss.Spec.Replicas, "after", size)
	logger.Info("Scaling statefulset")
	patch := client.MergeFromWithOptions(ss.DeepCopy(), client.MergeFromWithOptimisticLock{})
	ss.Spec.Replicas = &size
	err = c.client.Patch(ctx, ss, patch)
	if err != nil {
		logger.Error(err, "Failed to scale statefulset")
		return
	}
	logger.Info("StatefulSet size updated")
	return
}

func (c *K8sClient) IsStatefulSetSize(ctx context.Context, name types.NamespacedName, size int32) (finished bool, err error) {
	logger := logf.FromContext(ctx).WithValues("statefulset", name.String(), "desiredSize", size)
	ss, err := c.GetStatefulSet(ctx, name)
	if err != nil {
		return
	}
	if ss.Status.Replicas != size {
		logger.Info("Statefulset replica count does not match desired size")
		return
	}
	return true, nil
}

func (c *K8sClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	return c.client.Patch(ctx, obj, patch, opts...)
}

// AnnotatePod sets an annotation on the named pod.
func (c *K8sClient) AnnotatePod(ctx context.Context, name types.NamespacedName, key, value string) error {
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]string{key: value}}})
	if err != nil {
		return err
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name.Name, Namespace: name.Namespace}}
	return c.client.Patch(ctx, pod, client.RawPatch(types.MergePatchType, patch))
}

// RemovePodAnnotations removes keys from the annotations of the pod.
func (c *K8sClient) RemovePodAnnotations(ctx context.Context, name types.NamespacedName, keys ...string) error {
	annotations := make(map[string]any, len(keys))
	for _, key := range keys {
		annotations[key] = nil
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": annotations}})
	if err != nil {
		return err
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name.Name, Namespace: name.Namespace}}
	return c.client.Patch(ctx, pod, client.RawPatch(types.MergePatchType, patch))
}

func (c *K8sClient) PatchIfExists(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	err := c.client.Patch(ctx, obj, patch, opts...)
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (c *K8sClient) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	return c.client.Create(ctx, obj, opts...)
}

// CreateServiceAccountToken requests a token for the given ServiceAccount, valid for the given
// duration and bound to the requested audience if one is given. Without an audience the API server
// issues a token for its own audience.
func (c *K8sClient) CreateServiceAccountToken(
	ctx context.Context, sa types.NamespacedName, audience string, expiration time.Duration,
) (*authenticationv1.TokenRequest, error) {
	expirationSeconds := int64(expiration.Seconds())
	var audiences []string
	if audience != "" {
		audiences = []string{audience}
	}
	req := &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{
			Audiences:         audiences,
			ExpirationSeconds: &expirationSeconds,
		},
	}
	target := &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: sa.Name, Namespace: sa.Namespace}}
	if err := c.client.SubResource("token").Create(ctx, target, req); err != nil {
		return nil, err
	}
	return req, nil
}

func (c *K8sClient) CreateResourceIfNotExists(ctx context.Context, owner *aisv1.AIStore, res client.Object) (exists bool, err error) {
	if owner != nil {
		if err = controllerutil.SetControllerReference(owner, res, c.scheme); err != nil {
			return
		}
		res.SetNamespace(owner.Namespace)
	}

	err = c.client.Create(ctx, res)
	exists = err != nil && apierrors.IsAlreadyExists(err)
	if exists {
		err = nil
	}
	return
}

func (c *K8sClient) CreateOrUpdateResource(ctx context.Context, owner *aisv1.AIStore, res client.Object) (changed bool, err error) {
	if owner != nil {
		if err = controllerutil.SetControllerReference(owner, res, c.scheme); err != nil {
			return false, err
		}
		res.SetNamespace(owner.Namespace)
	}

	existingObj := res.DeepCopyObject().(client.Object)
	if err = c.client.Get(ctx, client.ObjectKeyFromObject(res), existingObj); err != nil {
		if !apierrors.IsNotFound(err) {
			return false, err
		}
		// The cached Get can lag behind a recent create; the next reconcile compares the object.
		if err = c.client.Create(ctx, res); err != nil {
			return false, client.IgnoreAlreadyExists(err)
		}
		return true, nil
	}
	if equality.Semantic.DeepDerivative(res, existingObj) {
		return false, nil
	}
	res.SetResourceVersion(existingObj.GetResourceVersion())
	return true, c.client.Update(ctx, res)
}

/////////////////////////////////
//       Delete resources      //
/////////////////////////////////

// DeleteResourceIfExists deletes an existing resource. It doesn't fail if the resource does not exist.
func (c *K8sClient) DeleteResourceIfExists(ctx context.Context, obj client.Object, opts ...client.DeleteOption) (existed bool, err error) {
	err = c.client.Delete(ctx, obj, opts...)
	return allowObjNotFound(obj, err)
}

// DeleteResIfExistsWithGracePeriod deletes an existing resource with a specific grace period. It doesn't fail if the resource does not exist
func (c *K8sClient) DeleteResIfExistsWithGracePeriod(ctx context.Context, obj client.Object, gracePeriod int64) (existed bool, err error) {
	err = c.client.Delete(ctx, obj, client.GracePeriodSeconds(gracePeriod))
	return allowObjNotFound(obj, err)
}

func allowObjNotFound(obj client.Object, err error) (bool, error) {
	if err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return false, nil
		}
		return false, fmt.Errorf("failed to delete %T %q (namespace %q): %w", obj, obj.GetName(), obj.GetNamespace(), err)
	}
	return true, nil
}

// DeleteAllOwnedServices deletes the Services matching labels that owner controls.
func (c *K8sClient) DeleteAllOwnedServices(ctx context.Context, namespace string, labels client.MatchingLabels, owner client.Object) (anyExisted bool, err error) {
	svcs := &corev1.ServiceList{}
	err = c.client.List(ctx, svcs, client.InNamespace(namespace), labels)
	if err != nil {
		if apierrors.IsNotFound(err) {
			err = nil
		}
		return
	}

	for i := range svcs.Items {
		svc := &svcs.Items[i]
		if !c.isOwnedBy(svc, owner) {
			continue
		}
		uid := svc.GetUID()
		var existed bool
		existed, err = c.DeleteResourceIfExists(ctx, svc, client.Preconditions{UID: &uid})
		if err != nil {
			return
		}
		anyExisted = anyExisted || existed
	}
	return
}

func (c *K8sClient) DeletePVCs(ctx context.Context, namespace string, labels client.MatchingLabels, sc *string) (anyExisted bool, err error) {
	listOpts := []client.ListOption{client.InNamespace(namespace)}
	if labels != nil {
		listOpts = append(listOpts, labels)
	}
	pvcs := &corev1.PersistentVolumeClaimList{}
	err = c.client.List(ctx, pvcs, listOpts...)
	if err != nil {
		if apierrors.IsNotFound(err) {
			err = nil
		}
		return
	}
	return c.deleteAllPVCsIfExist(ctx, pvcs, sc)
}

func (c *K8sClient) deleteAllPVCsIfExist(ctx context.Context, pvcs *corev1.PersistentVolumeClaimList, sc *string) (anyExisted bool, err error) {
	for i := range pvcs.Items {
		if sc != nil && pvcs.Items[i].Spec.StorageClassName != nil && *pvcs.Items[i].Spec.StorageClassName != *sc {
			continue
		}
		var existed bool
		existed, err = c.DeleteResourceIfExists(ctx, &pvcs.Items[i])
		if err != nil {
			return
		}
		anyExisted = anyExisted || existed
	}
	return
}

func (c *K8sClient) DeletePodIfExists(ctx context.Context, name types.NamespacedName) (existed bool, err error) {
	return DeleteResourceIfExists[*corev1.Pod](c, ctx, name)
}

func (c *K8sClient) GetPDB(ctx context.Context, name types.NamespacedName) (*policyv1.PodDisruptionBudget, error) {
	return getResource[*policyv1.PodDisruptionBudget](c.client, ctx, name)
}

func (c *K8sClient) GetRunningPod(ctx context.Context, name types.NamespacedName) (pod *corev1.Pod, err error) {
	pod, err = c.GetPod(ctx, name)
	if err != nil {
		return
	}
	if pod.Status.Phase != corev1.PodRunning {
		return pod, fmt.Errorf("pod is not yet running (phase: %s)", pod.Status.Phase)
	}
	return pod, nil
}

// GENERICS

func getResource[T client.Object](c client.Reader, ctx context.Context, name types.NamespacedName) (T, error) { //nolint:revive // This is special case where it is just better to pass client first instead of context.
	var r T
	rv := reflect.New(reflect.TypeOf(r).Elem()).Interface().(T)
	err := c.Get(ctx, name, rv)
	return rv, err
}

func DeleteResourceIfExists[T client.Object](c *K8sClient, ctx context.Context, name types.NamespacedName) (existed bool, err error) { //nolint:revive // This is special case where it is just better to pass client first instead of context.
	var r T
	rv := reflect.New(reflect.TypeOf(r).Elem()).Interface().(T)
	rv.SetName(name.Name)
	rv.SetNamespace(name.Namespace)
	return c.DeleteResourceIfExists(ctx, rv)
}
