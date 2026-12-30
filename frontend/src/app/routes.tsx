import { Navigate, Route, Routes } from 'react-router';
import { AppShell } from '@/components/layout/app-shell';
import { AuthGate } from './auth-gate';
import { HomePage } from '@/routes/home';
import { ProjectsPage } from '@/routes/projects';
import { ProjectLayout } from '@/routes/project/layout';
import { ProjectOverviewPage } from '@/routes/project/overview';
import { WorkspacesPage } from '@/routes/project/workspaces';
import { JobsPage } from '@/routes/project/jobs';
import { FlowsPage } from '@/routes/project/flows';
import { AppsPage } from '@/routes/project/apps';
import { DashboardsPage } from '@/routes/project/dashboards';
import { ApisPage } from '@/routes/project/apis';
import { ProjectDataPage } from '@/routes/project/data';
import { ProjectMembersPage } from '@/routes/project/members';
import { ProjectExtensionPage } from '@/routes/project/extension';
import { ProjectSettingsPage } from '@/routes/project/settings';
import { AccountPage } from '@/routes/account';
import { AgentsPage } from '@/routes/agents';
import { CatalogPage } from '@/routes/catalog';
import { ProductionPage } from '@/routes/production';
import { AdminPage } from '@/routes/admin';
import { NotFoundPage } from '@/routes/not-found';

/**
 * Hybrid information architecture.
 *
 * Global level: Home, Projects, Catalog, Production, Administration.
 * Project level: everything under /projects/:projectId, so the project a
 * resource belongs to is in the URL rather than in hidden localStorage state.
 * The catalog stays global (Databricks Unity Catalog shape) because datasets,
 * data sources and ontologies are shared across projects.
 */
export function AppRoutes() {
  return (
    <Routes>
      <Route element={<AuthGate />}>
        <Route element={<AppShell />}>
          <Route index element={<HomePage />} />
          <Route path="projects" element={<ProjectsPage />} />

          <Route path="projects/:projectId" element={<ProjectLayout />}>
            <Route index element={<ProjectOverviewPage />} />
            <Route path="workspaces" element={<WorkspacesPage />} />
            <Route path="jobs" element={<JobsPage />} />
            {/* Les flows vivent a cote des jobs, pas dans un etage a eux : une
                etape de flow EST un job, et les deux ecrans se lisent
                ensemble. */}
            <Route path="flows" element={<FlowsPage />} />
            <Route path="apps" element={<AppsPage />} />
            <Route path="dashboards" element={<DashboardsPage />} />
            <Route path="apis" element={<ApisPage />} />
            <Route path="data" element={<ProjectDataPage />} />
            <Route path="data/:section" element={<ProjectDataPage />} />
            {/* Environments moved to the catalogue: they are platform-wide,
                not owned by a project. Existing links keep working. */}
            <Route path="environments" element={<Navigate to="/catalog/environments" replace />} />
            {/* Les agents ont rejoint le projet, qui est le centre de Noryx :
                un agent y travaille, y depense et y lira ses donnees. */}
            <Route path="agents" element={<AgentsPage />} />
            {/* Les modules d'entreprise prennent leur place dans le projet par
                le point d'extension declare, et non en modifiant ce fichier.
                Le prefixe les garde distincts des sections du produit : un
                module qui s'appellerait "data" ne masque rien. */}
            <Route path="m/:extensionId" element={<ProjectExtensionPage />} />
            <Route path="members" element={<ProjectMembersPage />} />
            <Route path="settings" element={<ProjectSettingsPage />} />
          </Route>

          {/* L'ancien lien de premier niveau mene a la liste des projets
              plutot que nulle part : un agent vit desormais dans l'un d'eux. */}
          <Route path="agents" element={<Navigate to="/projects" replace />} />

          <Route path="account" element={<AccountPage />} />

          <Route path="catalog" element={<CatalogPage />} />
          {/* Before the dynamic segment: /catalog/secrets is a redirect, not a
              section. */}
          <Route path="catalog/secrets" element={<Navigate to="/account" replace />} />
          <Route path="catalog/:section" element={<CatalogPage />} />
          <Route path="catalog/:section/:resourceId" element={<CatalogPage />} />

          <Route path="production" element={<ProductionPage />} />

          <Route path="admin" element={<AdminPage />} />
          <Route path="admin/:section" element={<AdminPage />} />

          {/* Legacy tab ids from the previous single-page UI, so links and
              bookmarks people already have keep working. */}
          <Route path="workspaces" element={<Navigate to="/projects" replace />} />
          <Route path="environments" element={<Navigate to="/catalog/environments" replace />} />
          <Route path="data-datasets" element={<Navigate to="/catalog/datasets" replace />} />
          <Route path="data-datasources" element={<Navigate to="/catalog/datasources" replace />} />
          <Route path="data-ontology" element={<Navigate to="/catalog/ontologies" replace />} />
          <Route path="data-git" element={<Navigate to="/catalog/repositories" replace />} />
          {/* Secrets are personal, so they live on the account page. Both
              older links land there rather than on a tab that no longer
              exists. */}
          <Route path="data-secrets" element={<Navigate to="/account" replace />} />
          <Route path="ops" element={<Navigate to="/admin" replace />} />
          <Route path="govern-rbac" element={<Navigate to="/admin/rbac" replace />} />
          <Route path="govern-network" element={<Navigate to="/admin/network" replace />} />
          <Route path="workloads" element={<Navigate to="/admin/activity" replace />} />

          <Route path="*" element={<NotFoundPage />} />
        </Route>
      </Route>
    </Routes>
  );
}
