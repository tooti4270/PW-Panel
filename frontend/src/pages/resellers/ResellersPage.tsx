import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Button,
  ConfigProvider,
  Drawer,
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
  Tag,
  Typography,
  message,
} from 'antd';
import { PlusOutlined } from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import { HttpUtil } from '@/utils';

// §7a Resellers: wallet + caps management, recharge, history, usage, silos.
// All quantities are entered in GB in the UI and converted to BYTES at the
// boundary — the API and the ledger only ever see bytes.

const GB = 1024 * 1024 * 1024;
const gb = (bytes: number) => (bytes / GB).toFixed(2);

interface ResellerView {
  user: { id: number; username: string; nickname: string; enable: boolean };
  profile: {
    allowanceBytes: number;
    spentBytes: number;
    unlimited: boolean;
    daysPerGb: number;
    minCreateGb: number;
    minAddGb: number;
    maxClients: number;
    maxCreateGb: number;
    deleteCreditBytes: number;
    maxSpeedKbs: number;
    maxIpCount: number;
    expireAt: number;
    lowBalancePercent: number;
    pricingEnabled: boolean;
    pricePerGb: number;
    parentId?: number;
    allowSubResellers?: boolean;
    templateOnly?: boolean;
    subDomain?: string;
    subTitle?: string;
    supportUrl?: string;
    autoDisabled: boolean;
    autoDisabledReason: string;
  };
  availableBytes: number;
  activeClients: number;
  lowBalance: boolean;
  grantedInboundIds: number[];
}

interface TxRow {
  id: number;
  type: string;
  deltaBytes: number;
  moneyAmount: number;
  detail: string;
  createdAt: number;
}

interface SiloRow {
  id: number;
  inboundId: number;
  allowanceBytes: number;
  spentBytes: number;
  coefficient: number;
}

interface InboundOpt {
  id: number;
  remark: string;
}

