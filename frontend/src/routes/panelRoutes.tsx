import { lazy } from 'react';
import type { ComponentType } from 'react';
import {
  ApiOutlined,
  AppstoreOutlined,
  BookOutlined,
  ClusterOutlined,
  CrownOutlined,
  DashboardOutlined,
  ExportOutlined,
  GlobalOutlined,
  ImportOutlined,
  SettingOutlined,
  SwapOutlined,
  TagsOutlined,
  TeamOutlined,
  ToolOutlined,
  WalletOutlined,
} from '@ant-design/icons';

const IndexPage = lazy(() => import('@/pages/index/IndexPage'));
const InboundsPage = lazy(() => import('@/pages/inbounds/InboundsPage'));
const ClientsPage = lazy(() => import('@/pages/clients/ClientsPage'));
const GroupsPage = lazy(() => import('@/pages/groups/GroupsPage'));
const NodesPage = lazy(() => import('@/pages/nodes/NodesPage'));
const HostsPage = lazy(() => import('@/pages/hosts/HostsPage'));
const SettingsPage = lazy(() => import('@/pages/settings/SettingsPage'));
const XrayPage = lazy(() => import('@/pages/xray/XrayPage'));
const CoreSettingsPage = lazy(() => import('@/pages/core-settings/CoreSettingsPage'));
const ApiDocsPage = lazy(() => import('@/pages/api-docs/ApiDocsPage'));
const SponsorsPage = lazy(() => import('@/pages/sponsors/SponsorsPage'));
const SponsorManagePage = lazy(() => import('@/pages/sponsors/SponsorManagePage'));
const AdminsPage = lazy(() => import('@/pages/admins/AdminsPage'));
const ResellersPage = lazy(() => import('@/pages/resellers/ResellersPage'));
const InboundGroupsPage = lazy(() => import('@/pages/inbound-groups/InboundGroupsPage'));
const GuidePage = lazy(() => import('@/pages/guide/GuidePage'));

export interface PanelRoute {
  path: string;
  titleKey: string;
  icon: ComponentType;
  component: ComponentType;
}

// The router, the sidebar, the page titles and the command palette all read this list, so a
// page cannot go missing from one of them.
export const PANEL_ROUTES: PanelRoute[] = [
  { path: '/', titleKey: 'menu.dashboard', icon: DashboardOutlined, component: IndexPage },
  { path: '/inbounds', titleKey: 'menu.inbounds', icon: ImportOutlined, component: InboundsPage },
  { path: '/clients', titleKey: 'menu.clients', icon: TeamOutlined, component: ClientsPage },
  { path: '/groups', titleKey: 'menu.groups', icon: TagsOutlined, component: GroupsPage },
  { path: '/nodes', titleKey: 'menu.nodes', icon: ClusterOutlined, component: NodesPage },
  { path: '/hosts', titleKey: 'menu.hosts', icon: GlobalOutlined, component: HostsPage },
  { path: '/outbound', titleKey: 'menu.outbounds', icon: ExportOutlined, component: XrayPage },
  { path: '/routing', titleKey: 'menu.routing', icon: SwapOutlined, component: XrayPage },
  { path: '/settings', titleKey: 'menu.settings', icon: SettingOutlined, component: SettingsPage },
  { path: '/xray', titleKey: 'menu.xray', icon: ToolOutlined, component: XrayPage },
  // Core Settings: its own section (the fork's core page carried onto v3) —
  // engines, protocol attribution, the component registry and the core switch.
  { path: '/core-settings', titleKey: 'menu.coreSettings', icon: AppstoreOutlined, component: CoreSettingsPage },
  { path: '/api-docs', titleKey: 'menu.apiDocs', icon: ApiOutlined, component: ApiDocsPage },
  { path: '/sponsors', titleKey: 'menu.sponsors', icon: CrownOutlined, component: SponsorsPage },
  // §9: sponsor management — master panel only; the page itself renders a
  // 404 where the management API does not exist (distributed panels).
  { path: '/sponsors/manage', titleKey: 'menu.sponsorsManage', icon: CrownOutlined, component: SponsorManagePage },
  { path: '/admins', titleKey: 'menu.admins', icon: TeamOutlined, component: AdminsPage },
  { path: '/resellers', titleKey: 'menu.resellers', icon: WalletOutlined, component: ResellersPage },
  { path: '/inbound-groups', titleKey: 'menu.inboundGroups', icon: TagsOutlined, component: InboundGroupsPage },
  // §10: the Guide — plain-language explanations, in-panel (no external docs link).
  { path: '/guide', titleKey: 'menu.guide', icon: BookOutlined, component: GuidePage },
];

export const PANEL_ROUTE_PATHS = PANEL_ROUTES.map((route) => route.path);

export const PANEL_TITLE_KEYS: Record<string, string> = Object.fromEntries(
  PANEL_ROUTES.map((route) => [route.path, route.titleKey]),
);
