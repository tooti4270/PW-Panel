import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  ConfigProvider,
  Form,
  Input,
  Layout,
  Menu,
  Popover,
  Space,
  message,
} from 'antd';
import {
  DesktopOutlined,
  KeyOutlined,
  LockOutlined,
  MoonFilled,
  MoonOutlined,
  SunOutlined,
  TranslationOutlined,
  UserOutlined,
} from '@ant-design/icons';

import { FormProvider, useForm } from 'react-hook-form';
import { HttpUtil, LanguageManager } from '@/utils';
import { FormField, rhfZodValidate } from '@/components/form/rhf';
import { setMessageInstance } from '@/utils/messageBus';
import SponsorSlot from '@/components/sponsor/SponsorSlot';
import pwLogoLogin from '@/assets/pw-logo-login.webp';
import { pauseAnimationsUntilLeave, themeModeKey, useTheme } from '@/hooks/useTheme';
import { LoginFormSchema, TwoFactorCodeSchema, type LoginFormValues } from '@/schemas/login';
import './LoginPage.css';

type LoginForm = LoginFormValues;

const basePath = window.X_UI_BASE_PATH || '';

export default function LoginPage() {
  const { t } = useTranslation();
  const { mode, isDark, isUltra, cycleTheme: advanceTheme, antdThemeConfig } = useTheme();
  const [messageApi, messageContextHolder] = message.useMessage();

  useEffect(() => {
    setMessageInstance(messageApi);
  }, [messageApi]);

  const [submitting, setSubmitting] = useState(false);
  const [twoFactorEnable, setTwoFactorEnable] = useState(false);
  const [loginError, setLoginError] = useState('');
  const methods = useForm<LoginForm>({
    defaultValues: { username: '', password: '', twoFactorCode: '' },
  });
  const [lang, setLang] = useState<string>(() => LanguageManager.getLanguage());

  const watchedUsername = methods.watch('username');
  const watchedPassword = methods.watch('password');
  const watchedTwoFactorCode = methods.watch('twoFactorCode');
  const submitDisabled =
    submitting ||
    !watchedUsername?.trim() ||
    !watchedPassword ||
    (twoFactorEnable && !watchedTwoFactorCode?.trim());

  // The form renders immediately; the 2FA flag arrives in the background and
  // the code field appears once it lands. An already-active session skips
  // the form entirely and goes straight to the panel.
  useEffect(() => {
    let cancelled = false;
    (async () => {
      const msg = await HttpUtil.post('/getTwoFactorEnable', undefined, { silent: true });
      if (cancelled) return;
      if (msg.success) setTwoFactorEnable(!!msg.obj);
    })();
    (async () => {
      // Raw fetch on purpose: the shared HTTP layer answers a 401 by
      // redirecting to this page, which would loop forever here. A 200
      // from the status endpoint means a session cookie is already live.
      try {
        const res = await fetch(`${basePath}panel/api/server/status`, {
          credentials: 'same-origin',
          headers: { 'X-Requested-With': 'XMLHttpRequest' },
        });
        if (!cancelled && res.ok) window.location.href = basePath + 'panel/';
      } catch {
        // Offline or panel still starting: stay on the form.
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const onSubmit = useCallback(async (values: LoginForm) => {
    setSubmitting(true);
    setLoginError('');
    try {
      const msg = await HttpUtil.post('/login', values, { silent: true });
      if (msg.success) {
        window.location.href = basePath + 'panel/';
      } else {
        setLoginError(msg.msg || t('pages.login.toasts.wrongUsernameOrPassword'));
      }
    } finally {
      setSubmitting(false);
    }
  }, [t]);

  const onLangChange = useCallback((next: string) => {
    setLang(next);
    LanguageManager.setLanguage(next);
  }, []);

  const cycleTheme = useCallback(() => {
    pauseAnimationsUntilLeave('login-theme-cycle');
    advanceTheme();
  }, [advanceTheme]);

  const pageClass = useMemo(() => {
    const classes = ['login-app'];
    if (isDark) classes.push('is-dark');
    if (isUltra) classes.push('is-ultra');
    return classes.join(' ');
  }, [isDark, isUltra]);

  const langMenuItems = useMemo(
    () =>
      (LanguageManager.supportedLanguages as { value: string; name: string; icon: string }[]).map(
        (l) => ({
          key: l.value,
          label: (
            <Space size={8}>
              <span aria-hidden="true">{l.icon}</span>
              <span>{l.name}</span>
            </Space>
          ),
        }),
      ),
    [],
  );

  const themeIcon =
    mode === 'system' ? (
      <DesktopOutlined aria-hidden />
    ) : !isDark ? (
      <SunOutlined aria-hidden />
    ) : !isUltra ? (
      <MoonOutlined aria-hidden />
    ) : (
      <MoonFilled aria-hidden />
    );
  const themeLabel = `${t('menu.theme')}: ${t(themeModeKey(mode, isUltra))}`;

  return (
    <ConfigProvider theme={antdThemeConfig}>
      {messageContextHolder}
      <Layout className={pageClass}>
        <Layout.Content className="login-content">
          <div className="login-toolbar">
            <Button
              id="login-theme-cycle"
              shape="circle"
              size="large"
              className="toolbar-btn"
              aria-label={themeLabel}
              title={themeLabel}
              icon={themeIcon}
              onClick={cycleTheme}
            />
            <Popover
              rootClassName={isDark ? 'dark' : 'light'}
              placement="bottomRight"
              trigger="click"
              styles={{ content: { padding: 4 } }}
              content={
                <Menu
                  mode="vertical"
                  selectable
                  selectedKeys={[lang]}
                  items={langMenuItems}
                  onClick={({ key }) => onLangChange(key)}
                  style={{ border: 'none', minWidth: 160 }}
                />
              }
            >
              <Button
                shape="circle"
                size="large"
                className="toolbar-btn"
                aria-label={t('pages.settings.language')}
                icon={<TranslationOutlined aria-hidden />}
              />
            </Popover>
          </div>

          <div className="login-wrapper">
            <div className="login-card">
              <div className="brand">
                <img className="brand-lockup" src={pwLogoLogin} alt="PW-Panel" />
              </div>
              <h2 className="welcome">
                <b>{t('pages.login.title')}</b>
              </h2>

              <FormProvider {...methods}>
                <Form
                  layout="vertical"
                  className="login-form"
                  onFinish={methods.handleSubmit(onSubmit)}
                >
                  <FormField
                    name="username"
                    label={t('username')}
                    rules={{ validate: rhfZodValidate(LoginFormSchema.shape.username) }}
                  >
                    <Input
                      prefix={<UserOutlined aria-hidden />}
                      autoComplete="username"
                      size="large"
                      placeholder={t('username')}
                      autoFocus
                    />
                  </FormField>

                  <FormField
                    name="password"
                    label={t('password')}
                    rules={{ validate: rhfZodValidate(LoginFormSchema.shape.password) }}
                  >
                    <Input.Password
                      prefix={<LockOutlined aria-hidden />}
                      autoComplete="current-password"
                      size="large"
                      placeholder={t('password')}
                    />
                  </FormField>

                  {twoFactorEnable && (
                    <FormField
                      name="twoFactorCode"
                      label={t('twoFactorCode')}
                      rules={{ validate: rhfZodValidate(TwoFactorCodeSchema) }}
                    >
                      <Input
                        prefix={<KeyOutlined aria-hidden />}
                        autoComplete="one-time-code"
                        size="large"
                        placeholder={t('twoFactorCode')}
                      />
                    </FormField>
                  )}

                  {loginError ? (
                    <Alert
                      className="login-error"
                      type="error"
                      showIcon
                      title={t('pages.login.failedTitle')}
                      description={loginError}
                    />
                  ) : null}

                  <Form.Item className="submit-row">
                    <Button
                      type="primary"
                      htmlType="submit"
                      loading={submitting}
                      disabled={submitDisabled}
                      size="large"
                      block
                    >
                      {t('login')}
                    </Button>
                  </Form.Item>
                </Form>
              </FormProvider>
              <p className="login-cookie-note">
                <LockOutlined aria-hidden /> {t('pages.login.cookieNote')}
              </p>
              <SponsorSlot slot="login" variant="compact" className="login-sponsor" />
            </div>
          </div>
        </Layout.Content>
      </Layout>
    </ConfigProvider>
  );
}
