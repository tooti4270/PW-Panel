import { lazy, useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import {
  Alert,
  Button,
  Col,
  ConfigProvider,
  Layout,
  Modal,
  Result,
  Row,
  Spin,
  Tooltip,
  message,
} from 'antd';
import {
  ApiOutlined,
  ArrowDownOutlined,
  ArrowUpOutlined,
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloudDownloadOutlined,
  CloudServerOutlined,
  CopyOutlined,
  DashboardOutlined,
  DatabaseOutlined,
  ExclamationCircleOutlined,
  EyeInvisibleOutlined,
  EyeOutlined,
  HddOutlined,
  LineChartOutlined,
  PauseCircleOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  TeamOutlined,
} from '@ant-design/icons';

import { HttpUtil, SizeFormatter, TimeFormatter, ClipboardManager, FileManager } from '@/utils';
import {
  USAGE_CRIT_COLOR,
  USAGE_CRIT_PERCENT,
  USAGE_WARN_COLOR,
  USAGE_WARN_PERCENT,
} from '@/models/status';
import { useTheme } from '@/hooks/useTheme';
import { useStatusQuery } from '@/api/queries/useStatusQuery';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import AppSidebar from '@/layouts/AppSidebar';
import { LazyMount } from '@/components/utility';
import SponsorSlot from '@/components/sponsor/SponsorSlot';
import { setMessageInstance } from '@/utils/messageBus';
import { formatPanelVersion } from '@/lib/panel-version';
import { activateOnKey } from '@/utils/a11y';
import { Sparkline } from '@/components/viz';
import OverviewActionBar from './OverviewActionBar';
import OverviewRangeSelect from './OverviewRangeSelect';
import type { OverviewRange } from './OverviewRangeSelect';
import { KpiCard, ResourceCard, SectionCard } from './OverviewCards';
import { useDashboardSummary } from './useDashboardSummary';
import ResellerWalletCard from '@/components/reseller/ResellerWalletCard';
import { mean, peak, useOverviewHistory } from './useOverviewHistory';
import type { PanelUpdateInfo } from './PanelUpdateModal';
const JsonEditor = lazy(() => import('@/components/form/JsonEditor'));
const PanelUpdateModal = lazy(() => import('./PanelUpdateModal'));
const LogModal = lazy(() => import('./LogModal'));
const BackupModal = lazy(() => import('./BackupModal'));
const SystemHistoryModal = lazy(() => import('./SystemHistoryModal'));
const XrayMetricsModal = lazy(() => import('./XrayMetricsModal'));
const XrayLogModal = lazy(() => import('./XrayLogModal'));
const AmneziaWGLogModal = lazy(() => import('./AmneziaWGLogModal'));
const VersionModal = lazy(() => import('./VersionModal'));
import './IndexPage.css';

const XRAY_STATE_KEYS: Record<string, string> = {
  running: 'pages.index.xrayStatusRunning',
  stop: 'pages.index.xrayStatusStop',
  error: 'pages.index.xrayStatusError',
};

export default function IndexPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { status, fetched, fetchError, refresh } = useStatusQuery();
  const { isMobile } = useMediaQuery();
  const [messageApi, messageContextHolder] = message.useMessage();
  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);

  const [accessLogEnable, setAccessLogEnable] = useState(false);
  const [devChannelEnable, setDevChannelEnable] = useState(false);
  const [panelUpdateInfo, setPanelUpdateInfo] = useState<PanelUpdateInfo>({
    currentVersion: '',
    latestVersion: '',
    updateAvailable: false,
  });

  const basePath = window.X_UI_BASE_PATH || '';

  const [showIp, setShowIp] = useState(false);
  const [logsOpen, setLogsOpen] = useState(false);
  const [backupOpen, setBackupOpen] = useState(false);
  const [panelUpdateOpen, setPanelUpdateOpen] = useState(false);
  const [sysHistoryOpen, setSysHistoryOpen] = useState(false);
  const [xrayMetricsOpen, setXrayMetricsOpen] = useState(false);
  const [xrayLogsOpen, setXrayLogsOpen] = useState(false);
  const [amneziawgLogsOpen, setAmneziawgLogsOpen] = useState(false);
  const [versionOpen, setVersionOpen] = useState(false);
  const [configTextOpen, setConfigTextOpen] = useState(false);
  const [configText, setConfigText] = useState('');
  const [loading, setLoading] = useState(false);
  const [loadingTip, setLoadingTip] = useState(t('loading'));

  const [historyRange, setHistoryRange] = useState<OverviewRange>(2);
  const history = useOverviewHistory(status, fetched && !fetchError, historyRange);
  const { summary, users } = useDashboardSummary(fetched && !fetchError);

  useEffect(() => {
    HttpUtil.post<{ accessLogEnable?: boolean; devChannelEnable?: boolean }>(
      '/panel/api/setting/defaultSettings',
    ).then((msg) => {
      if (msg?.success && msg.obj) {
        setAccessLogEnable(!!msg.obj.accessLogEnable);
        setDevChannelEnable(!!msg.obj.devChannelEnable);
      }
    });
    HttpUtil.get<PanelUpdateInfo>('/panel/api/server/getPanelUpdateInfo').then((msg) => {
      if (msg?.success && msg.obj) setPanelUpdateInfo(msg.obj);
    });
  }, []);

  const displayVersion = useMemo(
    () => window.X_UI_CUR_VER || panelUpdateInfo.currentVersion || '?',
    [panelUpdateInfo.currentVersion],
  );

  const setBusy = useCallback(({ busy, tip }: { busy: boolean; tip?: string }) => {
    setLoading(busy);
    if (tip) setLoadingTip(tip);
  }, []);

  const stopXray = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/stopXrayService');
    await refresh();
  }, [refresh]);

  const restartXray = useCallback(async () => {
    await HttpUtil.post('/panel/api/server/restartXrayService');
    await refresh();
  }, [refresh]);

  async function handleChannelChange(dev: boolean) {
    const res = await HttpUtil.post('/panel/api/server/setUpdateChannel', { dev });
    if (!res?.success) return;
    setDevChannelEnable(dev);
    const msg = await HttpUtil.get<PanelUpdateInfo>('/panel/api/server/getPanelUpdateInfo');
    if (msg?.success && msg.obj) setPanelUpdateInfo(msg.obj);
  }

  async function openConfig() {
    setLoading(true);
    try {
      const msg = await HttpUtil.get('/panel/api/server/getConfigJson');
      if (!msg?.success) return;
      setConfigText(JSON.stringify(msg.obj, null, 2));
      setConfigTextOpen(true);
    } finally {
      setLoading(false);
    }
  }

  async function copyConfig() {
    const ok = await ClipboardManager.copyText(configText || '');
    if (ok) messageApi.success(t('copied'));
  }

  function downloadConfig() {
    FileManager.downloadTextFile(configText, 'config.json');
  }

  const pageClass = `index-page ${isDark ? 'is-dark' : ''} ${isUltra ? 'is-ultra' : ''}`.trim();
  const totalDisk = status.disk.total;
  const freeDisk = Math.max(0, totalDisk - status.disk.current);

  const health = useMemo(() => {
    const items = [
      { name: t('pages.index.cpu'), value: status.cpu.percent },
      { name: t('pages.index.memory'), value: status.mem.percent },
      { name: t('pages.index.swap'), value: status.swap.percent },
      { name: t('pages.index.storage'), value: status.disk.percent },
    ];
    const list = (xs: typeof items) => xs.map((i) => `${i.name} ${i.value.toFixed(0)}%`).join(', ');
    const crit = items.filter((i) => i.value >= USAGE_CRIT_PERCENT);
    if (crit.length)
      return {
        text: t('pages.index.healthCritical', { list: list(crit) }),
        color: USAGE_CRIT_COLOR,
      };
    const warm = items.filter((i) => i.value >= USAGE_WARN_PERCENT);
    if (warm.length)
      return { text: t('pages.index.healthWarm', { list: list(warm) }), color: USAGE_WARN_COLOR };
    return null;
  }, [status, t]);

  const share = (value: number) =>
    summary && summary.total > 0
      ? t('pages.index.ov.share', { percent: Math.round((value / summary.total) * 100) })
      : undefined;

  const xrayRunning = status.xray.state === 'running';
  const netAvailable = status.metricAvailable('netTraffic');
  const trafficTotal = status.netTraffic.sent + status.netTraffic.recv;
  const recvShare = trafficTotal > 0 ? (status.netTraffic.recv / trafficTotal) * 100 : 50;

  const rangeAction = (
    <OverviewRangeSelect value={historyRange} onChange={setHistoryRange} />
  );

  const quickLinks = [
    { to: '/clients', label: t('pages.index.ov.quickClients'), icon: <TeamOutlined aria-hidden /> },
    { to: '/nodes', label: t('pages.index.ov.quickNodes'), icon: <CloudServerOutlined aria-hidden /> },
    {
      to: '/inbound-groups',
      label: t('pages.index.ov.quickServices'),
      icon: <HddOutlined aria-hidden />,
    },
    { to: '/hosts', label: t('pages.index.ov.quickHosts'), icon: <DatabaseOutlined aria-hidden /> },
  ];

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />

        <Layout className="content-shell">
          <Layout.Content className="content-area">
            <ResellerWalletCard />
            <Spin
              aria-live="off"
              spinning={loading || !fetched}
              delay={200}
              description={loading ? loadingTip : t('loading')}
              size="large"
            >
              {!fetched ? (
                <div className="loading-spacer" />
              ) : fetchError ? (
                <Result
                  status="error"
                  title={t('somethingWentWrong')}
                  subTitle={fetchError}
                  extra={
                    <Button type="primary" onClick={refresh}>
                      {t('refresh')}
                    </Button>
                  }
                />
              ) : (
                <div className="ov-page ov-stack">
                  {/* Rebecca-style page header: title + description, Xray badge + refresh. */}
                  <div className="ov-head">
                    <div className="ov-head-text">
                      <h1 className="ov-head-title">{t('menu.dashboard')}</h1>
                      <p className="ov-head-desc">{t('pages.index.ov.desc')}</p>
                    </div>
                    <div className="ov-head-actions">
                      <span className="ov-state" data-state={status.xray.state}>
                        <span className="ov-state-dot" style={{ color: status.xray.color }} />
                        <span>{`${t('pages.index.xrayStatus')} · ${t(XRAY_STATE_KEYS[status.xray.state] ?? 'pages.index.xrayStatusUnknown')}`}</span>
                      </span>
                      <Button icon={<ReloadOutlined aria-hidden />} onClick={() => void refresh()}>
                        {t('refresh')}
                      </Button>
                    </div>
                  </div>

                  <OverviewActionBar
                    status={status}
                    isMobile={isMobile}
                    accessLogEnable={accessLogEnable}
                    panelVersion={displayVersion}
                    latestVersion={panelUpdateInfo.latestVersion}
                    updateAvailable={panelUpdateInfo.updateAvailable}
                    hideStatePill
                    onStopXray={stopXray}
                    onRestartXray={restartXray}
                    onOpenLogs={() => setLogsOpen(true)}
                    onOpenXrayLogs={() => setXrayLogsOpen(true)}
                    onOpenAmneziaWGLogs={() => setAmneziawgLogsOpen(true)}
                    onOpenConfig={openConfig}
                    onOpenBackup={() => setBackupOpen(true)}
                    onOpenSystemHistory={() => setSysHistoryOpen(true)}
                    onOpenXrayMetrics={() => setXrayMetricsOpen(true)}
                    onOpenPanelUpdate={() => setPanelUpdateOpen(true)}
                    onOpenVersionSwitch={() => setVersionOpen(true)}
                  />

                  <SponsorSlot slot="dashboard" />

                  {health && (
                    <div className="ov-health" style={{ color: health.color }}>
                      <span className="ov-health-mark" />
                      {health.text}
                    </div>
                  )}

                  {/* Row 1: six client counters on one scale. */}
                  <Row gutter={[10, 10]}>
                    <Col xs={12} sm={8} xl={4}>
                      <KpiCard
                        label={t('clients')}
                        value={summary ? summary.total.toLocaleString() : '—'}
                        hint={
                          summary
                            ? `${summary.onlineCount.toLocaleString()} ${t('online')}`
                            : undefined
                        }
                        icon={<TeamOutlined aria-hidden />}
                      />
                    </Col>
                    <Col xs={12} sm={8} xl={4}>
                      <KpiCard
                        label={t('subscription.active')}
                        value={summary ? summary.active.toLocaleString() : '—'}
                        hint={summary ? share(summary.active) : undefined}
                        icon={<LineChartOutlined aria-hidden />}
                        tone="var(--ant-color-success)"
                      />
                    </Col>
                    <Col xs={12} sm={8} xl={4}>
                      <KpiCard
                        label={t('online')}
                        value={summary ? summary.onlineCount.toLocaleString() : '—'}
                        hint={summary ? share(summary.onlineCount) : undefined}
                        icon={<DashboardOutlined aria-hidden />}
                        tone="var(--ant-color-primary)"
                      />
                    </Col>
                    <Col xs={12} sm={8} xl={4}>
                      <KpiCard
                        label={t('depleted')}
                        value={summary ? summary.depletedCount.toLocaleString() : '—'}
                        hint={summary ? share(summary.depletedCount) : undefined}
                        icon={<ExclamationCircleOutlined aria-hidden />}
                        tone="var(--ant-color-warning)"
                      />
                    </Col>
                    <Col xs={12} sm={8} xl={4}>
                      <KpiCard
                        label={t('depletingSoon')}
                        value={summary ? summary.expiringCount.toLocaleString() : '—'}
                        hint={summary ? share(summary.expiringCount) : undefined}
                        icon={<ClockCircleOutlined aria-hidden />}
                        tone="var(--ant-color-info)"
                      />
                    </Col>
                    <Col xs={12} sm={8} xl={4}>
                      <KpiCard
                        label={t('disabled')}
                        value={summary ? summary.deactiveCount.toLocaleString() : '—'}
                        hint={summary ? share(summary.deactiveCount) : undefined}
                        icon={<PauseCircleOutlined aria-hidden />}
                      />
                    </Col>
                  </Row>

                  {/* Row 2: host resources. */}
                  <Row gutter={[10, 10]}>
                    <Col xs={24} sm={12} xl={6}>
                      <ResourceCard
                        label={t('pages.index.cpu')}
                        value={
                          status.metricAvailable('cpu')
                            ? `${status.cpu.percent.toFixed(1)}%`
                            : '—'
                        }
                        detail={
                          status.resourceScope === 'container'
                            ? `${status.logicalPro} vCPU`
                            : `${status.cpuCores} / ${status.logicalPro}T`
                        }
                        percent={status.cpu.percent}
                        footerLeft={`${t('pages.index.avg')} ${mean(history.series.cpu).toFixed(1)}%`}
                        footerRight={`${t('pages.index.peak')} ${peak(history.series.cpu).toFixed(1)}%`}
                      />
                    </Col>
                    <Col xs={24} sm={12} xl={6}>
                      <ResourceCard
                        label={t('pages.index.memory')}
                        value={SizeFormatter.sizeFormat(status.mem.current)}
                        detail={`/ ${SizeFormatter.sizeFormat(status.mem.total)}`}
                        percent={status.mem.percent}
                        footerLeft={`${t('pages.index.avg')} ${mean(history.series.mem).toFixed(1)}%`}
                        footerRight={`${t('pages.index.peak')} ${peak(history.series.mem).toFixed(1)}%`}
                      />
                    </Col>
                    <Col xs={24} sm={12} xl={6}>
                      <ResourceCard
                        label={t('pages.index.swap')}
                        value={
                          status.metricAvailable('swap')
                            ? SizeFormatter.sizeFormat(status.swap.current)
                            : '—'
                        }
                        detail={`/ ${SizeFormatter.sizeFormat(status.swap.total)}`}
                        percent={status.swap.percent}
                        footerLeft={`${t('pages.index.avg')} ${mean(history.series.swap).toFixed(1)}%`}
                        footerRight={`${t('pages.index.peak')} ${peak(history.series.swap).toFixed(1)}%`}
                      />
                    </Col>
                    <Col xs={24} sm={12} xl={6}>
                      <ResourceCard
                        label={t('pages.index.storage')}
                        value={SizeFormatter.sizeFormat(status.disk.current)}
                        detail={`/ ${SizeFormatter.sizeFormat(totalDisk)}`}
                        percent={status.disk.percent}
                        footerLeft={`${t('pages.index.free')} ${SizeFormatter.sizeFormat(freeDisk)}`}
                        footerRight={`${t('pages.index.avg')} ${mean(history.series.diskUsage).toFixed(1)}%`}
                      />
                    </Col>
                  </Row>

                  {/* Row 3: bandwidth trend + system overview. */}
                  <Row gutter={[10, 10]}>
                    <Col xs={24} lg={16}>
                      <SectionCard
                        title={t('pages.index.ov.bandwidthTitle')}
                        icon={<LineChartOutlined aria-hidden />}
                        action={
                          <span className="ov-sec-actions">
                            {!isMobile && (
                              <span className="ov-legend">
                                <span className="ov-legend-item">
                                  <span className="ov-dot" style={{ background: 'var(--ant-color-primary)' }} />
                                  {t('pages.index.ov.incoming')}
                                </span>
                                <span className="ov-legend-item">
                                  <span className="ov-dot" style={{ background: 'var(--ant-color-text-tertiary)' }} />
                                  {t('pages.index.ov.outgoing')}
                                </span>
                              </span>
                            )}
                            {rangeAction}
                          </span>
                        }
                        contentClassName="ov-sec-body-flush"
                      >
                        {!netAvailable ? (
                          <Alert
                            type="warning"
                            showIcon
                            title={t('pages.settings.networkTrafficUnavailable')}
                            description={status.networkInterface?.error}
                          />
                        ) : (
                          <>
                            <div className="ov-bw-strip">
                              <div className="ov-bw-cell">
                                <span className="ov-bw-tile is-down">
                                  <ArrowDownOutlined aria-hidden />
                                </span>
                                <div className="ov-bw-main">
                                  <span className="ov-bw-label">
                                    {t('pages.index.ov.incomingSpeed')}
                                  </span>
                                  <span className="ov-bw-value">
                                    {SizeFormatter.speedFormat(status.netIO.down)}
                                  </span>
                                </div>
                                {!isMobile && (
                                  <div className="ov-bw-side">
                                    <span className="ov-bw-side-label">
                                      {t('pages.index.ov.incoming')}
                                    </span>
                                    <span className="ov-bw-side-value">
                                      {SizeFormatter.sizeFormat(status.netTraffic.recv)}
                                    </span>
                                  </div>
                                )}
                              </div>
                              <div className="ov-bw-cell">
                                <span className="ov-bw-tile is-up">
                                  <ArrowUpOutlined aria-hidden />
                                </span>
                                <div className="ov-bw-main">
                                  <span className="ov-bw-label">
                                    {t('pages.index.ov.outgoingSpeed')}
                                  </span>
                                  <span className="ov-bw-value">
                                    {SizeFormatter.speedFormat(status.netIO.up)}
                                  </span>
                                </div>
                                {!isMobile && (
                                  <div className="ov-bw-side">
                                    <span className="ov-bw-side-label">
                                      {t('pages.index.ov.outgoing')}
                                    </span>
                                    <span className="ov-bw-side-value">
                                      {SizeFormatter.sizeFormat(status.netTraffic.sent)}
                                    </span>
                                  </div>
                                )}
                              </div>
                            </div>
                            <div className="ov-bw-chart">
                              <Sparkline
                                data={history.series.netUp}
                                data2={history.series.netDown}
                                labels={history.labels}
                                height={132}
                                strokeWidth={1.6}
                                fillOpacity={0.22}
                                showTooltip={false}
                                showLegend={false}
                                showAxes={false}
                                showGrid
                                valueMax={null}
                                name1={t('pages.index.upload')}
                                name2={t('pages.index.download')}
                                yFormatter={SizeFormatter.speedFormat}
                              />
                            </div>
                          </>
                        )}
                      </SectionCard>
                    </Col>
                    <Col xs={24} lg={8}>
                      <SectionCard
                        title={t('pages.index.ov.systemTitle')}
                        icon={<CloudServerOutlined aria-hidden />}
                      >
                        <div className="ov-sys-rows">
                          <div className="ov-sys-row">
                            <span>{t('pages.index.ov.sysUptime')}</span>
                            <bdi>
                              {status.metricAvailable('uptime')
                                ? TimeFormatter.formatSecond(status.uptime)
                                : '—'}
                            </bdi>
                          </div>
                          <div className="ov-sys-row">
                            <span>{t('pages.index.ov.panelUptime')}</span>
                            <bdi>{TimeFormatter.formatSecond(status.appUptime)}</bdi>
                          </div>
                          <div className="ov-sys-row">
                            <span>{t('pages.index.ov.xrayUptime')}</span>
                            <bdi>{TimeFormatter.formatSecond(status.appStats.uptime)}</bdi>
                          </div>
                        </div>
                        <div className="ov-sys-grid">
                          <div className="ov-sys-cell">
                            <span className="ov-sys-cell-label">
                              {t('pages.index.ov.panelVersion')}
                            </span>
                            <span className="ov-sys-cell-value">
                              {formatPanelVersion(displayVersion)}
                            </span>
                          </div>
                          <div className="ov-sys-cell">
                            <span className="ov-sys-cell-label">Xray</span>
                            <span className="ov-sys-cell-value">
                              {xrayRunning ? (
                                <CheckCircleOutlined
                                  aria-hidden
                                  style={{ color: 'var(--ant-color-success)' }}
                                />
                              ) : (
                                <ExclamationCircleOutlined
                                  aria-hidden
                                  style={{ color: 'var(--ant-color-error)' }}
                                />
                              )}{' '}
                              {status.xray.version || '—'}
                            </span>
                          </div>
                          <div className="ov-sys-cell">
                            <span className="ov-sys-cell-label">
                              {t('pages.index.ov.loadAverage')}
                            </span>
                            <span className="ov-sys-cell-value">
                              {status.loads.map((v) => v.toFixed(2)).join(' · ') || '—'}
                            </span>
                          </div>
                          <div className="ov-sys-cell">
                            <span className="ov-sys-cell-label">{t('pages.index.ov.cores')}</span>
                            <span className="ov-sys-cell-value">
                              {status.cpuCores} / {status.logicalPro}
                            </span>
                          </div>
                          <div className="ov-sys-cell">
                            <span className="ov-sys-cell-label">
                              {t('pages.index.ov.panelMemory')}
                            </span>
                            <span className="ov-sys-cell-value">
                              {SizeFormatter.sizeFormat(status.appStats.mem)}
                            </span>
                          </div>
                          <div className="ov-sys-cell">
                            <span className="ov-sys-cell-label">{t('pages.index.threads')}</span>
                            <span className="ov-sys-cell-value">{status.appStats.threads}</span>
                          </div>
                        </div>
                        <div className="ov-sys-ip">
                          <span className="ov-sys-ip-label">
                            <span>{t('pages.index.ipAddresses')}</span>
                            <Tooltip title={t('pages.index.toggleIpVisibility')}>
                              {showIp ? (
                                <EyeOutlined
                                  className="ip-toggle-icon"
                                  role="button"
                                  tabIndex={0}
                                  aria-label={t('pages.index.toggleIpVisibility')}
                                  onClick={() => setShowIp(false)}
                                  onKeyDown={activateOnKey(() => setShowIp(false))}
                                />
                              ) : (
                                <EyeInvisibleOutlined
                                  className="ip-toggle-icon"
                                  role="button"
                                  tabIndex={0}
                                  aria-label={t('pages.index.toggleIpVisibility')}
                                  onClick={() => setShowIp(true)}
                                  onKeyDown={activateOnKey(() => setShowIp(true))}
                                />
                              )}
                            </Tooltip>
                          </span>
                          <span className={`ov-ip${showIp ? '' : ' ip-hidden'}`}>
                            <span className="ov-mono">{status.publicIP.ipv4}</span>
                            <span className="ov-mono ov-ip-v6">{status.publicIP.ipv6}</span>
                          </span>
                        </div>
                      </SectionCard>
                    </Col>
                  </Row>

                  {/* PW-only: live connection counts (was its own card pre-mirror). */}
                  <SectionCard
                    title={t('pages.index.connectionCount')}
                    icon={<ApiOutlined aria-hidden />}
                    action={
                      <span className="ov-sec-actions">
                        {!isMobile && (
                          <span className="ov-legend">
                            <span className="ov-legend-item">
                              <span className="ov-dot" style={{ background: 'var(--ant-color-primary)' }} />
                              TCP
                            </span>
                            <span className="ov-legend-item">
                              <span className="ov-dot" style={{ background: 'var(--ant-color-text-tertiary)' }} />
                              UDP
                            </span>
                          </span>
                        )}
                        {rangeAction}
                      </span>
                    }
                    contentClassName="ov-sec-body-flush"
                  >
                    <div className="ov-bw-strip">
                      <div className="ov-bw-cell">
                        <div className="ov-bw-main">
                          <span className="ov-bw-label">TCP</span>
                          <span className="ov-bw-value">
                            {status.tcpCount.toLocaleString()}
                          </span>
                        </div>
                      </div>
                      <div className="ov-bw-cell">
                        <div className="ov-bw-main">
                          <span className="ov-bw-label">UDP</span>
                          <span className="ov-bw-value">
                            {status.udpCount.toLocaleString()}
                          </span>
                        </div>
                      </div>
                    </div>
                    <div className="ov-bw-chart">
                      <Sparkline
                        data={history.series.tcpCount}
                        data2={history.series.udpCount}
                        labels={history.labels}
                        height={110}
                        strokeWidth={1.6}
                        fillOpacity={0.22}
                        showTooltip={false}
                        showLegend={false}
                        showAxes={false}
                        showGrid
                        valueMax={null}
                        name1="TCP"
                        name2="UDP"
                        yFormatter={(v) => Math.round(v).toLocaleString()}
                      />
                    </div>
                  </SectionCard>

                  {/* Row 4: panel users / quick links / traffic split. */}
                  <Row gutter={[10, 10]}>
                    {users && (
                      <Col xs={24} lg={8}>
                        <SectionCard
                          title={t('pages.index.ov.usersTitle')}
                          icon={<SafetyCertificateOutlined aria-hidden />}
                        >
                          <div className="ov-users-grid">
                            <div className="ov-users-tile">
                              <span className="ov-users-label">{t('pages.index.ov.usersTotal')}</span>
                              <span className="ov-users-value">{users.total.toLocaleString()}</span>
                            </div>
                            <div className="ov-users-tile">
                              <span className="ov-users-label">{t('pages.index.ov.usersSuper')}</span>
                              <span className="ov-users-value">
                                {users.superAdmins.toLocaleString()}
                              </span>
                            </div>
                            <div className="ov-users-tile">
                              <span className="ov-users-label">
                                {t('pages.index.ov.usersResellers')}
                              </span>
                              <span className="ov-users-value">
                                {users.resellers.toLocaleString()}
                              </span>
                            </div>
                            <div className="ov-users-tile">
                              <span className="ov-users-label">
                                {t('pages.index.ov.usersStandard')}
                              </span>
                              <span className="ov-users-value">
                                {users.standard.toLocaleString()}
                              </span>
                            </div>
                          </div>
                          {users.topResellerName ? (
                            <div className="ov-users-top">
                              <span className="ov-users-top-label">
                                <SafetyCertificateOutlined aria-hidden />{' '}
                                {t('pages.index.ov.topReseller')}
                              </span>
                              <span className="ov-users-top-value">
                                <span>{users.topResellerName}</span>
                                <span className="ov-users-top-usage">
                                  {SizeFormatter.sizeFormat(users.topResellerSpent ?? 0)}
                                </span>
                              </span>
                            </div>
                          ) : null}
                        </SectionCard>
                      </Col>
                    )}
                    <Col xs={24} lg={users ? 8 : 12}>
                      <SectionCard
                        title={t('pages.index.ov.quickTitle')}
                        icon={<ArrowUpOutlined aria-hidden />}
                        contentClassName="ov-sec-body-tight"
                      >
                        <div className="ov-quick">
                          {quickLinks.map((item) => (
                            <button
                              key={item.to}
                              type="button"
                              className="ov-quick-row"
                              onClick={() => navigate(item.to)}
                            >
                              <span className="ov-quick-icon">{item.icon}</span>
                              <span className="ov-quick-label">{item.label}</span>
                              <ArrowUpOutlined aria-hidden className="ov-quick-arrow" />
                            </button>
                          ))}
                        </div>
                      </SectionCard>
                    </Col>
                    <Col xs={24} lg={users ? 8 : 12}>
                      <SectionCard
                        title={t('pages.index.ov.trafficTitle')}
                        icon={<DashboardOutlined aria-hidden />}
                      >
                        <div className="ov-traf-total">
                          <span>{t('pages.index.ov.trafficTotal')}</span>
                          <span className="ov-traf-total-value">
                            {SizeFormatter.sizeFormat(trafficTotal)}
                          </span>
                        </div>
                        <div className="ov-traf-bar" role="presentation">
                          <span
                            className="ov-traf-seg is-recv"
                            style={{ width: `${recvShare}%` }}
                          />
                          <span className="ov-traf-seg is-sent" />
                        </div>
                        <div className="ov-traf-legend">
                          <span className="ov-legend-item">
                            <span className="ov-dot" style={{ background: 'var(--ant-color-primary)' }} />
                            {SizeFormatter.sizeFormat(status.netTraffic.recv)}
                          </span>
                          <span className="ov-legend-item">
                            <span className="ov-dot" style={{ background: 'var(--ant-color-text-tertiary)' }} />
                            {SizeFormatter.sizeFormat(status.netTraffic.sent)}
                          </span>
                        </div>
                      </SectionCard>
                    </Col>
                  </Row>
                </div>
              )}
            </Spin>
          </Layout.Content>
        </Layout>

        <LazyMount when={panelUpdateOpen}>
          <PanelUpdateModal
            open={panelUpdateOpen}
            info={panelUpdateInfo}
            devChannelEnable={devChannelEnable}
            onChannelChange={handleChannelChange}
            onClose={() => setPanelUpdateOpen(false)}
            onBusy={setBusy}
          />
        </LazyMount>
        <LazyMount when={logsOpen}>
          <LogModal open={logsOpen} onClose={() => setLogsOpen(false)} />
        </LazyMount>
        <LazyMount when={backupOpen}>
          <BackupModal
            open={backupOpen}
            basePath={basePath}
            onClose={() => setBackupOpen(false)}
            onBusy={setBusy}
          />
        </LazyMount>
        <LazyMount when={sysHistoryOpen}>
          <SystemHistoryModal
            open={sysHistoryOpen}
            status={status}
            onClose={() => setSysHistoryOpen(false)}
          />
        </LazyMount>
        <LazyMount when={xrayMetricsOpen}>
          <XrayMetricsModal open={xrayMetricsOpen} onClose={() => setXrayMetricsOpen(false)} />
        </LazyMount>
        <LazyMount when={xrayLogsOpen}>
          <XrayLogModal open={xrayLogsOpen} onClose={() => setXrayLogsOpen(false)} />
        </LazyMount>
        <LazyMount when={amneziawgLogsOpen}>
          <AmneziaWGLogModal open={amneziawgLogsOpen} onClose={() => setAmneziawgLogsOpen(false)} />
        </LazyMount>
        <LazyMount when={versionOpen}>
          <VersionModal
            open={versionOpen}
            status={status}
            onClose={() => setVersionOpen(false)}
            onBusy={setBusy}
          />
        </LazyMount>

        <LazyMount when={configTextOpen}>
          <Modal
            open={configTextOpen}
            title={t('pages.index.config')}
            width={isMobile ? '100%' : 900}
            style={isMobile ? { top: 20, maxWidth: 'calc(100vw - 16px)' } : { top: 20 }}
            onCancel={() => setConfigTextOpen(false)}
            footer={[
              <Button
                key="download"
                onClick={downloadConfig}
                size={isMobile ? 'small' : 'middle'}
                icon={<CloudDownloadOutlined aria-hidden />}
              >
                {isMobile ? 'Download' : 'config.json'}
              </Button>,
              <Button
                key="copy"
                type="primary"
                onClick={copyConfig}
                size={isMobile ? 'small' : 'middle'}
                icon={<CopyOutlined aria-hidden />}
              >
                Copy
              </Button>,
            ]}
          >
            <JsonEditor
              value={configText}
              onChange={setConfigText}
              minHeight={isMobile ? '300px' : 'calc(100vh - 220px)'}
              maxHeight={isMobile ? '70vh' : 'calc(100vh - 220px)'}
              readOnly
            />
          </Modal>
        </LazyMount>
      </Layout>
    </ConfigProvider>
  );
}
