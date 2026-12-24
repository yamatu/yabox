import { apiDelete, apiGet, apiGetEnvelope, apiPatch, apiPost } from './client';
import type { OrderStatus, PaginatedResult, TicketStatus } from '@/types/common';
import type {
  ActiveSessionDTO,
  BulletinDTO,
  CaseCreatePayload,
  CaseDetailDTO,
  CaseDTO,
  DocDetailDTO,
  DocsListResponse,
  GiftCardPreviewDTO,
  GiftCardRedeemResultDTO,
  GiftCardTypeDTO,
  GiftCardUsageDTO,
  HandoffUrlResponse,
  InviteCodeDTO,
  OrderCancelResponse,
  OrderCreatePayload,
  OrderCreateResponse,
  OrderDetailDTO,
  OrderDTO,
  OrderPayPayload,
  OrderPayResponse,
  OrderStateDTO,
  PlanDTO,
  PortalEndpointDTO,
  PortalGatewayDTO,
  ReferralLedgerEntryDTO,
  ReferralsOverviewDTO,
  RotateCredentialsResponse,
  TelegramBotInfoDTO,
  TrafficLogEntryDTO,
  UserAccessDTO,
  UserPrefsDTO,
  UserProfileDTO,
  UserStatusDTO,
  UserSummaryDTO,
  VoucherVerifyPayload,
  VoucherVerifyResponse,
  WalletTransferResponse,
  WalletWithdrawPayload,
  WalletWithdrawResponse,
} from '@/types/portal';

// Account, Profile, Sessions & Preferences
export function getProfile(): Promise<UserProfileDTO> {
  return apiGet<UserProfileDTO>('/me/profile');
}

export function updateProfile(payload: {
  remind_expire?: boolean;
  remind_traffic?: boolean;
}): Promise<{ updated: boolean }> {
  return apiPatch<{ updated: boolean }>('/me/profile', payload);
}

export function changePassword(payload: {
  old_password: string;
  new_password: string;
}): Promise<{ changed: boolean }> {
  return apiPost<{ changed: boolean }>('/me/password', payload);
}

export function getAuthStatus(): Promise<UserStatusDTO> {
  return apiGet<UserStatusDTO>('/me/status');
}

export function getUserSummary(): Promise<UserSummaryDTO> {
  return apiGet<UserSummaryDTO>('/me/summary');
}

export function rotateCredentials(): Promise<RotateCredentialsResponse> {
  return apiPost<RotateCredentialsResponse>('/me/credentials/rotate');
}

export function getActiveSessions(): Promise<ActiveSessionDTO[]> {
  return apiGet<ActiveSessionDTO[]>('/me/sessions');
}

export function revokeActiveSession(id: number | string): Promise<{ revoked: boolean }> {
  return apiDelete<{ revoked: boolean }>(`/me/sessions/${encodeURIComponent(String(id))}`);
}

export function createPortalHandoff(redirect?: string): Promise<HandoffUrlResponse> {
  return apiPost<HandoffUrlResponse>('/me/handoff', redirect ? { redirect } : {});
}

export function getUserPrefs(): Promise<UserPrefsDTO> {
  return apiGet<UserPrefsDTO>('/me/prefs');
}

export function getGatewayPublicKey(gatewayId: number): Promise<{ public_key: string }> {
  return apiGet<{ public_key: string }>(`/me/gateways/${gatewayId}/public-key`);
}

export function getTelegramBotInfo(): Promise<TelegramBotInfoDTO> {
  return apiGet<TelegramBotInfoDTO>('/me/tg/bot');
}

// Access, Endpoints & Traffic
export function getUserAccess(): Promise<UserAccessDTO> {
  return apiGet<UserAccessDTO>('/me/access');
}

export function getPortalEndpoints(): Promise<PortalEndpointDTO[]> {
  return apiGet<PortalEndpointDTO[]>('/me/endpoints');
}

export function getTrafficUsage(days = 30): Promise<TrafficLogEntryDTO[]> {
  return apiGet<TrafficLogEntryDTO[]>('/me/usage', { days });
}

// Plans, Vouchers, Orders, Gateways & Gift Cards
export function getPortalPlans(): Promise<PlanDTO[]> {
  return apiGet<PlanDTO[]>('/me/plans');
}

export function getPortalPlan(id: number): Promise<PlanDTO> {
  return apiGet<PlanDTO>(`/me/plans/${id}`);
}

export function verifyVoucher(payload: VoucherVerifyPayload): Promise<VoucherVerifyResponse> {
  return apiPost<VoucherVerifyResponse>('/me/vouchers/verify', payload);
}

export async function getOrders(params?: {
  status?: OrderStatus | '';
  page?: number;
  per_page?: number;
}): Promise<PaginatedResult<OrderDTO>> {
  const res = await apiGetEnvelope<OrderDTO[]>('/me/orders', {
    status: params?.status === '' ? undefined : params?.status,
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
  });
  const items = res.data ?? [];
  return {
    items,
    meta: res.meta ?? {
      page: params?.page ?? 1,
      per_page: params?.per_page ?? 20,
      total: items.length,
      total_pages: 1,
    },
  };
}

export function createOrder(payload: OrderCreatePayload): Promise<OrderCreateResponse> {
  return apiPost<OrderCreateResponse>('/me/orders', payload);
}

