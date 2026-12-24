import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Edit3, Info, Layers, Plus, Route as RouteIcon, Sparkles, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import {
  createGroup,
  createRoute,
  deleteGroup,
  deleteRoute,
  getGroups,
  getRoutes,
  updateGroup,
  updateRoute,
} from '@/api/console';
import {
  Badge,
  Button,
  ConfirmDialog,
  DataTable,
  Input,
  Modal,
  Select,
  Tabs,
  Textarea,
  formatDateTime,
  type DataTableColumn,
} from '@/components/ui';
import type { PermissionGroupDTO, RouteAction, RouteRuleDTO } from '@/types/console';
import { ConsolePageHeader, showErrorToast } from './shared';
import { getRouteActionBadgeLabel, useInfraT } from './consoleI18nInfra';

export function GroupsRoutesPage() {
  const { t, locale } = useInfraT();
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<'groups' | 'routes'>('groups');

  // Groups modal
  const [groupModalOpen, setGroupModalOpen] = useState(false);
  const [editingGroup, setEditingGroup] = useState<PermissionGroupDTO | null>(null);
  const [groupName, setGroupName] = useState('');
  const [groupNameErr, setGroupNameErr] = useState('');
  const [deleteGroupTarget, setDeleteGroupTarget] = useState<PermissionGroupDTO | null>(null);

  // Routes modal
  const [routeModalOpen, setRouteModalOpen] = useState(false);
  const [editingRoute, setEditingRoute] = useState<RouteRuleDTO | null>(null);
  const [routeRemarks, setRouteRemarks] = useState('');
  const [routeMatchText, setRouteMatchText] = useState('');
  const [routeAction, setRouteAction] = useState<RouteAction>('block');
  const [routeActionVal, setRouteActionVal] = useState('');
  const [routeErrors, setRouteErrors] = useState<{
    remarks?: string;
    match?: string;
    actionVal?: string;
  }>({});
  const [deleteRouteTarget, setDeleteRouteTarget] = useState<RouteRuleDTO | null>(null);

  const parsedMatchCount = useMemo(
    () =>
      routeMatchText
        .split('\n')
        .map((l) => l.trim())
        .filter(Boolean).length,
    [routeMatchText],
  );

  const openCreateGroup = () => {
    setEditingGroup(null);
    setGroupName('');
    setGroupNameErr('');
    setGroupModalOpen(true);
  };

  const openCreateRoute = () => {
    setEditingRoute(null);
    setRouteRemarks('');
    setRouteMatchText('');
    setRouteAction('block');
    setRouteActionVal('');
    setRouteErrors({});
    setRouteModalOpen(true);
  };

  const actionHintMap: Record<RouteAction, string> = {
    block: t('groupsRoutes.route.actionHint.block'),
    direct: t('groupsRoutes.route.actionHint.direct'),
    dns: t('groupsRoutes.route.actionHint.dns'),
    proxy: t('groupsRoutes.route.actionHint.proxy'),
  };

  const groupsQuery = useQuery({ queryKey: ['console', 'groups'], queryFn: getGroups });
  const routesQuery = useQuery({ queryKey: ['console', 'routes'], queryFn: getRoutes });

  const saveGroupMut = useMutation({
    mutationFn: () =>
      editingGroup ? updateGroup(editingGroup.id, groupName.trim()) : createGroup(groupName.trim()),
    onSuccess: () => {
      toast.success(
        editingGroup
          ? t('groupsRoutes.group.savedUpdate')
          : t('groupsRoutes.group.savedCreate'),
      );
      setGroupModalOpen(false);
      setEditingGroup(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'groups'] });
    },
    onError: (e) => showErrorToast(e, t('groupsRoutes.group.saveFail')),
  });

  const deleteGroupMut = useMutation({
    mutationFn: deleteGroup,
    onSuccess: () => {
      toast.success(t('groupsRoutes.group.deleted'));
      setDeleteGroupTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'groups'] });
    },
    onError: (e) => showErrorToast(e, t('groupsRoutes.group.deleteFail')),
  });

  const saveRouteMut = useMutation({
    mutationFn: () => {
      const match = routeMatchText
        .split('\n')
        .map((l) => l.trim())
        .filter(Boolean);
      const payload = {
        remarks: routeRemarks.trim(),
        match,
        action: routeAction,
        action_value:
          routeAction === 'dns' || routeAction === 'proxy' ? routeActionVal.trim() || null : null,
      };
      return editingRoute ? updateRoute(editingRoute.id, payload) : createRoute(payload);
    },
    onSuccess: () => {
      toast.success(
        editingRoute
          ? t('groupsRoutes.route.savedUpdate')
          : t('groupsRoutes.route.savedCreate'),
      );
      setRouteModalOpen(false);
      setEditingRoute(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'routes'] });
    },
    onError: (e) => showErrorToast(e, t('groupsRoutes.route.saveFail')),
  });

  const deleteRouteMut = useMutation({
    mutationFn: deleteRoute,
    onSuccess: () => {
      toast.success(t('groupsRoutes.route.deleted'));
      setDeleteRouteTarget(null);
      void queryClient.invalidateQueries({ queryKey: ['console', 'routes'] });
    },
    onError: (e) => showErrorToast(e, t('common.operationFailed')),
  });

  const groupColumns: DataTableColumn<PermissionGroupDTO>[] = [
    {
      key: 'id',
      header: t('groupsRoutes.group.colId'),
      sortable: true,
      render: (g) => <span className="font-mono text-xs font-semibold tabular-nums">#{g.id}</span>,
    },
    {
      key: 'name',
      header: t('groupsRoutes.group.colName'),
      sortable: true,
      render: (g) => <span className="font-medium text-[var(--ink-primary)]">{g.name}</span>,
    },
    {
      key: 'users_count',
      header: t('groupsRoutes.group.colUsers'),
      sortable: true,
      render: (g) => (
        <Badge variant="primary" className="tabular-nums">
          {g.users_count}
        </Badge>
      ),
    },
    {
      key: 'nodes_count',
      header: t('groupsRoutes.group.colNodes'),
      sortable: true,
      render: (g) => (
        <Badge variant="info" className="tabular-nums">
          {g.nodes_count}
        </Badge>
      ),
    },
    {
      key: 'updated_at',
      header: t('groupsRoutes.group.colUpdated'),
      render: (g) => (
        <span className="text-xs tabular-nums text-[var(--ink-muted)]">
          {formatDateTime(g.updated_at, locale)}
        </span>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (g) => (
        <div className="flex items-center justify-end gap-0.5">
          <Button
            size="icon"
            variant="ghost"
            title={t('common.edit')}
            onClick={() => {
              setEditingGroup(g);
              setGroupName(g.name);
              setGroupNameErr('');
              setGroupModalOpen(true);
            }}
            className="h-8 w-8"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('common.delete')}
            onClick={() => setDeleteGroupTarget(g)}
            className="h-8 w-8 text-rose-600"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </Button>
        </div>
      ),
    },
  ];

  const routeColumns: DataTableColumn<RouteRuleDTO>[] = [
    {
      key: 'id',
      header: t('groupsRoutes.route.colId'),
      sortable: true,
      render: (r) => <span className="font-mono text-xs font-semibold tabular-nums">#{r.id}</span>,
    },
    {
      key: 'remarks',
      header: t('groupsRoutes.route.colRemarks'),
      sortable: true,
      render: (r) => <span className="font-medium text-[var(--ink-primary)]">{r.remarks}</span>,
    },
    {
      key: 'match',
      header: t('groupsRoutes.route.colMatch'),
      render: (r) => (
        <div className="space-y-1">
          <Badge variant="neutral" size="sm" className="tabular-nums">
            {t('groupsRoutes.route.patternCount', { count: r.match.length })}
          </Badge>
          <div className="max-w-xs truncate font-mono text-[11px] text-[var(--ink-muted)]">
            {r.match.slice(0, 3).join(', ')}
          </div>
        </div>
      ),
    },
    {
      key: 'action',
      header: t('groupsRoutes.route.colAction'),
      render: (r) => (
        <div className="flex items-center gap-2">
          <Badge
            variant={
              r.action === 'block'
                ? 'danger'
                : r.action === 'dns'
                  ? 'info'
                  : r.action === 'proxy'
                    ? 'primary'
                    : 'success'
            }
          >
            {getRouteActionBadgeLabel(t, r.action)}
          </Badge>
          {r.action_value ? (
            <span className="font-mono text-xs text-[var(--ink-secondary)]">{r.action_value}</span>
          ) : null}
        </div>
      ),
    },
    {
      key: 'actions',
      header: t('common.actions'),
      align: 'right',
      render: (r) => (
        <div className="flex items-center justify-end gap-0.5">
          <Button
            size="icon"
            variant="ghost"
            title={t('common.edit')}
            onClick={() => {
              setEditingRoute(r);
              setRouteRemarks(r.remarks);
              setRouteMatchText((r.match ?? []).join('\n'));
              setRouteAction(r.action);
              setRouteActionVal(r.action_value ?? '');
              setRouteErrors({});
              setRouteModalOpen(true);
            }}
            className="h-8 w-8"
          >
            <Edit3 className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            title={t('common.delete')}
            onClick={() => setDeleteRouteTarget(r)}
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
        title={t('groupsRoutes.title')}
        description={t('groupsRoutes.description')}
        actions={
          tab === 'groups' ? (
            <Button
              size="sm"
              onClick={openCreateGroup}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('groupsRoutes.addGroup')}
            </Button>
          ) : (
            <Button
              size="sm"
              onClick={openCreateRoute}
              leftIcon={<Plus className="h-3.5 w-3.5" />}
            >
              {t('groupsRoutes.addRoute')}
            </Button>
          )
        }
      />

      <Tabs
        value={tab}
        onChange={setTab}
        variant="underline"
        items={[
          {
            key: 'groups',
            label: t('groupsRoutes.tab.groups'),
            icon: <Layers className="h-4 w-4" />,
            badge: groupsQuery.data?.length,
          },
          {
            key: 'routes',
            label: t('groupsRoutes.tab.routes'),
            icon: <RouteIcon className="h-4 w-4" />,
            badge: routesQuery.data?.length,
          },
        ]}
      />

      {tab === 'groups' ? (
        <div className="space-y-4">
          <div className="flex items-start gap-2.5 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] px-4 py-3 text-xs leading-relaxed text-[var(--ink-secondary)] shadow-[var(--shadow-card)]">
            <Info className="mt-0.5 h-4 w-4 shrink-0 text-[var(--accent-primary)]" />
            <span>{t('groupsRoutes.group.guide')}</span>
          </div>
          <DataTable
            data={groupsQuery.data ?? []}
            columns={groupColumns}
            rowKey={(g) => g.id}
            loading={groupsQuery.isLoading}
            searchable
            searchPlaceholder={t('groupsRoutes.group.searchPlaceholder')}
            emptyTitle={t('groupsRoutes.group.empty')}
            emptyDescription={t('groupsRoutes.group.emptyDesc')}
            emptyAction={
              <Button size="sm" onClick={openCreateGroup} leftIcon={<Plus className="h-3.5 w-3.5" />}>
                {t('groupsRoutes.addGroup')}
              </Button>
            }
          />
        </div>
      ) : (
        <div className="space-y-4">
          <div className="grid grid-cols-1 gap-2.5 rounded-xl border border-[var(--border-default)] bg-[var(--surface-card)] p-4 shadow-[var(--shadow-card)] md:grid-cols-2 xl:grid-cols-4">
            {(
              [
                ['block', 'danger'],
                ['direct', 'success'],
                ['dns', 'info'],
                ['proxy', 'primary'],
              ] as const
            ).map(([act, badgeVariant]) => (
              <div
                key={act}
                className="space-y-1.5 rounded-lg border border-[var(--border-default)]/75 bg-[var(--surface-subtle)]/35 p-3"
              >
                <Badge variant={badgeVariant} size="sm">
                  {getRouteActionBadgeLabel(t, act)}
                </Badge>
                <p className="text-xs leading-relaxed text-[var(--ink-secondary)]">
                  {actionHintMap[act]}
                </p>
              </div>
            ))}
          </div>
          <DataTable
            data={routesQuery.data ?? []}
            columns={routeColumns}
            rowKey={(r) => r.id}
            loading={routesQuery.isLoading}
            searchable
            searchPlaceholder={t('groupsRoutes.route.searchPlaceholder')}
            emptyTitle={t('groupsRoutes.route.empty')}
            emptyDescription={t('groupsRoutes.route.emptyDesc')}
            emptyAction={
              <Button size="sm" onClick={openCreateRoute} leftIcon={<Plus className="h-3.5 w-3.5" />}>
                {t('groupsRoutes.addRoute')}
              </Button>
            }
          />
        </div>
      )}

      {/* Group Modal */}
      <Modal
        open={groupModalOpen}
        onClose={() => setGroupModalOpen(false)}
        title={
          editingGroup
            ? t('groupsRoutes.group.editTitle', { id: editingGroup.id })
            : t('groupsRoutes.group.createTitle')
        }
        size="sm"
        footer={
          <>
            <Button variant="outline" onClick={() => setGroupModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={saveGroupMut.isPending}
              onClick={() => {
                if (groupName.trim().length < 2) {
                  setGroupNameErr(t('groupsRoutes.group.nameMinErr'));
                  return;
                }
                setGroupNameErr('');
                saveGroupMut.mutate();
              }}
            >
              {t('common.save')}
            </Button>
          </>
        }
      >
        <Input
          label={t('groupsRoutes.group.nameLabel')}
          required
          value={groupName}
          error={groupNameErr}
          onChange={(e) => {
            setGroupName(e.target.value);
            if (groupNameErr) setGroupNameErr('');
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !saveGroupMut.isPending) {
              e.preventDefault();
              if (groupName.trim().length < 2) {
                setGroupNameErr(t('groupsRoutes.group.nameMinErr'));
                return;
              }
              setGroupNameErr('');
              saveGroupMut.mutate();
            }
          }}
          placeholder={t('groupsRoutes.group.namePlaceholder')}
        />
      </Modal>

      {/* Route Modal */}
      <Modal
        open={routeModalOpen}
        onClose={() => setRouteModalOpen(false)}
        title={
          editingRoute
            ? t('groupsRoutes.route.editTitle', { id: editingRoute.id })
            : t('groupsRoutes.route.createTitle')
        }
        size="md"
        footer={
          <>
            <Button variant="outline" onClick={() => setRouteModalOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              loading={saveRouteMut.isPending}
              onClick={() => {
                const errs: { remarks?: string; match?: string; actionVal?: string } = {};
                if (!routeRemarks.trim()) errs.remarks = t('groupsRoutes.route.remarksErr');
                if (parsedMatchCount === 0) errs.match = t('groupsRoutes.route.matchErr');
                if ((routeAction === 'dns' || routeAction === 'proxy') && !routeActionVal.trim()) {
                  errs.actionVal = t('groupsRoutes.route.actionValErr');
                }
                if (Object.keys(errs).length > 0) {
                  setRouteErrors(errs);
                  return;
                }
                setRouteErrors({});
                saveRouteMut.mutate();
              }}
            >
              {t('groupsRoutes.route.saveBtn')}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Input
            label={t('groupsRoutes.route.remarksLabel')}
            required
            value={routeRemarks}
            error={routeErrors.remarks}
            onChange={(e) => {
              setRouteRemarks(e.target.value);
              if (routeErrors.remarks) setRouteErrors((p) => ({ ...p, remarks: undefined }));
            }}
            placeholder={t('groupsRoutes.route.remarksPlaceholder')}
          />

          <div className="space-y-2">
            <Select
              label={t('groupsRoutes.route.actionLabel')}
              value={routeAction}
              onChange={(e) => {
                setRouteAction(e.target.value as RouteAction);
                setRouteErrors((p) => ({ ...p, actionVal: undefined }));
              }}
              options={[
                { value: 'block', label: t('groupsRoutes.route.action.block') },
                { value: 'direct', label: t('groupsRoutes.route.action.direct') },
                { value: 'dns', label: t('groupsRoutes.route.action.dns') },
                { value: 'proxy', label: t('groupsRoutes.route.action.proxy') },
              ]}
            />
            <div className="flex items-start gap-2 rounded-lg border border-[var(--border-default)] bg-[var(--surface-subtle)]/50 px-3 py-2 text-xs leading-relaxed text-[var(--ink-secondary)]">
              <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--accent-primary)]" />
              <span>{actionHintMap[routeAction]}</span>
            </div>
          </div>

          {routeAction === 'dns' || routeAction === 'proxy' ? (
            <Input
              label={
                routeAction === 'dns'
                  ? t('groupsRoutes.route.dnsValLabel')
                  : t('groupsRoutes.route.proxyValLabel')
              }
              required
              value={routeActionVal}
              error={routeErrors.actionVal}
              hint={
                routeAction === 'dns'
                  ? t('groupsRoutes.route.dnsValHint')
                  : t('groupsRoutes.route.proxyValHint')
              }
              onChange={(e) => {
                setRouteActionVal(e.target.value);
                if (routeErrors.actionVal) setRouteErrors((p) => ({ ...p, actionVal: undefined }));
              }}
              placeholder={routeAction === 'dns' ? '1.1.1.1' : 'warp-out'}
              className="font-mono text-xs"
            />
          ) : null}

          <div className="space-y-1.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label
                htmlFor="route-match-input"
                className="text-[13px] font-medium text-[var(--ink-primary)]"
              >
                {t('groupsRoutes.route.matchLabel')}
                <span className="ml-0.5 text-[var(--status-err)]">*</span>
              </label>
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => {
                    setRouteMatchText('ads.example.com\n*.tracker.example\ngeosite:category-ads-all');
                    setRouteErrors((p) => ({ ...p, match: undefined }));
                  }}
                  className="inline-flex items-center gap-1 rounded-md border border-[var(--border-default)] bg-[var(--surface-subtle)] px-2 py-0.5 text-[11px] text-[var(--ink-secondary)] hover:border-[var(--accent-primary)]/40 hover:text-[var(--accent-primary)] cursor-pointer"
                >
                  <Sparkles className="h-3 w-3" />
                  {t('groupsRoutes.route.presetAds')}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setRouteMatchText('10.0.0.0/8\n172.16.0.0/12\n192.168.0.0/16\ngeoip:private');
                    setRouteErrors((p) => ({ ...p, match: undefined }));
                  }}
                  className="inline-flex items-center gap-1 rounded-md border border-[var(--border-default)] bg-[var(--surface-subtle)] px-2 py-0.5 text-[11px] text-[var(--ink-secondary)] hover:border-[var(--accent-primary)]/40 hover:text-[var(--accent-primary)] cursor-pointer"
                >
                  <Sparkles className="h-3 w-3" />
                  {t('groupsRoutes.route.presetLan')}
                </button>
              </div>
            </div>
            <Textarea
              id="route-match-input"
              rows={6}
              value={routeMatchText}
              error={routeErrors.match}
              hint={t('groupsRoutes.route.matchHint', { count: parsedMatchCount })}
              onChange={(e) => {
                setRouteMatchText(e.target.value);
                if (routeErrors.match) setRouteErrors((p) => ({ ...p, match: undefined }));
              }}
              placeholder={t('groupsRoutes.route.matchPlaceholder')}
              className="font-mono text-xs"
            />
          </div>
        </div>
      </Modal>

      <ConfirmDialog
        open={Boolean(deleteGroupTarget)}
        onClose={() => setDeleteGroupTarget(null)}
        onConfirm={() => {
          if (deleteGroupTarget) deleteGroupMut.mutate(deleteGroupTarget.id);
        }}
        title={t('groupsRoutes.group.deleteTitle')}
        description={t('groupsRoutes.group.deleteDesc', {
          name: deleteGroupTarget?.name ?? '',
        })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteGroupMut.isPending}
      />

      <ConfirmDialog
        open={Boolean(deleteRouteTarget)}
        onClose={() => setDeleteRouteTarget(null)}
        onConfirm={() => {
          if (deleteRouteTarget) deleteRouteMut.mutate(deleteRouteTarget.id);
        }}
        title={t('groupsRoutes.route.deleteTitle')}
        description={t('groupsRoutes.route.deleteDesc', {
          name: deleteRouteTarget?.remarks ?? '',
        })}
        confirmLabel={t('common.delete')}
        cancelLabel={t('common.cancel')}
        variant="danger"
        loading={deleteRouteMut.isPending}
      />
    </div>
  );
}
