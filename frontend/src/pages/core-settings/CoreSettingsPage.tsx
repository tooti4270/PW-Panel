import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import {
  Alert,
  Button,
  Card,
  Col,
  ConfigProvider,
  Layout,
  Modal,
  Row,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
  message,
} from 'antd';
import {
  AppstoreOutlined,
  DownloadOutlined,
  EditOutlined,
  FileTextOutlined,
  PauseCircleOutlined,
  ReloadOutlined,
} from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import CoreSettingsTab from './CoreSettingsTab';
import './CoreSettingsPage.css';

interface ApiMsg<T = unknown> {
  success?: boolean;
  msg?: string;
  obj?: T;
}

interface CoreEngineInfo {
  name: string;
  title: string;
  backend: string;
  builtin: boolean;
  component?: string;
  state: string; // running | stopped | installed | notInstalled
  version: string;
  inbounds: number;
  nodeInbounds: number;
}

interface ProtocolEngineInfo {
  protocol: string;
  engine: string;
  altEngine?: string;
  altNote?: string;
  component?: string;
  available: boolean;
  inbounds: number;
  altInbounds: number;
  nodeInbounds: number;
}

interface CoreOverview {
  cores: CoreEngineInfo[];
  protocols: ProtocolEngineInfo[];
}

interface CoreStatus {
  choice: string;
  currentVersion: string;
  legacyVersion: string;
  legacyInstalled: boolean;
  runningVersion: string;
  masquePaused: boolean;
}

interface XrayLogEntry {
  DateTime?: string | number;
  FromAddress?: string;
  ToAddress?: string;
  Inbound?: string;
  Outbound?: string;
  Email?: string;
  Event?: number;
}

type LogSource = 'xray' | 'panel';

const ENGINE_TITLES: Record<string, string> = {
  xray: 'Xray',
  singbox: 'sing-box',
  mieru: 'mieru',
  trusttunnel: 'TrustTunnel',
};

function formatXrayEntry(l: XrayLogEntry): string {
  try {
    const dt = l.DateTime ? new Date(l.DateTime) : null;
    const dateStr = dt && !isNaN(dt.getTime()) ? dt.toISOString() : '';
    const emailPart = l.Email ? ` Email=${l.Email}` : '';
    return `${dateStr} FROM=${l.FromAddress || ''} TO=${l.ToAddress || ''} INBOUND=${l.Inbound || ''} OUTBOUND=${l.Outbound || ''}${emailPart}`.trim();
  } catch {
    return JSON.stringify(l);
  }
}

