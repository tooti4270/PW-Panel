import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Col,
  Collapse,
  ConfigProvider,
  Layout,
  Modal,
  Popconfirm,
  Radio,
  Row,
  Select,
  Space,
  Spin,
  Tag,
  Tooltip,
  message,
} from 'antd';
import {
  AppstoreOutlined,
  BorderOutlined,
  CheckCircleFilled,
  CheckOutlined,
  CheckSquareOutlined,
  CloseCircleFilled,
  CloseOutlined,
  CodeOutlined,
  DeleteOutlined,
  DeploymentUnitOutlined,
  DownloadOutlined,
  EditOutlined,
  ExclamationCircleOutlined,
  FileTextOutlined,
  HddOutlined,
  InfoCircleOutlined,
  InboxOutlined,
  LoadingOutlined,
  LockOutlined,
  PauseCircleOutlined,
  PlusOutlined,
  PoweroffOutlined,
  ReloadOutlined,
  SaveOutlined,
  SwapOutlined,
  ThunderboltFilled,
  ThunderboltOutlined,
  UndoOutlined,
  WarningFilled,
} from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import './CoreSettingsPage.css';

// ---------------------------------------------------------------------------
// Types — the fork's /panel/core payloads, field for field.
// ---------------------------------------------------------------------------

interface ApiMsg<T = unknown> {
  success?: boolean;
  msg?: string;
  obj?: T;
}

interface CoreStatus {
  name: string;
  state: string; // running | stopped | idle | not_installed | error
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
  provisioned: boolean;
  missingProtocols: string[];
  rebootRequired: boolean;
  rebootModules: string[];
  rebootPkg: string;
}

interface CoreConflict {
  kind: string;
  what: string;
  detail: string;
}

interface CoreOption {
  name: string;
  title: string;
  backend: string;
  desc: string;
  installed: boolean;
  inbounds: number;
  shares?: string[];
  conflicts?: CoreConflict[];
  builtin: boolean;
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

interface RunState {
  running: boolean;
  done: boolean;
  steps: RunStep[];
  kept?: string[];
  cores?: string[];
  rebootRequired?: boolean;
  rebootModules?: string[];
  rebootPkg?: string;
  provisioned?: boolean;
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

interface CfgTarget {
  inbound: number;
  remark?: string;
  label: string;
  path: string;
  file: string;
  format: string;
  current: string;
  override?: string;
}

interface CfgHealth {
  ok: boolean;
  logs?: string;
  reverted?: boolean;
}

type RunKind = 'setup' | 'uninstall' | 'component';
type PickerMode = 'setup' | 'add' | 'uninstall';

// ---------------------------------------------------------------------------
// Static per-core text — the fork page's own JS maps, verbatim.
// ---------------------------------------------------------------------------

const CORE_TITLES: Record<string, string> = {
  xray: 'Xray',
  l2tp: 'L2TP',
  ipsec: 'IPsec',
  pptp: 'PPTP',
  openvpn: 'OpenVPN',
  openconnect: 'OpenConnect (cisco)',
  sstp: 'SSTP',
  ikev2: 'IKEv2',
  wgc: 'WireGuard (C)',
  awg: 'AmneziaWG',
  gre: 'GRE',
  mtproto: 'MTProto Proxy',
  ssh: 'SSH',
  radius: 'RADIUS',
};

const CORE_BACKENDS: Record<string, string> = {
  xray: 'Xray-core',
  l2tp: 'xl2tpd',
  ipsec: 'strongSwan (charon)',
  pptp: 'pptpd',
  openvpn: 'OpenVPN',
  openconnect: 'ocserv',
  sstp: 'accel-ppp',
  ikev2: 'strongSwan (charon)',
  wgc: 'WireGuard (kernel)',
  awg: 'AmneziaWG (kernel)',
  gre: 'GRE (kernel)',
  mtproto: 'telemt',
  ssh: 'Built-in (pw-panel)',
  radius: 'Built-in (pw-panel)',
};

// Cores that never have a config file: programmed through kernel
// netlink, or running inside the panel binary (the fork's list).
const NO_CONFIG_CORES = ['wgc', 'awg', 'ssh', 'radius'];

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
// The page — a faithful React port of the fork's core.html: same blocks,
// same order, same composition. Colours come from the v3 antd theme.
// ---------------------------------------------------------------------------

export default function CoreSettingsPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { isDark, isUltra, antdThemeConfig } = useTheme();

  const [spinning, setSpinning] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [cores, setCores] = useState<CoreStatus[]>([]);
  const [system, setSystem] = useState<SystemStatus>({ ipForward: false, nftables: false, iproute: false, modules: [], modulesOk: true });
  const [provisioned, setProvisioned] = useState(false);
  const [missingProtocols, setMissingProtocols] = useState<string[]>([]);
  const [rebootRequired, setRebootRequired] = useState(false);
  const [rebootModules, setRebootModules] = useState<string[]>([]);
  const [rebootPkg, setRebootPkg] = useState('');

  const [components, setComponents] = useState<ComponentOption[]>([]);
  const [coreSwitch, setCoreSwitch] = useState<CoreSwitchStatus | null>(null);

