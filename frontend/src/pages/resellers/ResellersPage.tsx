import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Card,
  ConfigProvider,
  Drawer,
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
  Tag,
  Typography,
  message,
} from 'antd';
import {
  MoreOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
  WalletOutlined,
} from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import { HttpUtil } from '@/utils';
import { selectTagRender } from '@/components/form';
import '../management.css';

// §7a/§7b Resellers: wallet + caps management, recharge, history, silos,
// account templates and the sub-reseller tree. Layout mirrors Rebecca's
// admins management: page header + summary band + table card with a
// search/filter toolbar, row actions in one menu, sectioned dialogs.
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

interface TemplateRow {
  id: number;
  name: string;
  totalBytes: number;
  durationDays: number;
  price: number;
  emergencyBytes?: number;
}

type StatusFilter = 'all' | 'active' | 'disabled' | 'cutoff' | 'low';

export default function ResellersPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const [modal, modalContextHolder] = Modal.useModal();
  const [rows, setRows] = useState<ResellerView[]>([]);
  const [inbounds, setInbounds] = useState<InboundOpt[]>([]);
  const [loading, setLoading] = useState(false);
  const [query, setQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all');
  const [editing, setEditing] = useState<ResellerView | null | undefined>(undefined);
  const [recharging, setRecharging] = useState<ResellerView | null>(null);
  const [historyOf, setHistoryOf] = useState<ResellerView | null>(null);
  const [history, setHistory] = useState<TxRow[]>([]);
  const [silosOf, setSilosOf] = useState<ResellerView | null>(null);
  const [silos, setSilos] = useState<SiloRow[]>([]);
  const [subsOpen, setSubsOpen] = useState(false);
  const [subsParent, setSubsParent] = useState<ResellerView | null>(null);
  const [subs, setSubs] = useState<ResellerView[]>([]);
  const [templatesOpen, setTemplatesOpen] = useState(false);
  const [templates, setTemplates] = useState<TemplateRow[]>([]);
  const [assignResellerId, setAssignResellerId] = useState<number | undefined>(undefined);
  const [assignTemplateId, setAssignTemplateId] = useState<number | undefined>(undefined);
  const [tplForm] = Form.useForm();
  const [pricing, setPricing] = useState<{ pricePerGB: number; currencyLabel: string }>({
    pricePerGB: 0,
    currencyLabel: '',
  });
  const [form] = Form.useForm();
  const [rechargeForm] = Form.useForm();
  const [siloForm] = Form.useForm();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [r, ib, pr] = await Promise.all([
        HttpUtil.get<ResellerView[]>('/panel/api/resellers/list'),
        HttpUtil.get<InboundOpt[]>('/panel/api/inbounds/list'),
        HttpUtil.get<{ pricePerGB: number; currencyLabel: string }>('/panel/api/resellers/pricing'),
      ]);
      if (r?.success && r.obj) setRows(r.obj);
      if (ib?.success && ib.obj) setInbounds(ib.obj.map((x) => ({ id: x.id, remark: x.remark })));
      if (pr?.success && pr.obj) setPricing(pr.obj);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const loadTemplates = useCallback(async () => {
    const m = await HttpUtil.get<TemplateRow[]>('/panel/api/resellers/templates/list');
    if (m?.success && m.obj) setTemplates(m.obj);
  }, []);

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
        expireAt: row.profile.expireAt
          ? new Date(row.profile.expireAt * 1000).toISOString().slice(0, 16)
          : '',
      });
    } else {
      form.resetFields();
      form.setFieldsValue({ lowBalancePercent: 10, enable: true, expireAt: '' });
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

  const openSubs = (row: ResellerView) => {
    setSubsParent(row);
    setSubs(rows.filter((r) => r.profile.parentId === row.user.id));
    setSubsOpen(true);
  };

  const openTemplates = () => {
    void loadTemplates();
    setTemplatesOpen(true);
  };

  const confirmDelete = (r: ResellerView) => {
    modal.confirm({
      title: t('pages.resellers.confirmDelete'),
      okText: t('pages.resellers.delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        await HttpUtil.post(`/panel/api/resellers/del/${r.user.id}`);
        void load();
      },
    });
  };

  const statusTags = (r: ResellerView) => (
    <>
      {!r.user.enable && <Tag color="red">{t('pages.resellers.disabled')}</Tag>}
      {r.profile.autoDisabled && (
        <Tag color="orange">
          {t('pages.resellers.cutoff')} ({r.profile.autoDisabledReason})
        </Tag>
      )}
      {r.lowBalance && <Tag color="gold">{t('pages.resellers.lowBalance')}</Tag>}
      {r.user.enable && !r.profile.autoDisabled && !r.lowBalance && (
        <Tag color="green">{t('enabled')}</Tag>
      )}
    </>
  );

  const filteredRows = useMemo(() => {
    const q = query.trim().toLowerCase();
    return rows.filter((r) => {
      if (statusFilter === 'active' && (!r.user.enable || r.profile.autoDisabled)) return false;
      if (statusFilter === 'disabled' && r.user.enable) return false;
      if (statusFilter === 'cutoff' && !r.profile.autoDisabled) return false;
      if (statusFilter === 'low' && !r.lowBalance) return false;
      if (!q) return true;
      return (
        r.user.username.toLowerCase().includes(q) ||
        (r.user.nickname || '').toLowerCase().includes(q)
      );
    });
  }, [rows, query, statusFilter]);

  const summary = useMemo(
    () => ({
      total: rows.length,
      active: rows.filter((r) => r.user.enable && !r.profile.autoDisabled).length,
      spent: rows.reduce((sum, r) => sum + (r.profile.spentBytes || 0), 0),
      attention: rows.filter((r) => !r.user.enable || r.profile.autoDisabled || r.lowBalance)
        .length,
    }),
    [rows],
  );

  const parentName = (r: ResellerView) =>
    r.profile.parentId
      ? (rows.find((x) => x.user.id === r.profile.parentId)?.user.username ?? `#${r.profile.parentId}`)
      : null;

  const dialogHeader = (title: string, subtitle?: string) => (
    <span className="mgmt-dialog-header">
      <span className="mgmt-dialog-icon">
        <WalletOutlined aria-hidden />
      </span>
      <span className="mgmt-dialog-titles">
        <span className="mgmt-dialog-title">{title}</span>
        {subtitle ? <span className="mgmt-dialog-subtitle">{subtitle}</span> : null}
      </span>
    </span>
  );

  const pageClass = `resellers-page mgmt-page ${isDark ? 'is-dark' : ''} ${isUltra ? 'is-ultra' : ''}`.trim();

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
                  <h1 className="mgmt-title">{t('pages.resellers.title')}</h1>
                  <p className="mgmt-subtitle">{t('pages.resellers.subtitle')}</p>
                </div>
                <div className="mgmt-head-actions">
                  <Button icon={<ReloadOutlined aria-hidden />} onClick={() => void load()}>
                    {t('refresh')}
                  </Button>
                  <Button type="primary" icon={<PlusOutlined aria-hidden />} onClick={() => openEdit(null)}>
                    {t('pages.resellers.add')}
                  </Button>
                </div>
              </div>

              <Card size="small" styles={{ body: { padding: 0 } }}>
                <div className="mgmt-summary">
                  <div className="mgmt-summary-cell">
                    <div className="mgmt-summary-label">{t('pages.resellers.total')}</div>
                    <div className="mgmt-summary-value">{summary.total.toLocaleString()}</div>
                  </div>
                  <div className="mgmt-summary-cell">
                    <div className="mgmt-summary-label">{t('pages.resellers.active')}</div>
                    <div className="mgmt-summary-value">{summary.active.toLocaleString()}</div>
                  </div>
                  <div className="mgmt-summary-cell">
                    <div className="mgmt-summary-label">{t('pages.resellers.totalSpent')}</div>
                    <div className="mgmt-summary-value">{gb(summary.spent)} GB</div>
                  </div>
                  <div className="mgmt-summary-cell">
                    <div className="mgmt-summary-label">{t('pages.resellers.attention')}</div>
                    <div className="mgmt-summary-value">{summary.attention.toLocaleString()}</div>
                  </div>
                </div>
              </Card>

              <Card size="small" styles={{ body: { padding: '12px 14px' } }}>
                <Space wrap align="center">
                  <Typography.Text type="secondary">{t('pages.resellers.pricing')}</Typography.Text>
                  <InputNumber
                    aria-label={t('pages.resellers.pricePerGB')}
                    value={pricing.pricePerGB}
                    min={0}
                    onChange={(v) => setPricing({ ...pricing, pricePerGB: v ?? 0 })}
                    placeholder={t('pages.resellers.pricePerGB')}
                  />
                  <Input
                    aria-label={t('pages.resellers.currencyLabel')}
                    value={pricing.currencyLabel}
                    onChange={(e) => setPricing({ ...pricing, currencyLabel: e.target.value })}
                    placeholder={t('pages.resellers.currencyLabel')}
                    style={{ width: 140 }}
                  />
                  <Button
                    onClick={async () => {
                      const msg = await HttpUtil.post('/panel/api/resellers/pricing', pricing);
                      if (msg?.success) message.success(t('pages.resellers.saved'));
                    }}
                  >
                    {t('pages.resellers.save')}
                  </Button>
                </Space>
              </Card>

              <Card size="small" className="mgmt-card" styles={{ body: { padding: 0 } }}>
                <div className="mgmt-toolbar">
                  <div className="mgmt-toolbar-group">
                    <span className="mgmt-toolbar-title">
                      <WalletOutlined aria-hidden /> {t('pages.resellers.title')}
                    </span>
                    <Input
                      className="mgmt-search"
                      allowClear
                      aria-label={t('pages.resellers.searchResellers')}
                      prefix={<SearchOutlined aria-hidden />}
                      placeholder={t('pages.resellers.searchResellers')}
                      value={query}
                      onChange={(e) => setQuery(e.target.value)}
                    />
                    <Select<StatusFilter>
                      aria-label={t('pages.resellers.allStatuses')}
                      value={statusFilter}
                      onChange={setStatusFilter}
                      style={{ width: 160 }}
                      options={[
                        { value: 'all', label: t('pages.resellers.allStatuses') },
                        { value: 'active', label: t('pages.resellers.active') },
                        { value: 'disabled', label: t('pages.resellers.disabled') },
                        { value: 'cutoff', label: t('pages.resellers.cutoff') },
                        { value: 'low', label: t('pages.resellers.lowBalance') },
                      ]}
                    />
                  </div>
                  <span className="mgmt-showing">
                    {filteredRows.length.toLocaleString()} / {rows.length.toLocaleString()}
                  </span>
                </div>
                <Table<ResellerView>
                  rowKey={(r) => r.user.id}
                  dataSource={filteredRows}
                  loading={loading}
                  pagination={{
                    pageSize: 20,
                    pageSizeOptions: [20, 50, 100],
                    showSizeChanger: true,
                  }}
                  scroll={{ x: 'max-content' }}
                  columns={[
                    {
                      title: t('pages.resellers.username'),
                      render: (_, r) => (
                        <span className="mgmt-user-cell">
                          <span className="mgmt-user-name">{r.user.username}</span>
                          {r.user.nickname ? (
                            <span className="mgmt-user-sub">{r.user.nickname}</span>
                          ) : null}
                          {parentName(r) ? (
                            <span className="mgmt-user-sub">
                              {t('pages.resellers.parent')}: {parentName(r)}
                            </span>
                          ) : null}
                        </span>
                      ),
                    },
                    {
                      title: t('pages.resellers.balance'),
                      render: (_, r) =>
                        r.profile.unlimited
                          ? t('pages.resellers.unlimited')
                          : `${gb(r.availableBytes)} / ${gb(r.profile.allowanceBytes)} GB`,
                    },
                    {
                      title: t('pages.resellers.spent'),
                      render: (_, r) => `${gb(r.profile.spentBytes)} GB`,
                    },
                    { title: t('pages.resellers.clients'), dataIndex: 'activeClients' },
                    { title: t('pages.resellers.status'), render: (_, r) => statusTags(r) },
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
                                label: t('pages.resellers.edit'),
                                onClick: () => openEdit(r),
                              },
                              {
                                key: 'recharge',
                                label: t('pages.resellers.recharge'),
                                onClick: () => {
                                  setRecharging(r);
                                  rechargeForm.resetFields();
                                },
                              },
                              {
                                key: 'history',
                                label: t('pages.resellers.history'),
                                onClick: () => void openHistory(r),
                              },
                              {
                                key: 'silos',
                                label: t('pages.resellers.silos'),
                                onClick: () => void openSilos(r),
                              },
                              {
                                key: 'templates',
                                label: t('pages.resellers.templates'),
                                onClick: openTemplates,
                              },
                              {
                                key: 'subs',
                                label: t('pages.resellers.subResellers'),
                                onClick: () => openSubs(r),
                              },
                              {
                                key: 'delete',
                                label: t('pages.resellers.delete'),
                                danger: true,
                                onClick: () => confirmDelete(r),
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
        open={editing !== undefined}
        title={dialogHeader(
          editing ? t('pages.resellers.edit') : t('pages.resellers.add'),
          editing?.user.username,
        )}
        onCancel={() => setEditing(undefined)}
        onOk={() => void save()}
        width={760}
        destroyOnClose
      >
        <Form form={form} layout="vertical">
          <div className="mgmt-section">
            <div className="mgmt-form-grid">
              {!editing && (
                <>
                  <Form.Item
                    name="username"
                    label={t('pages.resellers.username')}
                    rules={[{ required: true }]}
                  >
                    <Input />
                  </Form.Item>
                  <Form.Item
                    name="password"
                    label={t('pages.resellers.password')}
                    rules={[{ required: true }]}
                  >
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
              <Form.Item name="enable" label={t('pages.resellers.enabled')} valuePropName="checked">
                <Switch />
              </Form.Item>
              <Form.Item name="unlimited" label={t('pages.resellers.unlimited')} valuePropName="checked">
                <Switch />
              </Form.Item>
            </div>
          </div>

          <div className="mgmt-section">
            <div className="mgmt-form-grid">
              <Form.Item name="allowanceGB" label={t('pages.resellers.allowanceGB')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="maxClients" label={t('pages.resellers.maxClients')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="minCreateGb" label={t('pages.resellers.minCreateGb')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="maxCreateGb" label={t('pages.resellers.maxCreateGb')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="minAddGb" label={t('pages.resellers.minAddGb')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="daysPerGb" label={t('pages.resellers.daysPerGb')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="deleteCreditGB" label={t('pages.resellers.deleteCreditGB')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="maxSpeedKbs" label={t('pages.resellers.maxSpeedKbs')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="maxIpCount" label={t('pages.resellers.maxIpCount')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="lowBalancePercent" label={t('pages.resellers.lowBalancePercent')}>
                <InputNumber min={0} max={100} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="expireAt" label={t('pages.resellers.expireAt')}>
                <Input type="datetime-local" />
              </Form.Item>
            </div>
          </div>

          <div className="mgmt-section">
            <div className="mgmt-form-grid">
              <Form.Item
                name="pricingEnabled"
                label={t('pages.resellers.pricingEnabled')}
                valuePropName="checked"
              >
                <Switch />
              </Form.Item>
              <Form.Item name="pricePerGb" label={t('pages.resellers.pricePerGB')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="allowSubResellers" label={t('pages.resellers.subResellers')} valuePropName="checked">
                <Switch />
              </Form.Item>
              <Form.Item name="templateOnly" label={t('pages.resellers.templateOnly')} valuePropName="checked">
                <Switch />
              </Form.Item>
              <Form.Item name="subDomain" label="Subscription domain (branding)">
                <Input placeholder="brand.example.com" />
              </Form.Item>
              <Form.Item name="subTitle" label="Subscription title (branding)">
                <Input />
              </Form.Item>
              <Form.Item name="supportUrl" label="Support URL (branding)">
                <Input />
              </Form.Item>
            </div>
          </div>

          <div className="mgmt-section">
            <Form.Item name="inboundIds" label={t('pages.resellers.grantedInbounds')}>
              <Select
                mode="multiple"
                tagRender={selectTagRender}
                options={inbounds.map((ib) => ({ value: ib.id, label: ib.remark || `#${ib.id}` }))}
              />
            </Form.Item>
          </div>
        </Form>
      </Modal>

      <Modal
        open={!!recharging}
        title={dialogHeader(t('pages.resellers.recharge'), recharging?.user.username)}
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
        width={720}
      >
        <Table<TxRow>
          rowKey="id"
          dataSource={history}
          pagination={false}
          columns={[
            { title: t('pages.resellers.txType'), dataIndex: 'type' },
            { title: t('pages.resellers.txBytes'), render: (_, r) => `${gb(r.deltaBytes)} GB` },
            { title: t('pages.resellers.txMoney'), dataIndex: 'moneyAmount' },
            { title: '', dataIndex: 'detail' },
            {
              title: t('pages.resellers.txWhen'),
              render: (_, r) => new Date(r.createdAt * 1000).toLocaleString(),
            },
          ]}
        />
      </Drawer>

      <Drawer
        open={!!silosOf}
        title={t('pages.resellers.silos')}
        onClose={() => setSilosOf(null)}
        width={640}
      >
        <Table<SiloRow>
          rowKey="id"
          dataSource={silos}
          pagination={false}
          columns={[
            { title: t('pages.resellers.inbound'), dataIndex: 'inboundId' },
            { title: t('pages.resellers.allowanceGB'), render: (_, r) => `${gb(r.allowanceBytes)} GB` },
            { title: t('pages.resellers.spent'), render: (_, r) => `${gb(r.spentBytes)} GB` },
            { title: t('pages.resellers.coefficient'), dataIndex: 'coefficient' },
            {
              title: '',
              render: (_, r) => (
                <Popconfirm
                  title={t('pages.resellers.confirmDelete')}
                  onConfirm={async () => {
                    await HttpUtil.post(`/panel/api/resellers/silos/del/${r.id}`);
                    if (silosOf) void openSilos(silosOf);
                  }}
                >
                  <Button size="small" danger>
                    {t('pages.resellers.delete')}
                  </Button>
                </Popconfirm>
              ),
            },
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
              aria-label={t('pages.resellers.inbound')}
              placeholder={t('pages.resellers.inbound')}
              options={inbounds.map((ib) => ({ value: ib.id, label: ib.remark || `#${ib.id}` }))}
            />
          </Form.Item>
          <Form.Item name="allowanceGB" rules={[{ required: true }]}>
            <InputNumber
              aria-label={t('pages.resellers.allowanceGB')}
              placeholder={t('pages.resellers.allowanceGB')}
            />
          </Form.Item>
          <Form.Item name="coefficient">
            <InputNumber
              step={0.1}
              aria-label={t('pages.resellers.coefficient')}
              placeholder={t('pages.resellers.coefficient')}
            />
          </Form.Item>
          <Button type="primary" htmlType="submit">
            {t('pages.resellers.save')}
          </Button>
        </Form>
      </Drawer>

      <Modal
        open={templatesOpen}
        title={dialogHeader(t('pages.resellers.templates'))}
        footer={null}
        width={820}
        onCancel={() => setTemplatesOpen(false)}
        destroyOnClose
      >
        <div className="mgmt-section">
          <div className="mgmt-section-title">{t('pages.resellers.createTemplate')}</div>
          <Form
            form={tplForm}
            layout="vertical"
            onFinish={async (v) => {
              const msg = await HttpUtil.post('/panel/api/resellers/templates/add', {
                name: v.name,
                totalBytes: Math.round((v.totalGB ?? 0) * GB),
                durationDays: v.durationDays ?? 0,
                price: v.price ?? 0,
                emergencyBytes: Math.round((v.emergencyGB ?? 0) * GB),
                inboundIds: v.inboundIds ?? [],
              });
              if (msg?.success) {
                message.success(t('pages.resellers.saved'));
                tplForm.resetFields();
                void loadTemplates();
              }
            }}
          >
            <div className="mgmt-form-grid">
              <Form.Item name="name" label={t('pages.resellers.templateName')} rules={[{ required: true }]}>
                <Input />
              </Form.Item>
              <Form.Item name="totalGB" label={t('pages.resellers.totalGB')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="durationDays" label={t('pages.resellers.durationDays')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="price" label={t('pages.resellers.price')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="emergencyGB" label={t('pages.resellers.emergencyGB')}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
              <Form.Item name="inboundIds" label={t('pages.resellers.grantedInbounds')}>
                <Select
                  mode="multiple"
                  tagRender={selectTagRender}
                  options={inbounds.map((ib) => ({ value: ib.id, label: ib.remark || `#${ib.id}` }))}
                />
              </Form.Item>
            </div>
            <Button type="primary" htmlType="submit">
              {t('pages.resellers.createTemplate')}
            </Button>
          </Form>
        </div>

        <div className="mgmt-section">
          <div className="mgmt-section-title">{t('pages.resellers.assignTo')}</div>
          <Space wrap>
            <Select
              style={{ width: 200 }}
              aria-label={t('pages.resellers.username')}
              placeholder={t('pages.resellers.username')}
              value={assignResellerId}
              onChange={setAssignResellerId}
              options={rows.map((r) => ({ value: r.user.id, label: r.user.username }))}
            />
            <Select
              style={{ width: 200 }}
              aria-label={t('pages.resellers.templateName')}
              placeholder={t('pages.resellers.templateName')}
              value={assignTemplateId}
              onChange={setAssignTemplateId}
              options={templates.map((tpl) => ({ value: tpl.id, label: tpl.name }))}
            />
            <Button
              disabled={!assignResellerId || !assignTemplateId}
              onClick={async () => {
                const msg = await HttpUtil.post('/panel/api/resellers/templates/assign', {
                  resellerId: assignResellerId,
                  templateId: assignTemplateId,
                  assign: true,
                });
                if (msg?.success) message.success(t('pages.resellers.saved'));
              }}
            >
              {t('pages.resellers.assign')}
            </Button>
            <Button
              disabled={!assignResellerId || !assignTemplateId}
              onClick={async () => {
                const msg = await HttpUtil.post('/panel/api/resellers/templates/assign', {
                  resellerId: assignResellerId,
                  templateId: assignTemplateId,
                  assign: false,
                });
                if (msg?.success) message.success(t('pages.resellers.saved'));
              }}
            >
              {t('pages.resellers.unassign')}
            </Button>
          </Space>
        </div>

        <Table<TemplateRow>
          rowKey="id"
          dataSource={templates}
          pagination={false}
          columns={[
            { title: t('pages.resellers.templateName'), dataIndex: 'name' },
            { title: t('pages.resellers.totalGB'), render: (_, r) => gb(r.totalBytes) },
            { title: t('pages.resellers.durationDays'), dataIndex: 'durationDays' },
            { title: t('pages.resellers.price'), dataIndex: 'price' },
            {
              title: t('pages.resellers.emergencyGB'),
              render: (_, r) => gb(r.emergencyBytes ?? 0),
            },
            {
              title: '',
              render: (_, r) => (
                <Popconfirm
                  title={t('pages.resellers.confirmDelete')}
                  onConfirm={async () => {
                    await HttpUtil.post(`/panel/api/resellers/templates/del/${r.id}`);
                    void loadTemplates();
                  }}
                >
                  <Button size="small" danger>
                    {t('pages.resellers.delete')}
                  </Button>
                </Popconfirm>
              ),
            },
          ]}
        />
      </Modal>

      <Modal
        open={subsOpen}
        title={dialogHeader(t('pages.resellers.subResellers'), subsParent?.user.username)}
        footer={null}
        width={760}
        onCancel={() => setSubsOpen(false)}
        destroyOnClose
      >
        <Alert type="info" showIcon style={{ marginBottom: 14 }} message={t('pages.resellers.subsNote')} />
        <Table<ResellerView>
          rowKey={(r) => r.user.id}
          dataSource={subs}
          pagination={false}
          locale={{ emptyText: t('pages.resellers.noSubs') }}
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
            { title: t('pages.resellers.status'), render: (_, r) => statusTags(r) },
          ]}
        />
      </Modal>
    </ConfigProvider>
  );
}
