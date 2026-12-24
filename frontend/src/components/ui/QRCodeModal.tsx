import { useEffect, useMemo, useRef, useState } from 'react';
import { QRCodeSVG } from 'qrcode.react';
import { Check, Copy, Download } from 'lucide-react';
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
  fileName?: string;
}

function appendTypesParam(baseUrl: string, types: string[]): string {
  if (types.length === 0) return baseUrl;
  const sep = baseUrl.includes('?') ? '&' : '?';
  return `${baseUrl}${sep}types=${encodeURIComponent(types.join(','))}`;
}

function triggerDownloadBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function serializeQrSvgWithQuietZone(svgEl: SVGSVGElement): string {
  const clone = svgEl.cloneNode(true) as SVGSVGElement;
  if (!clone.getAttribute('xmlns')) {
    clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
  }
  const viewBox = clone.getAttribute('viewBox');
  const padding = 2;
  if (viewBox) {
    const parts = viewBox.split(/\s+/).map(Number);
    if (parts.length === 4 && parts.every((n) => Number.isFinite(n))) {
      const [vx, vy, vw, vh] = parts;
      clone.setAttribute(
        'viewBox',
        `${vx - padding} ${vy - padding} ${vw + padding * 2} ${vh + padding * 2}`,
      );
      const bg = document.createElementNS('http://www.w3.org/2000/svg', 'rect');
      bg.setAttribute('x', String(vx - padding));
      bg.setAttribute('y', String(vy - padding));
      bg.setAttribute('width', String(vw + padding * 2));
      bg.setAttribute('height', String(vh + padding * 2));
      bg.setAttribute('fill', '#ffffff');
      clone.insertBefore(bg, clone.firstChild);
    }
  }
  clone.setAttribute('width', '512');
  clone.setAttribute('height', '512');
  return new XMLSerializer().serializeToString(clone);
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
  fileName = 'qrcode',
}: QRCodeModalProps) {
  const { t } = useT();
  const [filterMode, setFilterMode] = useState<'auto' | 'all' | 'custom'>('auto');
  const [selectedProtocols, setSelectedProtocols] = useState<string[]>([]);
  const [copied, setCopied] = useState(false);
  const [exportingPng, setExportingPng] = useState(false);
  const qrWrapperRef = useRef<HTMLDivElement>(null);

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

  useEffect(() => {
    setCopied(false);
  }, [effectiveValue, open]);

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

  const handleDownloadSvg = () => {
    const svgEl = qrWrapperRef.current?.querySelector('svg');
    if (!svgEl) return;
    const svgString = serializeQrSvgWithQuietZone(svgEl);
    const blob = new Blob([svgString], { type: 'image/svg+xml;charset=utf-8' });
    triggerDownloadBlob(blob, `${fileName}.svg`);
    toast.success(t('common.downloaded'));
  };

  const handleDownloadPng = () => {
    const svgEl = qrWrapperRef.current?.querySelector('svg');
    if (!svgEl) return;
    setExportingPng(true);
    try {
      const svgString = serializeQrSvgWithQuietZone(svgEl);
      const svgBlob = new Blob([svgString], { type: 'image/svg+xml;charset=utf-8' });
      const svgUrl = URL.createObjectURL(svgBlob);
      const img = new Image();
      img.onload = () => {
        try {
          const size = 640;
          const pad = 48;
          const canvas = document.createElement('canvas');
          canvas.width = size;
          canvas.height = size;
          const ctx = canvas.getContext('2d');
          if (ctx) {
            ctx.fillStyle = '#ffffff';
            ctx.fillRect(0, 0, size, size);
            ctx.drawImage(img, pad, pad, size - pad * 2, size - pad * 2);
            canvas.toBlob((pngBlob) => {
              if (pngBlob) {
                triggerDownloadBlob(pngBlob, `${fileName}.png`);
                toast.success(t('common.downloaded'));
              }
              setExportingPng(false);
            }, 'image/png');
          } else {
            setExportingPng(false);
          }
        } finally {
          URL.revokeObjectURL(svgUrl);
        }
      };
      img.onerror = () => {
        URL.revokeObjectURL(svgUrl);
        setExportingPng(false);
        toast.error(t('common.errorGeneric'));
      };
      img.src = svgUrl;
    } catch {
      setExportingPng(false);
      toast.error(t('common.errorGeneric'));
    }
  };

  const resolvedFilterLabel = filterLabel ?? t('dashboard.qrProtocolFilter');
  const resolvedCopyLabel = copyLabel ?? t('dashboard.copySubUrl');

  return (
    <Modal open={open} onClose={onClose} title={title} description={description} size="sm">
      <div className="flex flex-col items-center gap-4">
        {/* Pure white padded square guarantees instant camera scan in both light & dark modes */}
        <div
          ref={qrWrapperRef}
          className="rounded-2xl bg-white p-4 shadow-[0_6px_24px_-6px_rgba(0,0,0,0.16)] ring-1 ring-black/10"
        >
          <QRCodeSVG
            value={effectiveValue || ' '}
            size={212}
            level="M"
            bgColor="#ffffff"
            fgColor="#09090b"
            includeMargin={false}
          />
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
                  'rounded-lg border px-2.5 py-1 text-xs font-medium transition-all duration-150 cursor-pointer',
                  filterMode === 'auto'
                    ? 'border-[var(--btn-primary-bg)] bg-[var(--btn-primary-bg)] text-[var(--btn-primary-fg)]'
                    : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]',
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
                  'rounded-lg border px-2.5 py-1 text-xs font-medium transition-all duration-150 cursor-pointer',
                  filterMode === 'all'
                    ? 'border-[var(--btn-primary-bg)] bg-[var(--btn-primary-bg)] text-[var(--btn-primary-fg)]'
                    : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]',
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
                      'rounded-lg border px-2.5 py-1 text-xs font-medium transition-all duration-150 cursor-pointer',
                      active
                        ? 'border-[var(--accent-primary)] bg-[var(--accent-soft)] text-[var(--accent-primary)]'
                        : 'border-[var(--border-default)] bg-[var(--surface-card)] text-[var(--ink-secondary)] hover:border-[var(--border-strong)] hover:bg-[var(--surface-subtle)]',
                    )}
                  >
                    {proto}
                  </button>
                );
              })}
            </div>
          </div>
        ) : null}

        <div className="w-full rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/70 px-3 py-2 font-mono text-[11px] break-all text-[var(--ink-secondary)] select-all">
          {effectiveValue}
        </div>

        <div className="flex w-full flex-col gap-2">
          <Button
            variant="primary"
            className="w-full"
            onClick={handleCopy}
            leftIcon={
              copied ? (
                <Check className="h-4 w-4 text-emerald-400 dark:text-emerald-600" />
              ) : (
                <Copy className="h-4 w-4" />
              )
            }
          >
            {copied ? `${t('common.copiedShort')} ✓` : resolvedCopyLabel}
          </Button>
          <div className="grid grid-cols-2 gap-2">
            <Button
              variant="outline"
              size="sm"
              loading={exportingPng}
              onClick={handleDownloadPng}
              leftIcon={<Download className="h-3.5 w-3.5" />}
            >
              {t('common.downloadPng')}
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={handleDownloadSvg}
              leftIcon={<Download className="h-3.5 w-3.5" />}
            >
              {t('common.downloadSvg')}
            </Button>
          </div>
        </div>
      </div>
    </Modal>
  );
}
