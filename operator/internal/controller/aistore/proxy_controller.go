/*
 * Copyright (c) 2021-2025, NVIDIA CORPORATION. All rights reserved.
 */

package aistore

import (
	"context"
	"errors"
	"fmt"
	"time"

	aisapc "github.com/NVIDIA/aistore/api/apc"
	aismeta "github.com/NVIDIA/aistore/core/meta"
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	"github.com/ais-operator/internal/resources/aistore/cmn"
	"github.com/ais-operator/internal/resources/aistore/proxy"
	"github.com/ais-operator/internal/services"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const (
	proxyStartupInterval = 5 * time.Second
	proxyDNSInterval     = 5 * time.Second
)

func (r *Reconciler) ensureProxyPrereqs(ctx context.Context, ais *aisv1.AIStore) (err error) {
	// 1. Deploy required ConfigMap
	cm, err := proxy.NewProxyCM(ais)
	if err != nil {
		r.recordError(ctx, ais, err, "Failed to generate valid proxy ConfigMap")
		return
	}

	if err = r.k8sClient.ApplyConfigMap(ctx, cm); err != nil {
		r.recordError(ctx, ais, err, "Failed to deploy ConfigMap")
		return
	}

	svc := proxy.NewProxyHeadlessSvc(ais)
	if err = r.k8sClient.ApplyService(ctx, svc); err != nil {
		r.recordError(ctx, ais, err, "Failed to deploy SVC")
		return
	}
	return
}

func (r *Reconciler) initProxies(ctx context.Context, ais *aisv1.AIStore) (ctrl.Result, error) {
	var (
		err     error
		exists  bool
		changed bool
		logger  = logf.FromContext(ctx)
	)

	// 1. Create a proxy statefulset with single replica as primary
	ss := proxy.NewProxyStatefulSet(ais, 1)
	if exists, err = r.k8sClient.CreateResourceIfNotExists(ctx, ais, ss); err != nil {
		r.recordError(ctx, ais, err, "Failed to deploy Primary proxy")
		return ctrl.Result{}, err
	} else if !exists {
		return ctrl.Result{RequeueAfter: proxyStartupInterval}, nil
	}

	// Wait for primary to start-up.
	_, err = r.k8sClient.GetRunningPod(ctx, proxy.DefaultPrimaryNSName(ais))
	if err != nil {
		logger.Info("Waiting for primary proxy to come up", "err", err.Error())
		r.recorder.Eventf(ais, ss, corev1.EventTypeNormal, EventReasonWaiting, ActionInitProxies, "Waiting for primary proxy to come up")
		return ctrl.Result{RequeueAfter: proxyStartupInterval}, nil
	}

	// 2. Start all the proxy daemons
	changed, err = r.k8sClient.UpdateStatefulSetReplicas(ctx, proxy.StatefulSetNSName(ais), ais, ais.GetProxySize())
	if err != nil {
		r.recordError(ctx, ais, err, "Failed to deploy StatefulSet")
		return ctrl.Result{}, err
	}
	if changed {
		msg := "Successfully initialized proxy nodes"
		logger.Info(msg)
		r.recorder.Eventf(ais, ss, corev1.EventTypeNormal, EventReasonInitialized, ActionInitProxies, msg)
	}

	// Check whether proxy service has resolvable endpoints.
	return r.checkProxySvcEndpoints(ctx, ais)
}

func (r *Reconciler) checkProxySvcEndpoints(ctx context.Context, ais *aisv1.AIStore) (ctrl.Result, error) {
	svcName := ais.ProxyHeadlessSVCNSName()
	logger := logf.FromContext(ctx).WithValues("service", svcName.Name)
	endpoints, err := r.k8sClient.GetServiceEndpoints(ctx, svcName)
	if err != nil {
		logger.Error(err, "Failed to get service endpoints")
		return ctrl.Result{}, err
	}
	for i := range endpoints.Items {
		slice := &endpoints.Items[i]
		// Found a ready endpoint in an endpoint slice for the proxy SVC
		for _, endpoint := range slice.Endpoints {
			if endpoint.Conditions.Ready != nil && *endpoint.Conditions.Ready {
				return ctrl.Result{}, nil
			}
		}
	}
	logger.Info("No ready endpoints available")
	r.recorder.Eventf(ais, endpoints, corev1.EventTypeNormal, EventReasonWaiting, ActionInitProxies, "Waiting for proxy service to have registered endpoints")
	return ctrl.Result{RequeueAfter: proxyDNSInterval}, nil
}

func (r *Reconciler) cleanupProxy(ctx context.Context, ais *aisv1.AIStore) (anyExisted bool, err error) {
	return cmn.AnyFunc(
		func() (bool, error) {
			return r.k8sClient.DeleteOwnedStatefulSet(ctx, proxy.StatefulSetNSName(ais), ais)
		},
		func() (bool, error) { return r.k8sClient.DeleteOwnedService(ctx, ais.ProxyHeadlessSVCNSName(), ais) },
		func() (bool, error) {
			return r.k8sClient.DeleteOwnedService(ctx, proxy.LoadBalancerSVCNSName(ais), ais)
		},
		func() (bool, error) { return r.k8sClient.DeleteOwnedConfigMap(ctx, proxy.ConfigMapNSName(ais), ais) },
	)
}

func (r *Reconciler) handleProxyState(ctx context.Context, ais *aisv1.AIStore) (result ctrl.Result, err error) {
	proxySSName := proxy.StatefulSetNSName(ais)
	ss, err := r.k8sClient.GetOwnedStatefulSet(ctx, proxySSName, ais)
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return r.initProxies(ctx, ais)
		}
		r.recordError(ctx, ais, err, "Failed to get proxy statefulset")
		return
	}

	logger := logf.FromContext(ctx)
	// Check status -- fields like UpdateRevision and CurrentRevision are unreliable when stale.
	if !isStatusCurrent(ss) {
		logger.V(1).Info("Proxy StatefulSet status is stale, re-queueing")
		return ctrl.Result{RequeueAfter: statefulsetRequeueDelay}, nil
	}

	rolling := isRolloutInProgress(ss)
	settling := replicasSettling(ss)
	rolloutNeeded, _ := shouldUpdatePodTemplate(&proxy.NewProxyStatefulSet(ais, ais.GetProxySize()).Spec.Template, &ss.Spec.Template)
	scalingNeeded := isProxyScalingNeeded(ais, ss)

	logger = logger.WithValues(
		"statefulset", ss.Name,
		"specReplicas", *ss.Spec.Replicas, "statusReplicas", ss.Status.Replicas,
		"readyReplicas", ss.Status.ReadyReplicas, "desiredSize", ais.GetProxySize(),
		"rolling", rolling, "settling", settling,
		"rolloutNeeded", rolloutNeeded, "scalingNeeded", scalingNeeded,
	)

	if strategyUpdated, strategyErr := r.setOnDeleteUpdateStrategy(ctx, ss); strategyErr != nil {
		return result, strategyErr
	} else if strategyUpdated {
		return ctrl.Result{RequeueAfter: statefulsetRequeueDelay}, nil
	}

	// Apply template update (blocked by scaling in progress)
	if rolloutNeeded && !settling {
		if updated, err := r.syncProxyPodSpec(ctx, ais, ss); err != nil {
			return ctrl.Result{}, err
		} else if updated {
			return ctrl.Result{RequeueAfter: proxyStartupInterval}, nil
		}
	}

	if policyUpdated, policyErr := r.syncProxyPVCRetentionPolicy(ctx, ais, ss); policyErr != nil {
		return result, policyErr
	} else if policyUpdated {
		return ctrl.Result{RequeueAfter: statefulsetRequeueDelay}, nil
	}

	// Apply scaling (blocked by rollout in progress)
	if scalingNeeded && !rolling {
		return r.handleProxyScale(ctx, ais, ss)
	}
	// Drive ongoing rollout
	if rolling {
		if err = r.handleProxyRollout(ctx, ais, ss); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: proxyStartupInterval}, nil
	}
	// Drive ongoing scaling
	if settling {
		return ctrl.Result{RequeueAfter: proxyStartupInterval}, nil
	}
	// Wait for readiness
	if !r.isProxyStatefulSetReady(ais, ss) {
		logger.Info("Waiting for proxy statefulset to reach desired replicas")
		return ctrl.Result{RequeueAfter: proxyStartupInterval}, nil
	}
	return
}

