import { runtime } from '@/lib/runtime';
import {
  apiDelete,
  apiDownload,
  apiGet,
  apiGetEnvelope,
  apiPatch,
  apiPost,
  apiPut,
  apiUploadWithProgress,
  type QueryParams,
} from './client';
import type {
  CommissionStatus,
  FilterRule,
  ListQueryParams,
  OrderStatus,
  OrderType,
  PaginatedResult,
  TicketLevel,
  TicketStatus,
} from '@/types/common';
import type {
  AdminAuditLogDTO,
  AgentConfigResponse,
  AppearanceConfigDTO,
  AppearanceFaviconResponseDTO,
  AppReleaseCreateInput,
  AppReleaseItem,
  AppReleaseListResponse,
  AppReleaseUpdateInput,
  ClientRemoteConfigSettings,
  ConsoleBulletinDTO,
  ConsoleBulletinSavePayload,
  ConsoleCaseDetailDTO,
  ConsoleCaseDTO,
  ConsoleDocDTO,
  ConsoleDocSavePayload,
  ConsoleGatewayDTO,
  ConsoleGatewaySavePayload,
  ConsoleGeneratedUserDTO,
  ConsoleGiftCardCodeDTO,
  ConsoleGiftCardCodeGeneratePayload,
  ConsoleGiftCardStatsDTO,
  ConsoleGiftCardTemplateDTO,
  ConsoleGiftCardUsageDTO,
  ConsoleHostDTO,
  ConsoleHostSavePayload,
  ConsoleNodeDTO,
  ConsoleNodeSavePayload,
  ConsoleOrderAssignPayload,
  ConsoleOrderDetailDTO,
  ConsoleOrderDTO,
  ConsoleOverviewMetricsDTO,
  ConsolePlanDTO,
  ConsolePlanSavePayload,
  ConsoleUserBroadcastPayload,
  ConsoleUserCreatePayload,
  ConsoleUserCreateResponseDTO,
  ConsoleUserDTO,
  ConsoleUserGeneratePayload,
  ConsoleUserUpdatePayload,
  ConsoleVoucherDTO,
  ConsoleVoucherSavePayload,
  ExtensionConfigField,
  ExtensionPluginDTO,
  GatewayDriverFieldSchema,
  HostInstallCommandResponse,
  HostLoadHistoryPointDTO,
  HostTokenResponse,
  KeygenEchResponse,
  KeygenRealityResponse,
  MailTemplateDetailDTO,
  MailTemplateSummaryDTO,
  MigrationBridgeConfigPayload,
  MigrationBridgeStatusDTO,
  MigrationFleetConfigEntryDTO,
  MigrationImportRequest,
  MigrationImportResultDTO,
  MigrationInspectReportDTO,
  MigrationInspectRequest,
  OpsFailedJobDTO,
  OpsQueueStatsDTO,
  OpsSystemStatusDTO,
  OrderMetricsResponseDTO,
  PermissionGroupDTO,
  RouteAction,
  RouteRuleDTO,
  SettingsGroupKey,
  SubscribeTemplateClient,
  SubscribeTemplateDTO,
  SystemSettingsMap,
  TrafficRankItemDTO,
  TrafficResetLogDTO,
  TrafficResetStatsDTO,
  UploadProgressCallback,
  UserTrafficStatDTO,
} from '@/types/console';
import type { GiftCardTypeDTO, HandoffUrlResponse } from '@/types/portal';

function cPath(path: string): string {
  const prefix = runtime.consolePrefix.replace(/\/+$/, '');
  const suffix = path.startsWith('/') ? path : `/${path}`;
  return `${prefix}${suffix}`;
}

type ConsolePerPage = number | 'all';

type ConsoleListQueryParams = Omit<ListQueryParams, 'per_page'> & {
  per_page?: ConsolePerPage;
};

function toPaginated<T>(
  items: T[] | undefined,
  meta: PaginatedResult<T>['meta'] | undefined,
  fallbackPage = 1,
  fallbackPerPage: ConsolePerPage = 20,
): PaginatedResult<T> {
  const list = items ?? [];
  const numericPerPage =
    fallbackPerPage === 'all' ? Math.max(1, list.length) : Math.max(1, fallbackPerPage);
  return {
    items: list,
    meta: meta ?? {
      page: fallbackPage,
      per_page: numericPerPage,
      total: list.length,
      total_pages: Math.max(1, Math.ceil(list.length / numericPerPage)),
    },
  };
}

function toListQuery(params?: ConsoleListQueryParams & QueryParams): QueryParams | undefined {
  if (!params) return undefined;
  return params as QueryParams;
}

// ============================================================================
// 1. Dashboard, Metrics, Queue & System Operations
// ============================================================================

export function getConsoleOverview(): Promise<ConsoleOverviewMetricsDTO> {
  return apiGet<ConsoleOverviewMetricsDTO>(cPath('/metrics/overview'));
}

export function getOrderMetrics(params?: {
  start_date?: string;
  end_date?: string;
}): Promise<OrderMetricsResponseDTO> {
  return apiGet<OrderMetricsResponseDTO>(cPath('/metrics/orders'), params);
}

