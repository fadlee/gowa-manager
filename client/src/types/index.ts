// Instance Types
export interface Instance {
  id: number;
  key: string;
  name: string;
  port: number | null;
  status: string;
  config: string;
  gowa_version: string;
  error_message?: string | null;
  created_at: string;
  updated_at: string;
}

export interface CreateInstanceRequest {
  name?: string;
  config?: string;
  gowa_version?: string;
}

export interface UpdateInstanceRequest {
  name?: string;
  config?: string;
  gowa_version?: string;
}

export interface DeviceSummary {
  /** Devices that are paired and logged in. */
  count: number;
  /** Every device slot GOWA reports, including ones not paired yet. */
  total?: number;
  connected: boolean;
  stale: boolean;
  fetchedAt?: string;
  error?: string;
}

export interface InstanceDevicesResponse extends DeviceSummary {
  devices: Array<Record<string, unknown>>;
  source: 'live' | 'cache' | 'not-running';
}

export interface InstanceFileEntry {
  name: string;
  path: string;
  type: 'file' | 'directory';
  size: number;
  modifiedAt: string;
  previewable: boolean;
}

export interface InstanceFilesResponse {
  path: string;
  entries: InstanceFileEntry[];
}

export interface InstanceFilePreviewResponse {
  path: string;
  name: string;
  type: 'file';
  size: number;
  modifiedAt: string;
  contentType: string;
  encoding: 'utf-8' | 'base64';
  content: string;
}

export interface InstanceLogEntry {
  timestamp: string;
  stream: 'stdout' | 'stderr';
  line: string;
}

export interface InstanceLogsResponse {
  instanceId: number;
  tail: number;
  entries: InstanceLogEntry[];
}

export interface InstanceStatus {
  id: number;
  name: string;
  status: string;
  port: number | null;
  pid: number | null;
  /** Seconds since the instance started. */
  uptime: number | null;
  /** The GOWA version the running process was started with ("latest" resolved to a number). */
  running_version?: string;
  error_message?: string | null;
  resources?: {
    cpuPercent: number;
    memoryMB: number;
    memoryPercent: number;
    avgCpu?: number;
    avgMemory?: number;
    diskMB?: number;
  };
  devices?: DeviceSummary;
}

// API Response Types
export interface ApiError {
  error: string;
  success: false;
}

export interface ApiSuccess {
  success: true;
  message: string;
}

export interface AdminLinkResponse {
  url: string;
  expiresAt?: string;
}

// System Types
export interface SystemStatus {
  status: string;
  uptime: number;
  managerVersion: string;
  instances: {
    total: number;
    running: number;
    stopped: number;
  };
  ports: {
    allocated: number;
    next_available: number;
  };
}

// CLI Flags Configuration Types
export interface BasicAuthPair {
  username: string;
  password: string;
}

export interface CliFlags {
  accountValidation?: boolean;
  basicAuth?: BasicAuthPair[];
  os?: string;
  webhooks?: string[];
  disabledWebhooks?: string[];
  autoMarkRead?: boolean;
  autoReply?: string;
  basePath?: string;
  debug?: boolean;
  webhookSecret?: string;
  webhookEvents?: string[];
  webhookIgnoreJids?: string[];
  webhookIncludeOutgoing?: boolean;
}

// One argument GOWA starts with, from the command preview. change marks an
// argument an unsaved config adds or drops.
export interface CommandPreviewLine {
  arg: string;
  change?: 'added' | 'removed';
}

export interface InstanceConfig {
  args?: string[];
  env?: Record<string, string>;
  flags?: CliFlags;
}

// Version Types
export interface VersionInfo {
  version: string;
  path: string;
  installed: boolean;
  isLatest: boolean;
  size?: number;
  installedAt?: Date;
}

export interface VersionInstallRequest {
  version: string;
}

export interface VersionCleanupRequest {
  keepCount?: number;
}

// Auth & user management
export type UserRole = 'superadmin' | 'user';

export interface User {
  id: number;
  username: string;
  role: UserRole;
  isActive: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface AuthStatus {
  needsSetup: boolean;
  user: User | null;
}

export interface ApiKey {
  id: number;
  name: string;
  prefix: string;
  lastUsedAt: string | null;
  createdAt: string;
}

export interface CreatedApiKey {
  apiKey: ApiKey;
  key: string;
}

export interface CreateUserRequest {
  username: string;
  password: string;
  role: UserRole;
}

export interface UpdateUserRequest {
  role?: UserRole;
  isActive?: boolean;
}

export interface AppVersionResponse {
  hash: string;
  version: string;
  frontendHash?: string;
  bootId: string;
}

// Scheduled jobs: GOWA auto-update and media cleanup
export interface MaintenanceSettings {
  autoUpdateEnabled: boolean;
  mediaCleanupEnabled: boolean;
  /** 0 deletes all media at every cleanup. */
  mediaRetentionDays: number;
}

export type NotificationChannel = 'telegram' | 'webhook';

export interface NotificationEvents {
  crash: boolean;
  down: boolean;
  logout: boolean;
  recovery: boolean;
}

export interface NotificationDelivery {
  at: string;
  ok: boolean;
  error?: string;
}

/** The server never returns the bot token or webhook URL, only a hint. */
export interface NotificationSettings {
  telegram: { enabled: boolean; chatId: string; botTokenHint: string };
  webhook: { enabled: boolean; urlHint: string };
  events: NotificationEvents;
  lastDelivery: Partial<Record<NotificationChannel, NotificationDelivery>>;
}

/** Leave botToken and url out to keep the saved ones; '' removes them. */
export interface NotificationSettingsUpdate {
  telegram: { enabled: boolean; chatId: string; botToken?: string };
  webhook: { enabled: boolean; url?: string };
  events: NotificationEvents;
}

// Resource analytics
export interface AnalyticsSettings {
  enabled: boolean;
  sampleIntervalSeconds: number;
  rawRetentionHours: number;
  rollupRetentionDays: number;
}

export type ResourceRange = '1h' | '6h' | '24h' | '7d' | '30d';

export interface ResourcePoint {
  /** Bucket start, Unix seconds. */
  t: number;
  cpuAvg: number;
  cpuMax: number;
  memoryAvg: number;
  memoryMax: number;
  diskMB?: number;
}

export interface ResourceSummary {
  cpuAvg: number;
  cpuMax: number;
  memoryAvg: number;
  memoryMax: number;
  diskMB?: number;
  samples: number;
}

export interface ResourceHistory {
  range: ResourceRange;
  resolution: 'raw' | 'hourly';
  bucketSeconds: number;
  from: number;
  to: number;
  points: ResourcePoint[];
  summary?: ResourceSummary;
}
