import { useMemo, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Card, Popover, Space, Switch, Table, Tag, Tooltip } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  DeleteOutlined,
  EditOutlined,
  GlobalOutlined,
  HolderOutlined,
} from '@ant-design/icons';

import type { HostRecord } from '@/api/queries/useHostsQuery';
import type { InboundOption } from '@/schemas/client';
import { usePointerRowReorder, type PointerRowDrop } from '@/hooks/usePointerRowReorder';
import './HostList.css';

interface HostListProps {
  hosts: HostRecord[];
  inboundOptions: InboundOption[];
  loading?: boolean;
  isMobile?: boolean;
  selectedGroupIds: string[];
  onSelectionChange: (groupIds: string[]) => void;
  onEdit: (host: HostRecord) => void;
  onDelete: (host: HostRecord) => void;
  onToggleEnable: (host: HostRecord, next: boolean) => void;
  onMove: (host: HostRecord, dir: 'up' | 'down') => void;
  onReorder: (groupIds: string[]) => void;
  reordering?: boolean;
}

const INBOUND_PROTOCOL_COLORS: Record<string, string> = {
  vless: 'blue',
  vmess: 'geekblue',
  trojan: 'volcano',
  shadowsocks: 'magenta',
  hysteria: 'cyan',
  hysteria2: 'green',
  wireguard: 'gold',
  amneziawg: 'yellow',
  http: 'purple',
  mixed: 'lime',
  tunnel: 'orange',
  tuic: 'orange',
  masque: 'red',
};

export function sortHosts(hosts: HostRecord[]): HostRecord[] {
  return [...hosts].sort((a, b) => {
    const sa = a.sortOrder ?? 0;
    const sb = b.sortOrder ?? 0;
    if (sa !== sb) return sa - sb;
    const ar = a.remark || '';
    const br = b.remark || '';
    if (ar !== br) return ar < br ? -1 : 1;
    return a.groupId < b.groupId ? -1 : a.groupId > b.groupId ? 1 : 0;
  });
}

function hostDropDestination(keys: string[], { from, to, after }: PointerRowDrop<string>) {
  const source = keys.indexOf(from);
  const slot = keys.indexOf(to) + (after ? 1 : 0);
  return slot - (source < slot ? 1 : 0);
}

