package seal

import (
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
)

func FetchCert(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("envoie la requête: %w", err)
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

func OpenPem(bytes []byte) error {
	block, _ := pem.Decode(bytes)
	if block == nil {
		return fmt.Errorf("no PEM data found")
	}
	fmt.Println(block.Type)
	fmt.Println(len(block.Bytes))
	return nil
}
