import { useEffect, useRef, useState } from 'react';
import { AlertCircle, RefreshCw } from 'lucide-react';
import { useSessionStore } from '@/stores/session';
import type { PublicCaptchaConfig } from '@/types/common';

interface TurnstileApi {
  ready?: (cb: () => void) => void;
  render: (
    container: HTMLElement,
    options: {
      sitekey: string;
      action?: string;
      theme?: 'auto' | 'light' | 'dark';
      language?: string;
      size?: 'normal' | 'compact' | 'flexible';
      callback: (token: string) => void;
      'expired-callback'?: () => void;
      'error-callback'?: (errorCode?: string | number) => void;
      'timeout-callback'?: () => void;
    },
  ) => string;
  reset?: (widgetId?: string) => void;
  remove?: (widgetId: string) => void;
}

interface GrecaptchaApi {
  ready: (cb: () => void) => void;
  render: (
    container: HTMLElement,
    options: {
      sitekey: string;
      theme?: 'light' | 'dark';
      callback: (token: string) => void;
      'expired-callback'?: () => void;
      'error-callback'?: () => void;
    },
  ) => number;
  reset?: (widgetId?: number) => void;
  execute: (siteKey: string, options: { action: string }) => Promise<string>;
}

declare global {
  interface Window {
    turnstile?: TurnstileApi;
    grecaptcha?: GrecaptchaApi;
  }
}

const SCRIPT_LOAD_TIMEOUT_MS = 12_000;

function resolveEffectiveTheme(theme: string): 'light' | 'dark' {
  if (theme === 'dark') return 'dark';
  if (theme === 'light') return 'light';
  if (typeof document !== 'undefined' && document.documentElement.classList.contains('dark')) {
    return 'dark';
  }
  return 'light';
}

function resolveTurnstileLang(locale: string): string {
  const lower = (locale || 'zh-CN').toLowerCase();
  if (lower.startsWith('zh-tw') || lower.startsWith('zh-hk')) return 'zh-tw';
  if (lower.startsWith('zh')) return 'zh-cn';
  if (lower.startsWith('ja')) return 'ja';
  if (lower.startsWith('ko')) return 'ko';
  if (lower.startsWith('ru')) return 'ru';
  if (lower.startsWith('vi')) return 'vi';
  return 'en';
}

function isZhLocale(locale: string): boolean {
  return (locale || '').toLowerCase().startsWith('zh');
}

function formatTurnstileError(code: string | number | undefined, zh: boolean): string {
  const raw = code !== undefined && code !== null ? String(code) : '';
  if (raw.startsWith('1102')) {
    return zh
      ? `人机验证域名未授权（错误码 ${raw}），请在 Cloudflare Turnstile 后台添加当前域名。`
      : `Turnstile hostname unauthorized (code ${raw}). Add this hostname in Cloudflare Turnstile.`;
  }
  if (raw.startsWith('4000')) {
    return zh
      ? `Turnstile Site Key 配置无效（错误码 ${raw}），请检查后台安全设置。`
      : `Invalid Turnstile Site Key (code ${raw}). Please check security settings.`;
  }
  if (raw) {
    return zh
      ? `人机验证加载异常（错误码 ${raw}），请点击重试。`
      : `Verification widget error (code ${raw}). Please retry.`;
  }
  return zh
    ? '人机验证脚本加载失败，请检查网络或代理后重试。'
    : 'Failed to load verification widget. Please check your network and retry.';
}

function loadScript(id: string, src: string, isReady: () => boolean): Promise<void> {
  if (isReady()) {
    return Promise.resolve();
  }
  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (err?: Error) => {
      if (settled) return;
      settled = true;
      window.clearTimeout(timer);
      if (err) reject(err);
      else resolve();
    };

    const waitUntilReady = () => {
      if (isReady()) {
        finish();
        return;
      }
      // Some browsers fire script onload a tick before window.turnstile / grecaptcha attaches.
      let tries = 0;
      const poll = window.setInterval(() => {
        tries += 1;
        if (isReady()) {
          window.clearInterval(poll);
          finish();
        } else if (tries >= 50) {
          window.clearInterval(poll);
          finish(new Error('SDK did not initialize'));
        }
      }, 60);
    };

    const existing = document.getElementById(id) as HTMLScriptElement | null;
    if (existing) {
      if (existing.dataset.state === 'error') {
        existing.remove();
      } else if (existing.dataset.state === 'loaded') {
        waitUntilReady();
        return;
      } else {
        existing.addEventListener('load', waitUntilReady, { once: true });
        existing.addEventListener(
          'error',
          () => {
            existing.remove();
            finish(new Error('Script load error'));
          },
          { once: true },
        );
      }
    }

    const timer = window.setTimeout(() => {
      const stale = document.getElementById(id);
      if (stale && stale.dataset.state !== 'loaded') {
        stale.remove();
      }
      finish(new Error('Script load timeout'));
    }, SCRIPT_LOAD_TIMEOUT_MS);

    if (!document.getElementById(id)) {
      const script = document.createElement('script');
      script.id = id;
      script.src = src;
      script.async = true;
      script.defer = true;
      script.dataset.state = 'loading';
      script.onload = () => {
        script.dataset.state = 'loaded';
        waitUntilReady();
      };
      script.onerror = () => {
        script.dataset.state = 'error';
        script.remove();
        finish(new Error('Script load error'));
      };
      document.head.appendChild(script);
    }
  });
}