  // Shared run console.
  const [provisionVisible, setProvisionVisible] = useState(false);
  const [runKind, setRunKind] = useState<RunKind>('setup');
  const [provisionResult, setProvisionResult] = useState<StampedStep[]>([]);
  const [provisionRunning, setProvisionRunning] = useState(false);
  const [provisionDone, setProvisionDone] = useState(false);
  const [keptShared, setKeptShared] = useState<string[]>([]);
  const [expanded, setExpanded] = useState<Record<number, boolean>>({});
  const [componentAction, setComponentAction] = useState<'install' | 'remove'>('install');
  // The fork also tracks WHICH component the console is showing
  // (componentName); the console title reads only the action, so the
  // name is kept in a ref rather than state.
  const provStamps = useRef<string[]>([]);
  const provTimer = useRef<number | null>(null);
  const provStartMs = useRef(0);
  const provEndMs = useRef(0);
  const [nowMs, setNowMs] = useState(0);
  const termRef = useRef<HTMLDivElement | null>(null);

  // Core picker.
  const [catalog, setCatalog] = useState<CoreOption[]>([]);
  const [pickerVisible, setPickerVisible] = useState(false);
  const [pickerMode, setPickerMode] = useState<PickerMode>('setup');
  const [picked, setPicked] = useState<Record<string, boolean>>({});

  // Inbound disposition.
  const [inboundChoice, setInboundChoice] = useState<{
    visible: boolean; answered: boolean; cores: string[]; count: number; mode: string;
  }>({ visible: false, answered: false, cores: [], count: 0, mode: 'delete' });
  const [uninstallRunning, setUninstallRunning] = useState(false);
  const [componentRunning, setComponentRunning] = useState(false);

  // Rebooting overlay.
  const [rebooting, setRebooting] = useState(false);
  const reconnectTimer = useRef<number | null>(null);

  // Logs modal.
  const [logsVisible, setLogsVisible] = useState(false);
  const [logsLoading, setLogsLoading] = useState(false);
  const [logsCore, setLogsCore] = useState('');
  const [logsTitle, setLogsTitle] = useState('');
  const [logsContent, setLogsContent] = useState('');
  const [logsLive, setLogsLiveState] = useState(false);
  const logsLiveRef = useRef(false);

  // Config editor modal.
  const [cfgVisible, setCfgVisible] = useState(false);
  const [cfgLoading, setCfgLoading] = useState(false);
  const [cfgSaving, setCfgSaving] = useState(false);
  const [cfgCore, setCfgCore] = useState('');
  const [cfgTargets, setCfgTargets] = useState<CfgTarget[]>([]);
  const [cfgIndex, setCfgIndex] = useState(0);
  const [cfgText, setCfgText] = useState('');
  const [cfgHealth, setCfgHealth] = useState<CfgHealth | null>(null);

