package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/auth"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/access"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/project"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/repository"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/store/memory"
)

// Une sonde en echec n'empeche pas d'attacher un depot a un projet.
//
// Le veto avait ete leve a la creation et laisse ici, donc le refus s'etait
// simplement deplace d'un ecran : Samy pouvait ajouter son depot Azure DevOps
// puis ne pouvait pas l'attacher, avec la meme phrase. Un veto retire a un
// endroit et laisse a un autre n'est pas retire.
//
// Attacher un depot injoignable est sans danger : un clone qui echoue au
// lancement est deja annonce par le bootstrap et le workspace demarre sans
// lui. Ce que la personne perd en etant refusee, c'est la possibilite de
// configurer son projet - et c'est elle qui sait si le depot clonera.
func TestUneSondeEnEchecNEmpechePasDAttacher(t *testing.T) {
	// Un hote qui repond 404 : exactement ce qu'un depot prive repond a un
	// lecteur qu'il ne reconnait pas.
	serveur := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "", http.StatusNotFound)
	}))
	t.Cleanup(serveur.Close)

	projets := memory.NewProjectStore()
	projet := project.NewOwned("marie", "Etude", "")
	if err := projets.Create(projet); err != nil {
		t.Fatal(err)
	}
	droits := memory.NewAccessStore()
	droits.SetRole(projet.ID, "marie", access.RoleAdmin)

	depots := memory.NewRepositoryStore()
	depot := repository.New("marie", "mca", serveur.URL+"/org/projet/_git/mca", "main", "", "none", "", "")
	if err := depots.Create(depot); err != nil {
		t.Fatal(err)
	}
	ressources := memory.NewProjectResourceStore()

	h := Handlers{
		projectStore:         projets,
		accessStore:          droits,
		repositoryStore:      depots,
		projectResourceStore: ressources,
	}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/v1/projects/x/repositories/y", nil)
	r.SetPathValue("projectID", projet.ID)
	r.SetPathValue("repositoryID", depot.ID)
	r = r.WithContext(auth.WithIdentity(r.Context(), auth.Identity{Username: "marie"}))
	h.AttachProjectRepository(w, r)

	if w.Code != http.StatusNoContent {
		t.Fatalf("statut %d, attendu 204 : %s", w.Code, w.Body.String())
	}
	attaches, err := ressources.ListProjectRepositoryIDs(projet.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attaches) != 1 || attaches[0] != depot.ID {
		t.Fatalf("le depot doit etre attache : %v", attaches)
	}

	// Et l'echec n'est pas perdu : il est enregistre sur le depot, ce que la
	// liste du projet affiche desormais.
	relu, found, err := depots.GetByID(depot.ID)
	if err != nil || !found {
		t.Fatal(err)
	}
	if relu.Reachable {
		t.Error("le depot doit rester marque injoignable")
	}
	if relu.ValidationError == "" {
		t.Error("et porter la raison, sinon personne ne sait quoi corriger")
	}
}

// Deux depots ne peuvent pas atterrir dans le meme dossier.
//
// Un workspace, un job et une application clonent tous dans /repos/<nom>, le
// nom etant mis en minuscules et prive de tout ce qui n'est ni lettre, ni
// chiffre, ni - _ . : "Wipelec" et "wipelec" sont un seul dossier. Le
// bootstrap y trouve un .git et fait un pull au lieu d'un clone, donc le
// second depot n'est jamais monte et rien ne le dit - ni erreur, ni ligne de
// journal. La personne qui a attache deux depots voit un seul jeu de fichiers
// et croit que c'est les deux.
//
// Trouve le 30/12/2026 : le meme depot attache deux fois au projet Wipelec.
// Sans danger la, et le meme silence si les deux avaient pointe ailleurs.
func TestDeuxDepotsNePeuventPasPartagerLeMemeDossier(t *testing.T) {
	serveur := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "", http.StatusNotFound)
	}))
	t.Cleanup(serveur.Close)

	projets := memory.NewProjectStore()
	projet := project.NewOwned("marie", "Etude", "")
	if err := projets.Create(projet); err != nil {
		t.Fatal(err)
	}
	droits := memory.NewAccessStore()
	droits.SetRole(projet.ID, "marie", access.RoleAdmin)

	depots := memory.NewRepositoryStore()
	premier := repository.New("marie", "Wipelec", serveur.URL+"/a.git", "main", "", "none", "", "")
	// Meme dossier apres normalisation, autre adresse : le cas qui coute du
	// code, et pas seulement un clone en double.
	second := repository.New("marie", "wipelec", serveur.URL+"/b.git", "main", "", "none", "", "")
	for _, depot := range []repository.Repository{premier, second} {
		if err := depots.Create(depot); err != nil {
			t.Fatal(err)
		}
	}
	ressources := memory.NewProjectResourceStore()

	h := Handlers{
		projectStore:         projets,
		accessStore:          droits,
		repositoryStore:      depots,
		projectResourceStore: ressources,
	}

	attacher := func(id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/api/v1/projects/x/repositories/y", nil)
		r.SetPathValue("projectID", projet.ID)
		r.SetPathValue("repositoryID", id)
		r = r.WithContext(auth.WithIdentity(r.Context(), auth.Identity{Username: "marie"}))
		h.AttachProjectRepository(w, r)
		return w
	}

	if w := attacher(premier.ID); w.Code != http.StatusNoContent {
		t.Fatalf("le premier depot doit s'attacher : %d %s", w.Code, w.Body.String())
	}
	w := attacher(second.ID)
	if w.Code != http.StatusConflict {
		t.Fatalf("statut %d, attendu 409 : deux depots dans /repos/wipelec", w.Code)
	}
	// Le refus doit nommer l'autre depot et le geste suivant, sinon la
	// personne ne sait pas lequel des deux renommer.
	for _, attendu := range []string{"Wipelec", "rename"} {
		if !strings.Contains(w.Body.String(), attendu) {
			t.Errorf("le refus ne dit pas %q : %s", attendu, w.Body.String())
		}
	}
	attaches, err := ressources.ListProjectRepositoryIDs(projet.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(attaches) != 1 {
		t.Fatalf("un seul depot doit etre attache : %v", attaches)
	}

	// Et re-attacher le meme depot reste idempotent : un client qui repete
	// l'appel ne doit pas recevoir un conflit contre lui-meme.
	if w := attacher(premier.ID); w.Code != http.StatusNoContent {
		t.Fatalf("re-attacher le meme depot doit rester idempotent : %d", w.Code)
	}
}
