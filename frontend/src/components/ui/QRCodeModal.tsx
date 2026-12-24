import { useMemo, useState } from 'react';
import { QRCodeSVG } from 'qrcode.react';
import { Check, Copy } from 'lucide-react';
import { toast } from 'sonner';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { Modal } from './Modal';
import { Button } from './Button';
import { copyToClipboard } from './format';

const DEFAULT_PROTOCOL_FILTERS = [
  'anytls',
  'vless',
  'hysteria',
  'hysteria2',
  'shadowsocks',
  'vmess',
  'trojan',
  'tuic',
] as const;

export interface QRCodeModalProps {
  open: boolean;
  onClose: () => void;
  title: string;
  description?: string;
  value: string;
  enableProtocolFilter?: boolean;
  protocolOptions?: string[];
  filterLabel?: string;
  copyLabel?: string;
}

function appendTypesParam(baseUrl: string, types: string[]): string {
  if (types.length === 0) return baseUrl;
  const sep = baseUrl.includes('?') ? '&' : '?';
  return `${baseUrl}${sep}types=${encodeURIComponent(types.join(','))}`;
}

export function QRCodeModal({
  open,
  onClose,
  title,
  description,
  value,
  enableProtocolFilter = false,
  protocolOptions,
  filterLabel,
  copyLabel,
}: QRCodeModalProps) {
  const { t } = useT();
  const [filterMode, setFilterMode] = useState<'auto' | 'all' | 'custom'>('auto');
  const [selectedProtocols, setSelectedProtocols] = useState<string[]>([]);
  const [copied, setCopied] = useState(false);

  const protocols = useMemo(
    () =>
      protocolOptions && protocolOptions.length > 0
        ? protocolOptions
        : Array.from(DEFAULT_PROTOCOL_FILTERS),
    [protocolOptions],
  );

  const effectiveValue = useMemo(() => {
    if (!enableProtocolFilter) return value;
    if (filterMode === 'auto') return value;
    if (filterMode === 'all') return appendTypesParam(value, ['all']);
    return appendTypesParam(value, selectedProtocols);
  }, [enableProtocolFilter, value, filterMode, selectedProtocols]);

  const toggleProtocol = (proto: string) => {
    setFilterMode('custom');
    setSelectedProtocols((prev) =>
      prev.includes(proto) ? prev.filter((p) => p !== proto) : [...prev, proto],
    );
  };

  const handleCopy = async () => {
    const ok = await copyToClipboard(effectiveValue);
    if (ok) {
      setCopied(true);
      toast.success(t('common.copied'));
      setTimeout(() => setCopied(false), 1800);
    }
  };

  const resolvedFilterLabel = filterLabel ?? t('dashboard.qrProtocolFilter');
  const resolvedCopyLabel = copyLabel ?? t('dashboard.copySubUrl');

  return (
    <Modal open={open} onClose={onClose} title={title} description={description} size="sm">
      <div className="flex flex-col items-center gap-4">
        <div className="rounded-xl border border-[var(--border-default)] bg-white p-4 shadow-[var(--shadow-card)]">
          <QRCodeSVG value={effectiveValue || ' '} size={212} level="M" includeMargin={false} />
        </div>

        {enableProtocolFilter ? (
          <div className="w-full space-y-2">
            <div className="text-xs font-medium text-[var(--ink-secondary)]">
              {resolvedFilterLabel}
            </div>
            <div className="flex flex-wrap gap-1.5">
              <button
                type="button"
                onClick={() => {
                  setFilterMode('auto');
                  setSelectedProtocols([]);
                }}
                className={cn(
                  'rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer',
                  filterMode === 'auto'
                    ? 'border-[var(--ink-primary)] bg-[var(--btn-primary-bg)] text-[var(--btn-primary-fg)]'
                    : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]',
                )}
              >
                {t('dashboard.filterAuto')}
              </button>
              <button
                type="button"
                onClick={() => {
                  setFilterMode('all');
                  setSelectedProtocols([]);
                }}
                className={cn(
                  'rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer',
                  filterMode === 'all'
                    ? 'border-[var(--ink-primary)] bg-[var(--btn-primary-bg)] text-[var(--btn-primary-fg)]'
                    : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]',
                )}
              >
                {t('common.all')}
              </button>
              {protocols.map((proto) => {
                const active = filterMode === 'custom' && selectedProtocols.includes(proto);
                return (
                  <button
                    key={proto}
                    type="button"
                    onClick={() => toggleProtocol(proto)}
                    className={cn(
                      'rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer',
                      active
                        ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                        : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:bg-[var(--surface-subtle)]',
                    )}
                  >
                    {proto}
                  </button>
                );
              })}
            </div>
          </div>
        ) : null}

        <div className="w-full rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/60 px-3 py-2 font-mono text-[11px] break-all text-[var(--ink-secondary)]">
          {effectiveValue}
        </div>

        <Button
          variant="primary"
          className="w-full"
          onClick={handleCopy}
          leftIcon={copied ? <Check className="h-4 w-4" /> : <Copy className="h-4 w-4" />}
        >
          {copied ? t('common.copied') : resolvedCopyLabel}
        </Button>
      </div>
    </Modal>
  );
}
