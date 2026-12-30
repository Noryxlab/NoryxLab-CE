import { useParams } from 'react-router';
import { Puzzle } from 'lucide-react';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/common/states';
import { ExtensionSlot } from '@/components/common/extension-slot';
import { useExtensions } from '@/lib/extensions';
import { useT } from '@/lib/i18n';

/**
 * One Enterprise module, rendered inside a project.
 *
 * `project.section` has been a declared mount point since ADR-015 and was
 * rendered nowhere: a module could say it belonged in a project and never
 * appear. This is the consumer, and it is deliberately thin - the project is
 * passed to the module through the host's context rather than read by it from
 * the URL, so an extension never depends on this application's routing.
 *
 * An unknown identifier is an empty state rather than a redirect: somebody
 * following a link to a module this installation does not run should be told
 * that, not silently sent to the overview.
 */
export function ProjectExtensionPage() {
  const t = useT();
  const { projectId, extensionId } = useParams<{ projectId: string; extensionId: string }>();
  const extensions = useExtensions('project.section');
  const module = extensions.find((candidate) => candidate.id === extensionId);

  if (!module) {
    return (
      <Card className="mx-auto max-w-lg">
        <EmptyState
          icon={Puzzle}
          title={t('errors.extensionUnknownTitle')}
          description={t('errors.extensionUnknownHint')}
        />
      </Card>
    );
  }

  return <ExtensionSlot module={module} context={{ projectId }} />;
}
