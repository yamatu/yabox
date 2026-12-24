import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { Eye, EyeOff, KeyRound, Lock, Mail, Send, Sparkles } from 'lucide-react';
import { toast } from 'sonner';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import { requestMagicLink, signInWithTelegram } from '@/api/auth';
import { ApiError } from '@/api/client';
import { Button, Input, Tabs } from '@/components/ui';
import type { TelegramAuthPayload } from '@/types/common';
import { AuthShell } from './AuthShell';
import { CaptchaWidget } from './CaptchaWidget';
import { sanitizeRedirectPath } from './redirect';

declare global {
  interface Window {
    __onTelegramAuth?: (user: TelegramAuthPayload) => void;
  }
}

export function LoginPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();

  const bootstrap = useSessionStore((s) => s.bootstrap);
  const signin = useSessionStore((s) => s.signin);
  const applyAuthSession = useSessionStore((s) => s.applyAuthSession);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);

  const [mode, setMode] = useState<'password' | 'magic'>('password');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [remember, setRemember] = useState(true);
  const [captchaToken, setCaptchaToken] = useState<string | null>(null);
  const [captchaResetKey, setCaptchaResetKey] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const [magicSent, setMagicSent] = useState(false);
  const tgContainerRef = useRef<HTMLDivElement>(null);

  const safeRedirectTarget = sanitizeRedirectPath(searchParams.get('redirect'), '/dashboard');

  const handleCaptchaToken = useCallback((tok: string | null) => {
    setCaptchaToken(tok);
  }, []);

  // Redirect to callback page if ?code= / ?token= / ?verify= is passed to /login
  useEffect(() => {
    const code = searchParams.get('code') || searchParams.get('verify');
    const token = searchParams.get('token');
    if (code || token) {
      const params = new URLSearchParams();
      if (code) params.set('code', code);
      if (token) params.set('token', token);
      const rawRedirect = searchParams.get('redirect');
      if (rawRedirect) {
        params.set('redirect', sanitizeRedirectPath(rawRedirect, '/dashboard'));
      }
      navigate(`/auth/exchange?${params.toString()}`, { replace: true });
    }
  }, [searchParams, navigate]);

  // Handle Telegram OAuth redirect params if present in query
  useEffect(() => {
    const tgId = searchParams.get('id');
    const tgHash = searchParams.get('hash');
    const tgAuthDate = searchParams.get('auth_date');
    const tgFirstName = searchParams.get('first_name');
    if (tgId && tgHash && tgAuthDate && tgFirstName) {
      const payload: TelegramAuthPayload = {
        id: tgId,
        first_name: tgFirstName,
        last_name: searchParams.get('last_name') || undefined,
        username: searchParams.get('username') || undefined,
        photo_url: searchParams.get('photo_url') || undefined,
        auth_date: Number(tgAuthDate),
        hash: tgHash,
      };
      setSubmitting(true);
      void signInWithTelegram(payload)
        .then(async (session) => {
          applyAuthSession(session);
          await refreshProfile().catch(() => null);
          navigate(safeRedirectTarget, { replace: true });
        })
        .catch((err) => {
          toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
        })
        .finally(() => setSubmitting(false));
    }
  }, [searchParams, applyAuthSession, refreshProfile, navigate, safeRedirectTarget, t]);

  // Mount official Telegram Login Widget when enabled in bootstrap
  useEffect(() => {
    if (!bootstrap?.auth?.tg_login_enabled || !bootstrap.auth.tg_bot_username) return;
    if (!tgContainerRef.current) return;

    window.__onTelegramAuth = async (user: TelegramAuthPayload) => {
      setSubmitting(true);
      try {
        const session = await signInWithTelegram(user);
        applyAuthSession(session);
        await refreshProfile().catch(() => null);
        navigate(safeRedirectTarget, { replace: true });
      } catch (err) {
        toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
      } finally {
        setSubmitting(false);
      }
    };

    const container = tgContainerRef.current;
    container.innerHTML = '';
    const script = document.createElement('script');
    script.src = 'https://telegram.org/js/telegram-widget.js?22';
    script.async = true;
    script.setAttribute('data-telegram-login', bootstrap.auth.tg_bot_username);
    script.setAttribute('data-size', 'large');
    script.setAttribute('data-radius', '8');
    script.setAttribute('data-onauth', '__onTelegramAuth(user)');
    script.setAttribute('data-request-access', 'write');
    container.appendChild(script);

    return () => {
      container.innerHTML = '';
      delete window.__onTelegramAuth;
    };
  }, [
    bootstrap?.auth?.tg_login_enabled,
    bootstrap?.auth?.tg_bot_username,
    applyAuthSession,
    refreshProfile,
    navigate,
    safeRedirectTarget,
    t,
  ]);

  const captchaActive = Boolean(
    bootstrap?.auth?.captcha?.enabled && bootstrap?.auth?.captcha?.site_key,
  );

  const handlePasswordSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (captchaActive && !captchaToken) {
      toast.error(t('auth.captchaRequired'));
      return;
    }
    setSubmitting(true);
    try {
      await signin({
        email: email.trim(),
        password,
        remember,
        captcha_token: captchaToken ?? undefined,
      });
      navigate(safeRedirectTarget, { replace: true });
    } catch (err) {
      setCaptchaResetKey((k) => k + 1);
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setSubmitting(false);
    }
  };

  const handleMagicLinkSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setSubmitting(true);
    try {
      await requestMagicLink({
        email: email.trim(),
        redirect: safeRedirectTarget,
      });
      setMagicSent(true);
      toast.success(t('auth.magicLinkSent'));
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setSubmitting(false);
    }
  };

  const magicLinkEnabled = Boolean(bootstrap?.auth?.magic_link_enabled);

  return (
    <AuthShell
      footer={
        bootstrap?.auth?.registration_open !== false ? (
          <span>
            {t('auth.noAccount')}{' '}
            <Link
              to="/register"
              className="font-medium text-[var(--ink-primary)] underline underline-offset-4 hover:text-[var(--accent-primary)]"
            >
              {t('auth.createAccount')}
            </Link>
          </span>
        ) : null
      }
    >
      {magicLinkEnabled ? (
        <div className="mb-5">
          <Tabs
            value={mode}
            onChange={(v) => {
              setMode(v);
              setMagicSent(false);
            }}
            className="grid w-full grid-cols-2"
            items={[
              {
                key: 'password',
                label: t('auth.passwordTab'),
                icon: <KeyRound className="h-3.5 w-3.5" />,
              },
              {
                key: 'magic',
                label: t('auth.magicLinkTab'),
                icon: <Sparkles className="h-3.5 w-3.5" />,
              },
            ]}
          />
        </div>
      ) : null}

      {mode === 'password' ? (
        <form onSubmit={handlePasswordSubmit} className="space-y-4">
          <Input
            type="email"
            label={t('auth.email')}
            placeholder={t('auth.emailPlaceholder')}
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            leftAddon={<Mail className="h-4 w-4" />}
            autoComplete="email"
            required
          />

          <Input
            type={showPassword ? 'text' : 'password'}
            label={t('auth.password')}
            placeholder={t('auth.passwordPlaceholder')}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            leftAddon={<Lock className="h-4 w-4" />}
            rightAddon={
              <button
                type="button"
                onClick={() => setShowPassword((v) => !v)}
                className="rounded p-1 text-[var(--ink-muted)] transition-colors hover:text-[var(--ink-primary)] cursor-pointer"
                aria-label={t('auth.togglePassword')}
              >
                {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
              </button>
            }
            autoComplete="current-password"
            required
          />

          <div className="flex items-center justify-between text-xs">
            <label className="inline-flex items-center gap-2 text-[var(--ink-secondary)] cursor-pointer select-none">
              <input
                type="checkbox"
                checked={remember}
                onChange={(e) => setRemember(e.target.checked)}
                className="h-3.5 w-3.5 rounded border-[var(--border-default)] accent-[var(--accent-primary)]"
              />
              <span>{t('auth.rememberMe')}</span>
            </label>
            <Link
              to="/recover"
              className="font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:underline underline-offset-4"
            >
              {t('auth.forgotPassword')}
            </Link>
          </div>

          <CaptchaWidget
            config={bootstrap?.auth?.captcha}
            action="signin"
            resetKey={captchaResetKey}
            onToken={handleCaptchaToken}
          />

          <Button type="submit" size="lg" className="w-full" loading={submitting}>
            {t('auth.signInBtn')}
          </Button>
        </form>
      ) : (
        <form onSubmit={handleMagicLinkSubmit} className="space-y-4">
          <p className="text-xs leading-relaxed text-[var(--ink-secondary)]">
            {t('auth.magicLinkDesc')}
          </p>
          <Input
            type="email"
            label={t('auth.email')}
            placeholder={t('auth.emailPlaceholder')}
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            leftAddon={<Mail className="h-4 w-4" />}
            autoComplete="email"
            required
          />
          {magicSent ? (
            <div className="rounded-lg border border-emerald-500/25 bg-emerald-500/10 p-3 text-xs text-emerald-700 dark:text-emerald-300">
              {t('auth.magicLinkSent')}
            </div>
          ) : null}
          <Button
            type="submit"
            size="lg"
            className="w-full"
            loading={submitting}
            leftIcon={<Send className="h-4 w-4" />}
          >
            {t('auth.sendMagicLink')}
          </Button>
        </form>
      )}

      {bootstrap?.auth?.tg_login_enabled && bootstrap.auth.tg_bot_username ? (
        <div className="mt-5">
          <div className="relative my-4 flex items-center justify-center">
            <div className="h-px w-full bg-[var(--border-default)]" />
            <span className="bg-[var(--surface-elevated)] px-3 text-[11px] font-medium text-[var(--ink-muted)]">
              {t('common.or')}
            </span>
            <div className="h-px w-full bg-[var(--border-default)]" />
          </div>
          <div ref={tgContainerRef} className="flex justify-center" />
        </div>
      ) : null}
    </AuthShell>
  );
}
