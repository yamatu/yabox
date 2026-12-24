import { useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { BookOpen, ChevronRight, FileText, FolderOpen, MessageSquare, Search } from 'lucide-react';
import { toast } from 'sonner';
import { useT } from '@/i18n';
import { getDocDetail, getDocs } from '@/api/portal';
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  Drawer,
  EmptyState,
  Input,
  MarkdownView,
  PageLoader,
  Select,
  Tabs,
  copyToClipboard,
  formatDate,
} from '@/components/ui';
import { SUPPORTED_LOCALES, type LocaleCode } from '@/types/common';

declare global {
  interface Window {
    copy?: (text: string) => void;
    jump?: (docId: number | string) => void;
  }
}

export function KnowledgePage() {
  const { t, locale } = useT();
  const [docLang, setDocLang] = useState<LocaleCode>(locale);
  const [search, setSearch] = useState('');
  const [activeCategory, setActiveCategory] = useState<string>('__all__');
  const [openDocId, setOpenDocId] = useState<number | null>(null);

  useEffect(() => {
    setDocLang(locale);
  }, [locale]);

  const docsQuery = useQuery({
    queryKey: ['portal', 'docs', docLang, search.trim()],
    queryFn: () => getDocs({ lang: docLang, q: search.trim() || undefined }),
  });

  const detailQuery = useQuery({
    queryKey: ['portal', 'doc-detail', openDocId, docLang],
    queryFn: () => getDocDetail(openDocId!, docLang),
    enabled: openDocId !== null,
  });

  // Expose interactive copy/jump helpers while reader is active
  useEffect(() => {
    if (openDocId === null) return;
    window.copy = (text: string) => {
      void copyToClipboard(text).then((ok) => {
        if (ok) toast.success(t('common.copied'));
      });
    };
    window.jump = (targetId: number | string) => {
      const numeric = Number(targetId);
      if (Number.isFinite(numeric)) setOpenDocId(numeric);
    };
    return () => {
      delete window.copy;
      delete window.jump;
    };
  }, [openDocId, t]);

  const categories = docsQuery.data?.categories ?? [];

  const categoryTabs = useMemo(() => {
    return [
      { key: '__all__', label: t('knowledge.allCategories') },
      ...categories.map((c) => ({
        key: c.category,
        label: c.category,
        badge: c.items.length,
      })),
    ];
  }, [categories, t]);

  const visibleGroups = useMemo(() => {
    if (activeCategory === '__all__') return categories;
    return categories.filter((c) => c.category === activeCategory);
  }, [categories, activeCategory]);

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-[var(--ink-primary)]">
            {t('knowledge.title')}
          </h1>
          <p className="mt-1 text-sm text-[var(--ink-muted)]">{t('knowledge.subtitle')}</p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Input
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder={t('knowledge.searchPlaceholder')}
            leftAddon={<Search className="h-4 w-4" />}
            containerClassName="w-64"
          />
          <Select
            value={docLang}
            onChange={(e) => {
              setDocLang(e.target.value as LocaleCode);
              setActiveCategory('__all__');
            }}
            options={SUPPORTED_LOCALES.map((l) => ({ label: l.label, value: l.code }))}
            containerClassName="w-36"
          />
        </div>
      </div>

      {categories.length > 1 ? (
        <Tabs value={activeCategory} onChange={setActiveCategory} items={categoryTabs} />
      ) : null}

      {docsQuery.isLoading ? (
        <PageLoader label={t('common.loading')} />
      ) : visibleGroups.length === 0 ? (
        <EmptyState
          icon={<BookOpen className="h-5 w-5" />}
          title={t('knowledge.noDocs')}
          description={t('knowledge.noDocsDesc')}
          action={
            search.trim() ? (
              <Button variant="outline" size="sm" onClick={() => setSearch('')}>
                {t('common.clearSearch')}
              </Button>
            ) : (
              <Link to="/tickets">
                <Button variant="outline" size="sm" leftIcon={<MessageSquare className="h-3.5 w-3.5" />}>
                  {t('knowledge.contactSupport')}
                </Button>
              </Link>
            )
          }
        />
      ) : (
        <div className="grid grid-cols-1 gap-5 md:grid-cols-2">
          {visibleGroups.map((group) => (
            <Card
              key={group.category}
              className="overflow-hidden transition-all duration-150 hover:border-[var(--border-strong)] hover:shadow-[var(--shadow-card-hover)]"
            >
              <CardHeader className="border-b border-[var(--border-default)] bg-[var(--surface-subtle)]/35 pb-3.5">
                <div className="flex items-center gap-2.5">
                  <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-[var(--border-subtle)] bg-[var(--surface-card)] text-[var(--accent-primary)]">
                    <FolderOpen className="h-3.5 w-3.5" />
                  </div>
                  <CardTitle>{group.category}</CardTitle>
                </div>
                <Badge variant="neutral" size="sm">
                  {t('knowledge.articlesCount', { count: group.items.length })}
                </Badge>
              </CardHeader>
              <CardContent className="p-0">
                <div className="divide-y divide-[var(--border-default)]/70">
                  {group.items.map((item) => (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => setOpenDocId(item.id)}
                      className="group flex w-full items-center justify-between gap-3 px-5 py-3.5 text-left transition-colors duration-150 hover:bg-[var(--surface-subtle)]/55 cursor-pointer"
                    >
                      <div className="flex min-w-0 items-center gap-3">
                        <FileText className="h-4 w-4 shrink-0 text-[var(--ink-muted)] transition-colors group-hover:text-[var(--accent-primary)]" />
                        <div className="min-w-0">
                          <div className="truncate text-sm font-medium text-[var(--ink-primary)]">
                            {item.title}
                          </div>
                          <div className="mt-0.5 text-[11px] text-[var(--ink-muted)] tabular-nums">
                            {formatDate(item.updated_at, locale)}
                          </div>
                        </div>
                      </div>
                      <ChevronRight className="h-4 w-4 shrink-0 text-[var(--ink-muted)] transition-transform duration-150 group-hover:translate-x-0.5 group-hover:text-[var(--ink-primary)]" />
                    </button>
                  ))}
                </div>
              </CardContent>
            </Card>
          ))}
        </div>
      )}

      {/* Markdown Slide-Over Reader */}
      <Drawer
        open={openDocId !== null}
        onClose={() => setOpenDocId(null)}
        title={detailQuery.data?.title || t('knowledge.readerTitle')}
        description={
          detailQuery.data
            ? `${detailQuery.data.category} · ${formatDate(detailQuery.data.updated_at, locale)}`
            : undefined
        }
        headerExtra={
          detailQuery.data?.category ? (
            <Badge variant="primary" size="sm">
              {detailQuery.data.category}
            </Badge>
          ) : null
        }
        footer={
          <div className="flex w-full flex-wrap items-center justify-between gap-2">
            <span className="text-xs text-[var(--ink-muted)]">{t('knowledge.stillNeedHelp')}</span>
            <Link to="/tickets" onClick={() => setOpenDocId(null)}>
              <Button size="sm" variant="outline" leftIcon={<MessageSquare className="h-3.5 w-3.5" />}>
                {t('knowledge.contactSupport')}
              </Button>
            </Link>
          </div>
        }
        size="xl"
      >
        {detailQuery.isLoading ? (
          <PageLoader label={t('common.loading')} />
        ) : detailQuery.data ? (
          <article className="mx-auto min-w-0 max-w-3xl break-words py-1">
            <MarkdownView content={detailQuery.data.body} className="leading-[1.8]" />
          </article>
        ) : null}
      </Drawer>
    </div>
  );
}
