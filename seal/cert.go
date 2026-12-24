package seal

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
)

func FetchCert(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("envoi de la requête: %w", err)
	}

	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("requête vers %s: %d", url, resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("lecture de la réponse: %w", err)
	}

	return body, nil
}

func OpenPem(bytes []byte) ([]byte, error) {
	block, _ := pem.Decode(bytes)
	if block == nil {
		return nil, fmt.Errorf("no PEM data found")
	}

	return block.Bytes, nil
}

func DecodeCertificate(bytes []byte) (*x509.Certificate, error) {
	decoded, err := x509.ParseCertificate(bytes)
	if err != nil {
		return nil, fmt.Errorf("analyse le certificat: %w", err)
	}

	return decoded, nil
}

func ExtractRSAKey(cert *x509.Certificate) (*rsa.PublicKey, error) {
	publicKey := cert.PublicKey
	rsaKey, ok := publicKey.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("la clé n'est pas de type RSA")
	}

	return rsaKey, nil
}
