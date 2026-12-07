import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Modal } from 'antd';
import { CheckOutlined, CloudServerOutlined, CopyOutlined, DownloadOutlined } from '@ant-design/icons';

import { ClipboardManager, FileManager } from '@/utils';
import '../management.css';

// Post-create ceremony mirroring Rebecca's NodeInstallBundleDialog: after a
// node is added, a dialog shows the connection material with copy/download
// actions and a Close-only footer. PW's wire protocol enrolls with an
// admin-set token + certificate fingerprint, and the panel generates no
// certificate for the operator, so the bundle is a non-secret connection
// summary (name, address, port, kind, fingerprint). The token is never
// included.

interface NodeBundleDialogProps {
  open: boolean;
  name: string;
  text: string;
  onClose: () => void;
}

export default function NodeBundleDialog({ open, name, text, onClose }: NodeBundleDialogProps) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);

  async function onCopy() {
    if (await ClipboardManager.copyText(text)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    }
  }

  function onDownload() {
    FileManager.downloadTextFile(text, 'node_connection_summary.txt');
  }

  return (
    <Modal
      open={open}
      title={
        <span className="mgmt-dialog-header">
          <span className="mgmt-dialog-icon">
            <CloudServerOutlined aria-hidden />
          </span>
          <span className="mgmt-dialog-titles">
            <span className="mgmt-dialog-title">{t('pages.nodes.bundle.title')}</span>
            {name ? <span className="mgmt-dialog-subtitle">{name}</span> : null}
          </span>
        </span>
      }
      footer={
        <Button type="primary" onClick={onClose}>
          {t('close')}
        </Button>
      }
      onCancel={onClose}
      width={640}
      destroyOnHidden
    >
      <p style={{ color: 'var(--ant-color-text-secondary)', marginTop: 0 }}>
        {t('pages.nodes.bundle.desc')}
      </p>
      <div
        style={{
          border: '1px solid var(--ant-color-border-secondary)',
          borderRadius: 10,
          overflow: 'hidden',
        }}
      >
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 10,
            padding: '8px 12px',
            borderBottom: '1px solid var(--ant-color-border-secondary)',
            background: 'var(--ant-color-fill-quaternary)',
          }}
        >
          <span style={{ fontWeight: 600, fontSize: 13 }}>{t('pages.nodes.bundle.label')}</span>
          {name ? (
            <span className="ov-mono" dir="ltr" style={{ fontSize: 12 }}>
              {name}
            </span>
          ) : null}
        </div>
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: '1fr 1fr',
            gap: 8,
            padding: 8,
            borderBottom: '1px solid var(--ant-color-border-secondary)',
          }}
        >
          <Button
            icon={copied ? <CheckOutlined aria-hidden /> : <CopyOutlined aria-hidden />}
            onClick={() => void onCopy()}
          >
            {copied ? t('copied') : t('copy')}
          </Button>
          <Button icon={<DownloadOutlined aria-hidden />} onClick={onDownload}>
            {t('pages.nodes.bundle.download')}
          </Button>
        </div>
        <pre
          dir="ltr"
          style={{
            margin: 0,
            maxHeight: 220,
            overflow: 'auto',
            padding: 12,
            fontSize: 11,
            lineHeight: 1.6,
            whiteSpace: 'pre-wrap',
            wordBreak: 'break-all',
          }}
        >
          {text}
        </pre>
      </div>
    </Modal>
  );
}