export function getTrafficRank(params: {
  type: 'node' | 'user';
  start_time?: number;
  end_time?: number;
  limit?: number;
}): Promise<TrafficRankItemDTO[]> {
  return apiGet<TrafficRankItemDTO[]>(cPath('/metrics/traffic-rank'), params);
}

export async function getUserTrafficStats(params: {
  user_id: number;
  page?: number;
  per_page?: number;
}): Promise<PaginatedResult<UserTrafficStatDTO>> {
  const res = await apiGetEnvelope<UserTrafficStatDTO[]>(cPath('/metrics/user-traffic'), {
    user_id: params.user_id,
    page: params.page ?? 1,
    per_page: params.per_page ?? 20,
  });
  return toPaginated(res.data, res.meta, params.page, params.per_page);
}

export function getOpsStatus(): Promise<OpsSystemStatusDTO> {
  return apiGet<OpsSystemStatusDTO>(cPath('/ops/status'));
}

export function getOpsQueues(): Promise<OpsQueueStatsDTO> {
  return apiGet<OpsQueueStatsDTO>(cPath('/ops/queues'));
}

export async function getOpsFailedJobs(params?: {
  page?: number;
  per_page?: number;
}): Promise<PaginatedResult<OpsFailedJobDTO>> {
  const res = await apiGetEnvelope<OpsFailedJobDTO[]>(cPath('/ops/failed-jobs'), {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
  });
  return toPaginated(res.data, res.meta, params?.page, params?.per_page);
}

export async function getAuditLogs(params?: {
  page?: number;
  per_page?: number;
  q?: string;
}): Promise<PaginatedResult<AdminAuditLogDTO>> {
  const res = await apiGetEnvelope<AdminAuditLogDTO[]>(cPath('/ops/audit-logs'), {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
    q: params?.q,
  });
  return toPaginated(res.data, res.meta, params?.page, params?.per_page);
}

export function clearSystemCache(): Promise<{ cleared: boolean }> {
  return apiPost<{ cleared: boolean }>(cPath('/ops/cache/clear'));
}

export function triggerStatRollup(): Promise<{ triggered: boolean }> {
  return apiPost<{ triggered: boolean }>(cPath('/ops/stats/rollup'));
}

// ============================================================================
// 2. System Settings, Mail Templates, Subscribe Templates
// ============================================================================

export function getSettings(group?: SettingsGroupKey): Promise<SystemSettingsMap> {
  return apiGet<SystemSettingsMap>(cPath('/settings'), group ? { group } : undefined);
}

export function saveSettings(payload: SystemSettingsMap): Promise<{ saved: boolean }> {
  return apiPut<{ saved: boolean }>(cPath('/settings'), payload);
}

export function sendTestMail(to?: string): Promise<{ sent: boolean; log_id?: number; error?: string }> {
  return apiPost<{ sent: boolean; log_id?: number; error?: string }>(
    cPath('/settings/test-mail'),
    to ? { to } : {},
  );
}

export function setTelegramWebhook(): Promise<{
  ok?: boolean;
  webhook_url?: string;
  webhook_base_url?: string;
}> {
  return apiPost<{ ok?: boolean; webhook_url?: string; webhook_base_url?: string }>(
    cPath('/settings/tg-webhook'),
  );
}

export function getMailTemplateThemes(): Promise<string[]> {
  return apiGet<string[]>(cPath('/mail-templates/themes'));
}

export function getMailTemplates(): Promise<MailTemplateSummaryDTO[]> {
  return apiGet<MailTemplateSummaryDTO[]>(cPath('/mail-templates'));
}

export function getMailTemplate(name: string): Promise<MailTemplateDetailDTO> {
  return apiGet<MailTemplateDetailDTO>(cPath(`/mail-templates/${encodeURIComponent(name)}`));
}

export function saveMailTemplate(
  name: string,
  payload: { subject: string; content: string },
): Promise<{ saved: boolean }> {
  return apiPut<{ saved: boolean }>(cPath(`/mail-templates/${encodeURIComponent(name)}`), payload);
}

export function resetMailTemplate(name: string): Promise<MailTemplateDetailDTO> {
  return apiPost<MailTemplateDetailDTO>(cPath(`/mail-templates/${encodeURIComponent(name)}/reset`));
}

export function testMailTemplate(
  name: string,
  to?: string,
): Promise<{ sent: boolean; error?: string }> {
  return apiPost<{ sent: boolean; error?: string }>(
    cPath(`/mail-templates/${encodeURIComponent(name)}/test`),
    to ? { to } : {},
  );
}

export function getSubscribeTemplates(): Promise<SubscribeTemplateDTO[]> {
  return apiGet<SubscribeTemplateDTO[]>(cPath('/sub-templates'));
}

export function saveSubscribeTemplate(
  client: SubscribeTemplateClient,
  content: string,
): Promise<{ saved: boolean }> {
  return apiPut<{ saved: boolean }>(cPath(`/sub-templates/${encodeURIComponent(client)}`), {
    content,
  });
}

// ============================================================================
// 3. Payment Gateways, Extensions & Appearance
// ============================================================================

export function getConsoleGateways(): Promise<ConsoleGatewayDTO[]> {
  return apiGet<ConsoleGatewayDTO[]>(cPath('/gateways'));
}

export function getGatewayDrivers(): Promise<string[]> {
  return apiGet<string[]>(cPath('/gateways/drivers'));
}

