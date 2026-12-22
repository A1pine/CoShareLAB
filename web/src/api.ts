/** Typed client for the CoShareLAB control plane. The API is the source of
 * truth; every view is a projection of these payloads. */
export type Lang = "zh" | "en";

let activeLang: Lang = "zh";
let authToken: string | null = null;

export function setApiLang(lang: Lang) {
  activeLang = lang;
}

export function setAuthToken(token: string | null) {
  authToken = token;
}

export type Role = "admin" | "member";

export interface User {
  id: string;
  username: string;
  displayName: string;
  role: Role;
  disabled: boolean;
  createdAt: string;
}

export interface Invite {
  id: string;
  codeHint: string;
  note?: string;
  createdBy: string;
  createdAt: string;
  expiresAt?: string;
  maxUses: number;
  uses: number;
  revoked: boolean;
  lastUsedAt?: string;
}

export interface BilingualText {
  zh: string;
  en: string;
}

export interface Money {
  projectId: string;
  granted: number;
  available: number;
  reserved: number;
  spent: number;
}

export interface LedgerEntry {
  id: string;
  projectId: string;
  jobId?: string;
  kind: "GRANT" | "DEBIT" | "HOLD" | "RELEASE" | "CAPTURE" | "REFUND";
  amount: number;
  available: number;
  reserved: number;
  spent: number;
  noteKey?: string;
  note?: string;
  at: string;
}

export interface Project {
  id: string;
  tenantId: string;
  name: string;
  description?: string;
  visibility: "public" | "private";
  ownerId: string;
  members: { userId: string; name: string; role: "owner" | "admin" | "member" }[];
  dailyCreditLimit: number;
  concurrencyLimit: number;
  allowedGpus: string[];
  defaultQos: string;
  retentionDays: number;
  createdAt: string;
}

export interface Template {
  id: string;
  name: string;
  category: string;
  summary: string;
  minVramGb: number;
  baseMinutes: number;
  deployMinutes: number;
  defaultGpus: string[];
  smokeSeconds: number;
  checkpointMinutes: number;
  defaultCommand: string;
  smokeCommand: string;
  inputFormats: string[];
  checkpointHint: string;
  outputHint: string;
  commonFailures: { code: string; message: string; action: string }[];
}

export interface GpuSpec {
  model: string;
  label: string;
  vramGb: number;
  ratePerMinute: number;
  speedFactor: number;
  successRate: number;
  waitLowMinutes: number;
  waitHighMinutes: number;
  positioning: string;
  scenarios: string[];
  defaultFallback: boolean;
  stock: number;
}

export interface CostEstimate {
  gpu: string;
  runtimeMinutes: number;
  deployMinutes: number;
  ratePerMinute: number;
  qosMultiplier: number;
  computeCredits: number;
  overheadCredits: number;
  transferCredits: number;
  totalCredits: number;
  lowCredits: number;
  highCredits: number;
  waitLowMinutes: number;
  waitHighMinutes: number;
  successRate: number;
  fitsVram: boolean;
  recommended: boolean;
  fallback: boolean;
  assumptions?: BilingualText[];
}

export interface Quote {
  template: Template;
  estimates: CostEstimate[];
  recommended?: CostEstimate;
  requestedHold: number;
  maxRuntimeMinutes: number;
  effectiveMinVramGb: number;
  warnings?: string[];
}

export interface Rejection {
  gpu: string;
  accountId: string;
  code: string;
  message: string;
  permanent: boolean;
  at: string;
}

export interface ClaimReport {
  attempts: number;
  backoffStep: number;
  lastReasonCode?: string;
  lastMessage?: string;
  lastAction?: string;
  nextRetryAt?: string;
  candidateGpus?: string[];
  rejections?: Rejection[];
}

export interface Attempt {
  id: string;
  jobId: string;
  number: number;
  gpu: string;
  accountId: string;
  sessionId: string;
  fencingToken: string;
  state: string;
  startedAt?: string;
  endedAt?: string;
  credits: number;
  exitReason?: string;
  plannedMinutes: number;
  deployCharged: boolean;
}

export interface Transition {
  from: string;
  to: string;
  reasonCode: string;
  actor: string;
  at: string;
  sessionId?: string;
  attemptId?: string;
  creditEffect?: string;
  messageKey: string;
  message: string;
}

