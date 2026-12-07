import { coerceInboundJsonField } from '@/models/dbinbound';
import type { HostRecord } from '@/schemas/api/host';
import { InboundFormSchema } from '@/schemas/forms/inbound-form';
import { ProtocolSchema } from '@/schemas/primitives/protocol';
import {
  rawInboundToFormValues,
  type RawInboundRow,
} from '@/lib/xray/inbound-form-adapter';

import type { DBInboundRecord, StreamHints } from './types';

export function readStreamHints(streamSettings: unknown): StreamHints {
  const stream = coerceInboundJsonField(streamSettings) as { network?: string; security?: string };
  return {
    network: stream.network ?? '',
    isTls: stream.security === 'tls',
    isReality: stream.security === 'reality',
  };
}

// Display label for a network value. All known transports render in
// upper-case for visual consistency with the TCP/UDP/TLS/Reality tags
// already shown alongside; compound names (`httpupgrade`, `splithttp`,
// `xhttp`) get a tiny touch of casing so they don't read as one word.
export function networkLabel(network: string): string {
  const n = (network || '').toLowerCase();
  if (!n) return 'TCP';
  switch (n) {
    case 'httpupgrade':
      return 'HTTPUpgrade';
    case 'splithttp':
      return 'SplitHTTP';
    case 'xhttp':
      return 'XHTTP';
  }
  return n.toUpperCase();
}

// Returns the underlying L4 protocol for transports whose name isn't
// already TCP/UDP. `kcp` and `quic` both ride on UDP; everything else
// (`ws`, `grpc`, `http`, `httpupgrade`, `xhttp`) is TCP-based and gets
// no extra tag (the transport name implies TCP).
export function networkL4(network: string): 'UDP' | '' {
  const n = (network || '').toLowerCase();
  if (n === 'kcp' || n === 'quic') return 'UDP';
  return '';
}

// Shadowsocks settings.network ("tcp" / "udp" / "tcp,udp") and Tunnel
// settings.allowedNetwork (same shape, different field name) both carry
// the L4 transport list independent of streamSettings. Returns a
// comma-separated label.
export function commaNetworkLabel(raw: string): string {
  const parts = (raw || 'tcp')
    .toLowerCase()
    .split(',')
    .map((p) => p.trim())
    .filter(Boolean);
  if (parts.length === 0) return 'TCP';
  return parts.map(networkLabel).join(',');
}

export function shadowsocksNetworkLabel(settings: unknown): string {
  return commaNetworkLabel(readSettings(settings).network || '');
}

export function tunnelNetworkLabel(settings: unknown): string {
  return commaNetworkLabel(readSettings(settings).allowedNetwork || '');
}

// Mixed (socks+http combo) is always TCP at L4; settings.udp=true adds
// UDP-associate support on the same port (SOCKS5 UDP).
export function mixedNetworkLabel(settings: unknown): string {
  const st = coerceInboundJsonField(settings) as { udp?: boolean };
  return st.udp ? 'TCP,UDP' : 'TCP';
}

export function readSettings(settings: unknown): {
  method?: string;
  network?: string;
  allowedNetwork?: string;
} {
  return coerceInboundJsonField(settings) as {
    method?: string;
    network?: string;
    allowedNetwork?: string;
  };
}

export function isInboundMultiUser(record: { protocol: string }): boolean {
  switch (record.protocol) {
    case 'vmess':
    case 'vless':
    case 'trojan':
    case 'shadowsocks':
    case 'hysteria':
    case 'mtproto':
    case 'wireguard':
    case 'amneziawg':
    case 'tuic':
    case 'masque':
      return true;
    default:
      return false;
  }
}

/** Max host remarks shown inline before truncating with "+N". */
export const HOST_REMARK_VISIBLE_LIMIT = 2;

/** Join Host Group remarks onto inbound ids using existing /hosts/list fields. */
export function buildHostRemarksByInboundId(
  hosts: Pick<HostRecord, 'remark' | 'inboundIds' | 'hosts' | 'isDisabled'>[],
): Map<number, string[]> {
  const map = new Map<number, string[]>();
  for (const host of hosts) {
    if (host.isDisabled) continue;
    const addressFallback = Array.isArray(host.hosts)
      ? host.hosts.map((h) => (h || '').trim()).find(Boolean) || ''
      : '';
    const label = (host.remark || '').trim() || addressFallback;
    if (!label) continue;
    for (const inboundId of host.inboundIds || []) {
      if (!Number.isFinite(inboundId)) continue;
      const list = map.get(inboundId) ?? [];
      if (!list.includes(label)) list.push(label);
      map.set(inboundId, list);
    }
  }
  return map;
}

