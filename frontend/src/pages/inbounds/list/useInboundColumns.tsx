import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Popover, Switch, Tag, Tooltip, type TableColumnType } from 'antd';
import { TeamOutlined } from '@ant-design/icons';

import { SizeFormatter, IntlUtil, ColorUtils } from '@/utils';
import { InfinityIcon } from '@/components/ui';
import { useDatepicker } from '@/hooks/useDatepicker';
import type { NodeRecord } from '@/api/queries/useNodesQuery';
import { coerceInboundJsonField } from '@/models/dbinbound';

import { RowActionsCell } from './RowActions';
import { InboundDiagnostics } from './InboundDiagnostics';
import {
  SPEED_COLUMN_WIDTH,
  SPEED_TAG_CLASS_NAME,
  SPEED_TAG_STYLE,
} from '@/components/utility/speedTagStyle';
import { InboundSpeedTag, isActiveSpeed } from './InboundSpeedTag';
import {
  inboundDiagnostic,
  readStreamHints,
  networkLabel,
  networkL4,
  shadowsocksNetworkLabel,
  tunnelNetworkLabel,
  mixedNetworkLabel,
  formatHostRemarksLabel,
} from './helpers';
import type { ClientCountEntry, DBInboundRecord, InboundSpeedEntry, RowAction } from './types';

interface UseInboundColumnsParams {
  hasAnyRemark: boolean;
  hasAnySubSortIndex: boolean;
  hasActiveNode: boolean;
  nodesById: Map<number, NodeRecord>;
  hostRemarksByInboundId: Map<number, string[]>;
  clientCount: Record<number, ClientCountEntry>;
  inboundSpeed: Record<number, InboundSpeedEntry>;
  subEnable: boolean;
  expireDiff: number;
  trafficDiff: number;
  onRowAction: (action: { key: RowAction; dbInbound: DBInboundRecord }) => void;
  onSwitchEnable: (dbInbound: DBInboundRecord, next: boolean) => void;
  sortKey?: string | null;
  sortOrder?: 'asc' | 'desc' | null;
}