export interface CaptchaWidgetProps {
  config?: PublicCaptchaConfig | null;
  action?: string;
  resetKey?: number;
  onToken: (token: string | null) => void;
}

export function CaptchaWidget({
  config,
  action = 'auth',
  resetKey = 0,
  onToken,
}: CaptchaWidgetProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const onTokenRef = useRef(onToken);
  const turnstileWidgetIdRef = useRef<string | null>(null);
  const recaptchaWidgetIdRef = useRef<number | null>(null);

  const themeMode = useSessionStore((s) => s.theme);
  const locale = useSessionStore((s) => s.locale);
  const zh = isZhLocale(locale);
  const effectiveTheme = resolveEffectiveTheme(themeMode);

  const [status, setStatus] = useState<'idle' | 'loading' | 'ready' | 'error'>('idle');
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [manualReloadKey, setManualReloadKey] = useState(0);

  useEffect(() => {
    onTokenRef.current = onToken;
  }, [onToken]);

  const activeEnabled = Boolean(config?.enabled && config.site_key && config.provider);
  const provider = config?.provider ?? '';
  const siteKey = config?.site_key ?? '';

  // Mount & render widget when provider/siteKey/theme/locale or manual reload changes.
  useEffect(() => {
    if (!activeEnabled) {
      onTokenRef.current(null);
      setStatus('idle');
      setErrorMsg(null);
      return;
    }

    let cancelled = false;
    turnstileWidgetIdRef.current = null;
    recaptchaWidgetIdRef.current = null;
    onTokenRef.current(null);
    setStatus('loading');
    setErrorMsg(null);

    if (provider === 'turnstile') {
      void loadScript(
        'captcha-turnstile-sdk',
        'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit',
        () => Boolean(window.turnstile && typeof window.turnstile.render === 'function'),
      )
        .then(() => {
          if (cancelled || !containerRef.current || !window.turnstile) return;
          const renderNow = () => {
            if (cancelled || !containerRef.current || !window.turnstile) return;
            try {
              containerRef.current.innerHTML = '';
              const wid = window.turnstile.render(containerRef.current, {
                sitekey: siteKey,
                action,
                theme: effectiveTheme,
                language: resolveTurnstileLang(locale),
                size: 'normal',
                callback: (tok) => {
                  if (cancelled) return;
                  setErrorMsg(null);
                  setStatus('ready');
                  onTokenRef.current(tok);
                },
                'expired-callback': () => {
                  if (cancelled) return;
                  onTokenRef.current(null);
                },
                'timeout-callback': () => {
                  if (cancelled) return;
                  onTokenRef.current(null);
                },
                'error-callback': (errCode) => {
                  if (cancelled) return;
                  onTokenRef.current(null);
                  setStatus('error');
                  setErrorMsg(formatTurnstileError(errCode, zh));
                },
              });
              turnstileWidgetIdRef.current = wid;
              setStatus('ready');
            } catch {
              if (!cancelled) {
                onTokenRef.current(null);
                setStatus('error');
                setErrorMsg(formatTurnstileError(undefined, zh));
              }
            }
          };

          if (typeof window.turnstile.ready === 'function') {
            window.turnstile.ready(renderNow);
          } else {
            renderNow();
          }
        })
        .catch(() => {
          if (!cancelled) {
            onTokenRef.current(null);
            setStatus('error');
            setErrorMsg(formatTurnstileError(undefined, zh));
          }
        });
    } else if (provider === 'recaptcha') {
      void loadScript(
        'captcha-recaptcha-v2-sdk',
        'https://www.google.com/recaptcha/api.js?render=explicit',
        () => Boolean(window.grecaptcha && typeof window.grecaptcha.ready === 'function'),
      )
        .then(() => {
          if (cancelled || !containerRef.current || !window.grecaptcha) return;
          window.grecaptcha.ready(() => {
            if (cancelled || !containerRef.current || !window.grecaptcha) return;
            try {
              containerRef.current.innerHTML = '';
              const wid = window.grecaptcha.render(containerRef.current, {
                sitekey: siteKey,
                theme: effectiveTheme,
                callback: (tok) => {
                  if (!cancelled) {
                    setErrorMsg(null);
                    onTokenRef.current(tok);
                  }
                },
                'expired-callback': () => {
                  if (!cancelled) onTokenRef.current(null);
                },
                'error-callback': () => {
                  if (!cancelled) {
                    onTokenRef.current(null);
                    setStatus('error');
                    setErrorMsg(formatTurnstileError(undefined, zh));
                  }
                },
              });
              recaptchaWidgetIdRef.current = wid;
              setStatus('ready');
            } catch {
              if (!cancelled) {
                onTokenRef.current(null);
                setStatus('error');
                setErrorMsg(formatTurnstileError(undefined, zh));
              }
            }
          });
        })
        .catch(() => {
          if (!cancelled) {
            onTokenRef.current(null);
            setStatus('error');
            setErrorMsg(formatTurnstileError(undefined, zh));
          }
        });
    } else if (provider === 'recaptcha-v3') {
      void loadScript(
        'captcha-recaptcha-v3-sdk',
        `https://www.google.com/recaptcha/api.js?render=${encodeURIComponent(siteKey)}`,
        () => Boolean(window.grecaptcha && typeof window.grecaptcha.ready === 'function'),
      )
        .then(() => {
          if (cancelled || !window.grecaptcha) return;
          window.grecaptcha.ready(() => {
            if (cancelled || !window.grecaptcha) return;
            void window.grecaptcha
              .execute(siteKey, { action })
              .then((tok) => {
                if (!cancelled) {
                  setStatus('ready');
                  onTokenRef.current(tok);
                }
              })
              .catch(() => {
                if (!cancelled) {
                  onTokenRef.current(null);
                  setStatus('error');
                }
              });
          });
        })
        .catch(() => {
          if (!cancelled) {
            onTokenRef.current(null);
            setStatus('error');
          }
        });
    }

    return () => {
      cancelled = true;
      const wid = turnstileWidgetIdRef.current;
      turnstileWidgetIdRef.current = null;
      recaptchaWidgetIdRef.current = null;
      if (wid && window.turnstile?.remove) {
        try {
          window.turnstile.remove(wid);
        } catch {
          // ignore cleanup error
        }
      }
      if (containerRef.current) {
        containerRef.current.innerHTML = '';
      }
    };
  }, [activeEnabled, provider, siteKey, action, effectiveTheme, locale, zh, manualReloadKey]);

  // Reset rendered widget cleanly when parent increments resetKey (without destroying SDK state).
  useEffect(() => {
    if (!activeEnabled || resetKey === 0) return;
    onTokenRef.current(null);
    if (provider === 'turnstile') {
      const wid = turnstileWidgetIdRef.current;
      if (wid && window.turnstile?.reset) {
        try {
          window.turnstile.reset(wid);
          return;
        } catch {
          // fallback to full remount
        }
      }
      setManualReloadKey((k) => k + 1);
    } else if (provider === 'recaptcha') {
      const wid = recaptchaWidgetIdRef.current;
      if (wid !== null && window.grecaptcha?.reset) {
        try {
          window.grecaptcha.reset(wid);
          return;
        } catch {
          // fallback to full remount
        }
      }
      setManualReloadKey((k) => k + 1);
    } else if (provider === 'recaptcha-v3' && window.grecaptcha && siteKey) {
      window.grecaptcha.ready(() => {
        void window.grecaptcha
          ?.execute(siteKey, { action })
          .then((tok) => onTokenRef.current(tok))
          .catch(() => onTokenRef.current(null));
      });
    }
  }, [resetKey, activeEnabled, provider, siteKey, action]);

  if (!activeEnabled) return null;
  if (provider === 'recaptcha-v3') return null;

  return (
    <div className="space-y-2">
      <div className="relative flex min-h-[68px] w-full items-center justify-center overflow-x-auto rounded-lg">
        {status === 'loading' ? (
          <div className="pointer-events-none absolute inset-0 flex items-center justify-center gap-2 rounded-lg border border-dashed border-[var(--border-default)] bg-[var(--surface-subtle)]/50 text-xs text-[var(--ink-muted)]">
            <RefreshCw className="h-3.5 w-3.5 animate-spin" />
            <span>{zh ? '正在加载人机验证…' : 'Loading verification…'}</span>
          </div>
        ) : null}
        <div
          ref={containerRef}
          className="flex min-h-[65px] w-full items-center justify-center"
        />
      </div>
      {status === 'error' && errorMsg ? (
        <div className="flex items-start justify-between gap-2 rounded-lg border border-amber-500/30 bg-amber-500/8 px-3 py-2 text-xs text-amber-800 dark:text-amber-300">
          <div className="flex items-start gap-2">
            <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span className="leading-relaxed">{errorMsg}</span>
          </div>
          <button
            type="button"
            onClick={() => setManualReloadKey((k) => k + 1)}
            className="inline-flex shrink-0 items-center gap-1 rounded-md border border-amber-500/35 bg-[var(--surface-card)] px-2 py-1 text-[11px] font-medium text-[var(--ink-primary)] transition-colors hover:bg-[var(--surface-subtle)] cursor-pointer"
          >
            <RefreshCw className="h-3 w-3" />
            {zh ? '重试' : 'Retry'}
          </button>
        </div>
      ) : null}
    </div>
  );
}
