/*
 * Copyright (c) 2021-2026, NVIDIA CORPORATION. All rights reserved.
 */

package target

import (
	aisv1 "github.com/ais-operator/api/aistore/v1beta1"
	"github.com/ais-operator/internal/resources/ownerref"
	"k8s.io/apimachinery/pkg/types"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	policyv1ac "k8s.io/client-go/applyconfigurations/policy/v1"
)

func pdbName(ais *aisv1.AIStore) string {
	return ais.TargetStatefulSetName()
}

func PDBNSName(ais *aisv1.AIStore) types.NamespacedName {
	return types.NamespacedName{
		Name:      pdbName(ais),
		Namespace: ais.Namespace,
	}
}

func NewTargetPDB(ais *aisv1.AIStore) *policyv1ac.PodDisruptionBudgetApplyConfiguration {
	maxUnavailable := ais.GetTargetPDBMaxUnavailable()
	return policyv1ac.PodDisruptionBudget(pdbName(ais), ais.Namespace).
		WithOwnerReferences(ownerref.NewControllerRef(ais)).
		WithLabels(BasicLabels(ais)).
		WithSpec(policyv1ac.PodDisruptionBudgetSpec().
			WithMaxUnavailable(maxUnavailable).
			WithSelector(metav1ac.LabelSelector().WithMatchLabels(SelectorLabels(ais))),
		)
}
