import { useEffect, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { AlertCircle } from 'lucide-react';
import { toast } from 'sonner';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import { exchangeSessionToken } from '@/api/auth';
import { ApiError } from '@/api/client';
import { Button, Spinner } from '@/components/ui';
import { AuthShell } from './AuthShell';
import { sanitizeRedirectPath } from './redirect';

export function AuthCallbackPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  const applyAuthSession = useSessionStore((s) => s.applyAuthSession);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);

  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const code = searchParams.get('code') || searchParams.get('verify') || undefined;
    const token = searchParams.get('token') || undefined;
    const rawRedirect = searchParams.get('redirect');
    const safeTarget = sanitizeRedirectPath(rawRedirect, '/dashboard');

    if (!code && !token) {
      setError(t('auth.exchangeFailed'));
      return;
    }

    let cancelled = false;
    void exchangeSessionToken({
      code,
      token,
      redirect: rawRedirect ? safeTarget : undefined,
    })
      .then(async (session) => {
        if (cancelled) return;
        applyAuthSession(session);
        await refreshProfile().catch(() => null);
        toast.success(t('auth.exchangeSuccess'));
        navigate(safeTarget, { replace: true });
      })
      .catch((err) => {
        if (cancelled) return;
        setError(err instanceof ApiError ? err.message : t('auth.exchangeFailed'));
      });

    return () => {
      cancelled = true;
    };
  }, [searchParams, applyAuthSession, refreshProfile, navigate, t]);

  return (
    <AuthShell title={t('auth.loginTitle')}>
      {error ? (
        <div className="flex flex-col items-center gap-4 py-6 text-center">
          <div className="flex h-11 w-11 items-center justify-center rounded-xl bg-rose-500/10 text-rose-600 dark:text-rose-400">
            <AlertCircle className="h-5 w-5" />
          </div>
          <p className="text-sm text-[var(--ink-secondary)]">{error}</p>
          <Link to="/login">
            <Button variant="primary">{t('auth.backToLogin')}</Button>
          </Link>
        </div>
      ) : (
        <div className="flex flex-col items-center gap-4 py-8 text-center">
          <Spinner size="lg" className="text-[var(--ink-primary)]" />
          <p className="text-sm text-[var(--ink-secondary)]">{t('auth.exchangeLoading')}</p>
        </div>
      )}
    </AuthShell>
  );
}
