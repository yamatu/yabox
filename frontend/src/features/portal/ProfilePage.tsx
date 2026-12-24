import { useState, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle,
  Check,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  KeyRound,
  Laptop,
  Lock,
  Mail,
  MessageCircle,
  RefreshCw,
  Shield,
  Trash2,
  Wallet,
} from 'lucide-react';
import { toast } from 'sonner';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { useSessionStore } from '@/stores/session';
import {
  changePassword,
  getActiveSessions,
  getProfile,
  getTelegramBotInfo,
  getUserPrefs,
  revokeActiveSession,
  rotateCredentials,
  updateProfile,
} from '@/api/portal';
import { ApiError } from '@/api/client';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  EmptyState,
  Input,
  Modal,
  PageLoader,
  Switch,
  copyToClipboard,
  formatCents,
  formatDateTime,
  formatRelativeTime,
} from '@/components/ui';
import { sanitizeSafeUrl } from '@/features/auth/redirect';
import type { ActiveSessionDTO, TelegramBotInfoDTO } from '@/types/portal';

export function ProfilePage() {
  const { t, locale } = useT();
  const queryClient = useQueryClient();
  const bootstrap = useSessionStore((s) => s.bootstrap);
  const refreshProfile = useSessionStore((s) => s.refreshProfile);
  const currencySymbol = bootstrap?.brand?.currency_symbol || '$';

  const [oldPassword, setOldPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showPasswords, setShowPasswords] = useState(false);
  const [changingPwd, setChangingPwd] = useState(false);

  const [copiedUuid, setCopiedUuid] = useState(false);
  const [copiedTgCmd, setCopiedTgCmd] = useState(false);
  const [savingPrefs, setSavingPrefs] = useState(false);

  const [tgModalOpen, setTgModalOpen] = useState(false);
  const [tgInfo, setTgInfo] = useState<TelegramBotInfoDTO | null>(null);
  const [loadingTg, setLoadingTg] = useState(false);

  const [revokeTarget, setRevokeTarget] = useState<ActiveSessionDTO | null>(null);
  const [revokingSession, setRevokingSession] = useState(false);

  const [rotateConfirmOpen, setRotateConfirmOpen] = useState(false);
  const [rotating, setRotating] = useState(false);

  const profileQuery = useQuery({
    queryKey: ['portal', 'profile'],
    queryFn: getProfile,
  });

  const prefsQuery = useQuery({
    queryKey: ['portal', 'prefs'],
    queryFn: getUserPrefs,
  });

  const sessionsQuery = useQuery({
    queryKey: ['portal', 'sessions'],
    queryFn: getActiveSessions,
  });

  const profile = profileQuery.data;
  const prefs = prefsQuery.data;
  const sessions = sessionsQuery.data ?? [];
  const safeTgGroupUrl = sanitizeSafeUrl(prefs?.tg_discuss_url);
  const passwordMismatch = Boolean(confirmPassword && newPassword !== confirmPassword);

  const handleCopyUuid = async (uuid: string) => {
    const ok = await copyToClipboard(uuid);
    if (ok) {
      setCopiedUuid(true);
      toast.success(t('common.copied'));
      setTimeout(() => setCopiedUuid(false), 2000);
    }
  };

  const handleCopyTgCommand = async (cmd: string) => {
    const ok = await copyToClipboard(cmd);
    if (ok) {
      setCopiedTgCmd(true);
      toast.success(t('common.copied'));
      setTimeout(() => setCopiedTgCmd(false), 2000);
    }
  };

  const handlePasswordSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (newPassword.length < 8) {
      toast.error(t('auth.passwordTooShort'));
      return;
    }
    if (newPassword !== confirmPassword) {
      toast.error(t('auth.passwordMismatch'));
      return;
    }
    setChangingPwd(true);
    try {
      await changePassword({
        old_password: oldPassword,
        new_password: newPassword,
      });
      toast.success(t('profile.passwordChanged'));
      setOldPassword('');
      setNewPassword('');
      setConfirmPassword('');
      await queryClient.invalidateQueries({ queryKey: ['portal', 'sessions'] });
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setChangingPwd(false);
    }
  };

  const handleToggleNotification = async (
    field: 'remind_expire' | 'remind_traffic',
    value: boolean,
  ) => {
    setSavingPrefs(true);
    try {
      await updateProfile({ [field]: value });
      toast.success(t('profile.prefsUpdated'));
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['portal', 'profile'] }),
        refreshProfile(),
      ]);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setSavingPrefs(false);
    }
  };

  const handleOpenTelegramBind = async () => {
    setTgModalOpen(true);
    if (tgInfo) return;
    setLoadingTg(true);
    try {
      const info = await getTelegramBotInfo();
      setTgInfo(info);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setLoadingTg(false);
    }
  };

  const handleRevokeSession = async () => {
    if (!revokeTarget) return;
    setRevokingSession(true);
    try {
      await revokeActiveSession(revokeTarget.id);
      toast.success(t('profile.sessionRevoked'));
      setRevokeTarget(null);
      await queryClient.invalidateQueries({ queryKey: ['portal', 'sessions'] });
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setRevokingSession(false);
    }
  };

  const handleRotateCredentials = async () => {
    setRotating(true);
    try {
      await rotateCredentials();
      toast.success(t('profile.credentialsRotated'));
      setRotateConfirmOpen(false);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['portal', 'profile'] }),
        queryClient.invalidateQueries({ queryKey: ['portal', 'access'] }),
        refreshProfile(),
      ]);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : t('common.errorGeneric'));
    } finally {
      setRotating(false);
    }
  };

  if (profileQuery.isLoading && !profile) {
    return <PageLoader label={t('common.loading')} />;
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
          {t('profile.title')}
        </h1>
        <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('profile.subtitle')}</p>
      </div>

      {/* Wallet & Account Overview + Change Password */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
        <Card className="lg:col-span-5">
          <CardHeader>
            <div className="flex items-center gap-2">
              <Wallet className="h-4 w-4 text-[var(--ink-muted)]" />
              <CardTitle>{t('profile.walletTitle')}</CardTitle>
            </div>
          </CardHeader>
          <CardContent className="space-y-5">
            <div className="rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/55 p-4">
              <div className="text-xs font-medium text-[var(--ink-muted)]">
                {t('profile.balanceLabel')}
              </div>
              <div className="mt-1 text-2xl font-semibold tracking-tight text-[var(--ink-primary)] tabular-nums">
                {formatCents(profile?.balance ?? 0, currencySymbol)}
              </div>
              <p className="mt-1.5 text-xs text-[var(--ink-muted)]">{t('profile.balanceNote')}</p>
            </div>

            {profile ? (
              <dl className="space-y-2.5 text-sm">
                <div className="flex items-center justify-between gap-2">
                  <dt className="text-[var(--ink-muted)]">{t('profile.emailLabel')}</dt>
                  <dd className="font-medium text-[var(--ink-primary)]">{profile.email}</dd>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <dt className="text-[var(--ink-muted)]">{t('profile.uuidLabel')}</dt>
                  <dd className="flex items-center gap-1.5">
                    <span className="max-w-[168px] truncate font-mono text-xs text-[var(--ink-secondary)]">
                      {profile.uuid}
                    </span>
                    <button
                      type="button"
                      onClick={() => void handleCopyUuid(profile.uuid)}
                      aria-label={t('common.copy')}
                      className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-[var(--ink-muted)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
                    >
                      {copiedUuid ? (
                        <>
                          <Check className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                          <span className="text-emerald-600 dark:text-emerald-400">
                            {t('common.copiedShort')}
                          </span>
                        </>
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                    </button>
                  </dd>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <dt className="text-[var(--ink-muted)]">{t('profile.createdAtLabel')}</dt>
                  <dd className="text-xs text-[var(--ink-secondary)] tabular-nums">
                    {formatDateTime(profile.created_at, locale)}
                  </dd>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <dt className="text-[var(--ink-muted)]">{t('profile.lastLoginLabel')}</dt>
                  <dd className="text-xs text-[var(--ink-secondary)] tabular-nums">
                    {formatDateTime(profile.last_login_at, locale)}
                  </dd>
                </div>
              </dl>
            ) : null}
          </CardContent>
        </Card>

        {/* Change Password */}
        <Card className="lg:col-span-7">
          <CardHeader>
            <div className="flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-[var(--ink-muted)]" />
              <CardTitle>{t('profile.changePasswordTitle')}</CardTitle>
            </div>
            <button
              type="button"
              onClick={() => setShowPasswords((v) => !v)}
              className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--ink-muted)] transition-colors hover:bg-[var(--surface-subtle)] hover:text-[var(--ink-primary)] cursor-pointer"
              aria-label={t('auth.togglePassword')}
            >
              {showPasswords ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
            </button>
          </CardHeader>
          <CardContent>
            <form onSubmit={handlePasswordSubmit} className="space-y-4">
              <Input
                type={showPasswords ? 'text' : 'password'}
                label={t('auth.oldPassword')}
                placeholder={t('auth.passwordPlaceholder')}
                value={oldPassword}
                onChange={(e) => setOldPassword(e.target.value)}
                leftAddon={<Lock className="h-4 w-4" />}
                autoComplete="current-password"
                required
              />
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <Input
                  type={showPasswords ? 'text' : 'password'}
                  label={t('auth.newPassword')}
                  placeholder={t('auth.passwordPlaceholder')}
                  hint={t('profile.passwordHint')}
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                  leftAddon={<Lock className="h-4 w-4" />}
                  autoComplete="new-password"
                  required
                />
                <Input
                  type={showPasswords ? 'text' : 'password'}
                  label={t('auth.confirmPassword')}
                  placeholder={t('auth.passwordPlaceholder')}
                  error={passwordMismatch ? t('auth.passwordMismatch') : undefined}
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.target.value)}
                  leftAddon={<Lock className="h-4 w-4" />}
                  autoComplete="new-password"
                  required
                />
              </div>
              <div className="flex justify-end">
                <Button type="submit" variant="primary" loading={changingPwd}>
                  {t('profile.changePasswordBtn')}
                </Button>
              </div>
            </form>
          </CardContent>
        </Card>
      </div>

      {/* Email Notifications & Telegram Integration */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <div className="flex items-center gap-2">
              <Mail className="h-4 w-4 text-[var(--ink-muted)]" />
              <CardTitle>{t('profile.notificationsTitle')}</CardTitle>
            </div>
          </CardHeader>
          <CardContent className="space-y-4">
            <Switch
              checked={Boolean(profile?.remind_expire)}
              disabled={savingPrefs}
              onChange={(checked) => void handleToggleNotification('remind_expire', checked)}
              label={t('profile.remindExpire')}
              description={t('profile.remindExpireDesc')}
            />
            <div className="border-t border-[var(--border-default)] pt-4">
              <Switch
                checked={Boolean(profile?.remind_traffic)}
                disabled={savingPrefs}
                onChange={(checked) => void handleToggleNotification('remind_traffic', checked)}
                label={t('profile.remindTraffic')}
                description={t('profile.remindTrafficDesc')}
              />
            </div>
          </CardContent>
        </Card>

        {prefs?.tg_enabled || safeTgGroupUrl ? (
          <Card>
            <CardHeader>
              <div>
                <div className="flex items-center gap-2">
                  <MessageCircle className="h-4 w-4 text-[var(--accent-primary)]" />
                  <CardTitle>{t('profile.telegramTitle')}</CardTitle>
                </div>
                <CardDescription>{t('profile.telegramCardDesc')}</CardDescription>
              </div>
              {prefs?.tg_enabled ? (
                <Badge variant={profile?.telegram_id ? 'success' : 'neutral'} dot>
                  {profile?.telegram_id ? t('profile.telegramBound') : t('profile.telegramUnbound')}
                </Badge>
              ) : null}
            </CardHeader>
            <CardContent className="space-y-3">
              {prefs?.tg_enabled ? (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 px-4 py-3">
                  <div className="text-sm font-medium text-[var(--ink-primary)] tabular-nums">
                    {profile?.telegram_id
                      ? t('profile.telegramIdLabel', { id: String(profile.telegram_id) })
                      : t('profile.telegramUnbound')}
                  </div>
                  <Button size="sm" variant="primary" onClick={handleOpenTelegramBind}>
                    {t('profile.telegramBindBtn')}
                  </Button>
                </div>
              ) : null}

              {safeTgGroupUrl ? (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 px-4 py-3">
                  <div>
                    <div className="text-sm font-medium text-[var(--ink-primary)]">
                      {t('profile.telegramGroupTitle')}
                    </div>
                    <p className="mt-0.5 text-xs text-[var(--ink-muted)]">
                      {t('profile.telegramGroupDesc')}
                    </p>
                  </div>
                  <a href={safeTgGroupUrl} target="_blank" rel="noopener noreferrer">
                    <Button
                      size="sm"
                      variant="outline"
                      rightIcon={<ExternalLink className="h-3.5 w-3.5" />}
                    >
                      {t('profile.telegramJoinBtn')}
                    </Button>
                  </a>
                </div>
              ) : null}
            </CardContent>
          </Card>
        ) : null}
      </div>

      {/* Active Sessions Security Card */}
      <Card>
        <CardHeader>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <Shield className="h-4 w-4 text-[var(--accent-primary)]" />
              <CardTitle>{t('profile.sessionsTitle')}</CardTitle>
              {sessions.length > 0 ? (
                <Badge variant="neutral" size="sm">
                  {t('profile.sessionsCount', { count: sessions.length })}
                </Badge>
              ) : null}
            </div>
            <CardDescription>{t('profile.sessionsSubtitle')}</CardDescription>
          </div>
          <Button
            size="sm"
            variant="outline"
            loading={sessionsQuery.isFetching}
            onClick={() => void sessionsQuery.refetch()}
            leftIcon={<RefreshCw className="h-3.5 w-3.5" />}
          >
            {t('common.refresh')}
          </Button>
        </CardHeader>
        <CardContent>
          {sessionsQuery.isLoading ? (
            <PageLoader />
          ) : sessions.length === 0 ? (
            <EmptyState
              icon={<Laptop className="h-5 w-5" />}
              title={t('profile.noSessions')}
            />
          ) : (
            <div className="divide-y divide-[var(--border-default)]/70 overflow-hidden rounded-xl border border-[var(--border-default)]">
              {sessions.map((session) => (
                <div
                  key={session.id}
                  className={cn(
                    'flex flex-wrap items-center justify-between gap-3 px-4 py-3.5 transition-colors',
                    session.is_current ? 'bg-[var(--accent-soft)]/45' : 'bg-[var(--surface-card)]',
                  )}
                >
                  <div className="flex min-w-0 items-center gap-3">
                    <div
                      className={cn(
                        'flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border',
                        session.is_current
                          ? 'border-[var(--accent-primary)]/30 bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                          : 'border-[var(--border-subtle)] bg-[var(--surface-subtle)] text-[var(--ink-secondary)]',
                      )}
                    >
                      <Laptop className="h-4 w-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="truncate text-sm font-medium text-[var(--ink-primary)]">
                          {session.label || t('profile.sessionFallback', { id: session.id })}
                        </span>
                        {session.is_current ? (
                          <Badge variant="success" size="sm" dot>
                            {t('profile.currentSession')}
                          </Badge>
                        ) : null}
                      </div>
                      <div className="mt-0.5 flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-[var(--ink-muted)] tabular-nums">
                        <span>
                          {t('profile.lastUsed')}: {formatRelativeTime(session.last_used_at, locale)} (
                          {formatDateTime(session.last_used_at, locale)})
                        </span>
                        {session.expires_at ? (
                          <span>
                            {t('profile.expiresAt')}: {formatDateTime(session.expires_at, locale)}
                          </span>
                        ) : null}
                      </div>
                    </div>
                  </div>

                  {!session.is_current ? (
                    <Button
                      size="sm"
                      variant="outline"
                      className="text-rose-600 hover:border-rose-500/40 hover:bg-rose-500/10 dark:text-rose-400"
                      onClick={() => setRevokeTarget(session)}
                      leftIcon={<Trash2 className="h-3.5 w-3.5" />}
                    >
                      {t('profile.revokeSession')}
                    </Button>
                  ) : null}
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Danger Zone: Reset Subscription Credentials */}
      <Card className="border-rose-500/25">
        <CardHeader>
          <div className="flex items-center gap-2 text-rose-600 dark:text-rose-400">
            <AlertTriangle className="h-4 w-4" />
            <CardTitle className="text-rose-600 dark:text-rose-400">
              {t('profile.resetCredentialsTitle')}
            </CardTitle>
          </div>
        </CardHeader>
        <CardContent className="flex flex-wrap items-center justify-between gap-4">
          <p className="max-w-2xl text-sm leading-relaxed text-[var(--ink-secondary)]">
            {t('profile.resetCredentialsWarn')}
          </p>
          <Button
            variant="danger"
            onClick={() => setRotateConfirmOpen(true)}
            leftIcon={<RefreshCw className="h-4 w-4" />}
          >
            {t('profile.resetCredentialsBtn')}
          </Button>
        </CardContent>
      </Card>

      {/* Telegram Binding Modal */}
      <Modal
        open={tgModalOpen}
        onClose={() => setTgModalOpen(false)}
        title={t('profile.telegramBindTitle')}
        size="md"
      >
        {loadingTg ? (
          <PageLoader />
        ) : tgInfo ? (
          <div className="space-y-4 text-sm text-[var(--ink-secondary)]">
            <div className="space-y-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/40 p-4 text-xs leading-relaxed">
              <p>{t('profile.telegramStep1', { username: tgInfo.username })}</p>
              <p>{t('profile.telegramStep2')}</p>
              <p>{t('profile.telegramStep3')}</p>
            </div>
            <div className="flex items-center justify-between gap-2 rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)] p-3 font-mono text-xs break-all text-[var(--ink-primary)]">
              <span className="select-all">{tgInfo.bind_command}</span>
              <Button
                size="sm"
                variant="outline"
                onClick={() => void handleCopyTgCommand(tgInfo.bind_command)}
                leftIcon={
                  copiedTgCmd ? (
                    <Check className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )
                }
              >
                {copiedTgCmd ? `${t('common.copiedShort')} ✓` : t('common.copy')}
              </Button>
            </div>
            <div className="flex justify-end">
              <a
                href={`https://t.me/${encodeURIComponent(tgInfo.username)}`}
                target="_blank"
                rel="noopener noreferrer"
              >
                <Button variant="primary" rightIcon={<ExternalLink className="h-4 w-4" />}>
                  @{tgInfo.username}
                </Button>
              </a>
            </div>
          </div>
        ) : null}
      </Modal>

      {/* Revoke Session Confirm */}
      <ConfirmDialog
        open={Boolean(revokeTarget)}
        onClose={() => setRevokeTarget(null)}
        onConfirm={handleRevokeSession}
        title={t('profile.revokeSession')}
        description={t('profile.revokeConfirm')}
        confirmLabel={t('common.confirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={revokingSession}
      />

      {/* Rotate Credentials Confirm */}
      <ConfirmDialog
        open={rotateConfirmOpen}
        onClose={() => setRotateConfirmOpen(false)}
        onConfirm={handleRotateCredentials}
        title={t('profile.resetCredentialsTitle')}
        description={t('profile.resetCredentialsConfirm')}
        confirmLabel={t('common.confirm')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={rotating}
      />
    </div>
  );
}