func isProxyScalingNeeded(ais *aisv1.AIStore, ss *appsv1.StatefulSet) bool {
	return ais.GetProxySize() != *ss.Spec.Replicas
}

func (r *Reconciler) isProxyStatefulSetReady(ais *aisv1.AIStore, ss *appsv1.StatefulSet) bool {
	return r.isStatefulSetReady(ss, ais.GetProxySize(), ais.GetMinReadyProxies(), ais.IsProxyAutoScaling())
}

// handleProxyScale applies a pending proxy scale-up or scale-down.
func (r *Reconciler) handleProxyScale(ctx context.Context, ais *aisv1.AIStore, ss *appsv1.StatefulSet) (ctrl.Result, error) {
	if *ss.Spec.Replicas < ais.GetProxySize() {
		if _, err := r.k8sClient.UpdateStatefulSetReplicas(ctx, proxy.StatefulSetNSName(ais), ais, ais.GetProxySize()); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: proxyStartupInterval}, nil
	}
	return r.scaleDownProxies(ctx, ais, ss)
}

// scaleDownProxies decommissions the outgoing proxies, moving the primary off them first, and
// shrinks the StatefulSet.
func (r *Reconciler) scaleDownProxies(ctx context.Context, ais *aisv1.AIStore, ss *appsv1.StatefulSet) (ctrl.Result, error) {
	logger := logf.FromContext(ctx)
	specReplicas := *ss.Spec.Replicas
	expectedSize := ais.GetProxySize()
	size, reason, err := r.proxyScaleDownSize(ctx, ais, expectedSize, specReplicas)
	if err != nil {
		return ctrl.Result{}, err
	}
	if size > expectedSize {
		logger.V(1).Info("Keeping proxies above the desired size", "size", size, "desiredSize", expectedSize, "reason", reason)
		r.recorder.Eventf(ais, ss, corev1.EventTypeNormal, EventReasonWaiting, ActionScaleDownProxies,
			"Keeping %d proxies above the desired size of %d; %s", size-expectedSize, expectedSize, reason)
	}
	if size == specReplicas {
		if replicasSettling(ss) {
			return ctrl.Result{RequeueAfter: proxyStartupInterval}, nil
		}
		// Nothing was started, so there is no transition to come back for. Report an empty
		// result to keep the cluster Ready rather than Upgrading.
		return ctrl.Result{}, nil
	}
	if err = r.prepareProxyScaleDown(ctx, ais, ss, size); err != nil {
		return ctrl.Result{}, err
	}
	if _, err = r.k8sClient.UpdateStatefulSetReplicas(ctx, proxy.StatefulSetNSName(ais), ais, size); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: proxyStartupInterval}, nil
}

