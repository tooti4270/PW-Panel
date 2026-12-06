import { z } from 'zod';

// §10 form schemas for the §4/§5 sidecar + daemon protocols
// (shadowtls, snell, mieru, trusttunnel, anytls, naive). These were
// API/migration-only until this section: the fields below are exactly
// the settings-JSON fields the backend renderers consume
// (internal/web/service/singbox.go + daemons.go), plus the per-client
// credential fields those renderers read (password for all,
// shadowTlsPassword for shadowtls, snellUserkey for snell).

export const SidecarClientSchema = z.object({
  email: z.string().min(1),
  password: z.string().default(''),
  shadowTlsPassword: z.string().optional().default(''),
  snellUserkey: z.string().optional().default(''),
  limitIp: z.number().int().min(0).default(0),
  totalGB: z.number().int().min(0).default(0),
  expiryTime: z.number().int().default(0),
  enable: z.boolean().default(true),
  tgId: z
    .union([z.number(), z.string()])
    .transform((v) => Number(v) || 0)
    .default(0),
  subId: z.string().default(''),
  comment: z.string().default(''),
  reset: z.number().int().min(0).default(0),
  speedLimitDown: z.number().int().min(0).optional().default(0),
  speedLimitUp: z.number().int().min(0).optional().default(0),
  created_at: z.number().int().optional(),
  updated_at: z.number().int().optional(),
});
export type SidecarClient = z.infer<typeof SidecarClientSchema>;

const clients = z.array(SidecarClientSchema).default([]);

export const ShadowtlsInboundSettingsSchema = z.object({
  // sing-box shadowtls: handshake = the camouflage origin every
  // connection is relayed to until authenticated.
  handshakeServer: z.string().default(''),
  handshakePort: z.number().int().min(0).max(65535).default(443),
  handshakePassword: z.string().default(''),
  // The detour shadowsocks method + its server password (2022 methods).
  method: z.string().default('2022-blake3-aes-128-gcm'),
  detourPassword: z.string().default(''),
  clients,
});
export type ShadowtlsInboundSettings = z.infer<typeof ShadowtlsInboundSettingsSchema>;

export const SnellInboundSettingsSchema = z.object({
  psk: z.string().default(''),
  obfsMode: z.enum(['', 'http', 'tls']).default(''),
  clients,
});
export type SnellInboundSettings = z.infer<typeof SnellInboundSettingsSchema>;

export const MieruInboundSettingsSchema = z.object({
  transport: z.enum(['tcp', 'udp', 'tcp+udp']).default('tcp'),
  clients,
});
export type MieruInboundSettings = z.infer<typeof MieruInboundSettingsSchema>;

export const TrusttunnelInboundSettingsSchema = z.object({
  // TLS hostname (SNI / cert name). Empty = derive from listen, else localhost.
  hostname: z.string().default(''),
  clients,
});
export type TrusttunnelInboundSettings = z.infer<typeof TrusttunnelInboundSettingsSchema>;

export const AnytlsInboundSettingsSchema = z.object({
  paddingScheme: z.array(z.string()).default([]),
  clients,
});
export type AnytlsInboundSettings = z.infer<typeof AnytlsInboundSettingsSchema>;

export const NaiveInboundSettingsSchema = z.object({
  clients,
});
export type NaiveInboundSettings = z.infer<typeof NaiveInboundSettingsSchema>;
