import { useSyncExternalStore, type ReactElement } from 'react';
import { useTranslation } from 'react-i18next';
import { Popover, Tag } from 'antd';
import { TeamOutlined } from '@ant-design/icons';

import { SizeFormatter, IntlUtil, ColorUtils } from '@/utils';
import { InfinityIcon } from '@/components/ui';
import { useDatepicker } from '@/hooks/useDatepicker';
import type { NodeRecord } from '@/api/queries/useNodesQuery';

import {
  SPEED_TAG_CLASS_NAME,
  SPEED_TAG_STYLE,
} from '@/components/utility/speedTagStyle';
import { InboundSpeedTag, isActiveSpeed } from './InboundSpeedTag';
import {
  readStreamHints,
  networkLabel,
  networkL4,
  shadowsocksNetworkLabel,
  tunnelNetworkLabel,
  mixedNetworkLabel,
} from './helpers';
import type { ClientCountEntry, DBInboundRecord, InboundSpeedEntry } from './types';

/**
 * Cell renderers shared by the desktop table (useInboundColumns) and the
 * compact card layout (InboundList). One implementation, so a card in the
 * 769–1024px band shows exactly the chips and tags the table shows — the
 * card is Sanaei's own narrow layout carrying the table's full field set,
 * never a stripped summary.
 */

export function InboundProtocolTags({ record }: { record: DBInboundRecord }) {
  const tags: ReactElement[] = [
    <Tag key="p" color="purple">
      {record.protocol}
    </Tag>,
  ];
  if (record.isWireguard || record.isAmneziawg || record.isHysteria || record.isTuic) {
    tags.push(
      <Tag key="n" color="green">
        UDP
      </Tag>,
    );
  } else if (record.isSS) {
    const stream = readStreamHints(record.streamSettings);
    tags.push(
      <Tag key="n" color="green">
        {shadowsocksNetworkLabel(record.settings)}
      </Tag>,
    );
    if (stream.isTls)
      tags.push(
        <Tag key="tls" color="blue">
          TLS
        </Tag>,
      );
  } else if (record.isTunnel) {
    tags.push(
      <Tag key="n" color="green">
        {tunnelNetworkLabel(record.settings)}
      </Tag>,
    );
  } else if (record.isMixed) {
    tags.push(
      <Tag key="n" color="green">
        {mixedNetworkLabel(record.settings)}
      </Tag>,
    );
  } else if (record.isVMess || record.isVLess || record.isTrojan) {
    const stream = readStreamHints(record.streamSettings);
    tags.push(
      <Tag key="n" color="green">
        {networkLabel(stream.network)}
      </Tag>,
    );
    const l4 = networkL4(stream.network);
    if (l4)
      tags.push(
        <Tag key="l4" color="green">
          {l4}
        </Tag>,
      );
    if (stream.isTls)
      tags.push(
        <Tag key="tls" color="blue">
          TLS
        </Tag>,
      );
    if (stream.isReality)
      tags.push(
        <Tag key="reality" color="blue">
          Reality
        </Tag>,
      );
  }
  return <div className="protocol-tags">{tags}</div>;
}

export function InboundNodeTag({
  record,
  nodesById,
}: {
  record: DBInboundRecord;
  nodesById: Map<number, NodeRecord>;
}) {
  const { t } = useTranslation();
  if (record.nodeId == null) {
    return <Tag color="default">{t('pages.inbounds.localPanel')}</Tag>;
  }
  const node = nodesById.get(record.nodeId);
  if (!node) {
    return <Tag color="orange">node #{record.nodeId}</Tag>;
  }
  return <Tag color={node.status === 'online' ? 'blue' : 'red'}>{node.name}</Tag>;
}

const COUNT_TAG_STYLE = { margin: 0, marginRight: 4, padding: '0 2px' } as const;
const COUNT_TAG_STYLE_LAST = { margin: 0, padding: '0 2px' } as const;

export function InboundClientCountTags({ cc }: { cc: ClientCountEntry | null }) {
  const { t } = useTranslation();
  if (!cc) return null;
  return (
    <>
      <Tag className="client-count-tag" style={COUNT_TAG_STYLE}>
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
          <Tag color="green" className="client-count-tag" style={COUNT_TAG_STYLE}>
            {cc.active.length}
          </Tag>
        </Popover>
      ) : (
        <Tag color="green" className="client-count-tag" style={COUNT_TAG_STYLE}>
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
          <Tag className="client-count-tag" style={COUNT_TAG_STYLE}>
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
          <Tag color="red" className="client-count-tag" style={COUNT_TAG_STYLE}>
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
          <Tag color="blue" className="client-count-tag" style={COUNT_TAG_STYLE_LAST}>
            {cc.online.length}
          </Tag>
        </Popover>
      )}
    </>
  );
}

export function InboundTrafficTag({
  record,
  trafficDiff,
}: {
  record: DBInboundRecord;
  trafficDiff: number;
}) {
  const { t } = useTranslation();
  return (
    <Popover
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
  );
}

export function InboundSpeedCell({ speed }: { speed?: InboundSpeedEntry }) {
  if (!isActiveSpeed(speed)) {
    return (
      <Tag color="default" className={SPEED_TAG_CLASS_NAME} style={SPEED_TAG_STYLE}>
        —
      </Tag>
    );
  }
  return <InboundSpeedTag speed={speed} withTooltip tableCell />;
}

// Shared minute clock for the expiry tags: one interval per page, however
// many rows render a tag. Keeps renders pure (the InboundStatsModal pattern)
// without a timer per row.
const nowListeners = new Set<() => void>();
let nowTimer: number | undefined;
let nowSnapshot = Date.now();

function subscribeNow(cb: () => void) {
  nowListeners.add(cb);
  if (nowTimer === undefined) {
    nowSnapshot = Date.now();
    nowTimer = window.setInterval(() => {
      nowSnapshot = Date.now();
      nowListeners.forEach((l) => l());
    }, 60_000);
  }
  return () => {
    nowListeners.delete(cb);
    if (nowListeners.size === 0 && nowTimer !== undefined) {
      window.clearInterval(nowTimer);
      nowTimer = undefined;
    }
  };
}

function useNow(): number {
  return useSyncExternalStore(subscribeNow, () => nowSnapshot, () => nowSnapshot);
}

export function InboundExpiryTag({
  record,
  expireDiff,
}: {
  record: DBInboundRecord;
  expireDiff: number;
}) {
  const { datepicker } = useDatepicker();
  const now = useNow();
  if (record.expiryTime > 0) {
    return (
      <Popover content={IntlUtil.formatDate(record.expiryTime, datepicker)}>
        <Tag
          color={ColorUtils.usageColor(now, expireDiff, record._expiryTime)}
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
}
