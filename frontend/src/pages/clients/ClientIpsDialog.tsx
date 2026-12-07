import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Empty, List, Modal, Spin, Typography, message } from 'antd';
import { CopyOutlined } from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import { normalizeClientIps, type ClientIpInfo } from '@/lib/clients/ip-log';

interface ApiMsg<T = unknown> {
  success?: boolean;
  obj?: T;
}

interface ClientIpsDialogProps {
  open: boolean;
  email: string | null;
  onOpenChange: (open: boolean) => void;
}

// Rebecca's "Get IPs" row action (wave-1 clients): the client's recorded
// IPs in one small dialog with copy-all, instead of being buried inside
// the edit form's IP-limit field and the info modal. Data comes from the
// same POST /panel/api/clients/ips/:email endpoint both of those use.
export default function ClientIpsDialog({ open, email, onOpenChange }: ClientIpsDialogProps) {
  const { t } = useTranslation();
  const [messageApi, messageContextHolder] = message.useMessage();
  const [ips, setIps] = useState<ClientIpInfo[]>([]);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (!open || !email) return;
    let cancelled = false;
    setLoading(true);
    setFailed(false);
    setIps([]);
    (async () => {
      try {
        const msg = (await HttpUtil.post(
          `/panel/api/clients/ips/${encodeURIComponent(email)}`,
        )) as ApiMsg<unknown[]>;
        if (cancelled) return;
        if (!msg?.success) {
          setFailed(true);
          return;
        }
        setIps(normalizeClientIps(msg.obj));
      } catch {
        if (!cancelled) setFailed(true);
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [open, email ]);

  const copyAll = async () => {
    const text = ips.map((x) => x.ip).join('\n');
    try {
      await navigator.clipboard.writeText(text);
      messageApi.success(t('pages.clients.copied'));
    } catch {
      const ta = document.createElement('textarea');
      ta.value = text;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
      messageApi.success(t('pages.clients.copied'));
    }
  };

  return (
    <>
      {messageContextHolder}
      <Modal
        open={open}
        title={t('pages.clients.getIpsTitle', { email: email ?? '' })}
        onCancel={() => onOpenChange(false)}
        footer={
          <div style={{ display: 'flex', justifyContent: 'space-between' }}>
            <Button
              icon={<CopyOutlined aria-hidden />}
              disabled={ips.length === 0}
              onClick={copyAll}
            >
              {t('pages.clients.copyAll')}
            </Button>
            <Button onClick={() => onOpenChange(false)}>{t('close')}</Button>
          </div>
        }
      >
        {loading ? (
          <div style={{ textAlign: 'center', padding: '24px 0' }}>
            <Spin aria-label={t('loading')} />
          </div>
        ) : failed ? (
          <Typography.Text type="danger">{t('somethingWentWrong')}</Typography.Text>
        ) : ips.length === 0 ? (
          <Empty description={t('pages.clients.ipsEmpty')} image={Empty.PRESENTED_IMAGE_SIMPLE} />
        ) : (
          <List
            size="small"
            dataSource={ips}
            renderItem={(item) => (
              <List.Item>
                <span dir="ltr" style={{ fontFamily: 'ui-monospace, Menlo, monospace' }}>
                  {item.ip}
                </span>
                <Typography.Text type="secondary">
                  {[item.node, item.time].filter(Boolean).join(' · ')}
                </Typography.Text>
              </List.Item>
            )}
          />
        )}
      </Modal>
    </>
  );
}
