import { useCallback, useMemo, useState, type Key } from 'react';
import { useLocation, useSearchParams } from 'react-router';
import { useTranslation } from 'react-i18next';
import {
  Button,
  Card,
  Checkbox,
  Dropdown,
  Input,
  Select,
  Space,
  Switch,
  Table,
  Tooltip,
  type MenuProps,
} from 'antd';
import {
  PlusOutlined,
  MenuOutlined,
  MoreOutlined,
  ExportOutlined,
  ImportOutlined,
  ReloadOutlined,
  InfoCircleOutlined,
  DeleteOutlined,
  SearchOutlined,
  SortAscendingOutlined,
} from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import { activateOnKey } from '@/utils/a11y';

import { buildRowActionsMenu } from './RowActions';
import { useInboundColumns } from './useInboundColumns';
import { buildHostRemarksByInboundId, formatHostRemarksLabel } from './helpers';
import InboundStatsModal from './InboundStatsModal';
import type { DBInboundRecord, GeneralAction, InboundListProps, RowAction } from './types';
import './InboundList.css';

function HostRemarksSuffix({ remarks }: { remarks: string[] }) {
  if (remarks.length === 0) return null;
  const { display, full } = formatHostRemarksLabel(remarks);
  return (
    <Tooltip title={full}>
      <span className="inbound-host-remarks"> ({display})</span>
    </Tooltip>
  );
}

