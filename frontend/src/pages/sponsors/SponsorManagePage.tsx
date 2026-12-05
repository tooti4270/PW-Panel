import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Button,
  ConfigProvider,
  DatePicker,
  Drawer,
  Form,
  Input,
  Layout,
  Popconfirm,
  Result,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
  Upload,
  message,
} from 'antd';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  CrownOutlined,
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  UploadOutlined,
} from '@ant-design/icons';
import dayjs from 'dayjs';
import type { Dayjs } from 'dayjs';

import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import { HttpUtil } from '@/utils';
import { withBasePath } from '@/api/http-init';

// §9 Sponsor MANAGEMENT (master panel only). The management API exists
// only when PWPANEL_SPONSOR_MASTER=1: on a distributed panel the list
// call answers 404 (the service gate refuses everyone, even the super
// admin, before any admin check) and this page renders a plain 404 —
// the surface does not exist there. Display (the public /sponsors slot)
// is separate and never gated.

interface MasterSponsor {
  id: number;
  name: string;
  logo: string;
  link: string;
  sortOrder: number;
  enable: boolean;
  startTime: string;
  endTime: string;
  from?: string | null;
  until?: string | null;
  visibleNow: boolean;
}

interface SponsorFormValues {
  name: string;
  link?: string;
  enable: boolean;
  startTime?: string;
  endTime?: string;
  campaign?: [Dayjs, Dayjs] | null;
}

function logoFileName(logo: string): string {
  return logo.startsWith('sponsor-logo/') ? logo.slice('sponsor-logo/'.length) : '';
}

function LogoPreview({ logo }: { logo: string }) {
  const name = logoFileName(logo);
  if (!name) return <span>—</span>;
  return (
    <img
      src={withBasePath(`/sponsors/logo/${name}`)}
      alt=""
      style={{ maxHeight: 32, maxWidth: 96, objectFit: 'contain' }}
    />
  );
}