export default function HostList(props: HostListProps) {
  const { t } = useTranslation();
  const {
    hosts,
    inboundOptions,
    loading,
    selectedGroupIds,
    onSelectionChange,
    onEdit,
    onDelete,
    onToggleEnable,
    onMove,
    onReorder,
    reordering,
  } = props;

  const inboundsMap = useMemo(() => {
    const map = new Map<number, InboundOption>();
    for (const ib of inboundOptions) map.set(ib.id, ib);
    return map;
  }, [inboundOptions]);

  const sorted = useMemo(() => sortHosts(hosts), [hosts]);
  const tableRef = useRef<HTMLDivElement>(null);
  const keys = sorted.map((h) => h.groupId);
  const { drag, onPointerDown: onHandlePointerDown } = usePointerRowReorder({
    containerRef: tableRef,
    getRowKey: (row) => keys.find((key) => key === row.dataset.rowKey) ?? null,
    disabled: reordering || loading,
    isNoop: (drop) => keys.indexOf(drop.from) === hostDropDestination(keys, drop),
    onDrop: (drop) => {
      const ids = [...keys];
      const destination = hostDropDestination(keys, drop);
      ids.splice(ids.indexOf(drop.from), 1);
      ids.splice(destination, 0, drop.from);
      onReorder(ids);
    },
  });

  // Rebecca order: Host · Status · Address · Port · Inbound · Tags ·
  // SNI · Host · Security · Actions (PW drag/↑/↓ reorder lives in Actions).
  const overflowTags = (values: string[], max: number) => {
    const visible = values.slice(0, max);
    const overflow = values.slice(max);
    return (
      <>
        {visible.map((v) => (
          <Tag key={v} style={{ margin: 2 }}>
            {v}
          </Tag>
        ))}
        {overflow.length > 0 && (
          <Popover
            trigger="click"
            placement="bottomRight"
            content={
              <div
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 4,
                  maxWidth: 280,
                  maxHeight: 280,
                  overflowY: 'auto',
                }}
              >
                {overflow.map((v) => (
                  <Tag key={v}>{v}</Tag>
                ))}
              </div>
            }
          >
            <Tag color="default" style={{ margin: 2, cursor: 'pointer' }}>
              +{overflow.length}
            </Tag>
          </Popover>
        )}
      </>
    );
  };

  const columns: ColumnsType<HostRecord> = [
    {
      title: t('pages.hosts.fields.remark'),
      dataIndex: 'remark',
      key: 'remark',
      width: 190,
      render: (_, h) => (
        <div className="host-remark-cell">
          <span className="host-remark">{h.remark || '—'}</span>
          {h.serverDescription ? <span className="host-desc">{h.serverDescription}</span> : null}
        </div>
      ),
    },
    {
      title: t('pages.rebecca.status'),
      key: 'status',
      width: 150,
      render: (_, h) => (
        <span className="host-status-cell">
          <Switch
            size="small"
            checked={!h.isDisabled}
            aria-label={t('pages.hosts.fields.enable')}
            onChange={(next) => onToggleEnable(h, next)}
          />
          <span className={`host-status-text ${h.isDisabled ? 'is-off' : 'is-on'}`}>
            {h.isDisabled ? t('disabled') : t('enabled')}
          </span>
        </span>
      ),
    },
    {
      title: t('pages.hosts.fields.address'),
      key: 'endpoint',
      width: 240,
      render: (_, h) => {
        const addrs = h.hosts?.filter((a) => a.trim() !== '') || [];
        if (addrs.length === 0)
          return <Tag color="orange">{t('pages.hosts.fields.inheritAddress') || 'inherits'}</Tag>;
        return overflowTags(addrs, 2);
      },
    },
    {
      title: t('pages.hosts.fields.port'),
      key: 'port',
      width: 76,
      render: (_, h) => {
        let port = h.port && h.port > 0 ? h.port : null;
        if (port == null) {
          const first = (h.hosts || []).find((a) => a.trim() !== '') || '';
          const m = /:(\d{1,5})(?:[/?#]|$)/.exec(first) || /:(\d{1,5})$/.exec(first);
          if (m) port = Number(m[1]);
        }
        return port != null ? <bdi><strong>{port}</strong></bdi> : <span className="host-muted">—</span>;
      },
    },
    {
      title: t('pages.hosts.fields.inbound'),
      key: 'inbound',
      width: 180,
      render: (_, h) => {
        const ids = h.inboundIds || [];
        if (ids.length === 0) return <span className="host-muted">—</span>;
        const first = inboundsMap.get(ids[0]);
        const label = first ? first.remark || first.tag || `#${ids[0]}` : `#${ids[0]}`;
        const proto = (first?.protocol || '').toLowerCase();
        const color = INBOUND_PROTOCOL_COLORS[proto] ?? 'default';
        return (
          <div>
            <Tooltip title={label}>
              <Tag color={color} style={{ margin: 2 }}>
                {label}
              </Tag>
            </Tooltip>
            {ids.length > 1 && (
              <Popover
                trigger="click"
                placement="bottomRight"
                content={
                  <div
                    style={{
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 4,
                      maxWidth: 280,
                      maxHeight: 280,
                      overflowY: 'auto',
                    }}
                  >
                    {ids.slice(1).map((id) => {
                      const ib = inboundsMap.get(id);
                      const l = ib ? ib.remark || ib.tag || `#${id}` : `#${id}`;
                      const c =
                        INBOUND_PROTOCOL_COLORS[(ib?.protocol || '').toLowerCase()] ?? 'default';
                      return (
                        <Tag key={id} color={c}>
                          {l}
                        </Tag>
                      );
                    })}
                  </div>
                }
              >
                <Tag color="default" style={{ margin: 2, cursor: 'pointer' }}>
                  +{ids.length - 1}
                </Tag>
              </Popover>
            )}
            {proto && <div className="host-inbound-proto">{proto}</div>}
          </div>
        );
      },
    },
    {
      title: t('pages.hosts.fields.tags'),
      key: 'tags',
      width: 170,
      render: (_, h) =>
        h.tags && h.tags.length > 0 ? (
          <Space size={[0, 4]} wrap>
            {h.tags.slice(0, 2).map((tag) => (
              <Tag key={tag} color="blue">
                {tag}
              </Tag>
            ))}
            {h.tags.length > 2 && <Tag color="default">+{h.tags.length - 2}</Tag>}
          </Space>
        ) : (
          <span className="host-muted">—</span>
        ),
    },
    {
      title: t('pages.hosts.fields.sni'),
      key: 'sni',
      width: 180,
      render: (_, h) => {
        const values =
          h.snis && h.snis.length > 0 ? h.snis : h.sni && h.sni.trim() !== '' ? [h.sni] : [];
        if (values.length === 0) return <span className="host-muted">—</span>;
        return overflowTags(values, 2);
      },
    },
    {
      title: t('pages.hosts.fields.hostHeader'),
      key: 'hostHeader',
      width: 160,
      render: (_, h) =>
        h.hostHeader ? <span>{h.hostHeader}</span> : <span className="host-muted">—</span>,
    },
    {
      title: t('pages.hosts.fields.security'),
      dataIndex: 'security',
      key: 'security',
      width: 110,
      render: (security: string) =>
        security ? <Tag color="blue">{security}</Tag> : <Tag>same</Tag>,
    },
    {
      title: t('pages.hosts.fields.actions'),
      key: 'actions',
      width: 176,
      render: (_, h, idx) => {
        const count = sorted.length;
        return (
          <Space size={2}>
            <Button
              size="small"
              type="text"
              className="host-drag-handle"
              icon={<HolderOutlined aria-hidden />}
              aria-label={t('pages.hosts.dragToReorder', { name: h.remark || h.groupId })}
              disabled={reordering || loading}
              onPointerDown={(event) => onHandlePointerDown(h.groupId, event)}
            />
            <Tooltip title={t('pages.hosts.moveUp')}>
              <Button
                size="small"
                type="text"
                icon={<ArrowUpOutlined aria-hidden />}
                aria-label={t('pages.hosts.moveUp')}
                disabled={reordering || loading || idx === 0}
                onClick={() => onMove(h, 'up')}
              />
            </Tooltip>
            <Tooltip title={t('pages.hosts.moveDown')}>
              <Button
                size="small"
                type="text"
                icon={<ArrowDownOutlined aria-hidden />}
                aria-label={t('pages.hosts.moveDown')}
                disabled={reordering || loading || idx >= count - 1}
                onClick={() => onMove(h, 'down')}
              />
            </Tooltip>
            <Tooltip title={t('edit')}>
              <Button
                size="small"
                type="text"
                icon={<EditOutlined aria-hidden />}
                aria-label={t('edit')}
                onClick={() => onEdit(h)}
              />
            </Tooltip>
            <Tooltip title={t('delete')}>
              <Button
                size="small"
                type="text"
                danger
                icon={<DeleteOutlined aria-hidden />}
                aria-label={t('delete')}
                onClick={() => onDelete(h)}
              />
            </Tooltip>
          </Space>
        );
      },
    },
  ];

  return (
    <Card size="small" hoverable className="hosts-card" ref={tableRef}>
      <Table<HostRecord>
        rowKey="groupId"
        size="small"
        loading={loading}
        columns={columns}
        dataSource={sorted}
        pagination={false}
        rowClassName={(h) =>
          [
            drag?.from === h.groupId ? 'host-dragging' : '',
            drag?.to === h.groupId ? (drag.after ? 'host-drop-after' : 'host-drop-before') : '',
          ].join(' ')
        }
        scroll={{ x: 'max-content' }}
        rowSelection={{
          selectedRowKeys: selectedGroupIds,
          onChange: (keys) => onSelectionChange(keys as string[]),
        }}
        locale={{
          emptyText: (
            <div className="card-empty">
              <GlobalOutlined aria-hidden style={{ fontSize: 32, marginBottom: 8 }} />
              <div>{t('noData')}</div>
            </div>
          ),
        }}
      />
    </Card>
  );
}
