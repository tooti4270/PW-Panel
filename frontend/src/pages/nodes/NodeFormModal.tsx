import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Alert,
  Button,
  Checkbox,
  Col,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Segmented,
  Select,
  Switch,
  message,
} from 'antd';
import { CloudServerOutlined } from '@ant-design/icons';
import { FormProvider, useForm, useWatch } from 'react-hook-form';
import { selectTagRender } from '@/components/form';
import type { NodeRecord } from '@/api/queries/useNodesQuery';
import type { RemoteInboundOption } from '@/api/queries/useNodeMutations';
import type { Msg } from '@/utils';
import { NodeFormSchema, type NodeFormValues, type ProbeResult } from '@/schemas/node';
import { FormField, rhfZodValidate } from '@/components/form/rhf';
import { useOutboundTagGroups } from '@/api/queries/useOutboundTags';
import NodeBundleDialog from './NodeBundleDialog';
import '../management.css';
import './NodeFormModal.css';

type Mode = 'add' | 'edit';

interface NodeFormModalProps {
  open: boolean;
  mode: Mode;
  node: NodeRecord | null;
  testConnection: (payload: Partial<NodeRecord>) => Promise<Msg<ProbeResult>>;
  fetchFingerprint: (payload: Partial<NodeRecord>) => Promise<Msg<string>>;
  fetchInbounds: (payload: Partial<NodeRecord>) => Promise<Msg<RemoteInboundOption[]>>;
  save: (payload: Partial<NodeRecord>) => Promise<Msg<unknown>>;
  onOpenChange: (open: boolean) => void;
}

function defaultValues(): NodeFormValues {
  return {
    id: 0,
    name: '',
    remark: '',
    scheme: 'https',
    address: '',
    port: 2053,
    basePath: '/',
    apiToken: '',
    hasStoredToken: false,
    enable: true,
    allowPrivateAddress: false,
    tlsVerifyMode: 'verify',
    pinnedCertSha256: '',
    inboundSyncMode: 'all',
    inboundTags: [],
    outboundTag: '',
    kind: 'panel',
    agentPort: 23889,
    certFingerprint: '',
    multiplier: 1,
    dataLimit: 0,
    note: '',
    tags: '',
    proxyEnabled: false,
    proxyType: 'socks',
    proxyHost: '',
    proxyPort: 0,
    proxyUser: '',
    proxyPass: '',
    hasStoredProxyPass: false,
  };
}

