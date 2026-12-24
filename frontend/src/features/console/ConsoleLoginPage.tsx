import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { AlertCircle, ArrowLeft, Eye, EyeOff, Lock, Mail, Shield } from 'lucide-react';
import { toast } from 'sonner';
import { ApiError } from '@/api/client';
import { useSessionStore } from '@/stores/session';
import { Button, Input } from '@/components/ui';
import { BrandMark, LocaleSwitcher, ThemeSwitcher } from '@/components/layout/TopControls';
import { CaptchaWidget } from '@/features/auth/CaptchaWidget';
import { useOpsT } from './consoleI18nOps';

export function ConsoleLoginPage() {
  const { t } = useOpsT();

  const token = useSessionStore((s) => s.token);
  const cookieAuthenticated = useSessionStore((s) => s.cookieAuthenticated);
  const role = useSessionStore((s) => s.role);
  const profile = useSessionStore((s) => s.profile);
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const loadBootstrap = useSessionStore((s) => s.loadBootstrap);

  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [captchaToken, setCaptchaToken] = useState<string | null>(null);
  const [captchaResetKey, setCaptchaResetKey] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  useEffect(() => {
    if (!bootstrap) {
      void loadBootstrap();
    }
  }, [bootstrap, loadBootstrap]);

  const handleCaptchaToken = useCallback((tok: string | null) => {
    setCaptchaToken(tok);
  }, []);

  const isNonOperatorLoggedIn =
    (Boolean(token) || cookieAuthenticated) && role !== null && role !== 'admin' && role !== 'staff';
  const brandName = bootstrap?.brand?.name || t('login.title');

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setErrorMessage(null);

    if (bootstrap?.auth?.captcha?.enabled && !captchaToken) {
      const msg = t('login.captchaRequired');
      setErrorMessage(msg);
      toast.error(msg);
      return;
    }

    setSubmitting(true);
    try {
      const session = await useSessionStore.getState().signin({
        email: email.trim(),
        password,
        remember: true,
        ...(captchaToken ? { captcha_token: captchaToken } : {}),
      });

      const resolvedRole = session?.role ?? useSessionStore.getState().role;
      if (resolvedRole !== 'admin' && resolvedRole !== 'staff') {
        const msg = t('login.adminRequired');
        setErrorMessage(msg);
        toast.error(msg);
        return;
      }
    } catch (err) {
      setCaptchaResetKey((k) => k + 1);
      const msg = err instanceof ApiError && err.message ? err.message : t('login.signInFailed');
      setErrorMessage(msg);
      toast.error(msg);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="relative flex min-h-screen flex-col items-center justify-center bg-[var(--surface-canvas)] px-4 py-12 text-[var(--ink-primary)]">
      <div className="fixed top-4 right-4 z-20 flex items-center gap-2">
        <LocaleSwitcher />
        <ThemeSwitcher />
      </div>

      <div className="w-full max-w-[400px] space-y-6">
        <div className="flex flex-col items-center text-center">
          {bootstrap?.brand?.name || bootstrap?.brand?.logo_url ? (
            <BrandMark name={brandName} logoUrl={bootstrap?.brand?.logo_url} />
          ) : (
            <div className="flex h-10 w-10 items-center justify-center rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-primary)] shadow-xs">
              <Shield className="h-5 w-5" />
            </div>
          )}
          <span className="mt-3 inline-flex items-center gap-1.5 rounded-full border border-[var(--border-default)] bg-[var(--surface-card)] px-2.5 py-0.5 text-[11px] font-medium text-[var(--ink-muted)]">
            <Shield className="h-3 w-3" />
            {t('login.restrictedBadge')}
          </span>
        </div>

        <div className="rounded-2xl border border-[var(--border-default)] bg-[var(--surface-card)] p-6 shadow-xs sm:p-7">
          <div className="mb-6">
            <h1 className="text-lg font-semibold tracking-tight text-[var(--ink-primary)]">
              {t('login.title')}
            </h1>
            <p className="mt-1 text-xs leading-relaxed text-[var(--ink-muted)]">
              {t('login.subtitle')}
            </p>
          </div>

          {isNonOperatorLoggedIn ? (
            <div className="mb-5 space-y-2.5 rounded-xl border border-amber-500/25 bg-amber-500/8 p-3.5 text-xs text-amber-800 dark:text-amber-300">
              <div className="flex items-start gap-2">
                <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
                <span className="leading-relaxed">
                  {profile?.email
                    ? t('login.currentNoPermission', { email: profile.email })
                    : t('login.currentNoPermissionShort')}
                </span>
              </div>
              <div className="pl-6">
                <Link
                  to="/dashboard"
                  className="inline-flex items-center gap-1 font-medium text-[var(--accent-primary)] hover:underline"
                >
                  <ArrowLeft className="h-3 w-3" />
                  {t('login.backToPortal')}
                </Link>
              </div>
            </div>
          ) : null}

          {errorMessage ? (
            <div
              role="alert"
              className="mb-5 flex items-start gap-2 rounded-xl border border-rose-500/25 bg-rose-500/8 p-3 text-xs text-rose-700 dark:text-rose-300"
            >
              <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
              <span className="leading-relaxed">{errorMessage}</span>
            </div>
          ) : null}

          <form onSubmit={handleSubmit} className="space-y-4">
            <Input
              type="email"
              label={t('login.email')}
              placeholder={t('login.emailPlaceholder')}
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              leftAddon={<Mail className="h-4 w-4" />}
              autoComplete="email"
              autoFocus
              required
            />

            <Input
              type={showPassword ? 'text' : 'password'}
              label={t('login.password')}
              placeholder={t('login.passwordPlaceholder')}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              leftAddon={<Lock className="h-4 w-4" />}
              rightAddon={
                <button
                  type="button"
                  onClick={() => setShowPassword((v) => !v)}
                  className="p-1 text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
                  aria-label={t('login.togglePassword')}
                >
                  {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                </button>
              }
              autoComplete="current-password"
              required
            />

            <CaptchaWidget
              config={bootstrap?.auth?.captcha}
              action="signin"
              resetKey={captchaResetKey}
              onToken={handleCaptchaToken}
            />

            <Button type="submit" size="lg" className="w-full" loading={submitting}>
              {t('login.submit')}
            </Button>
          </form>
        </div>

        <div className="text-center">
          <Link
            to="/dashboard"
            className="inline-flex items-center gap-1.5 text-xs font-medium text-[var(--ink-muted)] transition-colors hover:text-[var(--ink-primary)]"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            {t('login.backToPortal')}
          </Link>
        </div>
      </div>
    </div>
  );
}
