// Copyright 2022 Clastix Labs
// SPDX-License-Identifier: Apache-2.0

package resources

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	kamajiv1alpha1 "github.com/clastix/kamaji/api/v1alpha1"
	"github.com/clastix/kamaji/internal/crypto"
)

// loadPKICertificateAndKey reads tls.crt and tls.key from the Secret referenced by cert.
func loadPKICertificateAndKey(ctx context.Context, c client.Client, namespace string, cert *kamajiv1alpha1.PKICertificate) (certificate []byte, privateKey []byte, err error) {
	secret, err := getPKISecret(ctx, c, namespace, cert)
	if err != nil {
		return nil, nil, err
	}

	certificate, ok := secret.Data[corev1.TLSCertKey]
	if !ok {
		return nil, nil, fmt.Errorf("certificate key %s not found in secret %s/%s", corev1.TLSCertKey, namespace, cert.SecretRef.Name)
	}

	privateKey, ok = secret.Data[corev1.TLSPrivateKeyKey]
	if !ok {
		return nil, nil, fmt.Errorf("private key %s not found in secret %s/%s", corev1.TLSPrivateKeyKey, namespace, cert.SecretRef.Name)
	}

	return certificate, privateKey, nil
}

// loadPKIServiceAccountKey reads tls.key from the Secret and derives the RSA public key.
func loadPKIServiceAccountKey(ctx context.Context, c client.Client, namespace string, cert *kamajiv1alpha1.PKICertificate) (publicKey []byte, privateKey []byte, err error) {
	secret, err := getPKISecret(ctx, c, namespace, cert)
	if err != nil {
		return nil, nil, err
	}

	privateKey, ok := secret.Data[corev1.TLSPrivateKeyKey]
	if !ok {
		return nil, nil, fmt.Errorf("private key %s not found in secret %s/%s", corev1.TLSPrivateKeyKey, namespace, cert.SecretRef.Name)
	}

	publicKey, err = crypto.PublicKeyPEMFromPrivateKeyPEM(privateKey)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot derive public key from secret %s/%s: %w", namespace, cert.SecretRef.Name, err)
	}

	return publicKey, privateKey, nil
}

func getPKISecret(ctx context.Context, c client.Client, namespace string, cert *kamajiv1alpha1.PKICertificate) (*corev1.Secret, error) {
	secretKey := types.NamespacedName{
		Name:      cert.SecretRef.Name,
		Namespace: namespace,
	}

	secret := &corev1.Secret{}
	if err := c.Get(ctx, secretKey, secret); err != nil {
		return nil, fmt.Errorf("failed to get secret %s: %w", secretKey, err)
	}

	return secret, nil
}
