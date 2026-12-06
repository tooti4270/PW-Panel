import { useTranslation } from 'react-i18next';
import { Alert, Input, InputNumber } from 'antd';

import { FormField } from '@/components/form/rhf';
import { NativeSelect } from '@/components/form/NativeSelect';
import AccountsList from './accounts-list';

// §10 form sections for the §4/§5 protocols (shadowtls, snell, mieru,
// trusttunnel, anytls, naive). The fields are the settings-JSON fields
// the backend renderers consume; per-client credentials (password,
// shadowTlsPassword, snellUserkey) ride the accounts list like every
// other protocol. Saving an inbound whose engine component is not
// installed fails on the server with the §4 bilingual gate error,
// which the modal surfaces as the save error.
export default function SidecarFields({ protocol }: { protocol: string }) {
  const { t } = useTranslation();
  const k = (name: string) => t(`pages.inbounds.sidecar.${name}`);
  return (
    <>
      <AccountsList />
      {protocol === 'shadowtls' && (
        <>
          <FormField name={['settings', 'handshakeServer']} label={k('handshakeServer')}>
            <Input placeholder="www.microsoft.com" />
          </FormField>
          <FormField name={['settings', 'handshakePort']} label={k('handshakePort')}>
            <InputNumber min={1} max={65535} />
          </FormField>
          <FormField name={['settings', 'handshakePassword']} label={k('handshakePassword')}>
            <Input.Password />
          </FormField>
          <FormField name={['settings', 'method']} label={k('detourMethod')}>
            <Input placeholder="2022-blake3-aes-128-gcm" />
          </FormField>
          <FormField name={['settings', 'detourPassword']} label={k('detourPassword')}>
            <Input.Password />
          </FormField>
        </>
      )}
      {protocol === 'snell' && (
        <>
          <FormField name={['settings', 'psk']} label={k('psk')}>
            <Input.Password />
          </FormField>
          <FormField name={['settings', 'obfsMode']} label={k('obfsMode')}>
            <NativeSelect
              options={[
                { value: '', label: k('obfsNone') },
                { value: 'http', label: 'http' },
                { value: 'tls', label: 'tls' },
              ]}
            />
          </FormField>
        </>
      )}
      {protocol === 'mieru' && (
        <FormField name={['settings', 'transport']} label={k('transport')}>
          <NativeSelect
            options={[
              { value: 'tcp', label: 'TCP' },
              { value: 'udp', label: 'UDP' },
              { value: 'tcp+udp', label: 'TCP + UDP' },
            ]}
          />
        </FormField>
      )}
      {protocol === 'trusttunnel' && (
        <FormField name={['settings', 'hostname']} label={k('hostname')} tooltip={k('hostnameHelp')}>
          <Input placeholder="localhost" />
        </FormField>
      )}
      {protocol === 'anytls' && (
        <Alert type="info" showIcon title={k('anytlsTlsNote')} style={{ marginBottom: 12 }} />
      )}
      {protocol === 'naive' && (
        <Alert type="info" showIcon title={k('naiveTlsNote')} style={{ marginBottom: 12 }} />
      )}
    </>
  );
}
