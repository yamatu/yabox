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

const DISALLOWED_TAGS = new Set([
  'form',
  'button',
  'textarea',
  'select',
  'option',
  'optgroup',
  'fieldset',
  'legend',
  'script',
  'style',
  'iframe',
  'object',
  'embed',
  'applet',
  'base',
  'link',
  'meta',
  'svg',
  'math',
  'template',
  'noscript',
  'frame',
  'frameset',
]);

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
).filter((tag) => !DISALLOWED_TAGS.has(tag.toLowerCase()));

const GLOBAL_SAFE_ATTRIBUTES: NonNullable<SanitizeSchema['attributes']>['*'] = [
  'abbr',
  'align',
  'alt',
  'ariaDescribedBy',
  'ariaLabel',
  'ariaLabelledBy',
  'colSpan',
  'color',
  'dateTime',
  'dir',
  'headers',
  'height',
  'hrefLang',
  'id',
  'lang',
  'open',
  'rowSpan',
  'scope',
  'size',
  'span',
  'start',
  'summary',
  'title',
  'vAlign',
  'width',
];

const safeHtmlSchema: SanitizeSchema = {
  ancestors: defaultSchema.ancestors,
  clobber: ['ariaDescribedBy', 'ariaLabelledBy', 'id', 'name'],
  clobberPrefix: 'doc-',
  tagNames: ALLOWED_HTML_TAGS,
  strip: [
    'script',
    'style',
    'iframe',
    'object',
    'embed',
    'form',
    'noscript',
    'template',
    'svg',
    'math',
  ],
  required: {
    input: {
      disabled: true,
      type: 'checkbox',
    },
  },
  attributes: {
    a: [
      'ariaDescribedBy',
      'ariaLabel',
      'ariaLabelledBy',
      'dataFootnoteBackref',
      'dataFootnoteRef',
      ['className', 'data-footnote-backref'],
      'href',
      ['target', '_blank'],
      'rel',
      'title',
    ],
    blockquote: ['cite'],
    code: [['className', /^language-[a-zA-Z0-9_+-]+$/]],
    del: ['cite'],
    details: ['open'],
    font: ['color', 'size'],
    h2: [['className', 'sr-only']],
    img: ['src', 'alt', 'title', 'width', 'height', 'align', 'longDesc'],
    input: [
      ['disabled', true],
      ['type', 'checkbox'],
      'checked',
    ],
    ins: ['cite'],
    li: [['className', 'task-list-item']],
    ol: [['className', 'contains-task-list']],
    q: ['cite'],
    section: ['dataFootnotes', ['className', 'footnotes']],
    source: ['src', 'type'],
    td: ['align', 'colSpan', 'rowSpan', 'width', 'height'],
    th: ['align', 'colSpan', 'rowSpan', 'width', 'height'],
    ul: [['className', 'contains-task-list']],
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
    '*': GLOBAL_SAFE_ATTRIBUTES,
  },
  protocols: {
    href: ['http', 'https', 'mailto', 'tel'],
    src: ['http', 'https'],
    poster: ['http', 'https'],
    cite: ['http', 'https'],
    longDesc: ['http', 'https'],
  },
};

function normalizeProtocolCheck(raw: string): string {
  // Remove ASCII whitespace and control characters that browsers strip before parsing URL schemes
  return raw.replace(/[\u0000-\u0020]+/g, '').toLowerCase();
}

function sanitizeSafeHref(href?: string): string | undefined {
  if (!href) return undefined;
  const trimmed = href.trim();
  if (!trimmed) return undefined;
  const normalized = normalizeProtocolCheck(trimmed);
  if (
    normalized.startsWith('javascript:') ||
    normalized.startsWith('vbscript:') ||
    normalized.startsWith('data:')
  ) {
    return undefined;
  }
  if (
    normalized.startsWith('http://') ||
    normalized.startsWith('https://') ||
    normalized.startsWith('mailto:') ||
    normalized.startsWith('tel:') ||
    trimmed.startsWith('#') ||
    (trimmed.startsWith('/') && !trimmed.startsWith('//') && !trimmed.startsWith('/\\'))
  ) {
    return trimmed;
  }
  // Allow plain relative links without a URL scheme
  if (!/^[a-z][a-z0-9+.-]*:/i.test(normalized) && !trimmed.startsWith('//')) {
    return trimmed;
  }
  return undefined;
}

