import { isValidElement, useState, type ReactNode } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import rehypeRaw from 'rehype-raw';
import rehypeSanitize, { defaultSchema, type Options as SanitizeSchema } from 'rehype-sanitize';
import { Check, Copy } from 'lucide-react';
import { toast } from 'sonner';
import { cn } from '@/lib/cn';
import { useT } from '@/i18n';
import { copyToClipboard } from './format';

export interface MarkdownViewProps {
  content: string;
  className?: string;
}

const ALLOWED_HTML_TAGS: string[] = Array.from(
  new Set([
    ...(defaultSchema.tagNames ?? []),
    'a',
    'br',
    'p',
    'div',
    'span',
    'img',
    'strong',
    'b',
    'em',
    'i',
    'u',
    's',
    'del',
    'ins',
    'mark',
    'small',
    'sub',
    'sup',
    'hr',
    'h1',
    'h2',
    'h3',
    'h4',
    'h5',
    'h6',
    'ul',
    'ol',
    'li',
    'blockquote',
    'pre',
    'code',
    'table',
    'thead',
    'tbody',
    'tfoot',
    'tr',
    'th',
    'td',
    'details',
    'summary',
    'figure',
    'figcaption',
    'video',
    'source',
    'kbd',
    'abbr',
    'center',
    'font',
  ]),
);

const safeHtmlSchema: SanitizeSchema = {
  ...defaultSchema,
  tagNames: ALLOWED_HTML_TAGS,
  strip: ['script', 'style', 'iframe', 'object', 'embed'],
  attributes: {
    ...defaultSchema.attributes,
    a: [
      ...(defaultSchema.attributes?.a ?? []),
      'href',
      'target',
      'rel',
      'title',
    ],
    img: [
      ...(defaultSchema.attributes?.img ?? []),
      'src',
      'alt',
      'title',
      'width',
      'height',
      'align',
    ],
    video: [
      'src',
      'controls',
      'width',
      'height',
      'poster',
      'preload',
      'muted',
      'playsInline',
    ],
    source: [
      ...(defaultSchema.attributes?.source ?? []),
      'src',
      'type',
    ],
    font: ['color', 'size'],
    details: ['open'],
    th: ['align', 'colSpan', 'rowSpan', 'width', 'height'],
    td: ['align', 'colSpan', 'rowSpan', 'width', 'height'],
    '*': [
      ...(defaultSchema.attributes?.['*'] ?? []),
      'title',
      'alt',
      'width',
      'height',
      'align',
      'colSpan',
      'rowSpan',
      'open',
      'color',
      'size',
      ['className', /^[a-zA-Z0-9_\-:/.[\]%]+$/],
    ],
  },
  protocols: {
    ...defaultSchema.protocols,
    href: ['http', 'https', 'mailto', 'tel'],
    src: ['http', 'https'],
    poster: ['http', 'https'],
    cite: ['http', 'https'],
    longDesc: ['http', 'https'],
  },
};

function extractText(node: ReactNode): string {
  if (node === null || node === undefined || typeof node === 'boolean') return '';
  if (typeof node === 'string' || typeof node === 'number') return String(node);
  if (Array.isArray(node)) return node.map(extractText).join('');
  if (isValidElement<{ children?: ReactNode }>(node)) {
    return extractText(node.props.children);
  }
  return '';
}

function isExternalHref(href?: string): boolean {
  if (!href) return false;
  return /^(?:https?:)?\/\//i.test(href.trim());
}

