import { z } from 'zod';

// AntD InputNumber emits null (not undefined) when the user clears it,
// and the form store hands that null straight to safeParse on submit —
// a bare .optional() would reject it and block the save.
const optionalClearedInt = (schema: z.ZodNumber) =>
  z.preprocess((v) => (v == null ? undefined : v), schema.optional());

// OpenVPN inbound settings. This is a LOOSE object on purpose: the
// settings blob also carries panel-owned keys the form must never
// drop on save (hookBaseUrl for node inbounds, the per-inbound speed
// overrides, the legacy emergency-window pair). Zod's default object
// behaviour strips unknown keys, which would silently delete them the
// first time anyone edited an OpenVPN inbound — so unknown keys ride
// through untouched.
export const OpenvpnInboundSettingsSchema = z.looseObject({
  proto: z.enum(['udp', 'tcp']).default('udp'),
  network: z.string().default(''),
  dns1: z.string().default('1.1.1.1'),
  dns2: z.string().default('8.8.8.8'),
  mtu: optionalClearedInt(z.number().int().min(576).max(9000)),
  cipherMode: z.enum(['new', 'all', 'old', 'custom']).default('custom'),
  ciphers: z.array(z.string()).default(['AES-256-GCM', 'AES-128-GCM']),
  authDigest: z.string().default('SHA256'),
  compression: z.string().default(''),
  redirectGateway: z.boolean().default(true),
  clientToClient: z.boolean().default(false),
  keepalivePing: optionalClearedInt(z.number().int().min(0).max(3600)),
  keepaliveRestart: optionalClearedInt(z.number().int().min(0).max(86400)),
  renegSec: optionalClearedInt(z.number().int().min(0).max(86400)),
  tlsCryptEnable: z.boolean().default(true),
  friendlyName: z.string().default(''),
  // Panel-owned keys, declared so the form can round-trip them
  // explicitly even though looseObject would keep them anyway.
  hookBaseUrl: z.string().optional(),
  speedNormalMbps: z.number().int().min(0).nullable().optional(),
  speedEmergencyMbps: z.number().int().min(0).nullable().optional(),
  emergencyWindowStart: z.string().optional(),
  emergencyWindowEnd: z.string().optional(),
});
export type OpenvpnInboundSettings = z.infer<typeof OpenvpnInboundSettingsSchema>;

// Every data cipher the OpenVPN 2.6 / OpenSSL 3 builds can negotiate —
// mirrors the backend catalog (service.OpenVPNCipherCatalog) and the
// vpn-ui form. Order is display order: AEAD first, then CBC legacy.
export const OPENVPN_AEAD_CIPHERS = [
  'AES-256-GCM',
  'AES-192-GCM',
  'AES-128-GCM',
  'CHACHA20-POLY1305',
] as const;
export const OPENVPN_CBC_CIPHERS = [
  'AES-256-CBC',
  'AES-192-CBC',
  'AES-128-CBC',
  'CAMELLIA-256-CBC',
  'CAMELLIA-192-CBC',
  'CAMELLIA-128-CBC',
  'ARIA-256-CBC',
  'ARIA-192-CBC',
  'ARIA-128-CBC',
  'SM4-CBC',
  'SEED-CBC',
  'BF-CBC',
  'CAST5-CBC',
  'DES-EDE3-CBC',
  'DES-EDE-CBC',
  'DES-CBC',
  'RC2-CBC',
  'RC2-64-CBC',
  'RC2-40-CBC',
] as const;
export const OPENVPN_CIPHER_MODES: Record<string, string[]> = {
  new: ['AES-256-GCM', 'AES-128-GCM', 'CHACHA20-POLY1305'],
  old: ['AES-256-CBC', 'AES-192-CBC', 'AES-128-CBC', 'BF-CBC', 'DES-EDE3-CBC'],
  all: [
    'AES-256-GCM',
    'AES-128-GCM',
    'CHACHA20-POLY1305',
    'AES-256-CBC',
    'AES-192-CBC',
    'AES-128-CBC',
    'BF-CBC',
    'DES-EDE3-CBC',
  ],
};

export function detectOpenvpnCipherMode(ciphers: string[]): string {
  const canonical = [...OPENVPN_AEAD_CIPHERS, ...OPENVPN_CBC_CIPHERS]
    .filter((c) => ciphers.includes(c))
    .join(':');
  for (const [mode, preset] of Object.entries(OPENVPN_CIPHER_MODES)) {
    if (preset.join(':') === canonical) return mode;
  }
  return 'custom';
}
