package classification

import "testing"

// Le defaut que tout ceci corrige : le constructeur de dataset ecrasait en
// "non-hds" tout ce qui n'etait pas "hds", donc une installation ne pouvait
// pas stocker "C4" - pas parce qu'on l'interdisait, parce qu'on le reecrivait.
func TestUnNiveauDeclareSurvitANormalise(t *testing.T) {
	for entree, attendu := range map[string]string{
		"c4-secret":  "c4-secret",
		"C4-Secret":  "c4-secret",
		"  hds  ":    "hds",
		"non-hds":    StandardKey,
		"":           StandardKey,
		"diffusion":  "diffusion",
		"CONFIDENCE": "confidence",
	} {
		if got := Normalise(entree); got != attendu {
			t.Errorf("Normalise(%q) = %q, attendu %q", entree, got, attendu)
		}
	}
}

// La semence livree : la sante, la premiere demande bancaire, et l'absence
// des deux.
func TestLaSemencePorteDeuxNiveauxReglementesEtUnSeulQuiNeLEstPas(t *testing.T) {
	set := NewSet(Seed())

	for _, cle := range []string{"hds", "c4-secret"} {
		if !set.IsRegulated(cle) {
			t.Errorf("%q devrait etre reglemente", cle)
		}
	}
	if set.IsRegulated(StandardKey) {
		t.Error("standard ne doit porter aucune regle")
	}
	if got := set.RegulatedKeys(); len(got) != 2 {
		t.Errorf("niveaux reglementes = %v, attendu deux", got)
	}
}

// L'ancien vocabulaire continue d'entrer : une installation migree porte
// encore "non-hds" dans un manifeste d'instantane ou un vieux client.
func TestLAncienNonHdsResteCompris(t *testing.T) {
	set := NewSet(Seed())
	if set.IsRegulated(LegacyUnregulatedKey) {
		t.Error("non-hds ne doit pas devenir reglemente en migrant")
	}
	if !set.Declared(LegacyUnregulatedKey) {
		t.Error("non-hds doit rester reconnu, il se normalise en standard")
	}
}

// La direction de l'echec compte. Une cle que personne n'a declaree repond
// "non reglemente" - sur une *regle* c'est le sens sur : on n'applique pas un
// regime au nom d'une etiquette inventee. Sur une *promesse* c'est le mauvais
// sens, et c'est pour ca que la creation d'un dataset la refuse au lieu de la
// rétrograder : c'est Declared() qui porte ce refus.
func TestUneCleInconnueNEstNiReglementeeNiDeclaree(t *testing.T) {
	set := NewSet(Seed())
	if set.IsRegulated("c9-ultra-secret") {
		t.Error("une cle inventee ne doit jamais activer le regime")
	}
	if set.Declared("c9-ultra-secret") {
		t.Error("une cle inventee ne doit pas passer pour declaree")
	}
}

// Un libelle sert a ecrire un refus lisible : « en lecture seule parce que
// C4 - Secret est monte ». Sans libelle, le message ne nomme rien.
func TestLeLibelleEstCeluiDeLInstallation(t *testing.T) {
	set := NewSet(Seed())
	if got := set.Label("c4-secret"); got != "C4 — Secret" {
		t.Errorf("libelle = %q", got)
	}
	// Une cle inconnue se nomme elle-meme plutot que de disparaitre : un
	// message qui ne nomme rien n'aide personne a comprendre un refus.
	if got := set.Label("inconnue"); got != "inconnue" {
		t.Errorf("libelle d'une cle inconnue = %q, attendu la cle", got)
	}
}

// L'installation declare son propre vocabulaire, et la semence n'est qu'un
// exemple : c'est tout l'objet d'ADR-061.
func TestUneInstallationDeclareSesPropresNiveaux(t *testing.T) {
	set := NewSet([]Level{
		{Key: "DR", Label: "Diffusion restreinte", Regulated: true, Position: 10},
		{Key: "ouvert", Label: "Ouvert", Regulated: false, Position: 90},
	})
	if !set.IsRegulated("dr") {
		t.Error("le niveau de l'installation doit porter le regime")
	}
	if set.IsRegulated("hds") {
		t.Error("une installation qui n'a pas declare hds ne doit pas l'appliquer")
	}
	if niveaux := set.Levels(); len(niveaux) != 2 || niveaux[0].Key != "dr" {
		t.Errorf("ordre d'affichage inattendu: %+v", niveaux)
	}
}

// Un libelle vide retombe sur la cle plutot que d'afficher du blanc.
func TestUnNiveauSansLibelleSeNommeParSaCle(t *testing.T) {
	set := NewSet([]Level{{Key: "c3", Regulated: true}})
	if got := set.Label("c3"); got != "c3" {
		t.Errorf("libelle = %q, attendu la cle", got)
	}
}
