import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Card,
  Checkbox,
  ConfigProvider,
  Dropdown,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  message,
} from 'antd';
import {
  KeyOutlined,
  MoreOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
  TeamOutlined,
} from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import { HttpUtil } from '@/utils';

import MyApiKeys from '../settings/MyApiKeys';
import '../management.css';

// §7a Admins + permission profiles (super-admin only surface; the API 404s
// it for everyone else). Layout mirrors Rebecca's admins management:
// page header + summary band + table card with search/filters toolbar,
// and a legacy-Rebecca style dialog (icon-tile header, tabbed sections).

interface AdminRow {
  id: number;
  username: string;
  nickname: string;
  isSuperAdmin: boolean;
  isReseller: boolean;
  enable: boolean;
  profileId: number;
  permissions: string[];
  clientScope: string;
  expireAt?: number;
  usersLimit?: number;
  dataLimitBytes?: number;
  trafficLimitMode?: string;
  disabledReason?: string;
  autoDisabled?: boolean;
  userCount?: number;
  usedBytes?: number;
  createdBytes?: number;
}

// One group assignment of the edited admin (services-page data, wave-1
// item 14: per-group limits editable from inside the admin dialog too).
interface GroupAssignmentRow {
  groupId: number;
  groupName: string;
  userId: number;
  dataLimit: number;
  usersLimit: number;
  trafficLimitMode: string;
  showUserTraffic: boolean;
  usageCoefficient: number | null;
  deleteUserUsageLimitEnabled: boolean;
  deleteUserUsageLimit: number;
}

const GB = 1024 * 1024 * 1024;
const fmtGB = (bytes: number) => `${(bytes / GB).toFixed(2)} GB`;

interface ProfileRow {
  id: number;
  name: string;
  permissions: string[];
  clientScope: string;
}

function GroupLimitRow({
  row,
  onSave,
}: {
  row: GroupAssignmentRow;
  onSave: (patch: Partial<GroupAssignmentRow>) => void;
}) {
  const { t } = useTranslation();
  const [usersLimit, setUsersLimit] = useState(row.usersLimit);
  const [dataLimitGB, setDataLimitGB] = useState(row.dataLimit / GB);
  const [mode, setMode] = useState(row.trafficLimitMode);
  return (
    <Space wrap style={{ display: 'flex', marginBottom: 10 }} align="center">
      <span style={{ minWidth: 140 }}>
        <strong>{row.groupName}</strong>
      </span>
      <InputNumber
        aria-label={t('pages.admins.usersLimit')}
        min={0}
        value={usersLimit}
        onChange={(v) => setUsersLimit(v ?? 0)}
        placeholder={t('pages.admins.usersLimit')}
      />
      <InputNumber
        aria-label={t('pages.admins.dataLimitGB')}
        min={0}
        value={dataLimitGB}
        onChange={(v) => setDataLimitGB(v ?? 0)}
        placeholder={t('pages.admins.dataLimitGB')}
      />
      <Select
        aria-label={t('pages.admins.trafficMode')}
        value={mode}
        onChange={setMode}
        style={{ width: 170 }}
        options={[
          { value: 'used', label: t('pages.admins.modeUsed') },
          { value: 'created', label: t('pages.admins.modeCreated') },
        ]}
      />
      <Button
        onClick={() =>
          onSave({
            usersLimit,
            dataLimit: Math.round(dataLimitGB * GB),
            trafficLimitMode: mode,
          })
        }
      >
        {t('pages.resellers.save')}
      </Button>
    </Space>
  );
}

type RoleFilter = 'all' | 'super' | 'reseller' | 'standard';
type StatusFilter = 'all' | 'enabled' | 'disabled';

function roleOf(r: AdminRow): Exclude<RoleFilter, 'all'> {
  if (r.isSuperAdmin) return 'super';
  if (r.isReseller) return 'reseller';
  return 'standard';
}

