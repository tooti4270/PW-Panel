import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Collapse, Modal, Tag, Tooltip } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';

import { HttpUtil } from '@/utils';
import { activateOnKey } from '@/utils/a11y';
import type { Status } from '@/models/status';
import './VersionModal.css';

interface BusyEvent {
  busy: boolean;
  tip?: string;
}

interface VersionModalProps {
  open: boolean;
  status: Status;
  onClose: () => void;
  onBusy: (e: BusyEvent) => void;
}

const GEOFILES = [
  'geosite.dat',
  'geoip.dat',
  'geosite_IR.dat',
  'geoip_IR.dat',
  'geosite_RU.dat',
  'geoip_RU.dat',
];

// The stock-Xray version selector used to live here, but its backend
// (UpdateXray) is deliberately gated — every switch attempt errored —
// and un-gating it would replace the patched dual core and break the
// sidecar protocols. The section was removed in the wave-1 sweep; the
// supported core switch is the pinned two-core switch on the Core
// Settings page. The geodata editor moved to the Xray page's Basics
// tab, next to the template it edits.
export default function VersionModal({ open, onClose, onBusy }: VersionModalProps) {
  const { t } = useTranslation();
  const [modal, modalContextHolder] = Modal.useModal();
  const [activeKey, setActiveKey] = useState<string | string[]>('geofiles');

  function updateGeofile(fileName: string) {
    const isSingle = !!fileName;
    modal.confirm({
      title: t('pages.index.geofileUpdateDialog'),
      content: isSingle
        ? t('pages.index.geofileUpdateDialogDesc').replace('#filename#', fileName)
        : t('pages.index.geofilesUpdateDialogDesc'),
      okText: t('confirm'),
      cancelText: t('cancel'),
      onOk: async () => {
        onClose();
        onBusy({ busy: true, tip: t('pages.index.dontRefresh') });
        const url = isSingle
          ? `/panel/api/server/updateGeofile/${fileName}`
          : '/panel/api/server/updateGeofile';
        try {
          await HttpUtil.post(url);
        } finally {
          onBusy({ busy: false });
        }
      },
    });
  }

  return (
    <Modal open={open} title={t('pages.index.xrayUpdates')} footer={null} onCancel={onClose}>
      {modalContextHolder}
      <Collapse
        accordion
        activeKey={activeKey}
        onChange={setActiveKey}
        items={[
          {
            key: 'geofiles',
            label: 'Geofiles',
            children: (
              <>
                <div className="version-list">
                  {GEOFILES.map((file, index) => (
                    <div key={file} className="version-list-item">
                      <Tag color={index % 2 === 0 ? 'purple' : 'green'}>{file}</Tag>
                      <Tooltip title={t('update')}>
                        <ReloadOutlined
                          className="reload-icon"
                          role="button"
                          tabIndex={0}
                          aria-label={t('update')}
                          onClick={() => updateGeofile(file)}
                          onKeyDown={activateOnKey(() => updateGeofile(file))}
                        />
                      </Tooltip>
                    </div>
                  ))}
                </div>
                <div className="actions-row">
                  <Button onClick={() => updateGeofile('')}>
                    {t('pages.index.geofilesUpdateAll')}
                  </Button>
                </div>
              </>
            ),
          },
        ]}
      />
    </Modal>
  );
}
