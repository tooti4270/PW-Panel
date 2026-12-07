import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import {
  Button,
  Card,
  Checkbox,
  Col,
  Divider,
  Empty,
  Input,
  InputNumber,
  Layout,
  Modal,
  Popconfirm,
  Progress,
  Radio,
  Row,
  Segmented,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  CloseOutlined,
  DeleteOutlined,
  EditOutlined,
  EyeOutlined,
  HistoryOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
  LockOutlined,
  SwapOutlined,
  UnlockOutlined,
  VerticalAlignTopOutlined,
} from '@ant-design/icons';
import { useTranslation } from 'react-i18next';

import { HttpUtil } from '@/utils';
import AppSidebar from '@/layouts/AppSidebar';
import { Sparkline } from '@/components/viz';

const { Content } = Layout;
const { Text } = Typography;

const GB = 1024 * 1024 * 1024;

function fmtBytes(n: number): string {
  if (!n) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i += 1;
  }
  return `${v >= 100 ? Math.round(v) : Math.round(v * 10) / 10} ${units[i]}`;
}

interface InboundLite {
  id: number;
  remark: string;
  protocol?: string;
  tag?: string;
}

interface GroupInboundView {
  inboundId: number;
  alias: string;
  sort: number;
}

interface GroupAssignmentView {
  id: number;
  groupId: number;
  userId: number;
  username: string;
  dataLimit: number;
  usersLimit: number;
  trafficLimitMode: string;
  showUserTraffic: boolean;
  usageCoefficient: number | null;
  deletedUsersUsage: number;
  deleteUserUsageLimitEnabled: boolean;
  deleteUserUsageLimit: number;
  usedTraffic: number;
  createdTraffic: number;
  lifetimeUsedTraffic: number;
  limitDisabled: boolean;
}

interface Group {
  id: number;
  name: string;
  note: string;
  volumeCapBytes: number;
  maxClients: number;
  usageCoefficient: number;
  usedTraffic: number;
  lifetimeUsedTraffic: number;
  frozen: boolean;
  cutoffActive: boolean;
  createdAt: number;
  updatedAt: number;
}

interface GroupView {
  group: Group;
  inbounds: GroupInboundView[];
  assignedUserIds: number[];
  assignments: GroupAssignmentView[];
  poolUsageBytes: number;
  poolClients: number;
  userCount: number;
  broken: boolean;
}

interface GroupUser {
  id: number;
  username: string;
  isReseller: boolean;
}

interface GroupsSummary {
  totalGroups: number;
  brokenCount: number;
  totalUsers: number;
  totalInbounds: number;
  totalUsage: number;
  lifetimeUsage: number;
}

interface GroupClientRow {
  email: string;
  enable: boolean;
  pool: boolean;
  ownerUserId: number;
  ownerUsername: string;
  usageBytes: number;
  totalBytes: number;
  expiryTime: number;
  subId: string;
}

interface UsagePoint {
  start: number;
  usedTraffic: number;
  createdTraffic: number;
}

interface AdminUsageRow {
  userId: number;
  username: string;
  usedTraffic: number;
  createdTraffic: number;
  lifetimeUsedTraffic: number;
  deletedUsersUsage: number;
}

type RangeKey = '24h' | '7d' | '30d';

function rangeParams(range: RangeKey): { start: number; end: number; granularity: string } {
  const end = Math.floor(Date.now() / 1000);
  if (range === '24h') return { start: end - 24 * 3600, end, granularity: 'hour' };
  if (range === '7d') return { start: end - 7 * 86400, end, granularity: 'day' };
  return { start: end - 30 * 86400, end, granularity: 'day' };
}

type KFn = (key: string) => string;

