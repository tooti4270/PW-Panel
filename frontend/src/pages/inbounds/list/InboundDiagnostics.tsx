import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { Tag, Tooltip } from 'antd';

import { formatInboundValidation } from '../form/formatValidationError';
import { inboundDiagnostic } from './helpers';
import type { DBInboundRecord } from './types';

// Rebecca-style diagnostics under the remark: a red "broken" badge plus the
// validation_error text, or — only when not broken — the yellow
// compatibility_warning. Full text rides the tooltip, the cell clamps to
// two lines (see InboundList.css). Colors come from antd theme tokens only.
export function InboundDiagnostics({ record }: { record: DBInboundRecord }) {
  const { t } = useTranslation();
  const diag = useMemo(() => inboundDiagnostic(record), [record]);
  if (!diag) return null;

  if (diag.kind === 'plainWarning') {
    const text = t('pages.inbounds.diagnostics.plainPublicTransport');
    return (
      <Tooltip title={text}>
        <span className="inbound-diagnostics__warning">{text}</span>
      </Tooltip>
    );
  }

  const text =
    diag.kind === 'invalidJson'
      ? t('pages.inbounds.diagnostics.invalidJson', { field: diag.field })
      : diag.kind === 'unknownProtocol'
        ? t('pages.inbounds.diagnostics.unknownProtocol', { protocol: diag.protocol })
        : formatInboundValidation(diag.issues, diag.values, t);
  return (
    <Tooltip title={text}>
      <span className="inbound-diagnostics">
        <Tag color="red" style={{ margin: 0 }}>
          {t('pages.inbounds.diagnostics.broken')}
        </Tag>
        <span className="inbound-diagnostics__error">{text}</span>
      </span>
    </Tooltip>
  );
}
