import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useNavigate } from 'react-router';
import {
  Alert,
  Button,
  Card,
  Col,
  ConfigProvider,
  Divider,
  FloatButton,
  Layout,
  Modal,
  Row,
  Segmented,
  Space,
  Spin,
  message,
} from 'antd';
import {
  CloudServerOutlined,
  DiscordOutlined,
  MailOutlined,
  SafetyCertificateOutlined,
  SafetyOutlined,
  SettingOutlined,
  TelegramFilled,
  WechatOutlined,
} from '@ant-design/icons';

import { HttpUtil, PromiseUtil } from '@/utils';
import { setMessageInstance } from '@/utils/messageBus';
import { useTheme } from '@/hooks/useTheme';
import { useMediaQuery } from '@/hooks/useMediaQuery';
import { useAllSettings } from '@/api/queries/useAllSettings';
import { AllSettingSchema } from '@/schemas/setting';
import { PanelRestartSchema } from '@/generated/zod';
import AppSidebar from '@/layouts/AppSidebar';
import GeneralTab from './GeneralTab';
import SecurityTab from './SecurityTab';
import TelegramTab from './TelegramTab';
import EmailTab from './EmailTab';
import DiscordTab from './DiscordTab';
import WechatTab from './WechatTab';
import SubscriptionGeneralTab from './SubscriptionGeneralTab';
import SubscriptionFormatsTab from './SubscriptionFormatsTab';
import SubscriptionBalancersTab from './SubscriptionBalancersTab';
import SslTab from './SslTab';
import { panelUrlAfterRestart } from './restart-url';
import './SettingsPage.css';

interface ApiMsg {
  success?: boolean;
  obj?: unknown;
}

// Rebecca-style tab order (Settings mirror, 2026-12-07): Panel,
// Telegram, Subscriptions, SSL first — Rebecca's own settings tabs —
// then PW's extra tabs (Security, Email, Discord, Wechat) in the same
// visual language. The three former subscription tabs stack as
// sections inside the single Subscriptions tab, like Rebecca's
// stacked cards.
const tabSlugs = [
  'panel',
  'telegram',
  'subscriptions',
  'ssl',
  'security',
  'email',
  'discord',
  'wechat',
];

// Hash slugs from before the mirror keep working: #general is the
// Panel tab, and the three subscription slugs land on the stacked
// Subscriptions tab (the formats/balancers ones scroll to their
// section).
const legacySlugMap: Record<string, string> = {
  general: 'panel',
  subscription: 'subscriptions',
  'subscription-formats': 'subscriptions',
  'subscription-balancers': 'subscriptions',
};

const sectionAnchorBySlug: Record<string, string> = {
  'subscription-formats': 'settings-sub-formats',
  'subscription-balancers': 'settings-sub-balancers',
};

function scrollTarget() {
  return document.getElementById('content-layout') as HTMLElement;
}