export default function AdminsPage() {
  const [keysOf, setKeysOf] = useState<AdminRow | null>(null);
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const [modal, modalContextHolder] = Modal.useModal();
  const [admins, setAdmins] = useState<AdminRow[]>([]);
  const [profiles, setProfiles] = useState<ProfileRow[]>([]);
  const [allPerms, setAllPerms] = useState<string[]>([]);
  const [loading, setLoading] = useState(false);
  const [adminModal, setAdminModal] = useState<AdminRow | null | undefined>(undefined);
  const [profileModal, setProfileModal] = useState<ProfileRow | null | undefined>(undefined);
  const [query, setQuery] = useState('');
  const [roleFilter, setRoleFilter] = useState<RoleFilter>('all');
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');
  const [profileQuery, setProfileQuery] = useState('');
  const [adminForm] = Form.useForm();
  const [profileForm] = Form.useForm();
  const [selectedIds, setSelectedIds] = useState<number[]>([]);
  const [groupAssignments, setGroupAssignments] = useState<GroupAssignmentRow[]>([]);
  const watchedProfileId = Form.useWatch('profileId', adminForm) as number | undefined;

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [a, p, perms, groups] = await Promise.all([
        HttpUtil.get<AdminRow[]>('/panel/api/admins/list'),
        HttpUtil.get<ProfileRow[]>('/panel/api/admins/profiles/list'),
        HttpUtil.get<string[]>('/panel/api/admins/permissions'),
        HttpUtil.get<Array<Record<string, unknown>>>('/panel/api/groups/list', undefined, {
          silent: true,
        }),
      ]);
      if (a?.success && a.obj) setAdmins(a.obj);
      if (p?.success && p.obj) setProfiles(p.obj);
      if (perms?.success && perms.obj) setAllPerms(perms.obj);
      if (groups?.success && groups.obj) {
        const flat: GroupAssignmentRow[] = [];
        for (const v of groups.obj) {
          const g = v.group as { id: number; name: string };
          const assigns = (v.assignments ?? []) as Array<Record<string, unknown>>;
          for (const as of assigns) {
            flat.push({
              groupId: g.id,
              groupName: g.name,
              userId: Number(as.userId),
              dataLimit: Number(as.dataLimit ?? 0),
              usersLimit: Number(as.usersLimit ?? 0),
              trafficLimitMode: String(as.trafficLimitMode ?? 'used'),
              showUserTraffic: !!as.showUserTraffic,
              usageCoefficient: (as.usageCoefficient as number | null) ?? null,
              deleteUserUsageLimitEnabled: !!as.deleteUserUsageLimitEnabled,
              deleteUserUsageLimit: Number(as.deleteUserUsageLimit ?? 0),
            });
          }
        }
        setGroupAssignments(flat);
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const openAdmin = (row: AdminRow | null) => {
    setAdminModal(row);
    adminForm.setFieldsValue(
      row
        ? {
            username: row.username,
            password: '',
            nickname: row.nickname,
            permissions: row.permissions,
            profileId: row.profileId,
            enable: row.enable,
            isReseller: row.isReseller,
            expireAt: row.expireAt
              ? new Date(row.expireAt * 1000).toISOString().slice(0, 16)
              : '',
            usersLimit: row.usersLimit ?? 0,
            dataLimitGB: (row.dataLimitBytes ?? 0) / GB,
            trafficLimitMode: row.trafficLimitMode ?? 'used',
          }
        : {
            username: '',
            password: '',
            nickname: '',
            permissions: [],
            profileId: 0,
            enable: true,
            isReseller: false,
            expireAt: '',
            usersLimit: 0,
            dataLimitGB: 0,
            trafficLimitMode: 'used',
          },
    );
  };

  const saveAdmin = async () => {
    const v = await adminForm.validateFields();
    // clientScope is NOT sent: the admin dialog's old scope field was
    // dead (the backend reads scope only from the permission profile).
    const payload = {
      username: v.username,
      password: v.password,
      nickname: v.nickname,
      permissions: v.permissions ?? [],
      profileId: v.profileId ?? 0,
      isReseller: !!v.isReseller,
      enable: v.enable,
      expireAt: v.expireAt ? Math.floor(new Date(v.expireAt).getTime() / 1000) : 0,
      usersLimit: v.usersLimit ?? 0,
      dataLimitBytes: Math.round((v.dataLimitGB ?? 0) * GB),
      trafficLimitMode: v.trafficLimitMode ?? 'used',
    };
    const path = adminModal ? `/panel/api/admins/update/${adminModal.id}` : '/panel/api/admins/add';
    const msg = await HttpUtil.post(path, payload);
    if (msg?.success) {
      message.success(t('pages.admins.saved'));
      setAdminModal(undefined);
      void load();
    }
  };

  const bulk = async (kind: 'enable' | 'disable' | 'delete') => {
    const msg = await HttpUtil.post(`/panel/api/admins/bulk/${kind}`, { ids: selectedIds });
    if (msg?.success) {
      message.success(t('pages.admins.saved'));
      setSelectedIds([]);
      void load();
    }
  };

  const saveGroupLimits = async (row: GroupAssignmentRow, patch: Partial<GroupAssignmentRow>) => {
    const next = { ...row, ...patch };
    const msg = await HttpUtil.post(`/panel/api/groups/admins/${next.groupId}`, {
      userId: next.userId,
      dataLimit: next.dataLimit,
      usersLimit: next.usersLimit,
      trafficLimitMode: next.trafficLimitMode,
      showUserTraffic: next.showUserTraffic,
      usageCoefficient: next.usageCoefficient == null ? '' : String(next.usageCoefficient),
      deleteUserUsageLimitEnabled: next.deleteUserUsageLimitEnabled,
      deleteUserUsageLimit: next.deleteUserUsageLimit,
    });
    if (msg?.success) {
      message.success(t('pages.admins.saved'));
      setGroupAssignments((prev) =>
        prev.map((r) => (r.groupId === next.groupId && r.userId === next.userId ? next : r)),
      );
    }
  };

  const openProfile = (row: ProfileRow | null) => {
    setProfileModal(row);
    profileForm.setFieldsValue(row ?? { name: '', permissions: [], clientScope: 'all' });
  };

  const saveProfile = async () => {
    const v = await profileForm.validateFields();
    const path = profileModal
      ? `/panel/api/admins/profiles/update/${profileModal.id}`
      : '/panel/api/admins/profiles/add';
    const msg = await HttpUtil.post(path, v);
    if (msg?.success) {
      message.success(t('pages.admins.saved'));
      setProfileModal(undefined);
      void load();
    }
  };

  const confirmDeleteAdmin = (r: AdminRow) => {
    modal.confirm({
      title: t('pages.admins.confirmDelete'),
      okText: t('pages.admins.delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        await HttpUtil.post(`/panel/api/admins/del/${r.id}`);
        void load();
      },
    });
  };

  const confirmDeleteProfile = (r: ProfileRow) => {
    modal.confirm({
      title: t('pages.admins.confirmDelete'),
      okText: t('pages.admins.delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        await HttpUtil.post(`/panel/api/admins/profiles/del/${r.id}`);
        void load();
      },
    });
  };

  const filteredAdmins = useMemo(() => {
    const q = query.trim().toLowerCase();
    return admins.filter((r) => {
      if (roleFilter !== 'all' && roleOf(r) !== roleFilter) return false;
      if (statusFilter === 'enabled' && !r.enable) return false;
      if (statusFilter === 'disabled' && r.enable) return false;
      if (!q) return true;
      return (
        r.username.toLowerCase().includes(q) || (r.nickname || '').toLowerCase().includes(q)
      );
    });
  }, [admins, query, roleFilter, statusFilter]);

  const filteredProfiles = useMemo(() => {
    const q = profileQuery.trim().toLowerCase();
    if (!q) return profiles;
    return profiles.filter((p) => p.name.toLowerCase().includes(q));
  }, [profiles, profileQuery]);

  const summary = useMemo(
    () => ({
      total: admins.length,
      superAdmins: admins.filter((r) => r.isSuperAdmin).length,
      resellers: admins.filter((r) => r.isReseller).length,
      disabled: admins.filter((r) => !r.enable).length,
    }),
    [admins],
  );

  const scopeLabel = (scope: string) =>
    scope === 'own' ? t('pages.admins.scopeOwn') : t('pages.admins.scopeAll');

  const permField = (
    <Form.Item name="permissions" label={t('pages.admins.permissions')}>
      <Checkbox.Group
        options={allPerms.map((p) => ({ label: t(`pages.admins.perm.${p}`, p), value: p }))}
      />
    </Form.Item>
  );

  const dialogHeader = (title: string, subtitle?: string) => (
    <span className="mgmt-dialog-header">
      <span className="mgmt-dialog-icon">
        <SafetyCertificateOutlined aria-hidden />
      </span>
      <span className="mgmt-dialog-titles">
        <span className="mgmt-dialog-title">{title}</span>
        {subtitle ? <span className="mgmt-dialog-subtitle">{subtitle}</span> : null}
      </span>
    </span>
  );

  const pageClass = `admins-page mgmt-page ${isDark ? 'is-dark' : ''} ${isUltra ? 'is-ultra' : ''}`.trim();

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {modalContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content className="content-area">
            <div className="mgmt-stack">
              <div className="mgmt-head">
                <div className="mgmt-head-text">
                  <h1 className="mgmt-title">{t('pages.admins.title')}</h1>
                  <p className="mgmt-subtitle">{t('pages.admins.subtitle')}</p>
                </div>
                <div className="mgmt-head-actions">
                  <Button icon={<ReloadOutlined aria-hidden />} onClick={() => void load()}>
                    {t('refresh')}
                  </Button>
                  <Button type="primary" icon={<PlusOutlined aria-hidden />} onClick={() => openAdmin(null)}>
                    {t('pages.admins.addAdmin')}
                  </Button>
                </div>
              </div>

              <Card size="small" styles={{ body: { padding: 0 } }}>
                <div className="mgmt-summary">
                  <div className="mgmt-summary-cell">
                    <div className="mgmt-summary-label">{t('pages.admins.total')}</div>
                    <div className="mgmt-summary-value">{summary.total.toLocaleString()}</div>
                  </div>
                  <div className="mgmt-summary-cell">
                    <div className="mgmt-summary-label">{t('pages.admins.superAdmin')}</div>
                    <div className="mgmt-summary-value">{summary.superAdmins.toLocaleString()}</div>
                  </div>
                  <div className="mgmt-summary-cell">
                    <div className="mgmt-summary-label">{t('pages.admins.reseller')}</div>
                    <div className="mgmt-summary-value">{summary.resellers.toLocaleString()}</div>
                  </div>
                  <div className="mgmt-summary-cell">
                    <div className="mgmt-summary-label">{t('disabled')}</div>
                    <div className="mgmt-summary-value">{summary.disabled.toLocaleString()}</div>
                  </div>
                </div>
              </Card>

              <Card size="small" className="mgmt-card" styles={{ body: { padding: 0 } }}>
                <div className="mgmt-toolbar">
                  <div className="mgmt-toolbar-group">
                    <span className="mgmt-toolbar-title">
                      <TeamOutlined aria-hidden /> {t('pages.admins.title')}
                    </span>
                    <Input
                      className="mgmt-search"
                      allowClear
                      aria-label={t('pages.admins.searchAdmins')}
                      prefix={<SearchOutlined aria-hidden />}
                      placeholder={t('pages.admins.searchAdmins')}
                      value={query}
                      onChange={(e) => setQuery(e.target.value)}
                    />
                    <Select<RoleFilter>
                      aria-label={t('pages.admins.allRoles')}
                      value={roleFilter}
                      onChange={setRoleFilter}
                      style={{ width: 150 }}
                      options={[
                        { value: 'all', label: t('pages.admins.allRoles') },
                        { value: 'super', label: t('pages.admins.superAdmin') },
                        { value: 'reseller', label: t('pages.admins.reseller') },
                        { value: 'standard', label: t('pages.admins.standard') },
                      ]}
                    />
                    <Select<StatusFilter>
                      aria-label={t('pages.admins.allStatuses')}
                      value={statusFilter}
                      onChange={setStatusFilter}
                      style={{ width: 150 }}
                      options={[
                        { value: 'all', label: t('pages.admins.allStatuses') },
                        { value: 'enabled', label: t('enabled') },
                        { value: 'disabled', label: t('disabled') },
                      ]}
                    />
                  </div>
                  <span className="mgmt-showing">
                    {filteredAdmins.length.toLocaleString()} / {admins.length.toLocaleString()}
                  </span>
                </div>
                {selectedIds.length > 0 && (
                  <div className="mgmt-toolbar">
                    <Space wrap>
                      <span>
                        {selectedIds.length.toLocaleString()} {t('pages.admins.selected')}
                      </span>
                      <Button size="small" onClick={() => void bulk('enable')}>
                        {t('pages.admins.bulkEnable')}
                      </Button>
                      <Button size="small" onClick={() => void bulk('disable')}>
                        {t('pages.admins.bulkDisable')}
                      </Button>
                      <Popconfirm
                        title={t('pages.admins.confirmDelete')}
                        onConfirm={() => void bulk('delete')}
                      >
                        <Button size="small" danger>
                          {t('pages.admins.bulkDelete')}
                        </Button>
                      </Popconfirm>
                      <Button size="small" type="text" onClick={() => setSelectedIds([])}>
                        {t('cancel')}
                      </Button>
                    </Space>
                  </div>
                )}
                <Table<AdminRow>
                  rowKey="id"
                  dataSource={filteredAdmins}
                  loading={loading}
                  rowSelection={{
                    selectedRowKeys: selectedIds,
                    onChange: (keys) => setSelectedIds(keys as number[]),
                    getCheckboxProps: (r) => ({ disabled: r.isSuperAdmin }),
                  }}
                  pagination={{
                    pageSize: 20,
                    pageSizeOptions: [20, 50, 100],
                    showSizeChanger: true,
                  }}
                  scroll={{ x: 'max-content' }}
                  columns={[
                    {
                      title: t('pages.admins.username'),
                      render: (_, r) => (
                        <span className="mgmt-user-cell">
                          <span className="mgmt-user-name">{r.username}</span>
                          {r.nickname ? <span className="mgmt-user-sub">{r.nickname}</span> : null}
                        </span>
                      ),
                    },
                    {
                      title: t('pages.admins.role'),
                      render: (_, r) => (
                        <>
                          {r.isSuperAdmin && <Tag color="gold">{t('pages.admins.superAdmin')}</Tag>}
                          {r.isReseller && <Tag color="blue">{t('pages.admins.reseller')}</Tag>}
                          {!r.isSuperAdmin && !r.isReseller && <Tag>{t('pages.admins.admin')}</Tag>}
                        </>
                      ),
                    },
                    {
                      title: t('pages.admins.profile'),
                      render: (_, r) => profiles.find((p) => p.id === r.profileId)?.name ?? '—',
                    },
                    {
                      title: t('pages.admins.clientScope'),
                      render: (_, r) => scopeLabel(r.clientScope),
                    },
                    {
                      title: t('pages.admins.permissions'),
                      render: (_, r) => (r.permissions?.length ?? 0).toLocaleString(),
                    },
                    {
                      title: t('pages.admins.users'),
                      render: (_, r) =>
                        r.isSuperAdmin
                          ? '—'
                          : `${(r.userCount ?? 0).toLocaleString()}${r.usersLimit ? ` / ${r.usersLimit.toLocaleString()}` : ''}`,
                    },
                    {
                      title: t('pages.admins.usage'),
                      render: (_, r) => {
                        if (r.isSuperAdmin) return '—';
                        const counter =
                          r.trafficLimitMode === 'created' ? (r.createdBytes ?? 0) : (r.usedBytes ?? 0);
                        return `${fmtGB(counter)}${r.dataLimitBytes ? ` / ${fmtGB(r.dataLimitBytes)}` : ''}`;
                      },
                    },
                    {
                      title: t('pages.admins.expires'),
                      render: (_, r) =>
                        r.expireAt
                          ? new Date(r.expireAt * 1000).toLocaleDateString()
                          : t('pages.admins.never'),
                    },
                    {
                      title: t('pages.admins.enabled'),
                      render: (_, r) => (
                        <>
                          {r.enable ? (
                            <Tag color="green">{t('pages.admins.on')}</Tag>
                          ) : (
                            <Tag color="red">{t('pages.admins.off')}</Tag>
                          )}
                          {r.disabledReason ? (
                            <Tag color="orange">
                              {t('pages.admins.disabledReason')}:{' '}
                              {t(
                                `pages.admins.reason${r.disabledReason.replace(/(^|_)(\w)/g, (_m, _u, c: string) => c.toUpperCase())}`,
                                r.disabledReason,
                              )}
                            </Tag>
                          ) : null}
                        </>
                      ),
                    },
                    {
                      title: '',
                      width: 56,
                      render: (_, r) => (
                        <Dropdown
                          trigger={['click']}
                          menu={{
                            items: [
                              {
                                key: 'edit',
                                label: t('pages.admins.edit'),
                                onClick: () => openAdmin(r),
                              },
                              {
                                key: 'keys',
                                label: t('pages.admins.apiKeys'),
                                icon: <KeyOutlined aria-hidden />,
                                onClick: () => setKeysOf(r),
                              },
                              ...(!r.isSuperAdmin
                                ? [
                                    {
                                      key: 'delete',
                                      label: t('pages.admins.delete'),
                                      danger: true,
                                      onClick: () => confirmDeleteAdmin(r),
                                    },
                                  ]
                                : []),
                            ],
                          }}
                        >
                          <Button
                            type="text"
                            size="small"
                            icon={<MoreOutlined aria-hidden />}
                            aria-label={t('more')}
                          />
                        </Dropdown>
                      ),
                    },
                  ]}
                />
              </Card>

              <Card size="small" className="mgmt-card" styles={{ body: { padding: 0 } }}>
                <div className="mgmt-toolbar">
                  <div className="mgmt-toolbar-group">
                    <span className="mgmt-toolbar-title">
                      <SafetyCertificateOutlined aria-hidden /> {t('pages.admins.profiles')}
                    </span>
                    <Input
                      className="mgmt-search"
                      allowClear
                      aria-label={t('pages.admins.searchProfiles')}
                      prefix={<SearchOutlined aria-hidden />}
                      placeholder={t('pages.admins.searchProfiles')}
                      value={profileQuery}
                      onChange={(e) => setProfileQuery(e.target.value)}
                    />
                  </div>
                  <Button icon={<PlusOutlined aria-hidden />} onClick={() => openProfile(null)}>
                    {t('pages.admins.addProfile')}
                  </Button>
                </div>
                <Table<ProfileRow>
                  rowKey="id"
                  dataSource={filteredProfiles}
                  loading={loading}
                  pagination={{
                    pageSize: 20,
                    pageSizeOptions: [20, 50, 100],
                    showSizeChanger: true,
                  }}
                  scroll={{ x: 'max-content' }}
                  columns={[
                    { title: t('pages.admins.profileName'), dataIndex: 'name' },
                    {
                      title: t('pages.admins.permissions'),
                      render: (_, r) =>
                        r.permissions.map((p) => (
                          <Tag key={p}>{t(`pages.admins.perm.${p}`, p)}</Tag>
                        )),
                    },
                    {
                      title: t('pages.admins.clientScope'),
                      render: (_, r) => scopeLabel(r.clientScope),
                    },
                    {
                      title: '',
                      width: 56,
                      render: (_, r) => (
                        <Dropdown
                          trigger={['click']}
                          menu={{
                            items: [
                              {
                                key: 'edit',
                                label: t('pages.admins.edit'),
                                onClick: () => openProfile(r),
                              },
                              {
                                key: 'delete',
                                label: t('pages.admins.delete'),
                                danger: true,
                                onClick: () => confirmDeleteProfile(r),
                              },
                            ],
                          }}
                        >
                          <Button
                            type="text"
                            size="small"
                            icon={<MoreOutlined aria-hidden />}
                            aria-label={t('more')}
                          />
                        </Dropdown>
                      ),
                    },
                  ]}
                />
              </Card>
            </div>
          </Layout.Content>
        </Layout>
      </Layout>

      <Modal
        open={adminModal !== undefined}
        title={dialogHeader(
          adminModal ? t('pages.admins.editAdmin') : t('pages.admins.addAdmin'),
          adminModal?.username,
        )}
        onCancel={() => setAdminModal(undefined)}
        onOk={() => void saveAdmin()}
        width={720}
        destroyOnClose
      >
        <Form form={adminForm} layout="vertical">
          <Tabs
            items={[
              {
                key: 'details',
                label: t('pages.admins.details'),
                forceRender: true,
                children: (
                  <div className="mgmt-section">
                    <div className="mgmt-form-grid">
                      <Form.Item
                        name="username"
                        label={t('pages.admins.username')}
                        rules={[{ required: !adminModal }]}
                      >
                        <Input />
                      </Form.Item>
                      <Form.Item name="password" label={t('pages.admins.password')}>
                        <Input.Password />
                      </Form.Item>
                      <Form.Item name="nickname" label={t('pages.admins.nickname')}>
                        <Input />
                      </Form.Item>
                      <Form.Item name="profileId" label={t('pages.admins.profile')}>
                        <Select
                          options={[
                            { value: 0, label: '—' },
                            ...profiles.map((p) => ({ value: p.id, label: p.name })),
                          ]}
                        />
                      </Form.Item>
                      <Form.Item
                        name="isReseller"
                        label={t('pages.admins.reseller')}
                        valuePropName="checked"
                      >
                        <Switch />
                      </Form.Item>
                      <Form.Item
                        name="enable"
                        label={t('pages.admins.enabled')}
                        valuePropName="checked"
                      >
                        <Switch />
                      </Form.Item>
                    </div>
                    {(watchedProfileId ?? 0) > 0 && (
                      <Alert
                        type="info"
                        showIcon
                        style={{ marginTop: 12 }}
                        message={t('pages.admins.profileOverrides')}
                      />
                    )}
                  </div>
                ),
              },
              {
                key: 'lifecycle',
                label: t('pages.admins.lifecycle'),
                forceRender: true,
                children: (
                  <div className="mgmt-section">
                    <div className="mgmt-form-grid">
                      <Form.Item name="expireAt" label={t('pages.admins.expiry')}>
                        <Input type="datetime-local" />
                      </Form.Item>
                      <Form.Item name="usersLimit" label={t('pages.admins.usersLimit')}>
                        <InputNumber min={0} style={{ width: '100%' }} />
                      </Form.Item>
                      <Form.Item name="dataLimitGB" label={t('pages.admins.dataLimitGB')}>
                        <InputNumber min={0} style={{ width: '100%' }} />
                      </Form.Item>
                      <Form.Item name="trafficLimitMode" label={t('pages.admins.trafficMode')}>
                        <Select
                          options={[
                            { value: 'used', label: t('pages.admins.modeUsed') },
                            { value: 'created', label: t('pages.admins.modeCreated') },
                          ]}
                        />
                      </Form.Item>
                    </div>
                  </div>
                ),
              },
              {
                key: 'permissions',
                label: t('pages.admins.permissions'),
                forceRender: true,
                disabled: (watchedProfileId ?? 0) > 0,
                children: (
                  <div className="mgmt-section">
                    {(watchedProfileId ?? 0) > 0 ? (
                      <Alert
                        type="info"
                        showIcon
                        message={t('pages.admins.profileOverrides')}
                      />
                    ) : (
                      permField
                    )}
                  </div>
                ),
              },
              ...(adminModal
                ? [
                    {
                      key: 'groups',
                      label: t('pages.admins.groupLimits'),
                      children: (
                        <div className="mgmt-section">
                          <p>{t('pages.admins.groupLimitsNote')}</p>
                          {groupAssignments.filter((g) => g.userId === adminModal.id).length ===
                          0 ? (
                            <p>{t('pages.admins.noGroups')}</p>
                          ) : (
                            groupAssignments
                              .filter((g) => g.userId === adminModal.id)
                              .map((g) => (
                                <GroupLimitRow
                                  key={g.groupId}
                                  row={g}
                                  onSave={(patch) => void saveGroupLimits(g, patch)}
                                />
                              ))
                          )}
                        </div>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        </Form>
      </Modal>

      <Modal
        open={profileModal !== undefined}
        title={dialogHeader(
          profileModal ? t('pages.admins.editProfile') : t('pages.admins.addProfile'),
          profileModal?.name,
        )}
        onCancel={() => setProfileModal(undefined)}
        onOk={() => void saveProfile()}
        width={640}
        destroyOnClose
      >
        <Form form={profileForm} layout="vertical">
          <div className="mgmt-section">
            <div className="mgmt-section-title">{t('pages.admins.details')}</div>
            <Form.Item
              name="name"
              label={t('pages.admins.profileName')}
              rules={[{ required: true }]}
            >
              <Input />
            </Form.Item>
            <Form.Item name="clientScope" label={t('pages.admins.clientScope')}>
              <Select
                options={[
                  { value: 'all', label: t('pages.admins.scopeAll') },
                  { value: 'own', label: t('pages.admins.scopeOwn') },
                ]}
              />
            </Form.Item>
          </div>
          <div className="mgmt-section">
            <div className="mgmt-section-title">{t('pages.admins.permissions')}</div>
            {permField}
          </div>
        </Form>
      </Modal>

      <Modal
        open={!!keysOf}
        title={keysOf ? `${t('pages.admins.apiKeys')} — ${keysOf.username}` : t('pages.admins.apiKeys')}
        footer={null}
        width={720}
        onCancel={() => setKeysOf(null)}
      >
        {keysOf && <MyApiKeys userId={keysOf.id} />}
      </Modal>
    </ConfigProvider>
  );
}