export default function NodeFormModal({
  open,
  mode,
  node,
  testConnection,
  fetchFingerprint,
  fetchInbounds,
  save,
  onOpenChange,
}: NodeFormModalProps) {
  const { t } = useTranslation();
  const methods = useForm<NodeFormValues>({ defaultValues: defaultValues() });
  const [messageApi, messageContextHolder] = message.useMessage();

  const [submitting, setSubmitting] = useState(false);
  const [testing, setTesting] = useState(false);
  const [fetchingPin, setFetchingPin] = useState(false);
  const [fetchingInbounds, setFetchingInbounds] = useState(false);
  const [inboundOptions, setInboundOptions] = useState<RemoteInboundOption[]>([]);
  const [bundle, setBundle] = useState<{ name: string; text: string } | null>(null);
  const [testResult, setTestResult] = useState<ProbeResult | null>(null);
  const scheme = useWatch({ control: methods.control, name: 'scheme' }) ?? 'https';
  const tlsVerifyMode = useWatch({ control: methods.control, name: 'tlsVerifyMode' }) ?? 'verify';
  const inboundSyncMode = useWatch({ control: methods.control, name: 'inboundSyncMode' }) ?? 'all';
  const kind = useWatch({ control: methods.control, name: 'kind' }) ?? 'panel';
  const proxyEnabled = useWatch({ control: methods.control, name: 'proxyEnabled' }) ?? false;
  const { data: outboundGroups } = useOutboundTagGroups({ excludeBlackhole: true });

  // Outbounds and balancers share one picker (like the panel-outbound selector);
  // when balancers exist they get a labeled group so it's clear the selection
  // routes through a balancer. Empty falls back to the placeholder ("Direct
  // connection") rather than a synthetic option, so it can't read as a second
  // "direct" next to a real freedom outbound.
  const outboundOptions = useMemo<
    (
      | { label: string; value: string }
      | { label: string; options: { label: string; value: string }[] }
    )[]
  >(() => {
    const outOpts = (outboundGroups?.outbounds ?? []).map((tag) => ({ label: tag, value: tag }));
    if (!outboundGroups?.balancers.length) return outOpts;
    return [
      { label: t('pages.xray.Outbounds'), options: outOpts },
      {
        label: t('pages.xray.Balancers'),
        options: outboundGroups.balancers.map((tag) => ({ label: tag, value: tag })),
      },
    ];
  }, [outboundGroups, t]);

  // Reset during render, not in an effect, so the first frame is already clean.
  const [synced, setSynced] = useState<{ mode: string; node: NodeRecord | null } | null>(null);
  if (!open) {
    if (synced) setSynced(null);
  } else if (!synced || synced.mode !== mode || synced.node !== (node ?? null)) {
    setSynced({ mode, node: node ?? null });
    const base = defaultValues();
    const next: NodeFormValues =
      mode === 'edit' && node
        ? {
            ...base,
            ...(node as unknown as Partial<NodeFormValues>),
            id: node.id,
            scheme: (node.scheme as 'http' | 'https') || base.scheme,
            inboundSyncMode: (node.inboundSyncMode as 'all' | 'selected') || base.inboundSyncMode,
            inboundTags: node.inboundTags ?? [],
            apiToken: '',
            hasStoredToken: (node.hasApiToken ?? false) || (node.hasAgentToken ?? false),
            hasStoredProxyPass: node.hasProxyPass ?? false,
            proxyPass: '',
          }
        : base;
    if (next.scheme === 'http') next.tlsVerifyMode = 'skip';
    methods.reset(next);
    setInboundOptions((next.inboundTags || []).map((tag) => ({ tag })));
    setTestResult(null);
  }

  const title = (
    <span className="mgmt-dialog-header">
      <span className="mgmt-dialog-icon">
        <CloudServerOutlined aria-hidden />
      </span>
      <span className="mgmt-dialog-titles">
        <span className="mgmt-dialog-title">
          {mode === 'edit' ? t('pages.nodes.editNode') : t('pages.nodes.addNode')}
        </span>
        {mode === 'edit' && node?.name ? (
          <span className="mgmt-dialog-subtitle">{node.name}</span>
        ) : null}
      </span>
    </span>
  );

  const editingWithToken = mode === 'edit' && Boolean(node?.hasApiToken);

  function buildPayload(values: NodeFormValues): Partial<NodeRecord> {
    const token = values.apiToken.trim();
    const payload: Partial<NodeRecord> = {
      id: values.id || 0,
      name: values.name.trim(),
      remark: values.remark?.trim() || '',
      scheme: values.scheme,
      address: values.address.trim(),
      port: values.port,
      basePath: values.basePath.trim() || '/',
      enable: values.enable,
      allowPrivateAddress: values.allowPrivateAddress,
      tlsVerifyMode: values.tlsVerifyMode,
      pinnedCertSha256: values.tlsVerifyMode === 'pin' ? values.pinnedCertSha256.trim() : '',
      inboundSyncMode: values.inboundSyncMode,
      inboundTags: values.inboundSyncMode === 'selected' ? values.inboundTags : [],
      outboundTag: values.outboundTag || '',
    };
    if (token) payload.apiToken = token;
    if (values.kind === 'agent') {
      // Agent flavour (§3): the address is the agent host, the port is
      // the agent port, and the token above is the agent bearer token.
      payload.kind = 'agent';
      payload.port = values.agentPort;
      payload.agentPort = values.agentPort;
      payload.certFingerprint = (values.certFingerprint ?? '').trim();
      payload.multiplier = values.multiplier ?? 1;
      payload.dataLimit = values.dataLimit ?? 0;
      payload.note = values.note?.trim() || '';
      payload.tags = values.tags?.trim() || '';
      payload.proxyEnabled = values.proxyEnabled ?? false;
      payload.proxyType = values.proxyType ?? 'socks';
      payload.proxyHost = values.proxyHost?.trim() || '';
      payload.proxyPort = values.proxyPort ?? 0;
      payload.proxyUser = values.proxyUser?.trim() || '';
      const pass = (values.proxyPass ?? '').trim();
      if (pass) payload.proxyPass = pass;
      payload.scheme = 'https';
      payload.tlsVerifyMode = 'pin';
      payload.inboundSyncMode = 'all';
      payload.inboundTags = [];
    }
    return payload;
  }

  async function onTest() {
    if (!(await methods.trigger(['name', 'address', 'port']))) return;
    setTesting(true);
    setTestResult(null);
    try {
      const payload = buildPayload(methods.getValues());
      const msg = await testConnection(payload);
      if (msg?.success && msg.obj) {
        if (methods.getValues().kind === 'agent') {
          // The agent test returns the /node/v1/status document
          // (version/coreUp/engines), not a probe result.
          const st = msg.obj as unknown as { version?: string; coreUp?: boolean; engines?: string[] };
          setTestResult({
            status: 'online',
            latencyMs: 0,
            xrayVersion: st.coreUp ? `agent ${st.version ?? ''} · core up` : `agent ${st.version ?? ''} · core DOWN`,
          });
        } else {
          setTestResult(msg.obj);
        }
      } else {
        setTestResult({ status: 'offline', error: msg?.msg || 'unknown error' });
      }
    } finally {
      setTesting(false);
    }
  }

  async function onFetchPin() {
    if (!(await methods.trigger(['name', 'address', 'port']))) return;
    setFetchingPin(true);
    try {
      const payload = buildPayload(methods.getValues());
      const msg = await fetchFingerprint(payload);
      if (msg?.success && msg.obj) {
        methods.setValue('pinnedCertSha256', msg.obj);
        messageApi.success(t('pages.nodes.pinFetched'));
      } else {
        messageApi.error(msg?.msg || t('pages.nodes.pinFetchFailed'));
      }
    } finally {
      setFetchingPin(false);
    }
  }

  async function onFetchInbounds() {
    if (!(await methods.trigger(['name', 'address', 'port', 'apiToken']))) return;
    setFetchingInbounds(true);
    try {
      const msg = await fetchInbounds(buildPayload(methods.getValues()));
      if (msg?.success && Array.isArray(msg.obj)) {
        setInboundOptions(msg.obj);
        messageApi.success(t('pages.nodes.inboundsLoaded', { count: msg.obj.length }));
      } else {
        messageApi.error(msg?.msg || t('pages.nodes.inboundsLoadFailed'));
      }
    } finally {
      setFetchingInbounds(false);
    }
  }

  async function onFinish(values: NodeFormValues) {
    const result = NodeFormSchema.safeParse(values);
    if (!result.success) {
      messageApi.error(t(result.error.issues[0]?.message ?? 'pages.nodes.toasts.fillRequired'));
      return;
    }
    setSubmitting(true);
    try {
      const payload = buildPayload(result.data);
      const test = await testConnection(payload);
      // Agent nodes answer the test with their status document; a
      // successful call is the online proof there.
      const probe =
        result.data.kind === 'agent'
          ? test?.success
            ? { status: 'online', latencyMs: 0 }
            : null
          : test?.success
            ? test.obj
            : null;
      if (!probe || probe.status !== 'online') {
        setTestResult(
          probe ?? { status: 'offline', error: test?.msg || t('pages.nodes.connectionFailed') },
        );
        return;
      }
      setTestResult(probe);
      const msg = await save(payload);
      if (msg?.success) {
        if (mode === 'add') {
          // Rebecca's ceremony: creating a node ends with a bundle dialog.
          // PW generates no certificate, so the bundle is the non-secret
          // connection summary; the token is never included.
          const lines = [
            `name: ${payload.name ?? ''}`,
            `kind: ${payload.kind ?? 'panel'}`,
            `address: ${payload.address ?? ''}`,
            `port: ${payload.port ?? ''}`,
          ];
          if (payload.kind === 'agent') {
            if (payload.certFingerprint) lines.push(`certFingerprint: ${payload.certFingerprint}`);
            if (payload.multiplier) lines.push(`multiplier: ${payload.multiplier}`);
            if (payload.dataLimit) lines.push(`dataLimit: ${payload.dataLimit}`);
          } else {
            lines.push(`scheme: ${payload.scheme ?? 'https'}`);
            lines.push(`basePath: ${payload.basePath ?? '/'}`);
            lines.push(`tlsVerifyMode: ${payload.tlsVerifyMode ?? 'verify'}`);
            if (payload.pinnedCertSha256) lines.push(`pinnedCertSha256: ${payload.pinnedCertSha256}`);
          }
          setBundle({ name: payload.name ?? '', text: `${lines.join('\n')}\n` });
        }
        onOpenChange(false);
      }
    } finally {
      setSubmitting(false);
    }
  }

  function close() {
    if (!submitting) onOpenChange(false);
  }

  return (
    <>
      {messageContextHolder}
      <Modal
        open={open}
        title={title}
        confirmLoading={submitting}
        okText={t('save')}
        cancelText={t('cancel')}
        mask={{ closable: false }}
        width="640px"
        onOk={methods.handleSubmit(onFinish)}
        onCancel={close}
      >
        <FormProvider {...methods}>
          <Form layout="vertical">
            <div className="node-form-section-title">{t('pages.nodes.form.connection')}</div>
            <Row gutter={16}>
              <Col xs={24} md={12}>
                <FormField
                  label={t('pages.nodes.name')}
                  name="name"
                  rules={{ validate: rhfZodValidate(NodeFormSchema.shape.name) }}
                >
                  <Input placeholder={t('pages.nodes.namePlaceholder')} />
                </FormField>
              </Col>
              <Col xs={24} md={12}>
                <FormField label={t('pages.nodes.remark')} name="remark">
                  <Input />
                </FormField>
              </Col>
            </Row>

            <FormField label={t('pages.nodes.kind')} name="kind">
              <Segmented
                block
                options={[
                  { value: 'panel', label: t('pages.nodes.kindPanel') },
                  { value: 'agent', label: t('pages.nodes.kindAgent') },
                ]}
              />
            </FormField>

            {mode === 'add' && (
              <div style={{ marginBottom: 16 }}>
                <Checkbox checked disabled>
                  {t('pages.nodes.form.summaryAfterCreate')}
                </Checkbox>
              </div>
            )}

            {kind === 'agent' ? (
              <Row gutter={16}>
                <Col xs={24} md={16}>
                  <FormField
                    label={t('pages.nodes.address')}
                    name="address"
                    rules={{ validate: rhfZodValidate(NodeFormSchema.shape.address) }}
                  >
                    <Input placeholder={t('pages.nodes.addressPlaceholder')} />
                  </FormField>
                </Col>
                <Col xs={24} md={8}>
                  <FormField label={t('pages.nodes.agentPort')} name="agentPort">
                    <InputNumber min={1} max={65535} style={{ width: '100%' }} />
                  </FormField>
                </Col>
              </Row>
            ) : (
            <Row gutter={16}>
              <Col xs={24} md={6}>
                <FormField
                  label={t('pages.nodes.scheme')}
                  name="scheme"
                  onAfterChange={(value) => {
                    if (value === 'http') methods.setValue('tlsVerifyMode', 'skip');
                  }}
                >
                  <Select
                    options={[
                      { value: 'https', label: 'https' },
                      { value: 'http', label: 'http' },
                    ]}
                  />
                </FormField>
              </Col>
              <Col xs={24} md={12}>
                <FormField
                  label={t('pages.nodes.address')}
                  name="address"
                  rules={{ validate: rhfZodValidate(NodeFormSchema.shape.address) }}
                >
                  <Input placeholder={t('pages.nodes.addressPlaceholder')} />
                </FormField>
              </Col>
              <Col xs={24} md={6}>
                <FormField
                  label={t('pages.nodes.port')}
                  name="port"
                  rules={{ validate: rhfZodValidate(NodeFormSchema.shape.port) }}
                >
                  <InputNumber min={1} max={65535} style={{ width: '100%' }} />
                </FormField>
              </Col>
            </Row>

            )}
            <div className="node-form-section-title">{t('pages.nodes.form.access')}</div>
            <Row gutter={16}>
              <Col xs={24} md={12}>
                <FormField label={t('pages.nodes.basePath')} name="basePath">
                  <Input placeholder="/" />
                </FormField>
              </Col>
              <Col xs={24} md={12}>
                <FormField label={t('pages.nodes.enable')} name="enable" valueProp="checked">
                  <Switch />
                </FormField>
              </Col>
            </Row>

            <FormField
              label={t('pages.nodes.allowPrivateAddress')}
              name="allowPrivateAddress"
              valueProp="checked"
              tooltip={t('pages.nodes.allowPrivateAddressHint')}
            >
              <Switch />
            </FormField>

            {kind !== 'agent' && (
              <>
            <FormField
              label={t('pages.nodes.tlsVerifyMode')}
              name="tlsVerifyMode"
              tooltip={t('pages.nodes.tlsVerifyModeHint')}
            >
              <Select
                disabled={scheme === 'http'}
                options={[
                  { value: 'verify', label: t('pages.nodes.tlsVerify') },
                  { value: 'pin', label: t('pages.nodes.tlsPin') },
                  { value: 'skip', label: t('pages.nodes.tlsSkip') },
                  { value: 'mtls', label: t('pages.nodes.tlsMtls') },
                ]}
              />
            </FormField>

            {tlsVerifyMode === 'skip' && (
              <Alert
                type="warning"
                showIcon
                style={{ marginBottom: 16 }}
                title={t('pages.nodes.tlsSkipWarning')}
              />
            )}

            {tlsVerifyMode === 'mtls' && (
              <Alert
                type="info"
                showIcon
                style={{ marginBottom: 16 }}
                title={t('pages.nodes.mtlsFormHint')}
              />
            )}

            {tlsVerifyMode === 'pin' && (
              <FormField
                label={t('pages.nodes.pinnedCert')}
                name="pinnedCertSha256"
                tooltip={t('pages.nodes.pinnedCertHint')}
              >
                <Input.Search
                  placeholder={t('pages.nodes.pinnedCertPlaceholder')}
                  enterButton={t('pages.nodes.fetchPin')}
                  loading={fetchingPin}
                  onSearch={onFetchPin}
                />
              </FormField>
            )}

              </>
            )}

            <FormField
              label={kind === 'agent' ? t('pages.nodes.agentToken') : t('pages.nodes.apiToken')}
              name="apiToken"
              rules={{ validate: rhfZodValidate(NodeFormSchema.shape.apiToken) }}
              tooltip={t('pages.nodes.apiTokenHint')}
              extra={editingWithToken ? t('pages.nodes.apiTokenKeepHint') : undefined}
            >
              <Input.Password
                placeholder={
                  editingWithToken
                    ? t('pages.nodes.apiTokenKeepHint')
                    : t('pages.nodes.apiTokenPlaceholder')
                }
              />
            </FormField>

            {kind === 'agent' && (
              <>
                <div className="node-form-section-title">{t('pages.nodes.form.agent')}</div>
                <FormField
                  label={t('pages.nodes.certFingerprint')}
                  name="certFingerprint"
                  tooltip={t('pages.nodes.certFingerprintHint')}
                >
                  <Input placeholder="0123456789abcdef..." />
                </FormField>
                <Row gutter={16}>
                  <Col xs={24} md={12}>
                    <FormField label={t('pages.nodes.multiplier')} name="multiplier">
                      <InputNumber min={1} max={100} style={{ width: '100%' }} />
                    </FormField>
                  </Col>
                  <Col xs={24} md={12}>
                    <FormField label={t('pages.nodes.dataLimit')} name="dataLimit">
                      <InputNumber min={0} style={{ width: '100%' }} />
                    </FormField>
                  </Col>
                </Row>
                <Row gutter={16}>
                  <Col xs={24} md={12}>
                    <FormField label={t('pages.nodes.note')} name="note">
                      <Input />
                    </FormField>
                  </Col>
                  <Col xs={24} md={12}>
                    <FormField label={t('pages.nodes.tags')} name="tags">
                      <Input placeholder="eu, gaming" />
                    </FormField>
                  </Col>
                </Row>
                <div className="node-form-section-title">{t('pages.nodes.form.proxy')}</div>
                <FormField
                  label={t('pages.nodes.proxyEnabled')}
                  name="proxyEnabled"
                  valueProp="checked"
                >
                  <Switch />
                </FormField>
                {proxyEnabled && (
                  <>
                    <Row gutter={16}>
                      <Col xs={24} md={8}>
                        <FormField label={t('pages.nodes.proxyType')} name="proxyType">
                          <Select
                            options={[
                              { value: 'socks', label: 'SOCKS5' },
                              { value: 'http', label: 'HTTP' },
                            ]}
                          />
                        </FormField>
                      </Col>
                      <Col xs={24} md={10}>
                        <FormField label={t('pages.nodes.proxyHost')} name="proxyHost">
                          <Input />
                        </FormField>
                      </Col>
                      <Col xs={24} md={6}>
                        <FormField label={t('pages.nodes.proxyPort')} name="proxyPort">
                          <InputNumber min={0} max={65535} style={{ width: '100%' }} />
                        </FormField>
                      </Col>
                    </Row>
                    <Row gutter={16}>
                      <Col xs={24} md={12}>
                        <FormField label={t('pages.nodes.proxyUser')} name="proxyUser">
                          <Input />
                        </FormField>
                      </Col>
                      <Col xs={24} md={12}>
                        <FormField label={t('pages.nodes.proxyPass')} name="proxyPass">
                          <Input.Password />
                        </FormField>
                      </Col>
                    </Row>
                  </>
                )}
              </>
            )}

            {kind !== 'agent' && (
              <>
            <FormField
              label={t('pages.nodes.outboundTag')}
              name="outboundTag"
              tooltip={t('pages.nodes.outboundTagHint')}
              transform={{ input: (v) => (v as string) || undefined }}
            >
              <Select
                allowClear
                showSearch
                placeholder={t('pages.nodes.outboundTagPlaceholder')}
                options={outboundOptions}
              />
            </FormField>

            <FormField
              label={t('pages.nodes.inboundSyncMode')}
              name="inboundSyncMode"
              tooltip={t('pages.nodes.inboundSyncModeHint')}
            >
              <Select
                options={[
                  { value: 'all', label: t('pages.nodes.allInbounds') },
                  { value: 'selected', label: t('pages.nodes.selectedInbounds') },
                ]}
              />
            </FormField>

            {inboundSyncMode === 'selected' && (
              <FormField
                label={t('pages.nodes.inboundTags')}
                name="inboundTags"
                tooltip={t('pages.nodes.inboundTagsHint')}
              >
                <Select
                  mode="multiple"
                  tagRender={selectTagRender}
                  allowClear
                  loading={fetchingInbounds}
                  placeholder={t('pages.nodes.inboundTagsPlaceholder')}
                  popupRender={(menu) => (
                    <>
                      <Button
                        type="text"
                        block
                        loading={fetchingInbounds}
                        onClick={onFetchInbounds}
                      >
                        {t('pages.nodes.loadInbounds')}
                      </Button>
                      {menu}
                    </>
                  )}
                  options={inboundOptions.map((inbound) => ({
                    value: inbound.tag,
                    label: `${inbound.remark || inbound.tag}${inbound.protocol ? ` (${inbound.protocol}:${inbound.port || 0})` : ''}`,
                  }))}
                />
              </FormField>
            )}

              </>
            )}

            <div className="test-row">
              <Button type="default" loading={testing} onClick={onTest}>
                {t('pages.nodes.testConnection')}
              </Button>
              {testResult && (
                <div className="test-result">
                  {testResult.status === 'online' ? (
                    <Alert
                      type="success"
                      showIcon
                      title={t('pages.nodes.connectionOk', { ms: testResult.latencyMs })}
                      description={
                        testResult.xrayVersion ? `Xray ${testResult.xrayVersion}` : undefined
                      }
                    />
                  ) : (
                    <Alert
                      type="error"
                      showIcon
                      title={t('pages.nodes.connectionFailed')}
                      description={testResult.error}
                    />
                  )}
                </div>
              )}
            </div>
          </Form>
        </FormProvider>
      </Modal>
      <NodeBundleDialog
        open={!!bundle}
        name={bundle?.name ?? ''}
        text={bundle?.text ?? ''}
        onClose={() => setBundle(null)}
      />
    </>
  );
}
