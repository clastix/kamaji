// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package handlers

import (
	"context"
	"fmt"

	"gomodules.xyz/jsonpatch/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/crypto"
	"github.com/clastix/kamaji/internal/webhook/utils"
)

// TenantControlPlanePKI validates Secrets referenced by spec.security.pki.
type TenantControlPlanePKI struct {
	Client client.Client
}

func (t TenantControlPlanePKI) ValidatePKI(ctx context.Context, tcp *kamajiv1alpha1.TenantControlPlane) error {
	pki := tcp.Spec.Security.PKI
	if !pki.HasProvidedCertificates() {
		return nil
	}

	if pki.CA != nil {
		if err := t.validateCertificate(ctx, tcp, pki.CA); err != nil {
			return fmt.Errorf("invalid CA certificate: %w", err)
		}
	}

	if pki.APIServer != nil {
		if err := t.validateCertificate(ctx, tcp, pki.APIServer); err != nil {
			return fmt.Errorf("invalid API Server certificate: %w", err)
		}
	}

	if pki.KubeletClient != nil {
		if err := t.validateCertificate(ctx, tcp, pki.KubeletClient); err != nil {
			return fmt.Errorf("invalid Kubelet client certificate: %w", err)
		}
	}

	if pki.FrontProxyCA != nil {
		if err := t.validateCertificate(ctx, tcp, pki.FrontProxyCA); err != nil {
			return fmt.Errorf("invalid Front Proxy CA certificate: %w", err)
		}
	}

	if pki.FrontProxyClient != nil {
		if err := t.validateCertificate(ctx, tcp, pki.FrontProxyClient); err != nil {
			return fmt.Errorf("invalid Front Proxy client certificate: %w", err)
		}
	}

	if pki.ServiceAccount != nil {
		if err := t.validateServiceAccountKey(ctx, tcp, pki.ServiceAccount); err != nil {
			return fmt.Errorf("invalid Service Account key: %w", err)
		}
	}

	return nil
}

func (t TenantControlPlanePKI) validateCertificate(ctx context.Context, tcp *kamajiv1alpha1.TenantControlPlane, certRef *kamajiv1alpha1.PKICertificate) error {
	secret, err := t.getSecret(ctx, tcp, certRef)
	if err != nil {
		return err
	}

	certData, exists := secret.Data[corev1.TLSCertKey]
	if !exists {
		return fmt.Errorf("certificate key %s not found in secret %s/%s", corev1.TLSCertKey, tcp.GetNamespace(), certRef.SecretRef.Name)
	}

	privKeyData, exists := secret.Data[corev1.TLSPrivateKeyKey]
	if !exists {
		return fmt.Errorf("private key %s not found in secret %s/%s", corev1.TLSPrivateKeyKey, tcp.GetNamespace(), certRef.SecretRef.Name)
	}

	isValid, err := crypto.CheckCertificateAndPrivateKeyPairValidity(certData, privKeyData, 0)
	if err != nil {
		return fmt.Errorf("failed to validate certificate-private key pair: %w", err)
	}

	if !isValid {
		return fmt.Errorf("certificate-private key pair is not valid")
	}

	return nil
}

func (t TenantControlPlanePKI) validateServiceAccountKey(ctx context.Context, tcp *kamajiv1alpha1.TenantControlPlane, certRef *kamajiv1alpha1.PKICertificate) error {
	secret, err := t.getSecret(ctx, tcp, certRef)
	if err != nil {
		return err
	}

	privKeyData, exists := secret.Data[corev1.TLSPrivateKeyKey]
	if !exists {
		return fmt.Errorf("private key %s not found in secret %s/%s", corev1.TLSPrivateKeyKey, tcp.GetNamespace(), certRef.SecretRef.Name)
	}

	if _, err := crypto.PublicKeyPEMFromPrivateKeyPEM(privKeyData); err != nil {
		return fmt.Errorf("failed to derive RSA public key from private key: %w", err)
	}

	return nil
}

func (t TenantControlPlanePKI) getSecret(ctx context.Context, tcp *kamajiv1alpha1.TenantControlPlane, certRef *kamajiv1alpha1.PKICertificate) (*corev1.Secret, error) {
	secretKey := types.NamespacedName{
		Name:      certRef.SecretRef.Name,
		Namespace: tcp.GetNamespace(),
	}

	secret := &corev1.Secret{}
	if err := t.Client.Get(ctx, secretKey, secret); err != nil {
		return nil, fmt.Errorf("failed to get secret %s: %w", secretKey, err)
	}

	return secret, nil
}

func (t TenantControlPlanePKI) OnCreate(obj runtime.Object) AdmissionResponse {
	return func(ctx context.Context, _ admission.Request) ([]jsonpatch.JsonPatchOperation, error) {
		tcp := obj.(*kamajiv1alpha1.TenantControlPlane) //nolint:forcetypeassert

		return nil, t.ValidatePKI(ctx, tcp)
	}
}

func (t TenantControlPlanePKI) OnDelete(runtime.Object) AdmissionResponse {
	return utils.NilOp()
}

func (t TenantControlPlanePKI) OnUpdate(newObject runtime.Object, _ runtime.Object) AdmissionResponse {
	return func(ctx context.Context, _ admission.Request) ([]jsonpatch.JsonPatchOperation, error) {
		tcp := newObject.(*kamajiv1alpha1.TenantControlPlane) //nolint:forcetypeassert

		if tcp.GetDeletionTimestamp() != nil {
			return nil, nil
		}

		return nil, t.ValidatePKI(ctx, tcp)
	}
}