export function formatHostRemarksLabel(
  remarks: string[],
  visibleLimit = HOST_REMARK_VISIBLE_LIMIT,
): { display: string; full: string } {
  const full = remarks.join(', ');
  if (remarks.length <= visibleLimit) {
    return { display: full, full };
  }
  const visible = remarks.slice(0, visibleLimit).join(', ');
  const more = remarks.length - visibleLimit;
  return { display: `${visible}, +${more}`, full };
}

// ——— Rebecca-style list diagnostics (broken / compatibility warning) ———
// Least-invasive wiring: PW has no server-side validation_error /
// compatibility_warning fields (Rebecca computes them in its xrayconfig
// repository), so the list derives them client-side from the validation
// state that already exists — the inbound form's own Zod schema
// (InboundFormSchema via rawInboundToFormValues). A stored row the form
// itself would refuse is "broken"; the compatibility warning ports
// Rebecca's InboundCompatibilityWarning rule verbatim (plain vless/trojan
// with no TLS/REALITY and no VLESS encryption).

export type InboundDiagnostic =
  | { kind: 'invalidJson'; field: string }
  | { kind: 'unknownProtocol'; protocol: string }
  | {
      kind: 'schema';
      issues: { path: PropertyKey[]; message: string }[];
      values: unknown;
    }
  | { kind: 'plainWarning' };

// The backend validator's protocol list (model.Inbound `oneof` tag) —
// includes protocols the frontend form does not model yet (openvpn is
// covered by a dedicated form task), which must never read as "broken".
const KNOWN_PROTOCOLS = new Set([
  'vmess', 'vless', 'trojan', 'shadowsocks', 'wireguard', 'hysteria', 'http',
  'mixed', 'tunnel', 'tun', 'mtproto', 'amneziawg', 'tuic', 'masque',
  'shadowtls', 'snell', 'mieru', 'trusttunnel', 'anytls', 'naive', 'openvpn',
]);

function jsonFieldBroken(value: unknown): boolean {
  if (typeof value !== 'string') return false;
  const trimmed = value.trim();
  if (trimmed === '') return false;
  try {
    const parsed: unknown = JSON.parse(trimmed);
    return !parsed || typeof parsed !== 'object' || Array.isArray(parsed);
  } catch {
    return true;
  }
}

const diagnosticCache = new WeakMap<object, InboundDiagnostic | null>();

export function inboundDiagnostic(record: DBInboundRecord): InboundDiagnostic | null {
  const cached = diagnosticCache.get(record);
  if (cached !== undefined) return cached;
  const result = computeInboundDiagnostic(record);
  diagnosticCache.set(record, result);
  return result;
}

function computeInboundDiagnostic(record: DBInboundRecord): InboundDiagnostic | null {
  const loose = record as unknown as Record<string, unknown>;
  for (const field of ['settings', 'streamSettings', 'sniffing'] as const) {
    if (jsonFieldBroken(loose[field])) return { kind: 'invalidJson', field };
  }
  const protocol = (record.protocol || '').toLowerCase();
  if (!KNOWN_PROTOCOLS.has(protocol)) {
    return { kind: 'unknownProtocol', protocol: record.protocol || '' };
  }
  // Schema check only for protocols the form schema actually models;
  // anything else (openvpn) is validated by its own surface, not here.
  if ((ProtocolSchema.options as readonly string[]).includes(protocol)) {
    const values = rawInboundToFormValues(record as unknown as RawInboundRow);
    const parsed = InboundFormSchema.safeParse(values);
    if (!parsed.success) {
      return {
        kind: 'schema',
        issues: parsed.error.issues.map((i) => ({ path: i.path, message: i.message })),
        values,
      };
    }
  }
  // Rebecca's compatibility rule: plain vless/trojan on a public address.
  if (protocol === 'vless' || protocol === 'trojan') {
    const stream = coerceInboundJsonField(record.streamSettings) as { security?: string };
    const security = (stream.security ?? '').toLowerCase();
    if (security === '' || security === 'none') {
      const settings = coerceInboundJsonField(record.settings) as { decryption?: string };
      const decryption = (settings.decryption ?? '').toLowerCase();
      if (protocol !== 'vless' || decryption === '' || decryption === 'none') {
        return { kind: 'plainWarning' };
      }
    }
  }
  return null;
}
