import type { ReactNode } from 'react';
import { AlertTriangle } from 'lucide-react';
import { useT } from '@/i18n';
import { Modal } from './Modal';
import { Button } from './Button';

export interface ConfirmDialogProps {
  open: boolean;
  onClose: () => void;
  onConfirm: () => void | Promise<void>;
  title: string;
  description?: ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  variant?: 'danger' | 'primary';
  loading?: boolean;
}

export function ConfirmDialog({
  open,
  onClose,
  onConfirm,
  title,
  description,
  confirmLabel,
  cancelLabel,
  variant = 'primary',
  loading = false,
}: ConfirmDialogProps) {
  const { t } = useT();

  return (
    <Modal
      open={open}
      onClose={loading ? () => undefined : onClose}
      size="sm"
      hideCloseButton={loading}
      footer={
        <>
          <Button variant="outline" onClick={onClose} disabled={loading}>
            {cancelLabel ?? t('common.cancel')}
          </Button>
          <Button
            variant={variant === 'danger' ? 'danger' : 'primary'}
            onClick={onConfirm}
            loading={loading}
          >
            {confirmLabel ?? t('common.confirm')}
          </Button>
        </>
      }
    >
      <div className="flex items-start gap-3.5">
        {variant === 'danger' ? (
          <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-rose-500/10 text-rose-600 dark:text-rose-400">
            <AlertTriangle className="h-4.5 w-4.5" />
          </div>
        ) : null}
        <div className="min-w-0 flex-1">
          <h3 className="text-[15px] font-semibold text-[var(--ink-primary)]">{title}</h3>
          {description ? (
            <div className="mt-1.5 text-sm leading-relaxed text-[var(--ink-secondary)]">
              {description}
            </div>
          ) : null}
        </div>
      </div>
    </Modal>
  );
}
