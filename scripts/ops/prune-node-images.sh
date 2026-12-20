#!/usr/bin/env bash
# Retire du noeud les images de conteneur que plus rien n'utilise.
#
# Pourquoi c'est necessaire : la reconstruction nocturne des environnements
# publie une image par nuit et par environnement, et le noeud garde toutes les
# precedentes. Mesure le 20/12/2026 : le master du DC portait 87 Gio dans
# containerd dont 43 images sans etiquette, et perdait 2,6 Gio par jour - il
# serait arrive a saturation a la mi-janvier. Le worker d'EMSE portait 61 Gio.
# Le nettoyage a rendu 52 Gio et 22 Gio.
#
# Ce que ce script ne fait pas : choisir. `crictl rmi --prune` ne retire que ce
# qu'aucun conteneur ne reference, y compris arrete. Une image encore nommee
# par un manifeste mais non demarree est donc supprimee, et retiree de nouveau
# au prochain lancement - c'est un tirage de plus, pas une panne, et c'est le
# compromis assume : le seul autre choix est de garder indefiniment.
#
# A lancer sur chaque noeud, master comme worker. Les images ne sont pas
# partagees entre eux.
set -euo pipefail

SEUIL_POURCENT="${SEUIL_POURCENT:-0}"
CRICTL="${CRICTL:-k3s crictl}"

libre_avant="$(df -h / | awk 'NR==2 {print $4}')"
utilise="$(df / | awk 'NR==2 {gsub(/%/,"",$5); print $5}')"

# Un seuil, pour qu'un nettoyage planifie ne touche a rien tant que le disque
# est confortable : supprimer des images que rien ne presse de supprimer coute
# un tirage au prochain demarrage, pour rien.
if (( SEUIL_POURCENT > 0 )) && (( utilise < SEUIL_POURCENT )); then
  echo "disque a ${utilise}%, sous le seuil de ${SEUIL_POURCENT}% : rien a faire"
  exit 0
fi

avant="$(${CRICTL} images 2>/dev/null | tail -n +2 | wc -l | tr -d ' ')"
${CRICTL} rmi --prune >/dev/null 2>&1 || true
apres="$(${CRICTL} images 2>/dev/null | tail -n +2 | wc -l | tr -d ' ')"
libre_apres="$(df -h / | awk 'NR==2 {print $4}')"

printf 'images %s -> %s, libre %s -> %s (disque a %s%%)\n' \
  "${avant}" "${apres}" "${libre_avant}" "${libre_apres}" "${utilise}"