export default function ResellersPage() {
  const { t } = useTranslation();
  const { antdThemeConfig } = useTheme();
  const [rows, setRows] = useState<ResellerView[]>([]);
  const [inbounds, setInbounds] = useState<InboundOpt[]>([]);
  const [editing, setEditing] = useState<ResellerView | null | undefined>(undefined);
  const [recharging, setRecharging] = useState<ResellerView | null>(null);
  const [historyOf, setHistoryOf] = useState<ResellerView | null>(null);
  const [history, setHistory] = useState<TxRow[]>([]);
  const [silosOf, setSilosOf] = useState<ResellerView | null>(null);
  const [subsOpen, setSubsOpen] = useState(false);
  const [subs, setSubs] = useState<ResellerView[]>([]);
  const [templatesOpen, setTemplatesOpen] = useState(false);
  const [templates, setTemplates] = useState<{ id: number; name: string; totalBytes: number; durationDays: number; price: number }[]>([]);
  const [tplForm] = Form.useForm();
  const [subForm] = Form.useForm();
  const [silos, setSilos] = useState<SiloRow[]>([]);
  const [pricing, setPricing] = useState<{ pricePerGB: number; currencyLabel: string }>({ pricePerGB: 0, currencyLabel: '' });
  const [form] = Form.useForm();
  const [rechargeForm] = Form.useForm();
  const [siloForm] = Form.useForm();

  const load = useCallback(async () => {
    const [r, ib, pr] = await Promise.all([
      HttpUtil.get<ResellerView[]>('/panel/api/resellers/list'),
      HttpUtil.get<InboundOpt[]>('/panel/api/inbounds/list'),
      HttpUtil.get<{ pricePerGB: number; currencyLabel: string }>('/panel/api/resellers/pricing'),
    ]);
    if (r?.success && r.obj) setRows(r.obj);
    if (ib?.success && ib.obj) setInbounds(ib.obj.map((x) => ({ id: x.id, remark: x.remark })));
    if (pr?.success && pr.obj) setPricing(pr.obj);
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const openEdit = (row: ResellerView | null) => {
    setEditing(row);
    if (row) {
      form.setFieldsValue({
        username: row.user.username,
        nickname: row.user.nickname,
        allowanceGB: row.profile.allowanceBytes / GB,
        unlimited: row.profile.unlimited,
        daysPerGb: row.profile.daysPerGb,
        minCreateGb: row.profile.minCreateGb,
        minAddGb: row.profile.minAddGb,
        maxClients: row.profile.maxClients,
        maxCreateGb: row.profile.maxCreateGb,
        deleteCreditGB: row.profile.deleteCreditBytes / GB,
        maxSpeedKbs: row.profile.maxSpeedKbs,
        maxIpCount: row.profile.maxIpCount,
        lowBalancePercent: row.profile.lowBalancePercent,
        pricingEnabled: row.profile.pricingEnabled,
        pricePerGb: row.profile.pricePerGb,
        enable: row.user.enable,
        inboundIds: row.grantedInboundIds,
        allowSubResellers: !!row.profile.allowSubResellers,
        templateOnly: !!row.profile.templateOnly,
        subDomain: row.profile.subDomain ?? '',
        subTitle: row.profile.subTitle ?? '',
        supportUrl: row.profile.supportUrl ?? '',
      });
    } else {
      form.resetFields();
      form.setFieldsValue({ lowBalancePercent: 10, enable: true });
    }
  };

  const save = async () => {
    const v = await form.validateFields();
    const payload = {
      username: v.username,
      password: v.password,
      nickname: v.nickname,
      allowanceBytes: Math.round((v.allowanceGB ?? 0) * GB),
      unlimited: !!v.unlimited,
      daysPerGb: v.daysPerGb ?? 0,
      minCreateGb: v.minCreateGb ?? 0,
      minAddGb: v.minAddGb ?? 0,
      maxClients: v.maxClients ?? 0,
      maxCreateGb: v.maxCreateGb ?? 0,
      deleteCreditBytes: Math.round((v.deleteCreditGB ?? 0) * GB),
      maxSpeedKbs: v.maxSpeedKbs ?? 0,
      maxIpCount: v.maxIpCount ?? 0,
      expireAt: v.expireAt ? Math.floor(new Date(v.expireAt).getTime() / 1000) : 0,
      lowBalancePercent: v.lowBalancePercent ?? 10,
      pricingEnabled: !!v.pricingEnabled,
      pricePerGb: v.pricePerGb ?? 0,
      enable: v.enable,
      inboundIds: v.inboundIds ?? [],
      allowSubResellers: !!v.allowSubResellers,
      templateOnly: !!v.templateOnly,
      subDomain: v.subDomain ?? '',
      subTitle: v.subTitle ?? '',
      supportUrl: v.supportUrl ?? '',
    };
    const msg = editing
      ? await HttpUtil.post(`/panel/api/resellers/update/${editing.user.id}`, payload)
      : await HttpUtil.post('/panel/api/resellers/add', payload);
    if (msg?.success) {
      message.success(t('pages.resellers.saved'));
      setEditing(undefined);
      void load();
    }
  };

  const openHistory = async (row: ResellerView) => {
    setHistoryOf(row);
    const msg = await HttpUtil.get<TxRow[]>(`/panel/api/resellers/history/${row.user.id}`);
    if (msg?.success && msg.obj) setHistory(msg.obj);
  };

  const openSilos = async (row: ResellerView) => {
    setSilosOf(row);
    const msg = await HttpUtil.get<SiloRow[]>(`/panel/api/resellers/silos/${row.user.id}`);
    if (msg?.success && msg.obj) setSilos(msg.obj);
  };

  return (
    <ConfigProvider theme={antdThemeConfig}>
      <Layout>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content className="content-area">
            <Space direction="vertical" size="large" style={{ width: '100%', padding: 24 }}>
              <Space style={{ justifyContent: 'space-between', width: '100%' }}>
                <Typography.Title level={3} style={{ margin: 0 }}>
                  {t('pages.resellers.title')}
                </Typography.Title>
                <Button type="primary" icon={<PlusOutlined />} onClick={() => openEdit(null)}>
                  {t('pages.resellers.add')}
                </Button>
              </Space>

              <Space>
                <Typography.Text type="secondary">{t('pages.resellers.pricing')}</Typography.Text>
                <InputNumber
                  value={pricing.pricePerGB}
                  min={0}
                  onChange={(v) => setPricing({ ...pricing, pricePerGB: v ?? 0 })}
                  placeholder={t('pages.resellers.pricePerGB')}
                />
                <Input
                  value={pricing.currencyLabel}
                  onChange={(e) => setPricing({ ...pricing, currencyLabel: e.target.value })}
                  placeholder={t('pages.resellers.currencyLabel')}
                  style={{ width: 140 }}
                />
                <Button onClick={async () => {
                  const msg = await HttpUtil.post('/panel/api/resellers/pricing', pricing);
                  if (msg?.success) message.success(t('pages.resellers.saved'));
                }}>
                  {t('pages.resellers.save')}
                </Button>
              </Space>

              <Table<ResellerView>
                rowKey={(r) => r.user.id}
                dataSource={rows}
                pagination={false}
                columns={[
                  { title: t('pages.resellers.username'), render: (_, r) => r.user.username },
                  {
                    title: t('pages.resellers.balance'),
                    render: (_, r) =>
                      r.profile.unlimited
                        ? t('pages.resellers.unlimited')
                        : `${gb(r.availableBytes)} / ${gb(r.profile.allowanceBytes)} GB`,
                  },
                  { title: t('pages.resellers.spent'), render: (_, r) => `${gb(r.profile.spentBytes)} GB` },
                  { title: t('pages.resellers.clients'), dataIndex: 'activeClients' },
                  {
                    title: t('pages.resellers.status'),
                    render: (_, r) => (
                      <>
                        {!r.user.enable && <Tag color="red">{t('pages.resellers.disabled')}</Tag>}
                        {r.profile.autoDisabled && (
                          <Tag color="orange">
                            {t('pages.resellers.cutoff')} ({r.profile.autoDisabledReason})
                          </Tag>
                        )}
                        {r.lowBalance && <Tag color="gold">{t('pages.resellers.lowBalance')}</Tag>}
                      </>
                    ),
                  },
                  {
                    title: '',
                    render: (_, r) => (
                      <Space wrap>
                        <Button size="small" onClick={() => openEdit(r)}>{t('pages.resellers.edit')}</Button>
                        <Button size="small" onClick={() => { setRecharging(r); rechargeForm.resetFields(); }}>
                          {t('pages.resellers.recharge')}
                        </Button>
                        <Button size="small" onClick={() => void openHistory(r)}>{t('pages.resellers.history')}</Button>
                        <Button size="small" onClick={() => void openSilos(r)}>{t('pages.resellers.silos')}</Button>
                        <Button size="small" onClick={async () => { const m = await HttpUtil.get<{ id: number; name: string; totalBytes: number; durationDays: number; price: number }[]>('/panel/api/resellers/templates/list'); if (m?.success && m.obj) setTemplates(m.obj); setTemplatesOpen(true); }}>Templates</Button>
                        <Button size="small" onClick={async () => { const l = await HttpUtil.get<ResellerView[]>('/panel/api/resellers/subs/list'); if (l?.success && l.obj) setSubs(l.obj); setSubsOpen(true); }}>Sub-resellers</Button>
                        <Popconfirm title={t('pages.resellers.confirmDelete')} onConfirm={async () => {
                          await HttpUtil.post(`/panel/api/resellers/del/${r.user.id}`);
                          void load();
                        }}>
                          <Button size="small" danger>{t('pages.resellers.delete')}</Button>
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
        open={editing !== undefined}
        title={editing ? t('pages.resellers.edit') : t('pages.resellers.add')}
        onCancel={() => setEditing(undefined)}
        onOk={() => void save()}
        width={640}
        destroyOnClose
      >
        <Form form={form} layout="vertical">
          {!editing && (
            <>
              <Form.Item name="username" label={t('pages.resellers.username')} rules={[{ required: true }]}>
                <Input />
              </Form.Item>
              <Form.Item name="password" label={t('pages.resellers.password')} rules={[{ required: true }]}>
                <Input.Password />
              </Form.Item>
            </>
          )}
          {editing && (
            <Form.Item name="password" label={t('pages.resellers.password')}>
              <Input.Password placeholder={t('pages.resellers.passwordKeep')} />
            </Form.Item>
          )}
          <Form.Item name="nickname" label={t('pages.resellers.nickname')}>
            <Input />
          </Form.Item>
          <Space wrap>
            <Form.Item name="allowanceGB" label={t('pages.resellers.allowanceGB')}>
              <InputNumber min={0} />
            </Form.Item>
            <Form.Item name="unlimited" label={t('pages.resellers.unlimited')} valuePropName="checked">
              <Switch />
            </Form.Item>
            <Form.Item name="enable" label={t('pages.resellers.enabled')} valuePropName="checked">
              <Switch />
            </Form.Item>
          </Space>
          <Space wrap>
            <Form.Item name="maxClients" label={t('pages.resellers.maxClients')}><InputNumber min={0} /></Form.Item>
            <Form.Item name="minCreateGb" label={t('pages.resellers.minCreateGb')}><InputNumber min={0} /></Form.Item>
            <Form.Item name="maxCreateGb" label={t('pages.resellers.maxCreateGb')}><InputNumber min={0} /></Form.Item>
            <Form.Item name="minAddGb" label={t('pages.resellers.minAddGb')}><InputNumber min={0} /></Form.Item>
            <Form.Item name="daysPerGb" label={t('pages.resellers.daysPerGb')}><InputNumber min={0} /></Form.Item>
            <Form.Item name="deleteCreditGB" label={t('pages.resellers.deleteCreditGB')}><InputNumber min={0} /></Form.Item>
            <Form.Item name="maxSpeedKbs" label={t('pages.resellers.maxSpeedKbs')}><InputNumber min={0} /></Form.Item>
            <Form.Item name="maxIpCount" label={t('pages.resellers.maxIpCount')}><InputNumber min={0} /></Form.Item>
            <Form.Item name="lowBalancePercent" label={t('pages.resellers.lowBalancePercent')}><InputNumber min={0} max={100} /></Form.Item>
            <Form.Item name="allowSubResellers" label="Allow sub-resellers" valuePropName="checked"><Switch /></Form.Item>
            <Form.Item name="templateOnly" label="Template-only mode" valuePropName="checked"><Switch /></Form.Item>
            <Form.Item name="subDomain" label="Subscription domain (branding)"><Input placeholder="brand.example.com" /></Form.Item>
            <Form.Item name="subTitle" label="Subscription title (branding)"><Input /></Form.Item>
            <Form.Item name="supportUrl" label="Support URL (branding)"><Input /></Form.Item>
          </Space>
          <Space wrap>
            <Form.Item name="pricingEnabled" label={t('pages.resellers.pricingEnabled')} valuePropName="checked">
              <Switch />
            </Form.Item>
            <Form.Item name="pricePerGb" label={t('pages.resellers.pricePerGB')}>
              <InputNumber min={0} />
            </Form.Item>
          </Space>
          <Form.Item name="inboundIds" label={t('pages.resellers.grantedInbounds')}>
            <Select
              mode="multiple"
              options={inbounds.map((ib) => ({ value: ib.id, label: ib.remark || `#${ib.id}` }))}
            />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={!!recharging}
        title={t('pages.resellers.recharge')}
        onCancel={() => setRecharging(null)}
        onOk={async () => {
          const v = await rechargeForm.validateFields();
          const msg = await HttpUtil.post(`/panel/api/resellers/recharge/${recharging!.user.id}`, {
            addBytes: Math.round((v.addGB ?? 0) * GB),
          });
          if (msg?.success) {
            message.success(t('pages.resellers.saved'));
            setRecharging(null);
            void load();
          }
        }}
        destroyOnClose
      >
        <Form form={rechargeForm} layout="vertical">
          <Form.Item name="addGB" label={t('pages.resellers.rechargeGB')} rules={[{ required: true }]}>
            <InputNumber style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>

      <Drawer
        open={!!historyOf}
        title={t('pages.resellers.history')}
        onClose={() => setHistoryOf(null)}
        width={640}
      >
        <Table<TxRow>
          rowKey="id"
          dataSource={history}
          pagination={false}
          columns={[
            { title: t('pages.resellers.txType'), dataIndex: 'type' },
            { title: t('pages.resellers.txBytes'), render: (_, r) => `${gb(r.deltaBytes)} GB` },
            { title: t('pages.resellers.txMoney'), dataIndex: 'moneyAmount' },
            {
              title: t('pages.resellers.txWhen'),
              render: (_, r) => new Date(r.createdAt * 1000).toLocaleString(),
            },
          ]}
        />
      </Drawer>

      <Drawer open={!!silosOf} title={t('pages.resellers.silos')} onClose={() => setSilosOf(null)} width={560}>
        <Table<SiloRow>
          rowKey="id"
          dataSource={silos}
          pagination={false}
          columns={[
            { title: t('pages.resellers.inbound'), dataIndex: 'inboundId' },
            { title: t('pages.resellers.allowanceGB'), render: (_, r) => `${gb(r.allowanceBytes)} GB` },
            { title: t('pages.resellers.spent'), render: (_, r) => `${gb(r.spentBytes)} GB` },
            { title: t('pages.resellers.coefficient'), dataIndex: 'coefficient' },
          ]}
        />
        <Form
          form={siloForm}
          layout="inline"
          style={{ marginTop: 16 }}
          onFinish={async (v) => {
            const msg = await HttpUtil.post('/panel/api/resellers/silos', {
              resellerId: silosOf!.user.id,
              inboundId: v.inboundId,
              allowanceBytes: Math.round((v.allowanceGB ?? 0) * GB),
              coefficient: v.coefficient ?? 1,
            });
            if (msg?.success && silosOf) void openSilos(silosOf);
          }}
        >
          <Form.Item name="inboundId" rules={[{ required: true }]}>
            <Select
              style={{ width: 180 }}
              placeholder={t('pages.resellers.inbound')}
              options={inbounds.map((ib) => ({ value: ib.id, label: ib.remark || `#${ib.id}` }))}
            />
          </Form.Item>
          <Form.Item name="allowanceGB" rules={[{ required: true }]}>
            <InputNumber placeholder={t('pages.resellers.allowanceGB')} />
          </Form.Item>
          <Form.Item name="coefficient">
            <InputNumber step={0.1} placeholder={t('pages.resellers.coefficient')} />
          </Form.Item>
          <Button type="primary" htmlType="submit">
            {t('pages.resellers.save')}
          </Button>
        </Form>
      </Drawer>
    </ConfigProvider>
  );
}
