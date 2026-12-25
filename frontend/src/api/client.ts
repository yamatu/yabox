import { runtime } from '@/lib/runtime';
import { useSessionStore } from '@/stores/session';
import type { ApiEnvelope, FilterRule, PaginationMeta } from '@/types/common';

export type { ApiEnvelope, PaginationMeta };

export type QueryValue =
  | string
  | number
  | boolean
  | undefined
  | null
  | FilterRule[];

export type QueryParams = Record<string, QueryValue>;

export class ApiError extends Error {
  status: number;
  code: string;
  fields?: Record<string, string>;

  constructor(
    status: number,
    code: string,
    message: string,
    fields?: Record<string, string>,
  ) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.fields = fields;
  }
}

export function buildApiUrl(path: string, query?: QueryParams): string {
  const normalizedPath = path.startsWith('/') ? path : `/${path}`;
  let url = `${runtime.apiPrefix}${normalizedPath}`;

  if (query) {
    const params = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) {
      if (v === undefined || v === null || v === '') continue;
      if (Array.isArray(v)) {
        if (v.length > 0) {
          params.set(k, JSON.stringify(v));
        }
      } else {
        params.set(k, String(v));
      }
    }
    const qs = params.toString();
    if (qs) {
      url += `?${qs}`;
    }
  }

  return url;
}

export interface ApiRequestOptions extends Omit<RequestInit, 'body'> {
  query?: QueryParams;
  body?: unknown;
  skipAuthCleanup?: boolean;
}

export async function apiFetch<T>(
  path: string,
  options: ApiRequestOptions = {},
): Promise<ApiEnvelope<T>> {
  const { query, headers, body, skipAuthCleanup, ...rest } = options;
  const url = buildApiUrl(path, query);

  const reqHeaders = new Headers(headers);
  const { token, locale } = useSessionStore.getState();

  if (token && !reqHeaders.has(runtime.authHeader)) {
    reqHeaders.set(runtime.authHeader, token);
  }
  if (locale && !reqHeaders.has('Accept-Language')) {
    reqHeaders.set('Accept-Language', locale);
  }

  let serializedBody: BodyInit | undefined;
  if (body instanceof FormData || body instanceof Blob || typeof body === 'string') {
    serializedBody = body;
  } else if (body !== undefined) {
    if (!reqHeaders.has('Content-Type')) {
      reqHeaders.set('Content-Type', 'application/json');
    }
    serializedBody = JSON.stringify(body);
  }

  const res = await fetch(url, {
    credentials: 'same-origin',
    ...rest,
    headers: reqHeaders,
    body: serializedBody,
  });

  if (res.status === 204 || res.status === 304) {
    return { ok: true };
  }

  const text = await res.text();
  let payload: ApiEnvelope<T> | null = null;
  try {
    payload = text ? (JSON.parse(text) as ApiEnvelope<T>) : null;
  } catch {
    payload = null;
  }

  if (!res.ok || (payload && payload.ok === false)) {
    if (res.status === 401 && !skipAuthCleanup) {
      useSessionStore.getState().clearSession();
    }
    throw new ApiError(
      res.status,
      payload?.code || `HTTP_${res.status}`,
      payload?.message || res.statusText || 'Request failed',
      payload?.fields,
    );
  }

  return payload ?? { ok: true };
}

export async function apiGet<T>(path: string, query?: QueryParams): Promise<T> {
  const res = await apiFetch<T>(path, { method: 'GET', query });
  return res.data as T;
}

export async function apiGetEnvelope<T>(
  path: string,
  query?: QueryParams,
): Promise<ApiEnvelope<T>> {
  return apiFetch<T>(path, { method: 'GET', query });
}

export async function apiPost<T>(
  path: string,
  body?: unknown,
  query?: QueryParams,
): Promise<T> {
  const res = await apiFetch<T>(path, { method: 'POST', body, query });
  return res.data as T;
}

export async function apiPut<T>(
  path: string,
  body?: unknown,
  query?: QueryParams,
): Promise<T> {
  const res = await apiFetch<T>(path, { method: 'PUT', body, query });
  return res.data as T;
}

export async function apiPatch<T>(
  path: string,
  body?: unknown,
  query?: QueryParams,
): Promise<T> {
  const res = await apiFetch<T>(path, { method: 'PATCH', body, query });
  return res.data as T;
}

export async function apiDelete<T>(path: string, query?: QueryParams): Promise<T> {
  const res = await apiFetch<T>(path, { method: 'DELETE', query });
  return res.data as T;
}