export interface ReasonView {
  code: string;
  message: string;
  action: string;
  params?: Record<string, string>;
}

export interface Priority {
  age: number;
  fairShare: number;
  qos: number;
  deadlineUrgency: number;
  capabilityFit: number;
  backfillFit: number;
  sizePenalty: number;
  total: number;
}

export interface Session {
  id: string;
  accountId: string;
  jobId: string;
  attemptId: string;
  gpu: string;
  state: string;
  leaseExpiresAt: string;
  createdAt: string;
  startedAt?: string;
  region?: string;
}

export interface Job {
  id: string;
  projectId: string;
  templateId: string;
  displayName: string;
  submittedBy: string;
  state: string;
  stateKey: string;
  stateMessage: string;
  createdAt: string;
  stateChangedAt: string;
  queueEnteredAt: string;
  completedAt?: string;
  inputs: { artifactId: string; name?: string; sizeBytes?: number }[];
  execution: {
    command: string;
    smokeTestCommand?: string;
    smokeTestSeconds: number;
    maxRuntimeMinutes: number;
    checkpointIntervalMinutes: number;
    outputDirectory?: string;
  };
  resource: {
    gpuPreference: string[];
    minVramGb: number;
    allowFallback: boolean;
    allowMigration: boolean;
    allowPreemption: boolean;
    maxWaitMinutes: number;
  };
  budget: { maxCredits: number; warningThreshold: number; autoStopAtLimit: boolean };
  scheduling: { qos: string; deadline?: string };
  estimate: CostEstimate;
  candidateEstimates: CostEstimate[];
  attempts: Attempt[];
  transitions: Transition[];
  claim: ClaimReport;
  progress: number;
  smokeProgress: number;
  remainingMinutes: number;
  holdCredits: number;
  spentCredits: number;
  requestedHold: number;
  queuePosition: number;
  priority?: Priority;
  pendingReason?: ReasonView;
  session?: Session;
  wallet: Money;
  nextAction: string;
  checkpointAt?: string;
}

export interface QueueItem {
  jobId: string;
  projectId: string;
  displayName: string;
  submittedBy: string;
  state: string;
  stateKey: string;
  stateMessage: string;
  position: number;
  qos: string;
  deadline?: string;
  candidates: string[];
  priority: Priority;
  pendingReason: ReasonView;
  waitLowMinutes: number;
  waitHighMinutes: number;
  estimatedCredits: number;
  holdCredits: number;
  progress: number;
  createdAt: string;
  queueEnteredAt: string;
  attempts: number;
  maxRuntimeMinutes: number;
  checkpointable: boolean;
  preemptible: boolean;
}

export interface EventItem {
  id: string;
  type: string;
  at: string;
  jobId?: string;
  projectId?: string;
  message: string;
  data?: Record<string, unknown>;
}

export interface Inventory {
  stock: Record<string, number>;
  accounts: {
    id: string;
    label: string;
    region: string;
    credits: number;
    eligible: string[];
    activeSessions: number;
    lastProbeAt: string;
  }[];
  updatedAt: string;
}

export interface Overview {
  project: Project;
  wallet: Money;
  wallets: Money[];
  queue: QueueItem[];
  active: Job[];
  recent: Job[];
  gpus: GpuSpec[];
  inventory: Inventory;
  stats: { total: number; active: number; byState: Record<string, number>; projects: number; events: number };
  ledgerTail: LedgerEntry[];
  tick: number;
  stepSeconds: number;
  usageTodayCredits: number;
}

export interface LedgerView {
  wallet: Money;
  entries: LedgerEntry[];
  reconciled: boolean;
  outstandingReserved: number;
}

export interface UserCredits {
  username: string;
  displayName: string;
  role: Role;
  projectId: string;
  wallet: Money;
}

export interface ProxyItem {
  id: string;
  label: string;
  endpoint: string;
  scheme: string;
  host: string;
  port: string;
  status: "untested" | "healthy" | "degraded" | "down";
  ip?: string;
  country?: string;
  city?: string;
  org?: string;
  latencyMs: number;
  attempts: number;
  successes: number;
  successRate: number;
  qualityScore: number;
  grade: "untested" | "excellent" | "good" | "fair" | "poor";
  lastError?: string;
  lastCheckedAt?: string;
  createdAt: string;
}

