/*
 * Copyright (c) 2026, NVIDIA CORPORATION. All rights reserved.
 */

// Package webhook contains shared webhook functions
package webhook

import (
	"context"
	"fmt"

	certres "github.com/ais-operator/internal/resources/certificates"
	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// ValidateCertificateSecret checks for a collision at a managed Certificate's target Secret name.
func ValidateCertificateSecret(ctx context.Context, c client.Reader, owner client.Object,
	cert *certmanagerv1.Certificate, secretName string, path *field.Path,
) (*field.Error, error) {
	key := client.ObjectKey{Namespace: owner.GetNamespace(), Name: secretName}
	secret := &corev1.Secret{}
	if err := c.Get(ctx, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, apierrors.NewInternalError(fmt.Errorf("checking TLS Secret %q: %w", key, err))
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(cert), cert); err != nil && !apierrors.IsNotFound(err) {
		return nil, apierrors.NewInternalError(fmt.Errorf("checking Certificate %q: %w", cert.Name, err))
	}
	if !metav1.IsControlledBy(cert, owner) || !certres.SecretMatchesCertificate(secret, cert) {
		return field.Forbidden(path, fmt.Sprintf("TLS Secret %q exists but does not belong to this resource's managed Certificate", key)), nil
	}
	return nil, nil
}

// AuthorizeGet verifies via SubjectAccessReview that the submitting user may get
// the object described by attrs.
func AuthorizeGet(
	ctx context.Context,
	c client.Client,
	path *field.Path,
	attrs *authorizationv1.ResourceAttributes,
) (*field.Error, error) {
	return Authorize(ctx, c, "get", path, attrs)
}

// Authorize verifies via SubjectAccessReview that the submitting user may perform
// verb on the object described by attrs.
func Authorize(
	ctx context.Context,
	c client.Client,
	verb string,
	path *field.Path,
	attrs *authorizationv1.ResourceAttributes,
) (*field.Error, error) {
	req, err := admission.RequestFromContext(ctx)
	if err != nil {
		return nil, apierrors.NewInternalError(
			fmt.Errorf("cannot authorize %s: %w", describeResource(attrs), err),
		)
	}
	userInfo := req.UserInfo
	verbAttrs := attrs.DeepCopy()
	verbAttrs.Verb = verb

	extra := make(map[string]authorizationv1.ExtraValue, len(userInfo.Extra))
	for k, v := range userInfo.Extra {
		extra[k] = authorizationv1.ExtraValue(v)
	}

	sar := &authorizationv1.SubjectAccessReview{
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User:               userInfo.Username,
			UID:                userInfo.UID,
			Groups:             userInfo.Groups,
			Extra:              extra,
			ResourceAttributes: verbAttrs,
		},
	}
	if err := c.Create(ctx, sar); err != nil {
		return nil, apierrors.NewInternalError(
			fmt.Errorf("authorizing %s: %w", describeResource(attrs), err),
		)
	}
	if !sar.Status.Allowed {
		msg := fmt.Sprintf("Denied unauthorized access to %s", describeResource(attrs))
		logf.FromContext(ctx).V(1).Info(msg, "user", userInfo.Username, "groups", userInfo.Groups)
		return field.Forbidden(path, fmt.Sprintf(
			"user %q is not authorized to %s %s",
			userInfo.Username, verb, describeResource(attrs),
		)), nil
	}
	return nil, nil
}

// describeResource names the reviewed object, omitting the namespace for cluster-scoped resources.
func describeResource(attrs *authorizationv1.ResourceAttributes) string {
	resource := attrs.Resource
	if attrs.Subresource != "" {
		resource += "/" + attrs.Subresource
	}
	if attrs.Namespace == "" {
		return fmt.Sprintf("%s resource %q", resource, attrs.Name)
	}
	return fmt.Sprintf("%s resource %q in namespace %q", resource, attrs.Name, attrs.Namespace)
}