export type { GatewayDriverFieldSchema };

export function getGatewayDriverSchema(driver: string): Promise<GatewayDriverFieldSchema[]> {
  return apiGet<GatewayDriverFieldSchema[]>(
    cPath(`/gateways/drivers/${encodeURIComponent(driver)}/schema`),
  );
}

export function createGateway(payload: ConsoleGatewaySavePayload): Promise<ConsoleGatewayDTO> {
  return apiPost<ConsoleGatewayDTO>(cPath('/gateways'), payload);
}

export function updateGateway(
  id: number,
  payload: ConsoleGatewaySavePayload,
): Promise<ConsoleGatewayDTO> {
  return apiPut<ConsoleGatewayDTO>(cPath(`/gateways/${id}`), payload);
}

export function toggleGateway(id: number): Promise<{ enable: boolean }> {
  return apiPatch<{ enable: boolean }>(cPath(`/gateways/${id}/toggle`));
}

export function deleteGateway(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/gateways/${id}`));
}

export function reorderGateways(ids: number[]): Promise<{ reordered: boolean }> {
  return apiPut<{ reordered: boolean }>(cPath('/gateways/reorder'), { ids });
}

export function getExtensionTypes(): Promise<Array<{ key: string; label: string }>> {
  return apiGet<Array<{ key: string; label: string }>>(cPath('/extensions/types'));
}

export function getExtensions(params?: {
  type?: string;
  status?: string;
  q?: string;
}): Promise<ExtensionPluginDTO[]> {
  return apiGet<ExtensionPluginDTO[]>(cPath('/extensions'), params);
}

export function getExtensionConfig(code: string): Promise<{
  schema: ExtensionConfigField[];
  config: Record<string, unknown>;
}> {
  return apiGet<{ schema: ExtensionConfigField[]; config: Record<string, unknown> }>(
    cPath(`/extensions/${encodeURIComponent(code)}/config`),
  );
}

export function saveExtensionConfig(
  code: string,
  config: Record<string, unknown>,
): Promise<{ saved: boolean }> {
  return apiPut<{ saved: boolean }>(cPath(`/extensions/${encodeURIComponent(code)}/config`), {
    config,
  });
}

export function extensionAction(
  code: string,
  action: 'install' | 'uninstall' | 'enable' | 'disable',
): Promise<{ ok: boolean }> {
  return apiPost<{ ok: boolean }>(cPath(`/extensions/${encodeURIComponent(code)}/${action}`));
}

export function getAppearance(): Promise<AppearanceConfigDTO> {
  return apiGet<AppearanceConfigDTO>(cPath('/appearance'));
}

export function saveAppearance(
  payload: Partial<AppearanceConfigDTO>,
): Promise<AppearanceConfigDTO> {
  return apiPut<AppearanceConfigDTO>(cPath('/appearance/branding'), payload);
}

export function uploadAppearanceFavicon(
  payload:
    | FormData
    | {
        action?: 'regenerate' | 'reset';
        mode?: 'generated' | 'custom';
        seed?: string;
        regenerate?: boolean;
        data?: string;
        mime?: string;
      },
): Promise<AppearanceFaviconResponseDTO> {
  return apiPost<AppearanceFaviconResponseDTO>(cPath('/appearance/favicon'), payload);
}

// ============================================================================
// 4. Nodes, Permission Groups, Route Rules & Host Machines
// ============================================================================

export function getConsoleNodes(params?: {
  type?: string;
  machine_id?: number | string;
  group_id?: number | string;
  q?: string;
}): Promise<ConsoleNodeDTO[]> {
  return apiGet<ConsoleNodeDTO[]>(cPath('/nodes'), params);
}

export function createNode(payload: ConsoleNodeSavePayload): Promise<ConsoleNodeDTO> {
  return apiPost<ConsoleNodeDTO>(cPath('/nodes'), payload);
}

export function updateNode(id: number, payload: ConsoleNodeSavePayload): Promise<ConsoleNodeDTO> {
  return apiPut<ConsoleNodeDTO>(cPath(`/nodes/${id}`), payload);
}

export function patchNode(
  id: number,
  payload: { show?: boolean; enabled?: boolean; machine_id?: number | null },
): Promise<ConsoleNodeDTO> {
  return apiPatch<ConsoleNodeDTO>(cPath(`/nodes/${id}`), payload);
}

export function copyNode(id: number): Promise<ConsoleNodeDTO> {
  return apiPost<ConsoleNodeDTO>(cPath(`/nodes/${id}/copy`));
}

export function deleteNode(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/nodes/${id}`));
}

export function reorderNodes(ids: number[]): Promise<{ reordered: boolean }> {
  return apiPut<{ reordered: boolean }>(cPath('/nodes/reorder'), { ids });
}

export function batchUpdateNodes(payload: {
  ids: number[];
  show?: boolean;
  enabled?: boolean;
}): Promise<{ updated: number }> {
  return apiPost<{ updated: number }>(cPath('/nodes/batch-update'), payload);
}

export function batchDeleteNodes(ids: number[]): Promise<{ deleted: number }> {
  return apiPost<{ deleted: number }>(cPath('/nodes/batch-delete'), { ids });
}

