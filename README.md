<img src="static/img/neuron.svg" alt="" width="96">

# Neuron

Interface web de mon homelab k3s, dans un style rétro néon.

## Fonctionnalités

- **Apps** : les Deployments, StatefulSets et DaemonSets du cluster regroupés par namespace, ainsi que les pods gérés par un opérateur ou un Job (bases CloudNativePG, composants Longhorn…), regroupés par propriétaire. Les apps mises en veille par Sablier (label `sablier.enable=true`) apparaissent « en veille » plutôt qu'arrêtées. Au survol d'un pod : son état, ses redémarrages et la cause du dernier arrêt (ex. `OOMKilled`). Sous chaque app : sa consommation CPU et mémoire (metrics-server, toutes les 15 s) et, si ses conteneurs ont une limite mémoire, une barre indiquant la part utilisée par le pod le plus chargé (orange au-delà de 80 %). Un clic sur le nom d'une app ouvre sa fiche : conteneurs (image, ressources demandées et limites, ports, sondes), pods (état, nœud, IP, âge, redémarrages) et avertissements de l'app. Le bouton « logs » d'un pod affiche ses 200 dernières lignes puis la suite en direct, avec le choix du conteneur, une pause et les logs d'avant le dernier redémarrage. Une carte liste les événements `Warning` du cluster de la dernière heure (sauf ceux des pods déjà supprimés), avec un carré par pod (nom et statut au survol), un filtre par état, une recherche et les namespaces système masqués par défaut (`SYSTEM_NAMESPACES` pour changer la liste). Tout est mis à jour en temps réel (informers Kubernetes + Server-Sent Events).
- **CronJobs** : chaque tâche planifiée est une app, avec les pods de son exécution en cours, à l'état ok, « en cours », « échec » (dernière exécution ratée, signalée aussi dans les avertissements) ou « suspendu ». Sa fiche montre le planning et le fuseau, le dernier lancement, le dernier succès et les dernières exécutions avec leur durée.
- **Outils du cluster** : la carte des avertissements signale aussi les problèmes en cours d'Argo CD (application désynchronisée ou en mauvaise santé), de CloudNativePG (instances pas prêtes, base pas saine, dernier backup réussi il y a plus de 26 h), de cert-manager (certificat pas prêt ou qui expire dans moins de 14 jours) et de Longhorn (volume attaché dégradé ou en panne). La fiche d'une base CNPG montre son primaire, ses instances et son dernier backup ; toute fiche montre l'application Argo CD du namespace et les volumes Longhorn des pods. Un outil absent ou illisible est simplement ignoré.
- **Nœuds** : une carte par machine (état, rôles, cordon, pressions mémoire/disque/PID, kubelet, OS, noyau, IP, âge) avec deux mesures distinctes pour le CPU et la mémoire : ce que la machine **utilise** vraiment, sur sa capacité totale, et ce que les pods ont **réservé** (requests), sur l'allouable, qui décide si un nouveau pod peut encore y être placé. Plus le nombre de pods sur son maximum, et les réservations mémoire à revoir : les pods qui réservent bien plus qu'ils n'utilisent (avec la mémoire récupérable sur le nœud) et ceux qui utilisent plus qu'ils ne réservent. Mise à jour en temps réel.
- **Actions** : on coche une ou plusieurs apps, puis **redémarrer** (rollout restart) ou **scale** (nombre de pods choisi dans la fenêtre de confirmation, de 0 à 20). Le redémarrage marche sur les Deployments, StatefulSets et DaemonSets, le scale sur les Deployments et StatefulSets. Les pods gérés par un opérateur ou un Job sont en lecture seule. Chaque action passe par une confirmation ; arrêter une app ou toucher à une app système demande en plus de taper un mot.
- **Sceller un secret** : on saisit un namespace, un nom et des paires clé/valeur. Neuron chiffre les valeurs avec le certificat public du contrôleur Sealed Secrets, puis affiche le `SealedSecret` en YAML, prêt à copier dans le dépôt GitOps.

