import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Card, List, Modal, Space, Tag, Typography, message } from 'antd';

import { HttpUtil } from '@/utils';

interface ApiMsg<T = unknown> {
  success?: boolean;
  msg?: string;
  obj?: T;
}

interface ComponentOption {
  name: string;
  version: string;
  sizeBytes: number;
  installed: boolean;
  inbounds: number;
}

interface ComponentStep {
  name: string;
  ok: boolean;
  msg: string;
}

interface ComponentRunState {
  running: boolean;
  done: boolean;
  steps: ComponentStep[];
  component: string;
}

interface CoreStatus {
  choice: string;
  currentVersion: string;
  legacyVersion: string;
  legacyInstalled: boolean;
  runningVersion: string;
  masquePaused: boolean;
}

const DISPLAY: Record<string, string> = {
  singbox: 'sing-box (sidecar: ShadowTLS, Snell, gecko, QUIC/HTTP transports)',
  mieru: 'mieru (mita daemon)',
  trusttunnel: 'TrustTunnel (endpoint daemon)',
  'xray-legacy': 'xray-legacy (previous stable core)',
};

function fmtSize(n: number): string {
  if (!n) return '';
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

// CoreSettingsTab (§4): the on-demand component registry + the
// two-core switch, rendered as the lower half of the standalone Core
// Settings page (it used to be a Settings tab). Components
// install/remove as background jobs on the server; this block polls
// the run state until the job settles. Removal is refused by the API
// while inbounds depend on the component, and the refusal (with the
// dependents) is surfaced verbatim.
export default function CoreSettingsTab() {
  const { t } = useTranslation();
  const [components, setComponents] = useState<ComponentOption[]>([]);
  const [run, setRun] = useState<ComponentRunState | null>(null);
  const [core, setCore] = useState<CoreStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const timer = useRef<number | null>(null);

  const load = useCallback(async () => {
    const [cat, cs] = await Promise.all([
      HttpUtil.get('/panel/api/server/components') as Promise<ApiMsg<ComponentOption[]>>,
      HttpUtil.get('/panel/api/server/coreStatus') as Promise<ApiMsg<CoreStatus>>,
    ]);
    if (cat?.success && Array.isArray(cat.obj)) setComponents(cat.obj);
    if (cs?.success && cs.obj) setCore(cs.obj);
  }, []);

  const pollRun = useCallback(async () => {
    const msg = (await HttpUtil.get('/panel/api/server/components/runState')) as ApiMsg<ComponentRunState>;
    if (msg?.success && msg.obj) {
      setRun(msg.obj);
      if (!msg.obj.running) {
        if (timer.current) window.clearInterval(timer.current);
        timer.current = null;
        setBusy(false);
        void load();
      }
    }
  }, [load]);

  useEffect(() => {
    void load();
    return () => {
      if (timer.current) window.clearInterval(timer.current);
    };
  }, [load]);

  async function act(kind: 'install' | 'remove', name: string) {
    const doPost = async () => {
      const msg = (await HttpUtil.post(`/panel/api/server/components/${kind}/${name}`)) as ApiMsg<{ started: boolean }>;
      if (!msg?.success) {
        // The API refusal (e.g. removal blocked by dependent inbounds)
        // is the operator-facing explanation — surface it as-is.
        message.error(msg?.msg || t('somethingWentWrong'));
        return;
      }
      setBusy(true);
      setRun(null);
      if (timer.current) window.clearInterval(timer.current);
      timer.current = window.setInterval(() => void pollRun(), 1000);
      void pollRun();
    };
    if (kind === 'remove') {
      Modal.confirm({
        title: t('pages.settings.coreSettings.removeConfirm', { defaultValue: 'Remove this component?' }),
        content: name,
        okButtonProps: { danger: true },
        onOk: doPost,
      });
    } else {
      await doPost();
    }
  }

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
        void load();
      },
    });
  }

  return (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Alert
        type="info"
        showIcon
        title={t('pages.settings.coreSettings.about', {
          defaultValue:
            'Optional components are installed on demand. Inbounds that need a missing component are refused with an explanation until it is installed here. Dashboard Xray version updates are disabled: this panel ships two pinned cores, and a stock core would break the sidecar inbounds.',
        })}
      />
      <Card title={t('pages.settings.coreSettings.components', { defaultValue: 'Components' })}>
        <List
          dataSource={components}
          renderItem={(c) => (
            <List.Item
              actions={[
                c.installed ? (
                  <Button key="rm" danger disabled={busy} onClick={() => void act('remove', c.name)}>
                    {t('pages.settings.coreSettings.remove', { defaultValue: 'Remove' })}
                  </Button>
                ) : (
                  <Button key="in" type="primary" disabled={busy} onClick={() => void act('install', c.name)}>
                    {t('pages.settings.coreSettings.install', { defaultValue: 'Install' })}
                  </Button>
                ),
              ]}
            >
              <List.Item.Meta
                title={
                  <Space>
                    <span>{DISPLAY[c.name] || c.name}</span>
                    <Tag>{c.version}</Tag>
                    {c.installed ? (
                      <Tag color="green">{t('pages.settings.coreSettings.installed', { defaultValue: 'installed' })}</Tag>
                    ) : (
                      <Tag>{t('pages.settings.coreSettings.notInstalled', { defaultValue: 'not installed' })}</Tag>
                    )}
                  </Space>
                }
                description={
                  <Space>
                    {c.sizeBytes > 0 && <span>{fmtSize(c.sizeBytes)}</span>}
                    {c.inbounds > 0 && (
                      <span>
                        {c.inbounds}{' '}
                        {t('pages.settings.coreSettings.dependentInbounds', { defaultValue: 'dependent inbound(s) — removal is blocked' })}
                      </span>
                    )}
                  </Space>
                }
              />
            </List.Item>
          )}
        />
        {run && (run.running || run.steps.length > 0) && (
          <List
            size="small"
            header={<Typography.Text strong>{run.component}</Typography.Text>}
            dataSource={run.steps}
            renderItem={(s) => (
              <List.Item>
                <Tag color={s.ok ? 'green' : 'red'}>{s.ok ? 'OK' : 'FAIL'}</Tag> {s.name} — {s.msg}
              </List.Item>
            )}
          />
        )}
      </Card>
      <Card title={t('pages.settings.coreSettings.core', { defaultValue: 'Xray core' })}>
        {core && (
          <Space direction="vertical">
            <span>
              {t('pages.settings.coreSettings.activeCore', { defaultValue: 'Active core choice' })}: <Tag>{core.choice}</Tag>
              {core.runningVersion && (
                <>
                  {' '}
                  ({t('pages.settings.coreSettings.running', { defaultValue: 'running' })}: {core.runningVersion})
                </>
              )}
            </span>
            {core.masquePaused && (
              <Alert
                type="warning"
                showIcon
                title={t('pages.settings.coreSettings.masquePaused', {
                  defaultValue: 'MASQUE inbounds are paused on the legacy core (it has no MASQUE transport). They resume automatically on the current core.',
                })}
              />
            )}
            <Space>
              <Button disabled={core.choice === core.currentVersion} onClick={() => void switchCore(core.currentVersion)}>
                {t('pages.settings.coreSettings.useCurrent', { defaultValue: 'Use current core' })} ({core.currentVersion})
              </Button>
              <Button
                disabled={core.choice === core.legacyVersion || !core.legacyInstalled}
                onClick={() => void switchCore(core.legacyVersion)}
              >
                {t('pages.settings.coreSettings.useLegacy', { defaultValue: 'Use legacy core' })} ({core.legacyVersion})
              </Button>
              {!core.legacyInstalled && (
                <Typography.Text type="secondary">
                  {t('pages.settings.coreSettings.legacyNeedsComponent', {
                    defaultValue: 'Install the xray-legacy component above to enable the legacy core.',
                  })}
                </Typography.Text>
              )}
            </Space>
          </Space>
        )}
      </Card>
    </Space>
  );
}