export interface ProxySummary {
  total: number;
  healthy: number;
  degraded: number;
  down: number;
  untested: number;
  averageScore: number;
}

export interface ProxyPool {
  proxies: ProxyItem[];
  summary: ProxySummary;
}

export interface ColabCLIStatus {
  installed: boolean;
  binary: string;
  version?: string;
  authMode: string;
  oauthConfig?: string;
  authenticated: boolean;
  email?: string;
  usage?: string;
  error?: string;
  installCommand: string;
  loginCommand: string;
  verifyCommand: string;
  checkedAt: string;
}

export interface NotebookCell {
  type: "code" | "markdown";
  source: string;
  outputs?: string[];
}

export interface Notebook {
  id: string;
  projectId: string;
  ownerId: string;
  name: string;
  cells: NotebookCell[];
  gpu: string;
  maxRuntimeMinutes: number;
  maxCredits: number;
  state: string;
  sessionName?: string;
  startedAt?: string;
  lastBilledAt?: string;
  spentCredits: number;
  holdCredits: number;
  importedFiles?: string[];
  lastError?: string;
  createdAt: string;
  updatedAt: string;
}

export interface SharedFolder {
  id: string;
  name: string;
  provider: "local" | "gdrive";
  path: string;
  ownerId: string;
  acl: Record<string, "read" | "write">;
  createdAt: string;
}

export interface GDriveStatus {
  rcloneInstalled: boolean;
  version?: string;
  remotes: string[];
  remote: string;
  mountPath: string;
  remoteConfigured: boolean;
  mounted: boolean;
  error?: string;
  checkedAt: string;
  installHint: string;
  remoteHint: string;
  fuseHint: string;
}

export interface SharedRoot {
  configured: boolean;
  root?: {
    path: string;
    provider: "local" | "gdrive";
    setAt: string;
  };
  directories?: string[];
}

export interface SharedFile {
  name: string;
  size: number;
  modTime: string;
}

export interface ColabSmokeResult {
  success: boolean;
  gpu: string;
  output: string;
  result?: Record<string, unknown>;
  durationSeconds: number;
  usageBefore?: string;
  usageAfter?: string;
  error?: string;
}

export interface ColabAccount {
  id: string;
  email: string;
  label: string;
  region: string;
  mode: "oauth" | "simulated";
  status: string;
  proxyId?: string;
  scopes?: string[];
  connectedAt: string;
  lastProbeAt?: string;
  activeSessions: number;
  credits: number;
}

export interface ColabStatus {
  configured: boolean;
  devMode: boolean;
  provider: string;
  redirectUrl: string;
  consoleUrl: string;
  scopes: string[];
  accounts: ColabAccount[];
}

export interface CreditsOverview {
  totals: Money;
  users: UserCredits[];
  projects: number;
  generated: string;
}

export interface AdminView {
  inventory: Inventory;
  sessions: Session[];
  stats: { total: number; active: number; events: number };
  connected: boolean;
}

export class ApiError extends Error {
  code: string;
  action?: string;
  field?: string;
  status: number;

  constructor(status: number, code: string, message: string, action?: string, field?: string) {
    super(message);
    this.status = status;
    this.code = code;
    this.action = action;
    this.field = field;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const separator = path.includes("?") ? "&" : "?";
  const response = await fetch(`${path}${separator}lang=${activeLang}`, {
    ...init,
    headers: {
      "Content-Type": "application/json",
      Accept: "application/json",
      "Accept-Language": activeLang,
      ...(authToken ? { Authorization: `Bearer ${authToken}` } : {}),
      ...(init?.headers ?? {}),
    },
  });
  const text = await response.text();
  let payload: any = null;
  let invalidJSON = false;
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      invalidJSON = true;
    }
  }
  if (response.status === 401 && path !== "/v1/auth/login") {
    window.dispatchEvent(new Event("cosharelab:unauthorized"));
  }
  if (!response.ok) {
    const error = payload?.error ?? {};
    throw new ApiError(
      response.status,
      error.code ?? "internal",
      error.message ?? (response.statusText || text.slice(0, 200) || "Request failed"),
      error.action,
      error.field,
    );
  }
  if (invalidJSON) {
    throw new ApiError(response.status, "invalid_response", "Server returned a non-JSON response");
  }
  return payload as T;
}

