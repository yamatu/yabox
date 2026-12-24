import { apiGet, apiPost } from './client';
import type {
  AuthSessionResponse,
  BootstrapConfig,
  MagicLinkPayload,
  RecoverPasswordPayload,
  SendOtpPayload,
  SendOtpResponse,
  SignInPayload,
  SignUpPayload,
  TelegramAuthPayload,
} from '@/types/common';
import type { HandoffUrlResponse, PlanDTO } from '@/types/portal';

// Public endpoints ({api}/pub/*)
export function fetchBootstrap(): Promise<BootstrapConfig> {
  return apiGet<BootstrapConfig>('/pub/bootstrap');
}

export function fetchPublicCatalog(): Promise<PlanDTO[]> {
  return apiGet<PlanDTO[]>('/pub/catalog');
}

export function recordVisit(refCode?: string): Promise<{ recorded: boolean }> {
  return apiPost<{ recorded: boolean }>('/pub/visit', refCode ? { ref_code: refCode } : {});
}

// Session & authentication endpoints ({api}/session/*)
export function signIn(payload: SignInPayload): Promise<AuthSessionResponse> {
  return apiPost<AuthSessionResponse>('/session/signin', payload);
}

export function signUp(payload: SignUpPayload): Promise<AuthSessionResponse> {
  return apiPost<AuthSessionResponse>('/session/signup', payload);
}

export function signOut(): Promise<{ signed_out: boolean }> {
  return apiPost<{ signed_out: boolean }>('/session/signout');
}

export function sendOtp(payload: SendOtpPayload): Promise<SendOtpResponse> {
  return apiPost<SendOtpResponse>('/session/otp', payload);
}

export function recoverPassword(payload: RecoverPasswordPayload): Promise<{ recovered: boolean }> {
  return apiPost<{ recovered: boolean }>('/session/recover', payload);
}

export function requestMagicLink(payload: MagicLinkPayload): Promise<{ sent: boolean }> {
  return apiPost<{ sent: boolean }>('/session/magic-link', payload);
}

export function exchangeSessionToken(params: {
  code?: string;
  token?: string;
  redirect?: string;
}): Promise<AuthSessionResponse> {
  return apiGet<AuthSessionResponse>('/session/exchange', params);
}

export function createSessionHandoff(redirect?: string): Promise<HandoffUrlResponse> {
  return apiPost<HandoffUrlResponse>('/session/handoff', redirect ? { redirect } : {});
}

export function signInWithTelegram(payload: TelegramAuthPayload): Promise<AuthSessionResponse> {
  return apiPost<AuthSessionResponse>('/session/oauth/tg', payload);
}
