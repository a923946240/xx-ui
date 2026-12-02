export interface AuditConfig {
  enabled: boolean;
  eventDays: number;
  maxEvents: number;
  usageDays: number;
}
export interface AuditEvent {
  id: number;
  time: number;
  clientKey: string;
  email: string;
  sourceIp: string;
  sourcePort: string;
  targetHost: string;
  targetPort: string;
  network: string;
  inbound: string;
  outbound: string;
  outcome: string;
  country: string;
  region: string;
  city: string;
  asn: number;
  organization: string;
  geoVersion: string;
  observedAt: number;
}
export interface AuditStatus {
  config: AuditConfig;
  lastObserved: number;
  parseErrors: number;
  gaps: number;
  error: string;
  usageWriteFailures: number;
  geo: Record<string, string>;
  coverage: string;
  events: number;
  pendingDelete: number;
  backlogBytes: number;
  databaseBytes: number;
  logEnabled: boolean;
  logMasked?: boolean;
  logError?: string;
  templateRevision?: string;
}
export interface UsagePoint {
  clientKey: string;
  email: string;
  minute: number;
  up: number;
  down: number;
}
export interface OnlineState {
  users:
    | {
        email: string;
        clientKey?: string;
        ips: { ip: string; lastSeen: number; country?: string; region?: string; city?: string }[];
      }[]
    | null;
  supported: boolean;
  observedAt: number;
}
export interface AuditFilter {
  since: number;
  until: number;
  email?: string;
  sourceIp?: string;
  target?: string;
  inbound?: string;
  outbound?: string;
  outcome?: string;
  page: number;
  limit: number;
}

export interface AccountUsage {
  key: string;
  email: string;
  up: number;
  down: number;
  last: number;
}
