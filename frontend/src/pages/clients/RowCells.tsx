import { memo, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Dropdown, Popover, Space, Tag, Tooltip } from 'antd';
import {
  CalendarOutlined,
  CheckCircleOutlined,
  CheckOutlined,
  DeleteOutlined,
  DisconnectOutlined,
  EditOutlined,
  GlobalOutlined,
  InfoCircleOutlined,
  LinkOutlined,
  MoreOutlined,
  PlusCircleOutlined,
  QrcodeOutlined,
  RetweetOutlined,
  StopOutlined,
} from '@ant-design/icons';

import { formatInboundLabel } from '@/lib/inbounds/label';
import type { InboundOption } from '@/hooks/useClients';

const ICON_BUTTON_STYLE = { fontSize: 16 } as const;

// Rebecca's quick-add steps (user-row-actions.tsx TRAFFIC_STEPS_GB /
// EXPIRY_STEPS_DAYS).
export const QUICK_TRAFFIC_STEPS_GB = [10, 20, 50] as const;
export const QUICK_EXPIRY_STEPS_DAYS = [7, 30, 90] as const;

interface ClientRowActionsProps {
  email: string;
  enable: boolean;
  subLink: string | null;
  // Row quota/expiry for the quick-add guards: an unlimited quota has no
  // counter to raise and a never-expiring (or not-yet-started) client has
  // no date to move — Rebecca disables the submenus in exactly those
  // cases, and the backend bulkAdjust skips them as a second line.
  totalGB: number;
  expiryTime: number;
  onShowQr: (email: string) => void;
  onShowInfo: (email: string) => void;
  onResetTraffic: (email: string) => void;
  onEdit: (email: string) => void;
  onDelete: (email: string) => void;
  onToggleEnable: (email: string, next: boolean) => void;
  onShowSubLinks: (email: string) => void;
  onQuickAdd: (email: string, addDays: number, addBytes: number) => void;
  onRevokeSub: (email: string) => void;
  onGetIps: (email: string) => void;
}

// Rebecca-style row actions (mirrors Rebecca's Users table ActionButtons):
// inline ghost icons — copy subscription link, QR, info, edit, delete — plus
// a "…" overflow menu with the remaining actions (reset traffic, sub links,
// enable/disable). Keyed on the email rather than the row object, because a
// traffic push replaces the row object of every client whose counters moved;
// the page resolves the live row.
export const ClientRowActions = memo(function ClientRowActions({
  email,
  enable,
  subLink,
  totalGB,
  expiryTime,
  onShowQr,
  onShowInfo,
  onResetTraffic,
  onEdit,
  onDelete,
  onToggleEnable,
  onShowSubLinks,
  onQuickAdd,
  onRevokeSub,
  onGetIps,
}: ClientRowActionsProps) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  const copyTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(
    () => () => {
      if (copyTimer.current) clearTimeout(copyTimer.current);
    },
    [],
  );

  const copySubLink = async () => {
    if (!subLink) return;
    try {
      await navigator.clipboard.writeText(subLink);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = subLink;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
    }
    setCopied(true);
    copyTimer.current = setTimeout(() => setCopied(false), 1000);
  };

  return (
    <Space size={4}>
      {subLink ? (
        <Tooltip title={t('pages.rebecca.copySubLink')}>
          <Button
            size="small"
            type="text"
            style={ICON_BUTTON_STYLE}
            icon={copied ? <CheckOutlined aria-hidden /> : <LinkOutlined aria-hidden />}
            aria-label={t('pages.rebecca.copySubLink')}
            onClick={copySubLink}
          />
        </Tooltip>
      ) : null}
      <Tooltip title={t('pages.clients.qrCode')}>
        <Button
          size="small"
          type="text"
          style={ICON_BUTTON_STYLE}
          icon={<QrcodeOutlined aria-hidden />}
          aria-label={t('pages.clients.qrCode')}
          onClick={() => onShowQr(email)}
        />
      </Tooltip>
      <Tooltip title={t('pages.clients.clientInfo')}>
        <Button
          size="small"
          type="text"
          style={ICON_BUTTON_STYLE}
          icon={<InfoCircleOutlined aria-hidden />}
          aria-label={t('pages.clients.clientInfo')}
          onClick={() => onShowInfo(email)}
        />
      </Tooltip>
      <Tooltip title={t('edit')}>
        <Button
          size="small"
          type="text"
          style={ICON_BUTTON_STYLE}
          icon={<EditOutlined aria-hidden />}
          aria-label={t('edit')}
          onClick={() => onEdit(email)}
        />
      </Tooltip>
      <Tooltip title={t('delete')}>
        <Button
          size="small"
          type="text"
          danger
          style={ICON_BUTTON_STYLE}
          icon={<DeleteOutlined aria-hidden />}
          aria-label={t('delete')}
          onClick={() => onDelete(email)}
        />
      </Tooltip>
      <Dropdown
        trigger={['click']}
        placement="bottomRight"
        menu={{
          items: [
            {
              key: 'getIps',
              icon: <GlobalOutlined aria-hidden />,
              label: t('pages.clients.getIps'),
              onClick: () => onGetIps(email),
            },
            {
              key: 'resetTraffic',
              icon: <RetweetOutlined aria-hidden />,
              label: t('pages.inbounds.resetTraffic'),
              onClick: () => onResetTraffic(email),
            },
            {
              key: 'subLinks',
              icon: <LinkOutlined aria-hidden />,
              label: t('pages.clients.subLinks'),
              onClick: () => onShowSubLinks(email),
            },
            {
              key: 'addTraffic',
              icon: <PlusCircleOutlined aria-hidden />,
              label: t('pages.clients.addTraffic'),
              disabled: !(totalGB > 0),
              children: QUICK_TRAFFIC_STEPS_GB.map((gb) => ({
                key: `addTraffic-${gb}`,
                label: <span dir="ltr">+{gb} GB</span>,
                onClick: () => onQuickAdd(email, 0, gb * 1024 * 1024 * 1024),
              })),
            },
            {
              key: 'addDays',
              icon: <CalendarOutlined aria-hidden />,
              label: t('pages.clients.addDays'),
              disabled: !(expiryTime > 0),
              children: QUICK_EXPIRY_STEPS_DAYS.map((days) => ({
                key: `addDays-${days}`,
                label: (
                  <span dir="ltr">
                    +{days} {t('pages.clients.daysUnit')}
                  </span>
                ),
                onClick: () => onQuickAdd(email, days, 0),
              })),
            },
            {
              key: 'revokeSub',
              icon: <DisconnectOutlined aria-hidden />,
              label: t('pages.clients.revokeSub'),
              danger: true,
              onClick: () => onRevokeSub(email),
            },
            { type: 'divider' as const },
            enable
              ? {
                  key: 'disable',
                  icon: <StopOutlined aria-hidden />,
                  label: t('pages.clients.disable'),
                  danger: true,
                  onClick: () => onToggleEnable(email, false),
                }
              : {
                  key: 'enable',
                  icon: <CheckCircleOutlined aria-hidden />,
                  label: t('pages.clients.enable'),
                  onClick: () => onToggleEnable(email, true),
                },
          ],
        }}
      >
        <Button
          size="small"
          type="text"
          style={ICON_BUTTON_STYLE}
          icon={<MoreOutlined aria-hidden />}
          aria-label={t('more')}
        />
      </Dropdown>
    </Space>
  );
});

