import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Button,
  Card,
  Checkbox,
  ConfigProvider,
  Dropdown,
  Form,
  Input,
  Layout,
  Modal,
  Select,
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
}

interface ProfileRow {
  id: number;
  name: string;
  permissions: string[];
  clientScope: string;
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

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [a, p, perms] = await Promise.all([
        HttpUtil.get<AdminRow[]>('/panel/api/admins/list'),
        HttpUtil.get<ProfileRow[]>('/panel/api/admins/profiles/list'),
        HttpUtil.get<string[]>('/panel/api/admins/permissions'),
      ]);
      if (a?.success && a.obj) setAdmins(a.obj);
      if (p?.success && p.obj) setProfiles(p.obj);
      if (perms?.success && perms.obj) setAllPerms(perms.obj);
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
      row ?? {
        username: '',
        password: '',
        nickname: '',
        permissions: [],
        profileId: 0,
        clientScope: 'all',
        enable: true,
        isReseller: false,
      },
    );
  };

  const saveAdmin = async () => {
    const v = await adminForm.validateFields();
    const path = adminModal ? `/panel/api/admins/update/${adminModal.id}` : '/panel/api/admins/add';
    const msg = await HttpUtil.post(path, v);
    if (msg?.success) {
      message.success(t('pages.admins.saved'));
      setAdminModal(undefined);
      void load();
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
                <Table<AdminRow>
                  rowKey="id"
                  dataSource={filteredAdmins}
                  loading={loading}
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
                      title: t('pages.admins.enabled'),
                      render: (_, r) =>
                        r.enable ? (
                          <Tag color="green">{t('pages.admins.on')}</Tag>
                        ) : (
                          <Tag color="red">{t('pages.admins.off')}</Tag>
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
                      <Form.Item name="clientScope" label={t('pages.admins.clientScope')}>
                        <Select
                          options={[
                            { value: 'all', label: t('pages.admins.scopeAll') },
                            { value: 'own', label: t('pages.admins.scopeOwn') },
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
                  </div>
                ),
              },
              {
                key: 'permissions',
                label: t('pages.admins.permissions'),
                forceRender: true,
                children: <div className="mgmt-section">{permField}</div>,
              },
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
