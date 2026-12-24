import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { Eye, EyeOff, KeyRound, Lock, Mail } from 'lucide-react';
import { toast } from 'sonner';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import { recoverPassword, sendOtp } from '@/api/auth';
import { ApiError } from '@/api/client';
import { Button, Input } from '@/components/ui';
import { AuthShell } from './AuthShell';
import { CaptchaWidget } from './CaptchaWidget';

export function RecoverPage() {
  const { t } = useT();
  const navigate = useNavigate();
  const bootstrap = useSessionStore((s) => s.bootstrap);

  const [email, setEmail] = useState('');
  const [otpCode, setOtpCode] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [otpCooldown, setOtpCooldown] = useState(0);
  const [sendingOtp, setSendingOtp] = useState(false);
  const [captchaToken, setCaptchaToken] = useState<string | null>(null);
  const [captchaResetKey, setCaptchaResetKey] = useState(0);
  const [submitting, setSubmitting] = useState(false);

  const handleCaptchaToken = useCallback((tok: string | null) => {
    setCaptchaToken(tok);
  }, []);

  useEffect(() => {
    if (otpCooldown <= 0) return;
    const timer = window.setInterval(() => {
      setOtpCooldown((prev) => (prev <= 1 ? 0 : prev - 1));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [otpCooldown]);

  const passwordMismatch = Boolean(confirmPassword && newPassword !== confirmPassword);

  const captchaActive = Boolean(
    bootstrap?.auth?.captcha?.enabled && bootstrap?.auth?.captcha?.site_key,
  );

  const handleSendOtp = async () => {
    const trimmed = email.trim();
    if (!trimmed || !trimmed.includes('@')) {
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
        email: trimmed,
        purpose: 'recover',
        captcha_token: captchaToken ?? undefined,
      });
      setOtpCooldown(res.cooldown_sec || 60);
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
    if (newPassword.length < 8) {
      toast.error(t('auth.passwordTooShort'));
      return;
    }
    if (newPassword !== confirmPassword) {
      toast.error(t('auth.passwordMismatch'));
      return;
    }
    setSubmitting(true);
    try {
      await recoverPassword({
        email: email.trim(),
        otp_code: otpCode.trim(),
        new_password: newPassword,
      });
      toast.success(t('auth.recoverSuccess'));
      navigate('/login', { replace: true });
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <AuthShell
      title={t('auth.recoverTitle')}
      subtitle={t('auth.recoverSubtitle')}
      footer={
        <Link
          to="/login"
          className="font-medium text-[var(--ink-primary)] underline underline-offset-4 hover:text-[var(--accent-primary)]"
        >
          {t('auth.backToLogin')}
        </Link>
      }
    >
      <form onSubmit={handleSubmit} className="space-y-4">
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

        <Input
          type={showPassword ? 'text' : 'password'}
          label={t('auth.newPassword')}
          placeholder={t('auth.passwordPlaceholder')}
          hint={t('profile.passwordHint')}
          value={newPassword}
          onChange={(e) => setNewPassword(e.target.value)}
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

        <CaptchaWidget
          config={bootstrap?.auth?.captcha}
          action="recover"
          resetKey={captchaResetKey}
          onToken={handleCaptchaToken}
        />

        <Button type="submit" size="lg" className="w-full" loading={submitting}>
          {t('auth.recoverBtn')}
        </Button>
      </form>
    </AuthShell>
  );
}