export function resetNodeTraffic(id: number): Promise<{ reset: boolean }> {
  return apiPost<{ reset: boolean }>(cPath(`/nodes/${id}/reset-traffic`));
}

export function batchResetNodeTraffic(ids: number[]): Promise<{ reset: number }> {
  return apiPost<{ reset: number }>(cPath('/nodes/batch-reset-traffic'), { ids });
}

export function generateEchKey(): Promise<KeygenEchResponse> {
  return apiPost<KeygenEchResponse>(cPath('/nodes/keygen/ech'));
}

export function generateRealityKey(): Promise<KeygenRealityResponse> {
  return apiPost<KeygenRealityResponse>(cPath('/nodes/keygen/reality'));
}

export function getNodeAgentConfig(
  id: number,
  params: { format: string; mode: 'native' | 'bridge' },
): Promise<AgentConfigResponse> {
  return apiGet<AgentConfigResponse>(cPath(`/nodes/${id}/agent-config`), params);
}

// Permission Groups
export function getGroups(): Promise<PermissionGroupDTO[]> {
  return apiGet<PermissionGroupDTO[]>(cPath('/groups'));
}

export function createGroup(name: string): Promise<PermissionGroupDTO> {
  return apiPost<PermissionGroupDTO>(cPath('/groups'), { name });
}

export function updateGroup(id: number, name: string): Promise<PermissionGroupDTO> {
  return apiPut<PermissionGroupDTO>(cPath(`/groups/${id}`), { name });
}

export function deleteGroup(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/groups/${id}`));
}

// Route Rules
export function getRoutes(): Promise<RouteRuleDTO[]> {
  return apiGet<RouteRuleDTO[]>(cPath('/routes'));
}

export function createRoute(payload: {
  remarks: string;
  match: string[];
  action: RouteAction;
  action_value?: string | null;
}): Promise<RouteRuleDTO> {
  return apiPost<RouteRuleDTO>(cPath('/routes'), payload);
}

export function updateRoute(
  id: number,
  payload: {
    remarks: string;
    match: string[];
    action: RouteAction;
    action_value?: string | null;
  },
): Promise<RouteRuleDTO> {
  return apiPut<RouteRuleDTO>(cPath(`/routes/${id}`), payload);
}

export function deleteRoute(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/routes/${id}`));
}

// Host Machines
export function getHosts(params?: { q?: string }): Promise<ConsoleHostDTO[]> {
  return apiGet<ConsoleHostDTO[]>(cPath('/hosts'), params);
}

export function createHost(payload: ConsoleHostSavePayload): Promise<ConsoleHostDTO> {
  return apiPost<ConsoleHostDTO>(cPath('/hosts'), payload);
}

export function updateHost(id: number, payload: ConsoleHostSavePayload): Promise<ConsoleHostDTO> {
  return apiPut<ConsoleHostDTO>(cPath(`/hosts/${id}`), payload);
}

export function deleteHost(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/hosts/${id}`));
}

export function getHostToken(id: number): Promise<HostTokenResponse> {
  return apiGet<HostTokenResponse>(cPath(`/hosts/${id}/token`));
}

export function rotateHostToken(id: number): Promise<HostTokenResponse> {
  return apiPost<HostTokenResponse>(cPath(`/hosts/${id}/token/rotate`));
}

export function getHostInstallCommand(id: number): Promise<HostInstallCommandResponse> {
  return apiGet<HostInstallCommandResponse>(cPath(`/hosts/${id}/install`));
}

export function getHostNodes(id: number): Promise<ConsoleNodeDTO[]> {
  return apiGet<ConsoleNodeDTO[]>(cPath(`/hosts/${id}/nodes`));
}

export function bindHostNodes(id: number, nodeIds: number[]): Promise<{ bound: number }> {
  return apiPost<{ bound: number }>(cPath(`/hosts/${id}/nodes/bind`), { node_ids: nodeIds });
}

export function unbindHostNodes(id: number, nodeIds: number[]): Promise<{ unbound: number }> {
  return apiPost<{ unbound: number }>(cPath(`/hosts/${id}/nodes/unbind`), { node_ids: nodeIds });
}

export function getHostMetrics(
  id: number,
  range: '1h' | '6h' | '24h' = '24h',
): Promise<HostLoadHistoryPointDTO[]> {
  return apiGet<HostLoadHistoryPointDTO[]>(cPath(`/hosts/${id}/metrics`), { range });
}

// ============================================================================
// 5. Plans, Orders, Vouchers & Gift Cards
// ============================================================================

export function getConsolePlans(): Promise<ConsolePlanDTO[]> {
  return apiGet<ConsolePlanDTO[]>(cPath('/plans'));
}

export function createPlan(payload: ConsolePlanSavePayload): Promise<ConsolePlanDTO> {
  return apiPost<ConsolePlanDTO>(cPath('/plans'), payload);
}

export function updatePlan(id: number, payload: ConsolePlanSavePayload): Promise<ConsolePlanDTO> {
  return apiPut<ConsolePlanDTO>(cPath(`/plans/${id}`), payload);
}

export function patchPlanFlags(
  id: number,
  payload: { show?: boolean; sell?: boolean; renew?: boolean },
): Promise<ConsolePlanDTO> {
  return apiPatch<ConsolePlanDTO>(cPath(`/plans/${id}/flags`), payload);
}

export function deletePlan(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/plans/${id}`));
}