function CodeBlock({ text, className }: { text: string; className?: string }) {
  const { t } = useT();
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    const ok = await copyToClipboard(text);
    if (ok) {
      setCopied(true);
      toast.success(t('common.copied'));
      setTimeout(() => setCopied(false), 1800);
    }
  };

  return (
    <div className="group relative my-3.5 overflow-hidden rounded-lg border border-[var(--border-default)] bg-zinc-950 text-zinc-100">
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
        'min-w-0 break-words space-y-3.5 text-sm leading-7 text-[var(--ink-secondary)]',
        '[&_p]:break-words [&_div]:break-words [&_li]:break-words',
        '[&_strong]:font-semibold [&_strong]:text-[var(--ink-primary)] [&_b]:font-semibold [&_b]:text-[var(--ink-primary)]',
        '[&_h1]:mt-5 [&_h1]:text-xl [&_h1]:font-semibold [&_h1]:tracking-tight [&_h1]:text-[var(--ink-primary)]',
        '[&_h2]:mt-5 [&_h2]:text-base [&_h2]:font-semibold [&_h2]:tracking-tight [&_h2]:text-[var(--ink-primary)]',
        '[&_h3]:mt-4 [&_h3]:text-sm [&_h3]:font-semibold [&_h3]:text-[var(--ink-primary)]',
        '[&_h4]:mt-3 [&_h4]:text-sm [&_h4]:font-medium [&_h4]:text-[var(--ink-primary)]',
        '[&_h5]:mt-3 [&_h5]:text-xs [&_h5]:font-semibold [&_h5]:text-[var(--ink-primary)]',
        '[&_h6]:mt-3 [&_h6]:text-xs [&_h6]:font-medium [&_h6]:text-[var(--ink-muted)]',
        '[&_ul]:list-disc [&_ul]:space-y-1 [&_ul]:pl-5 [&_ol]:list-decimal [&_ol]:space-y-1 [&_ol]:pl-5',
        '[&_blockquote]:my-3.5 [&_blockquote]:border-l-2 [&_blockquote]:border-[var(--border-strong)] [&_blockquote]:pl-3.5 [&_blockquote]:text-[var(--ink-muted)]',
        '[&_hr]:my-5 [&_hr]:border-0 [&_hr]:border-t [&_hr]:border-[var(--border-default)]',
        '[&_details]:my-3.5 [&_details]:rounded-lg [&_details]:border [&_details]:border-[var(--border-default)] [&_details]:bg-[var(--surface-subtle)]/35 [&_details]:px-4 [&_details]:py-3',
        '[&_summary]:cursor-pointer [&_summary]:font-medium [&_summary]:text-[var(--ink-primary)] [&_summary]:select-none [&_details[open]>summary]:mb-2',
        '[&_figure]:my-4 [&_figcaption]:mt-2 [&_figcaption]:text-center [&_figcaption]:text-xs [&_figcaption]:text-[var(--ink-muted)]',
        '[&_mark]:rounded [&_mark]:bg-amber-500/20 [&_mark]:px-1 [&_mark]:py-0.5 [&_mark]:text-[var(--ink-primary)]',
        '[&_kbd]:rounded [&_kbd]:border [&_kbd]:border-[var(--border-strong)] [&_kbd]:bg-[var(--surface-subtle)] [&_kbd]:px-1.5 [&_kbd]:py-0.5 [&_kbd]:font-mono [&_kbd]:text-[11px] [&_kbd]:font-medium [&_kbd]:text-[var(--ink-primary)]',
        '[&_abbr]:cursor-help [&_abbr]:underline [&_abbr]:decoration-dotted [&_abbr]:underline-offset-2',
        '[&_center]:block [&_center]:text-center',
        '[&_video]:my-3.5 [&_video]:max-w-full [&_video]:rounded-lg [&_video]:border [&_video]:border-[var(--border-default)]',
        className,
      )}
    >
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        rehypePlugins={[rehypeRaw, [rehypeSanitize, safeHtmlSchema]]}
        components={{
          a: ({ href, target, rel, title, children }) => {
            const external = isExternalHref(href);
            const effectiveTarget = external ? '_blank' : target;
            const effectiveRel =
              external || effectiveTarget === '_blank' ? 'noopener noreferrer' : rel;
            return (
              <a
                href={href}
                target={effectiveTarget}
                rel={effectiveRel}
                title={title}
                className="font-medium text-[var(--accent-primary)] underline underline-offset-2 transition-opacity hover:opacity-80 break-words"
              >
                {children}
              </a>
            );
          },
          img: ({ src, alt, title, width, height }) => (
            <img
              src={src}
              alt={alt ?? ''}
              title={title}
              width={width}
              height={height}
              loading="lazy"
              className="my-3 max-w-full h-auto rounded-lg border border-[var(--border-default)]/60"
            />
          ),
          table: ({ children }) => (
            <div className="my-4 w-full overflow-x-auto rounded-lg border border-[var(--border-default)]">
              <table className="w-full border-collapse text-left text-xs">{children}</table>
            </div>
          ),
          thead: ({ children }) => (
            <thead className="bg-[var(--surface-subtle)]/65 text-[var(--ink-primary)]">
              {children}
            </thead>
          ),
          th: ({ children, align, colSpan, rowSpan }) => (
            <th
              align={align}
              colSpan={colSpan}
              rowSpan={rowSpan}
              className="border-b border-r border-[var(--border-default)] px-3 py-2 font-semibold last:border-r-0"
            >
              {children}
            </th>
          ),
          td: ({ children, align, colSpan, rowSpan }) => (
            <td
              align={align}
              colSpan={colSpan}
              rowSpan={rowSpan}
              className="border-b border-r border-[var(--border-default)]/80 px-3 py-2 align-top last:border-r-0"
            >
              {children}
            </td>
          ),
          tr: ({ children }) => (
            <tr className="last:[&_td]:border-b-0">{children}</tr>
          ),
          pre: ({ children }) => {
            let codeClass: string | undefined;
            if (isValidElement<{ className?: string }>(children)) {
              codeClass = children.props.className;
            }
            const text = extractText(children).replace(/\n$/, '');
            return <CodeBlock text={text} className={codeClass} />;
          },
          code: ({ className: codeClass, children }) => (
            <code
              className={cn(
                'rounded bg-[var(--surface-subtle)] px-1.5 py-0.5 font-mono text-[0.85em] text-[var(--ink-primary)] break-words',
                codeClass,
              )}
            >
              {children}
            </code>
          ),
        }}
      >
        {content}
      </ReactMarkdown>
    </div>
  );
}
