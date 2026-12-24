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

_À venir._
