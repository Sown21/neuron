package seal

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"fmt"

	"github.com/bitnami/sealed-secrets/pkg/apis/sealedsecrets/v1alpha1"
	"github.com/bitnami/sealed-secrets/pkg/crypto"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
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

func BuildSealedSecret(namespace, name, key, sealedValue string) *v1alpha1.SealedSecret {
	meta := metav1.ObjectMeta {
		Name: 		name,
		Namespace: 	namespace,
	}

        return &v1alpha1.SealedSecret{
                TypeMeta: metav1.TypeMeta{
                        APIVersion: "bitnami.com/v1alpha1",
                        Kind:       "SealedSecret",
                },
                ObjectMeta: meta,
                Spec: v1alpha1.SealedSecretSpec{
                        EncryptedData: map[string]string{
                                key: sealedValue,
                        },
                        Template: v1alpha1.SecretTemplateSpec{
                                ObjectMeta: meta,
                        },
                },
        }
}

func ToYAML(sealedSecret *v1alpha1.SealedSecret) (string, error) {
	out, err := yaml.Marshal(sealedSecret)
	if err != nil {
		return "", fmt.Errorf("conversion en YAML: %w", err)
	}

	return string(out), nil
}