export default function SettingsPage() {
  const { t } = useTranslation();
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const { isMobile } = useMediaQuery();
  const [modal, modalContextHolder] = Modal.useModal();
  const [messageApi, messageContextHolder] = message.useMessage();

  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);

  const {
    allSetting,
    updateSetting,
    fetched,
    spinning,
    setSpinning,
    saveDisabled,
    saveAll,
    savePayload,
  } = useAllSettings();

  const [alertVisible, setAlertVisible] = useState(true);
  const location = useLocation();
  const navigate = useNavigate();
  const slug = location.hash.replace(/^#/, '');
  const activeSlug = tabSlugs.includes(slug) ? slug : (legacySlugMap[slug] ?? 'panel');

  // Legacy subscription deep links scroll to their stacked section.
  useEffect(() => {
    const anchor = sectionAnchorBySlug[slug];
    if (!anchor || activeSlug !== 'subscriptions') return;
    const timer = window.setTimeout(() => {
      document.getElementById(anchor)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }, 350);
    return () => window.clearTimeout(timer);
  }, [slug, activeSlug]);

  // Core Settings moved out of Settings into its own section; old
  // bookmarks and links to the tab land on the new page, not a dead tab.
  useEffect(() => {
    if (slug === 'core-settings') {
      navigate('/core-settings', { replace: true });
    }
  }, [slug, navigate]);

  async function onSave() {
    const result = AllSettingSchema.safeParse(allSetting);
    if (!result.success) {
      const issue = result.error.issues[0];
      const fieldPath = issue?.path.join('.') ?? 'value';
      const msgKey = issue?.message ?? 'somethingWentWrong';
      messageApi.error(`${fieldPath}: ${t(msgKey, { defaultValue: msgKey })}`);
      return;
    }
    await saveAll();
  }

  function restartPanel() {
    modal.confirm({
      title: t('pages.settings.restartPanel'),
      content: t('pages.settings.restartPanelDesc'),
      okText: t('pages.settings.restartPanel'),
      okButtonProps: { danger: true },
      cancelText: t('cancel'),
      onOk: async () => {
        setSpinning(true);
        try {
          const msg = (await HttpUtil.post('/panel/api/setting/restartPanel')) as ApiMsg;
          if (!msg?.success) return;
          const restart = PanelRestartSchema.safeParse(msg.obj);
          const target = panelUrlAfterRestart(window.location.href, restart.data, allSetting);
          await PromiseUtil.waitForPanel(target);
          window.location.replace(target);
        } finally {
          setSpinning(false);
        }
      },
    });
  }

  const confAlerts = useMemo<string[]>(() => {
    const out: string[] = [];
    if (window.location.protocol !== 'https:') {
      out.push(t('pages.settings.warnHttp'));
    }
    if (allSetting.webPort === 2053) {
      out.push(t('pages.settings.warnDefaultPort'));
    }
    const segs = window.location.pathname.split('/').length < 4;
    if (segs && allSetting.webBasePath === '/') {
      out.push(t('pages.settings.warnDefaultBasePath'));
    }
    if (allSetting.subEnable) {
      let subPath = allSetting.subPath;
      if (allSetting.subURI) {
        try {
          subPath = new URL(allSetting.subURI).pathname;
        } catch {
          /* noop */
        }
      }
      if (subPath === '/sub/') {
        out.push(t('pages.settings.warnDefaultSubPath'));
      }
    }
    if (allSetting.subJsonEnable) {
      let p = allSetting.subJsonPath;
      if (allSetting.subJsonURI) {
        try {
          p = new URL(allSetting.subJsonURI).pathname;
        } catch {
          /* noop */
        }
      }
      if (p === '/json/') {
        out.push(t('pages.settings.warnDefaultJsonPath'));
      }
    }
    return out;
  }, [allSetting, t]);

  const pageClass = useMemo(() => {
    const classes = ['settings-page'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const tabOptions = useMemo(
    () => [
      {
        value: 'panel',
        label: t('pages.settings.panelSettings'),
        icon: <SettingOutlined aria-hidden />,
      },
      {
        value: 'telegram',
        label: t('pages.settings.TGBotSettings'),
        icon: <TelegramFilled aria-hidden />,
      },
      {
        value: 'subscriptions',
        label: t('pages.settings.subSettings'),
        icon: <CloudServerOutlined aria-hidden />,
      },
      {
        value: 'ssl',
        label: t('pages.settings.sslSettings'),
        icon: <SafetyCertificateOutlined aria-hidden />,
      },
      {
        value: 'security',
        label: t('pages.settings.securitySettings'),
        icon: <SafetyOutlined aria-hidden />,
      },
      { value: 'email', label: t('pages.settings.emailSettings'), icon: <MailOutlined aria-hidden /> },
      {
        value: 'discord',
        label: t('pages.settings.discordSettings'),
        icon: <DiscordOutlined aria-hidden />,
      },
      {
        value: 'wechat',
        label: t('pages.settings.wechatSettings'),
        icon: <WechatOutlined aria-hidden />,
      },
    ],
    [t],
  );

  const categoryBody = useMemo(() => {
    switch (activeSlug) {
      case 'security':
        return (
          <SecurityTab
            allSetting={allSetting}
            updateSetting={updateSetting}
            saveSetting={savePayload}
          />
        );
      case 'telegram':
        return <TelegramTab allSetting={allSetting} updateSetting={updateSetting} />;
      case 'email':
        return <EmailTab allSetting={allSetting} updateSetting={updateSetting} />;
      case 'discord':
        return <DiscordTab allSetting={allSetting} updateSetting={updateSetting} />;
      case 'wechat':
        return (
          <WechatTab
            allSetting={allSetting}
            updateSetting={updateSetting}
            hasPendingChanges={!saveDisabled}
          />
        );
      case 'ssl':
        return <SslTab allSetting={allSetting} updateSetting={updateSetting} />;
      case 'subscriptions':
        return (
          <>
            <SubscriptionGeneralTab allSetting={allSetting} updateSetting={updateSetting} />
            <div id="settings-sub-formats">
              <Divider titlePlacement="start">{t('menu.subFormats')}</Divider>
            </div>
            <SubscriptionFormatsTab allSetting={allSetting} updateSetting={updateSetting} />
            <div id="settings-sub-balancers">
              <Divider titlePlacement="start">{t('pages.settings.subBalancers.menu')}</Divider>
            </div>
            <SubscriptionBalancersTab allSetting={allSetting} updateSetting={updateSetting} />
          </>
        );
      default:
        return <GeneralTab allSetting={allSetting} updateSetting={updateSetting} />;
    }
  }, [activeSlug, allSetting, updateSetting, savePayload, saveDisabled, t]);

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      {modalContextHolder}
      <Layout className={pageClass}>
        <AppSidebar />

        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <Spin
              aria-live="off"
              spinning={spinning || !fetched}
              delay={200}
              description={t('loading')}
              size="large"
            >
              {!fetched ? (
                <div className="loading-spacer" />
              ) : (
                <>
                  {confAlerts.length > 0 && alertVisible && (
                    <Alert
                      type="error"
                      showIcon
                      closable={{ onClose: () => setAlertVisible(false) }}
                      className="conf-alert"
                      title={t('pages.settings.securityWarnings')}
                      description={
                        <>
                          <b>{t('pages.settings.panelExposed')}</b>
                          <ul>
                            {confAlerts.map((msg, i) => (
                              <li key={i}>{msg}</li>
                            ))}
                          </ul>
                        </>
                      }
                    />
                  )}

                  <Row gutter={[isMobile ? 8 : 16, isMobile ? 0 : 12]}>
                    <Col span={24}>
                      {/* Rebecca-style settings bar: pill tabs on one
                          side, the Save action on the other. */}
                      <div className="settings-tabbar">
                        <Segmented
                          className="settings-tabs"
                          size="large"
                          value={activeSlug}
                          onChange={(value) => navigate(`/settings#${value}`)}
                          options={tabOptions}
                        />
                        <Space className="settings-tabbar-actions">
                          <Button type="primary" disabled={saveDisabled} onClick={onSave}>
                            {t('pages.settings.save')}
                          </Button>
                          <Button
                            type="primary"
                            danger
                            disabled={!saveDisabled}
                            onClick={restartPanel}
                          >
                            {t('pages.settings.restartPanel')}
                          </Button>
                        </Space>
                      </div>
                      <FloatButton.BackTop target={scrollTarget} visibilityHeight={200} />
                      <Alert
                        type="warning"
                        showIcon
                        title={t('pages.settings.infoDesc')}
                        className="settings-info-alert"
                      />
                    </Col>

                    <Col span={24}>
                      <Card hoverable>{categoryBody}</Card>
                    </Col>
                  </Row>
                </>
              )}
            </Spin>
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}