export function reorderPlans(ids: number[]): Promise<{ reordered: boolean }> {
  return apiPut<{ reordered: boolean }>(cPath('/plans/reorder'), { ids });
}

export async function getConsoleOrders(
  params?: ConsoleListQueryParams & {
    status?: OrderStatus | '';
    type?: OrderType | '';
    commission_status?: CommissionStatus | '';
    user_id?: number | string;
    start_date?: string;
    end_date?: string;
  },
): Promise<PaginatedResult<ConsoleOrderDTO>> {
  const query: QueryParams = {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
    q: params?.q,
    sort: params?.sort,
    filter: params?.filter,
    status: params?.status === '' ? undefined : params?.status,
    type: params?.type === '' ? undefined : params?.type,
    commission_status:
      params?.commission_status === '' ? undefined : params?.commission_status,
    user_id: params?.user_id,
    start_date: params?.start_date,
    end_date: params?.end_date,
  };
  const res = await apiGetEnvelope<ConsoleOrderDTO[]>(cPath('/orders'), query);
  return toPaginated(res.data, res.meta, params?.page, params?.per_page);
}

export function getConsoleOrderDetail(idOrTradeNo: number | string): Promise<ConsoleOrderDetailDTO> {
  return apiGet<ConsoleOrderDetailDTO>(cPath(`/orders/${encodeURIComponent(String(idOrTradeNo))}`));
}

export function assignOrder(payload: ConsoleOrderAssignPayload): Promise<ConsoleOrderDTO> {
  return apiPost<ConsoleOrderDTO>(cPath('/orders/assign'), payload);
}

export function markOrderPaid(
  tradeNo: string,
  callbackNo?: string,
): Promise<{ paid: boolean }> {
  return apiPost<{ paid: boolean }>(
    cPath(`/orders/${encodeURIComponent(tradeNo)}/mark-paid`),
    callbackNo ? { callback_no: callbackNo } : {},
  );
}

export function cancelConsoleOrder(tradeNo: string): Promise<{ cancelled: boolean }> {
  return apiPost<{ cancelled: boolean }>(cPath(`/orders/${encodeURIComponent(tradeNo)}/cancel`));
}

export function updateOrderCommission(
  tradeNo: string,
  commissionStatus: CommissionStatus,
): Promise<{ updated: boolean }> {
  return apiPatch<{ updated: boolean }>(
    cPath(`/orders/${encodeURIComponent(tradeNo)}/commission`),
    { commission_status: commissionStatus },
  );
}

export async function getVouchers(params?: ListQueryParams & { type?: 1 | 2 | '' }): Promise<
  PaginatedResult<ConsoleVoucherDTO>
> {
  const res = await apiGetEnvelope<ConsoleVoucherDTO[]>(cPath('/vouchers'), {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
    q: params?.q,
    sort: params?.sort,
    type: params?.type === '' ? undefined : params?.type,
  });
  return toPaginated(res.data, res.meta, params?.page, params?.per_page);
}

export function createVoucher(payload: ConsoleVoucherSavePayload): Promise<ConsoleVoucherDTO> {
  return apiPost<ConsoleVoucherDTO>(cPath('/vouchers'), payload);
}

export function updateVoucher(
  id: number,
  payload: ConsoleVoucherSavePayload,
): Promise<ConsoleVoucherDTO> {
  return apiPut<ConsoleVoucherDTO>(cPath(`/vouchers/${id}`), payload);
}

export function toggleVoucher(id: number): Promise<{ show: boolean }> {
  return apiPatch<{ show: boolean }>(cPath(`/vouchers/${id}/toggle`));
}

export function deleteVoucher(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/vouchers/${id}`));
}

export function batchGenerateVouchers(
  payload: ConsoleVoucherSavePayload,
): Promise<{ codes: string[] }> {
  return apiPost<{ codes: string[] }>(cPath('/vouchers/batch'), payload);
}

export function batchGenerateVouchersCsv(payload: ConsoleVoucherSavePayload): Promise<void> {
  return apiDownload(cPath('/vouchers/batch'), {
    method: 'POST',
    query: { format: 'csv' },
    body: payload,
    filename: 'vouchers-batch.csv',
  });
}

// Gift Cards
export function getConsoleGiftCardTypes(): Promise<GiftCardTypeDTO[]> {
  return apiGet<GiftCardTypeDTO[]>(cPath('/cards/types'));
}

export function getGiftCardTemplates(): Promise<ConsoleGiftCardTemplateDTO[]> {
  return apiGet<ConsoleGiftCardTemplateDTO[]>(cPath('/cards/templates'));
}

export function createGiftCardTemplate(
  payload: Omit<ConsoleGiftCardTemplateDTO, 'id' | 'created_at' | 'updated_at'>,
): Promise<ConsoleGiftCardTemplateDTO> {
  return apiPost<ConsoleGiftCardTemplateDTO>(cPath('/cards/templates'), payload);
}

export function updateGiftCardTemplate(
  id: number,
  payload: Omit<ConsoleGiftCardTemplateDTO, 'id' | 'created_at' | 'updated_at'>,
): Promise<ConsoleGiftCardTemplateDTO> {
  return apiPut<ConsoleGiftCardTemplateDTO>(cPath(`/cards/templates/${id}`), payload);
}

export function deleteGiftCardTemplate(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/cards/templates/${id}`));
}

