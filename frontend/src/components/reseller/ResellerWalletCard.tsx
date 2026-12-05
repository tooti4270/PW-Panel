import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card, Statistic, Tag } from 'antd';
import { WalletOutlined } from '@ant-design/icons';

import { HttpUtil } from '@/utils';

// §7a wallet widget for the reseller dashboard. Renders ONLY for a reseller
// session: /resellers/me answers the not-found error for everyone else and
// the card stays invisible.

const GB = 1024 * 1024 * 1024;

interface WalletMe {
  profile: { allowanceBytes: number; spentBytes: number; unlimited: boolean };
  availableBytes: number;
  activeClients: number;
  lowBalance: boolean;
}

export default function ResellerWalletCard() {
  const { t } = useTranslation();
  const [me, setMe] = useState<WalletMe | null>(null);

  useEffect(() => {
    HttpUtil.get<WalletMe>('/panel/api/resellers/me', undefined, { silent: true }).then((msg) => {
      if (msg?.success && msg.obj) setMe(msg.obj);
    });
  }, []);

  if (!me) return null;
  return (
    <Card
      title={
        <>
          <WalletOutlined aria-hidden /> {t('pages.wallet.title')}
        </>
      }
      extra={me.lowBalance ? <Tag color="gold">{t('pages.wallet.lowBalance')}</Tag> : null}
    >
      <Statistic
        title={t('pages.wallet.available')}
        value={me.profile.unlimited ? t('pages.wallet.unlimited') : `${(me.availableBytes / GB).toFixed(2)} GB`}
      />
      <Statistic title={t('pages.wallet.spent')} value={`${(me.profile.spentBytes / GB).toFixed(2)} GB`} />
      <Statistic title={t('pages.wallet.clients')} value={me.activeClients} />
    </Card>
  );
}
