import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ComponentType, CSSProperties } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { useTranslation } from 'react-i18next';
import { Drawer, Layout, Menu, Tooltip } from 'antd';
import type { MenuProps } from 'antd';
import {
  ApartmentOutlined,
  CloseOutlined,
  CloudServerOutlined,
  ClusterOutlined,
  CodeOutlined,
  DatabaseOutlined,
  DesktopOutlined,
  DiscordOutlined,
  GithubOutlined,
  LogoutOutlined,
  MailOutlined,
  MenuFoldOutlined,
  MenuOutlined,
  MenuUnfoldOutlined,
  MoonFilled,
  MoonOutlined,
  SafetyCertificateOutlined,
  SafetyOutlined,
  SearchOutlined,
  SettingOutlined,
  SunOutlined,
  TelegramFilled,
  WechatOutlined,
} from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import { formatPanelVersion } from '@/lib/panel-version';
import { pauseAnimationsUntilLeave, themeModeKey, useTheme } from '@/hooks/useTheme';
import type { ThemeMode } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { useAllSettings } from '@/api/queries/useAllSettings';
import { useCommandPalette } from '@/components/command-palette/useCommandPalette';
import { PANEL_ROUTES } from '@/routes/panelRoutes';
import pwLogoSidebar from '@/assets/pw-logo-sidebar.webp';
import './AppSidebar.css';

// The palette listens for Ctrl as well as Cmd, so the chip must not show a
// Mac glyph to the Linux and Windows operators who are most of this panel's.
const SHORTCUT_MODIFIER = /Mac|iPhone|iPad|iPod/.test(navigator.userAgent) ? '⌘' : 'Ctrl';
const REPO_URL = 'https://github.com/tooti4270/pw-panel';
const LOGOUT_KEY = '__logout__';
// Rebecca's sidebar metrics: 16rem expanded, a slim icon rail. AntD's
// collapsed menu needs a little more room than Rebecca's 3rem rail for its
// item padding, so the rail is 64px; the expanded width matches exactly.
const RAIL_WIDTH = 64;
const SIDER_WIDTH = 256;
// At or below this width the sidebar auto-collapses to the rail (Ali's
// «automatic» behaviour); the manual toggle there opens it as an overlay
// instead. At or below 768px it leaves the flow entirely (drawer), as before.
const AUTO_RAIL_MAX = 1199;
const SIDEBAR_MODE_KEY = 'sidebar-mode';
const LEGACY_PINNED_KEY = 'sidebar-pinned';

type SidebarMode = 'expanded' | 'rail';

// The medium-band overlay is transient UI state, but the sidebar remounts on
// every page navigation (each page renders its own), so the open flag is
// kept at module level together with the path it was opened on: a remount
// under a different path starts closed, which is what closes it on
// navigation.
let overlayMemory: { open: boolean; path: string } = { open: false, path: '' };

function VersionBadge({ version, collapsed }: { version: string; collapsed?: boolean }) {
  if (!version) return null;
  const label = formatPanelVersion(version);
  return (
    <a
      href={REPO_URL}
      target="_blank"
      rel="noopener noreferrer"
      className="sider-version"
      aria-label={`GitHub ${label}`}
      title={label}
    >
      <GithubOutlined aria-hidden />
      {!collapsed && <span className="sider-version-text">{label}</span>}
    </a>
  );
}

function ThemeCycleButton({
  id,
  mode,
  isDark,
  isUltra,
  onCycle,
  ariaLabel,
}: {
  id: string;
  mode: ThemeMode;
  isDark: boolean;
  isUltra: boolean;
  onCycle: () => void;
  ariaLabel: string;
}) {
  const icon =
    mode === 'system' ? (
      <DesktopOutlined aria-hidden />
    ) : !isDark ? (
      <SunOutlined aria-hidden />
    ) : !isUltra ? (
      <MoonOutlined aria-hidden />
    ) : (
      <MoonFilled aria-hidden />
    );
  return (
    <button
      id={id}
      type="button"
      className="sidebar-theme-cycle"
      aria-label={ariaLabel}
      title={ariaLabel}
      onClick={onCycle}
    >
      {icon}
    </button>
  );
}

function readSidebarMode(): SidebarMode {
  try {
    const saved = localStorage.getItem(SIDEBAR_MODE_KEY);
    if (saved === 'expanded' || saved === 'rail') return saved;
    // Migrate the old pin preference: pinned meant "keep it open".
    const legacy = localStorage.getItem(LEGACY_PINNED_KEY);
    if (legacy === 'true') return 'expanded';
    if (legacy === 'false') return 'rail';
  } catch {}
  // Rebecca's provider defaults to open.
  return 'expanded';
}

