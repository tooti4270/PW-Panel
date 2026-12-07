import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useFormContext, useWatch } from 'react-hook-form';
import { Alert, Button, Checkbox, Collapse, Form, Input, InputNumber, Space, Switch } from 'antd';

import { FormField } from '@/components/form/rhf';
import { NativeSelect } from '@/components/form/NativeSelect';
import { HttpUtil } from '@/utils';
import {
  OPENVPN_AEAD_CIPHERS,
  OPENVPN_CBC_CIPHERS,
  OPENVPN_CIPHER_MODES,
  detectOpenvpnCipherMode,
} from '@/schemas/protocols/inbound/openvpn';

// OpenVPN inbound form (2026-12-07). Layout follows Ali's anti-clutter
// law: scenario presets on top, the everyday fields visible, and
// everything an operator rarely touches inside the collapsed
// «تنظیمات پیشرفته» section. Every field carries one plain-language
// help line (FormField `extra`) and writes a settings key the backend
// renderer (service/openvpn.go) actually consumes.

interface OpenVPNCapabilities {
  available: boolean;
  version: string;
  ciphers: string[];
  digests: string[];
  compression: string[];
}

const DNS_PRESETS: { key: string; dns1: string; dns2: string }[] = [
  { key: 'cloudflare', dns1: '1.1.1.1', dns2: '1.0.0.1' },
  { key: 'google', dns1: '8.8.8.8', dns2: '8.8.4.4' },
  { key: 'shecan', dns1: '178.22.122.100', dns2: '185.51.200.2' },
  { key: 'electro', dns1: '78.157.42.100', dns2: '78.157.42.101' },
  { key: 'radargame', dns1: '10.202.10.10', dns2: '10.202.10.11' },
];

const ALL_CIPHERS = [...OPENVPN_AEAD_CIPHERS, ...OPENVPN_CBC_CIPHERS];

interface OpenVPNTestResult {
  ok: boolean;
  stage: string;
  message: string;
  address: string;
  pushedDns: string[];
  redirectGatewayPushed: boolean;
  profileMtu: number;
  suggestedMtu?: number;
  mtuScope?: string;
  logTail: string;
  durationMs: number;
}