// proxyScaleDownSize returns the size that a proxy scale-down shrinks the StatefulSet to, and why
// it keeps proxies above expectedSize. While a proxy within the desired size is unavailable,
// autoscaling keeps up to maxUnavailable proxies above it.
func (r *Reconciler) proxyScaleDownSize(ctx context.Context, ais *aisv1.AIStore, expectedSize, specReplicas int32) (size int32, reason string, err error) {
	if !ais.IsProxyAutoScaling() {
		return expectedSize, "", nil
	}
	// The informer cache can show a pod as ready after the pod becomes unready.
	ss, err := r.k8sClient.GetStatefulSetDirect(ctx, proxy.StatefulSetNSName(ais))
	if err != nil {
		return 0, "", err
	}
	pods, err := r.podsByNameDirect(ctx, ais, proxy.SelectorLabels(ais))
	if err != nil {
		return 0, "", err
	}
	podName := func(idx int32) string { return proxy.PodName(ais, idx) }
	ceiling, reason := scaleDownCeiling(ss, pods, podName, expectedSize, specReplicas, ais.GetProxyMaxUnavailable())
	return ceiling, reason, nil
}

func (r *Reconciler) syncProxyPodSpec(ctx context.Context, ais *aisv1.AIStore, ss *appsv1.StatefulSet) (updated bool, err error) {
	logger := logf.FromContext(ctx).WithValues("statefulset", ss.Name)
	desiredTemplate := &proxy.NewProxyStatefulSet(ais, ais.GetProxySize()).Spec.Template

	needsUpdate, reason := shouldUpdatePodTemplate(desiredTemplate, &ss.Spec.Template)
	if !needsUpdate {
		return
	}

	updatedSS := ss.DeepCopy()
	syncPodTemplate(desiredTemplate, &updatedSS.Spec.Template)
	updated = true
	logger.Info("Proxy pod template spec modified", "reason", reason)
	patch := client.MergeFrom(ss)
	err = r.k8sClient.Patch(ctx, updatedSS, patch)
	if err != nil {
		return
	}
	logger.Info("Statefulset successfully updated", "reason", reason)
	return
}