export default function InboundList({
  dbInbounds,
  clientCount,
  lastOnlineMap: _lastOnlineMap,
  inboundSpeed,
  expireDiff,
  trafficDiff,
  pageSize,
  isMobile,
  subEnable,
  nodesById,
  hasActiveNode,
  hosts,
  onAddInbound,
  onRefresh,
  onGeneralAction,
  onRowAction,
  onBulkDelete,
}: InboundListProps) {
  const { t } = useTranslation();
  const [statsRecord, setStatsRecord] = useState<DBInboundRecord | null>(null);
  const [selectedRowKeys, setSelectedRowKeys] = useState<number[]>([]);
  // Node filter (#4997): 'all' shows everything, 0 is the local-panel
  // sentinel (inbounds without a nodeId), otherwise a node id. Session-only.
  const [nodeFilter, setNodeFilter] = useState<number | 'all'>('all');
  // Rebecca toolbar: protocol filter + a sort menu driving controlled
  // column sort state (headers and menu share the same state).
  const [protocolFilter, setProtocolFilter] = useState<string>('all');
  const [sortState, setSortState] = useState<{ key: string; order: 'asc' | 'desc' } | null>(null);
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const searchParam = searchParams.get('search');
  const [searchKey, setSearchKey] = useState(() => searchParam || '');
  const [prevLocationKey, setPrevLocationKey] = useState(location.key);

  if (location.key !== prevLocationKey) {
    setPrevLocationKey(location.key);
    if (searchParam !== null) {
      setSearchKey(searchParam);
    }
  }

  const showNodeFilter = useMemo(
    () => nodesById.size > 0 || dbInbounds.some((ib) => ib.nodeId != null),
    [nodesById, dbInbounds],
  );

  const nodeFilterOptions = useMemo(
    () => [
      { value: 'all' as const, label: t('pages.clients.filters.nodes') },
      { value: 0, label: t('pages.clients.filters.localPanel') },
      ...Array.from(nodesById.values()).map((n) => ({ value: n.id, label: n.name || `#${n.id}` })),
    ],
    [nodesById, t],
  );

  const hostRemarksByInboundId = useMemo(() => buildHostRemarksByInboundId(hosts), [hosts]);

  const protocolOptions = useMemo(() => {
    const protocols = [...new Set(dbInbounds.map((ib) => ib.protocol))].sort();
    return [
      { value: 'all', label: t('all') },
      ...protocols.map((p) => ({ value: p, label: p })),
    ];
  }, [dbInbounds, t]);

  const visibleInbounds = useMemo(() => {
    let list = dbInbounds;
    if (protocolFilter !== 'all') list = list.filter((ib) => ib.protocol === protocolFilter);
    if (nodeFilter === 0) list = list.filter((ib) => ib.nodeId == null);
    else if (nodeFilter !== 'all') list = list.filter((ib) => ib.nodeId === nodeFilter);
    const q = searchKey.trim().toLowerCase();
    if (!q) return list;
    return list.filter((ib) => {
      if ((ib.remark || '').toLowerCase().includes(q)) return true;
      if (String(ib.port).includes(q)) return true;
      if ((ib.protocol || '').toLowerCase().includes(q)) return true;
      const hostRemarks = hostRemarksByInboundId.get(ib.id) ?? [];
      return hostRemarks.some((remark) => remark.toLowerCase().includes(q));
    });
  }, [dbInbounds, protocolFilter, nodeFilter, searchKey, hostRemarksByInboundId]);

  const displayInbounds = useMemo(() => {
    if (!sortState) return visibleInbounds;
    const dir = sortState.order === 'desc' ? -1 : 1;
    const text = (a?: string | null, b?: string | null) =>
      (a || '').localeCompare(b || '', undefined, { numeric: true, sensitivity: 'base' });
    const value = (r: DBInboundRecord): number | string => {
      switch (sortState.key) {
        case 'remark':
          return r.remark || '';
        case 'protocol':
          return r.protocol || '';
        case 'port':
          return r.port;
        case 'clients':
          return clientCount[r.id]?.clients ?? 0;
        case 'traffic':
          return r.up + r.down;
        case 'speed': {
          const s = inboundSpeed[r.id];
          return s ? s.up + s.down : 0;
        }
        case 'expiryTime':
          return r.expiryTime > 0 ? r.expiryTime : Number.MAX_SAFE_INTEGER;
        case 'subSortIndex':
          return r.subSortIndex ?? 1;
        case 'node':
          return r.nodeId == null
            ? t('pages.inbounds.localPanel')
            : nodesById.get(r.nodeId)?.name || `node #${r.nodeId}`;
        default:
          return 0;
      }
    };
    return [...visibleInbounds].sort((a, b) => {
      const va = value(a);
      const vb = value(b);
      const cmp =
        typeof va === 'string' || typeof vb === 'string'
          ? text(String(va), String(vb))
          : (va as number) - (vb as number);
      return cmp * dir;
    });
  }, [visibleInbounds, sortState, clientCount, inboundSpeed, nodesById, t]);

  const onSwitchEnable = useCallback(async (dbInbound: DBInboundRecord, next: boolean) => {
    const previous = dbInbound.enable;
    dbInbound.enable = next;
    try {
      const formData = new FormData();
      formData.append('enable', String(next));
      const msg = await HttpUtil.post(`/panel/api/inbounds/setEnable/${dbInbound.id}`, formData);
      if (!msg?.success) dbInbound.enable = previous;
    } catch {
      dbInbound.enable = previous;
    }
  }, []);

  const hasAnyRemark = useMemo(
    () =>
      dbInbounds.some((i) => typeof i.remark === 'string' && i.remark.trim() !== '') ||
      dbInbounds.some((i) => (hostRemarksByInboundId.get(i.id)?.length ?? 0) > 0),
    [dbInbounds, hostRemarksByInboundId],
  );

  const hasAnySubSortIndex = useMemo(
    () => dbInbounds.some((i) => (i.subSortIndex ?? 1) !== 1),
    [dbInbounds],
  );

  const toggleSelect = useCallback((id: number, checked: boolean) => {
    setSelectedRowKeys((prev) => {
      const next = new Set(prev);
      if (checked) next.add(id);
      else next.delete(id);
      return Array.from(next);
    });
  }, []);

  const selectAll = useCallback(
    (checked: boolean) => {
      setSelectedRowKeys(checked ? displayInbounds.map((i) => i.id) : []);
    },
    [displayInbounds],
  );

  const allSelected =
    displayInbounds.length > 0 && selectedRowKeys.length === displayInbounds.length;
  const someSelected =
    selectedRowKeys.length > 0 && selectedRowKeys.length < displayInbounds.length;

  const handleBulkDelete = useCallback(async () => {
    const ok = await onBulkDelete(selectedRowKeys);
    if (ok) setSelectedRowKeys([]);
  }, [onBulkDelete, selectedRowKeys]);

  const columns = useInboundColumns({
    hasAnyRemark,
    hasAnySubSortIndex,
    hasActiveNode,
    nodesById,
    hostRemarksByInboundId,
    clientCount,
    inboundSpeed,
    subEnable,
    expireDiff,
    trafficDiff,
    onRowAction,
    onSwitchEnable,
    sortKey: sortState?.key ?? null,
    sortOrder: sortState?.order ?? null,
  });

  const tableScrollX = useMemo(
    () => columns.reduce((sum, c) => sum + (typeof c.width === 'number' ? c.width : 0), 0),
    [columns],
  );

  const paginationFor = (rows: DBInboundRecord[]) => {
    const size = pageSize > 0 ? pageSize : rows.length || 1;
    return { pageSize: size, showSizeChanger: false, hideOnSinglePage: true };
  };

  const generalActionsMenu: MenuProps = {
    items: [
      {
        key: 'import',
        icon: <ImportOutlined aria-hidden />,
        label: t('pages.inbounds.importInbound'),
      },
      { key: 'export', icon: <ExportOutlined aria-hidden />, label: t('pages.inbounds.export') },
      ...(subEnable
        ? [
            {
              key: 'subs',
              icon: <ExportOutlined aria-hidden />,
              label: `${t('pages.inbounds.export')} — ${t('pages.settings.subSettings')}`,
            },
          ]
        : []),
      {
        key: 'resetInbounds',
        icon: <ReloadOutlined aria-hidden />,
        label: t('pages.inbounds.resetAllTraffic'),
      },
    ],
    onClick: ({ key }) => onGeneralAction(key as GeneralAction),
  };

  const sortMenuItems: MenuProps['items'] = [
    { key: 'remark', label: t('pages.inbounds.remark') },
    { key: 'protocol', label: t('pages.inbounds.protocol') },
    { key: 'port', label: t('pages.inbounds.port') },
    { key: 'clients', label: t('clients') },
    { key: 'traffic', label: t('pages.inbounds.traffic') },
    { key: 'speed', label: t('pages.inbounds.speed') },
    { key: 'expiryTime', label: t('pages.inbounds.expireDate') },
    { type: 'divider' as const },
    { key: '__clear', label: t('clear') },
  ];

  const onSortMenuClick: MenuProps['onClick'] = ({ key }) => {
    if (key === '__clear') {
      setSortState(null);
      return;
    }
    setSortState((prev) =>
      prev?.key === key
        ? { key, order: prev.order === 'asc' ? 'desc' : 'asc' }
        : { key, order: 'asc' },
    );
  };

  return (
    <Card
      hoverable
      title={
        <div className="rb-list-toolbar">
          <Input
            value={searchKey}
            onChange={(e) => setSearchKey(e.target.value)}
            placeholder={t('search')}
            allowClear
            prefix={<SearchOutlined aria-hidden />}
            style={{ maxWidth: isMobile ? 130 : 260, flex: '1 1 150px' }}
            aria-label={t('search')}
          />
          <Dropdown trigger={['click']} menu={{ items: sortMenuItems, onClick: onSortMenuClick }}>
            <Button icon={<SortAscendingOutlined aria-hidden />} aria-label={t('sort')}>
              {!isMobile && t('sort')}
            </Button>
          </Dropdown>
          <Select
            value={protocolFilter}
            onChange={(v) => setProtocolFilter(v)}
            options={protocolOptions}
            style={{ minWidth: isMobile ? 100 : 150 }}
            aria-label={t('pages.inbounds.protocol')}
          />
          {showNodeFilter && (
            <Select
              value={nodeFilter}
              onChange={(v) => setNodeFilter(v)}
              options={nodeFilterOptions}
              showSearch
              popupMatchSelectWidth={false}
              style={{ minWidth: isMobile ? 90 : 140 }}
              aria-label={t('pages.clients.filters.nodes')}
            />
          )}
          <span className="rb-list-toolbar-spacer" />
          <Dropdown trigger={['click']} menu={generalActionsMenu}>
            <Button
              icon={<MenuOutlined aria-hidden />}
              aria-label={t('pages.inbounds.generalActions')}
            >
              {!isMobile && t('pages.inbounds.generalActions')}
            </Button>
          </Dropdown>
          <Button icon={<ReloadOutlined aria-hidden />} onClick={onRefresh} aria-label={t('refresh')}>
            {!isMobile && t('refresh')}
          </Button>
          <Button
            type="primary"
            onClick={onAddInbound}
            icon={<PlusOutlined aria-hidden />}
            aria-label={t('pages.inbounds.addInbound')}
          >
            {!isMobile && t('pages.inbounds.addInbound')}
          </Button>
        </div>
      }
    >
      <Space orientation="vertical" style={{ width: '100%' }}>
        {selectedRowKeys.length > 0 && (
          <div className="rb-selection-bar">
            <span className="rb-selection-count">
              {t('pages.inbounds.selectedCount', { count: selectedRowKeys.length })}
            </span>
            <Button danger size="small" icon={<DeleteOutlined aria-hidden />} onClick={handleBulkDelete}>
              {t('delete')}
            </Button>
            <Button size="small" type="text" onClick={() => setSelectedRowKeys([])}>
              {t('clear')}
            </Button>
          </div>
        )}
        {isMobile ? (
          <div className="inbound-cards">
            {displayInbounds.length === 0 ? (
              <div className="card-empty">
                <ImportOutlined aria-hidden style={{ fontSize: 28, opacity: 0.5 }} />
                <div>{t('noData')}</div>
              </div>
            ) : (
              <>
                <div className="card-bulk-bar">
                  <Checkbox
                    checked={allSelected}
                    indeterminate={someSelected}
                    onChange={(e) => selectAll(e.target.checked)}
                  >
                    {t('pages.inbounds.selectAll')}
                  </Checkbox>
                  {selectedRowKeys.length > 0 && (
                    <span className="bulk-count">{selectedRowKeys.length}</span>
                  )}
                </div>
                {displayInbounds.map((record) => (
                  <div
                    key={record.id}
                    className={`inbound-card${selectedRowKeys.includes(record.id) ? ' is-selected' : ''}`}
                  >
                    <div className="card-head">
                      <Checkbox
                        checked={selectedRowKeys.includes(record.id)}
                        onChange={(e) => toggleSelect(record.id, e.target.checked)}
                      />
                      <span className="card-id">#{record.id}</span>
                      <span className="tag-name">
                        <span className="inbound-remark">{record.remark}</span>
                        <HostRemarksSuffix remarks={hostRemarksByInboundId.get(record.id) ?? []} />
                      </span>
                      <div className="card-actions">
                        <Tooltip title={t('pages.inbounds.inboundInfo')}>
                          <InfoCircleOutlined
                            className="row-action-trigger"
                            role="button"
                            tabIndex={0}
                            aria-label={t('pages.inbounds.inboundInfo')}
                            onClick={() => setStatsRecord(record)}
                            onKeyDown={activateOnKey(() => setStatsRecord(record))}
                          />
                        </Tooltip>
                        <Switch
                          aria-label={t('pages.inbounds.enable')}
                          checked={record.enable}
                          size="small"
                          onChange={(next) => onSwitchEnable(record, next)}
                        />
                        <Dropdown
                          trigger={['click']}
                          placement="bottomRight"
                          menu={{
                            items: buildRowActionsMenu({
                              record,
                              subEnable,
                              t,
                              isMobile: true,
                              hasClients: (clientCount[record.id]?.clients || 0) > 0,
                            }),
                            onClick: ({ key }) =>
                              onRowAction({ key: key as RowAction, dbInbound: record }),
                          }}
                        >
                          <Button
                            type="text"
                            size="small"
                            className="row-action-trigger"
                            icon={<MoreOutlined aria-hidden />}
                            aria-label={t('more')}
                          />
                        </Dropdown>
                      </div>
                    </div>
                  </div>
                ))}
              </>
            )}
          </div>
        ) : (
          <Table
            columns={columns}
            dataSource={displayInbounds}
            rowKey={(r) => r.id}
            rowSelection={{
              selectedRowKeys,
              onChange: (keys: Key[]) => setSelectedRowKeys(keys as number[]),
            }}
            onChange={(_, __, sorter) => {
              const s = Array.isArray(sorter) ? sorter[0] : sorter;
              if (!s?.order || !s.columnKey) {
                setSortState(null);
              } else {
                setSortState({
                  key: String(s.columnKey),
                  order: s.order === 'descend' ? 'desc' : 'asc',
                });
              }
            }}
            pagination={paginationFor(displayInbounds)}
            scroll={{ x: tableScrollX }}
            style={{ marginTop: 10 }}
            size="small"
            locale={{
              emptyText: (
                <div className="card-empty">
                  <ImportOutlined aria-hidden style={{ fontSize: 32, marginBottom: 8 }} />
                  <div>{t('noData')}</div>
                </div>
              ),
            }}
          />
        )}
      </Space>

      <InboundStatsModal
        open={isMobile && !!statsRecord}
        record={statsRecord}
        hasActiveNode={hasActiveNode}
        nodesById={nodesById}
        clientCount={clientCount}
        inboundSpeed={inboundSpeed}
        trafficDiff={trafficDiff}
        expireDiff={expireDiff}
        onClose={() => setStatsRecord(null)}
      />
    </Card>
  );
}