export function getOrderDetail(tradeNo: string): Promise<OrderDetailDTO> {
  return apiGet<OrderDetailDTO>(`/me/orders/${encodeURIComponent(tradeNo)}`);
}

export function getOrderState(tradeNo: string): Promise<OrderStateDTO> {
  return apiGet<OrderStateDTO>(`/me/orders/${encodeURIComponent(tradeNo)}/state`);
}

export function payOrder(tradeNo: string, payload: OrderPayPayload): Promise<OrderPayResponse> {
  return apiPost<OrderPayResponse>(`/me/orders/${encodeURIComponent(tradeNo)}/pay`, payload);
}

export function cancelOrder(tradeNo: string): Promise<OrderCancelResponse> {
  return apiPost<OrderCancelResponse>(`/me/orders/${encodeURIComponent(tradeNo)}/cancel`);
}

export function getGateways(): Promise<PortalGatewayDTO[]> {
  return apiGet<PortalGatewayDTO[]>('/me/gateways');
}

export function getGiftCardTypes(): Promise<GiftCardTypeDTO[]> {
  return apiGet<GiftCardTypeDTO[]>('/me/cards/types');
}

export function previewGiftCard(code: string): Promise<GiftCardPreviewDTO> {
  return apiPost<GiftCardPreviewDTO>('/me/cards/preview', { code });
}

export function redeemGiftCard(code: string): Promise<GiftCardRedeemResultDTO> {
  return apiPost<GiftCardRedeemResultDTO>('/me/cards/redeem', { code });
}

export async function getGiftCardHistory(params?: {
  page?: number;
  per_page?: number;
}): Promise<PaginatedResult<GiftCardUsageDTO>> {
  const res = await apiGetEnvelope<GiftCardUsageDTO[]>('/me/cards/history', {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
  });
  const items = res.data ?? [];
  return {
    items,
    meta: res.meta ?? {
      page: params?.page ?? 1,
      per_page: params?.per_page ?? 20,
      total: items.length,
      total_pages: 1,
    },
  };
}

export function getGiftCardHistoryDetail(id: number): Promise<GiftCardUsageDTO> {
  return apiGet<GiftCardUsageDTO>(`/me/cards/history/${id}`);
}

// Referrals, Wallet, Cases, Bulletins & Docs
export function getReferrals(): Promise<ReferralsOverviewDTO> {
  return apiGet<ReferralsOverviewDTO>('/me/referrals');
}

export function createInviteCode(): Promise<InviteCodeDTO> {
  return apiPost<InviteCodeDTO>('/me/referrals/codes');
}

export async function getReferralLedger(params?: {
  page?: number;
  per_page?: number;
}): Promise<PaginatedResult<ReferralLedgerEntryDTO>> {
  const res = await apiGetEnvelope<ReferralLedgerEntryDTO[]>('/me/referrals/ledger', {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
  });
  const items = res.data ?? [];
  return {
    items,
    meta: res.meta ?? {
      page: params?.page ?? 1,
      per_page: params?.per_page ?? 20,
      total: items.length,
      total_pages: 1,
    },
  };
}

export function transferCommission(amountCents: number): Promise<WalletTransferResponse> {
  return apiPost<WalletTransferResponse>('/me/wallet/transfer', { amount_cents: amountCents });
}

export function requestWithdrawal(payload: WalletWithdrawPayload): Promise<WalletWithdrawResponse> {
  return apiPost<WalletWithdrawResponse>('/me/wallet/withdraw', payload);
}

export function getCases(status?: TicketStatus | ''): Promise<CaseDTO[]> {
  return apiGet<CaseDTO[]>('/me/cases', { status: status === '' ? undefined : status });
}

export function createCase(payload: CaseCreatePayload): Promise<CaseDTO> {
  return apiPost<CaseDTO>('/me/cases', payload);
}

export function getCaseDetail(id: number): Promise<CaseDetailDTO> {
  return apiGet<CaseDetailDTO>(`/me/cases/${id}`);
}

export function replyCase(id: number, message: string): Promise<{ sent: boolean }> {
  return apiPost<{ sent: boolean }>(`/me/cases/${id}/messages`, { message });
}

export function closeCase(id: number): Promise<{ closed: boolean }> {
  return apiPost<{ closed: boolean }>(`/me/cases/${id}/close`);
}

export async function getBulletins(params?: {
  page?: number;
  per_page?: number;
}): Promise<PaginatedResult<BulletinDTO>> {
  const res = await apiGetEnvelope<BulletinDTO[]>('/me/bulletins', {
    page: params?.page ?? 1,
    per_page: params?.per_page ?? 20,
  });
  const items = res.data ?? [];
  return {
    items,
    meta: res.meta ?? {
      page: params?.page ?? 1,
      per_page: params?.per_page ?? 20,
      total: items.length,
      total_pages: 1,
    },
  };
}

export function getDocs(params?: { lang?: string; q?: string }): Promise<DocsListResponse> {
  return apiGet<DocsListResponse>('/me/docs', params);
}

export function getDocCategories(lang?: string): Promise<string[]> {
  return apiGet<string[]>('/me/docs/categories', lang ? { lang } : undefined);
}

export function getDocDetail(id: number, lang?: string): Promise<DocDetailDTO> {
  return apiGet<DocDetailDTO>(`/me/docs/${id}`, lang ? { lang } : undefined);
}