export async function getGiftCardCodes(params?: {
  page?: number;
  per_page?: ConsolePerPage;
  template_id?: number | string;
  status?: number | string;
  q?: string;
}): Promise<PaginatedResult<ConsoleGiftCardCodeDTO>> {
  const res = await apiGetEnvelope<ConsoleGiftCardCodeDTO[]>(cPath('/cards/codes'), {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
    template_id: params?.template_id === '' ? undefined : params?.template_id,
    status: params?.status === '' ? undefined : params?.status,
    q: params?.q,
  });
  return toPaginated(res.data, res.meta, params?.page, params?.per_page);
}

export function generateGiftCardCodes(
  payload: ConsoleGiftCardCodeGeneratePayload,
): Promise<{ codes: string[]; count: number }> {
  return apiPost<{ codes: string[]; count: number }>(cPath('/cards/codes/generate'), payload);
}

export function patchGiftCardCode(
  id: number,
  payload: { status: 0 | 2 },
): Promise<ConsoleGiftCardCodeDTO> {
  return apiPatch<ConsoleGiftCardCodeDTO>(cPath(`/cards/codes/${id}`), payload);
}

export function deleteGiftCardCode(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/cards/codes/${id}`));
}

export function exportGiftCardCodes(params?: {
  template_id?: number | string;
  status?: number | string;
  format?: 'csv' | 'txt';
}): Promise<void> {
  const fmt = params?.format ?? 'csv';
  return apiDownload(cPath('/cards/codes/export'), {
    method: 'GET',
    query: {
      template_id: params?.template_id === '' ? undefined : params?.template_id,
      status: params?.status === '' ? undefined : params?.status,
      format: fmt,
    },
    filename: `gift-card-codes.${fmt}`,
  });
}

export async function getGiftCardUsages(params?: {
  page?: number;
  per_page?: ConsolePerPage;
  q?: string;
  template_id?: number | string;
}): Promise<PaginatedResult<ConsoleGiftCardUsageDTO>> {
  const res = await apiGetEnvelope<ConsoleGiftCardUsageDTO[]>(cPath('/cards/usages'), {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
    q: params?.q,
    template_id: params?.template_id === '' ? undefined : params?.template_id,
  });
  return toPaginated(res.data, res.meta, params?.page, params?.per_page);
}

export function getGiftCardStats(params?: {
  start_date?: string;
  end_date?: string;
}): Promise<ConsoleGiftCardStatsDTO> {
  return apiGet<ConsoleGiftCardStatsDTO>(cPath('/cards/stats'), params);
}

// ============================================================================
// 6. Users, Traffic Resets, Cases, Bulletins & Docs
// ============================================================================

export async function getConsoleUsers(
  params?: ConsoleListQueryParams,
): Promise<PaginatedResult<ConsoleUserDTO>> {
  const res = await apiGetEnvelope<ConsoleUserDTO[]>(
    cPath('/users'),
    toListQuery({
      page: params?.page ?? 1,
      per_page: params?.per_page ?? 20,
      q: params?.q,
      sort: params?.sort,
      filter: params?.filter,
    }),
  );
  return toPaginated(res.data, res.meta, params?.page, params?.per_page);
}

export function getConsoleUser(id: number): Promise<ConsoleUserDTO> {
  return apiGet<ConsoleUserDTO>(cPath(`/users/${id}`));
}

export function createConsoleUser(
  payload: ConsoleUserCreatePayload,
): Promise<ConsoleUserCreateResponseDTO> {
  return apiPost<ConsoleUserCreateResponseDTO>(cPath('/users'), payload);
}

export function updateConsoleUser(
  id: number,
  payload: ConsoleUserUpdatePayload,
): Promise<ConsoleUserDTO> {
  return apiPut<ConsoleUserDTO>(cPath(`/users/${id}`), payload);
}

export function generateConsoleUsers(
  payload: ConsoleUserGeneratePayload,
): Promise<{ users: ConsoleGeneratedUserDTO[] }> {
  return apiPost<{ users: ConsoleGeneratedUserDTO[] }>(
    cPath('/users/generate'),
    payload,
  );
}

export function exportUsersCsv(filter?: FilterRule[]): Promise<void> {
  return apiDownload(cPath('/users/export'), {
    method: 'POST',
    body: { filter: filter ?? [] },
    filename: 'users-export.csv',
  });
}

export function broadcastUsersMail(
  payload: ConsoleUserBroadcastPayload,
): Promise<{ queued: number }> {
  return apiPost<{ queued: number }>(cPath('/users/broadcast'), payload);
}

export function batchBanUsers(payload: {
  filter?: FilterRule[];
  ids?: number[];
  banned?: boolean;
}): Promise<{ affected: number }> {
  return apiPost<{ affected: number }>(cPath('/users/batch-ban'), payload);
}

export function rotateUserSecret(
  id: number,
): Promise<{ uuid: string; token: string; subscribe_url?: string }> {
  return apiPost<{ uuid: string; token: string; subscribe_url?: string }>(
    cPath(`/users/${id}/rotate`),
  );
}

export function setUserInviter(
  id: number,
  inviterEmail: string | null,
): Promise<{ updated: boolean }> {
  return apiPut<{ updated: boolean }>(cPath(`/users/${id}/inviter`), {
    inviter_email: inviterEmail,
  });
}

export function impersonateUser(id: number): Promise<HandoffUrlResponse> {
  return apiPost<HandoffUrlResponse>(cPath(`/users/${id}/impersonate`));
}

export function deleteConsoleUser(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/users/${id}`));
}

