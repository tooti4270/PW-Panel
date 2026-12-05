import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Button,
  Checkbox,
  ConfigProvider,
  Form,
  Input,
  Layout,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import { PlusOutlined } from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import { HttpUtil } from '@/utils';

import MyApiKeys from '../settings/MyApiKeys';

// §7a Admins + permission profiles (super-admin only surface; the API 404s
// it for everyone else).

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

export default function AdminsPage() {
  const [keysOf, setKeysOf] = useState<AdminRow | null>(null);
  const { t } = useTranslation();
  const { antdThemeConfig } = useTheme();
  const [admins, setAdmins] = useState<AdminRow[]>([]);
  const [profiles, setProfiles] = useState<ProfileRow[]>([]);
  const [allPerms, setAllPerms] = useState<string[]>([]);
  const [adminModal, setAdminModal] = useState<AdminRow | null | undefined>(undefined);
  const [profileModal, setProfileModal] = useState<ProfileRow | null | undefined>(undefined);
  const [adminForm] = Form.useForm();
  const [profileForm] = Form.useForm();

  const load = useCallback(async () => {
    const [a, p, perms] = await Promise.all([
      HttpUtil.get<AdminRow[]>('/panel/api/admins/list'),
      HttpUtil.get<ProfileRow[]>('/panel/api/admins/profiles/list'),
      HttpUtil.get<string[]>('/panel/api/admins/permissions'),
    ]);
    if (a?.success && a.obj) setAdmins(a.obj);
    if (p?.success && p.obj) setProfiles(p.obj);
    if (perms?.success && perms.obj) setAllPerms(perms.obj);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const openAdmin = (row: AdminRow | null) => {
    setAdminModal(row);
    adminForm.setFieldsValue(
      row ?? { username: '', password: '', nickname: '', permissions: [], profileId: 0, enable: true, isReseller: false },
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
    const path = profileModal ? `/panel/api/admins/profiles/update/${profileModal.id}` : '/panel/api/admins/profiles/add';
    const msg = await HttpUtil.post(path, v);
    if (msg?.success) {
      message.success(t('pages.admins.saved'));
      setProfileModal(undefined);
      void load();
    }
  };

  const permField = (
    <Form.Item name="permissions" label={t('pages.admins.permissions')}>
      <Checkbox.Group options={allPerms.map((p) => ({ label: t(`pages.admins.perm.${p}`, p), value: p }))} />
    </Form.Item>
  );

  return (
    <ConfigProvider theme={antdThemeConfig}>
      <Layout>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content className="content-area">
            <Space direction="vertical" size="large" style={{ width: '100%', padding: 24 }}>
              <Space style={{ justifyContent: 'space-between', width: '100%' }}>
                <Typography.Title level={3} style={{ margin: 0 }}>
                  {t('pages.admins.title')}
                </Typography.Title>
                <Button type="primary" icon={<PlusOutlined />} onClick={() => openAdmin(null)}>
                  {t('pages.admins.addAdmin')}
                </Button>
              </Space>
              <Table<AdminRow>
                rowKey="id"
                dataSource={admins}
                pagination={false}
                columns={[
                  { title: t('pages.admins.username'), dataIndex: 'username' },
                  { title: t('pages.admins.nickname'), dataIndex: 'nickname' },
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
                  { title: t('pages.admins.clientScope'), dataIndex: 'clientScope' },
                  {
                    title: t('pages.admins.enabled'),
                    render: (_, r) => (r.enable ? <Tag color="green">{t('pages.admins.on')}</Tag> : <Tag color="red">{t('pages.admins.off')}</Tag>),
                  },
                  {
                    title: '',
                    render: (_, r) => (
                      <Space>
                        <Button size="small" onClick={() => openAdmin(r)}>
                          {t('pages.admins.edit')}
                        </Button>
                        <Button size="small" onClick={() => setKeysOf(r)}>API keys</Button>
                        {!r.isSuperAdmin && (
                          <Popconfirm title={t('pages.admins.confirmDelete')} onConfirm={async () => {
                            await HttpUtil.post(`/panel/api/admins/del/${r.id}`);
                            void load();
                          }}>
                            <Button size="small" danger>
                              {t('pages.admins.delete')}
                            </Button>
                          </Popconfirm>
                        )}
                      </Space>
                    ),
                  },
                ]}
              />

              <Space style={{ justifyContent: 'space-between', width: '100%' }}>
                <Typography.Title level={4} style={{ margin: 0 }}>
                  {t('pages.admins.profiles')}
                </Typography.Title>
                <Button icon={<PlusOutlined />} onClick={() => openProfile(null)}>
                  {t('pages.admins.addProfile')}
                </Button>
              </Space>
              <Table<ProfileRow>
                rowKey="id"
                dataSource={profiles}
                pagination={false}
                columns={[
                  { title: t('pages.admins.profileName'), dataIndex: 'name' },
                  {
                    title: t('pages.admins.permissions'),
                    render: (_, r) => r.permissions.map((p) => <Tag key={p}>{t(`pages.admins.perm.${p}`, p)}</Tag>),
                  },
                  { title: t('pages.admins.clientScope'), dataIndex: 'clientScope' },
                  {
                    title: '',
                    render: (_, r) => (
                      <Space>
                        <Button size="small" onClick={() => openProfile(r)}>
                          {t('pages.admins.edit')}
                        </Button>
                        <Popconfirm title={t('pages.admins.confirmDelete')} onConfirm={async () => {
                          await HttpUtil.post(`/panel/api/admins/profiles/del/${r.id}`);
                          void load();
                        }}>
                          <Button size="small" danger>
                            {t('pages.admins.delete')}
                          </Button>
                        </Popconfirm>
                      </Space>
                    ),
                  },
                ]}
              />
            </Space>
          </Layout.Content>
        </Layout>
      </Layout>

      <Modal
        open={adminModal !== undefined}
        title={adminModal ? t('pages.admins.editAdmin') : t('pages.admins.addAdmin')}
        onCancel={() => setAdminModal(undefined)}
        onOk={() => void saveAdmin()}
        destroyOnClose
      >
        <Form form={adminForm} layout="vertical">
          <Form.Item name="username" label={t('pages.admins.username')} rules={[{ required: !adminModal }]}>
            <Input />
          </Form.Item>
          <Form.Item name="password" label={t('pages.admins.password')}>
            <Input.Password />
          </Form.Item>
          <Form.Item name="nickname" label={t('pages.admins.nickname')}>
            <Input />
          </Form.Item>
          {permField}
          <Form.Item name="profileId" label={t('pages.admins.profile')}>
            <Select
              options={[{ value: 0, label: '—' }, ...profiles.map((p) => ({ value: p.id, label: p.name }))]}
            />
          </Form.Item>
          <Form.Item name="isReseller" label={t('pages.admins.reseller')} valuePropName="checked">
            <Switch />
          </Form.Item>
          <Form.Item name="enable" label={t('pages.admins.enabled')} valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={profileModal !== undefined}
        title={profileModal ? t('pages.admins.editProfile') : t('pages.admins.addProfile')}
        onCancel={() => setProfileModal(undefined)}
        onOk={() => void saveProfile()}
        destroyOnClose
      >
        <Form form={profileForm} layout="vertical">
          <Form.Item name="name" label={t('pages.admins.profileName')} rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          {permField}
          <Form.Item name="clientScope" label={t('pages.admins.clientScope')}>
            <Select
              options={[
                { value: 'all', label: t('pages.admins.scopeAll') },
                { value: 'own', label: t('pages.admins.scopeOwn') },
              ]}
            />
          </Form.Item>
        </Form>
      </Modal>
    <Modal open={!!keysOf} title={keysOf ? `API keys — ${keysOf.username}` : 'API keys'} footer={null} width={720} onCancel={() => setKeysOf(null)}>{keysOf && <MyApiKeys userId={keysOf.id} />}</Modal>
      </ConfigProvider>
  );
}
