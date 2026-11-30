package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Le defaut du 30/11/2026 : arriver directement sur une application publiee
// sans session menait a une page qui chargeait /vendor/keycloak.js, un
// fichier qui n'a jamais existe. Le repli de l'interface repondait HTTP 200
// avec du HTML, le navigateur n'en tirait aucun script, et la personne lisait
// "Erreur de connexion: Keycloak is not defined".
//
// Ce que le test verrouille, c'est qu'aucune page n'est plus servie ici : la
// connexion appartient a la console, qui porte son adaptateur dans son propre
// bundle et ouvre le cookie de session elle-meme.
func TestLaConnexionDirecteRenvoieVersLaConsole(t *testing.T) {
	enregistreur := httptest.NewRecorder()
	requete := httptest.NewRequest(http.MethodGet, "/api/v1/auth/login?returnTo=%2Fapps%2Faccounting%2F", nil)

	Handlers{}.DirectLogin(enregistreur, requete)

	if enregistreur.Code != http.StatusFound {
		t.Fatalf("code %d, attendu %d", enregistreur.Code, http.StatusFound)
	}
	if got := enregistreur.Header().Get("Location"); got != "/?returnTo=%2Fapps%2Faccounting%2F" {
		t.Errorf("Location = %q", got)
	}
	// Le corps d'une redirection peut porter un lien de courtoisie, jamais un
	// script : c'est la presence d'un script qui avait masque le defaut.
	if strings.Contains(enregistreur.Body.String(), "<script") {
		t.Error("la reponse porte encore un script")
	}
	if strings.Contains(enregistreur.Body.String(), "/vendor/") {
		t.Error("la reponse reclame encore un fichier de /vendor/")
	}
}

// Une destination absente ou deja la racine ne doit pas produire un aller
// retour inutile avec un parametre vide.
func TestUneDestinationVideMeneDroitALaRacine(t *testing.T) {
	for _, requete := range []string{
		"/api/v1/auth/login",
		"/api/v1/auth/login?returnTo=",
		"/api/v1/auth/login?returnTo=%2F",
	} {
		enregistreur := httptest.NewRecorder()
		Handlers{}.DirectLogin(enregistreur, httptest.NewRequest(http.MethodGet, requete, nil))
		if got := enregistreur.Header().Get("Location"); got != "/" {
			t.Errorf("%s -> Location %q, attendu \"/\"", requete, got)
		}
	}
}

// Une destination fournie par l'appelant ne doit jamais envoyer le navigateur
// ailleurs que sur cette installation : "connectez-vous, puis partez ou je
// veux" est une redirection ouverte.
func TestUneDestinationExterneEstEcartee(t *testing.T) {
	for _, hostile := range []string{
		"https://exemple.test/",
		"//exemple.test/",
		"/\\exemple.test",
	} {
		enregistreur := httptest.NewRecorder()
		requete := httptest.NewRequest(http.MethodGet, "/api/v1/auth/login?returnTo="+hostile, nil)
		Handlers{}.DirectLogin(enregistreur, requete)
		location := enregistreur.Header().Get("Location")
		if strings.Contains(location, "exemple.test") {
			t.Errorf("%q a traverse : Location %q", hostile, location)
		}
	}
}
