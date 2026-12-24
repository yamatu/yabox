import { useState, type ReactNode } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { Check, Copy } from 'lucide-react';
import { toast } from 'sonner';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { copyToClipboard } from './format';

export interface MarkdownViewProps {
  content: string;
  className?: string;
}

function CodeBlock({ children, className }: { children?: ReactNode; className?: string }) {
  const { t } = useT();
  const [copied, setCopied] = useState(false);
  const text = String(children ?? '').replace(/\n$/, '');
  const isBlock = Boolean(className) || text.includes('\n');

  if (!isBlock) {
    return (
      <code className="rounded bg-[var(--surface-subtle)] px-1.5 py-0.5 font-mono text-[0.85em] text-[var(--ink-primary)]">
        {children}
      </code>
    );
  }

  const handleCopy = async () => {
    const ok = await copyToClipboard(text);
    if (ok) {
      setCopied(true);
      toast.success(t('common.copied'));
      setTimeout(() => setCopied(false), 1800);
    }
  };

  return (
    <div className="group relative my-3 overflow-hidden rounded-lg border border-[var(--border-default)] bg-zinc-950 text-zinc-100">
      <button
        type="button"
        onClick={handleCopy}
        className="absolute top-2 right-2 inline-flex items-center gap-1 rounded-md bg-white/10 px-2 py-1 text-[11px] font-medium text-zinc-200 transition-colors hover:bg-white/20 cursor-pointer"
      >
        {copied ? (
          <Check className="h-3.5 w-3.5 text-emerald-400" />
        ) : (
          <Copy className="h-3.5 w-3.5" />
        )}
        <span>{copied ? t('common.copied') : t('common.copy')}</span>
      </button>
      <pre className="overflow-x-auto p-4 pr-24 font-mono text-xs leading-relaxed">
        <code className={className}>{text}</code>
      </pre>
    </div>
  );
}

export function MarkdownView({ content, className }: MarkdownViewProps) {
  return (
    <div
      className={cn(
        'space-y-3.5 text-sm leading-7 text-[var(--ink-secondary)] [&_h1]:mt-5 [&_h1]:text-xl [&_h1]:font-semibold [&_h1]:tracking-tight [&_h1]:text-[var(--ink-primary)] [&_h2]:mt-5 [&_h2]:text-base [&_h2]:font-semibold [&_h2]:tracking-tight [&_h2]:text-[var(--ink-primary)] [&_h3]:mt-4 [&_h3]:text-sm [&_h3]:font-semibold [&_h3]:text-[var(--ink-primary)] [&_ul]:list-disc [&_ul]:pl-5 [&_ol]:list-decimal [&_ol]:pl-5 [&_li]:my-1 [&_blockquote]:border-l-2 [&_blockquote]:border-[var(--border-strong)] [&_blockquote]:pl-3.5 [&_blockquote]:text-[var(--ink-muted)] [&_hr]:border-[var(--border-default)] [&_table]:w-full [&_table]:border-collapse [&_th]:border [&_th]:border-[var(--border-default)] [&_th]:bg-[var(--surface-subtle)]/60 [&_th]:px-3 [&_th]:py-1.5 [&_th]:text-left [&_th]:text-xs [&_td]:border [&_td]:border-[var(--border-default)] [&_td]:px-3 [&_td]:py-1.5 [&_td]:text-xs [&_img]:max-w-full [&_img]:rounded-lg',
        className,
      )}
    >
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          a: ({ href, children }) => (
            <a
              href={href}
              target="_blank"
              rel="noopener noreferrer"
              className="font-medium text-[var(--accent-primary)] underline decoration-[var(--accent-primary)]/35 underline-offset-2 hover:decoration-[var(--accent-primary)]"
            >
              {children}
            </a>
          ),
          pre: ({ children }) => <>{children}</>,
          code: ({ className: codeClass, children }) => (
            <CodeBlock className={codeClass}>{children}</CodeBlock>
          ),
        }}
      >
        {content}
      </ReactMarkdown>
    </div>
  );
}