## Sécurité

- Neuron n'utilise que le **certificat public** de Sealed Secrets : il ne peut déchiffrer aucun secret.
- Côté API Kubernetes, son ServiceAccount n'a que `list` et `watch` sur les `deployments`, `statefulsets`, `daemonsets`, `pods`, `events` et `nodes`, `get` et `list` sur les métriques des pods et des nœuds (`metrics.k8s.io`), `get` sur `pods/log`, `list` et `watch` sur `cronjobs` et `jobs`, `list` et `watch` sur `applications.argoproj.io`, `clusters.postgresql.cnpg.io`, `certificates.cert-manager.io` et `volumes.longhorn.io`, plus `patch` sur les `deployments`, `statefulsets` et `daemonsets` (restart) et sur `deployments/scale` et `statefulsets/scale` (scale). Il ne lit pas les secrets et ne peut rien créer ni supprimer. Une `ValidatingAdmissionPolicy` limite en plus son `patch` sur ces trois types à la seule annotation de redémarrage : il ne peut changer ni l'image, ni les conteneurs, ni les labels, ni les propriétaires ou finalizers. Une seconde policy limite le scale entre 0 et 20 pods, comme l'interface.
- Les actions (`POST`) sont protégées contre les requêtes venant d'un autre site (`http.CrossOriginProtection`).
- L'interface est protégée par une authentification en amont (forwardAuth Authelia sur la route Traefik). Seuls les fichiers `/static/` sont publics.
- Les valeurs saisies ne sont ni stockées ni écrites dans les logs.
- Les logs des pods sont seulement relayés au navigateur : neuron ne les stocke pas et ne les écrit pas dans ses propres journaux. Le droit `pods/log` vaut pour tout le cluster, d'où l'importance de l'authentification en amont.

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

Neuron se connecte à l'API Kubernetes avec son ServiceAccount quand il tourne dans un pod, sinon avec `KUBECONFIG` ou `~/.kube/config`. Sans `CERT_URL`, ou si le cache des Deployments n'est pas prêt en 30 secondes, neuron refuse de démarrer. Il écoute sur le port `8080`.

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

- **Deployment** : image `ghcr.io/sown21/neuron:<version>`, `CERT_URL` en variable d'environnement, ServiceAccount `neuron`, `runAsNonRoot`, `readOnlyRootFilesystem`, `capabilities: drop: [ALL]`.
- **ValidatingAdmissionPolicy** `neuron-restart-only` : refuse toute modification d'un Deployment, StatefulSet ou DaemonSet par le ServiceAccount `neuron` autre que l'annotation `kubectl.kubernetes.io/restartedAt`.
- **ValidatingAdmissionPolicy** `neuron-scale-limit` : refuse un scale par le ServiceAccount `neuron` en dehors de 0 à 20 pods (sous-ressources `deployments/scale` et `statefulsets/scale`).
- **RBAC** : un ClusterRole limité à `list` et `watch` sur `apps/deployments`, `apps/statefulsets`, `apps/daemonsets`, `pods` et `events`, et `patch` sur ces trois types et sur `deployments/scale` et `statefulsets/scale`, lié au ServiceAccount `neuron`. Il doit être déployé avant la version de neuron qui l'utilise, sinon le cache ne se synchronise pas et neuron refuse de démarrer.
- **Service** : port 80 vers le port 8080 du pod.
- **HTTPRoute** : exposition sur le LAN via le gateway Traefik, avec le Middleware forwardAuth d'Authelia.
- **NetworkPolicies** : tout bloqué sauf le DNS, l'entrée depuis Traefik, la sortie vers le contrôleur Sealed Secrets sur le port 8080 et vers l'API Kubernetes.

### Publier une version

```bash
git tag v1.2.3
git push origin v1.2.3
```

Le workflow `release.yml` construit l'image, la pousse sur `ghcr.io/sown21/neuron:1.2.3`, puis met à jour la version dans le manifest du dépôt GitOps. Argo CD déploie ensuite la nouvelle version.