function saveSidebarMode(mode: SidebarMode) {
  try {
    localStorage.setItem(SIDEBAR_MODE_KEY, mode);
  } catch {}
}

// Rebecca's information architecture (config/nav.ts): Overview, Access,
// Platform. PW's routes are mapped onto it in Rebecca's sequence; routes
// with no Rebecca counterpart sit next to their closest relatives and are
// listed in the sidebar rework notes. Any route missing from this table is
// appended to the last group by the builder below, so a page can never
// silently drop out of the menu.
const NAV_GROUPS: { labelKey: string; paths: string[] }[] = [
  {
    labelKey: 'menu.navGroupOverview',
    paths: ['/', '/clients', '/groups'],
  },
  {
    labelKey: 'menu.navGroupAccess',
    paths: ['/admins', '/resellers', '/hosts', '/nodes', '/inbounds', '/inbound-groups'],
  },
  {
    labelKey: 'menu.navGroupPlatform',
    paths: [
      '/settings',
      '/core-settings',
      '/xray',
      '/outbound',
      '/routing',
      '/api-docs',
      '/sponsors',
      '/sponsors/manage',
      '/guide',
    ],
  },
];

export default function AppSidebar() {
  const { t } = useTranslation();
  const { mode: themeMode, isDark, isUltra, cycleTheme: advanceTheme } = useTheme();
  const { open: openCommandPalette } = useCommandPalette();
  const navigate = useNavigate();
  const { pathname, hash } = useLocation();
  const { allSetting } = useAllSettings();
  const showSubFormats = !!(allSetting.subJsonEnable || allSetting.subClashEnable);
  const showSubBalancers = !!allSetting.subJsonEnable;

  const [mode, setMode] = useState<SidebarMode>(readSidebarMode);
  const [overlayOpen, setOverlayOpenState] = useState(
    () => overlayMemory.path === pathname && overlayMemory.open,
  );
  const [drawerOpen, setDrawerOpen] = useState(false);

  // Viewport bands. The stubbed matchMedia in tests reports no match, which
  // lands every test in the wide band where the manual preference rules.
  const { isMobile: isPhone } = useMediaQuery(768);
  const { isMobile: isMedium } = useMediaQuery(AUTO_RAIL_MAX);
  const band = isPhone ? 'phone' : isMedium ? 'medium' : 'wide';

  const setOverlayOpen = useCallback(
    (value: boolean) => {
      overlayMemory = { open: value, path: pathname };
      setOverlayOpenState(value);
    },
    [pathname],
  );

  // Leaving the medium band closes the overlay; the stored preference takes
  // over again on wide screens. Adjusted during render, the same pattern
  // the open-keys state below uses.
  const [bandAtRender, setBandAtRender] = useState(band);
  if (band !== bandAtRender) {
    setBandAtRender(band);
    if (overlayOpen) setOverlayOpen(false);
  }

  // Wide screens honour the stored manual preference; the medium band is
  // auto-railed unless the operator opened the overlay; phones hide the
  // sider entirely (the drawer below takes over).
  const visualExpanded = band === 'wide' ? mode === 'expanded' : band === 'medium' ? overlayOpen : false;
  const railCollapsed = !visualExpanded;
  const inFlowWidth = band === 'wide' ? (mode === 'expanded' ? SIDER_WIDTH : RAIL_WIDTH) : RAIL_WIDTH;
  const railStyle = useMemo(
    () => ({ '--sider-rail': `${inFlowWidth}px` }) as CSSProperties,
    [inFlowWidth],
  );
  const rootRef = useRef<HTMLDivElement>(null);

  const toggleSidebar = useCallback(() => {
    if (band === 'wide') {
      const next: SidebarMode = mode === 'expanded' ? 'rail' : 'expanded';
      saveSidebarMode(next);
      setMode(next);
    } else if (band === 'medium') {
      setOverlayOpen(!overlayOpen);
    } else {
      setDrawerOpen(true);
    }
  }, [band, mode, overlayOpen, setOverlayOpen]);

  // Rebecca binds Ctrl/Cmd+B to the same toggle. The shortcut is ignored
  // while typing: the panel's JSON editors use Ctrl+B for bold.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key.toLowerCase() !== 'b' || !(event.metaKey || event.ctrlKey)) return;
      const target = event.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.tagName === 'SELECT' ||
          target.isContentEditable)
      ) {
        return;
      }
      event.preventDefault();
      toggleSidebar();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [toggleSidebar]);

  const currentTheme: 'light' | 'dark' = isDark ? 'dark' : 'light';
  const panelVersion = window.X_UI_CUR_VER || '';

  const tabs = useMemo<{ key: string; icon: ComponentType; title: string }[]>(
    () => [
      ...PANEL_ROUTES.map((route) => ({
        key: route.path,
        icon: route.icon,
        title: t(route.titleKey),
      })),
      { key: LOGOUT_KEY, icon: LogoutOutlined, title: t('logout') },
    ],
    [t],
  );

  const navItems = useMemo(() => tabs.filter((tab) => tab.key !== LOGOUT_KEY), [tabs]);
  const utilItems = useMemo(() => tabs.filter((tab) => tab.key === LOGOUT_KEY), [tabs]);

  const settingsChildren = useMemo<NonNullable<MenuProps['items']>>(() => {
    // Rebecca tab order (Settings mirror, 2026-12-07): Panel, Telegram,
    // Subscriptions, SSL, then PW's extra sections.
    const children: NonNullable<MenuProps['items']> = [
      {
        key: '/settings#panel',
        icon: <SettingOutlined aria-hidden />,
        label: t('pages.settings.panelSettings'),
      },
      {
        key: '/settings#telegram',
        icon: <TelegramFilled aria-hidden />,
        label: t('pages.settings.TGBotSettings'),
      },
      {
        key: '/settings#subscriptions',
        icon: <CloudServerOutlined aria-hidden />,
        label: t('pages.settings.subSettings'),
      },
      {
        key: '/settings#ssl',
        icon: <SafetyCertificateOutlined aria-hidden />,
        label: t('pages.settings.sslSettings'),
      },
      {
        key: '/settings#security',
        icon: <SafetyOutlined aria-hidden />,
        label: t('pages.settings.securitySettings'),
      },
      {
        key: '/settings#email',
        icon: <MailOutlined aria-hidden />,
        label: t('pages.settings.emailSettings'),
      },
      {
        key: '/settings#discord',
        icon: <DiscordOutlined aria-hidden />,
        label: t('pages.settings.discordSettings'),
      },
      {
        key: '/settings#wechat',
        icon: <WechatOutlined aria-hidden />,
        label: t('pages.settings.wechatSettings'),
      },
    ];
    if (showSubFormats) {
      children.push({
        key: '/settings#subscription-formats',
        icon: <CodeOutlined aria-hidden />,
        label: t('menu.subFormats'),
      });
    }
    if (showSubBalancers) {
      children.push({
        key: '/settings#subscription-balancers',
        icon: <ApartmentOutlined aria-hidden />,
        label: t('pages.settings.subBalancers.menu'),
      });
    }
    return children;
  }, [t, showSubFormats, showSubBalancers]);

  const xrayChildren = useMemo<NonNullable<MenuProps['items']>>(
    () => [
      {
        key: '/xray#basic',
        icon: <SettingOutlined aria-hidden />,
        label: t('pages.xray.basicTemplate'),
      },
      {
        key: '/xray#balancer',
        icon: <ClusterOutlined aria-hidden />,
        label: t('pages.xray.Balancers'),
      },
      { key: '/xray#dns', icon: <DatabaseOutlined aria-hidden />, label: 'DNS' },
      {
        key: '/xray#advanced',
        icon: <CodeOutlined aria-hidden />,
        label: t('pages.xray.advancedTemplate'),
      },
    ],
    [t],
  );

  const settingsActive = pathname === '/settings';
  const xrayActive = pathname === '/xray';
  const selectedKey = settingsActive
    ? `/settings${hash || '#general'}`
    : xrayActive
      ? `/xray${hash || '#basic'}`
      : pathname === ''
        ? '/'
        : pathname;

  const openSubmenu = settingsActive ? '/settings' : xrayActive ? '/xray' : null;
  const [openKeys, setOpenKeys] = useState<string[]>(() => (openSubmenu ? [openSubmenu] : []));
  if (openSubmenu && !openKeys.includes(openSubmenu)) {
    setOpenKeys([...openKeys, openSubmenu]);
  }

  const toMenuItem = useCallback(
    (tab: (typeof tabs)[number]): NonNullable<MenuProps['items']>[number] => {
      const Icon = tab.icon;
      if (tab.key === '/settings') {
        return {
          key: tab.key,
          icon: <Icon aria-hidden />,
          label: tab.title,
          children: settingsChildren,
        };
      }
      if (tab.key === '/xray') {
        return {
          key: tab.key,
          icon: <Icon aria-hidden />,
          label: tab.title,
          children: xrayChildren,
        };
      }
      // No explicit title: in the collapsed rail AntD falls back to the
      // label for the hover tooltip, like Rebecca's collapsed tooltips.
      return { key: tab.key, icon: <Icon aria-hidden />, label: tab.title };
    },
    [settingsChildren, xrayChildren],
  );

  const groupedNavItems = useMemo<MenuProps['items']>(() => {
    const byPath = new Map(navItems.map((tab) => [tab.key, tab]));
    const used = new Set<string>();
    const groups: NonNullable<MenuProps['items']> = NAV_GROUPS.map((group) => {
      const children: NonNullable<MenuProps['items']> = [];
      for (const path of group.paths) {
        const tab = byPath.get(path);
        if (!tab || used.has(path)) continue;
        used.add(path);
        children.push(toMenuItem(tab));
      }
      return { type: 'group' as const, label: t(group.labelKey), children };
    });
    // Safety net: a route added to PANEL_ROUTES but not to NAV_GROUPS still
    // shows up, at the end of the last group, instead of vanishing.
    const leftovers = navItems.filter((tab) => !used.has(tab.key));
    if (leftovers.length) {
      const last = groups[groups.length - 1] as { children?: MenuProps['items'] };
      last.children = [
        ...((last.children as MenuProps['items']) ?? []),
        ...leftovers.map(toMenuItem),
      ];
    }
    return groups;
  }, [navItems, toMenuItem, t]);

  const utilMenuItems = useMemo<MenuProps['items']>(
    () => utilItems.map(toMenuItem),
    [utilItems, toMenuItem],
  );

  const openLink = useCallback(
    async (key: string) => {
      if (key === LOGOUT_KEY) {
        await HttpUtil.post('/logout');
        window.location.href = window.X_UI_BASE_PATH || '/';
        return;
      }
      navigate(key);
    },
    [navigate],
  );

  const onMenuClick = useCallback<NonNullable<MenuProps['onClick']>>(
    ({ key }) => {
      openLink(String(key));
    },
    [openLink],
  );

  const cycleTheme = useCallback(
    (id: string) => {
      pauseAnimationsUntilLeave(id);
      advanceTheme();
    },
    [advanceTheme],
  );

  const themeLabel = `${t('menu.theme')}: ${t(themeModeKey(themeMode, isUltra))}`;
  const toggleLabel = visualExpanded ? t('menu.collapseSidebar') : t('menu.expandSidebar');

  return (
    <div
      ref={rootRef}
      className={`ant-sidebar sb-band-${band}${visualExpanded ? ' sb-expanded' : ' sb-rail'}${band === 'medium' && overlayOpen ? ' sb-overlay' : ''}`}
      style={railStyle}
    >
      <Layout.Sider
        theme={currentTheme}
        width={SIDER_WIDTH}
        collapsedWidth={RAIL_WIDTH}
        collapsed={railCollapsed}
      >
        <div className="sider-brand">
          <div className="brand-block">
            <img className="brand-mark" src={pwLogoSidebar} alt="" aria-hidden />
            {!railCollapsed && <span className="brand-text">PW-Panel</span>}
          </div>
          {!railCollapsed && (
            <div className="brand-actions">
              <ThemeCycleButton
                id="theme-cycle"
                mode={themeMode}
                isDark={isDark}
                isUltra={isUltra}
                onCycle={() => cycleTheme('theme-cycle')}
                ariaLabel={themeLabel}
              />
              <button
                type="button"
                className="sidebar-toggle"
                aria-label={toggleLabel}
                aria-expanded={visualExpanded}
                title={toggleLabel}
                onClick={toggleSidebar}
              >
                <MenuFoldOutlined aria-hidden className="sidebar-toggle-icon" />
              </button>
            </div>
          )}
        </div>
        {railCollapsed && band !== 'phone' && (
          <button
            type="button"
            className="sidebar-toggle sidebar-toggle-rail"
            aria-label={toggleLabel}
            aria-expanded={visualExpanded}
            title={toggleLabel}
            onClick={toggleSidebar}
          >
            <MenuUnfoldOutlined aria-hidden className="sidebar-toggle-icon" />
          </button>
        )}
        <Tooltip
          title={
            railCollapsed ? t('commandPalette.title') || 'Command Palette (Ctrl + K)' : undefined
          }
          placement="right"
        >
          <button
            type="button"
            className={`sidebar-command-trigger${railCollapsed ? ' collapsed' : ''}`}
            onClick={openCommandPalette}
            aria-label={t('commandPalette.title') || 'Command Palette (Ctrl + K)'}
          >
            <span className="sidebar-command-left">
              <SearchOutlined aria-hidden className="sidebar-command-icon" />
              <span className="sidebar-command-text">
                {t('commandPalette.search') || 'Search...'}
              </span>
            </span>
            <span className="sidebar-command-kbd">
              <span className="kbd-cmd">{SHORTCUT_MODIFIER}</span>
              <span className="kbd-key">K</span>
            </span>
          </button>
        </Tooltip>
        <Menu
          theme={currentTheme}
          mode="inline"
          selectedKeys={[selectedKey]}
          openKeys={railCollapsed ? undefined : openKeys}
          onOpenChange={(keys) => setOpenKeys(keys as string[])}
          className="sider-nav"
          items={groupedNavItems}
          onClick={onMenuClick}
        />
        <Menu
          theme={currentTheme}
          mode="inline"
          selectedKeys={[selectedKey]}
          className="sider-utility"
          items={utilMenuItems}
          onClick={onMenuClick}
        />
        <div className="sider-footer">
          <VersionBadge version={panelVersion} collapsed={railCollapsed} />
        </div>
        {band !== 'phone' && (
          <button
            type="button"
            className="sidebar-rail-strip"
            aria-hidden="true"
            tabIndex={-1}
            onClick={toggleSidebar}
          />
        )}
      </Layout.Sider>

      <Drawer
        placement="left"
        closable={false}
        open={drawerOpen}
        rootClassName={currentTheme}
        size="min(82vw, 288px)"
        styles={{
          wrapper: { padding: 0 },
          body: { padding: 0, display: 'flex', flexDirection: 'column', height: '100%' },
          header: { display: 'none' },
        }}
        onClose={() => setDrawerOpen(false)}
      >
        <div className="drawer-header">
          <div className="brand-block">
            <img className="brand-mark" src={pwLogoSidebar} alt="" aria-hidden />
            <span className="drawer-brand">PW-Panel</span>
          </div>
          <div className="drawer-header-actions">
            <ThemeCycleButton
              id="theme-cycle-drawer"
              mode={themeMode}
              isDark={isDark}
              isUltra={isUltra}
              onCycle={() => cycleTheme('theme-cycle-drawer')}
              ariaLabel={themeLabel}
            />
            <button
              className="drawer-close"
              type="button"
              aria-label={t('close')}
              onClick={() => setDrawerOpen(false)}
            >
              <CloseOutlined aria-hidden />
            </button>
          </div>
        </div>
        <button
          type="button"
          className="sidebar-command-trigger"
          onClick={() => {
            setDrawerOpen(false);
            openCommandPalette();
          }}
          aria-label={t('commandPalette.title') || 'Command Palette (Ctrl + K)'}
          style={{ margin: '8px 12px 4px', width: 'calc(100% - 24px)' }}
        >
          <span style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <SearchOutlined aria-hidden className="sidebar-command-icon" />
            <span>{t('commandPalette.search') || 'Search...'}</span>
          </span>
          <span className="sidebar-command-kbd">
            <span className="kbd-cmd">{SHORTCUT_MODIFIER}</span>
            <span className="kbd-key">K</span>
          </span>
        </button>
        <Menu
          theme={currentTheme}
          mode="inline"
          selectedKeys={[selectedKey]}
          openKeys={openKeys}
          onOpenChange={(keys) => setOpenKeys(keys as string[])}
          className="drawer-menu drawer-nav"
          items={groupedNavItems}
          onClick={(info) => {
            onMenuClick(info);
            setDrawerOpen(false);
          }}
        />
        <Menu
          theme={currentTheme}
          mode="inline"
          selectedKeys={[selectedKey]}
          className="drawer-menu drawer-utility"
          items={utilMenuItems}
          onClick={(info) => {
            onMenuClick(info);
            setDrawerOpen(false);
          }}
        />
        <div className="drawer-footer">
          <VersionBadge version={panelVersion} />
        </div>
      </Drawer>

      {!drawerOpen && (
        <button
          className="drawer-handle"
          type="button"
          aria-label={t('menu.openMenu')}
          onClick={() => setDrawerOpen(true)}
        >
          <MenuOutlined aria-hidden />
        </button>
      )}
    </div>
  );
}
