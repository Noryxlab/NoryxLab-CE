package handlers

import (
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/classification"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Le pire mode de defaillance de ce refactoring est silencieux.
//
// Un site laisse a comparer a "hds" ne casse rien : il continue de fonctionner
// pour les installations qui ont garde ce niveau, et devient simplement
// AVEUGLE a tous les autres - "c4-secret" ne declenche alors ni le
// co-montage, ni le refus d'export, ni le croisement de nuit. Pas d'erreur,
// pas de journal, juste une regle qui ne s'applique plus.
//
// Aucun test fonctionnel ne l'attraperait, parce qu'il faudrait avoir pense a
// ecrire le cas pour un niveau qu'on vient d'oublier de supporter. Celui-ci
// lit le source, ce qui est inhabituel et assume : la propriete a tenir n'est
// pas un comportement, c'est l'absence d'un litteral.
//
// Les deux exemptions sont nommees plutot que devinees.
func TestAucuneRegleNeCompareEncoreAuLitteralHds(t *testing.T) {
	// L'axe « endpoint » classe a quoi sert un stockage, pas la sensibilite
	// d'une donnee. ADR-061 le laisse volontairement de cote : fusionner les
	// deux axes est une decision ulterieure.
	exempts := map[string]string{
		"admin_storage_endpoints.go": "classe un endpoint, pas un dataset",
	}

	motif := regexp.MustCompile(`"hds"`)
	entrees, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entree := range entrees {
		nom := entree.Name()
		if entree.IsDir() || !strings.HasSuffix(nom, ".go") || strings.HasSuffix(nom, "_test.go") {
			continue
		}
		if _, exempt := exempts[nom]; exempt {
			continue
		}
		contenu, err := os.ReadFile(filepath.Join(".", nom))
		if err != nil {
			t.Fatal(err)
		}
		for numero, ligne := range strings.Split(string(contenu), "\n") {
			if !motif.MatchString(ligne) {
				continue
			}
			// Un commentaire a le droit de citer l'ancien code : c'est meme
			// la seule facon de dire ce qui a ete corrige et pourquoi.
			if strings.HasPrefix(strings.TrimSpace(ligne), "//") {
				continue
			}
			t.Errorf("%s:%d compare encore au litteral \"hds\" :\n    %s\n"+
				"    Utiliser h.isRegulatedClassification(...) : un site oublie ne casse rien,\n"+
				"    il devient aveugle a tous les autres niveaux declares (ADR-061).",
				nom, numero+1, strings.TrimSpace(ligne))
		}
	}
}

// niveauxLivres est le schema d'exemple, celui qu'une installation obtient
// tant qu'elle n'a rien declare. Les tests qui portaient sur "hds" portent
// desormais sur lui : leur intention n'a pas change, seul le moyen de
// repondre « est-ce reglemente » a change.
func niveauxLivres() classification.Set {
	return classification.NewSet(classification.Seed())
}