export default function OpenvpnFields({
  isEdit,
  inboundId,
}: {
  isEdit: boolean;
  inboundId?: number | null;
}) {
  const { t } = useTranslation();
  const { control, setValue, getValues } = useFormContext();
  const setV = setValue as (name: string, value: unknown) => void;
  const k = (name: string) => t(`pages.inbounds.form.openvpn.${name}`);

  const proto = (useWatch({ control, name: 'settings.proto' }) ?? 'udp') as string;
  const mtu = useWatch({ control, name: 'settings.mtu' }) as number | undefined;
  const ciphers = (useWatch({ control, name: 'settings.ciphers' }) ?? []) as string[];
  const cipherMode = (useWatch({ control, name: 'settings.cipherMode' }) ?? 'custom') as string;
  const compression = (useWatch({ control, name: 'settings.compression' }) ?? '') as string;
  const tlsCryptEnable = (useWatch({ control, name: 'settings.tlsCryptEnable' }) ?? true) as boolean;
  const authDigest = (useWatch({ control, name: 'settings.authDigest' }) ?? 'SHA256') as string;

  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<OpenVPNTestResult | null>(null);
  const runTest = async () => {
    if (!inboundId) return;
    setTesting(true);
    setTestResult(null);
    try {
      const msg = await HttpUtil.post(`/panel/api/inbounds/${inboundId}/openvpn/test`, {});
      if (msg?.success) {
        setTestResult(msg.obj as OpenVPNTestResult);
      } else {
        setTestResult({
          ok: false,
          stage: 'config',
          message: msg?.msg ?? '',
          address: '',
          pushedDns: [],
          redirectGatewayPushed: false,
          profileMtu: 0,
          logTail: '',
          durationMs: 0,
        });
      }
    } finally {
      setTesting(false);
    }
  };

  const [caps, setCaps] = useState<OpenVPNCapabilities | null>(null);
  useEffect(() => {
    let alive = true;
    HttpUtil.get('/panel/api/inbounds/openvpnCapabilities')
      .then((msg) => {
        if (alive && msg?.success) setCaps(msg.obj as OpenVPNCapabilities);
      })
      .catch(() => undefined);
    return () => {
      alive = false;
    };
  }, []);

  const applyPreset = (preset: 'iran' | 'gaming' | 'strict') => {
    if (preset === 'iran') {
      setV('settings.proto', 'udp');
      setV('settings.dns1', '178.22.122.100');
      setV('settings.dns2', '185.51.200.2');
      setV('settings.tlsCryptEnable', true);
      setV('settings.cipherMode', 'new');
      setV('settings.ciphers', OPENVPN_CIPHER_MODES.new);
      setV('settings.compression', '');
      setV('settings.redirectGateway', true);
    } else if (preset === 'gaming') {
      setV('settings.proto', 'udp');
      setV('settings.dns1', '10.202.10.10');
      setV('settings.dns2', '10.202.10.11');
      setV('settings.mtu', 1400);
      setV('settings.cipherMode', 'custom');
      setV('settings.ciphers', ['AES-128-GCM', 'CHACHA20-POLY1305']);
      setV('settings.tlsCryptEnable', true);
      setV('settings.redirectGateway', true);
    } else {
      setV('settings.proto', 'tcp');
      setV('port', 443);
      setV('settings.dns1', '1.1.1.1');
      setV('settings.dns2', '1.0.0.1');
      setV('settings.tlsCryptEnable', true);
      setV('settings.cipherMode', 'new');
      setV('settings.ciphers', OPENVPN_CIPHER_MODES.new);
      setV('settings.redirectGateway', true);
    }
  };

  const applyDnsPreset = (p: (typeof DNS_PRESETS)[number]) => {
    setV('settings.dns1', p.dns1);
    setV('settings.dns2', p.dns2);
  };

  const onCipherModeChange = (mode: string) => {
    setV('settings.cipherMode', mode);
    if (mode !== 'custom') {
      setV('settings.ciphers', OPENVPN_CIPHER_MODES[mode] ?? []);
    }
  };

  const toggleCipher = (cipher: string, on: boolean) => {
    const next = on
      ? ALL_CIPHERS.filter((c) => ciphers.includes(c) || c === cipher)
      : ciphers.filter((c) => c !== cipher);
    setV('settings.ciphers', next);
    setV('settings.cipherMode', detectOpenvpnCipherMode(next));
  };

  // Pre-save warnings, each grounded in a real check: the panel host
  // binary's probed capabilities (compression support), the transport
  // semantics (TCP + oversized MTU stalls), and the stored state
  // (existing clients carry the tls-crypt key in their profiles).
  const warnings: string[] = [];
  if (proto === 'tcp' && typeof mtu === 'number' && mtu > 1400) {
    warnings.push(k('warnTcpMtu'));
  }
  if (compression && caps?.available && !caps.compression.includes(compression)) {
    warnings.push(k('warnCompressionUnsupported'));
  }
  const hasLegacyCipher = ciphers.some((c) => !(OPENVPN_AEAD_CIPHERS as readonly string[]).includes(c));
  const digestOptions = ['SHA256', 'SHA384', 'SHA512', 'SHA224', 'SHA1'].filter(
    (d) => !caps?.available || caps.digests.includes(d),
  );

  const cipherCheckboxGroup = (list: readonly string[]) => (
    <Space wrap size={[16, 6]}>
      {list.map((c) => (
        <Checkbox
          key={c}
          checked={ciphers.includes(c)}
          onChange={(e) => toggleCipher(c, e.target.checked)}
        >
          {c}
        </Checkbox>
      ))}
    </Space>
  );

  const advanced = (
    <>
      <FormField name={['settings', 'cipherMode']} label={k('cipherMode')} extra={k('cipherModeHelp')}>
        <NativeSelect
          value={cipherMode}
          onChange={onCipherModeChange}
          options={[
            { value: 'new', label: k('cipherModeNew') },
            { value: 'all', label: k('cipherModeAll') },
            { value: 'old', label: k('cipherModeOld') },
            { value: 'custom', label: k('cipherModeCustom') },
          ]}
        />
      </FormField>
      <Form.Item label={k('ciphersAead')}>
        {cipherCheckboxGroup(OPENVPN_AEAD_CIPHERS)}
      </Form.Item>
      <Form.Item label={k('ciphersCbc')} extra={k('ciphersHelp')}>
        {cipherCheckboxGroup(OPENVPN_CBC_CIPHERS)}
      </Form.Item>
      {hasLegacyCipher && (
        <Alert type="warning" showIcon title={k('warnLegacyCipher')} style={{ marginBottom: 12 }} />
      )}
      {ciphers.length === 0 && (
        <Alert type="warning" showIcon title={k('warnNoCipher')} style={{ marginBottom: 12 }} />
      )}
      <FormField name={['settings', 'authDigest']} label={k('authDigest')} extra={k('authDigestHelp')}>
        <NativeSelect
          options={digestOptions.map((d) => ({ value: d, label: d }))}
          value={authDigest}
        />
      </FormField>
      <FormField name={['settings', 'compression']} label={k('compression')} extra={k('compressionHelp')}>
        <NativeSelect
          options={[
            { value: '', label: k('compressionOff') },
            { value: 'lz4-v2', label: 'LZ4 v2' },
            { value: 'lz4', label: 'LZ4' },
            { value: 'lzo', label: 'LZO' },
          ]}
        />
      </FormField>
      {compression !== '' && (
        <Alert type="warning" showIcon title={k('warnCompression')} style={{ marginBottom: 12 }} />
      )}
      <FormField
        name={['settings', 'tlsCryptEnable']}
        label={k('tlsCrypt')}
        valueProp="checked"
        extra={k('tlsCryptHelp')}
      >
        <Switch />
      </FormField>
      {isEdit && !tlsCryptEnable && (
        <Alert type="warning" showIcon title={k('warnTlsCryptOff')} style={{ marginBottom: 12 }} />
      )}
      <FormField
        name={['settings', 'clientToClient']}
        label={k('clientToClient')}
        valueProp="checked"
        extra={k('clientToClientHelp')}
      >
        <Switch />
      </FormField>
      <FormField name={['settings', 'keepalivePing']} label={k('keepalivePing')} extra={k('keepaliveHelp')}>
        <InputNumber min={0} max={3600} placeholder="10" />
      </FormField>
      <FormField name={['settings', 'keepaliveRestart']} label={k('keepaliveRestart')}>
        <InputNumber min={0} max={86400} placeholder="60" />
      </FormField>
      <FormField name={['settings', 'renegSec']} label={k('renegSec')} extra={k('renegSecHelp')}>
        <InputNumber min={0} max={86400} placeholder="3600" />
      </FormField>
      <FormField name={['settings', 'speedNormalMbps']} label={k('speedNormal')} extra={k('speedHelp')}>
        <InputNumber min={0} placeholder="0" />
      </FormField>
      <FormField name={['settings', 'speedEmergencyMbps']} label={k('speedEmergency')}>
        <InputNumber min={0} placeholder="0" />
      </FormField>
      <FormField name={['settings', 'hookBaseUrl']} label={k('hookBaseUrl')} extra={k('hookBaseUrlHelp')}>
        <Input placeholder="https://panel.example.com/panel" />
      </FormField>
      <Alert type="info" showIcon title={k('materialNote')} />
    </>
  );

  return (
    <>
      <Form.Item label={k('presets')}>
        <Space wrap>
          <Button onClick={() => applyPreset('iran')}>{k('presetIran')}</Button>
          <Button onClick={() => applyPreset('gaming')}>{k('presetGaming')}</Button>
          <Button onClick={() => applyPreset('strict')}>{k('presetStrict')}</Button>
        </Space>
      </Form.Item>

      <FormField name={['settings', 'proto']} label={k('proto')} extra={k('protoHelp')}>
        <NativeSelect
          options={[
            { value: 'udp', label: 'UDP' },
            { value: 'tcp', label: 'TCP' },
          ]}
        />
      </FormField>

      <FormField name={['settings', 'network']} label={k('network')} extra={k('networkHelp')}>
        <Input placeholder="10.80.0.0" />
      </FormField>

      <FormField name={['settings', 'friendlyName']} label={k('friendlyName')} extra={k('friendlyNameHelp')}>
        <Input placeholder={k('friendlyNamePh')} />
      </FormField>

      <Form.Item label={k('dnsPresets')}>
        <Space wrap>
          {DNS_PRESETS.map((p) => (
            <Button key={p.key} size="small" onClick={() => applyDnsPreset(p)}>
              {k(`dnsPreset.${p.key}`)}
            </Button>
          ))}
        </Space>
      </Form.Item>
      <FormField name={['settings', 'dns1']} label={k('dns1')} extra={k('dnsHelp')}>
        <Input placeholder="1.1.1.1" />
      </FormField>
      <FormField name={['settings', 'dns2']} label={k('dns2')}>
        <Input placeholder="8.8.8.8" />
      </FormField>

      <FormField name={['settings', 'mtu']} label="MTU" extra={k('mtuHelp')}>
        <InputNumber min={576} max={9000} placeholder="1500" style={{ width: '100%' }} />
      </FormField>
      {proto === 'tcp' && typeof mtu === 'number' && mtu > 1400 && (
        <Alert type="warning" showIcon title={k('warnTcpMtu')} style={{ marginBottom: 12 }} />
      )}

      <FormField
        name={['settings', 'redirectGateway']}
        label={k('redirectGateway')}
        valueProp="checked"
        extra={k('redirectGatewayHelp')}
      >
        <Switch />
      </FormField>

      <Collapse
        ghost
        items={[
          {
            key: 'advanced',
            label: k('advanced'),
            children: advanced,
          },
        ]}
      />
      {warnings.length > 0 && (
        <div style={{ marginTop: 12 }}>
          {warnings.map((w) => (
            <Alert key={w} type="warning" showIcon title={w} style={{ marginBottom: 8 }} />
          ))}
        </div>
      )}
      {isEdit && inboundId != null && (
        <div style={{ marginTop: 16 }}>
          <Space wrap>
            <Button loading={testing} onClick={runTest}>
              {k('testConnection')}
            </Button>
          </Space>
          <div style={{ marginTop: 6, opacity: 0.75, fontSize: 12 }}>{k('testHint')}</div>
          {testResult && (
            <div style={{ marginTop: 10 }}>
              <Alert
                type={testResult.ok ? 'success' : 'error'}
                showIcon
                title={testResult.ok ? k('testOkTitle') : k('testFailTitle')}
                description={
                  <div style={{ fontSize: 12, lineHeight: 1.9 }}>
                    {!testResult.ok && (
                      <div>
                        {testResult.stage === 'config'
                          ? k('testStageConfig')
                          : testResult.stage === 'auth'
                            ? k('testStageAuth')
                            : k('testStageConnect')}
                        {testResult.message ? ` — ${testResult.message}` : ''}
                      </div>
                    )}
                    {testResult.address && (
                      <div>
                        {k('testAddress')}: {testResult.address}
                      </div>
                    )}
                    {testResult.ok && (
                      <>
                        <div>
                          {k('testPushedDns')}:{' '}
                          {testResult.pushedDns.length > 0 ? testResult.pushedDns.join(', ') : '—'}
                        </div>
                        <div>
                          {k('testRedirect')}: {testResult.redirectGatewayPushed ? k('testYes') : k('testNo')}
                        </div>
                        <div>
                          {k('testProfileMtu')}: {testResult.profileMtu > 0 ? testResult.profileMtu : '—'}
                        </div>
                        {testResult.mtuScope === 'external' && testResult.suggestedMtu ? (
                          <div>{t('pages.inbounds.form.openvpn.testSuggestedMtu', { mtu: testResult.suggestedMtu })}</div>
                        ) : testResult.mtuScope === 'loopback' ? (
                          <div>{k('testMtuLoopback')}</div>
                        ) : testResult.mtuScope === 'unavailable' ? (
                          <div>{k('testMtuUnavailable')}</div>
                        ) : null}
                      </>
                    )}
                  </div>
                }
              />
              {testResult.logTail && (
                <Collapse
                  ghost
                  items={[
                    {
                      key: 'log',
                      label: k('testLog'),
                      children: (
                        <pre
                          style={{
                            maxHeight: 220,
                            overflow: 'auto',
                            fontSize: 11,
                            whiteSpace: 'pre-wrap',
                            margin: 0,
                          }}
                        >
                          {testResult.logTail}
                        </pre>
                      ),
                    },
                  ]}
                />
              )}
            </div>
          )}
        </div>
      )}
      {/* Keep RHF aware of the port the strict preset writes. */}
      <span hidden>{getValues('port') as number}</span>
    </>
  );
}
