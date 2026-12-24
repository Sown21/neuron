<img src="static/img/neuron.svg" alt="" width="96">

# Neuron

Interface web de mon homelab k3s, dans un style rétro néon.

## Fonctionnalités

- **Sceller un secret** : on saisit un namespace, un nom et des paires clé/valeur. Neuron chiffre les valeurs avec le certificat public du contrôleur Sealed Secrets, puis affiche le `SealedSecret` en YAML, prêt à copier dans le dépôt GitOps.

## Sécurité

- Neuron n'utilise que le **certificat public** de Sealed Secrets : il ne peut déchiffrer aucun secret.
- Il n'a aucun droit sur l'API Kubernetes et ne lit pas les secrets du cluster.
- Les valeurs saisies ne sont ni stockées ni écrites dans les logs.

## Stack

Go (`net/http`, `html/template`), bibliothèque Go de Sealed Secrets, Pico.css.

## Installation

### Prérequis

- Un cluster Kubernetes avec le contrôleur [Sealed Secrets](https://github.com/bitnami-labs/sealed-secrets).
- Neuron doit pouvoir joindre le contrôleur sur son port HTTP (8080 par défaut), qui sert le certificat public sur `/v1/cert.pem`.

### Configuration

| Variable | Obligatoire | Exemple |
|---|---|---|
| `CERT_URL` | oui | `http://sealed-secrets.kube-system.svc:8080/v1/cert.pem` |

Sans `CERT_URL`, neuron refuse de démarrer. Il écoute sur le port `8080`.

### En local

```bash
kubectl -n kube-system port-forward svc/sealed-secrets 8081:8080
CERT_URL=http://localhost:8081/v1/cert.pem go run .
```

Puis ouvrir http://localhost:8080/seal. Les templates et les fichiers statiques sont embarqués dans le binaire : relancer après chaque modification.

### Avec Docker

```bash
docker build -t neuron:dev .
docker run --rm --network host --read-only --cap-drop ALL \
  -e CERT_URL=http://localhost:8081/v1/cert.pem neuron:dev
```

L'image finale est `distroless/static-debian13:nonroot` : aucun shell, utilisateur non-root (UID 65532), système de fichiers en lecture seule possible.

### Dans Kubernetes

Les manifests vivent dans le dépôt GitOps du cluster (`services/neuron/`), déployés par Argo CD :

- **Deployment** : image `ghcr.io/sown21/neuron:<version>`, `CERT_URL` en variable d'environnement, `runAsNonRoot`, `readOnlyRootFilesystem`, `capabilities: drop: [ALL]`, `automountServiceAccountToken: false`.
- **Service** : port 80 vers le port 8080 du pod.
- **HTTPRoute** : exposition sur le LAN via le gateway Traefik.
- **NetworkPolicies** : tout bloqué sauf le DNS, l'entrée depuis Traefik et la sortie vers le contrôleur Sealed Secrets sur le port 8080.

### Publier une version

```bash
git tag v1.2.3
git push origin v1.2.3
```

Le workflow `release.yml` construit l'image, la pousse sur `ghcr.io/sown21/neuron:1.2.3`, puis met à jour la version dans le manifest du dépôt GitOps. Argo CD déploie ensuite la nouvelle version.
