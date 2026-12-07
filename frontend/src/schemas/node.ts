import { z } from 'zod';

export const NodeRecordSchema = z
  .object({
    id: z.number(),
    name: z.string().optional(),
    remark: z.string().optional(),
    scheme: z.string().optional(),
    address: z.string().optional(),
    port: z.number().optional(),
    basePath: z.string().optional(),
    apiToken: z.string().optional(),
    hasApiToken: z.boolean().optional(),
    enable: z.boolean().optional(),
    status: z.string().optional(),
    latencyMs: z.number().optional(),
    cpuPct: z.number().optional(),
    memPct: z.number().optional(),
    // Byte counts behind memPct (panel-kind nodes only; absent/0 for agents).
    memUsed: z.number().optional(),
    memTotal: z.number().optional(),
    // Derived quota state: true when dataLimit > 0 and usedTraffic reached it.
    limited: z.boolean().optional(),
    netDown: z.number().optional(),
    heartbeatAgeMillis: z.number().nonnegative().optional(),
    netUp: z.number().optional(),
    xrayVersion: z.string().optional(),
    panelVersion: z.string().optional(),
    uptimeSecs: z.number().optional(),
    unavailableMetrics: z.array(z.string()).optional(),
    inboundCount: z.number().optional(),
    clientCount: z.number().optional(),
    onlineCount: z.number().optional(),
    // Clients online on the node itself, including inbounds this panel does not sync.
    onlineTotalCount: z.number().optional(),
    activeCount: z.number().optional(),
    disabledCount: z.number().optional(),
    depletedCount: z.number().optional(),
    lastHeartbeat: z.number().optional(),
    lastError: z.string().optional(),
    // Xray state captured from the remote node's own /panel/api/server/status.
    // Lets the nodes list show a distinct indicator when the panel API is reachable
    // (status=online) but the Xray core on that node has failed.
    xrayState: z.string().optional(),
    xrayError: z.string().optional(),
    allowPrivateAddress: z.boolean().optional(),
    tlsVerifyMode: z.enum(['verify', 'skip', 'pin', 'mtls']).optional(),
    pinnedCertSha256: z.string().optional(),
    inboundSyncMode: z.enum(['all', 'selected']).optional(),
    // Backend serializes a nil []string as null for nodes saved before #5178.
    inboundTags: z.array(z.string()).nullish(),
    outboundTag: z.string().optional(),
    // Multi-hop node tree (#4983): a node's stable GUID, its parent's GUID, and
    // whether it's a read-only transitive sub-node surfaced from a downstream node.
    guid: z.string().optional(),
    parentGuid: z.string().optional(),
    transitive: z.boolean().optional(),
    // Agent flavour (§3): kind is "panel" for a full remote panel or
    // "agent" for a pw-panel-node agent; the rest are agent-only fields.
    kind: z.string().optional(),
    host: z.string().optional(),
    agentPort: z.number().optional(),
    hasAgentToken: z.boolean().optional(),
    certFingerprint: z.string().optional(),
    multiplier: z.number().optional(),
    dataLimit: z.number().optional(),
    usedTraffic: z.number().optional(),
    // Directional split of usedTraffic (agent-reported up/down).
    usedUp: z.number().optional(),
    usedDown: z.number().optional(),
    tags: z.string().optional(),
    proxyEnabled: z.boolean().optional(),
    proxyType: z.string().optional(),
    proxyHost: z.string().optional(),
    proxyPort: z.number().optional(),
    proxyUser: z.string().optional(),
    hasProxyPass: z.boolean().optional(),
    agentVersion: z.string().optional(),
    coreUp: z.boolean().optional(),
    agentEngines: z.string().optional(),
    agentConfigHash: z.string().optional(),
    agentLastSeen: z.number().optional(),
  })
  .loose();

export const NodeListSchema = z.array(NodeRecordSchema);

export const ProbeResultSchema = z
  .object({
    status: z.string(),
    unavailableMetrics: z.array(z.string()).optional(),
    latencyMs: z.number().optional(),
    xrayVersion: z.string().optional(),
    error: z.string().optional(),
    // Present on successful probe; used to surface "connected to panel, but xray failed on node".
    xrayState: z.string().optional(),
    xrayError: z.string().optional(),
  })
  .loose();

export const NodeFormSchema = z
  .object({
    id: z.number().optional(),
    name: z.string().trim().min(1, 'pages.nodes.toasts.fillRequired'),
    remark: z.string().optional(),
    scheme: z.enum(['http', 'https']),
    address: z.string().trim().min(1, 'pages.nodes.toasts.fillRequired'),
    port: z.number().int().min(1).max(65535),
    basePath: z.string(),
    // mTLS nodes authenticate via the client certificate, so the token is optional
    // there; every other verify mode still requires one (matches remote.do()).
    apiToken: z.string().trim(),
    hasStoredToken: z.boolean().optional().default(false),
    enable: z.boolean(),
    allowPrivateAddress: z.boolean(),
    tlsVerifyMode: z.enum(['verify', 'skip', 'pin', 'mtls']),
    pinnedCertSha256: z.string().optional().default(''),
    inboundSyncMode: z.enum(['all', 'selected']).optional().default('all'),
    // Unmounted when sync mode is "all" (absent from antd onFinish values) and
    // serialized as null by the backend for a nil slice — tolerate both.
    inboundTags: z
      .array(z.string())
      .nullish()
      .transform((tags) => tags ?? []),
    outboundTag: z.string().optional(),
    // Agent flavour (§3) form fields; only sent when kind is "agent".
    kind: z.enum(['panel', 'agent']).optional().default('panel'),
    agentPort: z.number().int().min(1).max(65535).optional().default(23889),
    certFingerprint: z.string().optional().default(''),
    multiplier: z.number().int().min(1).max(100).optional().default(1),
    dataLimit: z.number().int().min(0).optional().default(0),
    tags: z.string().optional().default(''),
    proxyEnabled: z.boolean().optional().default(false),
    proxyType: z.enum(['socks', 'http']).optional().default('socks'),
    proxyHost: z.string().optional().default(''),
    proxyPort: z.number().int().min(0).max(65535).optional().default(0),
    proxyUser: z.string().optional().default(''),
    proxyPass: z.string().optional().default(''),
    hasStoredProxyPass: z.boolean().optional().default(false),
  })
  .superRefine((val, ctx) => {
    if (val.kind === 'agent') {
      if (!/^([0-9a-fA-F]{2}:?){32}$/.test((val.certFingerprint ?? '').replace(/\s/g, ''))) {
        ctx.addIssue({
          code: 'custom',
          path: ['certFingerprint'],
          message: 'pages.nodes.toasts.fillRequired',
        });
      }
      return;
    }
    if (val.tlsVerifyMode !== 'mtls' && val.apiToken.length === 0 && !val.hasStoredToken) {
      ctx.addIssue({
        code: 'custom',
        path: ['apiToken'],
        message: 'pages.nodes.toasts.fillRequired',
      });
    }
  });

export type NodeRecord = z.infer<typeof NodeRecordSchema>;
export type ProbeResult = z.infer<typeof ProbeResultSchema>;
export type NodeFormValues = z.infer<typeof NodeFormSchema>;
