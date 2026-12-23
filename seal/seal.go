package seal

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"fmt"

	"github.com/bitnami/sealed-secrets/pkg/apis/sealedsecrets/v1alpha1"
	"github.com/bitnami/sealed-secrets/pkg/crypto"
)

func SealValue(pubKey *rsa.PublicKey, namespace, name, value string) (string, error) {
	label := v1alpha1.EncryptionLabel(namespace, name, v1alpha1.StrictScope)

	encrypted, err := crypto.HybridEncrypt(rand.Reader, pubKey, []byte(value), label)
	if err != nil {
		return "", fmt.Errorf("chiffrement de la valeur: %w", err)
	}

	b64 := base64.StdEncoding.EncodeToString(encrypted)

	return b64, nil
}
