import { Button, Tag } from 'antd';
import { CopyOutlined, DownloadOutlined } from '@ant-design/icons';
import { useTranslation } from 'react-i18next';

// One .ovpn download entry from window.__SUB_PAGE_DATA__.openvpnDownloads:
// the dedicated endpoint that serves the file for one OpenVPN inbound.
export interface OpenVPNDownload {
  inboundId: number;
  remark: string;
  url: string;
}

interface SubOpenVPNTabProps {
  downloads: OpenVPNDownload[];
  onCopy: (value: string, toast?: string) => void;
}

// The OpenVPN tab on the subscription page. OpenVPN inbounds have no link
// lines (their artefact is a file, not a subscription link), so without
// this tab an OpenVPN-only subscription shows the user nothing to
// download. The endpoint sets Content-Disposition: attachment, so the
// button downloads the .ovpn file.
export default function SubOpenVPNTab({ downloads, onCopy }: SubOpenVPNTabProps) {
  const { t } = useTranslation();

  return (
    <div className="sub-rows">
      {downloads.map((d) => {
        const title = d.remark || `OpenVPN ${d.inboundId}`;
        return (
          <div className="sub-row" key={d.inboundId}>
            <Tag className="sub-row-tag">OPENVPN</Tag>
            <span className="sub-row-title" dir="auto" title={title}>
              {title}
            </span>
            <div className="sub-row-actions">
              <Button
                icon={<CopyOutlined aria-hidden />}
                onClick={() => onCopy(d.url)}
                aria-label={t('copy')}
                title={t('copy')}
              />
              <Button type="primary" icon={<DownloadOutlined aria-hidden />} href={d.url}>
                {t('subscription.openvpnDownload')}
              </Button>
            </div>
          </div>
        );
      })}
    </div>
  );
}