func (r *Reconciler) syncProxyPVCRetentionPolicy(ctx context.Context, ais *aisv1.AIStore, ss *appsv1.StatefulSet) (updated bool, err error) {
	desiredPolicy := ais.Spec.ProxySpec.PVCRetentionPolicy
	if !shouldUpdatePVCRetentionPolicy(desiredPolicy, ss.Spec.PersistentVolumeClaimRetentionPolicy) {
		return false, nil
	}
	logger := logf.FromContext(ctx).WithValues("statefulset", ss.Name)
	updatedSS := ss.DeepCopy()
	updatedSS.Spec.PersistentVolumeClaimRetentionPolicy = desiredPolicy
	patch := client.MergeFrom(ss)
	if err = r.k8sClient.Patch(ctx, updatedSS, patch); err != nil {
		return false, err
	}
	logger.Info("Updated proxy PVC retention policy")
	return true, nil
}

// handleProxyRollout deletes at most one outdated proxy pod per call. It moves the primary role off
// a pod before it deletes that pod.
func (r *Reconciler) handleProxyRollout(ctx context.Context, ais *aisv1.AIStore, ss *appsv1.StatefulSet) error {
	podName := r.findPodNeedingUpdate(ctx, ais, ss)
	if podName == "" {
		return nil
	}
	handedOff, err := r.handOffPrimary(ctx, ais, podName, *ss.Spec.Replicas)
	if err != nil {
		return err
	}
	if handedOff {
		return nil
	}
	if _, err = r.k8sClient.DeletePodIfExists(ctx, types.NamespacedName{Name: podName, Namespace: ais.Namespace}); err != nil {
		return fmt.Errorf("failed to delete pod %s: %w", podName, err)
	}
	logf.FromContext(ctx).Info("Deleted pod for rollout", "pod", podName)
	return nil
}

// handOffPrimary moves the primary role off podName when podName is a ready primary. It reports whether
// it moved the primary role.
func (r *Reconciler) handOffPrimary(ctx context.Context, ais *aisv1.AIStore, podName string, size int32) (bool, error) {
	logger := logf.FromContext(ctx)
	pod, err := r.k8sClient.GetPod(ctx, types.NamespacedName{Name: podName, Namespace: ais.Namespace})
	if err != nil {
		return false, fmt.Errorf("failed to get pod %s: %w", podName, err)
	}
	// If the pod is not ready it's not a valid primary. Either this pod was not primary or AIS will
	// have already elected a new one. No need to reassign the primary role.
	if !isPodReady(pod) {
		logger.V(1).Info("Skipping primary handoff for unready pod", "pod", podName)
		return false, nil
	}
	apiClient, err := r.clientManager.GetClient(ctx, ais)
	if err != nil {
		return false, err
	}
	smap, err := apiClient.GetClusterMap()
	if err != nil {
		return false, err
	}
	if smap.Primary == nil || !hostnameMatchesPod(smap.Primary.ControlNet.Hostname, podName) {
		return false, nil
	}
	for idx := range size {
		if proxy.PodName(ais, idx) != podName && r.isIndexValidNewPrimary(ctx, ais, smap, idx, "") {
			return true, r.setPrimaryTo(ctx, ais, idx)
		}
	}
	logger.Info("No proxy can take over as primary", "pod", podName)
	if size > 1 {
		r.recorder.Eventf(ais, pod, corev1.EventTypeWarning, EventReasonNoPrimaryCandidate, ActionRolloutProxies,
			"No other proxy can take over as primary from %s", podName)
	}
	return false, nil
}

