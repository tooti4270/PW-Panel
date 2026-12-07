import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import {
  Alert,
  Button,
  Card,
  Col,
  Collapse,
  ConfigProvider,
  Layout,
  Modal,
  Popconfirm,
  Row,
  Space,
  Spin,
  Tag,
  Tooltip,
  message,
} from 'antd';
import {
  AppstoreOutlined,
  CheckCircleFilled,
  CheckOutlined,
  CloseCircleFilled,
  CloseOutlined,
  CodeOutlined,
  DeleteOutlined,
  DownloadOutlined,
  EditOutlined,
  FileTextOutlined,
  HddOutlined,
  InfoCircleOutlined,
  LoadingOutlined,
  LockOutlined,
  PauseCircleOutlined,
  ReloadOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import './CoreSettingsPage.css';

// ---------------------------------------------------------------------------
// Types — the /panel/api/server/corepage payloads.
// ---------------------------------------------------------------------------

interface ApiMsg<T = unknown> {
  success?: boolean;
  msg?: string;
  obj?: T;
}

interface CoreStatus {
  name: string;
  state: string; // running | stopped | idle | error
  detail: string;
  version: string;
  inbounds: number;
}

interface ModuleStatus {
  name: string;
  loaded: boolean;
  optional?: boolean;
}

interface SystemStatus {
  ipForward: boolean;
  nftables: boolean;
  iproute: boolean;
  modules: ModuleStatus[];
  modulesOk: boolean;
}

interface CorePageStatus {
  cores: CoreStatus[];
  system: SystemStatus;
}

interface RunStep {
  name: string;
  ok: boolean;
  warn?: boolean;
  msg: string;
  log?: string;
}

interface StampedStep extends RunStep {
  ts: string;
}

interface ComponentOption {
  name: string;
  version: string;
  sizeBytes: number;
  installed: boolean;
  inbounds: number;
}

interface ComponentRunState {
  running: boolean;
  done: boolean;
  steps: RunStep[];
  component: string;
}

interface CoreSwitchStatus {
  choice: string;
  currentVersion: string;
  legacyVersion: string;
  legacyInstalled: boolean;
  runningVersion: string;
  masquePaused: boolean;
}

// ---------------------------------------------------------------------------
// Static per-core text. Only the cores that exist in this build remain:
// xray, and mtproto which rides inside it. (The fork's host-daemon cores
// — L2TP/IPsec, PPTP, OpenVPN, OpenConnect, SSTP, IKEv2, WireGuard-C,
// AmneziaWG, GRE — plus the SSH/RADIUS cards were removed in the wave-1
// sweep: they read not_installed forever and had no install path.)
// ---------------------------------------------------------------------------

const CORE_TITLES: Record<string, string> = {
  xray: 'Xray',
  mtproto: 'MTProto Proxy',
};

const CORE_BACKENDS: Record<string, string> = {
  xray: 'Xray-core',
  mtproto: 'telemt',
};

// ---------------------------------------------------------------------------
// LogFormatter — a port of the fork's shared log renderer: every scrap
// of log text is escaped before markup is added; colour encodes
// severity only, the source is a neutral badge.
// ---------------------------------------------------------------------------

const LOG_RANKS: Record<string, number> = {
  DEBUG: 0, TRACE: 0,
  INFO: 1,
  NOTICE: 2,
  WARNING: 3, WARN: 3,
  ERROR: 4, ERR: 4, FATAL: 4, CRIT: 4, CRITICAL: 4, PANIC: 4, ALERT: 4, EMERG: 4,
};

function escHtml(s: string): string {
  const map: Record<string, string> = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
  return String(s ?? '').replace(/[&<>"']/g, (c) => map[c]);
}

function parseLogLine(text: string): { time: string; level: string; message: string } {
  let rest = String(text ?? '');
  let time = '';
  let level = '';
  const ts = rest.match(/^\s*(\d{4}[/-]\d{2}[/-]\d{2}[ T]\d{2}:\d{2}:\d{2}(?:\.\d+)?|[A-Z][a-z]{2} {1,2}\d{1,2} \d{2}:\d{2}:\d{2})\s*/);
  if (ts) {
    time = ts[1];
    rest = rest.slice(ts[0].length);
  }
  const lvl = rest.match(/^\s*\[?([A-Za-z]{3,9})\]?(\s*[-:]\s*|\s+)/);
  if (lvl && Object.prototype.hasOwnProperty.call(LOG_RANKS, lvl[1].toUpperCase())) {
    level = lvl[1].toUpperCase();
    rest = rest.slice(lvl[0].length);
  }
  return { time, level, message: rest };
}

function logLevelClass(level: string): string {
  const r = LOG_RANKS[level];
  if (r === 4) return 'log-error';
  if (r === 3) return 'log-warn';
  if (r === 2 || r === 1) return 'log-info';
  if (r === 0) return 'log-debug';
  return '';
}

function renderLogHtml(text: string, source: string): string {
  const body = String(text ?? '').replace(/\s+$/, '');
  if (!body) return '';
  return body
    .split('\n')
    .filter((l) => l.trim())
    .map((l) => {
      const { time, level, message: msg } = parseLogLine(l);
      const badge = source ? `<span class="log-src">${escHtml(source)}</span>` : '';
      let out = '';
      if (time) out += `<span class="log-time">${escHtml(time)}</span> `;
      if (level) out += `<span class="log-lvl ${logLevelClass(level)}">${escHtml(level)}</span> `;
      out += `<span class="log-msg">${escHtml(msg)}</span>`;
      return `<div class="log-line">${badge}<span class="log-body">${out}</span></div>`;
    })
    .join('');
}

function tsNow(): string {
  const d = new Date();
  const p = (n: number) => String(n).padStart(2, '0');
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function formatSize(bytes: number): string {
  if (!bytes) return '—';
  const units = ['B', 'KB', 'MB', 'GB'];
  let v = bytes;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`;
}

// ---------------------------------------------------------------------------
// The page: the two real cores, the on-demand components, the pinned
// two-core switch, and the host system status. Colours come from the
// v3 antd theme.
// ---------------------------------------------------------------------------

export default function CoreSettingsPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { isDark, isUltra, antdThemeConfig } = useTheme();

  const [spinning, setSpinning] = useState(false);
  const [cores, setCores] = useState<CoreStatus[]>([]);
  const [system, setSystem] = useState<SystemStatus>({ ipForward: false, nftables: false, iproute: false, modules: [], modulesOk: true });

  const [components, setComponents] = useState<ComponentOption[]>([]);
  const [coreSwitch, setCoreSwitch] = useState<CoreSwitchStatus | null>(null);

  // Component run console.
  const [provisionVisible, setProvisionVisible] = useState(false);
  const [provisionResult, setProvisionResult] = useState<StampedStep[]>([]);
  const [provisionRunning, setProvisionRunning] = useState(false);
  const [provisionDone, setProvisionDone] = useState(false);
  const [expanded, setExpanded] = useState<Record<number, boolean>>({});
  const [componentAction, setComponentAction] = useState<'install' | 'remove'>('install');
  const provStamps = useRef<string[]>([]);
  const provTimer = useRef<number | null>(null);
  const provStartMs = useRef(0);
  const provEndMs = useRef(0);
  const [nowMs, setNowMs] = useState(0);
  const termRef = useRef<HTMLDivElement | null>(null);
  const [componentRunning, setComponentRunning] = useState(false);

  // Logs modal.
  const [logsVisible, setLogsVisible] = useState(false);
  const [logsLoading, setLogsLoading] = useState(false);
  const [logsCore, setLogsCore] = useState('');
  const [logsTitle, setLogsTitle] = useState('');
  const [logsContent, setLogsContent] = useState('');
  const [logsLive, setLogsLiveState] = useState(false);
  const logsLiveRef = useRef(false);

  const pageClass = useMemo(() => {
    const classes = ['core-settings-page', 'core-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const coreTitle = useCallback((name: string) => CORE_TITLES[name] || name, []);
  const coreBackend = useCallback((name: string) => CORE_BACKENDS[name] || '-', []);

  const loadStatus = useCallback(async (showSpin: boolean) => {
    if (showSpin) setSpinning(true);
    const msg = (await HttpUtil.get('/panel/api/server/corepage/status', undefined, { silent: true })) as ApiMsg<CorePageStatus>;
    if (msg?.success && msg.obj) {
      setCores(msg.obj.cores || []);
      setSystem(msg.obj.system || { ipForward: false, nftables: false, iproute: false, modules: [], modulesOk: true });
    }
    setSpinning(false);
  }, []);

  const loadComponents = useCallback(async () => {
    const [cat, cs] = await Promise.all([
      HttpUtil.get('/panel/api/server/components', undefined, { silent: true }) as Promise<ApiMsg<ComponentOption[]>>,
      HttpUtil.get('/panel/api/server/coreStatus', undefined, { silent: true }) as Promise<ApiMsg<CoreSwitchStatus>>,
    ]);
    if (cat?.success && Array.isArray(cat.obj)) setComponents(cat.obj);
    if (cs?.success && cs.obj) setCoreSwitch(cs.obj);
  }, []);

  useEffect(() => {
    void loadStatus(true);
    void loadComponents();
    const poll = window.setInterval(() => void loadStatus(false), 5000);
    return () => {
      window.clearInterval(poll);
      if (provTimer.current) window.clearTimeout(provTimer.current);
    };
  }, [loadStatus, loadComponents]);

  // --- core card actions -----------------------------------------------------

  async function restartCore(core: string) {
    setSpinning(true);
    await HttpUtil.post(`/panel/api/server/corepage/restart/${core}`);
    await loadStatus(false);
    setSpinning(false);
  }

  async function restartAll() {
    setSpinning(true);
    await HttpUtil.post('/panel/api/server/corepage/restart-all');
    await loadStatus(false);
    setSpinning(false);
  }

  async function stopCore(core: string) {
    setSpinning(true);
    await HttpUtil.post(`/panel/api/server/corepage/stop/${core}`);
    await loadStatus(false);
    setSpinning(false);
  }

  const stateText = useCallback((state: string) => {
    switch (state) {
      case 'running': return t('pages.core.stateRunning');
      case 'stopped': return t('pages.core.stateStopped');
      case 'idle': return t('pages.core.stateIdle');
      case 'error': return t('pages.core.stateError');
      default: return state;
    }
  }, [t]);

  // --- logs ------------------------------------------------------------------

  const scrollLogs = useCallback(() => {
    const el = document.getElementById('core-log-pane');
    if (el) el.scrollTop = el.scrollHeight;
  }, []);

  const loadLogs = useCallback(async (core: string, quiet = false) => {
    if (!quiet) setLogsLoading(true);
    const msg = (await HttpUtil.get(`/panel/api/server/corepage/logs/${core}`, undefined, { silent: true })) as ApiMsg<string>;
    if (!quiet) setLogsLoading(false);
    if (msg?.success) {
      const atBottom = (() => {
        const el = document.getElementById('core-log-pane');
        return !el || el.scrollTop + el.clientHeight >= el.scrollHeight - 24;
      })();
      setLogsContent(typeof msg.obj === 'string' ? msg.obj : '');
      if (atBottom) window.setTimeout(scrollLogs, 50);
    }
  }, [scrollLogs]);

  const setLogsLive = useCallback((on: boolean) => {
    logsLiveRef.current = on;
    setLogsLiveState(on);
  }, []);

  useEffect(() => {
    if (!logsVisible || !logsLive) return;
    const iv = window.setInterval(() => {
      if (!logsLiveRef.current) return;
      void loadLogs(logsCore, true);
    }, 3000);
    return () => window.clearInterval(iv);
  }, [logsVisible, logsLive, logsCore, loadLogs]);

  async function showLogs(core: string) {
    setLogsCore(core);
    setLogsTitle(coreTitle(core));
    setLogsContent('');
    setLogsLive(false);
    setLogsVisible(true);
    await loadLogs(core);
  }

  function downloadLogs() {
    if (!logsContent) return;
    const d = new Date();
    const p = (n: number) => String(n).padStart(2, '0');
    const stamp = `${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}${p(d.getSeconds())}`;
    const plain = logsContent
      .replace(/\s+$/, '')
      .split('\n')
      .filter((l) => l.trim())
      .map((l) => `[${logsCore}] ${l}`)
      .join('\n');
    const blob = new Blob([plain], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${logsCore || 'core'}-logs-${stamp}.txt`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(url);
  }

  const logsHtml = useMemo(() => {
    if (!logsContent) return `<div class="log-empty">${escHtml(t('pages.core.noLogs'))}</div>`;
    return renderLogHtml(logsContent, logsCore);
  }, [logsContent, logsCore, t]);

  // --- component run console ---------------------------------------------------

  const scrollTerm = useCallback(() => {
    const el = termRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, []);

  // applySteps stamps every newly-arrived step with a client-side
  // wall-clock time (the server streams the same growing array on each
  // poll, so we only stamp indices we haven't seen).
  const applySteps = useCallback((steps: RunStep[]) => {
    for (let i = provStamps.current.length; i < steps.length; i++) {
      provStamps.current.push(tsNow());
    }
    setProvisionResult(steps.map((s, i) => ({ ...s, ts: provStamps.current[i] })));
    window.setTimeout(scrollTerm, 30);
  }, [scrollTerm]);

  const tick = useCallback(() => setNowMs(Date.now()), []);

  const resetConsole = useCallback(() => {
    setProvisionResult([]);
    provStamps.current = [];
    setExpanded({});
    setProvisionDone(false);
    setProvisionRunning(true);
    setProvisionVisible(true);
    provStartMs.current = Date.now();
    provEndMs.current = 0;
    setNowMs(provStartMs.current);
  }, []);

  const pollRun = useCallback(() => {
    if (provTimer.current) window.clearTimeout(provTimer.current);
    provTimer.current = window.setTimeout(async () => {
      const msg = (await HttpUtil.get('/panel/api/server/components/runState', undefined, { silent: true })) as ApiMsg<ComponentRunState>;
      if (msg?.success && msg.obj) {
        applySteps(msg.obj.steps || []);
        setProvisionRunning(!!msg.obj.running);
        setProvisionDone(!!msg.obj.done);
        tick();
        if (!msg.obj.running) {
          provEndMs.current = Date.now();
          setComponentRunning(false);
          const failed = (msg.obj.steps || []).some((s) => !s.ok);
          if (failed) message.error(t('pages.core.components.toasts.runFailed'));
          else if (componentAction === 'remove') message.success(t('pages.core.components.toasts.removeDone'));
          else message.success(t('pages.core.components.toasts.installDone'));
          await loadComponents();
          await loadStatus(false);
          window.setTimeout(scrollTerm, 30);
          return; // run finished, stop polling
        }
      }
      pollRun();
    }, 600);
  }, [applySteps, tick, componentAction, loadComponents, loadStatus, scrollTerm, t]);

  // --- on-demand components -----------------------------------------------------------

  const componentBusy = componentRunning || provisionRunning;

  function componentTitle(name: string) {
    return {
      singbox: t('pages.core.components.singboxTitle'),
      mieru: t('pages.core.components.mieruTitle'),
      trusttunnel: t('pages.core.components.trusttunnelTitle'),
      'xray-legacy': t('pages.core.components.xrayLegacyTitle'),
    }[name] || name;
  }

  function componentDesc(name: string) {
    return {
      singbox: t('pages.core.components.singboxDesc'),
      mieru: t('pages.core.components.mieruDesc'),
      trusttunnel: t('pages.core.components.trusttunnelDesc'),
      'xray-legacy': t('pages.core.components.xrayLegacyDesc'),
    }[name] || '';
  }

  function dependentsText(comp: ComponentOption) {
    return t('pages.core.components.dependents').replace('%d', String(comp.inbounds));
  }

  // Install/remove POST first and open the console only when a run
  // actually started: a synchronous refusal comes back as a failed
  // response and HttpUtil has already shown the server's message.
  async function installComponent(name: string) {
    if (componentBusy) return;
    setComponentAction('install');
    const msg = (await HttpUtil.post(`/panel/api/server/components/install/${name}`)) as ApiMsg<{ started: boolean }>;
    if (!msg || !msg.success) return;
    resetConsole();
    setComponentRunning(true);
    pollRun();
  }

  async function removeComponent(name: string) {
    if (componentBusy) return;
    setComponentAction('remove');
    const msg = (await HttpUtil.post(`/panel/api/server/components/remove/${name}`)) as ApiMsg<{ started: boolean }>;
    if (!msg || !msg.success) return;
    resetConsole();
    setComponentRunning(true);
    pollRun();
  }

  // --- two-core switch (§4, kept working exactly as before) ------------------------------

  async function switchCore(version: string) {
    Modal.confirm({
      title: t('pages.settings.coreSettings.switchConfirm', {
        defaultValue: 'Switch the local Xray core? Xray restarts on the selected core; nodes are not affected.',
      }),
      content: version,
      onOk: async () => {
        const msg = (await HttpUtil.post(`/panel/api/server/switchCore/${version}`)) as ApiMsg;
        if (!msg?.success) {
          message.error(msg?.msg || t('somethingWentWrong'));
          return;
        }
        message.success(t('success'));
        void loadComponents();
        void loadStatus(false);
      },
    });
  }

  // --- console derived values -----------------------------------------------------------

  function glyph(item: RunStep) {
    if (!item.ok) return '✗';
    if (item.warn) return '!';
    return '✓';
  }

  function lineClass(item: RunStep) {
    if (!item.ok) return 'term-err';
    if (item.warn) return 'term-warn';
    return 'term-ok';
  }

  function elapsedText() {
    if (!provStartMs.current) return '';
    const end = provEndMs.current || nowMs;
    const s = Math.round((end - provStartMs.current) / 1000);
    return s > 0 ? `done in ${s}s` : '';
  }

  // The step count is host-dependent and unknown in advance, so the
  // bar runs off a smooth estimate that never overflows; it snaps to
  // 100% only once the run is actually done.
  function provProgress() {
    if (provisionDone && !provisionRunning) return 100;
    const done = provisionResult.length;
    const est = Math.max(20, done + 2);
    return Math.min(96, Math.round((done / est) * 100));
  }

  function provSummary() {
    const r = provisionResult;
    const err = r.filter((s) => !s.ok).length;
    const warn = r.filter((s) => s.ok && s.warn).length;
    const ok = r.length - err - warn;
    let out = `✓ ${ok}`;
    if (warn) out += `   ! ${warn}`;
    if (err) out += `   ✗ ${err}`;
    return out;
  }

  function okCount() {
    return provisionResult.filter((s) => s.ok).length;
  }

  function currentStep() {
    const n = provisionResult.length;
    return n ? provisionResult[n - 1].name : '';
  }

  function toggleStep(i: number) {
    setExpanded((prev) => ({ ...prev, [i]: !prev[i] }));
  }

  function headStateClass() {
    if (provisionRunning) return 'head-running';
    if (provisionDone) return 'head-ok';
    return 'head-idle';
  }

  function headStateIcon() {
    if (provisionRunning) return <LoadingOutlined spin aria-hidden />;
    if (provisionDone) return <CheckOutlined aria-hidden />;
    return <ThunderboltOutlined aria-hidden />;
  }

  function provisionTitle() {
    if (componentAction === 'remove') {
      if (provisionRunning) return t('pages.core.components.removeRunning');
      if (provisionDone) return t('pages.core.components.removeDone');
      return t('pages.core.components.remove');
    }
    if (provisionRunning) return t('pages.core.components.installRunning');
    if (provisionDone) return t('pages.core.components.installDone');
    return t('pages.core.components.install');
  }

  // --- render ---------------------------------------------------------------------

  const sysTile = (ok: boolean, name: string, stateLabel: string) => (
    <div className={`sys-tile ${ok ? 'sys-tile-ok' : 'sys-tile-bad'}`}>
      {ok
        ? <CheckCircleFilled className="sys-tile-icon" aria-hidden />
        : <CloseCircleFilled className="sys-tile-icon" aria-hidden />}
      <div>
        <div className="sys-tile-name">{name}</div>
        <div className="sys-tile-state">{stateLabel}</div>
      </div>
    </div>
  );

  return (
    <ConfigProvider theme={antdThemeConfig}>
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin spinning={spinning} delay={300} tip={t('loading')} size="large">
              <Row gutter={[16, 16]} style={{ margin: 0 }}>

                {/* Header */}
                <Col span={24}>
                  <Card hoverable>
                    <Row justify="space-between" align="middle" gutter={[8, 8]}>
                      <Col>
                        <h2 style={{ margin: 0 }}>{t('pages.core.title')}</h2>
                        <span style={{ opacity: 0.65 }}>{t('pages.core.subtitle')}</span>
                      </Col>
                      <Col>
                        <Space>
                          <Button type="primary" onClick={() => void restartAll()}>
                            <ReloadOutlined aria-hidden />Restart All Cores
                          </Button>
                          <Button onClick={() => void loadStatus(true)}>
                            <ReloadOutlined aria-hidden />{t('pages.core.refresh')}
                          </Button>
                        </Space>
                      </Col>
                    </Row>
                  </Card>
                </Col>

                {/* Per-core cards */}
                <Col span={24}>
                  <Row gutter={[16, 16]}>
                    {cores.map((core) => (
                      <Col key={core.name} xs={24} sm={12} xl={8}>
                        <Card
                          className="core-card"
                          data-core={core.name}
                          hoverable
                          title={
                            <>
                              <LockOutlined aria-hidden />
                              <span style={{ marginLeft: 8 }}>{coreTitle(core.name)}</span>
                            </>
                          }
                          extra={
                            <span className={`core-state core-state-${core.state}`}>
                              <span className="core-state-dot" />{stateText(core.state)}
                            </span>
                          }
                        >
                          <div className="core-kv-list">
                            <div className="core-kv">
                              <span className="core-kv-label">{t('pages.core.version')}</span>
                              <span className="core-kv-value">
                                {core.version || '—'}
                                {core.name === 'xray' && (
                                  <Tooltip title={t('pages.core.xrayCoreLocked')}>
                                    <Tag color="blue" style={{ marginInlineStart: 6 }}>
                                      <LockOutlined aria-hidden /> {t('pages.core.coreLockedTag')}
                                    </Tag>
                                  </Tooltip>
                                )}
                              </span>
                            </div>
                            <div className="core-kv">
                              <span className="core-kv-label">{t('pages.core.backend')}</span>
                              <span className="core-kv-value">{coreBackend(core.name)}</span>
                            </div>
                            {core.name === 'mtproto' && (
                              <div className="core-kv">
                                <span className="core-kv-label">{t('pages.core.inbounds')}</span>
                                <span className="core-kv-value">{core.inbounds}</span>
                              </div>
                            )}
                          </div>

                          {core.detail && (
                            <Alert type="warning" title={core.detail} banner style={{ marginTop: 10 }} />
                          )}

                          <div className="core-actions">
                            <Space wrap>
                              <Button size="small" type="primary" onClick={() => void restartCore(core.name)}>
                                <ReloadOutlined aria-hidden />{t('pages.core.restart')}
                              </Button>
                              <Button size="small" danger onClick={() => void stopCore(core.name)}>
                                <PauseCircleOutlined aria-hidden />{t('pages.core.stop')}
                              </Button>
                              <Button size="small" onClick={() => void showLogs(core.name)}>
                                <FileTextOutlined aria-hidden />{t('pages.core.logs')}
                              </Button>
                              {core.name === 'xray' && (
                                <Button size="small" onClick={() => navigate('/xray')}>
                                  <EditOutlined aria-hidden />{t('pages.core.editConfig')}
                                </Button>
                              )}
                            </Space>
                          </div>
                        </Card>
                      </Col>
                    ))}
                  </Row>
                </Col>

                {/* Optional components */}
                <Col span={24}>
                  <Card
                    hoverable
                    title={
                      <>
                        <AppstoreOutlined aria-hidden />
                        <span style={{ marginLeft: 8 }}>{t('pages.core.components.title')}</span>
                      </>
                    }
                  >
                    <p className="system-desc">{t('pages.core.components.desc')}</p>
                    <Collapse
                      items={components.map((comp) => ({
                        key: comp.name,
                        className: `comp-accent comp-${comp.name.replace(/-/g, '')}`,
                        label: (
                          <span>
                            <span style={{ fontWeight: 600 }}>{componentTitle(comp.name)}</span>
                            <Tag color={comp.installed ? 'green' : 'default'} style={{ marginInlineStart: 8 }}>
                              {comp.installed ? t('pages.core.components.installed') : t('pages.core.components.notInstalled')}
                            </Tag>
                            <span style={{ opacity: 0.6 }}>{formatSize(comp.sizeBytes)}</span>
                          </span>
                        ),
                        children: (
                          <>
                            <p className="component-desc">{componentDesc(comp.name)}</p>
                            <div className="core-kv-list">
                              <div className="core-kv">
                                <span className="core-kv-label">{t('pages.core.components.version')}</span>
                                <span className="core-kv-value">{comp.version || '—'}</span>
                              </div>
                              <div className="core-kv">
                                <span className="core-kv-label">
                                  {comp.installed ? t('pages.core.components.size') : t('pages.core.components.downloadSize')}
                                </span>
                                <span className="core-kv-value">{formatSize(comp.sizeBytes)}</span>
                              </div>
                            </div>
                            {comp.inbounds > 0 && (
                              <div className="component-deps">
                                <InfoCircleOutlined aria-hidden />{dependentsText(comp)}
                              </div>
                            )}
                            <div className="core-actions">
                              <Space>
                                <Button
                                  size="small"
                                  type="primary"
                                  disabled={comp.installed || componentBusy}
                                  onClick={() => void installComponent(comp.name)}
                                >
                                  <DownloadOutlined aria-hidden />{t('pages.core.components.install')}
                                </Button>
                                {comp.installed ? (
                                  <Popconfirm
                                    title={t('pages.core.components.removeConfirm')}
                                    onConfirm={() => void removeComponent(comp.name)}
                                    okText={t('pages.core.components.remove')}
                                    cancelText={t('cancel')}
                                  >
                                    <Button size="small" danger disabled={componentBusy}>
                                      <DeleteOutlined aria-hidden />{t('pages.core.components.remove')}
                                    </Button>
                                  </Popconfirm>
                                ) : (
                                  <Button size="small" danger disabled>
                                    <DeleteOutlined aria-hidden />{t('pages.core.components.remove')}
                                  </Button>
                                )}
                              </Space>
                            </div>
                          </>
                        ),
                      }))}
                    />
                  </Card>
                </Col>

                {/* Xray core switch (§4): the pinned two-core switch keeps
                    its own card here so it keeps working exactly as it did
                    as a Settings tab. */}
                <Col span={24}>
                  <Card hoverable title={t('pages.settings.coreSettings.core', { defaultValue: 'Xray core' })}>
                    {coreSwitch && (
                      <Space direction="vertical">
                        <span>
                          {t('pages.settings.coreSettings.activeCore', { defaultValue: 'Active core choice' })}:{' '}
                          <Tag>{coreSwitch.choice}</Tag>
                          {coreSwitch.runningVersion && (
                            <> ({t('pages.settings.coreSettings.running', { defaultValue: 'running' })}: {coreSwitch.runningVersion})</>
                          )}
                        </span>
                        {coreSwitch.masquePaused && (
                          <Alert
                            type="warning"
                            showIcon
                            title={t('pages.settings.coreSettings.masquePaused', {
                              defaultValue: 'MASQUE inbounds are paused on the legacy core (it has no MASQUE transport). They resume automatically on the current core.',
                            })}
                          />
                        )}
                        <Space>
                          <Button
                            disabled={coreSwitch.choice === coreSwitch.currentVersion}
                            onClick={() => void switchCore(coreSwitch.currentVersion)}
                          >
                            {t('pages.settings.coreSettings.useCurrent', { defaultValue: 'Use current core' })} ({coreSwitch.currentVersion})
                          </Button>
                          <Button
                            disabled={coreSwitch.choice === coreSwitch.legacyVersion || !coreSwitch.legacyInstalled}
                            onClick={() => void switchCore(coreSwitch.legacyVersion)}
                          >
                            {t('pages.settings.coreSettings.useLegacy', { defaultValue: 'Use legacy core' })} ({coreSwitch.legacyVersion})
                          </Button>
                          {!coreSwitch.legacyInstalled && (
                            <span style={{ opacity: 0.65 }}>
                              {t('pages.settings.coreSettings.legacyNeedsComponent', {
                                defaultValue: 'Install the xray-legacy component above to enable the legacy core.',
                              })}
                            </span>
                          )}
                        </Space>
                      </Space>
                    )}
                  </Card>
                </Col>

                {/* System status card */}
                <Col span={24}>
                  <Card
                    hoverable
                    title={
                      <>
                        <HddOutlined aria-hidden />
                        <span style={{ marginLeft: 8 }}>{t('pages.core.system')}</span>
                      </>
                    }
                  >
                    <p className="system-desc">{t('pages.core.systemDesc')}</p>

                    <Row gutter={[12, 12]}>
                      <Col xs={24} md={8}>
                        {sysTile(system.ipForward, t('pages.core.ipForward'), system.ipForward ? t('pages.core.enabled') : t('pages.core.disabled'))}
                      </Col>
                      <Col xs={24} md={8}>
                        {sysTile(system.nftables, t('pages.core.nftables'), system.nftables ? t('pages.core.present') : t('pages.core.absent'))}
                      </Col>
                      <Col xs={24} md={8}>
                        {sysTile(system.iproute, t('pages.core.iproute'), system.iproute ? t('pages.core.present') : t('pages.core.absent'))}
                      </Col>
                    </Row>

                    <div className="sys-section-title">{t('pages.core.kernelModules')}</div>
                    <div className="module-grid">
                      {system.modules.map((m) => (
                        <span key={m.name} className={`module-chip ${m.loaded ? 'module-ok' : 'module-bad'}`}>
                          {m.loaded ? <CheckOutlined aria-hidden /> : <CloseOutlined aria-hidden />}
                          {m.name}
                        </span>
                      ))}
                    </div>
                  </Card>
                </Col>

              </Row>
            </Spin>
          </Layout.Content>
        </Layout>

        {/* Component install/remove live log: a streaming terminal
            console. Closing mid-run is safe — the run is server-side. */}
        <Modal
          open={provisionVisible}
          title={null}
          footer={null}
          width="min(680px, 95vw)"
          maskClosable={!provisionRunning}
          wrapClassName="setup-modal"
          onCancel={() => setProvisionVisible(false)}
        >
          <div className="setup-modal-head">
            <div className={`setup-modal-head-icon ${headStateClass()}`}>{headStateIcon()}</div>
            <div className="setup-modal-head-title">{provisionTitle()}</div>
          </div>

          <div className="term term--setup">
            <div className="term-bar">
              <CodeOutlined className="term-bar-icon" aria-hidden />
              <span className="term-bar-title">pw-panel · {t('pages.core.components.consoleTitle')}</span>
              {provisionResult.length > 0 && (
                <span className="term-count">{okCount()}/{provisionResult.length}</span>
              )}
            </div>
            <div className="term-progress">
              <div
                className={`term-progress-bar${!provisionRunning && provisionDone ? ' done' : ''}`}
                style={{ width: `${provProgress()}%` }}
              />
            </div>
            <div className="term-body" ref={termRef}>
              {provisionResult.map((item, i) => (
                <div key={i} className="term-step">
                  <div
                    className={`term-line ${lineClass(item)}${item.log ? ' term-clickable' : ''}`}
                    onClick={() => item.log && toggleStep(i)}
                    title={item.log ? (expanded[i] ? t('pages.core.hideLog') : t('pages.core.showLog')) : ''}
                  >
                    <span className="term-glyph">{glyph(item)}</span>
                    <span className="term-name">{item.name}</span>
                    {item.msg && <span className="term-msg">{item.msg}</span>}
                    {item.log && <span className="term-toggle">{expanded[i] ? '▲' : '▼'}</span>}
                    <span className="term-ts">{item.ts}</span>
                  </div>
                  {item.log && expanded[i] && <pre className="term-steplog">{item.log}</pre>}
                </div>
              ))}

              {provisionRunning && (
                <div className="term-status">
                  <span className="term-pct">{provProgress()}%</span>
                  {currentStep() && <span className="term-cur">⟳ {currentStep()}</span>}
                </div>
              )}

              {!provisionRunning && provisionDone && (
                <div className="term-status term-status-done">
                  <span className="term-summary">{provSummary()}</span>
                  {elapsedText() && <span className="term-elapsed">· {elapsedText()}</span>}
                </div>
              )}
            </div>
          </div>

          {!provisionRunning && (
            <div className="setup-modal-foot">
              <Button type="primary" onClick={() => setProvisionVisible(false)}>{t('close')}</Button>
            </div>
          )}
        </Modal>

        {/* Core logs */}
        <Modal
          open={logsVisible}
          title={`${logsTitle} — ${t('pages.core.logs')}`}
          footer={null}
          width="80%"
          wrapClassName="core-logs-modal"
          onCancel={() => { setLogsVisible(false); setLogsLive(false); }}
        >
          <div style={{ textAlign: 'right', marginBottom: 8 }}>
            <Space>
              <Button size="small" disabled={!logsContent} onClick={downloadLogs}>
                <DownloadOutlined aria-hidden />Download
              </Button>
              <Button size="small" loading={logsLoading} onClick={() => void loadLogs(logsCore)}>
                <ReloadOutlined aria-hidden />{t('pages.core.refresh')}
              </Button>
              <Button
                size="small"
                type={logsLive ? 'primary' : 'default'}
                className={logsLive ? 'log-live-on' : ''}
                onClick={() => setLogsLive(!logsLive)}
              >
                {logsLive && <span className="log-live-dot" />}
                {t('pages.core.liveLog')}
              </Button>
            </Space>
          </div>
          <div
            id="core-log-pane"
            className="core-logs log-container"
            dangerouslySetInnerHTML={{ __html: logsHtml }}
          />
        </Modal>
      </Layout>
    </ConfigProvider>
  );
}
