package handlers

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Le script de demarrage doit etre du shell valide, verifie par un shell.
//
// Il est assemble ligne par ligne en Go, avec des heredocs, des guillemets et
// des conditions imbriquees. Une erreur de syntaxe n'y est pas visible a la
// relecture et ne se manifeste qu'au demarrage d'un workspace, cote client,
// sous la forme d'un workspace qui "echoue". Le shell du conteneur est dash :
// "sh -n" est exactement le juge qu'il faut.
func TestLeScriptDeDemarrageEstDuShellValide(t *testing.T) {
	script := workspaceBootstrapScript(
		"vscode", "wks-1", "jeton", "Stef", "stef@example.org",
		false, "/home/noryx/.noryx-profile", "/mnt",
		[]workspaceAttachedRepo{{Name: "etude", URL: "https://example.org/etude.git", DefaultRef: "main"}},
		2, "models: []", "https://datalab.example.local", true, 3,
		// Un extrait ecarte : sa raison est un echo, donc du shell a valider
		// comme le reste - et c'est exactement le genre de ligne qu'une
		// apostrophe dans un nom de dataset casserait.
		[]string{`selena: its dataset "HDS-For" isn't attached to this project`},
	)
	if !strings.Contains(script, "jupyter_server_config.py") {
		t.Fatal("le script ne contient plus l'ecriture qu'on cherche a proteger")
	}

	chemin := filepath.Join(t.TempDir(), "bootstrap.sh")
	if err := os.WriteFile(chemin, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	sortie, err := exec.Command("sh", "-n", chemin).CombinedOutput()
	if err != nil {
		t.Fatalf("le shell refuse le script : %v\n%s", err, sortie)
	}
}

// Et l'ecriture de la config ne tue plus le workspace.
//
// Trois volumes de profil sur EMSE portaient un dossier jupyter/config laisse
// par une epoque ou le workspace tournait en root. Sous "set -e", un fichier
// decoratif que le script ne pouvait pas reecrire coutait le workspace entier.
func TestUneConfigNonEcrivableNeTuePasLeWorkspace(t *testing.T) {
	script := workspaceBootstrapScript(
		"jupyter", "wks-2", "jeton", "Stef", "stef@example.org",
		false, "/home/noryx/.noryx-profile", "/mnt", nil, 0, "", "https://datalab.example.local", false, 0, nil,
	)
	if !strings.Contains(script, "could not be written; continuing without it") {
		t.Fatal("l'echec d'ecriture de la config doit etre tolere et dit, pas fatal")
	}
	if !strings.Contains(script, "sudo chown -R noryx:noryx") {
		t.Fatal("le script doit tenter de reprendre un profil laisse a root")
	}
}

// Les vues web se servent depuis le workspace, et un lancement sans sudo
// reste un lancement.
//
// VS Code isole chaque vue web sur une origine a part et fabrique son adresse
// avec un sous-domaine aleatoire. Un resolveur qui ne rend pas ces jokers ne
// laisse jamais creer le cadre : l'extension qui l'attend reste sur
// "Activating extension", aucune requete ne part, et rien n'apparait cote
// serveur - Continue comme l'apercu Markdown, pourtant integre a l'editeur.
// Le modele est donc reecrit vers le chemin de ce workspace, qui sert deja
// cette page.
func TestLesVuesWebSeServentDepuisLeWorkspace(t *testing.T) {
	script := workspaceBootstrapScript(
		"vscode", "wks-7", "jeton", "Stef", "stef@example.org",
		false, "/home/noryx/.noryx-profile", "/mnt", nil, 0, "models: []",
		"https://datalab.example.local/", false, 0, nil,
	)

	for _, attendu := range []string{
		"webviewContentExternalBaseUrlTemplate",
		"/workspaces/",
		"contrib/webview/browser/pre/",
	} {
		if !strings.Contains(script, attendu) {
			t.Errorf("le script ne reecrit pas l'adresse des vues web: %q manque", attendu)
		}
	}

	// Sans sudo, sans droit d'ecriture ou sans python, le workspace demarre
	// quand meme : il n'aura pas de vue web, ce qu'il n'avait pas non plus
	// avant. Un editeur qui refuse de demarrer serait une regression pire que
	// le defaut corrige.
	if !strings.Contains(script, "command -v sudo") || !strings.Contains(script, "|| true; fi") {
		t.Error("la reecriture doit etre gardee et toleree, pas fatale")
	}

	// L'adresse publique arrive avec une barre finale sur certaines
	// installations, et deux barres dans une URL de vue web est exactement le
	// genre de detail qui casse en silence.
	if strings.Contains(script, "example.local//workspaces") {
		t.Error("la barre finale de l'adresse publique n'est pas absorbee")
	}
}
