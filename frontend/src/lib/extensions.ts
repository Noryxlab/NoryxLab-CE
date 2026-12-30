import * as React from 'react';
import { api, downloadFile } from './api/client';
import { config, type ExtensionDescriptor } from './config';
import { formatBytes, formatDateTime, formatDuration, formatRelative } from './format';

/**
 * Frontend extension points (ADR-015).
 *
 * The Enterprise Edition previously added UI by string-substituting into the
 * Community index.html at exact source markers:
 *
 *   html_marker = '<article class="card span-12" data-admin-section="audit">\n<h3>Audit</h3>'
 *   js_marker   = "if (authMode === 'oidc') {"
 *
 * Any refactor of CE silently broke EE, and the injected code depended on CE's
 * internal globals (escapeHTML, callJSON, badge). This replaces that with a
 * declared contract: EE ships a self-contained ES module, CE mounts it at a
 * named point and passes it a stable host object.
 *
 * The contract is deliberately framework-agnostic — mount receives a plain
 * DOM element — so an extension never has to match CE's React version.
 *
 * **An extension must carry its own styles.** Tailwind emits only the
 * utilities it finds while scanning *this* repository at build time, so a
 * class an extension uses and Community happens not to use does not exist in
 * the stylesheet. That is not a theoretical hazard: the Enterprise assistant
 * asked for `bottom-4 right-4`, got `position: fixed` with no offsets, landed
 * wherever the flow put it, and looked to the user like a feature that had
 * disappeared — while every check said it was served and mounted.
 *
 * Extensions style themselves with an injected stylesheet and use the
 * `--noryx-*` custom properties for colour, spacing and shadow. Those are the
 * declared contract — the same ones brand overrides go through — so an
 * extension follows the theme and a customer's palette without depending on
 * what this application's build happened to emit.
 */

export type { ExtensionDescriptor };

export type ExtensionMountPoint =
  | 'admin.section'
  | 'project.section'
  | 'catalog.section'
  // Floats above the shell on every screen. This is what an assistant
  // launcher needs, and the reason it is a mount point rather than a CE
  // feature: Community must not carry the code it cannot run.
  | 'shell.overlay';

export interface ExtensionHost {
  /** Authenticated API access, identical to what CE screens use. */
  api: typeof api;
  downloadFile: typeof downloadFile;
  format: {
    bytes: typeof formatBytes;
    dateTime: typeof formatDateTime;
    duration: typeof formatDuration;
    relative: typeof formatRelative;
  };
  locale: 'fr' | 'en';
  edition: 'ce' | 'ee';
  /** What this installation is called. Branding is runtime configuration
   *  (ADR-015): the same Enterprise bundle serves every customer, and the next
   *  one is not called Premyom. An extension that hard-codes a product name
   *  brands somebody else's platform wrong. */
  productName: string;
  /** Escapes text for safe insertion into innerHTML. */
  escapeHTML: (value: unknown) => string;
  notify: (message: string, tone?: 'info' | 'success' | 'warning' | 'error') => void;
  /** Where the extension was mounted, when the place carries meaning.
   *
   *  A `project.section` module is rendered inside one project and has no
   *  other way to learn which: reading the URL would make it depend on this
   *  application's routing, which is exactly the coupling the bare-element
   *  contract exists to avoid. Empty for mount points that are not scoped. */
  context: { projectId?: string };
}

export interface ExtensionModule {
  id: string;
  mountPoint: ExtensionMountPoint;
  /** Tab label, per locale. */
  title: { fr: string; en: string };
  mount: (element: HTMLElement, host: ExtensionHost) => void | Promise<void>;
  unmount?: (element: HTMLElement) => void;
}

export function escapeHTML(value: unknown): string {
  return String(value ?? '').replace(/[&<>"']/g, (character) => {
    switch (character) {
      case '&':
        return '&amp;';
      case '<':
        return '&lt;';
      case '>':
        return '&gt;';
      case '"':
        return '&quot;';
      default:
        return '&#39;';
    }
  });
}

// Declared extensions come from the runtime configuration, already validated
// and narrowed to same-origin URLs by config.ts.
function declaredExtensions(): ExtensionDescriptor[] {
  return config.extensions;
}

let loaded: Promise<ExtensionModule[]> | null = null;

async function loadAll(): Promise<ExtensionModule[]> {
  const descriptors = declaredExtensions();
  const modules = await Promise.all(
    descriptors.map(async (descriptor) => {
      try {
        const imported = (await import(/* @vite-ignore */ descriptor.url)) as {
          default?: ExtensionModule;
        };
        const module = imported.default;
        if (!module || typeof module.mount !== 'function') {
          console.warn(`Extension ${descriptor.id} has no valid default export`);
          return null;
        }
        return { ...module, id: module.id || descriptor.id };
      } catch (error) {
        // A broken extension must never take the platform down with it —
        // that is the failure mode the 2026-05-04 incident demonstrated.
        console.error(`Extension ${descriptor.id} failed to load`, error);
        return null;
      }
    }),
  );
  return modules.filter((module): module is ExtensionModule => module !== null);
}

export function useExtensions(mountPoint: ExtensionMountPoint): ExtensionModule[] {
  const [modules, setModules] = React.useState<ExtensionModule[]>([]);

  React.useEffect(() => {
    let cancelled = false;
    loaded ??= loadAll();
    void loaded.then((all) => {
      if (!cancelled) setModules(all.filter((module) => module.mountPoint === mountPoint));
    });
    return () => {
      cancelled = true;
    };
  }, [mountPoint]);

  return modules;
}

export function createHost(
  locale: 'fr' | 'en',
  notify: ExtensionHost['notify'],
  context: ExtensionHost['context'] = {},
): ExtensionHost {
  return {
    api,
    downloadFile,
    format: {
      bytes: formatBytes,
      dateTime: formatDateTime,
      duration: formatDuration,
      relative: formatRelative,
    },
    locale,
    edition: config.edition,
    productName: config.brand.productName,
    escapeHTML,
    notify,
    context,
  };
}