export default function InboundGroupsPage() {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [groups, setGroups] = useState<GroupView[]>([]);
  const [summary, setSummary] = useState<GroupsSummary | null>(null);
  const [users, setUsers] = useState<GroupUser[]>([]);
  const [inbounds, setInbounds] = useState<InboundLite[]>([]);
  const [isSuper, setIsSuper] = useState<boolean | null>(null);
  const [search, setSearch] = useState('');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(10);
  const [expandedKeys, setExpandedKeys] = useState<number[]>([]);

  const [dialogOpen, setDialogOpen] = useState(false);
  const [dialogTab, setDialogTab] = useState('details');
  const [editing, setEditing] = useState<GroupView | null>(null);
  const [limitsTarget, setLimitsTarget] = useState<{ group: GroupView; assignment: GroupAssignmentView } | null>(null);
  const [transferTarget, setTransferTarget] = useState<GroupView | null>(null);

  const k: KFn = useCallback((key: string) => t(`pages.inboundGroups.${key}`), [t]);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const msg = await HttpUtil.get<GroupView[]>('/panel/api/groups/list');
      if (msg?.success) {
        setGroups(msg.obj ?? []);
      }
      // The summary endpoint is super-only: its success is the role signal
      // (non-super actors get the black-box picker list instead).
      const sum = await HttpUtil.get<GroupsSummary>('/panel/api/groups/summary', undefined, { silent: true });
      if (sum?.success) {
        setSummary(sum.obj ?? null);
        setIsSuper(true);
      } else {
        setIsSuper(false);
      }
      const us = await HttpUtil.get<GroupUser[]>('/panel/api/groups/users', undefined, { silent: true });
      if (us?.success) setUsers(us.obj ?? []);
      const ib = await HttpUtil.get<Array<Record<string, unknown>>>('/panel/api/inbounds/list', undefined, { silent: true });
      if (ib?.success) {
        setInbounds((ib.obj ?? []).map((r) => ({
          id: Number(r.id),
          remark: String(r.remark ?? ''),
          protocol: r.protocol ? String(r.protocol) : undefined,
          tag: r.tag ? String(r.tag) : undefined,
        })));
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return groups;
    return groups.filter((v) => v.group.name.toLowerCase().includes(q));
  }, [groups, search]);

  const doDelete = async (id: number) => {
    const msg = await HttpUtil.post(`/panel/api/groups/del/${id}`, {});
    if (msg?.success) void load();
  };
  const doFreeze = async (v: GroupView) => {
    const msg = await HttpUtil.post(`/panel/api/groups/${v.group.frozen ? 'unfreeze' : 'freeze'}/${v.group.id}`, {});
    if (msg?.success) void load();
  };
  const doResetUsage = async (v: GroupView) => {
    const msg = await HttpUtil.post(`/panel/api/groups/reset-usage/${v.group.id}`, {});
    if (msg?.success) void load();
  };

  const openCreate = () => {
    setEditing(null);
    setDialogTab('details');
    setDialogOpen(true);
  };
  const openEdit = (v: GroupView, tab = 'details') => {
    setEditing(v);
    setDialogTab(tab);
    setDialogOpen(true);
  };

  const columns = [
    {
      title: k('idLabel'),
      key: 'id',
      width: 70,
      render: (_: unknown, v: GroupView) => <Text type="secondary">#{v.group.id}</Text>,
    },
    {
      title: k('name'),
      key: 'name',
      render: (_: unknown, v: GroupView) => (
        <div>
          <Space size={6}>
            <Text strong>{v.group.name}</Text>
            {v.broken && <Tag color="red">{k('broken')}</Tag>}
            {v.group.frozen && <Tag color="blue">{k('frozen')}</Tag>}
            {v.group.cutoffActive && <Tag color="orange">{k('limitDisabled')}</Tag>}
          </Space>
          {v.group.note && (
            <div>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {v.group.note}
              </Text>
            </div>
          )}
        </div>
      ),
    },
    {
      title: k('inbounds'),
      key: 'inbounds',
      width: 90,
      render: (_: unknown, v: GroupView) => <Text strong>{v.inbounds.length}</Text>,
    },
    {
      title: k('users'),
      key: 'users',
      width: 80,
      render: (_: unknown, v: GroupView) => <Text strong>{v.userCount}</Text>,
    },
    {
      title: k('usage'),
      key: 'usage',
      width: 110,
      render: (_: unknown, v: GroupView) => fmtBytes(v.group.usedTraffic),
    },
    {
      title: k('lifetime'),
      key: 'lifetime',
      width: 110,
      render: (_: unknown, v: GroupView) => fmtBytes(v.group.lifetimeUsedTraffic),
    },
    {
      title: k('coefficient'),
      key: 'coefficient',
      width: 90,
      render: (_: unknown, v: GroupView) => `×${v.group.usageCoefficient}`,
    },
    {
      title: k('pool'),
      key: 'pool',
      width: 160,
      render: (_: unknown, v: GroupView) => (
        <span>
          {fmtBytes(v.poolUsageBytes)}
          {v.group.volumeCapBytes > 0 ? ` / ${fmtBytes(v.group.volumeCapBytes)}` : ''}
          <Text type="secondary"> · {v.poolClients}</Text>
        </span>
      ),
    },
    {
      title: k('actions'),
      key: 'actions',
      width: 240,
      render: (_: unknown, v: GroupView) => (
        <Space size={2} onClick={(e) => e.stopPropagation()}>
          <Tooltip title={k('view')}>
            <Button size="small" type="text" icon={<EyeOutlined />} onClick={() => openEdit(v, 'admins')} />
          </Tooltip>
          <Tooltip title={k('edit')}>
            <Button size="small" type="text" icon={<EditOutlined />} onClick={() => openEdit(v)} />
          </Tooltip>
          <Popconfirm title={k('confirmResetUsage')} onConfirm={() => void doResetUsage(v)}>
            <span>
              <Tooltip title={k('resetUsage')}>
                <Button size="small" type="text" icon={<HistoryOutlined />} />
              </Tooltip>
            </span>
          </Popconfirm>
          <Tooltip title={v.group.frozen ? k('unfreeze') : k('freeze')}>
            <Button
              size="small"
              type="text"
              icon={v.group.frozen ? <UnlockOutlined /> : <LockOutlined />}
              onClick={() => void doFreeze(v)}
            />
          </Tooltip>
          <Tooltip title={k('transfer')}>
            <Button size="small" type="text" icon={<SwapOutlined />} onClick={() => setTransferTarget(v)} />
          </Tooltip>
          <Popconfirm title={k('confirmDelete')} onConfirm={() => void doDelete(v.group.id)}>
            <span>
              <Tooltip title={k('delete')}>
                <Button size="small" type="text" danger icon={<DeleteOutlined />} />
              </Tooltip>
            </span>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <Layout>
      <AppSidebar />
      <Layout>
        <Content style={{ margin: 16 }}>
          {isSuper === false ? (
            <PickerTable groups={groups} loading={loading} k={k} />
          ) : (
            <Space direction="vertical" size={16} style={{ width: '100%' }}>
              <Card>
                <Row gutter={[24, 12]} align="middle">
                  <Col flex="1 1 160px">
                    <Text type="secondary">{k('summaryServices')}</Text>
                    <div style={{ fontSize: 24, fontWeight: 600 }}>{summary?.totalGroups ?? groups.length}</div>
                    <Text type="secondary" style={{ fontSize: 12 }}>
                      {k('inbounds')}: {summary?.totalInbounds ?? 0}
                      {summary && summary.brokenCount > 0 ? (
                        <Text type="danger"> · {k('summaryBroken')}: {summary.brokenCount}</Text>
                      ) : null}
                    </Text>
                  </Col>
                  <Col flex="1 1 120px">
                    <Text type="secondary">{k('summaryUsers')}</Text>
                    <div style={{ fontSize: 24, fontWeight: 600 }}>{summary?.totalUsers ?? 0}</div>
                  </Col>
                  <Col flex="1 1 160px">
                    <Text type="secondary">{k('summaryUsage')}</Text>
                    <div style={{ fontSize: 24, fontWeight: 600 }}>{fmtBytes(summary?.totalUsage ?? 0)}</div>
                    <Text type="secondary" style={{ fontSize: 12 }}>
                      {k('summaryLifetime')}: {fmtBytes(summary?.lifetimeUsage ?? 0)}
                    </Text>
                  </Col>
                  <Col flex="1 1 120px">
                    <Text type="secondary">{k('summaryBroken')}</Text>
                    <div
                      style={{
                        fontSize: 24,
                        fontWeight: 600,
                        color: summary && summary.brokenCount > 0 ? '#ff4d4f' : undefined,
                      }}
                    >
                      {summary?.brokenCount ?? 0}
                    </div>
                  </Col>
                </Row>
                <Divider style={{ margin: '14px 0' }} />
                <Row gutter={8} align="middle">
                  <Col flex="auto">
                    <Input
                      allowClear
                      prefix={<SearchOutlined />}
                      placeholder={k('search')}
                      value={search}
                      onChange={(e) => {
                        setSearch(e.target.value);
                        setPage(1);
                      }}
                      style={{ maxWidth: 360 }}
                    />
                  </Col>
                  <Col>
                    <Space>
                      <Button icon={<ReloadOutlined />} onClick={() => void load()} loading={loading} />
                      <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                        {k('add')}
                      </Button>
                    </Space>
                  </Col>
                </Row>
              </Card>

              <Table<GroupView>
                rowKey={(v) => v.group.id}
                loading={loading}
                columns={columns}
                dataSource={filtered}
                pagination={{
                  current: page,
                  pageSize,
                  total: filtered.length,
                  showSizeChanger: true,
                  onChange: (p, ps) => {
                    setPage(p);
                    setPageSize(ps);
                  },
                }}
                onRow={(v) => ({
                  onClick: () =>
                    setExpandedKeys((prev) =>
                      prev.includes(v.group.id) ? prev.filter((x) => x !== v.group.id) : [...prev, v.group.id],
                    ),
                })}
                expandable={{
                  expandedRowKeys: expandedKeys,
                  onExpandedRowsChange: (keys) => setExpandedKeys(keys as number[]),
                  expandedRowRender: (v) => (
                    <ExpandedDetails
                      view={v}
                      k={k}
                      onEdit={() => openEdit(v)}
                      onLimits={(a) => setLimitsTarget({ group: v, assignment: a })}
                      onChanged={() => void load()}
                    />
                  ),
                }}
              />
            </Space>
          )}
        </Content>
      </Layout>

      <GroupDialog
        open={dialogOpen}
        initialTab={dialogTab}
        editing={editing}
        users={users}
        inbounds={inbounds}
        k={k}
        onClose={() => setDialogOpen(false)}
        onSaved={() => {
          setDialogOpen(false);
          void load();
        }}
        onLimits={(a) => editing && setLimitsTarget({ group: editing, assignment: a })}
      />
      {limitsTarget && (
        <LimitsDialog
          group={limitsTarget.group}
          assignment={limitsTarget.assignment}
          k={k}
          onClose={() => setLimitsTarget(null)}
          onSaved={() => {
            setLimitsTarget(null);
            void load();
          }}
        />
      )}
      {transferTarget && (
        <TransferModal
          view={transferTarget}
          users={users}
          k={k}
          onClose={() => setTransferTarget(null)}
          onDone={() => {
            setTransferTarget(null);
            void load();
          }}
        />
      )}
    </Layout>
  );
}


// ---------------------------------------------------------------------------
// Non-super view: the black-box picker (aliases only — §8 stays untouched).
// ---------------------------------------------------------------------------

function PickerTable({ groups, loading, k }: { groups: GroupView[]; loading: boolean; k: KFn }) {
  const columns = [
    {
      title: k('group'),
      key: 'name',
      render: (_: unknown, v: GroupView) => <Text strong>{v.group?.name}</Text>,
    },
    {
      title: k('inbounds'),
      key: 'inbounds',
      render: (_: unknown, v: GroupView) => (
        <Space wrap>
          {v.inbounds.map((ib) => (
            <Tag key={ib.inboundId}>{ib.alias || `#${ib.inboundId}`}</Tag>
          ))}
        </Space>
      ),
    },
    {
      title: k('poolUsage'),
      key: 'pool',
      render: (_: unknown, v: GroupView) => (
        <span>
          {fmtBytes(v.poolUsageBytes)} · {v.poolClients}
        </span>
      ),
    },
    {
      title: k('status'),
      key: 'status',
      render: (_: unknown, v: GroupView) =>
        v.group?.frozen ? <Tag color="blue">{k('frozen')}</Tag> : <Tag color="green">{k('active')}</Tag>,
    },
  ];
  return (
    <Card title={k('pickerTitle')}>
      <Table<GroupView>
        rowKey={(v) => v.group?.id ?? 0}
        loading={loading}
        columns={columns}
        dataSource={groups}
        pagination={false}
      />
    </Card>
  );
}

// ---------------------------------------------------------------------------
// Expanded row: Rebecca's ExpandedDetails (basic info + totals) followed by
// the usage-analytics panel and the per-group client list with bulk actions.
// ---------------------------------------------------------------------------

function MetaRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div style={{ display: 'flex', justifyContent: 'space-between', gap: 16, padding: '3px 0' }}>
      <Text type="secondary">{label}</Text>
      <Text strong style={{ textAlign: 'end' }}>
        {children}
      </Text>
    </div>
  );
}

