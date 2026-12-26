import type {
  Instance,
  CreateInstanceRequest,
  UpdateInstanceRequest,
  InstanceStatus,
  InstanceDevicesResponse,
  InstanceFilesResponse,
  InstanceFilePreviewResponse,
  InstanceLogsResponse,
  ApiSuccess,
  CommandPreviewLine,
  AdminLinkResponse,
  SystemStatus,
  VersionInfo,
  AuthStatus,
  User,
  ApiKey,
  CreatedApiKey,
  CreateUserRequest,
  UpdateUserRequest,
  AppVersionResponse,
  AnalyticsSettings,
  MaintenanceSettings,
  NotificationChannel,
  NotificationDelivery,
  NotificationSettings,
  NotificationSettingsUpdate,
  ResourceHistory,
  ResourceRange,
} from '../types';

const API_BASE = '/api';
const MANAGER_RELEASE_URL = 'https://api.github.com/repos/fadlee/gowa-manager/releases/latest';
const MANAGER_VERSION_CHECK_DISABLED = import.meta.env.VITE_DISABLE_MANAGER_VERSION_CHECK === '1';

const buildPathQuery = (path?: string) => {
  if (!path) return '';
  return `?path=${encodeURIComponent(path)}`;
};

class ApiClient {
  // Called when a protected request returns 401 (e.g. the session
  // expired), so the auth layer can show the login page.
  onUnauthorized: (() => void) | null = null;

  private async request<T>(
    endpoint: string,
    options: RequestInit = {}
  ): Promise<T> {
    const url = `${API_BASE}${endpoint}`;

    const response = await fetch(url, {
      ...options,
      headers: {
        'Content-Type': 'application/json',
        ...options.headers,
      },
    });

    if (!response.ok) {
      if (response.status === 401 && !endpoint.startsWith('/auth/')) {
        this.onUnauthorized?.();
      }
      const errorData = await response.json().catch(() => ({}));
      throw new Error(errorData.error || `HTTP error! status: ${response.status}`);
    }

    return response.json();
  }

  // Auth
  async getAuthStatus(): Promise<AuthStatus> {
    return this.request<AuthStatus>('/auth/status');
  }

