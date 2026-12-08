import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Button,
  Card,
  Checkbox,
  Col,
  ConfigProvider,
  Input,
  Layout,
  Modal,
  Result,
  Row,
  Spin,
  Tooltip,
  message,
} from 'antd';
import { PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { useHostsQuery, type HostRecord } from '@/api/queries/useHostsQuery';
import { useHostMutations } from '@/api/queries/useHostMutations';
import { useInboundOptions } from '@/api/queries/useInboundOptions';
import AppSidebar from '@/layouts/AppSidebar';
import { setMessageInstance } from '@/utils/messageBus';
import type { BulkAddHostValues } from '@/schemas/api/host';
import HostList, { sortHosts } from './HostList';
import HostFormModal from './HostFormModal';
import OverviewBand, { type BandSegment } from '@/components/rebecca/OverviewBand';
import HostSectionTabs from '@/components/rebecca/HostSectionTabs';

const SECURITY_SEGMENT_COLORS = ['#1677ff', '#52c41a', '#fa8c16', '#722ed1', '#13c2c2'];

export default function HostsPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { isMobile } = useMediaQuery();
  const [modal, modalContextHolder] = Modal.useModal();
  const [messageApi, messageContextHolder] = message.useMessage();
  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);

  const { hosts, loading, fetched, fetchError, refetch } = useHostsQuery();
  const { bulkCreate, update, remove, setEnable, reorder, bulkSetEnable, bulkDel } =
    useHostMutations();
  const { data: inboundOptions = [] } = useInboundOptions();

  const [formOpen, setFormOpen] = useState(false);
  const [formMode, setFormMode] = useState<'add' | 'edit'>('add');
  const [formHost, setFormHost] = useState<HostRecord | null>(null);
  const [selectedGroupIds, setSelectedGroupIds] = useState<string[]>([]);
  const [pendingOrder, setPendingOrder] = useState<string[] | null>(null);
  const savingOrder = useRef(false);
  const visibleHosts = useMemo(
    () =>
      pendingOrder
        ? hosts.map((h) => ({ ...h, sortOrder: pendingOrder.indexOf(h.groupId) }))
        : hosts,
    [hosts, pendingOrder],
  );

  // Rebecca toolbar state: search + "show inactive hosts" (default ON so
  // no PW host ever disappears from view unless the admin asks).
  const [hostSearch, setHostSearch] = useState('');
  const [matchCase, setMatchCase] = useState(false);
  const [matchWhole, setMatchWhole] = useState(false);
  const [showInactive, setShowInactive] = useState(true);
  const filtersActive = hostSearch.trim() !== '' || !showInactive;

  const inboundById = useMemo(() => {
    const map = new Map<number, (typeof inboundOptions)[number]>();
    for (const ib of inboundOptions) map.set(ib.id, ib);
    return map;
  }, [inboundOptions]);

  const filteredHosts = useMemo(() => {
    let list = visibleHosts;
    if (!showInactive) list = list.filter((h) => !h.isDisabled);
    const q = hostSearch.trim();
    if (!q) return list;
    // Same match-case / whole-word semantics as the services page
    // (InboundGroupsPage): case folding unless matchCase, and a
    // unicode word-boundary regex when matchWhole is on.
    const needle = matchCase ? q : q.toLowerCase();
    const whole = matchWhole
      ? new RegExp(
          `(^|[^\\p{L}\\p{N}])${needle.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}([^\\p{L}\\p{N}]|$)`,
          'u',
        )
      : null;
    const hit = (v?: string | null) => {
      if (!v) return false;
      const hay = matchCase ? v : v.toLowerCase();
      return whole ? whole.test(hay) : hay.includes(needle);
    };
    return list.filter((h) => {
      if (hit(h.remark)) return true;
      if (hit(h.serverDescription)) return true;
      if ((h.hosts || []).some((a) => hit(a))) return true;
      if (hit(h.sni)) return true;
      if ((h.snis || []).some((s) => hit(s))) return true;
      if (hit(h.hostHeader)) return true;
      if ((h.tags || []).some((tag) => hit(tag))) return true;
      return (h.inboundIds || []).some((id) => {
        const ib = inboundById.get(id);
        return hit(ib?.remark) || hit(ib?.tag);
      });
    });
  }, [visibleHosts, showInactive, hostSearch, matchCase, matchWhole, inboundById]);

  const onReorder = useCallback(
    async (groupIds: string[]) => {
      const current = sortHosts(hosts).map((h) => h.groupId);
      if (savingOrder.current || current.every((id, i) => id === groupIds[i])) return;
      savingOrder.current = true;
      setPendingOrder(groupIds);
      try {
        const msg = await reorder(groupIds);
        if (msg?.success) messageApi.success(t('pages.hosts.toasts.update'));
        else messageApi.error(msg?.msg || t('somethingWentWrong'));
      } catch {
        messageApi.error(t('somethingWentWrong'));
      } finally {
        savingOrder.current = false;
        setPendingOrder(null);
      }
    },
    [hosts, reorder, messageApi, t],
  );

  const onAdd = useCallback(() => {
    setFormMode('add');
    setFormHost(null);
    setFormOpen(true);
  }, []);

  const onEdit = useCallback((host: HostRecord) => {
    setFormMode('edit');
    setFormHost({ ...host });
    setFormOpen(true);
  }, []);

  const onSave = useCallback(
    async (payload: BulkAddHostValues) => {
      if (formMode === 'edit' && formHost?.groupId) {
        return update(formHost.groupId, payload);
      }
      return bulkCreate(payload);
    },
    [formMode, formHost, update, bulkCreate],
  );

  const onDelete = useCallback(
    (host: HostRecord) => {
      modal.confirm({
        title: t('pages.hosts.deleteConfirmTitle', { name: host.remark }),
        okText: t('delete'),
        okType: 'danger',
        cancelText: t('cancel'),
        onOk: async () => {
          const msg = await remove(host.groupId);
          if (msg?.success) messageApi.success(t('pages.hosts.toasts.delete'));
        },
      });
    },
    [modal, t, remove, messageApi],
  );

  const onToggleEnable = useCallback(
    async (host: HostRecord, next: boolean) => {
      await setEnable(host.groupId, next);
    },
    [setEnable],
  );

  const onBulkEnable = useCallback(
    async (enable: boolean) => {
      if (selectedGroupIds.length === 0) return;
      const msg = await bulkSetEnable(selectedGroupIds, enable);
      if (msg?.success) setSelectedGroupIds([]);
    },
    [selectedGroupIds, bulkSetEnable],
  );

  const onBulkDelete = useCallback(() => {
    if (selectedGroupIds.length === 0) return;
    modal.confirm({
      title: t('pages.hosts.bulkDeleteConfirm', { count: selectedGroupIds.length }),
      okText: t('delete'),
      okType: 'danger',
      cancelText: t('cancel'),
      onOk: async () => {
        const msg = await bulkDel(selectedGroupIds);
        if (msg?.success) {
          messageApi.success(t('pages.hosts.toasts.delete'));
          setSelectedGroupIds([]);
        }
      },
    });
  }, [selectedGroupIds, modal, t, bulkDel, messageApi]);

  const summary = useMemo(() => {
    const total = hosts.length;
    const enabled = hosts.filter((h) => !h.isDisabled).length;
    return { total, enabled, disabled: total - enabled };
  }, [hosts]);

  const onClone = useCallback((host: HostRecord) => {
    setFormMode('add');
    setFormHost({ ...host });
    setFormOpen(true);
  }, []);

  // Rebecca-style overview band data.
  const bandData = useMemo(() => {
    const inboundCount = new Set(hosts.flatMap((h) => h.inboundIds || [])).size;
    const securityCounts = new Map<string, number>();
    for (const h of hosts) {
      const key = h.security || 'same';
      securityCounts.set(key, (securityCounts.get(key) ?? 0) + 1);
    }
    const segments: BandSegment[] = [...securityCounts.entries()]
      .sort((a, b) => b[1] - a[1])
      .map(([label, count], i) => ({
        label: label === 'same' ? t('pages.hosts.fields.securitySame') : label,
        count,
        color: SECURITY_SEGMENT_COLORS[i % SECURITY_SEGMENT_COLORS.length],
      }));
    const sniCount = hosts.filter(
      (h) => (h.snis && h.snis.length > 0) || (h.sni && h.sni.trim() !== ''),
    ).length;
    return { inboundCount, segments, sniCount };
  }, [hosts, t]);

  const pageClass = useMemo(() => {
    const classes = ['hosts-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      {modalContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin aria-live="off" spinning={!fetched} delay={200} size="large">
              {!fetched ? (
                <div className="loading-spacer" />
              ) : fetchError ? (
                <Result
                  status="error"
                  title={t('somethingWentWrong')}
                  subTitle={fetchError}
                  extra={
                    <Button type="primary" loading={loading} onClick={() => refetch()}>
                      {t('refresh')}
                    </Button>
                  }
                />
              ) : (
                <Row gutter={[isMobile ? 8 : 16, isMobile ? 8 : 12]}>
                  <Col span={24}>
                    <HostSectionTabs active="hosts" />
                  </Col>

                  <Col span={24}>
                    <Card size="small" hoverable styles={{ body: { padding: 0 } }}>
                      <OverviewBand
                        total={{
                          label: t('pages.hosts.summary.total'),
                          value: summary.total,
                          caption: filtersActive
                            ? t('pages.rebecca.filtered', { count: filteredHosts.length })
                            : `${t('menu.inbounds')}: ${bandData.inboundCount}`,
                        }}
                        rows={[
                          {
                            dotColor: 'var(--ant-color-success)',
                            label: t('pages.hosts.summary.enabled'),
                            value: summary.enabled,
                          },
                          {
                            dotColor: 'var(--ant-color-text-quaternary)',
                            label: t('pages.hosts.summary.disabled'),
                            value: summary.disabled,
                          },
                        ]}
                        distribution={{ segments: bandData.segments }}
                        extra={{
                          label: t('pages.hosts.fields.sni'),
                          value: bandData.sniCount,
                          caption:
                            summary.total > 0
                              ? t('pages.rebecca.percentOfTotal', {
                                  percent: Math.round((bandData.sniCount / summary.total) * 100),
                                })
                              : undefined,
                        }}
                      />
                      <div className="rb-hosts-toolbar">
                        <Input
                          value={hostSearch}
                          onChange={(e) => setHostSearch(e.target.value)}
                          placeholder={t('search')}
                          allowClear
                          prefix={<SearchOutlined aria-hidden />}
                          style={{ maxWidth: isMobile ? 150 : 280, flex: '1 1 160px' }}
                          aria-label={t('search')}
                        />
                        <Tooltip title={t('pages.hosts.matchCase')}>
                          <Button
                            size="small"
                            type={matchCase ? 'primary' : 'default'}
                            ghost={matchCase}
                            onClick={() => setMatchCase((v) => !v)}
                            aria-pressed={matchCase}
                          >
                            Aa
                          </Button>
                        </Tooltip>
                        <Tooltip title={t('pages.hosts.matchWholeWord')}>
                          <Button
                            size="small"
                            type={matchWhole ? 'primary' : 'default'}
                            ghost={matchWhole}
                            onClick={() => setMatchWhole((v) => !v)}
                            aria-pressed={matchWhole}
                            style={{ textDecoration: 'underline' }}
                          >
                            W
                          </Button>
                        </Tooltip>
                        <Checkbox
                          checked={showInactive}
                          onChange={(e) => setShowInactive(e.target.checked)}
                        >
                          {t('pages.rebecca.showInactiveHosts')}
                        </Checkbox>
                        <span className="rb-hosts-toolbar-spacer" />
                        <Button
                          icon={<ReloadOutlined aria-hidden />}
                          loading={loading}
                          onClick={() => refetch()}
                          aria-label={t('refresh')}
                        >
                          {!isMobile && t('refresh')}
                        </Button>
                        <Tooltip
                          title={
                            inboundOptions.length === 0
                              ? t('pages.hosts.addHostNoInbounds')
                              : ''
                          }
                        >
                          <span>
                            <Button
                              type="primary"
                              icon={<PlusOutlined aria-hidden />}
                              onClick={onAdd}
                              disabled={inboundOptions.length === 0}
                            >
                              {!isMobile && t('pages.hosts.addHost')}
                            </Button>
                          </span>
                        </Tooltip>
                      </div>
                    </Card>
                  </Col>

                  {selectedGroupIds.length > 0 && (
                    <Col span={24}>
                      <div className="rb-hosts-bulk-bar">
                        <span className="rb-hosts-bulk-count">
                          {t('pages.hosts.selectedCount', { count: selectedGroupIds.length })}
                        </span>
                        <Button size="small" onClick={() => onBulkEnable(true)}>
                          {t('pages.hosts.bulkEnable')}
                        </Button>
                        <Button size="small" onClick={() => onBulkEnable(false)}>
                          {t('pages.hosts.bulkDisable')}
                        </Button>
                        <Button size="small" danger onClick={onBulkDelete}>
                          {t('pages.hosts.bulkDelete')}
                        </Button>
                        <Button size="small" type="text" onClick={() => setSelectedGroupIds([])}>
                          {t('clear')}
                        </Button>
                      </div>
                    </Col>
                  )}

                  <Col span={24}>
                    <HostList
                      hosts={filteredHosts}
                      inboundOptions={inboundOptions}
                      loading={loading}
                      isMobile={isMobile}
                      selectedGroupIds={selectedGroupIds}
                      onSelectionChange={setSelectedGroupIds}
                      onEdit={onEdit}
                      onDelete={onDelete}
                      onToggleEnable={onToggleEnable}
                      onReorder={onReorder}
                      reordering={pendingOrder !== null || filtersActive}
                    />
                  </Col>
                </Row>
              )}
            </Spin>
          </Layout.Content>
        </Layout>

        <HostFormModal
          open={formOpen}
          mode={formMode}
          host={formHost}
          inboundOptions={inboundOptions}
          existingHosts={hosts}
          save={onSave}
          onOpenChange={setFormOpen}
          onDelete={onDelete}
          onClone={onClone}
        />
      </Layout>
    </ConfigProvider>
  );
}