  const pageClass = useMemo(() => {
    const classes = ['core-settings-page', 'core-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const coreTitle = useCallback((name: string) => CORE_TITLES[name] || name, []);
  const coreBackend = useCallback((name: string) => CORE_BACKENDS[name] || '-', []);

  const applyReboot = useCallback((obj: { rebootRequired?: boolean; rebootModules?: string[]; rebootPkg?: string }) => {
    setRebootRequired(!!obj.rebootRequired);
    setRebootModules(obj.rebootModules || []);
    setRebootPkg(obj.rebootPkg || '');
  }, []);

  const loadStatus = useCallback(async (showSpin: boolean) => {
    if (showSpin) setSpinning(true);
    const msg = (await HttpUtil.get('/panel/api/server/corepage/status', undefined, { silent: true })) as ApiMsg<CorePageStatus>;
    if (msg?.success && msg.obj) {
      setCores(msg.obj.cores || []);
      setSystem(msg.obj.system || { ipForward: false, nftables: false, iproute: false, modules: [], modulesOk: true });
      setProvisioned(!!msg.obj.provisioned);
      setMissingProtocols(msg.obj.missingProtocols || []);
      applyReboot(msg.obj);
    }
    setLoaded(true);
    setSpinning(false);
  }, [applyReboot]);

  const loadCatalog = useCallback(async () => {
    const msg = (await HttpUtil.get('/panel/api/server/corepage/catalog', undefined, { silent: true })) as ApiMsg<{ cores: CoreOption[] }>;
    if (msg?.success && msg.obj) setCatalog(msg.obj.cores || []);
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
    void loadCatalog();
    void loadComponents();
    const poll = window.setInterval(() => void loadStatus(false), 5000);
    return () => {
      window.clearInterval(poll);
      if (provTimer.current) window.clearTimeout(provTimer.current);
      if (reconnectTimer.current) window.clearTimeout(reconnectTimer.current);
    };
  }, [loadStatus, loadCatalog, loadComponents]);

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
      case 'not_installed': return t('pages.core.stateNotInstalled');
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

  // --- advanced config editor -------------------------------------------------
  // Which cores could ever have a file to edit. wg-c, AmneziaWG, SSH and
  // RADIUS never do: the first two are programmed through kernel netlink
  // and the last two run inside the panel binary.
  const coreHasConfig = useCallback((name: string) => !NO_CONFIG_CORES.includes(name), []);

  const cfgTarget: CfgTarget = cfgTargets[cfgIndex] || ({} as CfgTarget);
  const cfgHasOverride = !!(cfgTarget && cfgTarget.override);
  const cfgEmpty = !cfgLoading && !cfgTargets.length;
  const cfgTitle = `${coreTitle(cfgCore)} - ${t('pages.core.configTitle')}`;

  const applyCfgTarget = useCallback((targets: CfgTarget[], index: number) => {
    const tg = targets[index];
    setCfgText((tg && tg.current) || '');
  }, []);

  const loadCfgTargets = useCallback(async (core: string) => {
    setCfgLoading(true);
    const msg = (await HttpUtil.get(`/panel/api/server/corepage/config/${core}`, undefined, { silent: true })) as ApiMsg<{ targets: CfgTarget[] }>;
    setCfgLoading(false);
    const targets = (msg?.success && msg.obj && msg.obj.targets) || [];
    setCfgTargets(targets);
    const idx = cfgIndex >= targets.length ? 0 : cfgIndex;
    setCfgIndex(idx);
    applyCfgTarget(targets, idx);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [applyCfgTarget]);

  async function openConfig(core: string) {
    setCfgCore(core);
    setCfgTargets([]);
    setCfgIndex(0);
    setCfgText('');
    setCfgHealth(null);
    setCfgVisible(true);
    await loadCfgTargets(core);
  }

  function selectCfgTarget(index: number) {
    setCfgIndex(index);
    applyCfgTarget(cfgTargets, index);
  }

  function cfgOptionLabel(tg: CfgTarget): string {
    const owner = tg.remark || (tg.inbound ? `#${tg.inbound}` : '');
    return owner ? `${owner} / ${tg.label}` : tg.label;
  }

  async function saveConfig() {
    const tg = cfgTargets[cfgIndex];
    if (!tg || !tg.file) return;
    setCfgSaving(true);
    setCfgHealth(null);
    // Always `replace`: the editor holds the WHOLE file. The file is
    // addressed by inbound + name, never by path.
    const msg = (await HttpUtil.post(`/panel/api/server/corepage/config/${cfgCore}`, {
      inboundId: tg.inbound || 0,
      file: tg.file,
      mode: 'replace',
      text: cfgText,
    })) as ApiMsg<{ health?: CfgHealth; targets?: CfgTarget[] }>;
    setCfgSaving(false);
    if (msg?.success && msg.obj) {
      setCfgHealth(msg.obj.health || null);
      if (msg.obj.targets) setCfgTargets(msg.obj.targets);
      if (!msg.obj.health || !msg.obj.health.reverted) applyCfgTarget(msg.obj.targets || cfgTargets, cfgIndex);
    }
    await loadStatus(false);
  }

  // Clearing the text IS the reset: an empty override is stored as no
  // override at all.
  async function resetConfig() {
    if (!cfgHasOverride) {
      setCfgHealth(null);
      applyCfgTarget(cfgTargets, cfgIndex);
      return;
    }
    setCfgText('');
    await saveConfig();
  }

  // --- shared run console ------------------------------------------------------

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

  const resetConsole = useCallback((kind: RunKind) => {
    setRunKind(kind);
    setProvisionResult([]);
    provStamps.current = [];
    setExpanded({});
    setProvisionDone(false);
    setKeptShared([]);
    setRebootRequired(false);
    setRebootModules([]);
    setRebootPkg('');
    setProvisionRunning(true);
    setProvisionVisible(true);
    provStartMs.current = Date.now();
    provEndMs.current = 0;
    setNowMs(provStartMs.current);
  }, []);

  const pollRun = useCallback((kind: RunKind) => {
    if (provTimer.current) window.clearTimeout(provTimer.current);
    provTimer.current = window.setTimeout(async () => {
      const url =
        kind === 'setup'
          ? '/panel/api/server/corepage/provision-status'
          : kind === 'uninstall'
            ? '/panel/api/server/corepage/uninstall-status'
            : '/panel/api/server/components/runState';
      const msg = (await HttpUtil.get(url, undefined, { silent: true })) as ApiMsg<RunState & ComponentRunState>;
      if (msg?.success && msg.obj) {
        applySteps(msg.obj.steps || []);
        setProvisionRunning(!!msg.obj.running);
        setProvisionDone(!!msg.obj.done);
        if (kind !== 'component') {
          applyReboot(msg.obj);
          if (msg.obj.kept) setKeptShared(msg.obj.kept);
        }
        tick();
        if (!msg.obj.running) {
          provEndMs.current = Date.now();
          if (kind === 'component') {
            setComponentRunning(false);
            const failed = (msg.obj.steps || []).some((s) => !s.ok);
            if (failed) message.error(t('pages.core.components.toasts.runFailed'));
            else if (componentAction === 'remove') message.success(t('pages.core.components.toasts.removeDone'));
            else message.success(t('pages.core.components.toasts.installDone'));
            await loadComponents();
          } else if (kind === 'uninstall') {
            setUninstallRunning(false);
          } else {
            setProvisioned(!!msg.obj.provisioned);
          }
          await loadStatus(false);
          await loadCatalog();
          window.setTimeout(scrollTerm, 30);
          return; // run finished, stop polling
        }
      }
      pollRun(kind);
    }, 600);
  }, [applySteps, applyReboot, tick, componentAction, loadComponents, loadStatus, loadCatalog, scrollTerm, t]);

  // --- provisioning --------------------------------------------------------------

  async function startProvision(coresToRun: string[]) {
    if (provisionRunning) return;
    resetConsole('setup');
    const msg = (await HttpUtil.post('/panel/api/server/corepage/provision', {
      cores: (coresToRun || []).join(','),
    }, { silent: true })) as ApiMsg<RunState>;
    if (msg?.success && msg.obj) {
      applySteps(msg.obj.steps || []);
      applyReboot(msg.obj);
    }
    pollRun('setup');
  }

  // --- uninstall -------------------------------------------------------------------

  async function startUninstall(coresToRemove: string[]) {
    if (provisionRunning || uninstallRunning) return;
    // Removing a core takes away the daemon its inbounds run on, so
    // that cannot be decided silently. Ask first.
    const affected = (coresToRemove || []).reduce((n, name) => {
      const c = pickerCores.find((x) => x.name === name);
      return n + ((c && c.inbounds) || 0);
    }, 0);
    if (affected > 0 && !inboundChoice.answered) {
      setInboundChoice({ visible: true, answered: false, cores: coresToRemove || [], count: affected, mode: 'delete' });
      return;
    }
    const inbounds = inboundChoice.answered ? inboundChoice.mode : '';
    setInboundChoice((prev) => ({ ...prev, answered: false }));
    resetConsole('uninstall');
    setUninstallRunning(true);
    const msg = (await HttpUtil.post('/panel/api/server/corepage/uninstall', {
      cores: (coresToRemove || []).join(','),
      inbounds,
    }, { silent: true })) as ApiMsg<RunState>;
    if (!msg || !msg.success) {
      // A synchronous refusal: HttpUtil has shown the server's message;
      // close the console again rather than leave it open on a run
      // that never began. (silent:true above suppresses that toast, so
      // show it here.)
      if (msg?.msg) message.error(msg.msg);
      setProvisionRunning(false);
      setUninstallRunning(false);
      setProvisionVisible(false);
      return;
    }
    applySteps((msg.obj && msg.obj.steps) || []);
    pollRun('uninstall');
  }

  function confirmInboundChoice() {
    // The fork re-enters startUninstall with the answer recorded; here
    // the captured cores + mode go straight to the answered path.
    const { cores: cs, mode } = inboundChoice;
    setInboundChoice((prev) => ({ ...prev, visible: false, answered: false }));
    void startUninstallWithAnswer(cs, mode);
  }

  async function startUninstallWithAnswer(coresToRemove: string[], mode: string) {
    if (provisionRunning || uninstallRunning) return;
    resetConsole('uninstall');
    setUninstallRunning(true);
    const msg = (await HttpUtil.post('/panel/api/server/corepage/uninstall', {
      cores: (coresToRemove || []).join(','),
      inbounds: mode,
    }, { silent: true })) as ApiMsg<RunState>;
    if (!msg || !msg.success) {
      if (msg?.msg) message.error(msg.msg);
      setProvisionRunning(false);
      setUninstallRunning(false);
      setProvisionVisible(false);
      return;
    }
    applySteps((msg.obj && msg.obj.steps) || []);
    pollRun('uninstall');
  }

  // --- core picker -------------------------------------------------------------------

  // Rows the picker shows. Built-in cores are always excluded, and the
  // uninstall mode lists only what is actually installed.
  const pickerCores = useMemo(() => {
    const rows = catalog.filter((c) => !c.builtin);
    return pickerMode === 'uninstall' ? rows.filter((c) => c.installed) : rows;
  }, [catalog, pickerMode]);

  const rowEnabled = useCallback((c: CoreOption) => {
    if (c.builtin) return false;
    if (pickerMode === 'uninstall') return c.installed;
    return !c.installed;
  }, [pickerMode]);

  const rowNote = useCallback((c: CoreOption) => {
    if (pickerMode === 'uninstall') {
      if (c.inbounds) return t('pages.core.hasInbounds').replace('%d', String(c.inbounds));
      if (c.shares && c.shares.length) return `${t('pages.core.sharesWith')} ${c.shares.map(coreTitle).join(', ')}`;
      return '';
    }
    if (c.installed) return t('pages.core.alreadyInstalled');
    if (c.shares && c.shares.length) return `${t('pages.core.sharesWith')} ${c.shares.map(coreTitle).join(', ')}`;
    return '';
  }, [pickerMode, coreTitle, t]);

  const pickerSelectableCount = useMemo(
    () => pickerCores.filter((c) => rowEnabled(c)).length,
    [pickerCores, rowEnabled],
  );
  const pickedCount = Object.keys(picked).length;

  // Selections always start empty: an install changes the host, so
  // nothing is opted into by default.
  async function openPicker(mode: PickerMode) {
    setPickerMode(mode);
    setPicked({});
    setPickerVisible(true);
    await loadCatalog();
  }

  function pickAll(on: boolean) {
    const next: Record<string, boolean> = {};
    for (const c of pickerCores) {
      if (on && rowEnabled(c)) next[c.name] = true;
    }
    setPicked(next);
  }

  function togglePick(name: string, on: boolean) {
    setPicked((prev) => {
      const next = { ...prev };
      if (on) next[name] = true;
      else delete next[name];
      return next;
    });
  }

  function pickerTitle() {
    return {
      setup: t('pages.core.pickerSetupTitle'),
      add: t('pages.core.pickerAddTitle'),
      uninstall: t('pages.core.pickerUninstallTitle'),
    }[pickerMode];
  }

  function pickerDesc() {
    return {
      setup: t('pages.core.pickerSetupDesc'),
      add: t('pages.core.pickerAddDesc'),
      uninstall: t('pages.core.pickerUninstallDesc'),
    }[pickerMode];
  }

  function pickerOkText() {
    return {
      setup: t('pages.core.pickerInstall'),
      add: t('pages.core.pickerInstall'),
      uninstall: t('pages.core.pickerUninstall'),
    }[pickerMode];
  }

  function confirmPicker() {
    const names = Object.keys(picked);
    if (!names.length) return;
    setPickerVisible(false);
    if (pickerMode === 'uninstall') void startUninstall(names);
    else void startProvision(names);
  }

  // Re-run repeats setup for exactly the cores already installed.
  function reRunSetup() {
    const installed = catalog.filter((c) => c.installed && !c.builtin).map((c) => c.name);
    void startProvision(installed);
  }

  // --- on-demand components -----------------------------------------------------------

  const componentBusy = componentRunning || provisionRunning || uninstallRunning;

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
    resetConsole('component');
    setComponentRunning(true);
    pollRun('component');
  }

  async function removeComponent(name: string) {
    if (componentBusy) return;
    setComponentAction('remove');
    const msg = (await HttpUtil.post(`/panel/api/server/components/remove/${name}`)) as ApiMsg<{ started: boolean }>;
    if (!msg || !msg.success) return;
    resetConsole('component');
    setComponentRunning(true);
    pollRun('component');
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
    if (rebootRequired && runKind === 'setup') return 'head-warn';
    if (provisionDone) return 'head-ok';
    return 'head-idle';
  }

  function headStateIcon() {
    if (provisionRunning) return <LoadingOutlined spin aria-hidden />;
    if (rebootRequired && runKind === 'setup') return <WarningFilled aria-hidden />;
    if (provisionDone) return <CheckOutlined aria-hidden />;
    return runKind === 'uninstall' ? <DeleteOutlined aria-hidden /> : <ThunderboltOutlined aria-hidden />;
  }

  function consoleLabel() {
    if (runKind === 'uninstall') return t('pages.core.uninstallConsoleTitle');
    if (runKind === 'component') return t('pages.core.components.consoleTitle');
    return t('pages.core.consoleTitle');
  }

  function provisionTitle() {
    if (runKind === 'component') {
      if (componentAction === 'remove') {
        if (provisionRunning) return t('pages.core.components.removeRunning');
        if (provisionDone) return t('pages.core.components.removeDone');
        return t('pages.core.components.remove');
      }
      if (provisionRunning) return t('pages.core.components.installRunning');
      if (provisionDone) return t('pages.core.components.installDone');
      return t('pages.core.components.install');
    }
    if (runKind === 'uninstall') {
      if (provisionRunning) return t('pages.core.uninstallRunning');
      if (provisionDone) return t('pages.core.uninstallDone');
      return t('pages.core.uninstallCore');
    }
    if (provisionRunning) return t('pages.core.setupRunning');
    if (rebootRequired) return t('pages.core.rebootTitle');
    if (provisionDone) return t('pages.core.setupDone');
    return t('pages.core.runSetup');
  }

  // --- reboot ---------------------------------------------------------------------------

  // rebootNow asks the host to reboot, then shows a blocking overlay
  // and waits for the panel to come back.
  async function rebootNow() {
    const msg = (await HttpUtil.post('/panel/api/server/corepage/reboot')) as ApiMsg;
    if (!msg || !msg.success) return;
    setRebooting(true);
    setProvisionVisible(false);
    if (provTimer.current) window.clearTimeout(provTimer.current);
    watchReconnect();
  }

  function watchReconnect() {
    const probe = () => {
      fetch('/panel/api/server/corepage/status', { method: 'GET', cache: 'no-store' })
        .then((r) => {
          if (r.ok || r.status === 401 || r.status === 302) window.location.reload();
          else reconnectTimer.current = window.setTimeout(probe, 5000);
        })
        .catch(() => {
          reconnectTimer.current = window.setTimeout(probe, 5000);
        });
    };
    // Wait long enough for the box to actually go down before probing.
    reconnectTimer.current = window.setTimeout(probe, 20000);
  }

  // --- render ---------------------------------------------------------------------

  const canRestart = (core: CoreStatus) => core.state !== 'not_installed';
  const canStop = (core: CoreStatus) => core.state !== 'not_installed';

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
                      {provisioned && (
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
                      )}
                    </Row>
                  </Card>
                </Col>

                {/* Reboot-required banner */}
                {loaded && rebootRequired && (
                  <Col span={24}>
                    <div className="reboot-banner">
                      <WarningFilled className="reboot-banner-icon" aria-hidden />
                      <div className="reboot-banner-body">
                        <div className="reboot-banner-title">{t('pages.core.rebootTitle')}</div>
                        <div className="reboot-banner-text">{t('pages.core.rebootWhat')}</div>
                      </div>
                      <div className="reboot-banner-actions">
                        <Button size="small" onClick={() => setProvisionVisible(true)}>
                          {t('pages.core.rebootDetails')}
                        </Button>
                        <Popconfirm
                          title={t('pages.core.rebootConfirm')}
                          placement="bottomRight"
                          onConfirm={() => void rebootNow()}
                          okText={t('pages.core.rebootNow')}
                          cancelText={t('cancel')}
                        >
                          <Button size="small" danger>
                            <PoweroffOutlined aria-hidden />{t('pages.core.rebootNow')}
                          </Button>
                        </Popconfirm>
                      </div>
                    </div>
                  </Col>
                )}

                {/* First run: backend not provisioned yet */}
                {loaded && !provisioned && (
                  <Col span={24}>
                    <Card hoverable className="setup-hero">
                      <div className="setup-hero-badge">
                        <ThunderboltFilled aria-hidden />
                      </div>
                      <div className="setup-hero-title">{t('pages.core.setupNeededTitle')}</div>
                      <div className="setup-hero-desc">{t('pages.core.setupNeededDesc')}</div>
                      <div className="setup-hero-steps">
                        <div className="setup-hero-step">
                          <DeploymentUnitOutlined aria-hidden />{t('pages.core.stepModules')}
                        </div>
                        <div className="setup-hero-step">
                          <SwapOutlined aria-hidden />{t('pages.core.stepForward')}
                        </div>
                        <div className="setup-hero-step">
                          <InboxOutlined aria-hidden />{t('pages.core.stepDaemons')}
                        </div>
                        <div className="setup-hero-step">
                          <LockOutlined aria-hidden />{t('pages.core.stepIpsec')}
                        </div>
                      </div>
                      <Button
                        className="setup-hero-btn"
                        type="primary"
                        size="large"
                        loading={provisionRunning}
                        onClick={() => void openPicker('setup')}
                      >
                        <ThunderboltOutlined aria-hidden />{t('pages.core.initSetup')}
                      </Button>
                    </Card>
                  </Col>
                )}

                {/* Cores available but not installed */}
                {provisioned && missingProtocols.length > 0 && (
                  <Col span={24}>
                    <Alert
                      type="info"
                      showIcon
                      style={{ marginBottom: 16 }}
                      title={t('pages.core.availableCoresTitle')}
                      description={
                        <>
                          <div style={{ marginBottom: 10 }}>
                            {t('pages.core.availableCoresDesc')}{' '}
                            <b>{missingProtocols.map(coreTitle).join(', ')}</b>
                          </div>
                          <Button type="primary" size="small" loading={provisionRunning} onClick={() => void openPicker('add')}>
                            <PlusOutlined aria-hidden />{t('pages.core.addCore')}
                          </Button>
                        </>
                      }
                    />
                  </Col>
                )}

                {/* Per-core cards */}
                {provisioned && (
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
                              {core.name !== 'xray' && core.name !== 'radius' && core.name !== 'ipsec' && (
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
                                <Button size="small" type="primary" disabled={!canRestart(core)} onClick={() => void restartCore(core.name)}>
                                  <ReloadOutlined aria-hidden />{t('pages.core.restart')}
                                </Button>
                                <Button size="small" danger disabled={!canStop(core)} onClick={() => void stopCore(core.name)}>
                                  <PauseCircleOutlined aria-hidden />{t('pages.core.stop')}
                                </Button>
                                <Button size="small" onClick={() => void showLogs(core.name)}>
                                  <FileTextOutlined aria-hidden />{t('pages.core.logs')}
                                </Button>
                                {core.name === 'xray' ? (
                                  <Button size="small" onClick={() => navigate('/xray')}>
                                    <EditOutlined aria-hidden />{t('pages.core.editConfig')}
                                  </Button>
                                ) : !coreHasConfig(core.name) ? (
                                  <Tooltip title={t('pages.core.configNoFile')}>
                                    <span style={{ display: 'inline-block', cursor: 'not-allowed' }}>
                                      <Button size="small" disabled style={{ pointerEvents: 'none' }}>
                                        <EditOutlined aria-hidden />{t('pages.core.editConfig')}
                                      </Button>
                                    </span>
                                  </Tooltip>
                                ) : (
                                  <Button size="small" onClick={() => void openConfig(core.name)}>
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
                )}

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

                {/* Xray core switch (§4): the fork page has no switch UI —
                    its xray-legacy panel points at the terminal menu. The
                    v3 two-core switch keeps its own card here so it keeps
                    working exactly as it did as a Settings tab. */}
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

                {/* System / provisioning card */}
                {provisioned && (
                  <Col span={24}>
                    <Card
                      hoverable
                      title={
                        <>
                          <HddOutlined aria-hidden />
                          <span style={{ marginLeft: 8 }}>{t('pages.core.system')}</span>
                        </>
                      }
                      extra={
                        <Space wrap>
                          <Button type="primary" loading={provisionRunning} onClick={reRunSetup}>
                            <ThunderboltOutlined aria-hidden />{t('pages.core.reRunSetup')}
                          </Button>
                          <Button loading={provisionRunning} onClick={() => void openPicker('add')}>
                            <PlusOutlined aria-hidden />{t('pages.core.addCore')}
                          </Button>
                          <Button danger ghost disabled={provisionRunning || uninstallRunning} onClick={() => void openPicker('uninstall')}>
                            <DeleteOutlined aria-hidden />{t('pages.core.uninstallCore')}
                          </Button>
                        </Space>
                      }
                    >
                      <p className="system-desc">{t('pages.core.provisionDesc')}</p>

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
                )}

              </Row>
            </Spin>
          </Layout.Content>
        </Layout>

        {/* Core picker: drives first-run setup, "add core" and
            "uninstall core". The three differ only in which rows are
            selectable and what the OK button does. */}
        <Modal
          open={pickerVisible}
          footer={null}
          title={pickerTitle()}
          width="min(660px, 95vw)"
          wrapClassName="core-picker-modal"
          onCancel={() => setPickerVisible(false)}
        >
          <p className="picker-desc">{pickerDesc()}</p>

          <div className="picker-toolbar">
            <Space>
              <Button size="small" disabled={!pickerSelectableCount} onClick={() => pickAll(true)}>
                <CheckSquareOutlined aria-hidden />{t('pages.core.checkAll')}
              </Button>
              <Button size="small" disabled={!pickedCount} onClick={() => pickAll(false)}>
                <BorderOutlined aria-hidden />{t('pages.core.uncheckAll')}
              </Button>
            </Space>
            <span className="picker-count">{pickedCount} / {pickerSelectableCount}</span>
          </div>

          <div className="picker-list">
            {!pickerCores.length && <div className="picker-empty">{t('pages.core.pickerEmpty')}</div>}
            {pickerCores.map((c) => {
              const enabled = rowEnabled(c);
              const note = rowNote(c);
              const isChecked = !!picked[c.name];
              return (
                <label
                  key={c.name}
                  className={`picker-row${!enabled ? ' is-disabled' : ''}${isChecked ? ' is-checked' : ''}`}
                >
                  <Checkbox
                    checked={isChecked}
                    disabled={!enabled}
                    onChange={(e) => togglePick(c.name, e.target.checked)}
                  />
                  <span className="picker-body">
                    <span className="picker-name">
                      {c.title}
                      {c.installed && (
                        <Tag color="green" className="picker-tag">{t('pages.core.installedTag')}</Tag>
                      )}
                    </span>
                    <span className="picker-sub">{c.desc}</span>
                    {note && (
                      <span className="picker-note">
                        <InfoCircleOutlined aria-hidden />{note}
                      </span>
                    )}
                    {(c.conflicts || []).map((cf) => (
                      <span key={cf.what} className="picker-conflict">
                        <ExclamationCircleOutlined aria-hidden />{cf.what}: {cf.detail}
                      </span>
                    ))}
                  </span>
                  <span className="picker-backend">{c.backend}</span>
                </label>
              );
            })}
          </div>

          <div className="picker-foot">
            <Button onClick={() => setPickerVisible(false)}>{t('cancel')}</Button>
            <Button
              type="primary"
              danger={pickerMode === 'uninstall'}
              disabled={!pickedCount}
              onClick={confirmPicker}
            >
              {pickerOkText()}
            </Button>
          </div>
        </Modal>

        {/* Inbound disposition. Removing a core takes the daemon its
            inbounds run on, so this is asked rather than assumed. */}
        <Modal
          open={inboundChoice.visible}
          title={t('pages.core.uninstallInboundsTitle')}
          width="min(520px, 95vw)"
          okText={t('pages.core.uninstallCore')}
          cancelText={t('cancel')}
          okButtonProps={{ danger: true }}
          closable
          maskClosable={false}
          wrapClassName="core-disposition-modal"
          onOk={confirmInboundChoice}
          onCancel={() => setInboundChoice((prev) => ({ ...prev, visible: false }))}
        >
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 16 }}
            title={<>{inboundChoice.count} {t('pages.core.uninstallInboundsBody')}</>}
          />
          <Radio.Group
            value={inboundChoice.mode}
            onChange={(e) => setInboundChoice((prev) => ({ ...prev, mode: e.target.value }))}
            style={{ display: 'flex', flexDirection: 'column', gap: 12 }}
          >
            <Radio value="delete" style={{ whiteSpace: 'normal', height: 'auto', lineHeight: 1.4 }}>
              <span style={{ fontWeight: 600, color: 'var(--error)' }}>{t('pages.core.uninstallInboundsDelete')}</span>
              <div className="bo-muted" style={{ marginLeft: 24 }}>{t('pages.core.uninstallInboundsDeleteDesc')}</div>
            </Radio>
            <Radio value="keep" style={{ whiteSpace: 'normal', height: 'auto', lineHeight: 1.4 }}>
              <span style={{ fontWeight: 600 }}>{t('pages.core.uninstallInboundsKeep')}</span>
              <div className="bo-muted" style={{ marginLeft: 24 }}>{t('pages.core.uninstallInboundsKeepDesc')}</div>
            </Radio>
          </Radio.Group>
        </Modal>

        {/* Provision live log: a streaming terminal console. Closing
            mid-run is safe — the run is server-side. */}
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
              <span className="term-bar-title">pw-panel · {consoleLabel()}</span>
              {provisionResult.length > 0 && (
                <span className="term-count">{okCount()}/{provisionResult.length}</span>
              )}
            </div>
            <div className="term-progress">
              <div
                className={`term-progress-bar${!provisionRunning && rebootRequired ? ' warn' : ''}${!provisionRunning && provisionDone && !rebootRequired ? ' done' : ''}`}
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

          {/* What an uninstall deliberately left behind. */}
          {runKind === 'uninstall' && !provisionRunning && keptShared.length > 0 && (
            <div className="kept-panel">
              <div className="kept-panel-head">
                <LockOutlined aria-hidden />
                <span>{t('pages.core.uninstallKept')}</span>
              </div>
              <ul className="kept-list">
                {keptShared.map((k, i) => <li key={i}>{k}</li>)}
              </ul>
            </div>
          )}

          {/* Reboot-required explainer. */}
          {rebootRequired && runKind === 'setup' && (
            <div className="reboot-panel">
              <div className="reboot-panel-head">
                <WarningFilled className="reboot-panel-icon" aria-hidden />
                <span className="reboot-panel-title">{t('pages.core.rebootTitle')}</span>
              </div>
              <div className="reboot-panel-what">{t('pages.core.rebootWhat')}</div>
              <div className="reboot-facts">
                {rebootPkg && (
                  <div className="reboot-fact">
                    <span className="reboot-fact-label">{t('pages.core.rebootPkgLabel')}</span>
                    <code className="reboot-fact-pkg">{rebootPkg}</code>
                  </div>
                )}
                {rebootModules.length > 0 && (
                  <div className="reboot-fact">
                    <span className="reboot-fact-label">{t('pages.core.rebootModulesLabel')}</span>
                    <span className="reboot-mods">
                      {rebootModules.map((m) => <code key={m} className="reboot-mod">{m}</code>)}
                    </span>
                  </div>
                )}
              </div>
              <div className="reboot-impact">
                <InfoCircleOutlined aria-hidden />
                <span>{t('pages.core.rebootImpact')}</span>
              </div>
              <div className="reboot-panel-actions">
                <Button onClick={() => setProvisionVisible(false)}>{t('pages.core.rebootLater')}</Button>
                <Popconfirm
                  title={t('pages.core.rebootConfirm')}
                  placement="topRight"
                  onConfirm={() => void rebootNow()}
                  okText={t('pages.core.rebootNow')}
                  cancelText={t('cancel')}
                >
                  <Button danger>
                    <PoweroffOutlined aria-hidden />{t('pages.core.rebootNow')}
                  </Button>
                </Popconfirm>
              </div>
            </div>
          )}

          {!provisionRunning && !(rebootRequired && runKind === 'setup') && (
            <div className="setup-modal-foot">
              <Button type="primary" onClick={() => setProvisionVisible(false)}>{t('close')}</Button>
            </div>
          )}
        </Modal>

        {/* Rebooting overlay */}
        <Modal
          open={rebooting}
          title={null}
          footer={null}
          closable={false}
          maskClosable={false}
          keyboard={false}
          width="min(420px, 95vw)"
          wrapClassName="core-rebooting-modal"
        >
          <div className="rebooting-box">
            <PoweroffOutlined className="rebooting-icon" aria-hidden />
            <div className="rebooting-title">{t('pages.core.rebooting')}</div>
            <div className="rebooting-desc">{t('pages.core.rebootingDesc')}</div>
            <Spin />
          </div>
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

        {/* Advanced config editor */}
        <Modal
          open={cfgVisible}
          footer={null}
          maskClosable={false}
          width={cfgEmpty ? 'min(420px, 95vw)' : '92%'}
          title={cfgTitle}
          wrapClassName="core-cfg-modal"
          onCancel={() => setCfgVisible(false)}
          afterClose={() => setCfgHealth(null)}
        >
          <Spin spinning={cfgLoading}>
            {!cfgEmpty && (
              <Alert
                type="error"
                showIcon
                title={t('pages.core.configDanger')}
                description={t('pages.core.configIntro')}
                style={{ marginBottom: 12 }}
              />
            )}

            {cfgEmpty ? (
              <>
                <div className="cfg-empty">{t('pages.core.configNoTargets')}</div>
                <div className="cfg-empty-foot">
                  <Button type="primary" onClick={() => setCfgVisible(false)}>{t('close')}</Button>
                </div>
              </>
            ) : cfgTargets.length > 0 ? (
              <div>
                <Row gutter={[16, 12]} className="cfg-toolbar">
                  <Col xs={24} md={12}>
                    <div className="cfg-field-label">{t('pages.core.configFile')}</div>
                    <Select
                      value={cfgIndex}
                      style={{ width: '100%' }}
                      onChange={(v) => selectCfgTarget(v)}
                      options={cfgTargets.map((tg, i) => ({ value: i, label: cfgOptionLabel(tg) }))}
                    />
                    <div className="cfg-path">
                      <span className="cfg-path-text">{cfgTarget.path}</span>
                      {cfgHasOverride && <Tag color="orange">{t('pages.core.configOverridden')}</Tag>}
                    </div>
                  </Col>
                </Row>

                {cfgHealth && !cfgHealth.ok && (
                  <div className="cfg-health">
                    <div className="cfg-health-head">
                      <CloseCircleFilled aria-hidden />
                      <span>{t('pages.core.configHealthBad')}</span>
                    </div>
                    {cfgHealth.logs && <pre className="cfg-health-log">{cfgHealth.logs}</pre>}
                  </div>
                )}

                {/* One pane holding the whole file as it stands. (The
                    fork used CodeMirror with properties/toml modes;
                    v3 exposes no editable core files, so this pane is
                    only ever reached with zero targets — the textarea
                    keeps the modal's shape without the editor stack.) */}
                <div className="cfg-editor">
                  <textarea
                    value={cfgText}
                    onChange={(e) => setCfgText(e.target.value)}
                    spellCheck={false}
                  />
                </div>

                <div className="cfg-foot">
                  <Button danger ghost disabled={cfgSaving} onClick={() => void resetConfig()}>
                    <UndoOutlined aria-hidden />{t('pages.core.configReset')}
                  </Button>
                  <span className="cfg-foot-gap" />
                  <Button disabled={cfgSaving} onClick={() => setCfgVisible(false)}>{t('close')}</Button>
                  <Popconfirm
                    title={t('pages.core.configSaveConfirm')}
                    placement="topRight"
                    onConfirm={() => void saveConfig()}
                    okText={t('confirm')}
                    cancelText={t('cancel')}
                  >
                    <Button type="primary" loading={cfgSaving}>
                      <SaveOutlined aria-hidden />{t('pages.core.configSave')}
                    </Button>
                  </Popconfirm>
                </div>
              </div>
            ) : null}
          </Spin>
        </Modal>
      </Layout>
    </ConfigProvider>
  );
}
