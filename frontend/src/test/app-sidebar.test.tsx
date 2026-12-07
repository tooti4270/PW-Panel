import { act, fireEvent, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { afterEach, expect, test, vi } from 'vitest';

import AppSidebar from '@/layouts/AppSidebar';
import { renderWithProviders } from './test-utils';

vi.mock('@/api/queries/useAllSettings', () => ({
  useAllSettings: () => ({ allSetting: {} }),
}));

afterEach(() => {
  localStorage.clear();
});

// rc-menu registers its items in a microtask after render; settle it inside act().
// The stubbed matchMedia in the component setup reports no match for every
// query, so the sidebar always lands in the wide band here, where the
// stored manual preference rules.
async function renderSidebar() {
  const view = renderWithProviders(
    <MemoryRouter>
      <AppSidebar />
    </MemoryRouter>,
  );
  await act(async () => {});
  return view;
}

test('starts expanded by default and collapses to the rail from the header toggle', async () => {
  const view = await renderSidebar();
  const sidebar = view.container.querySelector('.ant-layout-sider');
  const sidebarRoot = view.container.querySelector('.ant-sidebar');

  expect(sidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(false);
  expect(sidebarRoot?.getAttribute('style')).toContain('--sider-rail: 256px');

  fireEvent.click(screen.getByRole('button', { name: 'Collapse sidebar' }));

  expect(sidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(true);
  expect(sidebarRoot?.getAttribute('style')).toContain('--sider-rail: 64px');
  expect(localStorage.getItem('sidebar-mode')).toBe('rail');
});

test('restores the collapsed choice after a remount', async () => {
  const first = await renderSidebar();
  fireEvent.click(screen.getByRole('button', { name: 'Collapse sidebar' }));
  first.unmount();

  const second = await renderSidebar();
  const restoredSidebar = second.container.querySelector('.ant-layout-sider');
  const restoredRoot = second.container.querySelector('.ant-sidebar');

  expect(restoredSidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(true);
  expect(restoredRoot?.getAttribute('style')).toContain('--sider-rail: 64px');
  expect(screen.getByRole('button', { name: 'Expand sidebar' })).not.toBeNull();
});

test('expands again from the rail toggle and persists the choice', async () => {
  localStorage.setItem('sidebar-mode', 'rail');
  const view = await renderSidebar();
  const sidebar = view.container.querySelector('.ant-layout-sider');

  expect(sidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(true);

  fireEvent.click(screen.getByRole('button', { name: 'Expand sidebar' }));

  expect(sidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(false);
  expect(localStorage.getItem('sidebar-mode')).toBe('expanded');
});

test('migrates the legacy pin preference into the sidebar mode', async () => {
  localStorage.setItem('sidebar-pinned', 'false');
  const view = await renderSidebar();
  const sidebar = view.container.querySelector('.ant-layout-sider');
  expect(sidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(true);
});

test('groups the nav in Rebecca order: overview, then access, then platform', async () => {
  const view = await renderSidebar();
  const nav = view.container.querySelector('.sider-nav');
  const text = nav?.textContent ?? '';

  // Group labels, in order.
  const overview = text.indexOf('Overview');
  const access = text.indexOf('Access');
  const platform = text.indexOf('Platform');
  expect(overview).toBeGreaterThanOrEqual(0);
  expect(access).toBeGreaterThan(overview);
  expect(platform).toBeGreaterThan(access);

  // Rebecca's sequence inside the groups: Clients closes the overview
  // group; Admins opens access before Hosts/Nodes/Services; Settings
  // opens platform and the Guide closes the whole menu.
  const sequence = [
    'Clients',
    'Admins',
    'Hosts',
    'Nodes',
    'Services',
    'Panel Settings',
    'Core Settings',
    'Xray Configs',
    'Guide',
  ];
  const positions = sequence.map((label) => text.indexOf(label));
  positions.forEach((pos) => expect(pos).toBeGreaterThanOrEqual(0));
  expect([...positions].sort((a, b) => a - b)).toEqual(positions);
});

test('labels the palette shortcut with the modifier the platform actually uses', async () => {
  const view = await renderSidebar();
  const chip = view.container.querySelector('.sidebar-command-kbd');
  expect(chip?.textContent).toBe('CtrlK');
});