function ExpandedDetails({
  view,
  k,
  onEdit,
  onLimits,
  onChanged,
}: {
  view: GroupView;
  k: KFn;
  onEdit: () => void;
  onLimits: (a: GroupAssignmentView) => void;
  onChanged: () => void;
}) {
  const g = view.group;
  const [range, setRange] = useState<RangeKey>('24h');
  const [points, setPoints] = useState<UsagePoint[]>([]);
  const [adminRows, setAdminRows] = useState<AdminUsageRow[]>([]);
  const [trendUser, setTrendUser] = useState<number | undefined>(undefined);
  const [trendPoints, setTrendPoints] = useState<UsagePoint[]>([]);
  const [clients, setClients] = useState<GroupClientRow[]>([]);
  const [clientsLoading, setClientsLoading] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [analyticsLoading, setAnalyticsLoading] = useState(false);

  const loadAnalytics = useCallback(async () => {
    setAnalyticsLoading(true);
    try {
      const p = rangeParams(range);
      const ts = await HttpUtil.get<UsagePoint[]>(`/panel/api/groups/usage/timeseries/${g.id}`, p, { silent: true });
      if (ts?.success) setPoints(ts.obj ?? []);
      const ad = await HttpUtil.get<AdminUsageRow[]>(
        `/panel/api/groups/usage/admins/${g.id}`,
        { start: p.start, end: p.end },
        { silent: true },
      );
      if (ad?.success) setAdminRows(ad.obj ?? []);
    } finally {
      setAnalyticsLoading(false);
    }
  }, [g.id, range]);

  const loadClients = useCallback(async () => {
    setClientsLoading(true);
    try {
      const msg = await HttpUtil.get<GroupClientRow[]>(`/panel/api/groups/clients/${g.id}`, undefined, { silent: true });
      if (msg?.success) setClients(msg.obj ?? []);
    } finally {
      setClientsLoading(false);
    }
  }, [g.id]);

  useEffect(() => {
    void loadAnalytics();
    void loadClients();
  }, [loadAnalytics, loadClients]);

  useEffect(() => {
    if (trendUser == null) {
      setTrendPoints([]);
      return;
    }
    const p = rangeParams(range);
    void HttpUtil.get<UsagePoint[]>(
      `/panel/api/groups/usage/admin-timeseries/${g.id}`,
      { ...p, userId: trendUser },
      { silent: true },
    ).then((msg) => {
      if (msg?.success) setTrendPoints(msg.obj ?? []);
    });
  }, [g.id, range, trendUser]);

  const bulk = async (action: string) => {
    const msg = await HttpUtil.post(`/panel/api/groups/clients-action/${g.id}`, { emails: selected, action });
    if (msg?.success) {
      setSelected([]);
      void loadClients();
      onChanged();
    }
  };

  const maxAdminUsage = Math.max(1, ...adminRows.map((r) => r.usedTraffic));
  const chartLabels = points.map((p) =>
    range === '24h'
      ? new Date(p.start * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
      : new Date(p.start * 1000).toLocaleDateString(),
  );

  return (
    <Space direction="vertical" size={16} style={{ width: '100%', padding: '4px 8px' }}>
      <Row gutter={32}>
        <Col xs={24} md={12}>
          <Text strong>{k('basicInfo')}</Text>
          <div style={{ marginTop: 6 }}>
            <MetaRow label={k('name')}>{g.name}</MetaRow>
            <MetaRow label={k('note')}>{g.note || '—'}</MetaRow>
            <MetaRow label={k('coefficient')}>×{g.usageCoefficient}</MetaRow>
            <MetaRow label={k('users')}>{view.userCount}</MetaRow>
            <MetaRow label={k('inbounds')}>{view.inbounds.length}</MetaRow>
            <MetaRow label={k('status')}>
              {g.frozen ? k('frozen') : k('active')}
              {view.broken ? ` · ${k('broken')}` : ''}
            </MetaRow>
          </div>
        </Col>
        <Col xs={24} md={12}>
          <Text strong>{k('totalUsage')}</Text>
          <div style={{ marginTop: 6 }}>
            <MetaRow label={k('usage')}>{fmtBytes(g.usedTraffic)}</MetaRow>
            <MetaRow label={k('lifetime')}>{fmtBytes(g.lifetimeUsedTraffic)}</MetaRow>
            <MetaRow label={k('poolUsage')}>
              {fmtBytes(view.poolUsageBytes)}
              {g.volumeCapBytes > 0 ? ` / ${fmtBytes(g.volumeCapBytes)}` : ''}
            </MetaRow>
            <MetaRow label={k('maxClients')}>{g.maxClients > 0 ? g.maxClients : k('unlimited')}</MetaRow>
            <MetaRow label={k('assignees')}>{view.assignments.length}</MetaRow>
          </div>
        </Col>
      </Row>

      <div>
        <Space style={{ width: '100%', justifyContent: 'space-between' }}>
          <Text strong>{k('analytics')}</Text>
          <Segmented
            value={range}
            onChange={(v) => setRange(v as RangeKey)}
            options={[
              { label: k('range24h'), value: '24h' },
              { label: k('range7d'), value: '7d' },
              { label: k('range30d'), value: '30d' },
            ]}
          />
        </Space>
        <Spin spinning={analyticsLoading}>
          {points.length > 0 ? (
            <div style={{ marginTop: 8 }}>
              <Sparkline
                data={points.map((p) => p.usedTraffic)}
                labels={chartLabels}
                height={170}
                showAxes
                showTooltip
                yFormatter={(v) => fmtBytes(v)}
              />
            </div>
          ) : (
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} style={{ margin: '12px 0' }} />
          )}
        </Spin>
        {adminRows.length > 0 && (
          <div style={{ marginTop: 10 }}>
            <Text type="secondary">{k('adminDistribution')}</Text>
            {adminRows.map((r) => (
              <div key={r.userId} style={{ display: 'flex', alignItems: 'center', gap: 10, marginTop: 6 }}>
                <Text style={{ minWidth: 130 }}>{r.username || `#${r.userId}`}</Text>
                <Progress percent={Math.round((r.usedTraffic / maxAdminUsage) * 100)} showInfo={false} style={{ flex: 1 }} />
                <Text>{fmtBytes(r.usedTraffic)}</Text>
              </div>
            ))}
            <div style={{ marginTop: 12, display: 'flex', gap: 8, alignItems: 'center' }}>
              <Text type="secondary">{k('adminTrend')}</Text>
              <Select
                allowClear
                style={{ minWidth: 200 }}
                value={trendUser}
                onChange={(v) => setTrendUser(v)}
                options={adminRows.map((r) => ({ value: r.userId, label: r.username || `#${r.userId}` }))}
              />
            </div>
            {trendUser != null && trendPoints.length > 0 && (
              <div style={{ marginTop: 8 }}>
                <Sparkline
                  data={trendPoints.map((p) => p.usedTraffic)}
                  labels={trendPoints.map((p) =>
                    range === '24h'
                      ? new Date(p.start * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
                      : new Date(p.start * 1000).toLocaleDateString(),
                  )}
                  height={130}
                  showAxes
                  showTooltip
                  yFormatter={(v) => fmtBytes(v)}
                />
              </div>
            )}
          </div>
        )}
      </div>

      <div>
        <Space style={{ width: '100%', justifyContent: 'space-between' }}>
          <Text strong>
            {k('clients')} ({clients.length})
          </Text>
          <Space>
            <Button size="small" disabled={selected.length === 0} onClick={() => void bulk('enable')}>
              {k('enable')}
            </Button>
            <Button size="small" disabled={selected.length === 0} onClick={() => void bulk('disable')}>
              {k('disable')}
            </Button>
            <Button size="small" disabled={selected.length === 0} onClick={() => void bulk('reset')}>
              {k('resetTraffic')}
            </Button>
            <Popconfirm title={k('confirmBulkDelete')} onConfirm={() => void bulk('delete')}>
              <Button size="small" danger disabled={selected.length === 0}>
                {k('delete')}
              </Button>
            </Popconfirm>
          </Space>
        </Space>
        <Table<GroupClientRow>
          size="small"
          style={{ marginTop: 8 }}
          rowKey="email"
          loading={clientsLoading}
          dataSource={clients}
          pagination={{ pageSize: 10, hideOnSinglePage: true }}
          rowSelection={{
            selectedRowKeys: selected,
            onChange: (keys) => setSelected(keys as string[]),
          }}
          columns={[
            { title: k('email'), dataIndex: 'email', key: 'email' },
            {
              title: k('status'),
              key: 'enable',
              width: 90,
              render: (_: unknown, r: GroupClientRow) =>
                r.enable ? <Tag color="green">{k('active')}</Tag> : <Tag>{k('disable')}</Tag>,
            },
            {
              title: k('owner'),
              key: 'owner',
              width: 130,
              render: (_: unknown, r: GroupClientRow) => r.ownerUsername || (r.ownerUserId ? `#${r.ownerUserId}` : k('house')),
            },
            {
              title: k('group'),
              key: 'kind',
              width: 80,
              render: (_: unknown, r: GroupClientRow) => <Tag>{r.pool ? k('poolTag') : k('memberTag')}</Tag>,
            },
            {
              title: k('usage'),
              key: 'usage',
              width: 150,
              render: (_: unknown, r: GroupClientRow) =>
                `${fmtBytes(r.usageBytes)}${r.totalBytes > 0 ? ` / ${fmtBytes(r.totalBytes)}` : ''}`,
            },
            {
              title: k('expiry'),
              key: 'expiry',
              width: 120,
              render: (_: unknown, r: GroupClientRow) =>
                r.expiryTime > 0 ? new Date(r.expiryTime).toLocaleDateString() : k('unlimited'),
            },
          ]}
        />
      </div>

      <Space>
        <Button size="small" onClick={onEdit}>
          {k('edit')}
        </Button>
        {view.assignments.map((a) => (
          <Button key={a.id} size="small" onClick={() => onLimits(a)}>
            {k('limits')}: {a.username}
            {a.limitDisabled ? ` (${k('limitDisabled')})` : ''}
          </Button>
        ))}
      </Space>
    </Space>
  );
}


// ---------------------------------------------------------------------------
// Create/Edit dialog — Rebecca's 3-tab service dialog:
// Details / Admins / Inbounds, in that order.
// ---------------------------------------------------------------------------

interface SelectedInbound {
  inboundId: number;
  alias: string;
}

function GroupDialog({
  open,
  initialTab,
  editing,
  users,
  inbounds,
  k,
  onClose,
  onSaved,
  onLimits,
}: {
  open: boolean;
  initialTab: string;
  editing: GroupView | null;
  users: GroupUser[];
  inbounds: InboundLite[];
  k: KFn;
  onClose: () => void;
  onSaved: () => void;
  onLimits: (a: GroupAssignmentView) => void;
}) {
  const { t } = useTranslation();
  const [tab, setTab] = useState('details');
  const [name, setName] = useState('');
  const [note, setNote] = useState('');
  const [coefficient, setCoefficient] = useState<number | null>(1);
  const [capGB, setCapGB] = useState<number | null>(null);
  const [maxClients, setMaxClients] = useState<number | null>(null);
  const [adminSel, setAdminSel] = useState<number[]>([]);
  const [adminSearch, setAdminSearch] = useState('');
  const [inboundSel, setInboundSel] = useState<SelectedInbound[]>([]);
  const [inboundSearch, setInboundSearch] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!open) return;
    setTab(initialTab);
    setAdminSearch('');
    setInboundSearch('');
    if (editing) {
      setName(editing.group.name);
      setNote(editing.group.note);
      setCoefficient(editing.group.usageCoefficient || 1);
      setCapGB(editing.group.volumeCapBytes > 0 ? editing.group.volumeCapBytes / GB : null);
      setMaxClients(editing.group.maxClients > 0 ? editing.group.maxClients : null);
      setAdminSel(editing.assignments.map((a) => a.userId));
      setInboundSel(
        [...editing.inbounds]
          .sort((a, b) => a.sort - b.sort || a.inboundId - b.inboundId)
          .map((ib) => ({ inboundId: ib.inboundId, alias: ib.alias })),
      );
    } else {
      setName('');
      setNote('');
      setCoefficient(1);
      setCapGB(null);
      setMaxClients(null);
      setAdminSel([]);
      setInboundSel([]);
    }
  }, [open, editing, initialTab]);

  const assignmentByUser = useMemo(() => {
    const m = new Map<number, GroupAssignmentView>();
    (editing?.assignments ?? []).forEach((a) => m.set(a.userId, a));
    return m;
  }, [editing]);

  const filteredUsers = useMemo(() => {
    const q = adminSearch.trim().toLowerCase();
    if (!q) return users;
    return users.filter((u) => u.username.toLowerCase().includes(q));
  }, [users, adminSearch]);

  const availableInbounds = useMemo(() => {
    const chosen = new Set(inboundSel.map((s) => s.inboundId));
    const q = inboundSearch.trim().toLowerCase();
    return inbounds.filter(
      (ib) => !chosen.has(ib.id) && (!q || ib.remark.toLowerCase().includes(q) || String(ib.id) === q),
    );
  }, [inbounds, inboundSel, inboundSearch]);

  const move = (idx: number, dir: 'top' | 'up' | 'down') => {
    setInboundSel((prev) => {
      const next = [...prev];
      const [item] = next.splice(idx, 1);
      if (dir === 'top') next.unshift(item);
      else if (dir === 'up') next.splice(Math.max(0, idx - 1), 0, item);
      else next.splice(Math.min(next.length, idx + 1), 0, item);
      return next;
    });
  };

  const save = async () => {
    if (!name.trim()) return;
    setSaving(true);
    try {
      const payload = {
        name: name.trim(),
        note: note.trim(),
        volumeCapBytes: Math.round((capGB ?? 0) * GB),
        maxClients: maxClients ?? 0,
        usageCoefficient: coefficient ?? 1,
      };
      let groupId = editing?.group.id;
      if (editing) {
        const msg = await HttpUtil.post(`/panel/api/groups/update/${groupId}`, payload);
        if (!msg?.success) {
          return;
        }
      } else {
        const msg = await HttpUtil.post<Group>('/panel/api/groups/add', payload);
        if (!msg?.success || !msg.obj) {
          return;
        }
        groupId = msg.obj.id;
      }
      if (groupId == null) return;
      const ibMsg = await HttpUtil.post(`/panel/api/groups/inbounds/${groupId}`, {
        inbounds: inboundSel.map((s, i) => ({ inboundId: s.inboundId, alias: s.alias, sort: i })),
      });
      if (!ibMsg?.success) {
        return;
      }
      // Assignment diff (super-side checkboxes own the assignment set).
      const before = new Set(editing?.assignments.map((a) => a.userId) ?? []);
      const after = new Set(adminSel);
      for (const uid of after) {
        if (!before.has(uid)) {
          await HttpUtil.post(`/panel/api/groups/assign/${groupId}`, { userId: uid }, { silent: true });
        }
      }
      for (const uid of before) {
        if (!after.has(uid)) {
          await HttpUtil.post(`/panel/api/groups/unassign/${groupId}`, { userId: uid }, { silent: true });
        }
      }
      onSaved();
    } finally {
      setSaving(false);
    }
  };

  const detailsTab = (
    <Space direction="vertical" size={14} style={{ width: '100%' }}>
      <Row gutter={12}>
        <Col span={12}>
          <Text type="secondary">{k('name')} *</Text>
          <Input value={name} onChange={(e) => setName(e.target.value)} />
        </Col>
        <Col span={12}>
          <Text type="secondary">{k('coefficient')}</Text>
          <InputNumber
            style={{ width: '100%' }}
            min={0.01}
            max={100}
            step={0.01}
            value={coefficient}
            onChange={(v) => setCoefficient(v)}
          />
        </Col>
      </Row>
      <div>
        <Text type="secondary">{k('note')}</Text>
        <Input.TextArea rows={2} value={note} onChange={(e) => setNote(e.target.value)} />
      </div>
      <Card size="small" title={k('poolSection')}>
        <Row gutter={12}>
          <Col span={12}>
            <Text type="secondary">{k('volumeCap')}</Text>
            <InputNumber
              style={{ width: '100%' }}
              min={0}
              placeholder={k('unlimited')}
              value={capGB}
              onChange={(v) => setCapGB(v)}
            />
          </Col>
          <Col span={12}>
            <Text type="secondary">{k('maxClients')}</Text>
            <InputNumber
              style={{ width: '100%' }}
              min={0}
              placeholder={k('unlimited')}
              value={maxClients}
              onChange={(v) => setMaxClients(v)}
            />
          </Col>
        </Row>
        {editing && (
          <div style={{ marginTop: 10 }}>
            <Text type="secondary">{k('status')}: </Text>
            {editing.group.frozen ? <Tag color="blue">{k('frozen')}</Tag> : <Tag color="green">{k('active')}</Tag>}
            {editing.broken && <Tag color="red">{k('broken')}</Tag>}
          </div>
        )}
      </Card>
    </Space>
  );

  const adminsTab = (
    <Space direction="vertical" size={10} style={{ width: '100%' }}>
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 8,
          border: '1px solid var(--ant-color-border, #d9d9d9)',
          borderRadius: 8,
          padding: '8px 12px',
        }}
      >
        <Checkbox
          checked={users.length > 0 && adminSel.length === users.length}
          indeterminate={adminSel.length > 0 && adminSel.length < users.length}
          onChange={(e) => setAdminSel(e.target.checked ? users.map((u) => u.id) : [])}
        />
        <Text strong>{k('selectAllAdmins')}</Text>
        <Tag>
          {adminSel.length} / {users.length}
        </Tag>
      </div>
      <Input
        allowClear
        prefix={<SearchOutlined />}
        placeholder={k('searchAdmins')}
        value={adminSearch}
        onChange={(e) => setAdminSearch(e.target.value)}
      />
      <div style={{ maxHeight: 320, overflowY: 'auto' }}>
        {filteredUsers.length === 0 && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={k('noAdminsFound')} />}
        {filteredUsers.map((u) => {
          const a = assignmentByUser.get(u.id);
          const checked = adminSel.includes(u.id);
          return (
            <div
              key={u.id}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 8,
                padding: '7px 10px',
                borderRadius: 8,
              }}
            >
              <Checkbox
                checked={checked}
                onChange={(e) =>
                  setAdminSel((prev) => (e.target.checked ? [...prev, u.id] : prev.filter((x) => x !== u.id)))
                }
              />
              <Text strong>{u.username}</Text>
              {u.isReseller && <Tag>{t('pages.admins.reseller', 'Reseller')}</Tag>}
              {a && (
                <Text type="secondary" style={{ fontSize: 12 }}>
                  {fmtBytes(a.usedTraffic)}
                  {a.dataLimit > 0 ? ` / ${fmtBytes(a.dataLimit)}` : ''}
                  {a.limitDisabled ? ` · ${k('limitDisabled')}` : ''}
                </Text>
              )}
              <span style={{ flex: 1 }} />
              {a && (
                <Button size="small" onClick={() => onLimits(a)}>
                  {k('limits')}
                </Button>
              )}
            </div>
          );
        })}
      </div>
    </Space>
  );

  const inboundsTab = (
    <Row gutter={16}>
      <Col span={12}>
        <Text strong>{k('availableInbounds')}</Text>
        <Input
          allowClear
          size="small"
          prefix={<SearchOutlined />}
          placeholder={k('searchInbounds')}
          value={inboundSearch}
          onChange={(e) => setInboundSearch(e.target.value)}
          style={{ margin: '8px 0' }}
        />
        <div style={{ maxHeight: 340, overflowY: 'auto' }}>
          {availableInbounds.length === 0 && (
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={k('noInboundsLeft')} />
          )}
          {availableInbounds.map((ib) => (
            <div
              key={ib.id}
              onClick={() => setInboundSel((prev) => [...prev, { inboundId: ib.id, alias: ib.remark }])}
              style={{ padding: '7px 10px', borderRadius: 8, cursor: 'pointer' }}
            >
              <Text strong>{ib.remark || `#${ib.id}`}</Text>
              <div>
                <Text type="secondary" style={{ fontSize: 12 }}>
                  {[ib.protocol, ib.tag].filter(Boolean).join(' · ') || `#${ib.id}`}
                </Text>
              </div>
            </div>
          ))}
        </div>
      </Col>
      <Col span={12}>
        <Text strong>
          {k('selectedInbounds')} ({inboundSel.length})
        </Text>
        <div style={{ maxHeight: 376, overflowY: 'auto', marginTop: 8 }}>
          {inboundSel.length === 0 && (
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={k('noInboundsSelected')} />
          )}
          {inboundSel.map((s, idx) => {
            const ib = inbounds.find((x) => x.id === s.inboundId);
            return (
              <div
                key={s.inboundId}
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 6,
                  padding: '6px 8px',
                  border: '1px solid var(--ant-color-border, #d9d9d9)',
                  borderRadius: 8,
                  marginBottom: 6,
                }}
              >
                <Text type="secondary">#{idx + 1}</Text>
                <div style={{ flex: 1, minWidth: 0 }}>
                  <Text strong ellipsis>
                    {ib?.remark || `#${s.inboundId}`}
                  </Text>
                  <Input
                    size="small"
                    value={s.alias}
                    placeholder={k('alias')}
                    onChange={(e) =>
                      setInboundSel((prev) => prev.map((x, i) => (i === idx ? { ...x, alias: e.target.value } : x)))
                    }
                  />
                </div>
                <Space size={0} direction="vertical">
                  <Button size="small" type="text" icon={<VerticalAlignTopOutlined />} title={k('moveTop')} onClick={() => move(idx, 'top')} />
                  <Button size="small" type="text" icon={<ArrowUpOutlined />} title={k('moveUp')} onClick={() => move(idx, 'up')} />
                  <Button size="small" type="text" icon={<ArrowDownOutlined />} title={k('moveDown')} onClick={() => move(idx, 'down')} />
                  <Button
                    size="small"
                    type="text"
                    danger
                    icon={<CloseOutlined />}
                    title={k('remove')}
                    onClick={() => setInboundSel((prev) => prev.filter((_, i) => i !== idx))}
                  />
                </Space>
              </div>
            );
          })}
        </div>
      </Col>
    </Row>
  );

  return (
    <Modal
      open={open}
      width={860}
      title={
        <Space>
          <span
            style={{
              display: 'inline-flex',
              width: 34,
              height: 34,
              borderRadius: '50%',
              alignItems: 'center',
              justifyContent: 'center',
              background: 'var(--ant-color-primary-bg, #e6f4ff)',
            }}
          >
            <PlusOutlined />
          </span>
          <span>
            <div>{editing ? k('editTitle') : k('createTitle')}</div>
            {editing && (
              <Text type="secondary" style={{ fontSize: 12 }}>
                {editing.group.name}
              </Text>
            )}
          </span>
        </Space>
      }
      onCancel={onClose}
      footer={
        <div style={{ display: 'flex', justifyContent: 'space-between' }}>
          <Button onClick={onClose}>{t('common.cancel', 'Cancel')}</Button>
          <Button type="primary" loading={saving} disabled={!name.trim()} onClick={() => void save()}>
            {editing ? k('edit') : k('add')}
          </Button>
        </div>
      }
    >
      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          { key: 'details', label: k('tabDetails'), children: detailsTab },
          { key: 'admins', label: k('tabAdmins'), children: adminsTab },
          { key: 'inbounds', label: k('tabInbounds'), children: inboundsTab },
        ]}
      />
    </Modal>
  );
}