export async function apiDownload(
  path: string,
  options: { method?: 'GET' | 'POST'; query?: QueryParams; body?: unknown; filename?: string } = {},
): Promise<void> {
  const url = buildApiUrl(path, options.query);
  const { token, locale } = useSessionStore.getState();
  const reqHeaders = new Headers();
  if (token) reqHeaders.set(runtime.authHeader, token);
  if (locale) reqHeaders.set('Accept-Language', locale);

  let serializedBody: BodyInit | undefined;
  if (options.body !== undefined) {
    reqHeaders.set('Content-Type', 'application/json');
    serializedBody = JSON.stringify(options.body);
  }

  const res = await fetch(url, {
    method: options.method ?? 'GET',
    credentials: 'same-origin',
    headers: reqHeaders,
    body: serializedBody,
  });

  if (!res.ok) {
    if (res.status === 401) useSessionStore.getState().clearSession();
    throw new ApiError(res.status, `HTTP_${res.status}`, res.statusText || 'Download failed');
  }

  const blob = await res.blob();
  const disposition = res.headers.get('Content-Disposition') || '';
  const match = disposition.match(/filename\*?=(?:UTF-8'')?"?([^";]+)"?/i);
  const downloadName = options.filename || (match ? decodeURIComponent(match[1]) : 'download');

  const blobUrl = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = blobUrl;
  a.download = downloadName;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(blobUrl);
}

export type UploadProgressHandler = (loaded: number, total: number, pct: number) => void;

export interface ApiUploadOptions {
  method?: 'POST' | 'PUT' | 'PATCH';
  query?: QueryParams;
  body?: FormData | Record<string, unknown>;
  onProgress?: UploadProgressHandler;
  signal?: AbortSignal;
  skipAuthCleanup?: boolean;
}

export function apiUploadWithProgress<T>(
  path: string,
  options: ApiUploadOptions = {},
): Promise<T> {
  const {
    method = 'POST',
    query,
    body,
    onProgress,
    signal,
    skipAuthCleanup,
  } = options;
  const url = buildApiUrl(path, query);
  const { token, locale } = useSessionStore.getState();

  return new Promise<T>((resolve, reject) => {
    if (signal?.aborted) {
      reject(new ApiError(0, 'ABORTED', '上传已取消'));
      return;
    }

    const xhr = new XMLHttpRequest();
    xhr.open(method, url, true);
    xhr.withCredentials = true;

    if (token) {
      xhr.setRequestHeader(runtime.authHeader, token);
    }
    if (locale) {
      xhr.setRequestHeader('Accept-Language', locale);
    }

    const handleAbort = () => {
      xhr.abort();
    };
    if (signal) {
      signal.addEventListener('abort', handleAbort, { once: true });
    }
    const cleanup = () => {
      if (signal) {
        signal.removeEventListener('abort', handleAbort);
      }
    };

    if (onProgress && xhr.upload) {
      xhr.upload.onprogress = (ev: ProgressEvent) => {
        if (ev.lengthComputable && ev.total > 0) {
          const pct = Math.min(100, Math.max(0, Math.round((ev.loaded / ev.total) * 100)));
          onProgress(ev.loaded, ev.total, pct);
        } else if (ev.loaded > 0) {
          onProgress(ev.loaded, ev.total || 0, 0);
        }
      };
    }

    xhr.onload = () => {
      cleanup();
      if (xhr.status === 204 || xhr.status === 304) {
        resolve(undefined as T);
        return;
      }

      let payload: ApiEnvelope<T> | null = null;
      try {
        payload = xhr.responseText ? (JSON.parse(xhr.responseText) as ApiEnvelope<T>) : null;
      } catch {
        payload = null;
      }

      if (xhr.status < 200 || xhr.status >= 300 || (payload && payload.ok === false)) {
        if (xhr.status === 401 && !skipAuthCleanup) {
          useSessionStore.getState().clearSession();
        }
        reject(
          new ApiError(
            xhr.status,
            payload?.code || `HTTP_${xhr.status}`,
            payload?.message || xhr.statusText || '上传失败',
            payload?.fields,
          ),
        );
        return;
      }

      if (payload && 'data' in payload) {
        resolve(payload.data as T);
      } else {
        resolve((payload as unknown as T) ?? (undefined as T));
      }
    };

    xhr.onerror = () => {
      cleanup();
      reject(new ApiError(0, 'NETWORK_ERROR', '网络连接中断，上传失败'));
    };

    xhr.onabort = () => {
      cleanup();
      reject(new ApiError(0, 'ABORTED', '上传已取消'));
    };

    if (body instanceof FormData) {
      xhr.send(body);
    } else if (body !== undefined) {
      xhr.setRequestHeader('Content-Type', 'application/json');
      xhr.send(JSON.stringify(body));
    } else {
      xhr.send();
    }
  });
}
