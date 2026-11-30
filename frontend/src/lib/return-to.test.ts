import { describe, expect, it } from 'vitest';
import { safeLocalPath } from './return-to';

/**
 * Le 30/11/2026, un lien direct vers une application publiee menait a
 * "Erreur de connexion: Keycloak is not defined". La connexion passe
 * desormais par la console, qui doit ramener la personne la ou elle allait -
 * et seulement la.
 */
describe('safeLocalPath', () => {
  it('accepte un chemin de cette installation', () => {
    expect(safeLocalPath('/apps/accounting/')).toBe('/apps/accounting/');
    expect(safeLocalPath('/projects/42/workspaces?onglet=journaux')).toBe(
      '/projects/42/workspaces?onglet=journaux',
    );
  });

  it('refuse ce qui enverrait le navigateur ailleurs', () => {
    // Une valeur qui arrive par la query est fournie par celui qui a ecrit le
    // lien : « connectez-vous, puis partez ou je veux » est une redirection
    // ouverte. Les deux dernieres formes sont lues comme une URL
    // protocol-relative par les navigateurs, malgre leur barre oblique.
    for (const hostile of [
      'https://exemple.test/',
      'http://exemple.test/',
      '//exemple.test/',
      '/\\exemple.test',
      'exemple.test',
      '',
      null,
      undefined,
    ]) {
      expect(safeLocalPath(hostile)).toBeNull();
    }
  });

  it('ignore les espaces autour', () => {
    expect(safeLocalPath('  /apps/accounting/  ')).toBe('/apps/accounting/');
  });
});