// Core Settings as its own section: the fork's core page carried onto
// v3's engine set. Header + per-engine cards (state, version, backend,
// inbound counts, restart/stop/logs/config actions), the protocol
// attribution table (which engine serves which protocol — computed by
// the backend from the same predicates the save validator uses), then
// the on-demand component registry and the two-core switch
// (CoreSettingsTab, unchanged from its Settings-tab days).
export default function CoreSettingsPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const [overview, setOverview] = useState<CoreOverview | null>(null);
  const [core, setCore] = useState<CoreStatus | null>(null);
  const [spinning, setSpinning] = useState(false);

  const [logsOpen, setLogsOpen] = useState(false);
  const [logsTitle, setLogsTitle] = useState('');
  const [logsSource, setLogsSource] = useState<LogSource>('xray');
  const [logLines, setLogLines] = useState<string[]>([]);
  const [logsLoading, setLogsLoading] = useState(false);
  const [logsLive, setLogsLive] = useState(false);
  const liveTimer = useRef<number | null>(null);

  const pageClass = useMemo(() => {
    const classes = ['core-settings-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const load = useCallback(async (spin = false) => {
    if (spin) setSpinning(true);
    try {
      const [ov, cs] = await Promise.all([
        HttpUtil.get('/panel/api/server/coreOverview') as Promise<ApiMsg<CoreOverview>>,
        HttpUtil.get('/panel/api/server/coreStatus') as Promise<ApiMsg<CoreStatus>>,
      ]);
      if (ov?.success && ov.obj) setOverview(ov.obj);
      if (cs?.success && cs.obj) setCore(cs.obj);
    } finally {
      if (spin) setSpinning(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function restartXray() {
    setSpinning(true);
    try {
      const msg = (await HttpUtil.post('/panel/api/server/restartXrayService')) as ApiMsg;
      if (!msg?.success) message.error(msg?.msg || t('somethingWentWrong'));
      else message.success(t('success'));
    } finally {
      // The core needs a moment to come back before its state is true.
      window.setTimeout(() => void load(true), 1200);
    }
  }

  function stopXray() {
    Modal.confirm({
      title: t('pages.coreSettings.stopConfirm', {
        defaultValue: 'Stop the Xray core? Every local Xray inbound goes down until it is started again.',
      }),
      okButtonProps: { danger: true },
      onOk: async () => {
        const msg = (await HttpUtil.post('/panel/api/server/stopXrayService')) as ApiMsg;
        if (!msg?.success) {
          message.error(msg?.msg || t('somethingWentWrong'));
          return;
        }
        message.success(t('success'));
        window.setTimeout(() => void load(), 600);
      },
    });
  }

  const loadLogs = useCallback(
    async (source: LogSource, quiet = false) => {
      if (!quiet) setLogsLoading(true);
      try {
        if (source === 'xray') {
          const msg = (await HttpUtil.post('/panel/api/server/xraylogs/300', {
            filter: '',
            showDirect: true,
            showBlocked: true,
            showProxy: true,
          })) as ApiMsg<XrayLogEntry[]>;
          if (msg?.success && Array.isArray(msg.obj)) {
            setLogLines([...msg.obj].reverse().map(formatXrayEntry));
          }
        } else {
          const msg = (await HttpUtil.post('/panel/api/server/logs/300', {
            level: 'info',
            syslog: false,
          })) as ApiMsg<string[]>;
          if (msg?.success && Array.isArray(msg.obj)) setLogLines(msg.obj);
        }
      } finally {
        if (!quiet) setLogsLoading(false);
      }
    },
    [],
  );

  function openLogs(title: string, source: LogSource) {
    setLogsTitle(title);
    setLogsSource(source);
    setLogLines([]);
    setLogsLive(false);
    setLogsOpen(true);
    void loadLogs(source);
  }

  useEffect(() => {
    if (!logsOpen || !logsLive) return;
    liveTimer.current = window.setInterval(() => void loadLogs(logsSource, true), 3000);
    return () => {
      if (liveTimer.current) window.clearInterval(liveTimer.current);
      liveTimer.current = null;
    };
  }, [logsOpen, logsLive, logsSource, loadLogs]);

  function downloadLogs() {
    const blob = new Blob([logLines.join('\n')], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${logsSource}-logs.txt`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(url);
  }

  function stateTag(state: string) {
    switch (state) {
      case 'running':
        return <Tag color="green">{t('pages.coreSettings.stateRunning', { defaultValue: 'Running' })}</Tag>;
      case 'stopped':
        return <Tag color="red">{t('pages.coreSettings.stateStopped', { defaultValue: 'Stopped' })}</Tag>;
      case 'installed':
        return <Tag color="blue">{t('pages.coreSettings.stateInstalled', { defaultValue: 'Installed' })}</Tag>;
      default:
        return <Tag>{t('pages.coreSettings.stateNotInstalled', { defaultValue: 'Not installed' })}</Tag>;
    }
  }

  function engineActions(c: CoreEngineInfo) {
    if (c.name === 'xray') {
      return (
        <Space wrap>
          <Button
            size="small"
            type="primary"
            icon={<ReloadOutlined aria-hidden />}
            disabled={c.state !== 'running'}
            onClick={() => void restartXray()}
          >
            {t('pages.coreSettings.restart', { defaultValue: 'Restart' })}
          </Button>
          <Button
            size="small"
            danger
            icon={<PauseCircleOutlined aria-hidden />}
            disabled={c.state !== 'running'}
            onClick={stopXray}
          >
            {t('pages.coreSettings.stop', { defaultValue: 'Stop' })}
          </Button>
          <Button size="small" icon={<FileTextOutlined aria-hidden />} onClick={() => openLogs(c.title, 'xray')}>
            {t('pages.coreSettings.logs', { defaultValue: 'Logs' })}
          </Button>
          <Button size="small" icon={<EditOutlined aria-hidden />} onClick={() => navigate('/xray')}>
            {t('pages.coreSettings.editConfig', { defaultValue: 'Edit config' })}
          </Button>
        </Space>
      );
    }
    return (
      <Space wrap>
        <Button size="small" icon={<FileTextOutlined aria-hidden />} onClick={() => openLogs(c.title, 'panel')}>
          {t('pages.coreSettings.logs', { defaultValue: 'Logs' })}
        </Button>
        {/* The fork showed the same disabled button for cores with no
            config file: the sidecar and daemon configs are generated by
            the panel, so there is no file to edit. */}
        <Tooltip
          title={t('pages.coreSettings.configGenerated', {
            defaultValue: 'This engine’s config is generated by the panel — there is no file to edit.',
          })}
        >
          <span style={{ display: 'inline-block', cursor: 'not-allowed' }}>
            <Button size="small" disabled icon={<EditOutlined aria-hidden />} style={{ pointerEvents: 'none' }}>
              {t('pages.coreSettings.editConfig', { defaultValue: 'Edit config' })}
            </Button>
          </span>
        </Tooltip>
      </Space>
    );
  }

  const protocolColumns = [
    {
      title: t('pages.coreSettings.protocols.protocol', { defaultValue: 'Protocol' }),
      dataIndex: 'protocol',
      key: 'protocol',
      render: (p: string) => <Tag>{p}</Tag>,
    },
    {
      title: t('pages.coreSettings.protocols.engine', { defaultValue: 'Engine' }),
      key: 'engine',
      render: (_: unknown, r: ProtocolEngineInfo) => (
        <Space direction="vertical" size={0}>
          <span>{ENGINE_TITLES[r.engine] || r.engine}</span>
          {r.altEngine && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {t('pages.coreSettings.protocols.orEngine', { defaultValue: 'or' })}{' '}
              {ENGINE_TITLES[r.altEngine] || r.altEngine} —{' '}
              {t(`pages.coreSettings.protocols.${r.altNote}`, { defaultValue: '' })}
            </Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: t('pages.coreSettings.protocols.status', { defaultValue: 'Status' }),
      key: 'status',
      render: (_: unknown, r: ProtocolEngineInfo) =>
        r.available ? (
          <Tag color="green">{t('pages.coreSettings.protocols.ready', { defaultValue: 'Ready' })}</Tag>
        ) : (
          <Tag color="orange">
            {t('pages.coreSettings.protocols.needsComponent', { defaultValue: 'Needs component' })}: {r.component}
          </Tag>
        ),
    },
    {
      title: t('pages.coreSettings.protocols.inbounds', { defaultValue: 'Inbounds' }),
      key: 'inbounds',
      render: (_: unknown, r: ProtocolEngineInfo) => (
        <span>
          {r.inbounds + r.altInbounds}
          {r.altInbounds > 0 && (
            <Typography.Text type="secondary">
              {' '}
              ({r.altInbounds} {t('pages.coreSettings.protocols.onAlt', { defaultValue: 'on' })}{' '}
              {ENGINE_TITLES[r.altEngine || ''] || r.altEngine})
            </Typography.Text>
          )}
        </span>
      ),
    },
    {
      title: t('pages.coreSettings.protocols.nodeInbounds', { defaultValue: 'On nodes' }),
      dataIndex: 'nodeInbounds',
      key: 'nodeInbounds',
    },
  ];

  return (
    <ConfigProvider theme={antdThemeConfig}>
      <Layout className={pageClass}>
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Row gutter={[16, 16]} style={{ margin: 0 }}>
              <Col span={24}>
                <Card hoverable>
                  <Row justify="space-between" align="middle" gutter={[8, 8]}>
                    <Col>
                      <Typography.Title level={4} style={{ margin: 0 }}>
                        <AppstoreOutlined aria-hidden />{' '}
                        {t('pages.coreSettings.title', { defaultValue: 'Core Settings' })}
                      </Typography.Title>
                      <Typography.Text type="secondary">
                        {t('pages.coreSettings.subtitle', {
                          defaultValue:
                            'The engines that serve your inbounds, the protocols each one runs, and the optional components they need.',
                        })}
                      </Typography.Text>
                    </Col>
                    <Col>
                      <Space>
                        <Button
                          type="primary"
                          icon={<ReloadOutlined aria-hidden />}
                          loading={spinning}
                          onClick={() => void restartXray()}
                        >
                          {t('pages.coreSettings.restartXray', { defaultValue: 'Restart Xray' })}
                        </Button>
                        <Button icon={<ReloadOutlined aria-hidden />} onClick={() => void load(true)}>
                          {t('pages.coreSettings.refresh', { defaultValue: 'Refresh' })}
                        </Button>
                      </Space>
                    </Col>
                  </Row>
                </Card>
              </Col>

              <Col span={24}>
                <Row gutter={[16, 16]}>
                  {(overview?.cores ?? []).map((c) => (
                    <Col key={c.name} xs={24} sm={12} xl={6}>
                      <Card hoverable title={c.title} extra={stateTag(c.state)} style={{ height: '100%' }}>
                        <div className="cs-kv">
                          <span className="cs-kv-label">
                            {t('pages.coreSettings.version', { defaultValue: 'Version' })}
                          </span>
                          <span>
                            {c.version || '—'}
                            {c.name === 'xray' && core && (
                              <Tag color="blue" style={{ marginInlineStart: 6 }}>
                                {t('pages.coreSettings.activeCore', { defaultValue: 'Active core' })}: {core.choice}
                              </Tag>
                            )}
                          </span>
                        </div>
                        <div className="cs-kv">
                          <span className="cs-kv-label">
                            {t('pages.coreSettings.backend', { defaultValue: 'Backend' })}
                          </span>
                          <span>{c.backend}</span>
                        </div>
                        <div className="cs-kv">
                          <span className="cs-kv-label">
                            {t('pages.coreSettings.inbounds', { defaultValue: 'Inbounds' })}
                          </span>
                          <span>
                            {c.inbounds}
                            {c.nodeInbounds > 0 && (
                              <Typography.Text type="secondary">
                                {' '}
                                (+{c.nodeInbounds} {t('pages.coreSettings.onNodes', { defaultValue: 'on nodes' })})
                              </Typography.Text>
                            )}
                          </span>
                        </div>
                        {c.name === 'xray' && core?.masquePaused && (
                          <Alert
                            type="warning"
                            showIcon
                            style={{ marginTop: 10 }}
                            title={t('pages.settings.coreSettings.masquePaused')}
                          />
                        )}
                        <div style={{ marginTop: 12 }}>{engineActions(c)}</div>
                      </Card>
                    </Col>
                  ))}
                </Row>
              </Col>

              <Col span={24}>
                <Card
                  hoverable
                  title={t('pages.coreSettings.protocols.title', { defaultValue: 'Protocols' })}
                >
                  <Typography.Paragraph type="secondary">
                    {t('pages.coreSettings.protocols.desc', {
                      defaultValue:
                        'Every protocol this panel can serve, and the engine that runs it. A protocol whose engine is an optional component only works once that component is installed below. Inbounds assigned to a node run on that node’s engines.',
                    })}
                  </Typography.Paragraph>
                  <Table
                    dataSource={overview?.protocols ?? []}
                    columns={protocolColumns}
                    rowKey="protocol"
                    pagination={false}
                    size="middle"
                    scroll={{ x: 'max-content' }}
                  />
                </Card>
              </Col>

              <Col span={24}>
                <CoreSettingsTab />
              </Col>
            </Row>
          </Layout.Content>
        </Layout>
      </Layout>

      <Modal
        open={logsOpen}
        title={`${logsTitle} — ${t('pages.coreSettings.logs', { defaultValue: 'Logs' })}`}
        footer={null}
        width="80%"
        onCancel={() => {
          setLogsOpen(false);
          setLogsLive(false);
        }}
      >
        <div style={{ textAlign: 'right', marginBottom: 8 }}>
          <Space>
            <Button size="small" icon={<DownloadOutlined aria-hidden />} disabled={!logLines.length} onClick={downloadLogs}>
              Download
            </Button>
            <Button size="small" loading={logsLoading} icon={<ReloadOutlined aria-hidden />} onClick={() => void loadLogs(logsSource)}>
              {t('pages.coreSettings.refresh', { defaultValue: 'Refresh' })}
            </Button>
            <Button
              size="small"
              type={logsLive ? 'primary' : 'default'}
              onClick={() => setLogsLive(!logsLive)}
            >
              {t('pages.coreSettings.live', { defaultValue: 'Live' })}
            </Button>
          </Space>
        </div>
        <pre className="cs-logs">{logLines.join('\n')}</pre>
      </Modal>
    </ConfigProvider>
  );
}