// Traffic Resets
export async function getTrafficResetLogs(params?: {
  page?: number;
  per_page?: ConsolePerPage;
  q?: string;
  reset_type?: string;
  trigger_source?: string;
  start_date?: string;
  end_date?: string;
}): Promise<PaginatedResult<TrafficResetLogDTO>> {
  const res = await apiGetEnvelope<TrafficResetLogDTO[]>(cPath('/ops/traffic-resets'), {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
    q: params?.q,
    reset_type: params?.reset_type,
    trigger_source: params?.trigger_source,
    start_date: params?.start_date,
    end_date: params?.end_date,
  });
  return toPaginated(res.data, res.meta, params?.page, params?.per_page);
}

export function getTrafficResetStats(days = 30): Promise<TrafficResetStatsDTO> {
  return apiGet<TrafficResetStatsDTO>(cPath('/ops/traffic-resets/stats'), { days });
}

export function getUserResetHistory(id: number): Promise<TrafficResetLogDTO[]> {
  return apiGet<TrafficResetLogDTO[]>(cPath(`/users/${id}/reset-history`));
}

export function resetUserTraffic(id: number, reason?: string): Promise<{ reset: boolean }> {
  return apiPost<{ reset: boolean }>(
    cPath(`/users/${id}/reset-traffic`),
    reason ? { reason } : {},
  );
}

// Cases / Tickets
export async function getConsoleCases(params?: {
  page?: number;
  per_page?: number;
  status?: TicketStatus | '';
  level?: TicketLevel | '';
  q?: string;
}): Promise<PaginatedResult<ConsoleCaseDTO>> {
  const res = await apiGetEnvelope<ConsoleCaseDTO[]>(cPath('/cases'), {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 25,
    status: params?.status === '' ? undefined : params?.status,
    level: params?.level === '' ? undefined : params?.level,
    q: params?.q,
  });
  return toPaginated(res.data, res.meta, params?.page, params?.per_page);
}

export function getConsoleCaseDetail(id: number): Promise<ConsoleCaseDetailDTO> {
  return apiGet<ConsoleCaseDetailDTO>(cPath(`/cases/${id}`));
}

export function replyConsoleCase(id: number, message: string): Promise<{ sent: boolean }> {
  return apiPost<{ sent: boolean }>(cPath(`/cases/${id}/messages`), { message });
}

export function closeConsoleCase(id: number): Promise<{ closed: boolean }> {
  return apiPost<{ closed: boolean }>(cPath(`/cases/${id}/close`));
}

// Bulletins / Notices
export function getConsoleBulletins(): Promise<ConsoleBulletinDTO[]> {
  return apiGet<ConsoleBulletinDTO[]>(cPath('/bulletins'));
}

export function createBulletin(payload: ConsoleBulletinSavePayload): Promise<ConsoleBulletinDTO> {
  return apiPost<ConsoleBulletinDTO>(cPath('/bulletins'), payload);
}

export function updateBulletin(
  id: number,
  payload: ConsoleBulletinSavePayload,
): Promise<ConsoleBulletinDTO> {
  return apiPut<ConsoleBulletinDTO>(cPath(`/bulletins/${id}`), payload);
}

export function toggleBulletin(id: number): Promise<{ show: boolean }> {
  return apiPatch<{ show: boolean }>(cPath(`/bulletins/${id}/toggle`));
}

export function deleteBulletin(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/bulletins/${id}`));
}

export function reorderBulletins(ids: number[]): Promise<{ reordered: boolean }> {
  return apiPut<{ reordered: boolean }>(cPath('/bulletins/reorder'), { ids });
}

// Knowledge Base Docs
export function getConsoleDocs(params?: {
  lang?: string;
  q?: string;
}): Promise<ConsoleDocDTO[]> {
  return apiGet<ConsoleDocDTO[]>(cPath('/docs'), params);
}

export function getConsoleDocCategories(lang?: string): Promise<string[]> {
  return apiGet<string[]>(cPath('/docs/categories'), lang ? { lang } : undefined);
}

export function getConsoleDoc(id: number): Promise<ConsoleDocDTO> {
  return apiGet<ConsoleDocDTO>(cPath(`/docs/${id}`));
}

export function createDoc(payload: ConsoleDocSavePayload): Promise<ConsoleDocDTO> {
  return apiPost<ConsoleDocDTO>(cPath('/docs'), payload);
}

export function updateDoc(id: number, payload: ConsoleDocSavePayload): Promise<ConsoleDocDTO> {
  return apiPut<ConsoleDocDTO>(cPath(`/docs/${id}`), payload);
}

export function toggleDoc(id: number): Promise<{ show: boolean }> {
  return apiPatch<{ show: boolean }>(cPath(`/docs/${id}/toggle`));
}

export function deleteDoc(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/docs/${id}`));
}