export function useInboundColumns({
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
  sortKey,
  sortOrder,
}: UseInboundColumnsParams): TableColumnType<DBInboundRecord>[] {
  const { t } = useTranslation();
  const { datepicker } = useDatepicker();

  return useMemo(() => {
    const fallbackClientCount = (record: DBInboundRecord): ClientCountEntry | null => {
      const settings = coerceInboundJsonField(record.settings) as {
        clients?: { email?: string; enable?: boolean }[];
      };
      const clients = Array.isArray(settings.clients) ? settings.clients : [];
      if (clients.length === 0) return null;
      const active = clients
        .filter((client) => client.email && client.enable !== false)
        .map((client) => client.email!);
      const deactive = clients
        .filter((client) => client.email && client.enable === false)
        .map((client) => client.email!);
      return {
        clients: clients.length,
        active,
        deactive,
        depleted: [],
        expiring: [],
        online: [],
      };
    };

    const sortOrderFor = (key: string) =>
      sortKey === key
        ? sortOrder === 'desc'
          ? ('descend' as const)
          : ('ascend' as const)
        : undefined;

    // Rebecca splits the old merged protocol cell into Protocol / Network /
    // Security columns; the branch logic below is the old cell's, unchanged.
    const networkText = (record: DBInboundRecord): string => {
      if (record.isWireguard || record.isAmneziawg || record.isHysteria || record.isTuic) {
        return 'UDP';
      }
      if (record.isSS) return shadowsocksNetworkLabel(record.settings);
      if (record.isTunnel) return tunnelNetworkLabel(record.settings);
      if (record.isMixed) return mixedNetworkLabel(record.settings);
      const stream = readStreamHints(record.streamSettings);
      const label = networkLabel(stream.network);
      const l4 = networkL4(stream.network);
      return l4 ? `${label} (${l4})` : label;
    };

    const securityCell = (record: DBInboundRecord) => {
      const stream = readStreamHints(record.streamSettings);
      if (!stream.isTls && !stream.isReality) return <span>–</span>;
      return (
        <>
          {stream.isTls && <Tag color="blue">TLS</Tag>}
          {stream.isReality && <Tag color="blue">Reality</Tag>}
        </>
      );
    };

    const cols: TableColumnType<DBInboundRecord>[] = [
      {
        title: t('pages.inbounds.operate'),
        key: 'action',
        align: 'center',
        width: 70,
        render: (_, record) => (
          <RowActionsCell
            record={record}
            subEnable={subEnable}
            hasClients={(clientCount[record.id]?.clients || 0) > 0}
            onClick={(key) => onRowAction({ key, dbInbound: record })}
          />
        ),
      },
      {
        title: t('pages.inbounds.enable'),
        key: 'enable',
        align: 'center',
        width: 80,
        render: (_, record) => (
          <Switch
            aria-label={t('pages.inbounds.enable')}
            checked={record.enable}
            onChange={(next) => onSwitchEnable(record, next)}
          />
        ),
      },
    ];

    if (hasAnyRemark) {
      cols.push({
        title: t('pages.inbounds.remark'),
        dataIndex: 'remark',
        key: 'remark',
        align: 'center',
        width: 140,
        sorter: true,
        sortOrder: sortOrderFor('remark'),
        render: (_, record) => {
          const hostRemarks = hostRemarksByInboundId.get(record.id) ?? [];
          if (hostRemarks.length === 0 && !inboundDiagnostic(record)) {
            return record.remark || null;
          }
          const { display, full } = formatHostRemarksLabel(hostRemarks);
          return (
            <div className="inbound-remark-cell">
              <div className="inbound-remark">{record.remark}</div>
              {hostRemarks.length > 0 && (
                <Tooltip title={full}>
                  <div className="inbound-host-remarks">({display})</div>
                </Tooltip>
              )}
              <InboundDiagnostics record={record} />
            </div>
          );
        },
      });
    }

    if (hasActiveNode) {
      cols.push({
        title: t('pages.inbounds.node'),
        key: 'node',
        align: 'center',
        width: 130,
        sorter: true,
        sortOrder: sortOrderFor('node'),
        render: (_, record) => {
          if (record.nodeId == null) {
            return <Tag color="default">{t('pages.inbounds.localPanel')}</Tag>;
          }
          const node = nodesById.get(record.nodeId);
          if (!node) {
            return <Tag color="orange">node #{record.nodeId}</Tag>;
          }
          return <Tag color={node.status === 'online' ? 'blue' : 'red'}>{node.name}</Tag>;
        },
      });
    }

    if (hasAnySubSortIndex) {
      cols.push({
        title: (
          <Tooltip title={t('pages.inbounds.form.subSortIndex')}>
            {t('pages.inbounds.subSortIndex')}
          </Tooltip>
        ),
        dataIndex: 'subSortIndex',
        key: 'subSortIndex',
        align: 'right',
        width: 90,
        sorter: true,
        sortOrder: sortOrderFor('subSortIndex'),
      });
    }

    cols.push(
      {
        title: t('pages.inbounds.port'),
        dataIndex: 'port',
        key: 'port',
        align: 'center',
        width: 80,
        sorter: true,
        sortOrder: sortOrderFor('port'),
      },
      {
        title: t('pages.inbounds.protocol'),
        key: 'protocol',
        align: 'left',
        width: 110,
        sorter: true,
        sortOrder: sortOrderFor('protocol'),
        render: (_, record) => <Tag color="purple">{record.protocol.toUpperCase()}</Tag>,
      },
      {
        title: t('pages.inbounds.network'),
        key: 'network',
        align: 'left',
        width: 110,
        render: (_, record) => <span>{networkText(record)}</span>,
      },
      {
        title: t('pages.rebecca.security'),
        key: 'security',
        align: 'left',
        width: 108,
        render: (_, record) => securityCell(record),
      },
      {
        title: t('clients'),
        key: 'clients',
        align: 'left',
        width: 200,
        sorter: true,
        sortOrder: sortOrderFor('clients'),
        render: (_, record) => {
          const cc = clientCount[record.id] || fallbackClientCount(record);
          if (!cc) return null;
          return (
            <>
              <Tag
                className="client-count-tag"
                style={{ margin: 0, marginInlineEnd: 4, padding: '0 2px' }}
              >
                <TeamOutlined aria-hidden /> {cc.clients}
              </Tag>
              {cc.active.length > 0 ? (
                <Popover
                  title={t('subscription.active')}
                  content={
                    <div className="client-email-list">
                      {cc.active.map((e) => (
                        <div key={e}>{e}</div>
                      ))}
                    </div>
                  }
                >
                  <Tag
                    color="green"
                    className="client-count-tag"
                    style={{ margin: 0, marginInlineEnd: 4, padding: '0 2px' }}
                  >
                    {cc.active.length}
                  </Tag>
                </Popover>
              ) : (
                <Tag
                  color="green"
                  className="client-count-tag"
                  style={{ margin: 0, marginInlineEnd: 4, padding: '0 2px' }}
                >
                  0
                </Tag>
              )}
              {cc.deactive.length > 0 && (
                <Popover
                  title={t('disabled')}
                  content={
                    <div className="client-email-list">
                      {cc.deactive.map((e) => (
                        <div key={e}>{e}</div>
                      ))}
                    </div>
                  }
                >
                  <Tag
                    className="client-count-tag"
                    style={{ margin: 0, marginInlineEnd: 4, padding: '0 2px' }}
                  >
                    {cc.deactive.length}
                  </Tag>
                </Popover>
              )}
              {cc.depleted.length > 0 && (
                <Popover
                  title={t('depleted')}
                  content={
                    <div className="client-email-list">
                      {cc.depleted.map((e) => (
                        <div key={e}>{e}</div>
                      ))}
                    </div>
                  }
                >
                  <Tag
                    color="red"
                    className="client-count-tag"
                    style={{ margin: 0, marginInlineEnd: 4, padding: '0 2px' }}
                  >
                    {cc.depleted.length}
                  </Tag>
                </Popover>
              )}
              {cc.online.length > 0 && (
                <Popover
                  title={t('online')}
                  content={
                    <div className="client-email-list">
                      {cc.online.map((e) => (
                        <div key={e}>{e}</div>
                      ))}
                    </div>
                  }
                >
                  <Tag
                    color="blue"
                    className="client-count-tag"
                    style={{ margin: 0, padding: '0 2px' }}
                  >
                    {cc.online.length}
                  </Tag>
                </Popover>
              )}
            </>
          );
        },
      },
      {
        title: t('pages.inbounds.traffic'),
        key: 'traffic',
        align: 'center',
        width: 140,
        sorter: true,
        sortOrder: sortOrderFor('traffic'),
        render: (_, record) => (
          <Popover
            // Bug fix only (no design change): the popup renders inside the
            // table's horizontal scroll container, so it scrolls with its
            // trigger and is clipped by the card. At body level it stayed
            // behind at stale coordinates — outside the card — after the
            // table was scrolled back.
            getPopupContainer={(trigger) =>
              trigger.closest<HTMLElement>('.ant-table-content') ??
              trigger.parentElement ??
              document.body
            }
            content={
              <table cellPadding={2}>
                <tbody>
                  <tr>
                    <td>↑ {SizeFormatter.sizeFormat(record.up)}</td>
                    <td>↓ {SizeFormatter.sizeFormat(record.down)}</td>
                  </tr>
                  {record.total > 0 && record.up + record.down < record.total && (
                    <tr>
                      <td>{t('remained')}</td>
                      <td>{SizeFormatter.sizeFormat(record.total - record.up - record.down)}</td>
                    </tr>
                  )}
                </tbody>
              </table>
            }
          >
            <Tag color={ColorUtils.usageColor(record.up + record.down, trafficDiff, record.total)}>
              {SizeFormatter.sizeFormat(record.up + record.down)} /{' '}
              {record.total > 0 ? SizeFormatter.sizeFormat(record.total) : <InfinityIcon />}
            </Tag>
          </Popover>
        ),
      },
      {
        title: t('pages.inbounds.speed'),
        key: 'speed',
        align: 'center',
        width: SPEED_COLUMN_WIDTH,
        sorter: true,
        sortOrder: sortOrderFor('speed'),
        render: (_, record) => {
          const speed = inboundSpeed[record.id];
          if (!isActiveSpeed(speed)) {
            return (
              <Tag color="default" className={SPEED_TAG_CLASS_NAME} style={SPEED_TAG_STYLE}>
                —
              </Tag>
            );
          }
          return <InboundSpeedTag speed={speed} withTooltip tableCell />;
        },
      },
      {
        title: t('pages.inbounds.expireDate'),
        key: 'expiryTime',
        align: 'center',
        width: 100,
        sorter: true,
        sortOrder: sortOrderFor('expiryTime'),
        render: (_, record) => {
          if (record.expiryTime > 0) {
            return (
              <Popover content={IntlUtil.formatDate(record.expiryTime, datepicker)}>
                <Tag
                  color={ColorUtils.usageColor(Date.now(), expireDiff, record._expiryTime)}
                  style={{ minWidth: 50 }}
                >
                  {IntlUtil.formatRelativeTime(record.expiryTime)}
                </Tag>
              </Popover>
            );
          }
          return (
            <Tag color="purple">
              <InfinityIcon />
            </Tag>
          );
        },
      },
    );

    const COLUMN_ORDER = [
      'remark',
      'enable',
      'protocol',
      'port',
      'network',
      'security',
      'traffic',
      'speed',
      'clients',
      'expiryTime',
      'subSortIndex',
      'node',
      'action',
    ];
    cols.sort(
      (a, b) =>
        COLUMN_ORDER.indexOf(String(a.key)) - COLUMN_ORDER.indexOf(String(b.key)),
    );

    return cols;
  }, [
    t,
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
    datepicker,
    onRowAction,
    onSwitchEnable,
    sortKey,
    sortOrder,
  ]);
}
