import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { Eye, EyeOff, Gift, KeyRound, Lock, Mail, ShieldAlert } from 'lucide-react';
import { toast } from 'sonner';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import { recordVisit, sendOtp, signUp } from '@/api/auth';
import { ApiError } from '@/api/client';
import { Button, Input, Select } from '@/components/ui';
import { AuthShell } from './AuthShell';
import { CaptchaWidget } from './CaptchaWidget';
import { sanitizeSafeUrl } from './redirect';

export function RegisterPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();

  const bootstrap = useSessionStore((s) => s.bootstrap);
  const applyAuthSession = useSessionStore((s) => s.applyAuthSession);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);

  const refCodeFromUrl = searchParams.get('code') || '';
  const emailDomains = useMemo(
    () => bootstrap?.auth?.email_domains?.filter(Boolean) ?? [],
    [bootstrap?.auth?.email_domains],
  );
  const hasDomainWhitelist = emailDomains.length > 0;
  const safeTosUrl = sanitizeSafeUrl(bootstrap?.brand?.tos_url);

  const [emailInput, setEmailInput] = useState('');
  const [selectedDomain, setSelectedDomain] = useState('');
  const [otpCode, setOtpCode] = useState('');
  const [otpCooldown, setOtpCooldown] = useState(0);
  const [sendingOtp, setSendingOtp] = useState(false);
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [inviteCode, setInviteCode] = useState(refCodeFromUrl);
  const [agreedTos, setAgreedTos] = useState(false);
  const [captchaToken, setCaptchaToken] = useState<string | null>(null);
  const [captchaResetKey, setCaptchaResetKey] = useState(0);
  const [submitting, setSubmitting] = useState(false);

  const handleCaptchaToken = useCallback((tok: string | null) => {
    setCaptchaToken(tok);
  }, []);

  useEffect(() => {
    if (hasDomainWhitelist && !selectedDomain) {
      setSelectedDomain(emailDomains[0]);
    }
  }, [hasDomainWhitelist, emailDomains, selectedDomain]);

  useEffect(() => {
    if (refCodeFromUrl) {
      setInviteCode(refCodeFromUrl);
      void recordVisit(refCodeFromUrl).catch(() => undefined);
    }
  }, [refCodeFromUrl]);

  useEffect(() => {
    if (otpCooldown <= 0) return;
    const timer = window.setInterval(() => {
      setOtpCooldown((prev) => (prev <= 1 ? 0 : prev - 1));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [otpCooldown]);

  const resolvedEmail = useMemo(() => {
    const raw = emailInput.trim();
    if (!hasDomainWhitelist) return raw;
    const local = raw.split('@')[0];
    return local ? `${local}@${selectedDomain || emailDomains[0]}` : '';
  }, [emailInput, hasDomainWhitelist, selectedDomain, emailDomains]);

  const passwordMismatch = Boolean(confirmPassword && password !== confirmPassword);

  const captchaActive = Boolean(
    bootstrap?.auth?.captcha?.enabled && bootstrap?.auth?.captcha?.site_key,
  );

  const handleSendOtp = async () => {
    if (!resolvedEmail || !resolvedEmail.includes('@')) {
      toast.error(t('auth.emailPlaceholder'));
      return;
    }
    if (captchaActive && !captchaToken) {
      toast.error(t('auth.captchaRequired'));
      return;
    }
    setSendingOtp(true);
    try {
      const res = await sendOtp({
        email: resolvedEmail,
        purpose: 'signup',
        captcha_token: captchaToken ?? undefined,
      });
      setOtpCooldown(res.cooldown_sec || 60);
      // Turnstile / reCAPTCHA tokens are single-use; immediately refresh for signup submit.
      setCaptchaToken(null);
      setCaptchaResetKey((k) => k + 1);
      toast.success(t('auth.otpSent'));
    } catch (err) {
      setCaptchaToken(null);
      setCaptchaResetKey((k) => k + 1);
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setSendingOtp(false);
    }
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (password.length < 8) {
      toast.error(t('auth.passwordTooShort'));
      return;
    }
    if (password !== confirmPassword) {
      toast.error(t('auth.passwordMismatch'));
      return;
    }
    if (safeTosUrl && !agreedTos) {
      toast.error(t('auth.tosRequired'));
      return;
    }
    if (captchaActive && !captchaToken) {
      toast.error(t('auth.captchaRequired'));
      return;
    }

    setSubmitting(true);
    try {
      const session = await signUp({
        email: resolvedEmail,
        password,
        otp_code: bootstrap?.auth?.email_otp_required ? otpCode.trim() : undefined,
        invite_code: inviteCode.trim() || undefined,
        captcha_token: captchaToken ?? undefined,
      });
      applyAuthSession(session);
      await refreshProfile().catch(() => null);
      navigate('/dashboard', { replace: true });
    } catch (err) {
      setCaptchaResetKey((k) => k + 1);
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setSubmitting(false);
    }
  };

  const registrationClosed = bootstrap?.auth?.registration_open === false;

  return (
    <AuthShell
      title={t('auth.registerTitle')}
      subtitle={t('auth.registerSubtitle')}
      footer={
        <span>
          {t('auth.haveAccount')}{' '}
          <Link
            to="/login"
            className="font-medium text-[var(--ink-primary)] underline underline-offset-4 hover:text-[var(--accent-primary)]"
          >
            {t('common.signIn')}
          </Link>
        </span>
      }
    >
      {registrationClosed ? (
        <div className="flex flex-col items-center gap-3 py-6 text-center">
          <div className="flex h-11 w-11 items-center justify-center rounded-xl bg-amber-500/10 text-amber-600 dark:text-amber-400">
            <ShieldAlert className="h-5 w-5" />
          </div>
          <p className="text-sm text-[var(--ink-secondary)]">{t('auth.registrationClosed')}</p>
          <Link to="/login">
            <Button variant="outline">{t('auth.backToLogin')}</Button>
          </Link>
        </div>
      ) : (
        <form onSubmit={handleSubmit} className="space-y-4">
          {hasDomainWhitelist ? (
            <div className="space-y-1.5">
              <label className="block text-[13px] font-medium text-[var(--ink-primary)]">
                {t('auth.email')}
                <span className="ml-0.5 text-[var(--status-err)]">*</span>
              </label>
              <div className="flex items-stretch gap-2">
                <Input
                  type="text"
                  placeholder={t('auth.emailLocalPlaceholder')}
                  value={emailInput}
                  onChange={(e) => setEmailInput(e.target.value)}
                  leftAddon={<Mail className="h-4 w-4" />}
                  containerClassName="flex-1"
                  required
                />
                <Select
                  value={selectedDomain}
                  onChange={(e) => setSelectedDomain(e.target.value)}
                  options={emailDomains.map((d) => ({ label: `@${d}`, value: d }))}
                  containerClassName="w-40 shrink-0"
                />
              </div>
            </div>
          ) : (
            <Input
              type="email"
              label={t('auth.email')}
              placeholder={t('auth.emailPlaceholder')}
              value={emailInput}
              onChange={(e) => setEmailInput(e.target.value)}
              leftAddon={<Mail className="h-4 w-4" />}
              autoComplete="email"
              required
            />
          )}

          {bootstrap?.auth?.email_otp_required ? (
            <div className="space-y-1.5">
              <label className="block text-[13px] font-medium text-[var(--ink-primary)]">
                {t('auth.emailOtp')}
                <span className="ml-0.5 text-[var(--status-err)]">*</span>
              </label>
              <div className="flex items-center gap-2">
                <Input
                  type="text"
                  placeholder={t('auth.emailOtpPlaceholder')}
                  value={otpCode}
                  onChange={(e) => setOtpCode(e.target.value)}
                  leftAddon={<KeyRound className="h-4 w-4" />}
                  containerClassName="flex-1"
                  required
                />
                <Button
                  type="button"
                  variant="outline"
                  className="h-10 shrink-0 tabular-nums"
                  disabled={otpCooldown > 0}
                  loading={sendingOtp}
                  onClick={handleSendOtp}
                >
                  {otpCooldown > 0 ? t('auth.resendIn', { sec: otpCooldown }) : t('auth.sendOtp')}
                </Button>
              </div>
            </div>
          ) : null}

          <Input
            type={showPassword ? 'text' : 'password'}
            label={t('auth.password')}
            placeholder={t('auth.passwordPlaceholder')}
            hint={t('profile.passwordHint')}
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
            autoComplete="new-password"
            required
          />

          <Input
            type={showPassword ? 'text' : 'password'}
            label={t('auth.confirmPassword')}
            placeholder={t('auth.passwordPlaceholder')}
            error={passwordMismatch ? t('auth.passwordMismatch') : undefined}
            value={confirmPassword}
            onChange={(e) => setConfirmPassword(e.target.value)}
            leftAddon={<Lock className="h-4 w-4" />}
            autoComplete="new-password"
            required
          />

          <Input
            type="text"
            label={`${t('auth.inviteCode')}${
              bootstrap?.auth?.invite_required ? '' : ` (${t('common.optional')})`
            }`}
            placeholder={t('auth.invitePlaceholder')}
            value={inviteCode}
            onChange={(e) => setInviteCode(e.target.value)}
            leftAddon={<Gift className="h-4 w-4" />}
            readOnly={Boolean(refCodeFromUrl)}
            required={Boolean(bootstrap?.auth?.invite_required)}
          />

          <CaptchaWidget
            config={bootstrap?.auth?.captcha}
            action="signup"
            resetKey={captchaResetKey}
            onToken={handleCaptchaToken}
          />

          {safeTosUrl ? (
            <label className="flex items-start gap-2.5 text-xs text-[var(--ink-secondary)] cursor-pointer select-none">
              <input
                type="checkbox"
                checked={agreedTos}
                onChange={(e) => setAgreedTos(e.target.checked)}
                className="mt-0.5 h-3.5 w-3.5 rounded border-[var(--border-default)] accent-[var(--accent-primary)]"
              />
              <span>
                {t('auth.agreeTosPrefix')}{' '}
                <a
                  href={safeTosUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="font-medium text-[var(--ink-primary)] underline underline-offset-4 hover:text-[var(--accent-primary)]"
                >
                  {t('auth.tosLink')}
                </a>
              </span>
            </label>
          ) : null}

          <Button type="submit" size="lg" className="w-full" loading={submitting}>
            {t('auth.signUpBtn')}
          </Button>
        </form>
      )}
    </AuthShell>
  );
}
