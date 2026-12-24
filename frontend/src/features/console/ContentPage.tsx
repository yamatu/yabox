import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  BookOpen,
  Edit3,
  Eye,
  Megaphone,
  Plus,
  Save,
  Trash2,
} from 'lucide-react';
import { toast } from 'sonner';
import {
  createBulletin,
  createDoc,
  deleteBulletin,
  deleteDoc,
  getConsoleBulletins,
  getConsoleDocCategories,
  getConsoleDocs,
  reorderBulletins,
  reorderDocs,
  toggleBulletin,
  toggleDoc,
  updateBulletin,
  updateDoc,
} from '@/api/console';
import {
  Badge,
  Button,
  ConfirmDialog,
  DataTable,
  Input,
  MarkdownView,
  Modal,
  Select,
  Switch,
  Tabs,
  Textarea,
  formatDateTime,
  type DataTableColumn,
} from '@/components/ui';
import type { ConsoleBulletinDTO, ConsoleDocDTO } from '@/types/console';
import { ConsolePageHeader, TagChipInput, moveArrayItem, showErrorToast } from './shared';
import { useOpsT } from './consoleI18nOps';

const DOC_LANGUAGES = [
  { code: 'zh-CN', label: '简体中文 (zh-CN)' },
  { code: 'en-US', label: 'English (en-US)' },
  { code: 'zh-TW', label: '繁體中文 (zh-TW)' },
  { code: 'ja-JP', label: '日本語 (ja-JP)' },
  { code: 'ko-KR', label: '한국어 (ko-KR)' },
  { code: 'ru-RU', label: 'Русский (ru-RU)' },
  { code: 'vi-VN', label: 'Tiếng Việt (vi-VN)' },
];