// ---------------------------------------------------------------------------
// Per-assignee limits dialog (Rebecca's admin-limit editor field order).
// ---------------------------------------------------------------------------

function LimitsDialog({
  group,
  assignment,
  k,
  onClose,
  onSaved,
}: {
  group: GroupView;
  assignment: GroupAssignmentView;
  k: KFn;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [mode, setMode] = useState(assignment.trafficLimitMode || 'used');
  const [dataLimitGB, setDataLimitGB] = useState<number | null>(
    assignment.dataLimit > 0 ? assignment.dataLimit / GB : null,
  );
  const [usersLimit, setUsersLimit] = useState<number | null>(assignment.usersLimit > 0 ? assignment.usersLimit : null);
  const [showTraffic, setShowTraffic] = useState(assignment.showUserTraffic);
  const [coefficient, setCoefficient] = useState<number | null>(assignment.usageCoefficient);
  const [delEnabled, setDelEnabled] = useState(assignment.deleteUserUsageLimitEnabled);
  const [delLimitGB, setDelLimitGB] = useState<number | null>(
    assignment.deleteUserUsageLimit > 0 ? assignment.deleteUserUsageLimit / GB : null,
  );
  const [saving, setSaving] = useState(false);

  const save = async () => {
    setSaving(true);
    try {
      const msg = await HttpUtil.post(`/panel/api/groups/admins/${group.group.id}`, {
        userId: assignment.userId,
        dataLimit: Math.round((dataLimitGB ?? 0) * GB),
        usersLimit: usersLimit ?? 0,
        trafficLimitMode: mode,
        showUserTraffic: showTraffic,
        usageCoefficient: coefficient == null ? '' : String(coefficient),
        deleteUserUsageLimitEnabled: delEnabled,
        deleteUserUsageLimit: Math.round((delLimitGB ?? 0) * GB),
      });
      if (msg?.success) onSaved();
    } finally {
      setSaving(false);
    }
  };

  const resetDeleted = async () => {
    const msg = await HttpUtil.post(`/panel/api/groups/reset-deleted-usage/${group.group.id}`, {
      userId: assignment.userId,
    });
    if (msg?.success) onSaved();
  };

  return (
    <Modal
      open
      title={`${k('limitsTitle')} — ${assignment.username}`}
      onCancel={onClose}
      footer={
        <div style={{ display: 'flex', justifyContent: 'space-between' }}>
          <Button onClick={onClose}>{k('done')}</Button>
          <Button type="primary" loading={saving} onClick={() => void save()}>
            {k('edit')}
          </Button>
        </div>
      }
    >
      <Space direction="vertical" size={14} style={{ width: '100%' }}>
        <div>
          <Text type="secondary">{k('limitMode')}</Text>
          <div>
            <Radio.Group value={mode} onChange={(e) => setMode(e.target.value)}>
              <Radio value="used">{k('modeUsed')}</Radio>
              <Radio value="created">{k('modeCreated')}</Radio>
            </Radio.Group>
          </div>
        </div>
        <Row gutter={12}>
          <Col span={12}>
            <Text type="secondary">{k('dataLimit')}</Text>
            <InputNumber
              style={{ width: '100%' }}
              min={0}
              placeholder={k('unlimited')}
              value={dataLimitGB}
              onChange={(v) => setDataLimitGB(v)}
            />
          </Col>
          <Col span={12}>
            <Text type="secondary">{k('usersLimit')}</Text>
            <InputNumber
              style={{ width: '100%' }}
              min={0}
              placeholder={k('unlimited')}
              value={usersLimit}
              onChange={(v) => setUsersLimit(v)}
            />
          </Col>
        </Row>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <Text>{k('showUserTraffic')}</Text>
          <Switch checked={showTraffic} onChange={setShowTraffic} />
        </div>
        <div>
          <Text type="secondary">
            {k('coefficient')} ({k('coefficientInherit')}: ×{group.group.usageCoefficient})
          </Text>
          <InputNumber
            style={{ width: '100%' }}
            min={0.01}
            max={100}
            step={0.01}
            placeholder={k('coefficientInherit')}
            value={coefficient}
            onChange={(v) => setCoefficient(v)}
          />
        </div>
        <Card size="small">
          <Space direction="vertical" size={10} style={{ width: '100%' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <Text>
                {k('deletedUsage')}: <Text strong>{fmtBytes(assignment.deletedUsersUsage)}</Text>
              </Text>
              <Popconfirm title={k('resetDeleted')} onConfirm={() => void resetDeleted()}>
                <Button size="small">{k('resetDeleted')}</Button>
              </Popconfirm>
            </div>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <Text>{k('deletedLimitEnable')}</Text>
              <Switch checked={delEnabled} onChange={setDelEnabled} />
            </div>
            {delEnabled && (
              <div>
                <Text type="secondary">{k('deletedLimit')}</Text>
                <InputNumber
                  style={{ width: '100%' }}
                  min={0}
                  value={delLimitGB}
                  onChange={(v) => setDelLimitGB(v)}
                    />
              </div>
            )}
          </Space>
        </Card>
        <Text type="secondary">
          {k('usage')}: {fmtBytes(assignment.usedTraffic)} · {k('lifetime')}: {fmtBytes(assignment.lifetimeUsedTraffic)}
          {assignment.limitDisabled ? ` · ${k('limitDisabled')}` : ''}
        </Text>
      </Space>
    </Modal>
  );
}

// ---------------------------------------------------------------------------
// One-click assignment transfer with name-based pickers (PW §8).
// ---------------------------------------------------------------------------

function TransferModal({
  view,
  users,
  k,
  onClose,
  onDone,
}: {
  view: GroupView;
  users: GroupUser[];
  k: KFn;
  onClose: () => void;
  onDone: () => void;
}) {
  const [from, setFrom] = useState<number | undefined>(undefined);
  const [to, setTo] = useState<number | undefined>(undefined);
  const [saving, setSaving] = useState(false);

  const go = async () => {
    if (from == null || to == null) return;
    setSaving(true);
    try {
      const msg = await HttpUtil.post(`/panel/api/groups/transfer/${view.group.id}`, { fromUserId: from, toUserId: to });
      if (msg?.success) onDone();
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open
      title={`${k('transfer')} — ${view.group.name}`}
      onCancel={onClose}
      footer={
        <div style={{ display: 'flex', justifyContent: 'space-between' }}>
          <Button onClick={onClose}>{k('done')}</Button>
          <Button type="primary" loading={saving} disabled={from == null || to == null || from === to} onClick={() => void go()}>
            {k('transfer')}
          </Button>
        </div>
      }
    >
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <div>
          <Text type="secondary">{k('fromUserId')}</Text>
          <Select
            style={{ width: '100%' }}
            value={from}
            onChange={setFrom}
            options={view.assignments.map((a) => ({ value: a.userId, label: a.username || `#${a.userId}` }))}
          />
        </div>
        <div>
          <Text type="secondary">{k('toUserId')}</Text>
          <Select
            style={{ width: '100%' }}
            value={to}
            onChange={setTo}
            options={users
              .filter((u) => u.id !== from)
              .map((u) => ({ value: u.id, label: u.username }))}
          />
        </div>
      </Space>
    </Modal>
  );
}