export default function SponsorManagePage() {
  const { t } = useTranslation();
  const { antdThemeConfig } = useTheme();
  const [rows, setRows] = useState<MasterSponsor[]>([]);
  const [notMaster, setNotMaster] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [editing, setEditing] = useState<MasterSponsor | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [logoValue, setLogoValue] = useState('');
  const [form] = Form.useForm<SponsorFormValues>();

  const load = useCallback(async () => {
    const msg = await HttpUtil.get<MasterSponsor[]>('/panel/api/sponsors/list', undefined, {
      silent: true,
    });
    if (!msg.success) {
      setNotMaster(true);
      setLoaded(true);
      return;
    }
    setRows(msg.obj ?? []);
    setLoaded(true);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const openCreate = () => {
    setEditing(null);
    setLogoValue('');
    form.resetFields();
    form.setFieldsValue({ enable: true });
    setDrawerOpen(true);
  };

  const openEdit = (row: MasterSponsor) => {
    setEditing(row);
    setLogoValue(row.logo);
    form.setFieldsValue({
      name: row.name,
      link: row.link,
      enable: row.enable,
      startTime: row.startTime,
      endTime: row.endTime,
      campaign:
        row.from || row.until
          ? [row.from ? dayjs(row.from) : dayjs(), row.until ? dayjs(row.until) : dayjs()]
          : null,
    });
    setDrawerOpen(true);
  };

  const save = async () => {
    const values = await form.validateFields();
    const payload = {
      name: values.name,
      logo: logoValue,
      link: values.link ?? '',
      sortOrder: editing?.sortOrder ?? 0,
      enable: values.enable,
      startTime: values.startTime ?? '',
      endTime: values.endTime ?? '',
      from: values.campaign?.[0] ? values.campaign[0].toISOString() : null,
      until: values.campaign?.[1] ? values.campaign[1].toISOString() : null,
    };
    const msg = editing
      ? await HttpUtil.post(`/panel/api/sponsors/update/${editing.id}`, payload)
      : await HttpUtil.post('/panel/api/sponsors/add', payload);
    if (msg.success) {
      setDrawerOpen(false);
      void load();
    }
  };

  const toggleEnable = async (row: MasterSponsor, enable: boolean) => {
    const msg = await HttpUtil.post(`/panel/api/sponsors/update/${row.id}`, {
      name: row.name,
      logo: row.logo,
      link: row.link,
      sortOrder: row.sortOrder,
      enable,
      startTime: row.startTime,
      endTime: row.endTime,
      from: row.from ?? null,
      until: row.until ?? null,
    });
    if (msg.success) void load();
  };

  const move = async (index: number, dir: -1 | 1) => {
    const next = [...rows];
    const j = index + dir;
    if (j < 0 || j >= next.length) return;
    [next[index], next[j]] = [next[j], next[index]];
    const msg = await HttpUtil.post('/panel/api/sponsors/reorder', {
      ids: next.map((r) => r.id),
    });
    if (msg.success) void load();
  };

  const remove = async (row: MasterSponsor) => {
    const msg = await HttpUtil.post(`/panel/api/sponsors/del/${row.id}`, {});
    if (msg.success) void load();
  };

  const uploadLogo = async (file: File) => {
    const formData = new FormData();
    formData.append('file', file);
    const msg = await HttpUtil.post<string>('/panel/api/sponsors/logo', formData);
    if (msg.success && msg.obj) {
      setLogoValue(msg.obj);
      void message.success(t('pages.sponsors.manage.logoUploaded'));
    }
    return false; // handled manually; never let antd post on its own
  };

  return (
    <ConfigProvider theme={antdThemeConfig}>
      <Layout style={{ minHeight: '100vh' }}>
        <AppSidebar />
        <Layout>
          <Layout.Content style={{ padding: 24 }}>
            {notMaster ? (
              <Result
                status="404"
                title="404"
                subTitle={t('pages.sponsors.manage.notMaster')}
              />
            ) : (
              <>
                <Space
                  style={{ width: '100%', justifyContent: 'space-between', marginBottom: 16 }}
                >
                  <Typography.Title level={3} style={{ margin: 0 }}>
                    <CrownOutlined aria-hidden /> {t('pages.sponsors.manage.title')}
                  </Typography.Title>
                  <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                    {t('pages.sponsors.manage.add')}
                  </Button>
                </Space>
                <Typography.Paragraph type="secondary">
                  {t('pages.sponsors.manage.intro')}
                </Typography.Paragraph>
                <Table<MasterSponsor>
                  rowKey="id"
                  loading={!loaded}
                  dataSource={rows}
                  pagination={false}
                  columns={[
                    {
                      title: t('pages.sponsors.manage.logo'),
                      dataIndex: 'logo',
                      render: (logo: string) => <LogoPreview logo={logo} />,
                    },
                    { title: t('pages.sponsors.manage.name'), dataIndex: 'name' },
                    {
                      title: t('pages.sponsors.manage.link'),
                      dataIndex: 'link',
                      render: (link: string) =>
                        link ? (
                          <a href={link} target="_blank" rel="noopener noreferrer sponsored">
                            {link}
                          </a>
                        ) : (
                          '—'
                        ),
                    },
                    {
                      title: t('pages.sponsors.manage.window'),
                      render: (_: unknown, row: MasterSponsor) =>
                        row.startTime && row.endTime ? `${row.startTime}–${row.endTime}` : '—',
                    },
                    {
                      title: t('pages.sponsors.manage.status'),
                      render: (_: unknown, row: MasterSponsor) =>
                        row.visibleNow ? (
                          <Tag color="green">{t('pages.sponsors.manage.onAir')}</Tag>
                        ) : (
                          <Tag color="orange">{t('pages.sponsors.manage.scheduled')}</Tag>
                        ),
                    },
                    {
                      title: t('pages.sponsors.manage.enabled'),
                      render: (_: unknown, row: MasterSponsor) => (
                        <Switch
                          checked={row.enable}
                          onChange={(v) => void toggleEnable(row, v)}
                        />
                      ),
                    },
                    {
                      title: t('pages.sponsors.manage.order'),
                      render: (_: unknown, _row: MasterSponsor, index: number) => (
                        <Space>
                          <Button
                            size="small"
                            icon={<ArrowUpOutlined />}
                            disabled={index === 0}
                            onClick={() => void move(index, -1)}
                          />
                          <Button
                            size="small"
                            icon={<ArrowDownOutlined />}
                            disabled={index === rows.length - 1}
                            onClick={() => void move(index, 1)}
                          />
                        </Space>
                      ),
                    },
                    {
                      title: t('pages.sponsors.manage.actions'),
                      render: (_: unknown, row: MasterSponsor) => (
                        <Space>
                          <Button
                            size="small"
                            icon={<EditOutlined />}
                            onClick={() => openEdit(row)}
                          />
                          <Popconfirm
                            title={t('pages.sponsors.manage.deleteConfirm')}
                            onConfirm={() => void remove(row)}
                          >
                            <Button size="small" danger icon={<DeleteOutlined />} />
                          </Popconfirm>
                        </Space>
                      ),
                    },
                  ]}
                />
              </>
            )}

            <Drawer
              title={
                editing ? t('pages.sponsors.manage.edit') : t('pages.sponsors.manage.add')
              }
              open={drawerOpen}
              onClose={() => setDrawerOpen(false)}
              width={440}
              extra={
                <Button type="primary" onClick={() => void save()}>
                  {t('pages.sponsors.manage.save')}
                </Button>
              }
            >
              <Form form={form} layout="vertical">
                <Form.Item
                  name="name"
                  label={t('pages.sponsors.manage.name')}
                  rules={[{ required: true }]}
                >
                  <Input />
                </Form.Item>
                <Form.Item name="link" label={t('pages.sponsors.manage.link')}>
                  <Input placeholder="https://…" />
                </Form.Item>
                <Form.Item label={t('pages.sponsors.manage.logo')}>
                  <Space direction="vertical">
                    <LogoPreview logo={logoValue} />
                    <Upload
                      showUploadList={false}
                      beforeUpload={(file) => {
                        void uploadLogo(file as File);
                        return false;
                      }}
                    >
                      <Button icon={<UploadOutlined />}>
                        {t('pages.sponsors.manage.uploadLogo')}
                      </Button>
                    </Upload>
                    {logoValue && (
                      <Button size="small" onClick={() => setLogoValue('')}>
                        {t('pages.sponsors.manage.clearLogo')}
                      </Button>
                    )}
                  </Space>
                </Form.Item>
                <Form.Item
                  name="enable"
                  label={t('pages.sponsors.manage.enabled')}
                  valuePropName="checked"
                >
                  <Switch />
                </Form.Item>
                <Space>
                  <Form.Item name="startTime" label={t('pages.sponsors.manage.startTime')}>
                    <Input placeholder="HH:MM" style={{ width: 110 }} />
                  </Form.Item>
                  <Form.Item name="endTime" label={t('pages.sponsors.manage.endTime')}>
                    <Input placeholder="HH:MM" style={{ width: 110 }} />
                  </Form.Item>
                </Space>
                <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
                  {t('pages.sponsors.manage.windowHint')}
                </Typography.Paragraph>
                <Form.Item name="campaign" label={t('pages.sponsors.manage.campaign')}>
                  <DatePicker.RangePicker showTime style={{ width: '100%' }} />
                </Form.Item>
              </Form>
            </Drawer>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