  async setup(username: string, password: string, setupToken: string): Promise<{ user: User }> {
    return this.request<{ user: User }>('/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ username, password, setupToken }),
    });
  }

  async login(username: string, password: string): Promise<{ user: User }> {
    return this.request<{ user: User }>('/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    });
  }

  async logout(): Promise<ApiSuccess> {
    return this.request<ApiSuccess>('/auth/logout', { method: 'POST' });
  }

  // Own account
  async changePassword(currentPassword: string, newPassword: string): Promise<ApiSuccess> {
    return this.request<ApiSuccess>('/account/password', {
      method: 'PUT',
      body: JSON.stringify({ currentPassword, newPassword }),
    });
  }

  async getApiKeys(): Promise<ApiKey[]> {
    return this.request<ApiKey[]>('/account/api-keys');
  }

  async createApiKey(name: string): Promise<CreatedApiKey> {
    return this.request<CreatedApiKey>('/account/api-keys', {
      method: 'POST',
      body: JSON.stringify({ name }),
    });
  }

  async revokeApiKey(id: number): Promise<ApiSuccess> {
    return this.request<ApiSuccess>(`/account/api-keys/${id}`, { method: 'DELETE' });
  }

  // User management (superadmin)
  async getUsers(): Promise<User[]> {
    return this.request<User[]>('/users');
  }

  async createUser(data: CreateUserRequest): Promise<User> {
    return this.request<User>('/users', {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  async updateUser(id: number, data: UpdateUserRequest): Promise<User> {
    return this.request<User>(`/users/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(data),
    });
  }

  async resetUserPassword(id: number, password: string): Promise<ApiSuccess> {
    return this.request<ApiSuccess>(`/users/${id}/password`, {
      method: 'PUT',
      body: JSON.stringify({ password }),
    });
  }

  async deleteUser(id: number): Promise<ApiSuccess> {
    return this.request<ApiSuccess>(`/users/${id}`, { method: 'DELETE' });
  }

  // Instance management
  async getInstances(): Promise<Instance[]> {
    return this.request<Instance[]>('/instances');
  }

  async getInstance(id: number): Promise<Instance> {
    return this.request<Instance>(`/instances/${id}`);
  }

  async createInstance(data: CreateInstanceRequest): Promise<Instance> {
    return this.request<Instance>('/instances', {
      method: 'POST',
      body: JSON.stringify(data),
    });
  }

  async updateInstance(id: number, data: UpdateInstanceRequest): Promise<Instance> {
    return this.request<Instance>(`/instances/${id}`, {
      method: 'PUT',
      body: JSON.stringify(data),
    });
  }

  async deleteInstance(id: number): Promise<ApiSuccess> {
    return this.request<ApiSuccess>(`/instances/${id}`, {
      method: 'DELETE',
    });
  }

  // Previews the arguments GOWA starts with; config is an unsaved config to
  // compare with the saved one. Nothing is saved.
  async getCommandPreview(id: number, config?: string): Promise<{ lines: CommandPreviewLine[] }> {
    return this.request<{ lines: CommandPreviewLine[] }>(`/instances/${id}/command-preview`, {
      method: 'POST',
      body: JSON.stringify(config === undefined ? {} : { config }),
    });
  }

  async resetInstanceData(id: number): Promise<ApiSuccess> {
    return this.request<ApiSuccess>(`/instances/${id}/reset-data`, {
      method: 'POST',
    });
  }

  // Instance actions
  async startInstance(id: number): Promise<InstanceStatus> {
    return this.request<InstanceStatus>(`/instances/${id}/start`, {
      method: 'POST',
    });
  }

  async stopInstance(id: number): Promise<InstanceStatus> {
    return this.request<InstanceStatus>(`/instances/${id}/stop`, {
      method: 'POST',
    });
  }

  async restartInstance(id: number): Promise<InstanceStatus> {
    return this.request<InstanceStatus>(`/instances/${id}/restart`, {
      method: 'POST',
    });
  }

  async killInstance(id: number): Promise<InstanceStatus> {
    return this.request<InstanceStatus>(`/instances/${id}/kill`, {
      method: 'POST',
    });
  }

  // Live status of every instance in one request (used by the sidebar).
  async getInstanceStatuses(): Promise<InstanceStatus[]> {
    return this.request<InstanceStatus[]>('/instances/status');
  }

  async getInstanceStatus(id: number): Promise<InstanceStatus> {
    return this.request<InstanceStatus>(`/instances/${id}/status`);
  }

  async getInstanceDevices(id: number): Promise<InstanceDevicesResponse> {
    return this.request<InstanceDevicesResponse>(`/instances/${id}/devices`);
  }

  async getInstanceFiles(id: number, path?: string): Promise<InstanceFilesResponse> {
    return this.request<InstanceFilesResponse>(`/instances/${id}/files${buildPathQuery(path)}`);
  }

  async previewInstanceFile(id: number, path: string): Promise<InstanceFilePreviewResponse> {
    return this.request<InstanceFilePreviewResponse>(`/instances/${id}/files/preview${buildPathQuery(path)}`);
  }

  async getInstanceLogs(id: number, tail: number = 200): Promise<InstanceLogsResponse> {
    return this.request<InstanceLogsResponse>(`/instances/${id}/logs?tail=${tail}`);
  }

  async getResourceHistory(id: number, range: ResourceRange): Promise<ResourceHistory> {
    return this.request<ResourceHistory>(`/instances/${id}/resource-history?range=${range}`);
  }

  // Settings of the scheduled jobs
  async getMaintenanceSettings(): Promise<MaintenanceSettings> {
    return this.request<MaintenanceSettings>('/system/maintenance/settings');
  }

  async updateMaintenanceSettings(settings: MaintenanceSettings): Promise<MaintenanceSettings> {
    return this.request<MaintenanceSettings>('/system/maintenance/settings', {
      method: 'PUT',
      body: JSON.stringify(settings),
    });
  }

  // Notifications about crashes and WhatsApp logouts
  async getNotificationSettings(): Promise<NotificationSettings> {
    return this.request<NotificationSettings>('/system/notifications/settings');
  }

  async updateNotificationSettings(settings: NotificationSettingsUpdate): Promise<NotificationSettings> {
    return this.request<NotificationSettings>('/system/notifications/settings', {
      method: 'PUT',
      body: JSON.stringify(settings),
    });
  }

  async sendTestNotification(): Promise<Partial<Record<NotificationChannel, NotificationDelivery>>> {
    const { results } = await this.request<{ results: Partial<Record<NotificationChannel, NotificationDelivery>> }>('/system/notifications/test', { method: 'POST' });
    return results;
  }

  // Resource analytics settings
  async getAnalyticsSettings(): Promise<AnalyticsSettings> {
    return this.request<AnalyticsSettings>('/system/analytics/settings');
  }

  async updateAnalyticsSettings(settings: AnalyticsSettings): Promise<AnalyticsSettings> {
    return this.request<AnalyticsSettings>('/system/analytics/settings', {
      method: 'PUT',
      body: JSON.stringify(settings),
    });
  }

  getInstanceFileDownloadUrl(id: number, path: string): string {
    return `${API_BASE}/instances/${id}/files/download${buildPathQuery(path)}`;
  }

  async createAdminLink(id: number): Promise<AdminLinkResponse> {
    return this.request<AdminLinkResponse>(`/instances/${id}/admin-link`, {
      method: 'POST',
    });
  }

  async testInstanceConnection(id: number): Promise<{ ok: boolean; status?: number; message: string; body?: string }> {
    return this.request<{ ok: boolean; status?: number; message: string; body?: string }>(`/instances/${id}/test-connection`, {
      method: 'POST',
    });
  }

  // System management
  async getAppVersion(): Promise<AppVersionResponse | null> {
    try {
      const response = await fetch(`${API_BASE}/version`, {
        cache: 'no-store',
        headers: { Accept: 'application/json' },
      });
      if (!response.ok) return null;
      const data = (await response.json()) as Partial<AppVersionResponse>;
      if (typeof data.hash !== 'string' || !data.hash) return null;
      return {
        hash: data.hash,
        version: typeof data.version === 'string' ? data.version : '',
        frontendHash: typeof data.frontendHash === 'string' ? data.frontendHash : undefined,
        bootId: typeof data.bootId === 'string' ? data.bootId : '',
      };
    } catch {
      return null;
    }
  }

  async getSystemStatus(): Promise<SystemStatus> {
    return this.request<SystemStatus>('/system/status');
  }

  async getLatestManagerVersion(): Promise<string | null> {
    if (MANAGER_VERSION_CHECK_DISABLED) return null;

    try {
      const response = await fetch(MANAGER_RELEASE_URL, {
        headers: { Accept: 'application/vnd.github+json' },
      });

      if (!response.ok) return null;

      const release = await response.json() as { tag_name?: unknown };
      return typeof release.tag_name === 'string' ? release.tag_name : null;
    } catch {
      return null;
    }
  }

  // Version management
  async getInstalledVersions(): Promise<VersionInfo[]> {
    return this.request<VersionInfo[]>('/system/versions/installed');
  }

  async getAvailableVersions(limit: number = 10): Promise<VersionInfo[]> {
    return this.request<VersionInfo[]>(`/system/versions/available?limit=${limit}`);
  }

  async installVersion(version: string): Promise<ApiSuccess> {
    return this.request<ApiSuccess>('/system/versions/install', {
      method: 'POST',
      body: JSON.stringify({ version }),
    });
  }

  async removeVersion(version: string): Promise<ApiSuccess> {
    return this.request<ApiSuccess>(`/system/versions/${version}`, {
      method: 'DELETE',
    });
  }

  async isVersionAvailable(version: string): Promise<{ version: string; available: boolean; path: string }> {
    return this.request(`/system/versions/${version}/available`);
  }

  // Proxy utilities
  getProxyUrl(instanceKey: string): string {
    return window.location.origin + `/app/${instanceKey}/`;
  }
}

export const apiClient = new ApiClient();