func (r *Reconciler) setPrimaryTo(ctx context.Context, ais *aisv1.AIStore, podIdx int32) error {
	podName := proxy.PodName(ais, podIdx)
	apiClient, err := r.clientManager.GetClient(ctx, ais)
	if err != nil {
		return err
	}
	smap, err := apiClient.GetClusterMap()
	if err != nil {
		return err
	}
	// Primary already set to pod at given pod index
	if smap.Primary != nil && hostnameMatchesPod(smap.Primary.ControlNet.Hostname, podName) {
		return nil
	}

	node, err := findAISNodeByPodName(smap.Pmap, podName)
	if err != nil {
		return err
	}
	logf.FromContext(ctx).Info("Setting primary proxy", "pod", podName)
	return apiClient.SetPrimaryProxy(node.ID(), node.PubNet.URL, true /*force*/)
}

// prepareProxyScaleDown decommissions all the proxy nodes that will be deleted due to scale down.
// If the node being deleted is a primary, a new primary is designated before decommissioning.
func (r *Reconciler) prepareProxyScaleDown(ctx context.Context, ais *aisv1.AIStore, ss *appsv1.StatefulSet, size int32) error {
	logger := logf.FromContext(ctx)
	apiClient, err := r.clientManager.GetClient(ctx, ais)
	if err != nil {
		logger.Error(err, "failed to get API client")
		return err
	}
	smap, err := apiClient.GetClusterMap()
	if err != nil {
		logger.Error(err, "failed to get cluster map")
		return err
	}
	err = r.ensurePrimarySurvivesScaleDown(ctx, ais, ss, smap, size)
	if err != nil {
		return err
	}

	decommissionProxies(ctx, ais, smap, apiClient, *ss.Spec.Replicas, size)
	return nil
}

func findPrimaryPodIdx(ais *aisv1.AIStore, smap *aismeta.Smap, currentSize int32) (int32, bool) {
	if smap.Primary == nil {
		return -1, false
	}
	for idx := range currentSize {
		if hostnameMatchesPod(smap.Primary.ControlNet.Hostname, proxy.PodName(ais, idx)) {
			return idx, true
		}
	}
	return -1, false
}

func (r *Reconciler) ensurePrimarySurvivesScaleDown(ctx context.Context, ais *aisv1.AIStore, ss *appsv1.StatefulSet, smap *aismeta.Smap, desiredSize int32) error {
	primaryPodIdx, found := findPrimaryPodIdx(ais, smap, *ss.Spec.Replicas)
	// Current primary will not be removed by scale down
	if found && primaryPodIdx < desiredSize {
		return nil
	}
	// A primary matching no pod is reassigned too, so scale down never removes an unknown primary
	err := r.setLowestEligiblePodAsPrimary(ctx, ais, ss, smap, desiredSize)
	if err != nil {
		logf.FromContext(ctx).Error(err, "failed to reassign primary for scaledown")
	}
	return err
}

// isIndexValidNewPrimary reports whether a proxy at the given index is valid for primary assignment
// It must be a ready pod, active in the AIStore cluster map, and on revision when revision is not empty
func (r *Reconciler) isIndexValidNewPrimary(ctx context.Context, ais *aisv1.AIStore, smap *aismeta.Smap, idx int32, revision string) bool {
	logger := logf.FromContext(ctx)
	podName := proxy.PodName(ais, idx)
	node, err := findAISNodeByPodName(smap.Pmap, podName)
	if err != nil {
		logger.Error(err, "failed to find AIS node for pod", "podName", podName)
		return false
	}
	if smap.InMaintOrDecomm(node.ID()) {
		return false
	}
	return r.isPodValidNewPrimary(ctx, types.NamespacedName{Name: podName, Namespace: ais.Namespace}, revision)
}