export function ContentPage() {
  const { t, locale, isZh, dateLocale } = useOpsT();
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<'bulletins' | 'docs'>('bulletins');

  const initialLang = DOC_LANGUAGES.some((l) => l.code === locale) ? locale : 'zh-CN';

  // Bulletins state
  const [bSortMode, setBSortMode] = useState(false);
  const [bOrdered, setBOrdered] = useState<ConsoleBulletinDTO[]>([]);
  const [bModalOpen, setBModalOpen] = useState(false);
  const [editingB, setEditingB] = useState<ConsoleBulletinDTO | null>(null);
  const [bTitle, setBTitle] = useState('');
  const [bContent, setBContent] = useState('');
  const [bImgUrl, setBImgUrl] = useState('');
  const [bTags, setBTags] = useState<string[]>([]);
  const [bShow, setBShow] = useState(true);
  const [bPreview, setBPreview] = useState(true);
  const [deleteBTarget, setDeleteBTarget] = useState<ConsoleBulletinDTO | null>(null);

  // Docs state
  const [docLang, setDocLang] = useState<string>(initialLang);
  const [dSortMode, setDSortMode] = useState(false);
  const [dOrdered, setDOrdered] = useState<ConsoleDocDTO[]>([]);
  const [dModalOpen, setDModalOpen] = useState(false);
  const [editingD, setEditingD] = useState<ConsoleDocDTO | null>(null);
  const [dTitle, setDTitle] = useState('');
  const [dCategory, setDCategory] = useState('');
  const [dLanguage, setDLanguage] = useState<string>(initialLang);
  const [dBody, setDBody] = useState('');
  const [dShow, setDShow] = useState(true);
  const [dPreview, setDPreview] = useState(true);
  const [deleteDTarget, setDeleteDTarget] = useState<ConsoleDocDTO | null>(null);

  const bulletinsQuery = useQuery({
    queryKey: ['console', 'bulletins'],
    queryFn: getConsoleBulletins,
  });

  const docsQuery = useQuery({
    queryKey: ['console', 'docs', docLang],
    queryFn: () => getConsoleDocs({ lang: docLang }),
    enabled: tab === 'docs',
  });

  const docCategoriesQuery = useQuery({
    queryKey: ['console', 'doc-categories', dLanguage],
    queryFn: () => getConsoleDocCategories(dLanguage),
    enabled: dModalOpen,
  });

  // Bulletin mutations
  const saveBMut = useMutation({
    mutationFn: () => {
      const payload = {
        id: editingB?.id,
        title: bTitle.trim(),
        content: bContent,
        img_url: bImgUrl.trim() || null,
        tags: bTags,
        show: bShow,
      };
      return editingB ? updateBulletin(editingB.id, payload) : createBulletin(payload);
    },
    onSuccess: () => {
      toast.success(editingB ? t('content.bUpdated') : t('content.bCreated'));
      setBModalOpen(false);
      void queryClient.invalidateQueries({ queryKey: ['console', 'bulletins'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const toggleBMut = useMutation({
    mutationFn: toggleBulletin,
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['console', 'bulletins'] }),
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const deleteBMut = useMutation({
    mutationFn: deleteBulletin,
    onSuccess: () => {
      toast.success(t('content.bDeleted'));
      setDeleteBTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'bulletins'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const reorderBMut = useMutation({
    mutationFn: reorderBulletins,
    onSuccess: () => {
      toast.success(t('content.bOrderSaved'));
      setBSortMode(false);
      void queryClient.invalidateQueries({ queryKey: ['console', 'bulletins'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  // Doc mutations
  const saveDMut = useMutation({
    mutationFn: () => {
      const payload = {
        id: editingD?.id,
        title: dTitle.trim(),
        category: dCategory.trim(),
        language: dLanguage,
        body: dBody,
        show: dShow,
      };
      return editingD ? updateDoc(editingD.id, payload) : createDoc(payload);
    },
    onSuccess: () => {
      toast.success(editingD ? t('content.dUpdated') : t('content.dCreated'));
      setDModalOpen(false);
      void queryClient.invalidateQueries({ queryKey: ['console', 'docs'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const toggleDMut = useMutation({
    mutationFn: toggleDoc,
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['console', 'docs'] }),
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const deleteDMut = useMutation({
    mutationFn: deleteDoc,
    onSuccess: () => {
      toast.success(t('content.dDeleted'));
      setDeleteDTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'docs'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const reorderDMut = useMutation({
    mutationFn: reorderDocs,
    onSuccess: () => {
      toast.success(t('content.dOrderSaved'));
      setDSortMode(false);
      void queryClient.invalidateQueries({ queryKey: ['console', 'docs'] });
    },
    onError: (e) => showErrorToast(e, t('common.opFailed')),
  });

  const openBModal = (b: ConsoleBulletinDTO | null) => {
    setEditingB(b);
    setBTitle(b?.title ?? '');
    setBContent(b?.content ?? '');
    setBImgUrl(b?.img_url ?? '');
    setBTags(b?.tags ?? []);
    setBShow(b?.show ?? true);
    setBModalOpen(true);
  };

  const openDModal = (d: ConsoleDocDTO | null) => {
    setEditingD(d);
    setDTitle(d?.title ?? '');
    setDCategory(d?.category ?? '');
    setDLanguage(d?.language ?? docLang);
    setDBody(d?.body ?? '');
    setDShow(d?.show ?? true);
    setDModalOpen(true);
  };

  const bColumns: DataTableColumn<ConsoleBulletinDTO>[] = [
    ...(bSortMode
      ? [
          {
            key: 'order',
            header: t('common.order'),
            render: (_r: ConsoleBulletinDTO, idx: number) => (
              <div className="flex items-center gap-1">
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === 0}
                  onClick={() => setBOrdered((prev) => moveArrayItem(prev, idx, -1))}
                  className="h-7 w-7"
                >
                  <ArrowUp className="h-3.5 w-3.5" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === bOrdered.length - 1}
                  onClick={() => setBOrdered((prev) => moveArrayItem(prev, idx, 1))}
                  className="h-7 w-7"
                >
                  <ArrowDown className="h-3.5 w-3.5" />
                </Button>
              </div>
            ),
          },
        ]
      : []),
    {
      key: 'id',
      header: t('common.id'),
      render: (b) => <span className="font-mono text-xs tabular-nums">#{b.id}</span>,
    },
    {
      key: 'show',
      header: t('common.visible'),
      render: (b) => <Switch checked={b.show} onChange={() => toggleBMut.mutate(b.id)} />,
    },
    {
      key: 'title',
      header: t('content.colTitle'),
      render: (b) => (
        <div className="space-y-1">
          <div className="font-medium text-[var(--ink-primary)]">{b.title}</div>
          <div className="flex flex-wrap gap-1">
            {b.tags.map((tag) => (
              <Badge key={tag} variant={tag === 'popup' ? 'warning' : 'neutral'} size="sm">
                {tag}
              </Badge>
            ))}
          </div>
        </div>
      ),
    },
    {
      key: 'updated_at',
      header: t('content.colUpdated'),
      render: (b) => (
        <span className="text-xs tabular-nums text-[var(--ink-muted)]">
          {formatDateTime(b.updated_at, dateLocale)}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (b) => (
        <div className="flex items-center justify-end gap-1">
          <Button size="icon" variant="ghost" onClick={() => openBModal(b)} className="h-8 w-8">
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            onClick={() => setDeleteBTarget(b)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const dColumns: DataTableColumn<ConsoleDocDTO>[] = [
    ...(dSortMode
      ? [
          {
            key: 'order',
            header: t('common.order'),
            render: (_r: ConsoleDocDTO, idx: number) => (
              <div className="flex items-center gap-1">
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === 0}
                  onClick={() => setDOrdered((prev) => moveArrayItem(prev, idx, -1))}
                  className="h-7 w-7"
                >
                  <ArrowUp className="h-3.5 w-3.5" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  disabled={idx === dOrdered.length - 1}
                  onClick={() => setDOrdered((prev) => moveArrayItem(prev, idx, 1))}
                  className="h-7 w-7"
                >
                  <ArrowDown className="h-3.5 w-3.5" />
                </Button>
              </div>
            ),
          },
        ]
      : []),
    {
      key: 'id',
      header: t('common.id'),
      render: (d) => <span className="font-mono text-xs tabular-nums">#{d.id}</span>,
    },
    {
      key: 'show',
      header: t('common.visible'),
      render: (d) => <Switch checked={d.show} onChange={() => toggleDMut.mutate(d.id)} />,
    },
    {
      key: 'title',
      header: t('content.colArticleTitle'),
      render: (d) => <span className="font-medium text-[var(--ink-primary)]">{d.title}</span>,
    },
    {
      key: 'category',
      header: t('content.colCategory'),
      render: (d) => (
        <Badge variant="primary" size="sm">
          {d.category}
        </Badge>
      ),
    },
    {
      key: 'language',
      header: t('content.colLocale'),
      render: (d) => (
        <Badge variant="neutral" size="sm">
          {d.language}
        </Badge>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (d) => (
        <div className="flex items-center justify-end gap-1">
          <Button size="icon" variant="ghost" onClick={() => openDModal(d)} className="h-8 w-8">
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            onClick={() => setDeleteDTarget(d)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="space-y-6">
      <ConsolePageHeader
        title={t('content.title')}
        description={t('content.desc')}
        actions={
          tab === 'bulletins' ? (
            <>
              {bSortMode ? (
                <>
                  <Button size="sm" variant="outline" onClick={() => setBSortMode(false)}>
                    {t('common.cancel')}
                  </Button>
                  <Button
                    size="sm"
                    loading={reorderBMut.isPending}
                    onClick={() => reorderBMut.mutate(bOrdered.map((b) => b.id))}
                    leftIcon={<Save className="h-3.5 w-3.5" />}
                  >
                    {t('common.saveOrder')}
                  </Button>
                </>
              ) : (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setBOrdered([...(bulletinsQuery.data ?? [])]);
                    setBSortMode(true);
                  }}
                  leftIcon={<ArrowUpDown className="h-3.5 w-3.5" />}
                >
                  {t('common.reorder')}
                </Button>
              )}
              <Button
                size="sm"
                onClick={() => openBModal(null)}
                leftIcon={<Plus className="h-3.5 w-3.5" />}
              >
                {t('content.addBulletin')}
              </Button>
            </>
          ) : (
            <>
              {dSortMode ? (
                <>
                  <Button size="sm" variant="outline" onClick={() => setDSortMode(false)}>
                    {t('common.cancel')}
                  </Button>
                  <Button
                    size="sm"
                    loading={reorderDMut.isPending}
                    onClick={() => reorderDMut.mutate(dOrdered.map((d) => d.id))}
                    leftIcon={<Save className="h-3.5 w-3.5" />}
                  >
                    {t('common.saveOrder')}
                  </Button>
                </>
              ) : (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setDOrdered([...(docsQuery.data ?? [])]);
                    setDSortMode(true);
                  }}
                  leftIcon={<ArrowUpDown className="h-3.5 w-3.5" />}
                >
                  {t('common.reorder')}
                </Button>
              )}
              <Button
                size="sm"
                onClick={() => openDModal(null)}
                leftIcon={<Plus className="h-3.5 w-3.5" />}
              >
                {t('content.addArticle')}
              </Button>
            </>
          )
        }
      />

      <Tabs
        value={tab}
        onChange={setTab}
        variant="underline"
        items={[
          {
            key: 'bulletins',
            label: t('content.tabBulletins'),
            icon: <Megaphone className="h-4 w-4" />,
          },
          { key: 'docs', label: t('content.tabDocs'), icon: <BookOpen className="h-4 w-4" /> },
        ]}
      />

      {tab === 'bulletins' ? (
        <DataTable
          data={bSortMode ? bOrdered : (bulletinsQuery.data ?? [])}
          columns={bColumns}
          rowKey={(b) => b.id}
          loading={bulletinsQuery.isLoading}
          searchable={!bSortMode}
          searchPlaceholder={t('content.searchBulletins')}
          emptyTitle={t('content.emptyBulletins')}
        />
      ) : (
        <div className="space-y-4">
          <Tabs
            value={docLang}
            onChange={(l) => {
              setDocLang(l);
              setDSortMode(false);
            }}
            items={DOC_LANGUAGES.map((l) => ({ key: l.code, label: l.code }))}
          />
          <DataTable
            data={dSortMode ? dOrdered : (docsQuery.data ?? [])}
            columns={dColumns}
            rowKey={(d) => d.id}
            loading={docsQuery.isLoading}
            searchable={!dSortMode}
            searchPlaceholder={t('content.searchDocs')}
            emptyTitle={t('content.emptyDocs', { lang: docLang })}
          />
        </div>
      )}

      {/* Bulletin Editor Modal */}
      <Modal
        open={bModalOpen}
        onClose={() => setBModalOpen(false)}
        title={
          editingB ? t('content.bEditTitle', { id: editingB.id }) : t('content.bCreateTitle')
        }
        size="xl"
        footer={
          <>
            <Button variant="outline" onClick={() => setBModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={saveBMut.isPending}
              onClick={() => {
                if (!bTitle.trim() || !bContent.trim()) {
                  toast.error(t('content.bRequired'));
                  return;
                }
                saveBMut.mutate();
              }}
            >
              {t('content.saveBulletin')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <Input
              label={t('content.colTitle')}
              required
              value={bTitle}
              onChange={(e) => setBTitle(e.target.value)}
            />
            <Input
              label={t('content.bannerUrl')}
              value={bImgUrl}
              onChange={(e) => setBImgUrl(e.target.value)}
              placeholder="https://..."
            />
          </div>
          <TagChipInput
            label={t('content.tags')}
            value={bTags}
            onChange={setBTags}
            placeholder={t('common.tagPlaceholder')}
            suggestions={
              isZh
                ? ['popup', '系统维护', '系统公告', '优惠活动']
                : ['popup', 'maintenance', 'announcement', 'promotion']
            }
            hint={t('content.popupHint')}
          />
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="text-sm font-medium">{t('content.contentMd')}</span>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setBPreview((p) => !p)}
                leftIcon={<Eye className="h-3.5 w-3.5" />}
              >
                {bPreview ? t('common.hidePreview') : t('common.showPreview')}
              </Button>
            </div>
            <div
              className={`grid gap-4 ${bPreview ? 'grid-cols-1 lg:grid-cols-2' : 'grid-cols-1'}`}
            >
              <Textarea
                rows={10}
                value={bContent}
                onChange={(e) => setBContent(e.target.value)}
                className="font-mono text-xs"
              />
              {bPreview ? (
                <div className="max-h-64 overflow-y-auto rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
                  <MarkdownView content={bContent || t('content.previewPlaceholder')} />
                </div>
              ) : null}
            </div>
          </div>
          <Switch checked={bShow} onChange={setBShow} label={t('content.visibleUsers')} />
        </div>
      </Modal>

      {/* Doc Editor Modal */}
      <Modal
        open={dModalOpen}
        onClose={() => setDModalOpen(false)}
        title={
          editingD ? t('content.dEditTitle', { id: editingD.id }) : t('content.dCreateTitle')
        }
        size="xl"
        footer={
          <>
            <Button variant="outline" onClick={() => setDModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={saveDMut.isPending}
              onClick={() => {
                if (!dTitle.trim() || !dCategory.trim() || !dBody.trim()) {
                  toast.error(t('content.dRequired'));
                  return;
                }
                saveDMut.mutate();
              }}
            >
              {t('content.saveArticle')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <Input
              label={t('content.colArticleTitle')}
              required
              value={dTitle}
              onChange={(e) => setDTitle(e.target.value)}
            />
            <div>
              <Input
                label={t('content.category')}
                required
                value={dCategory}
                onChange={(e) => setDCategory(e.target.value)}
                placeholder={t('content.categoryPlaceholder')}
              />
              {(docCategoriesQuery.data ?? []).length > 0 ? (
                <div className="mt-1.5 flex flex-wrap gap-1">
                  {(docCategoriesQuery.data ?? []).slice(0, 6).map((cat) => (
                    <button
                      key={cat}
                      type="button"
                      onClick={() => setDCategory(cat)}
                      className="rounded border border-[var(--border-default)] px-1.5 py-0.5 text-[10px] text-[var(--ink-muted)] hover:text-[var(--accent-primary)] cursor-pointer"
                    >
                      {cat}
                    </button>
                  ))}
                </div>
              ) : null}
            </div>
            <Select
              label={t('content.language')}
              value={dLanguage}
              onChange={(e) => setDLanguage(e.target.value)}
              options={DOC_LANGUAGES.map((l) => ({ value: l.code, label: l.label }))}
            />
          </div>

          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="text-sm font-medium">{t('content.bodyMd')}</span>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setDPreview((p) => !p)}
                leftIcon={<Eye className="h-3.5 w-3.5" />}
              >
                {dPreview ? t('common.hidePreview') : t('common.showPreview')}
              </Button>
            </div>
            <div
              className={`grid gap-4 ${dPreview ? 'grid-cols-1 lg:grid-cols-2' : 'grid-cols-1'}`}
            >
              <Textarea
                rows={12}
                value={dBody}
                onChange={(e) => setDBody(e.target.value)}
                className="font-mono text-xs"
              />
              {dPreview ? (
                <div className="max-h-72 overflow-y-auto rounded-xl border border-[var(--border-default)] bg-[var(--surface-subtle)]/35 p-4">
                  <MarkdownView content={dBody || t('content.previewPlaceholder')} />
                </div>
              ) : null}
            </div>
          </div>
          <Switch checked={dShow} onChange={setDShow} label={t('content.published')} />
        </div>
      </Modal>

      <ConfirmDialog
        open={Boolean(deleteBTarget)}
        onClose={() => setDeleteBTarget(null)}
        onConfirm={() => {
          if (deleteBTarget) deleteBMut.mutate(deleteBTarget.id);
        }}
        title={t('content.deleteBTitle')}
        description={t('content.deleteBDesc', { title: deleteBTarget?.title ?? '' })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteBMut.isPending}
      />

      <ConfirmDialog
        open={Boolean(deleteDTarget)}
        onClose={() => setDeleteDTarget(null)}
        onConfirm={() => {
          if (deleteDTarget) deleteDMut.mutate(deleteDTarget.id);
        }}
        title={t('content.deleteDTitle')}
        description={t('content.deleteDDesc', { title: deleteDTarget?.title ?? '' })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteDMut.isPending}
      />
    </div>
  );
}