function sanitizeSafeMediaSrc(src?: string): string | undefined {
  if (!src) return undefined;
  const trimmed = src.trim();
  if (!trimmed) return undefined;
  const normalized = normalizeProtocolCheck(trimmed);
  if (
    normalized.startsWith('javascript:') ||
    normalized.startsWith('vbscript:') ||
    normalized.startsWith('data:') ||
    normalized.startsWith('blob:')
  ) {
    return undefined;
  }
  if (
    normalized.startsWith('http://') ||
    normalized.startsWith('https://') ||
    (trimmed.startsWith('/') && !trimmed.startsWith('//') && !trimmed.startsWith('/\\'))
  ) {
    return trimmed;
  }
  return undefined;
}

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
  return /^https?:\/\//i.test(href.trim());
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
    <div className="group relative my-3.5 overflow-hidden rounded-xl border border-[var(--border-default)] bg-zinc-950 text-zinc-100 shadow-[var(--shadow-card)]">
      <button
        type="button"
        onClick={handleCopy}
        className="absolute top-2.5 right-2.5 inline-flex items-center gap-1 rounded-md border border-white/10 bg-white/10 px-2 py-1 text-[11px] font-medium text-zinc-200 transition-colors duration-150 hover:bg-white/20 cursor-pointer"
      >
        {copied ? (
          <Check className="h-3.5 w-3.5 text-emerald-400" />
        ) : (
          <Copy className="h-3.5 w-3.5" />
        )}
        <span>{copied ? t('common.copiedShort') : t('common.copy')}</span>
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
        '[&_h1]:mt-6 [&_h1]:text-xl [&_h1]:font-semibold [&_h1]:tracking-tight [&_h1]:text-[var(--ink-primary)]',
        '[&_h2]:mt-5 [&_h2]:border-b [&_h2]:border-[var(--border-subtle)] [&_h2]:pb-1.5 [&_h2]:text-base [&_h2]:font-semibold [&_h2]:tracking-tight [&_h2]:text-[var(--ink-primary)]',
        '[&_h3]:mt-4 [&_h3]:text-sm [&_h3]:font-semibold [&_h3]:text-[var(--ink-primary)]',
        '[&_h4]:mt-3 [&_h4]:text-sm [&_h4]:font-medium [&_h4]:text-[var(--ink-primary)]',
        '[&_h5]:mt-3 [&_h5]:text-xs [&_h5]:font-semibold [&_h5]:text-[var(--ink-primary)]',
        '[&_h6]:mt-3 [&_h6]:text-xs [&_h6]:font-medium [&_h6]:text-[var(--ink-muted)]',
        '[&_ul]:list-disc [&_ul]:space-y-1.5 [&_ul]:pl-5 [&_ol]:list-decimal [&_ol]:space-y-1.5 [&_ol]:pl-5',
        '[&_blockquote]:my-4 [&_blockquote]:rounded-r-lg [&_blockquote]:border-l-2 [&_blockquote]:border-[var(--accent-primary)]/60 [&_blockquote]:bg-[var(--surface-subtle)]/45 [&_blockquote]:py-2 [&_blockquote]:pr-3.5 [&_blockquote]:pl-4 [&_blockquote]:text-[var(--ink-secondary)]',
        '[&_hr]:my-5 [&_hr]:border-0 [&_hr]:border-t [&_hr]:border-[var(--border-default)]',
        '[&_details]:my-3.5 [&_details]:rounded-xl [&_details]:border [&_details]:border-[var(--border-default)] [&_details]:bg-[var(--surface-subtle)]/40 [&_details]:px-4 [&_details]:py-3',
        '[&_summary]:cursor-pointer [&_summary]:font-medium [&_summary]:text-[var(--ink-primary)] [&_summary]:select-none [&_details[open]>summary]:mb-2.5',
        '[&_figure]:my-4 [&_figcaption]:mt-2 [&_figcaption]:text-center [&_figcaption]:text-xs [&_figcaption]:text-[var(--ink-muted)]',
        '[&_mark]:rounded [&_mark]:bg-amber-500/20 [&_mark]:px-1 [&_mark]:py-0.5 [&_mark]:text-[var(--ink-primary)]',
        '[&_kbd]:rounded [&_kbd]:border [&_kbd]:border-[var(--border-strong)] [&_kbd]:bg-[var(--surface-subtle)] [&_kbd]:px-1.5 [&_kbd]:py-0.5 [&_kbd]:font-mono [&_kbd]:text-[11px] [&_kbd]:font-medium [&_kbd]:text-[var(--ink-primary)]',
        '[&_abbr]:cursor-help [&_abbr]:underline [&_abbr]:decoration-dotted [&_abbr]:underline-offset-2',
        '[&_center]:block [&_center]:text-center',
        '[&_video]:my-3.5 [&_video]:max-w-full [&_video]:rounded-xl [&_video]:border [&_video]:border-[var(--border-default)]',
        className,
      )}
    >
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        rehypePlugins={[rehypeRaw, [rehypeSanitize, safeHtmlSchema]]}
        components={{
          a: ({ href, target, title, children }) => {
            const safeHref = sanitizeSafeHref(href);
            if (!safeHref) {
              return <span className="text-[var(--ink-primary)]">{children}</span>;
            }
            const external = isExternalHref(safeHref);
            const effectiveTarget = external || target === '_blank' ? '_blank' : undefined;
            const effectiveRel = effectiveTarget === '_blank' ? 'noopener noreferrer' : undefined;
            return (
              <a
                href={safeHref}
                target={effectiveTarget}
                rel={effectiveRel}
                title={title}
                className="font-medium text-[var(--accent-primary)] underline decoration-[var(--accent-primary)]/40 underline-offset-2 transition-colors duration-150 hover:decoration-[var(--accent-primary)] break-words"
              >
                {children}
              </a>
            );
          },
          img: ({ src, alt, title, width, height }) => {
            const safeSrc = sanitizeSafeMediaSrc(src);
            if (!safeSrc) return null;
            return (
              <img
                src={safeSrc}
                alt={alt ?? ''}
                title={title}
                width={width}
                height={height}
                loading="lazy"
                referrerPolicy="no-referrer"
                className="my-3.5 max-w-full h-auto rounded-xl border border-[var(--border-default)]/70"
              />
            );
          },
          video: ({ src, poster, controls, width, height, preload, muted, playsInline, children }) => {
            const safeSrc = sanitizeSafeMediaSrc(src);
            const safePoster = sanitizeSafeMediaSrc(poster);
            return (
              <video
                src={safeSrc}
                poster={safePoster}
                controls={controls ?? true}
                width={width}
                height={height}
                preload={preload}
                muted={muted}
                playsInline={playsInline}
              >
                {children}
              </video>
            );
          },
          source: ({ src, type }) => {
            const safeSrc = sanitizeSafeMediaSrc(src);
            if (!safeSrc) return null;
            return <source src={safeSrc} type={type} />;
          },
          table: ({ children }) => (
            <div className="my-4 w-full overflow-x-auto rounded-xl border border-[var(--border-default)]">
              <table className="w-full border-collapse text-left text-xs">{children}</table>
            </div>
          ),
          thead: ({ children }) => (
            <thead className="bg-[var(--surface-subtle)]/75 text-[var(--ink-primary)]">
              {children}
            </thead>
          ),
          th: ({ children, align, colSpan, rowSpan }) => (
            <th
              align={align}
              colSpan={colSpan}
              rowSpan={rowSpan}
              className="border-b border-r border-[var(--border-default)] px-3.5 py-2.5 font-semibold last:border-r-0"
            >
              {children}
            </th>
          ),
          td: ({ children, align, colSpan, rowSpan }) => (
            <td
              align={align}
              colSpan={colSpan}
              rowSpan={rowSpan}
              className="border-b border-r border-[var(--border-default)]/80 px-3.5 py-2.5 align-top last:border-r-0"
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
                'rounded-md border border-[var(--border-subtle)] bg-[var(--surface-subtle)] px-1.5 py-0.5 font-mono text-[0.85em] text-[var(--ink-primary)] break-words',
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
