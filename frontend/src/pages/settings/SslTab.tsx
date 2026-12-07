import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert, Button, Divider, Input, Space, Spin, Upload, message } from 'antd';
import { ReloadOutlined, UploadOutlined } from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import type { AllSetting } from '@/models/setting';
import { SettingListItem } from '@/components/ui';

interface SslTabProps {
  allSetting: AllSetting;
  updateSetting: (patch: Partial<AllSetting>) => void;
}

interface CertFileInfo {
  path: string;
  exists: boolean;
  subject: string;
  issuer: string;
  notBefore: number;
  notAfter: number;
  daysLeft: number;
  dnsNames?: string[];
  error?: string;
}

interface CertStatus {
  web: CertFileInfo;
  sub: CertFileInfo;
}

interface ApiMsg<T = unknown> {
  success?: boolean;
  msg?: string;
  obj?: T;
}

function CertStatusRows({ t, info }: { t: (k: string) => string; info?: CertFileInfo }) {
  if (!info) return null;
  if (!info.exists || info.error) {
    return (
      <Alert
        type="warning"
        showIcon
        title={info.path || t('pages.settings.certNotConfigured')}
        description={info.error}
      />
    );
  }
  const expires = info.notAfter ? new Date(info.notAfter).toLocaleDateString() : '—';
  return (
    <div style={{ lineHeight: 2 }}>
      <div>
        <b>{t('pages.settings.certSubject')}:</b> {info.subject || '—'}
      </div>
      <div>
        <b>{t('pages.settings.certIssuer')}:</b> {info.issuer || '—'}
      </div>
      <div>
        <b>{t('pages.settings.certExpires')}:</b> {expires} ({info.daysLeft}{' '}
        {t('pages.settings.certDaysLeft')})
      </div>
      {info.dnsNames && info.dnsNames.length > 0 && (
        <div>
          <b>DNS:</b> {info.dnsNames.join(', ')}
        </div>
      )}
    </div>
  );
}

// SslTab is the Settings mirror's SSL tab (Rebecca's settings have a
// dedicated SSL tab): the panel and subscription certificate paths
// moved here from the General/Subscription tabs, joined by live
// certificate status and a subscription-certificate upload.
export default function SslTab({ allSetting, updateSetting }: SslTabProps) {
  const { t } = useTranslation();
  const [messageApi, messageContextHolder] = message.useMessage();
  const [status, setStatus] = useState<CertStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [certFile, setCertFile] = useState<File | null>(null);
  const [keyFile, setKeyFile] = useState<File | null>(null);
  const [uploading, setUploading] = useState(false);
  const [uploaded, setUploaded] = useState(false);

  const loadStatus = useCallback(async () => {
    setLoading(true);
    try {
      const msg = (await HttpUtil.get('/panel/api/setting/certStatus')) as ApiMsg<CertStatus>;
      if (msg?.success && msg.obj) setStatus(msg.obj);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadStatus();
  }, [loadStatus]);

  async function upload() {
    if (!certFile || !keyFile) return;
    setUploading(true);
    try {
      const formData = new FormData();
      formData.append('cert', certFile);
      formData.append('key', keyFile);
      const msg = (await HttpUtil.post('/panel/api/setting/uploadSubCert', formData, {
        headers: { 'Content-Type': 'multipart/form-data' },
      })) as ApiMsg<{ certFile: string; keyFile: string }>;
      if (msg?.success) {
        setUploaded(true);
        messageApi.success(t('pages.settings.certUploadSuccess'));
        if (msg.obj) {
          updateSetting({ subCertFile: msg.obj.certFile, subKeyFile: msg.obj.keyFile });
        }
        void loadStatus();
      } else {
        messageApi.error(msg?.msg || t('somethingWentWrong'));
      }
    } finally {
      setUploading(false);
    }
  }

  return (
    <>
      {messageContextHolder}
      <Divider titlePlacement="start">{t('pages.settings.certs')}</Divider>

      <SettingListItem
        paddings="small"
        title={t('pages.settings.publicKeyPath')}
        description={t('pages.settings.publicKeyPathDesc')}
      >
        <Input
          value={allSetting.webCertFile}
          onChange={(e) => updateSetting({ webCertFile: e.target.value })}
        />
      </SettingListItem>
      <SettingListItem
        paddings="small"
        title={t('pages.settings.privateKeyPath')}
        description={t('pages.settings.privateKeyPathDesc')}
      >
        <Input
          value={allSetting.webKeyFile}
          onChange={(e) => updateSetting({ webKeyFile: e.target.value })}
        />
      </SettingListItem>

      <SettingListItem
        paddings="small"
        title={t('pages.settings.subCertPath')}
        description={t('pages.settings.subCertPathDesc')}
      >
        <Input
          value={allSetting.subCertFile}
          onChange={(e) => updateSetting({ subCertFile: e.target.value })}
        />
      </SettingListItem>
      <SettingListItem
        paddings="small"
        title={t('pages.settings.subKeyPath')}
        description={t('pages.settings.subKeyPathDesc')}
      >
        <Input
          value={allSetting.subKeyFile}
          onChange={(e) => updateSetting({ subKeyFile: e.target.value })}
        />
      </SettingListItem>

      <Divider titlePlacement="start">
        <Space>
          <span>{t('pages.settings.certStatus')}</span>
          <Button size="small" icon={<ReloadOutlined />} loading={loading} onClick={loadStatus}>
            {t('refresh')}
          </Button>
        </Space>
      </Divider>
      <Spin spinning={loading}>
        <SettingListItem paddings="small" title={t('pages.settings.certPanel')}>
          <CertStatusRows t={t} info={status?.web} />
        </SettingListItem>
        <SettingListItem paddings="small" title={t('pages.settings.certSub')}>
          <CertStatusRows t={t} info={status?.sub} />
        </SettingListItem>
      </Spin>

      <Divider titlePlacement="start">{t('pages.settings.certUpload')}</Divider>
      <SettingListItem
        paddings="small"
        title={t('pages.settings.certUpload')}
        description={t('pages.settings.certUploadDesc')}
      >
        <Space wrap>
          <Upload
            beforeUpload={(f) => {
              setCertFile(f);
              return false;
            }}
            maxCount={1}
            onRemove={() => setCertFile(null)}
          >
            <Button icon={<UploadOutlined />}>{t('pages.settings.certFileLabel')}</Button>
          </Upload>
          <Upload
            beforeUpload={(f) => {
              setKeyFile(f);
              return false;
            }}
            maxCount={1}
            onRemove={() => setKeyFile(null)}
          >
            <Button icon={<UploadOutlined />}>{t('pages.settings.keyFileLabel')}</Button>
          </Upload>
          <Button type="primary" disabled={!certFile || !keyFile} loading={uploading} onClick={upload}>
            {t('pages.settings.certUpload')}
          </Button>
        </Space>
      </SettingListItem>
      {uploaded && (
        <Alert type="info" showIcon title={t('pages.settings.certRestartNote')} style={{ marginTop: 8 }} />
      )}
    </>
  );
}
