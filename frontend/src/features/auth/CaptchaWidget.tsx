import { useEffect, useRef } from 'react';
import type { PublicCaptchaConfig } from '@/types/common';

interface TurnstileApi {
  render: (
    container: HTMLElement,
    options: {
      sitekey: string;
      callback: (token: string) => void;
      'expired-callback'?: () => void;
      'error-callback'?: () => void;
      theme?: 'auto' | 'light' | 'dark';
    },
  ) => string;
  remove?: (widgetId: string) => void;
}

interface GrecaptchaApi {
  ready: (cb: () => void) => void;
  render: (
    container: HTMLElement,
    options: {
      sitekey: string;
      callback: (token: string) => void;
      'expired-callback'?: () => void;
    },
  ) => number;
  execute: (siteKey: string, options: { action: string }) => Promise<string>;
}

declare global {
  interface Window {
    turnstile?: TurnstileApi;
    grecaptcha?: GrecaptchaApi;
  }
}

function loadScriptOnce(id: string, src: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const existing = document.getElementById(id) as HTMLScriptElement | null;
    if (existing) {
      if (existing.dataset.loaded === '1') {
        resolve();
        return;
      }
      existing.addEventListener('load', () => resolve(), { once: true });
      existing.addEventListener('error', () => reject(new Error('Script load error')), {
        once: true,
      });
      return;
    }
    const script = document.createElement('script');
    script.id = id;
    script.src = src;
    script.async = true;
    script.defer = true;
    script.onload = () => {
      script.dataset.loaded = '1';
      resolve();
    };
    script.onerror = () => reject(new Error('Script load error'));
    document.head.appendChild(script);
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

  useEffect(() => {
    if (!config?.enabled || !config.site_key || !config.provider) {
      onToken(null);
      return;
    }

    let cancelled = false;
    let turnstileWidgetId: string | null = null;
    const siteKey = config.site_key;

    if (config.provider === 'turnstile') {
      void loadScriptOnce(
        'captcha-turnstile-sdk',
        'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit',
      )
        .then(() => {
          if (cancelled || !containerRef.current || !window.turnstile) return;
          containerRef.current.innerHTML = '';
          turnstileWidgetId = window.turnstile.render(containerRef.current, {
            sitekey: siteKey,
            theme: 'auto',
            callback: (tok) => onToken(tok),
            'expired-callback': () => onToken(null),
            'error-callback': () => onToken(null),
          });
        })
        .catch(() => onToken(null));
    } else if (config.provider === 'recaptcha') {
      void loadScriptOnce(
        'captcha-recaptcha-v2-sdk',
        'https://www.google.com/recaptcha/api.js?render=explicit',
      )
        .then(() => {
          if (cancelled || !containerRef.current || !window.grecaptcha) return;
          window.grecaptcha.ready(() => {
            if (cancelled || !containerRef.current || !window.grecaptcha) return;
            containerRef.current.innerHTML = '';
            window.grecaptcha.render(containerRef.current, {
              sitekey: siteKey,
              callback: (tok) => onToken(tok),
              'expired-callback': () => onToken(null),
            });
          });
        })
        .catch(() => onToken(null));
    } else if (config.provider === 'recaptcha-v3') {
      void loadScriptOnce(
        'captcha-recaptcha-v3-sdk',
        `https://www.google.com/recaptcha/api.js?render=${encodeURIComponent(siteKey)}`,
      )
        .then(() => {
          if (cancelled || !window.grecaptcha) return;
          window.grecaptcha.ready(() => {
            if (cancelled || !window.grecaptcha) return;
            void window.grecaptcha
              .execute(siteKey, { action })
              .then((tok) => {
                if (!cancelled) onToken(tok);
              })
              .catch(() => onToken(null));
          });
        })
        .catch(() => onToken(null));
    }

    return () => {
      cancelled = true;
      if (turnstileWidgetId && window.turnstile?.remove) {
        try {
          window.turnstile.remove(turnstileWidgetId);
        } catch {
          // ignore cleanup error
        }
      }
    };
  }, [config?.enabled, config?.provider, config?.site_key, action, resetKey, onToken]);

  if (!config?.enabled || !config.site_key || !config.provider) return null;
  if (config.provider === 'recaptcha-v3') return null;

  return <div ref={containerRef} className="flex min-h-[65px] items-center justify-center" />;
}