export function reorderDocs(ids: number[]): Promise<{ reordered: boolean }> {
  return apiPut<{ reordered: boolean }>(cPath('/docs/reorder'), { ids });
}

// ============================================================================
// 7. Legacy v2_* Panel Migration Wizard
// ============================================================================

export function inspectMigrationSource(
  payload: MigrationInspectRequest,
): Promise<MigrationInspectReportDTO> {
  return apiPost<MigrationInspectReportDTO>(cPath('/migration/inspect'), payload);
}

export function runMigrationImport(
  payload: MigrationImportRequest | FormData,
): Promise<MigrationImportResultDTO> {
  return apiPost<MigrationImportResultDTO>(cPath('/migration/import'), payload);
}

export function exportMigrationSnapshot(): Promise<void> {
  return apiDownload(cPath('/migration/export'), {
    method: 'GET',
    filename: 'panel-snapshot.jsonl.gz',
  });
}

export function getMigrationFleetConfigs(params: {
  format: string;
  mode: 'native' | 'bridge';
}): Promise<MigrationFleetConfigEntryDTO[]> {
  return apiGet<MigrationFleetConfigEntryDTO[]>(cPath('/migration/fleet-configs'), params);
}

export function getMigrationBridgeStatus(): Promise<MigrationBridgeStatusDTO> {
  return apiGet<MigrationBridgeStatusDTO>(cPath('/migration/bridge-status'));
}

export function updateMigrationBridgeConfig(
  payload: MigrationBridgeConfigPayload,
): Promise<MigrationBridgeStatusDTO> {
  return apiPut<MigrationBridgeStatusDTO>(cPath('/migration/bridge-config'), payload);
}

// ============================================================================
// 8. Client App Releases & Dynamic Remote Config
// ============================================================================

export function fetchReleases(): Promise<AppReleaseListResponse> {
  return apiGet<AppReleaseListResponse>(cPath('/releases'));
}

export function uploadRelease(
  payload: FormData | AppReleaseCreateInput,
  onProgress?: UploadProgressCallback,
  signal?: AbortSignal,
): Promise<AppReleaseItem> {
  if (payload instanceof FormData) {
    return apiUploadWithProgress<AppReleaseItem>(cPath('/releases'), {
      method: 'POST',
      body: payload,
      onProgress,
      signal,
    });
  }

  if (payload.storage_mode === 'external' && !payload.file) {
    return apiUploadWithProgress<AppReleaseItem>(cPath('/releases'), {
      method: 'POST',
      body: {
        platform: payload.platform,
        version: payload.version,
        description: payload.description,
        release_notes: payload.release_notes ?? '',
        force_update: Boolean(payload.force_update),
        direct_download: payload.direct_download !== false,
        active: payload.active !== false,
        storage_mode: 'external',
        external_url: payload.external_url ?? '',
        sha256: payload.sha256 ?? '',
        file_size: payload.file_size ?? 0,
      },
      onProgress,
      signal,
    });
  }

  const form = new FormData();
  form.append('platform', payload.platform);
  form.append('version', payload.version);
  form.append('description', payload.description);
  form.append('release_notes', payload.release_notes ?? '');
  form.append('force_update', payload.force_update ? 'true' : 'false');
  form.append('direct_download', payload.direct_download !== false ? 'true' : 'false');
  form.append('active', payload.active !== false ? 'true' : 'false');
  form.append('storage_mode', payload.storage_mode);
  if (payload.external_url) {
    form.append('external_url', payload.external_url);
  }
  if (payload.sha256) {
    form.append('sha256', payload.sha256);
  }
  if (payload.file_size !== undefined && payload.file_size > 0) {
    form.append('file_size', String(payload.file_size));
  }
  if (payload.file) {
    form.append('file', payload.file, payload.file.name);
  }

  return apiUploadWithProgress<AppReleaseItem>(cPath('/releases'), {
    method: 'POST',
    body: form,
    onProgress,
    signal,
  });
}

export function updateRelease(
  id: number,
  payload: AppReleaseUpdateInput,
): Promise<AppReleaseItem> {
  return apiPut<AppReleaseItem>(cPath(`/releases/${id}`), payload);
}

export function replaceReleaseFile(
  id: number,
  file: File,
  onProgress?: UploadProgressCallback,
  signal?: AbortSignal,
): Promise<AppReleaseItem> {
  const form = new FormData();
  form.append('file', file, file.name);
  return apiUploadWithProgress<AppReleaseItem>(cPath(`/releases/${id}/file`), {
    method: 'POST',
    body: form,
    onProgress,
    signal,
  });
}

export function activateRelease(id: number): Promise<AppReleaseItem> {
  return apiPost<AppReleaseItem>(cPath(`/releases/${id}/activate`));
}

export function deleteRelease(id: number): Promise<{ deleted: boolean }> {
  return apiDelete<{ deleted: boolean }>(cPath(`/releases/${id}`));
}

export function saveClientRemoteConfig(
  payload: ClientRemoteConfigSettings,
): Promise<{
  client_config: ClientRemoteConfigSettings;
  generated_config: Record<string, unknown>;
}> {
  return apiPut<{
    client_config: ClientRemoteConfigSettings;
    generated_config: Record<string, unknown>;
  }>(cPath('/releases/client-config'), payload);
}