const CHIP_STYLE = { margin: 2 } as const;
const OVERFLOW_CHIP_STYLE = { margin: 2, cursor: 'pointer' } as const;
const OVERFLOW_LIST_STYLE = {
  display: 'flex',
  flexDirection: 'column' as const,
  gap: 4,
  maxWidth: 280,
  maxHeight: 280,
  overflowY: 'auto' as const,
};

interface ClientInboundChipsProps {
  ids: number[];
  inboundsById: Record<number, InboundOption>;
  protocolColors: Record<string, string>;
  chipLimit: number;
}

// Attachments never change on a traffic push either, so the same memoisation
// applies: one Tooltip per visible chip plus a Popover for the overflow.
export const ClientInboundChips = memo(function ClientInboundChips({
  ids,
  inboundsById,
  protocolColors,
  chipLimit,
}: ClientInboundChipsProps) {
  if (ids.length === 0) return <span className="cell-empty">—</span>;

  const label = (id: number) => {
    const ib = inboundsById[id];
    return formatInboundLabel(ib?.tag, ib?.remark);
  };
  const chip = (id: number) => {
    const proto = (inboundsById[id]?.protocol || '').toLowerCase();
    return (
      <Tooltip key={id} title={label(id)}>
        <Tag color={protocolColors[proto] ?? 'default'} style={CHIP_STYLE}>
          {label(id)}
        </Tag>
      </Tooltip>
    );
  };

  const visible = ids.slice(0, chipLimit);
  const overflow = ids.slice(chipLimit);
  return (
    <>
      {visible.map(chip)}
      {overflow.length > 0 && (
        <Popover
          trigger="click"
          placement="bottomRight"
          content={<div style={OVERFLOW_LIST_STYLE}>{overflow.map(chip)}</div>}
        >
          <Tag color="default" style={OVERFLOW_CHIP_STYLE}>
            +{overflow.length}
          </Tag>
        </Popover>
      )}
    </>
  );
});

interface ClientServiceCellProps {
  groupIds: number[];
  groupNamesById: Map<number, string>;
  fallback: React.ReactNode;
}

// The "Service" column (Rebecca's Users table): the inbound groups the
// client belongs to — the PW analog of a Rebecca service. Shows the first
// group name plus a +N popover with the rest; falls back to the inbound
// chips when the client carries no group assignment (legacy rows).
export const ClientServiceCell = memo(function ClientServiceCell({
  groupIds,
  groupNamesById,
  fallback,
}: ClientServiceCellProps) {
  if (!groupIds || groupIds.length === 0) return <>{fallback}</>;
  const names = groupIds.map((id) => groupNamesById.get(id) ?? `#${id}`);
  const visible = names.slice(0, 1);
  const overflow = names.slice(1);
  return (
    <>
      {visible.map((name) => (
        <Tag key={name} color="geekblue" style={CHIP_STYLE}>
          {name}
        </Tag>
      ))}
      {overflow.length > 0 && (
        <Popover
          trigger="click"
          placement="bottomRight"
          content={
            <div style={OVERFLOW_LIST_STYLE}>
              {overflow.map((name) => (
                <Tag key={name} color="geekblue" style={CHIP_STYLE}>
                  {name}
                </Tag>
              ))}
            </div>
          }
        >
          <Tag color="default" style={OVERFLOW_CHIP_STYLE}>
            +{overflow.length}
          </Tag>
        </Popover>
      )}
    </>
  );
});