// isPodValidNewPrimary reports whether a pod is ready and on revision when revision is not empty.
func (r *Reconciler) isPodValidNewPrimary(ctx context.Context, name types.NamespacedName, revision string) bool {
	logger := logf.FromContext(ctx)
	pod, err := r.k8sClient.GetPod(ctx, name)
	if err != nil {
		logger.Error(err, "failed to get pod", "podName", name.Name)
		return false
	}
	if !isPodReady(pod) {
		logger.Info("Pod is not ready: invalid as new primary", "podName", name.Name)
		return false
	}
	if revision != "" && !isPodOnRevision(pod, revision) {
		logger.Info("Pod is not on the latest revision: invalid as new primary",
			"podName", name.Name,
			"podRevision", pod.Labels[appsv1.ControllerRevisionHashLabelKey],
			"updateRevision", revision,
		)
		return false
	}
	return true
}

// Scale-down removes the highest pod indices, so the lowest eligible pod is the safest new primary.
func (r *Reconciler) setLowestEligiblePodAsPrimary(ctx context.Context, ais *aisv1.AIStore, ss *appsv1.StatefulSet, smap *aismeta.Smap, desiredSize int32) error {
	logger := logf.FromContext(ctx)
	for idx := range desiredSize {
		if !r.isIndexValidNewPrimary(ctx, ais, smap, idx, ss.Status.UpdateRevision) {
			continue
		}
		err := r.setPrimaryTo(ctx, ais, idx)
		if err != nil {
			logger.Error(err, "failed to set primary, trying next pod", "podIndex", idx)
			continue
		}
		logger.Info("Set new primary before scale down", "podIndex", idx)
		return nil
	}
	return errors.New("no pod found to set as primary")
}

// Decommission nodes from the highest index down (best-effort)
func decommissionProxies(ctx context.Context, ais *aisv1.AIStore, smap *aismeta.Smap, apiClient services.AIStoreClientInterface, currentSize, desiredSize int32) {
	logger := logf.FromContext(ctx)
	for idx := currentSize - 1; idx >= desiredSize; idx-- {
		podName := proxy.PodName(ais, idx)
		node, err := findAISNodeByPodName(smap.Pmap, podName)
		if err != nil {
			logger.Info("Proxy node not found in cluster map", "podName", podName)
			continue
		}
		logger.Info("Decommissioning proxy node", "nodeID", node.ID(), "podName", podName)
		rmAction := &aisapc.ActValRmNode{DaemonID: node.ID()}
		if _, err := apiClient.DecommissionNode(rmAction); err != nil {
			logger.Error(err, "failed to decommission node", "nodeID", node.ID())
		}
	}
}

// createProxyExternalService creates a LoadBalancer service for the proxy statefulset.
// NOTE: As opposed to `target` external services, where we have a separate LoadBalancer service per pod,
// `proxies` have a single LoadBalancer service across all the proxy pods.
func (r *Reconciler) createProxyExternalService(ctx context.Context, ais *aisv1.AIStore) error {
	return r.k8sClient.ApplyService(ctx, proxy.NewProxyLoadBalancerSVC(ais))
}

// proxyExternalSvcReady reports whether the proxy LoadBalancer service has ingress allocated.
func (r *Reconciler) proxyExternalSvcReady(ctx context.Context, ais *aisv1.AIStore) (ready bool, err error) {
	svc, err := r.k8sClient.GetService(ctx, proxy.LoadBalancerSVCNSName(ais))
	if err != nil {
		return false, err
	}
	ready = cmn.LoadBalancerIngressReady(svc.Status.LoadBalancer.Ingress)
	logf.FromContext(ctx).Info("Proxy LoadBalancer readiness", "service", svc.Name, "ready", ready)
	return ready, nil
}
