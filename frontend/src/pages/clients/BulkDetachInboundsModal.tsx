import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Alert, Modal, Select, Typography, message } from 'antd';

import { SelectAllClearButtons, selectTagRender } from '@/components/form';
import { useGroupCatalog, groupSelectOptions } from '@/hooks/useGroupCatalog';
import type { BulkDetachResult } from '@/schemas/client';

interface BulkDetachInboundsModalProps {
  open: boolean;
  count: number;
  // The groups at least one selected client belongs to; detach options
  // are limited to these when provided.
  availableGroupIds?: number[];
  onOpenChange: (open: boolean) => void;
  onSubmit: (groupIds: number[]) => Promise<BulkDetachResult | null>;
}

// Group model: bulk detach removes inbound GROUPS from the selected
// clients; their inbounds follow the groups they keep.
export default function BulkDetachInboundsModal({
  open,
  count,
  availableGroupIds,
  onOpenChange,
  onSubmit,
}: BulkDetachInboundsModalProps) {
  const { t } = useTranslation();
  const [messageApi, messageContextHolder] = message.useMessage();
  const [targetIds, setTargetIds] = useState<number[]>([]);
  const [submitting, setSubmitting] = useState(false);

  // React resets this during render rather than in an effect so the modal's
  // first open frame already shows cleared fields.
  const [wasOpen, setWasOpen] = useState(false);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) setTargetIds([]);
  }

  const catalog = useGroupCatalog(open);
  const targetOptions = useMemo(() => {
    const all = groupSelectOptions(catalog);
    if (!availableGroupIds) return all;
    const allowed = new Set(availableGroupIds);
    return all.filter((o) => allowed.has(o.value));
  }, [catalog, availableGroupIds]);

  async function submit() {
    if (targetIds.length === 0 || count === 0) return;
    setSubmitting(true);
    try {
      const result = await onSubmit(targetIds);
      if (!result) return;
      const detached = result.detached?.length ?? 0;
      const skipped = result.skipped?.length ?? 0;
      const errors = result.errors?.length ?? 0;
      if (errors > 0) {
        messageApi.warning(
          t('pages.clients.detachFromInboundsResultMixed', { detached, skipped, errors }),
        );
      } else {
        messageApi.success(t('pages.clients.detachFromInboundsResult', { detached, skipped }));
      }
      onOpenChange(false);
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <>
      {messageContextHolder}
      <Modal
        open={open}
        title={t('pages.clients.detachFromGroupsTitle', { count })}
        okText={t('pages.clients.detach')}
        cancelText={t('cancel')}
        okButtonProps={{ danger: true, disabled: targetIds.length === 0, loading: submitting }}
        onCancel={() => onOpenChange(false)}
        onOk={submit}
        destroyOnHidden
      >
        <Typography.Paragraph type="secondary">
          {t('pages.clients.detachFromGroupsDesc', { count })}
        </Typography.Paragraph>
        {targetOptions.length === 0 ? (
          <Alert type="info" showIcon title={t('pages.clients.detachFromGroupsNoTargets')} />
        ) : (
          <>
            <SelectAllClearButtons
              options={targetOptions}
              value={targetIds}
              onChange={setTargetIds}
            />
            <Select
              mode="multiple"
              tagRender={selectTagRender}
              style={{ width: '100%' }}
              value={targetIds}
              onChange={setTargetIds}
              options={targetOptions}
              placeholder={t('pages.clients.detachFromGroupsTargets')}
              aria-label={t('pages.clients.detachFromGroupsTargets')}
              showSearch={{ optionFilterProp: 'label' }}
              autoFocus
            />
          </>
        )}
      </Modal>
    </>
  );
}