export interface SubmitPayload {
  projectId: string;
  templateId: string;
  displayName: string;
  submittedBy: string;
  inputArtifacts: { artifactId: string; name?: string }[];
  resource: {
    gpuPreference: string[];
    minVramGb: number;
    allowFallback: boolean;
    allowMigration: boolean;
    allowPreemption: boolean;
    maxWaitMinutes: number;
  };
  execution: {
    command: string;
    smokeTestSeconds: number;
    maxRuntimeMinutes: number;
    checkpointIntervalMinutes: number;
    outputDirectory: string;
  };
  budget: { maxCredits: number; warningThreshold: number; autoStopAtLimit: boolean };
  scheduling: { qos: string; deadline?: string };
}

export type ActionName =
  | "cancel"
  | "retry"
  | "expand-gpu"
  | "enable-fallback"
  | "enable-migration"
  | "checkpoint"
  | "preempt";

export const api = {
  authConfig() {
    return request<{ registrationEnabled: boolean; inviteRequired: boolean }>("/v1/auth/config");
  },
  login(username: string, password: string) {
    return request<{ token: string; user: User }>("/v1/auth/login", {
      method: "POST",
      body: JSON.stringify({ username, password }),
    });
  },
  register(payload: {
    username: string;
    displayName: string;
    password: string;
    inviteCode: string;
  }) {
    return request<{ token: string; user: User }>("/v1/auth/register", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },
  changePassword(currentPassword: string, newPassword: string) {
    return request<{ token: string }>("/v1/auth/change-credential", {
      method: "POST",
      body: JSON.stringify({ currentPassword, newPassword }),
    });
  },
  logout() {
    return request<null>("/v1/auth/logout", { method: "POST" });
  },
  me() {
    return request<{ user: User }>("/v1/auth/me");
  },
  adminUsers() {
    return request<{ users: User[] }>("/v1/admin/users");
  },
  adminCreateUser(payload: { username: string; displayName: string; role: Role }) {
    return request<{ user: User; password: string }>("/v1/admin/users", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },
  adminUpdateUser(username: string, payload: { role?: Role; disabled?: boolean }) {
    return request<{ user: User }>(`/v1/admin/users/${encodeURIComponent(username)}`, {
      method: "PATCH",
      body: JSON.stringify(payload),
    });
  },
  adminResetPassword(username: string) {
    return request<{ password: string }>(
      `/v1/admin/users/${encodeURIComponent(username)}/reset-password`,
      { method: "POST" },
    );
  },
  adminDeleteUser(username: string) {
    return request<null>(`/v1/admin/users/${encodeURIComponent(username)}`, { method: "DELETE" });
  },
  adminInvites() {
    return request<{ invites: Invite[] }>("/v1/admin/invites");
  },
  adminCreateInvite(payload: { maxUses: number; expiresInHours: number; note: string }) {
    return request<{ invite: Invite; code: string }>("/v1/admin/invites", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },
  adminColab() {
    return request<ColabStatus>("/v1/admin/colab");
  },
  adminColabConnect() {
    return request<{ authorizationUrl: string }>("/v1/admin/colab/connect", { method: "POST" });
  },
  adminColabDevConnect(payload: { email: string; label: string; region: string; proxyId?: string }) {
    return request<ColabAccount>("/v1/admin/colab/dev-connect", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },
  adminColabSmoke(gpu = "T4") {
    return request<ColabSmokeResult>("/v1/admin/colab/smoke", {
      method: "POST",
      body: JSON.stringify({ gpu }),
    });
  },
  adminColabCLI() {
    return request<ColabCLIStatus>("/v1/admin/colab/cli");
  },
  adminColabCLIConnect(payload: { label: string; proxyId?: string }) {
    return request<ColabAccount>("/v1/admin/colab/cli/connect", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },
  adminColabManualStart() {
    return request<{ authorizationUrl: string; callbackUrl: string; command: string }>(
      "/v1/admin/colab/manual/start",
      { method: "POST" },
    );
  },
  adminColabManualComplete(callbackUrl: string) {
    return request<ColabAccount>("/v1/admin/colab/manual/complete", {
      method: "POST",
      body: JSON.stringify({ callbackUrl }),
    });
  },
  adminColabProbe(id: string) {
    return request<ColabAccount>(`/v1/admin/colab/accounts/${encodeURIComponent(id)}/probe`, {
      method: "POST",
    });
  },
  adminColabAssignProxy(id: string, proxyId: string) {
    return request<ColabAccount>(`/v1/admin/colab/accounts/${encodeURIComponent(id)}/proxy`, {
      method: "PUT",
      body: JSON.stringify({ proxyId }),
    });
  },
  adminProxies() {
    return request<ProxyPool>("/v1/admin/proxies");
  },
  adminAddProxy(payload: { label: string; url: string }) {
    return request<ProxyItem>("/v1/admin/proxies", { method: "POST", body: JSON.stringify(payload) });
  },
  adminTestProxy(id: string) {
    return request<ProxyItem>(`/v1/admin/proxies/${encodeURIComponent(id)}/test`, { method: "POST" });
  },
  adminDeleteProxy(id: string) {
    return request<null>(`/v1/admin/proxies/${encodeURIComponent(id)}`, { method: "DELETE" });
  },
  adminColabDisconnect(id: string) {
    return request<null>(`/v1/admin/colab/accounts/${encodeURIComponent(id)}`, { method: "DELETE" });
  },
  adminCredits() {
    return request<CreditsOverview>("/v1/admin/credits");
  },
  adminAdjustCredits(username: string, delta: number) {
    return request<{ user: User; projectId: string; wallet: Money }>(
      `/v1/admin/users/${encodeURIComponent(username)}/credits`,
      { method: "POST", body: JSON.stringify({ delta }) },
    );
  },
  adminRevokeInvite(id: string) {
    return request<null>(`/v1/admin/invites/${encodeURIComponent(id)}/revoke`, { method: "POST" });
  },
  overview(projectId: string) {
    return request<Overview>(`/v1/overview?project_id=${encodeURIComponent(projectId)}`);
  },
  projects() {
    return request<{ projects: Project[] }>("/v1/projects");
  },
  createProject(payload: { name: string; description: string; visibility: "public" | "private" }) {
    return request<Project>("/v1/projects", { method: "POST", body: JSON.stringify(payload) });
  },
  updateProject(
    id: string,
    payload: { name?: string; description?: string; visibility?: "public" | "private" },
  ) {
    return request<Project>(`/v1/projects/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(payload),
    });
  },
  deleteProject(id: string) {
    return request<null>(`/v1/projects/${encodeURIComponent(id)}`, { method: "DELETE" });
  },
  addProjectMember(id: string, username: string) {
    return request<Project>(`/v1/projects/${encodeURIComponent(id)}/members`, {
      method: "POST",
      body: JSON.stringify({ username }),
    });
  },
  removeProjectMember(id: string, username: string) {
    return request<Project>(
      `/v1/projects/${encodeURIComponent(id)}/members/${encodeURIComponent(username)}`,
      { method: "DELETE" },
    );
  },
  templates() {
    return request<{ templates: Template[] }>("/v1/templates");
  },
  gpus() {
    return request<{ gpus: GpuSpec[] }>("/v1/gpus");
  },
  queue() {
    return request<{ queue: QueueItem[] }>("/v1/queue");
  },
  jobs(projectId?: string) {
    const query = projectId ? `?project_id=${encodeURIComponent(projectId)}` : "";
    return request<{ jobs: Job[] }>(`/v1/jobs${query}`);
  },
  job(id: string) {
    return request<Job>(`/v1/jobs/${encodeURIComponent(id)}`);
  },
  quote(payload: SubmitPayload) {
    return request<Quote>("/v1/quotes", { method: "POST", body: JSON.stringify(payload) });
  },
  submit(payload: SubmitPayload) {
    return request<Job>("/v1/jobs", { method: "POST", body: JSON.stringify(payload) });
  },
  act(id: string, action: ActionName, gpus?: string[]) {
    return request<Job>(`/v1/jobs/${encodeURIComponent(id)}/actions/${action}`, {
      method: "POST",
      body: JSON.stringify({ gpus }),
    });
  },
  notebooks(projectId: string) {
    return request<{ notebooks: Notebook[] }>(`/v1/notebooks?project_id=${encodeURIComponent(projectId)}`);
  },
  createNotebook(payload: { projectId: string; name: string; cells: NotebookCell[] }) {
    return request<Notebook>("/v1/notebooks", { method: "POST", body: JSON.stringify(payload) });
  },
  updateNotebook(
    id: string,
    payload: { name?: string; cells?: NotebookCell[]; gpu?: string; maxRuntimeMinutes?: number; maxCredits?: number },
  ) {
    return request<Notebook>(`/v1/notebooks/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    });
  },
  deleteNotebook(id: string) {
    return request<null>(`/v1/notebooks/${encodeURIComponent(id)}`, { method: "DELETE" });
  },
  startNotebook(id: string) {
    return request<Notebook>(`/v1/notebooks/${encodeURIComponent(id)}/start`, { method: "POST" });
  },
  stopNotebook(id: string) {
    return request<Notebook>(`/v1/notebooks/${encodeURIComponent(id)}/stop`, { method: "POST" });
  },
  runNotebookCell(id: string, index: number) {
    return request<Notebook>(`/v1/notebooks/${encodeURIComponent(id)}/cells/${index}/run`, {
      method: "POST",
    });
  },
  runAllNotebook(id: string) {
    return request<Notebook>(`/v1/notebooks/${encodeURIComponent(id)}/run-all`, { method: "POST" });
  },
  importIntoNotebook(id: string, folderId: string, fileName: string) {
    return request<Notebook>(`/v1/notebooks/${encodeURIComponent(id)}/import`, {
      method: "POST",
      body: JSON.stringify({ folderId, fileName }),
    });
  },
  sharedFolders() {
    return request<{ folders: SharedFolder[] }>("/v1/shared/folders");
  },
  sharedFiles(folderId: string) {
    return request<{ files: SharedFile[] }>(`/v1/shared/folders/${encodeURIComponent(folderId)}/files`);
  },
  adminGDrive() {
    return request<GDriveStatus>("/v1/admin/gdrive");
  },
  adminConfigureGDrive(payload: { remote: string; mountPath: string }) {
    return request<GDriveStatus>("/v1/admin/gdrive/config", {
      method: "PUT",
      body: JSON.stringify(payload),
    });
  },
  adminTestGDrive() {
    return request<GDriveStatus>("/v1/admin/gdrive/test", { method: "POST" });
  },
  adminMountGDrive() {
    return request<GDriveStatus>("/v1/admin/gdrive/mount", { method: "POST" });
  },
  adminUnmountGDrive() {
    return request<GDriveStatus>("/v1/admin/gdrive/unmount", { method: "POST" });
  },
  adminSharedRoot() {
    return request<SharedRoot>("/v1/admin/shared/root");
  },
  adminSetSharedRoot(payload: { path: string; provider: "local" | "gdrive" }) {
    return request<{ path: string; provider: "local" | "gdrive"; setAt: string }>(
      "/v1/admin/shared/root",
      { method: "PUT", body: JSON.stringify(payload) },
    );
  },
  adminAllocateShared(payload: { username: string; directory: string }) {
    return request<SharedFolder>("/v1/admin/shared/allocations", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },
  adminSharedFolders() {
    return request<{ folders: SharedFolder[] }>("/v1/admin/shared/folders");
  },
  adminCreateSharedFolder(payload: { name: string; path: string; provider: "local" | "gdrive" }) {
    return request<SharedFolder>("/v1/admin/shared/folders", {
      method: "POST",
      body: JSON.stringify(payload),
    });
  },
  adminDeleteSharedFolder(id: string) {
    return request<null>(`/v1/admin/shared/folders/${encodeURIComponent(id)}`, { method: "DELETE" });
  },
  adminSetSharedACL(id: string, username: string, permission: "read" | "write" | "") {
    return request<SharedFolder>(`/v1/admin/shared/folders/${encodeURIComponent(id)}/acl`, {
      method: "PUT",
      body: JSON.stringify({ username, permission }),
    });
  },
  ledger(projectId: string) {
    return request<LedgerView>(`/v1/ledger?project_id=${encodeURIComponent(projectId)}`);
  },
  events(limit = 40) {
    return request<{ events: EventItem[] }>(`/v1/events?limit=${limit}`);
  },
  admin() {
    return request<AdminView>("/v1/admin/inventory");
  },
};
