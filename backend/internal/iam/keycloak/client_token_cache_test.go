package keycloak

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Un appel d'administration ne se reconnecte pas a Keycloak.
//
// Chaque appel demandait son propre jeton, donc une connexion par mot de
// passe avant chaque lecture. Le controle de sauvegarde en enchaine plusieurs
// dans la meme milliseconde, et Keycloak tient deux connexions reussies du
// meme utilisateur a moins d'une seconde pour du bourrinage : il a desactive
// le compte soixante secondes, trois nuits de suite, et la sauvegarde s'est
// declaree incomplete faute de pouvoir compter les utilisateurs.
func TestLeJetonDAdministrationEstGarde(t *testing.T) {
	var connexions int64
	serveur := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/realms/master/protocol/openid-connect/token" {
			atomic.AddInt64(&connexions, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"jeton","expires_in":300}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(serveur.Close)

	client, err := New(Config{
		BaseURL: serveur.URL, Realm: "noryx", AdminRealm: "master",
		AdminUsername: "admin", AdminPassword: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 5; i++ {
		if _, err := client.ListUsers(); err != nil {
			t.Fatalf("appel %d : %v", i, err)
		}
	}
	if n := atomic.LoadInt64(&connexions); n != 1 {
		t.Fatalf("%d connexions pour cinq appels : le jeton n'est pas garde", n)
	}

	// Et un jeton perime est redemande, sinon le serveur refuserait tout
	// apres cinq minutes et l'appelant lirait un droit manquant.
	client.tokenExpires = time.Now().Add(-time.Second)
	if _, err := client.ListUsers(); err != nil {
		t.Fatal(err)
	}
	if n := atomic.LoadInt64(&connexions); n != 2 {
		t.Fatalf("%d connexions : un jeton perime doit etre renouvele", n)
	}
}

// Un jeton dont Keycloak ne donne pas la duree n'est pas garde.
//
// Le garder « par defaut » ferait reutiliser indefiniment un jeton dont on
// ignore la validite, et l'echec arriverait plus tard, ailleurs, sous la
// forme d'un droit manquant.
func TestUnJetonSansDureeNEstPasGarde(t *testing.T) {
	var connexions int64
	serveur := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/realms/master/protocol/openid-connect/token" {
			atomic.AddInt64(&connexions, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"jeton"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(serveur.Close)

	client, err := New(Config{
		BaseURL: serveur.URL, Realm: "noryx", AdminRealm: "master",
		AdminUsername: "admin", AdminPassword: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := client.ListUsers(); err != nil {
			t.Fatal(err)
		}
	}
	if n := atomic.LoadInt64(&connexions); n != 3 {
		t.Fatalf("%d connexions : sans duree annoncee, le jeton ne doit pas etre garde", n)
	}
}
