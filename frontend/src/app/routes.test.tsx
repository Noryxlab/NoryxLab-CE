import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';

/**
 * Les routes, lues comme un texte.
 *
 * Un remplacement automatique a interverti deux lignes : la redirection s'est
 * retrouvee dans le bloc du projet et la page est restee au premier niveau,
 * si bien que cliquer sur Agents dans un projet renvoyait vers la liste des
 * projets. Rien ne l'a vu - ni le typage, ni le linter, ni le build, parce
 * qu'une route mal placee est du JSX parfaitement valide.
 */
describe('routes', () => {
  const source = readFileSync(new URL('./routes.tsx', import.meta.url), 'utf8');
  const projectBlock = source.slice(
    source.indexOf('path="projects/:projectId"'),
    source.indexOf('<Route path="account"'),
  );

  it('sert la page des agents a l’interieur du projet', () => {
    expect(projectBlock).toContain('<Route path="agents" element={<AgentsPage />} />');
  });

  it('ne redirige pas les agents depuis l’interieur du projet', () => {
    const insideProject = projectBlock.slice(0, projectBlock.lastIndexOf('</Route>'));
    expect(insideProject).not.toContain('path="agents" element={<Navigate');
  });

  /* Les flows sont une page de projet, pas une page globale.
   *
   *  Un graphe tourne dans un projet - il monte ses datasets, depense son
   *  budget, ecrit dans son espace. Au premier niveau il aurait fallu
   *  demander « dans lequel ? » apres le clic, et c'est exactement ce que
   *  l'architecture hybride evite en mettant le projet dans l'URL. */
  it('sert les flows a l’interieur du projet', () => {
    expect(projectBlock).toContain('<Route path="flows" element={<FlowsPage />} />');
  });

  it('renvoie l’ancien lien de premier niveau vers les projets', () => {
    const topLevel = source.slice(source.indexOf('</Route>', source.indexOf('path="settings"')));
    expect(topLevel).toContain('<Route path="agents" element={<Navigate to="/projects" replace />} />');
  });
});

/**
 * Un point de montage declare et rendu nulle part est une promesse muette.
 *
 * `project.section` existait dans le contrat d'extension depuis ADR-015 et
 * n'etait consomme par aucun ecran : un module Entreprise pouvait declarer
 * qu'il vivait dans un projet et n'apparaitre jamais, sans erreur et sans
 * trace. Rien ne pouvait le voir - ni le typage, ni les tests, parce qu'il ne
 * manquait aucun code, seulement son appel.
 */
describe('point de montage des modules de projet', () => {
  const source = readFileSync(new URL('./routes.tsx', import.meta.url), 'utf8');
  const projectBlock = source.slice(
    source.indexOf('path="projects/:projectId"'),
    source.indexOf('<Route path="account"'),
  );

  it('sert un module d’entreprise a l’interieur du projet', () => {
    expect(projectBlock).toContain('<Route path="m/:extensionId" element={<ProjectExtensionPage />} />');
  });

  it('consomme reellement le point de montage project.section', () => {
    const page = readFileSync(new URL('../routes/project/extension.tsx', import.meta.url), 'utf8');
    expect(page).toContain("useExtensions('project.section')");
    // Le projet voyage par le contexte de l'hote : un module qui le lirait
    // dans l'URL dependrait du routage de cette application, ce que le
    // contrat a element nu existe precisement pour eviter.
    expect(page).toContain('context={{ projectId }}');
  });

  it('passe le contexte jusqu’a l’hote de l’extension', () => {
    const slot = readFileSync(
      new URL('../components/common/extension-slot.tsx', import.meta.url),
      'utf8',
    );
    expect(slot).toContain('context ?? {}');
    // Changer de projet doit remonter le module, pas lui laisser afficher les
    // donnees du precedent.
    expect(slot).toContain('context?.projectId]');
  });
});
